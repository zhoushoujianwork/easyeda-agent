package pcbsolve_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcblayout"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve"
)

func loadLaneCase(t testing.TB, name string) (pcbmodel.Board, pcbsolve.Request) {
	t.Helper()
	dir := filepath.Join("testdata", "lane", name)
	var board pcbmodel.Board
	var req pcbsolve.Request
	for file, dst := range map[string]any{"board.json": &board, "request.json": &req} {
		raw, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			t.Fatal(err)
		}
	}
	return board, req
}

func TestRouteLanePlanExplicitFourLayerPlanAndExactFallback(t *testing.T) {
	board, req := loadLaneCase(t, "four-layer-wall-eight")
	config := pcbsolve.LanePlanConfig{
		Pitch: 20, Width: 9.84, ExactFallback: true,
		Layers: map[string][]int{
			"d0": {15}, "d1": {15}, "d2": {15}, "d3": {15},
			"d4": {16}, "d5": {16}, "d6": {16}, "d7": {16},
		},
	}
	result, err := pcbsolve.RouteLanePlan(context.Background(), board, req, config)
	if err != nil {
		t.Fatal(err)
	}
	if result.Assigned != 8 || result.Routed != 8 || !result.Checked || !result.Complete || result.CheckError != "" {
		t.Fatalf("lane plan result = %+v", result)
	}
	if len(result.Demands) != 8 || len(result.Routes) != 8 {
		t.Fatalf("lane plan did not emit all demands: %+v", result.Demands)
	}
	for i, demand := range result.Demands {
		want := 15
		if i >= 4 {
			want = 16
		}
		if len(demand.Layers) != 1 || demand.Layers[0] != want || !demand.NoVias || demand.Status != "routed" {
			t.Fatalf("demand %d plan/result = %+v, want layer %d without vias", i, demand, want)
		}
	}
	if len(config.Layers["d0"]) != 1 || config.Layers["d0"][0] != 15 {
		t.Fatalf("route call mutated the caller's plan: %+v", config.Layers)
	}
	nets, err := pcbsolve.BuildLaneFlowNets(board, req.Routing.Demands, config)
	if err != nil || len(nets) != 8 || !nets[0].NoVias || !nets[4].NoVias {
		t.Fatalf("BuildLaneFlowNets = %d nets, err=%v, first=%+v", len(nets), err, nets[0])
	}
}

