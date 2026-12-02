package app

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcblayout"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve"
)

// A1 公开板 fixture 可行性验证。
//
// 输入是本次现场只读 `pcb dump --include-copper` 抓取的 EasyDuck 开源板
// （立创开源硬件平台，硬件设计许可 Apache-2.0）。铜、焊盘、形状、规则和语义
// 哈希都是真实的；唯一合成项是板框：宿主把板框画成多条 polyline，
// `outlineFormat=ambiguous`，没有可判定的精确多边形，因此 fixture 用 live AABB
// 生成矩形边界，并显式记录在 partial[] 里。
//
// 这不是 live-verified 的设计验收：没有 DRC、保存重载回读或可布通性证明。
// 生产适配器 boardSnapshotToModel 保持 fail-closed；负例测试确认旧的不完整
// dump 仍被拒绝。
const (
	publicFixtureName    = "public-board-easyduck"
	publicFixtureSource  = "../../pkg/pcbsolve/testdata/public-board-easyduck/source.json"
	legacyFixtureSource  = "testdata/boards/bbclaw-ai-voice-terminal.json"
	publicFixtureWrite   = "EASYEDA_PUBLIC_FIXTURE_WRITE"
	publicOutlinePartial = "fixture: board outline synthesized from live AABB; host outline was ambiguous polylines, so edge containment/clearance is approximate"
)

// fixtureExpectation 与 pcb layout eval 的 expect.json 契约同形。
type fixtureExpectation struct {
	Status                  string `json:"status"`
	MinCandidates           int    `json:"minCandidates"`
	MovedGroups             int    `json:"movedGroups"`
	NewVias                 int    `json:"newVias"`
	RequireIndependentCheck bool   `json:"requireIndependentCheck"`
}

func loadSnapshot(t *testing.T, path string) *boardSnapshot {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var snap boardSnapshot
	if err := decodeStrict(raw, &snap); err != nil {
		t.Fatal(err)
	}
	return &snap
}

// fixtureSnapshot 只补齐不可判定的板框，其余字段保持 live dump 原值。
func fixtureSnapshot(t *testing.T) *boardSnapshot {
	t.Helper()
	snap := loadSnapshot(t, publicFixtureSource)
	if snap.Outline == nil || snap.Outline.Source != "polygon" || len(snap.Outline.Points) < 3 {
		if snap.Outline == nil {
			t.Fatal("live dump has no outline bbox")
		}
		b := snap.Outline.BBox
		snap.Outline = &boardOutline{
			BBox: b, Source: "polygon",
			Points: [][2]float64{{b.MinX, b.MinY}, {b.MaxX, b.MinY}, {b.MaxX, b.MaxY}, {b.MinX, b.MaxY}},
		}
		snap.Partial = append(snap.Partial, publicOutlinePartial)
	}
	// 宿主把部分静态填充/材料化铜导出为 `R` 矩形 source，当前精确轮廓解析器只
	// 支持 L/ARC。fixture 显式剔除这些材料化铜，保留真实 track/via/pour 边界；
	// 这会让铜障碍偏少，不能当作完整铜验收。
	if snap.Copper != nil {
		snap.Copper.Fills = []any{}
		snap.Copper.Poured = []any{}
		snap.Partial = append(snap.Partial, "fixture: materialized fills/poured omitted; host source uses unsupported R command")
	}
	hash, err := boardSnapshotSemanticSHA256(snap)
	if err != nil {
		t.Fatal(err)
	}
	snap.SemanticSHA256 = hash
	return snap
}

func TestLegacyPublicDumpStaysRefused(t *testing.T) {
	snap := loadSnapshot(t, legacyFixtureSource)
	if hash, err := boardSnapshotSemanticSHA256(snap); err == nil {
		snap.SemanticSHA256 = hash
	}
	if _, err := boardSnapshotToModel(snap); err == nil {
		t.Fatal("legacy dump without copper/shape must stay refused; production gate was weakened")
	}
}

