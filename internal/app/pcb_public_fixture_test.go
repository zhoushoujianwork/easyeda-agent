package app

import (
	"context"
	"encoding/json"
	"fmt"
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
// （立创开源硬件平台，硬件设计许可 Apache-2.0）。铜、焊盘、形状、规则、fills/
// poured、板框和语义哈希来源都是真实的；板框由连接器按“唯一闭合环 + 被包含的
// 开放残余”规则从 8 条 outline source 中选出。fixture 省略 `fill:false` 的
// 材料化描边，并对超长 pour 轮廓做有界 RDP 简化，二者都在 partial[] 中记录。
//
// 这不是 live-verified 的设计验收：没有 DRC、保存重载回读或可布通性证明。
// 生产适配器 boardSnapshotToModel 保持 fail-closed；负例测试确认旧的不完整
// dump 仍被拒绝。
const (
	publicFixtureName   = "public-board-easyduck"
	publicFixtureSource = "../../pkg/pcbsolve/testdata/public-board-easyduck/source.json"
	legacyFixtureSource = "testdata/boards/bbclaw-ai-voice-terminal.json"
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

// fixtureSnapshot keeps every live field except unfilled materialized strokes.
// A non-polygon outline is a production regression now that the connector selects
// the unique closed ring, so it fails instead of silently rebuilding an AABB.
func fixtureSnapshot(t *testing.T) *boardSnapshot {
	t.Helper()
	snap := loadSnapshot(t, publicFixtureSource)
	if snap.Outline == nil || snap.Outline.Source != "polygon" || len(snap.Outline.Points) < 3 {
		t.Fatalf("live dump must carry the connector-selected polygon outline; got %+v", snap.Outline)
	}
	if removed, maxDeviation := simplifyPouredContours(snap, 500, 0.05); removed > 0 {
		t.Logf("fixture pour simplification: %d points removed, max deviation %.6f mil", removed, maxDeviation)
		snap.Partial = append(snap.Partial, fmt.Sprintf(
			"fixture: %d materialized-pour contour point(s) simplified at <=0.05 mil max deviation (actual %.6f mil); all copper areas and holes retained",
			removed, maxDeviation))
	}
	if removed := dropUnfilledPouredStrokes(snap); removed > 0 {
		snap.Partial = append(snap.Partial, fmt.Sprintf(
			"fixture: %d unfilled poured thermal stroke(s) omitted; the area-only public board model requires filled copper", removed))
	}
	hash, err := boardSnapshotSemanticSHA256(snap)
	if err != nil {
		t.Fatal(err)
	}
	snap.SemanticSHA256 = hash
	return snap
}

// simplifyPouredContours keeps the committed fixture reviewable. EasyEDA
// materializes a pour as thousands of sampled boundary points; the two large
// planes alone contribute ~138k vertices, which expands to a 13 MB board.json.
// Only contours above minPoints are simplified, with a closed-ring
// Ramer-Douglas-Peucker pass bounded by tolerance. The exact same dump is still
// converted end to end by TestPublicBoardRawDumpConvertsExactly.
func simplifyPouredContours(snap *boardSnapshot, minPoints int, tolerance float64) (removed int, maxDeviation float64) {
	if snap == nil || snap.Copper == nil {
		return 0, 0
	}
	for _, raw := range snap.Copper.Poured {
		poured, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		fills, ok := poured["fills"].([]any)
		if !ok {
			continue
		}
		for _, rawFill := range fills {
			fill, ok := rawFill.(map[string]any)
			if !ok {
				continue
			}
			if filled, known := fill["fill"].(bool); !known || !filled {
				continue
			}
			contours, err := polygonSourceContours(fill["source"])
			if err != nil {
				continue // the production adapter reports the same source failure
			}
			simplified := make([]any, 0, len(contours))
			changed := false
			for _, contour := range contours {
				if len(contour) <= minPoints {
					simplified = append(simplified, contourSource(contour))
					continue
				}
				points, deviation := simplifyClosedContour(contour, tolerance)
				if deviation > maxDeviation {
					maxDeviation = deviation
				}
				removed += len(contour) - len(points)
				if len(points) < len(contour) {
					changed = true
				}
				simplified = append(simplified, contourSource(points))
			}
			if changed {
				fill["source"] = simplified
			}
		}
	}
	return removed, maxDeviation
}

func contourSource(points [][2]float64) []any {
	out := make([]any, 0, 2*len(points)+3)
	out = append(out, points[0][0], points[0][1], "L")
	for _, p := range points[1:] {
		out = append(out, p[0], p[1])
	}
	out = append(out, points[0][0], points[0][1]) // close the ring for polygonSourcePaths
	return out
}

func simplifyClosedContour(points [][2]float64, tolerance float64) ([][2]float64, float64) {
	if len(points) < 4 {
		return points, 0
	}
	ring := make([][2]float64, len(points)+1)
	copy(ring, points)
	ring[len(points)] = points[0]
	keep := make([]bool, len(ring))
	keep[0], keep[len(ring)-1] = true, true
	maxDeviation := 0.0
	type span struct{ first, last int }
	stack := []span{{0, len(ring) - 1}}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		ax, ay := ring[current.first][0], ring[current.first][1]
		zx, zy := ring[current.last][0], ring[current.last][1]
		dx, dy := zx-ax, zy-ay
		length := math.Hypot(dx, dy)
		best, bestIndex := -1.0, -1
		for i := current.first + 1; i < current.last; i++ {
			var distance float64
			if length <= 1e-12 {
				distance = math.Hypot(ring[i][0]-ax, ring[i][1]-ay)
			} else {
				distance = math.Abs(dy*ring[i][0]-dx*ring[i][1]+zx*ay-zy*ax) / length
			}
			if distance > best {
				best, bestIndex = distance, i
			}
		}
		if best <= tolerance || bestIndex < 0 {
			if length > 1e-12 && best > maxDeviation {
				maxDeviation = best
			}
			continue
		}
		keep[bestIndex] = true
		stack = append(stack, span{current.first, bestIndex}, span{bestIndex, current.last})
	}
	out := make([][2]float64, 0, len(points))
	for i := 0; i < len(ring)-1; i++ {
		if keep[i] {
			out = append(out, ring[i])
		}
	}
	return out, maxDeviation
}

// dropUnfilledPouredStrokes removes connector thermal spokes (`fill:false`).
// They are stroked copper, not a filled area, and boardSnapshotToModel models
// filled copper areas only. The count is reported in partial[]; it must never
// be silently dropped.
func dropUnfilledPouredStrokes(snap *boardSnapshot) int {
	if snap.Copper == nil {
		return 0
	}
	kept := make([]any, 0, len(snap.Copper.Poured))
	removed := 0
	for _, raw := range snap.Copper.Poured {
		poured, ok := raw.(map[string]any)
		if !ok {
			kept = append(kept, raw)
			continue
		}
		fills, ok := poured["fills"].([]any)
		if !ok {
			kept = append(kept, raw)
			continue
		}
		keptFills := make([]any, 0, len(fills))
		for _, rawFill := range fills {
			fill, ok := rawFill.(map[string]any)
			if ok {
				if filled, known := fill["fill"].(bool); known && !filled {
					removed++
					continue
				}
			}
			keptFills = append(keptFills, rawFill)
		}
		if len(keptFills) == 0 {
			continue
		}
		copy := make(map[string]any, len(poured))
		for key, value := range poured {
			copy[key] = value
		}
		copy["fills"] = keptFills
		kept = append(kept, copy)
	}
	snap.Copper.Poured = kept
	return removed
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

// TestPublicBoardRawDumpConvertsExactly proves the production adapter handles
// the un-simplified live dump, including the two large materialized pours.
// The committed solver fixture is simplified for reviewability; this test keeps
// the exact filled-copper path covered. Unfilled thermal strokes are the same
// area-only-model omission the fixture records in partial[].
func TestPublicBoardRawDumpConvertsExactly(t *testing.T) {
	snap := loadSnapshot(t, publicFixtureSource)
	if removed := dropUnfilledPouredStrokes(snap); removed == 0 {
		t.Fatal("expected unfilled thermal strokes in the live dump")
	}
	hash, err := boardSnapshotSemanticSHA256(snap)
	if err != nil {
		t.Fatal(err)
	}
	snap.SemanticSHA256 = hash
	board, err := boardSnapshotToModel(snap)
	if err != nil {
		t.Fatal(err)
	}
	if len(board.Regions) != 16 || len(board.Tracks) != 291 || len(board.Vias) != 130 {
		t.Fatalf("raw live dump lost copper: regions=%d tracks=%d vias=%d",
			len(board.Regions), len(board.Tracks), len(board.Vias))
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