func TestAutoRouteLanePlanRelayersFailedCrossingDemands(t *testing.T) {
	board, req := loadLaneCase(t, "four-layer-cross-edge-two")
	// Deliberately start with both crossing demands on the same inner layer.
	// The two crossing nets cannot both route there; auto re-layer must move one.
	cfg := pcbsolve.LanePlanConfig{
		Pitch: 20, Width: 9.84, ExactFallback: true,
		Layers: map[string][]int{
			req.Routing.Demands[0].ID: {15}, req.Routing.Demands[1].ID: {15},
		},
	}
	initial, err := pcbsolve.RouteLanePlan(context.Background(), board, req, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if initial.Complete {
		t.Fatalf("single-layer crossing fixture unexpectedly completed: %+v routes=%+v", initial.Demands, initial.Routes)
	}
	result, err := pcbsolve.AutoRouteLanePlan(context.Background(), board, req, cfg, 8)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Final.Complete || !result.Final.Checked || result.Final.CheckError != "" || result.Final.Routed != 2 {
		t.Fatalf("auto lane plan did not complete: final=%+v advice=%s attempts=%+v", result.Final, result.Advice, result.Attempts)
	}
	if len(result.Attempts) == 0 || len(result.Relayered) == 0 {
		t.Fatalf("expected conflict-driven re-layer attempts: %+v", result)
	}
	if result.Capacity == nil || result.Capacity.Conflict == "" {
		t.Fatalf("auto re-layer did not run a paired capacity probe: %+v", result.Capacity)
	}
	if result.Attempts[0].Kind != "relayer" || result.Attempts[0].RemainingBudget != 7 || result.Attempts[0].Failure == "" {
		t.Fatalf("attempt metadata missing: %+v", result.Attempts[0])
	}
	// The result/config must be deterministic across a second call.
	second, err := pcbsolve.AutoRouteLanePlan(context.Background(), board, req, cfg, 8)
	if err != nil || !reflect.DeepEqual(result, second) {
		t.Fatalf("auto lane plan was not deterministic: err=%v\nfirst=%+v\nsecond=%+v", err, result, second)
	}
}

func TestAutoRouteLanePlanUsesBindingCutLayers(t *testing.T) {
	board, req := loadLaneCase(t, "four-layer-wall-capacity-four")
	cfg := pcbsolve.LanePlanConfig{Pitch: 20, Width: 9.84, ExactFallback: false}
	cfg.Layers = map[string][]int{}
	for _, demand := range req.Routing.Demands {
		cfg.Layers[demand.ID] = []int{15}
	}
	result, err := pcbsolve.AutoRouteLanePlan(context.Background(), board, req, cfg, 2)
	if err != nil {
		t.Fatal(err)
	}
	if result.Final.Complete || result.Final.Routed < 2 {
		t.Fatalf("capacity fixture should stay bounded incomplete: final=%+v advice=%s", result.Final, result.Advice)
	}
	hasLayer15 := false
	for _, layer := range result.CutLayers {
		if layer == 15 {
			hasLayer15 = true
		}
	}
	if !hasLayer15 || len(result.Attempts) == 0 {
		t.Fatalf("expected layer-15 cut guidance and attempts: cutLayers=%v attempts=%+v", result.CutLayers, result.Attempts)
	}
	if result.Capacity == nil || result.Capacity.Conflict != "cell-capacity" {
		t.Fatalf("expected cell-capacity paired probe conflict: %+v", result.Capacity)
	}
	// The first move must leave the binding-cut layer 15 for another allowed layer.
	if result.Attempts[0].Layer == 15 {
		t.Fatalf("cut-layer 15 was tried before other layers: %+v", result.Attempts[0])
	}
	// With two attempts and two failed demands the round-robin schedule must
	// allocate one trial to each target instead of starving the second.
	if len(result.Attempts) == 2 && result.Attempts[0].DemandID == result.Attempts[1].DemandID {
		t.Fatalf("attempt budget was not shared across failed demands: %+v", result.Attempts)
	}
}

func TestRouteLanePlanCanceledContextIsBoundedIncomplete(t *testing.T) {
	board, req := loadLaneCase(t, "four-layer-wall-eight")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cfg := pcbsolve.LanePlanConfig{Pitch: 20, Width: 9.84, ExactFallback: true}
	plan, err := pcbsolve.RouteLanePlan(ctx, board, req, cfg)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("RouteLanePlan canceled err = %v, want context.Canceled", err)
	}
	if !plan.Incomplete || plan.Complete || plan.Checked || plan.Reason == "" || len(plan.Demands) != len(req.Routing.Demands) {
		t.Fatalf("canceled lane plan was not a bounded incomplete result: %+v", plan)
	}
	for _, demand := range plan.Demands {
		if demand.Status != "incomplete" {
			t.Fatalf("canceled demand status = %q, want incomplete: %+v", demand.Status, demand)
		}
	}
	auto, autoErr := pcbsolve.AutoRouteLanePlan(ctx, board, req, cfg, 4)
	if !errors.Is(autoErr, context.Canceled) {
		t.Fatalf("AutoRouteLanePlan canceled err = %v, want context.Canceled", autoErr)
	}
	if !auto.Final.Incomplete || auto.Advice == "" {
		t.Fatalf("canceled auto lane plan did not return bounded partial: %+v", auto)
	}
}

