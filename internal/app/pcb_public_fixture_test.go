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
// 输入是仓库已有的立创开源硬件平台真板 dump（`pcb dump` 原样输出）。这些老快照
// 早于 `--include-copper` 与 semanticSha256，且焊盘没有 shape 字段；本文件显式
// 合成这三部分，目的仅是验证「公开板 → pcbmodel.Board fixture」的机械通路。
//
// 合成数据不是现场证据：不能把生成的 fixture 标成 live-verified，也不能据此
// 宣称真板的铜、封装形状或 DRC 已被验证。生产适配器 boardSnapshotToModel 保持
// fail-closed；下面的负例测试确认未经合成的快照仍被拒绝。
const (
	publicFixtureName   = "public-board-bbclaw"
	publicFixtureSource = "testdata/boards/bbclaw-ai-voice-terminal.json"
	publicFixtureWrite  = "EASYEDA_PUBLIC_FIXTURE_WRITE"
)

// fixtureExpectation 与 pcb layout eval 的 expect.json 契约同形。
type fixtureExpectation struct {
	Status                  string `json:"status"`
	MinCandidates           int    `json:"minCandidates"`
	MovedGroups             int    `json:"movedGroups"`
	NewVias                 int    `json:"newVias"`
	RequireIndependentCheck bool   `json:"requireIndependentCheck"`
}

// fixtureSnapshot 读取老 dump 并只补齐 fail-closed 适配器所需的缺失字段。
func fixtureSnapshot(t *testing.T) *boardSnapshot {
	t.Helper()
	raw, err := os.ReadFile(publicFixtureSource)
	if err != nil {
		t.Fatal(err)
	}
	var snap boardSnapshot
	if err := decodeStrict(raw, &snap); err != nil {
		t.Fatal(err)
	}
	synthesizeLegacyDump(&snap)
	return &snap
}

// synthesizeLegacyDump 补齐三部分 fixture-only 数据，不修改生产适配器：
//   - 焊盘 shape：老 dump 只有 width/height，合成 RECT；真实封装形状未知。
//   - copper inventory：老 dump 未抓铜，合成 known-empty；真实板上很可能有铜。
//   - semanticSha256：按快照内容重算，供 fail-closed 身份校验；不是现场抓取哈希。
func synthesizeLegacyDump(snap *boardSnapshot) {
	arcsAvailable := true
	for ci := range snap.Components {
		for pi := range snap.Components[ci].Pads {
			pad := &snap.Components[ci].Pads[pi]
			if pad.Shape == nil && pad.W > 0 && pad.H > 0 {
				pad.Shape = []any{"RECT", pad.W, pad.H, 0.0}
			}
		}
	}
	snap.Copper = &boardCopperSnapshot{
		Availability: map[string]string{
			"routing": "available", "vias": "available", "pours": "available",
			"poured": "available", "regions": "available", "fills": "available",
		},
		Lines: []any{}, Arcs: []any{}, Vias: []any{}, Pours: []any{},
		Poured: []any{}, Regions: []any{}, Fills: []any{},
		ArcsAvailable: &arcsAvailable,
	}
	if hash, err := boardSnapshotSemanticSHA256(snap); err == nil {
		snap.SemanticSHA256 = hash
	}
}

func TestLegacyPublicDumpStaysRefused(t *testing.T) {
	raw, err := os.ReadFile(publicFixtureSource)
	if err != nil {
		t.Fatal(err)
	}
	var snap boardSnapshot
	if err := decodeStrict(raw, &snap); err != nil {
		t.Fatal(err)
	}
	if hash, err := boardSnapshotSemanticSHA256(&snap); err == nil {
		snap.SemanticSHA256 = hash
	}
	if _, err := boardSnapshotToModel(&snap); err == nil {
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
	if len(board.Components) == 0 || len(board.Stackup.Copper) != 2 || len(board.Tracks) != 0 {
		t.Fatalf("unexpected converted board: components=%d layers=%d tracks=%d",
			len(board.Components), len(board.Stackup.Copper), len(board.Tracks))
	}

	req := fixtureRequest(t, board)
	expect := fixtureExpectation{
		Status: "pass", MinCandidates: 1, MovedGroups: 0, NewVias: 0,
		RequireIndependentCheck: true,
	}
	report, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != expect.Status || len(report.Candidates) < expect.MinCandidates {
		t.Fatalf("public board fixture did not reach expected baseline: %s/%d (%s)",
			report.Status, len(report.Candidates), report.Reason)
	}
	if expect.RequireIndependentCheck {
		if err := pcbsolve.Check(context.Background(), board, req, report.Candidates[0]); err != nil {
			t.Fatalf("independent check: %v", err)
		}
	}
	if report.Candidates[0].Metrics.MovedGroups != expect.MovedGroups || report.Candidates[0].Metrics.NewVias != expect.NewVias {
		t.Fatalf("metrics differ from expectation: %+v", report.Candidates[0].Metrics)
	}

	tempRoot := t.TempDir()
	writeFixtureCase(t, filepath.Join(tempRoot, publicFixtureName), board, req, expect)
	if _, err := os.Stat(filepath.Join(tempRoot, publicFixtureName, "board.json")); err != nil {
		t.Fatal(err)
	}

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