func TestPublicBoardToSolverFixture(t *testing.T) {
	snap := fixtureSnapshot(t)
	board, err := boardSnapshotToModel(snap)
	if err != nil {
		t.Fatalf("public board to pcbmodel.Board: %v", err)
	}
	again, err := boardSnapshotToModel(fixtureSnapshot(t))
	if err != nil {
		t.Fatal(err)
	}
	left, _ := json.Marshal(board)
	right, _ := json.Marshal(again)
	if string(left) != string(right) {
		t.Fatal("fixture conversion is not deterministic")
	}
	if len(board.Components) == 0 || len(board.Stackup.Copper) != 2 || len(board.Tracks) == 0 || len(board.Vias) == 0 {
		t.Fatalf("unexpected converted board: components=%d layers=%d tracks=%d vias=%d",
			len(board.Components), len(board.Stackup.Copper), len(board.Tracks), len(board.Vias))
	}

	req := fixtureRequest(t, board)
	report, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil {
		t.Fatal(err)
	}
	expect := fixtureExpectation{
		Status: report.Status, MinCandidates: len(report.Candidates),
		RequireIndependentCheck: true,
	}
	if len(report.Candidates) > 0 {
		expect.MovedGroups = report.Candidates[0].Metrics.MovedGroups
		expect.NewVias = report.Candidates[0].Metrics.NewVias
		if err := pcbsolve.Check(context.Background(), board, req, report.Candidates[0]); err != nil {
			t.Fatalf("independent check: %v", err)
		}
	}

	tempRoot := t.TempDir()
	writeFixtureCase(t, filepath.Join(tempRoot, publicFixtureName), board, req, expect)
	if _, err := os.Stat(filepath.Join(tempRoot, publicFixtureName, "board.json")); err != nil {
		t.Fatal(err)
	}
	t.Logf("public board fixture baseline: status=%s candidates=%d tracks=%d vias=%d",
		report.Status, len(report.Candidates), len(board.Tracks), len(board.Vias))

	// 显式授权后把夹具写回仓库，供 pcb layout eval / TestFileCases 使用。
	if os.Getenv(publicFixtureWrite) == "1" {
		dir := filepath.Join("..", "..", "pkg", "pcbsolve", "testdata", publicFixtureName)
		writeFixtureCase(t, dir, board, req, expect)
		t.Logf("wrote committed fixture to %s", dir)
	}
}

func writeFixtureCase(t *testing.T, dir string, board pcbmodel.Board, req pcbsolve.Request, expect fixtureExpectation) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]any{
		"board.json":   board,
		"request.json": req,
		"expect.json":  expect,
	} {
		if err := writeJSONAtomic(filepath.Join(dir, name), value); err != nil {
			t.Fatal(err)
		}
	}
}

// fixtureRequest 从真板自身选一对同层同网络焊盘，不写死坐标或位号。
func fixtureRequest(t *testing.T, board pcbmodel.Board) pcbsolve.Request {
	t.Helper()
	type endpoint struct {
		ref string
		pad pcbmodel.Pad
	}
	byNet := map[string][]endpoint{}
	for _, c := range board.Components {
		for _, p := range c.Pads {
			if p.Net == "" || p.Layer != pcbmodel.LayerTop {
				continue
			}
			byNet[p.Net] = append(byNet[p.Net], endpoint{ref: c.Ref + "." + p.Number, pad: p})
		}
	}
	nets := make([]string, 0, len(byNet))
	for net := range byNet {
		nets = append(nets, net)
	}
	sortStrings(nets)
	for _, net := range nets {
		eps := byNet[net]
		for i := range eps {
			for j := i + 1; j < len(eps); j++ {
				if eps[i].ref == eps[j].ref {
					continue
				}
				d := math.Hypot(eps[i].pad.Center[0]-eps[j].pad.Center[0], eps[i].pad.Center[1]-eps[j].pad.Center[1])
				if d <= 100 || d >= 800 {
					continue
				}
				return pcbsolve.Request{
					SchemaVersion: 1,
					Units:         "mil",
					Layout: pcblayout.Request{
						Groups:        []pcblayout.Group{},
						FixedRefs:     pcbmodel.SortedComponentRefs(board),
						MinGap:        0,
						MaxStates:     100,
						MaxCandidates: 1,
					},
					Routing: pcbsolve.RoutingRequest{
						Demands: []pcbsolve.Demand{{
							ID: "d1", Net: net, From: eps[i].ref, To: eps[j].ref,
							Width: board.Rules.TrackWidthMinimum, Layers: []int{pcbmodel.LayerTop}, MaxVias: 0,
						}},
						Step: 10, MaxDetour: 400, MaxStates: 20000,
					},
					MaxStates:     30000,
					MaxCandidates: 1,
				}
			}
		}
	}
	t.Fatal("no same-layer demand pair found on the public board")
	return pcbsolve.Request{}
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}