func TestRouteLanePlanIsDeterministicWithParallelOrders(t *testing.T) {
	board, req := loadLaneCase(t, "four-layer-turn-six")
	cfg := pcbsolve.LanePlanConfig{Pitch: 20, Width: 9.84, ExactFallback: true}
	first, err := pcbsolve.RouteLanePlan(context.Background(), board, req, cfg)
	if err != nil || !first.Complete {
		t.Fatalf("first lane plan: %+v err=%v", first, err)
	}
	second, err := pcbsolve.RouteLanePlan(context.Background(), board, req, cfg)
	if err != nil || !second.Complete {
		t.Fatalf("second lane plan: %+v err=%v", second, err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("parallel lane detail was not deterministic:\nfirst=%+v\nsecond=%+v", first, second)
	}
}

func BenchmarkRouteLanePlanFourLayerCrossTen(b *testing.B) {
	board, req := loadLaneCase(b, "four-layer-cross-ten")
	cfg := pcbsolve.LanePlanConfig{Pitch: 20, Width: 9.84, ExactFallback: true}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		result, err := pcbsolve.RouteLanePlan(context.Background(), board, req, cfg)
		if err != nil || !result.Complete {
			b.Fatalf("lane plan failed: err=%v complete=%t routed=%d", err, result.Complete, result.Routed)
		}
	}
}

func BenchmarkRouteLanePlanFourLayerCrossTenStages(b *testing.B) {
	board, req := loadLaneCase(b, "four-layer-cross-ten")
	cfg := pcbsolve.LanePlanConfig{Pitch: 20, Width: 9.84, ExactFallback: true}
	b.Run("build", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := pcbsolve.BuildLaneFlowNets(board, req.Routing.Demands, cfg); err != nil {
				b.Fatal(err)
			}
		}
	})
	assignment := pcbsolve.LaneAssign(board, pcbsolve.LaneFlowRequest{Pitch: 20, Width: 9.84, Nets: mustLaneNets(b, board, req, cfg)}, pcbsolve.LaneAssignOptions{})
	b.Run("assign", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			result := pcbsolve.LaneAssign(board, pcbsolve.LaneFlowRequest{Pitch: 20, Width: 9.84, Nets: mustLaneNets(b, board, req, cfg)}, pcbsolve.LaneAssignOptions{})
			if result.Flow != len(req.Routing.Demands) {
				b.Fatalf("flow=%d", result.Flow)
			}
		}
	})
	b.Run("detail", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			result := pcbsolve.LaneDetailEmit(context.Background(), board, req.Routing, assignment, pcbsolve.LaneDetailOptions{Pitch: 20, ExactFallback: true})
			if len(result.Routes) != len(req.Routing.Demands) {
				b.Fatalf("routes=%d failed=%v", len(result.Routes), result.Failed)
			}
		}
	})
}

func mustLaneNets(t testing.TB, board pcbmodel.Board, req pcbsolve.Request, cfg pcbsolve.LanePlanConfig) []pcbsolve.LaneFlowNet {
	t.Helper()
	nets, err := pcbsolve.BuildLaneFlowNets(board, req.Routing.Demands, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return nets
}

func TestLaneMaxFlowCutCellsCarryLayerAndCapacityReport(t *testing.T) {
	board, req := loadLaneCase(t, "four-layer-wall-capacity-four")
	cfg := pcbsolve.LanePlanConfig{Pitch: 20, Width: 9.84}
	nets, err := pcbsolve.BuildLaneFlowNets(board, req.Routing.Demands, cfg)
	if err != nil {
		t.Fatal(err)
	}
	result := pcbsolve.LaneMaxFlow(board, pcbsolve.LaneFlowRequest{Pitch: 20, Width: 9.84, Nets: nets})
	if result.MaxFlow >= len(req.Routing.Demands) {
		t.Fatalf("capacity fixture unexpectedly has flow %d/%d", result.MaxFlow, len(req.Routing.Demands))
	}
	if len(result.CutCells) == 0 || len(result.CutCells) != len(result.Cut) {
		t.Fatalf("cut cells missing or mismatched: points=%d cells=%+v", len(result.Cut), result.CutCells)
	}
	layerSet := map[int]bool{}
	for _, cell := range result.CutCells {
		if cell.Layer != 1 && cell.Layer != 15 && cell.Layer != 16 && cell.Layer != 2 {
			t.Fatalf("cut cell has unknown layer: %+v", cell)
		}
		layerSet[cell.Layer] = true
	}
	if len(layerSet) == 0 {
		t.Fatalf("cut cells carry no layer information: %+v", result.CutCells)
	}
	// A compact 2-layer bottleneck gives a non-pass fixed-layout diagnosis with
	// a layer-aware capacity cut in the report.
	board, req = loadLaneCase(t, "two-layer-bottleneck-two")
	report, err := pcbsolve.DiagnoseFixedLayout(context.Background(), board, req)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status == pcbsolve.Pass || report.Capacity == nil || len(report.Capacity.Cut) == 0 {
		t.Fatalf("expected capacity cut in non-pass diagnosis: status=%s capacity=%+v", report.Status, report.Capacity)
	}
	if report.Capacity.MaxFlow != report.Capacity.PairedFlow || report.Capacity.PairedFlow > report.Capacity.UnionMaxFlow {
		t.Fatalf("capacity union/paired fields inconsistent: %+v", report.Capacity)
	}
	for _, cell := range report.Capacity.Cut {
		if cell.Layer != 1 && cell.Layer != 2 {
			t.Fatalf("capacity cut lost layer information: %+v", cell)
		}
	}
}

func TestRouteLanePlanValidation(t *testing.T) {
	board, req := loadLaneCase(t, "four-layer-wall-eight")
	if _, err := pcbsolve.RouteLanePlan(context.Background(), board, req, pcbsolve.LanePlanConfig{
		Pitch: 20, Width: 9.84, Layers: map[string][]int{"unknown": {15}},
	}); err == nil || !strings.Contains(err.Error(), "unknown demand") {
		t.Fatalf("unknown demand accepted: %v", err)
	}
	if _, err := pcbsolve.RouteLanePlan(context.Background(), board, req, pcbsolve.LanePlanConfig{
		Pitch: 20, Width: 9.84, Layers: map[string][]int{"d0": {99}},
	}); err == nil || !strings.Contains(err.Error(), "not in its request layers") {
		t.Fatalf("unallowed layer accepted: %v", err)
	}
	if _, err := pcbsolve.RouteLanePlan(context.Background(), board, req, pcbsolve.LanePlanConfig{
		Pitch: 20, Width: 9.84, NoVias: []string{"missing"},
	}); err == nil || !strings.Contains(err.Error(), "unknown demand") {
		t.Fatalf("unknown noVias demand accepted: %v", err)
	}
	if _, err := pcbsolve.RouteLanePlan(context.Background(), board, req, pcbsolve.LanePlanConfig{
		Pitch: 0, Width: 9.84,
	}); err == nil || !strings.Contains(err.Error(), "pitch") {
		t.Fatalf("zero pitch accepted: %v", err)
	}
	req.Layout.Groups = []pcblayout.Group{{ID: "g", Refs: []string{"U1"}, AnchorRef: "U1", Offsets: []pcblayout.Offset{{}}}}
	req.Layout.FixedRefs = nil
	if _, err := pcbsolve.RouteLanePlan(context.Background(), board, req, pcbsolve.LanePlanConfig{
		Pitch: 20, Width: 9.84,
	}); err == nil || !strings.Contains(err.Error(), "fixed placement") {
		t.Fatalf("movable groups accepted: %v", err)
	}
}

func TestRouteLanePlanReportsStructuredFailureDetails(t *testing.T) {
	board, req := loadLaneCase(t, "four-layer-wall-capacity-four")
	cfg := pcbsolve.LanePlanConfig{Pitch: 20, Width: 9.84, ExactFallback: false}
	result, err := pcbsolve.RouteLanePlan(context.Background(), board, req, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if result.Complete || result.Checked && result.CheckError == "" {
		t.Fatalf("capacity fixture unexpectedly passed: %+v", result)
	}
	if len(result.FailureDetails) == 0 {
		t.Fatalf("non-passing lane plan omitted failureDetails: failed=%v demands=%+v", result.Failed, result.Demands)
	}
	seen := map[string]bool{}
	for _, failure := range result.FailureDetails {
		if failure.DemandID == "" || failure.Reason == "" {
			t.Fatalf("incomplete failure detail: %+v", failure)
		}
		seen[failure.DemandID] = true
	}
	for _, demand := range result.Demands {
		if demand.Status == "failed" && !seen[demand.ID] {
			t.Fatalf("failed demand %s lacks structured failure detail: demands=%+v details=%+v", demand.ID, result.Demands, result.FailureDetails)
		}
	}
}
