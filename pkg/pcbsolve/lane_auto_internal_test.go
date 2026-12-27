package pcbsolve

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
)

func TestLaneAutoActionsIncludeLayerSwapAndPlanKey(t *testing.T) {
	demands := []Demand{
		{ID: "a", Net: "A", Layers: []int{15, 16}},
		{ID: "b", Net: "B", Layers: []int{15, 16}},
		{ID: "c", Net: "C", Layers: []int{16}},
	}
	cfg := LanePlanConfig{Layers: map[string][]int{"a": {15}, "b": {16}, "c": {16}}}
	usage := map[int]int{15: 1, 16: 2}
	actions := laneAutoActions(demands[0], demands, cfg, usage, nil)
	var swap *laneAutoAction
	for i := range actions {
		if actions[i].Kind == "swap" {
			swap = &actions[i]
		}
		if actions[i].Kind == "swap" && (len(actions[i].Peers) != 1 || actions[i].Peers[0] != "b") {
			t.Fatalf("unexpected swap peer: %+v", actions[i])
		}
	}
	if swap == nil {
		t.Fatalf("missing two-net swap action: %+v", actions)
	}
	if swap.DemandID != "a" || swap.Layer != 16 || swap.PeerLayer != 15 {
		t.Fatalf("swap action = %+v, want a:15<->b:16", swap)
	}
	beforeKey := lanePlanConfigKey(cfg, demands)
	after := applyLaneAutoAction(cfg, *swap)
	if got := after.Layers["a"]; len(got) != 1 || got[0] != 16 {
		t.Fatalf("swap target layers = %v, want [16]", got)
	}
	if got := after.Layers["b"]; len(got) != 1 || got[0] != 15 {
		t.Fatalf("swap peer layers = %v, want [15]", got)
	}
	if lanePlanConfigKey(after, demands) == beforeKey {
		t.Fatal("applying a swap did not change the cached plan key")
	}
	if cfg.Layers["a"][0] != 15 || cfg.Layers["b"][0] != 16 {
		t.Fatalf("applyLaneAutoAction mutated the caller config: %+v", cfg.Layers)
	}
}

func TestLaneAutoTargetsIncludeSameLayerBlockers(t *testing.T) {
	req := Request{Routing: RoutingRequest{Demands: []Demand{
		{ID: "failed", Net: "A", Layers: []int{15}},
		{ID: "blocker", Net: "B", Layers: []int{15, 16}},
		{ID: "other", Net: "C", Layers: []int{1, 2}},
	}}}
	result := LanePlanResult{
		Assigned: 3, Routed: 2,
		Demands: []LanePlanDemand{
			{ID: "failed", Status: "failed"},
			{ID: "blocker", Status: "routed", Routed: true},
			{ID: "other", Status: "routed", Routed: true},
		},
		FailureDetails: []LaneDetailFailure{{
			DemandID: "failed", Reason: "exact-same-layer-conflict", Layer: 15,
			Blockers: []LaneDetailBlocker{{DemandID: "blocker", Net: "B", Layer: 15, Distance: 6.5, SameLayer: true}},
		}},
	}
	targets := laneAutoTargets(req, result)
	if len(targets) != 2 || targets[0] != 1 || targets[1] != 0 {
		t.Fatalf("auto targets = %v, want blocker priority then failed [1 0]", targets)
	}
	guidance := laneAutoFailureGuidance(result)
	if !strings.Contains(guidance, "failed blocked by blocker") || !strings.Contains(guidance, "exact-same-layer-conflict") {
		t.Fatalf("failure guidance = %q", guidance)
	}
	if got := lanePlanFailure(result, len(req.Routing.Demands)); got != "detail-failed:exact-same-layer-conflict" {
		t.Fatalf("attempt failure = %q", got)
	}
	// A failure without blockers must not add unrelated routed demands.
	result.FailureDetails = []LaneDetailFailure{{DemandID: "failed", Reason: "no-path-within-bounds"}}
	targets = laneAutoTargets(req, result)
	if len(targets) != 1 || targets[0] != 0 {
		t.Fatalf("targets without blocker = %v, want [0]", targets)
	}
}

func TestAutoRouteLanePlanPrioritizesBlockerLayerFixture(t *testing.T) {
	dir := filepath.Join("testdata", "lane", "blocker-layer-auto")
	var board pcbmodel.Board
	var req Request
	readLaneJSON(t, filepath.Join(dir, "board.json"), &board)
	readLaneJSON(t, filepath.Join(dir, "request.json"), &req)
	shared := newLaneDetailSharedBases()
	cfg := LanePlanConfig{
		Pitch: 20, ExactFallback: false,
		Layers:      map[string][]int{"dA": {1}, "dB": {1}},
		sharedBases: shared,
	}
	initial, err := RouteLanePlan(context.Background(), board, req, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if initial.Complete || initial.Assigned != 2 || initial.Routed != 1 {
		t.Fatalf("initial fixed-layer plan = %+v, want assigned=2 routed=1 incomplete", initial)
	}
	if len(initial.FailureDetails) != 1 {
		t.Fatalf("initial failureDetails = %+v, want dB conflict", initial.FailureDetails)
	}
	if initial.BranchStates <= 0 || initial.BranchStates > laneDetailDefaultBranchStates || initial.BranchesTruncated {
		t.Fatalf("initial branch states=%d truncated=%t, want 1..%d/false",
			initial.BranchStates, initial.BranchesTruncated, laneDetailDefaultBranchStates)
	}
	if branches := len(initial.FailureDetails[0].Branches); branches > laneDetailMaxBranchRecords {
		t.Fatalf("initial failure branch records=%d exceeds %d", branches, laneDetailMaxBranchRecords)
	}
	failure := initial.FailureDetails[0]
	if failure.DemandID != "dB" || failure.Reason != "exact-same-layer-conflict" {
		t.Fatalf("initial detail failure = %+v", failure)
	}
	blockedBy := false
	for _, blocker := range failure.Blockers {
		if blocker.DemandID == "dA" && blocker.Layer == 1 {
			blockedBy = true
		}
	}
	if !blockedBy {
		t.Fatalf("initial failure lacks L1 dA blocker: %+v", failure.Blockers)
	}
	auto, err := AutoRouteLanePlan(context.Background(), board, req, cfg, 4)
	if err != nil {
		t.Fatal(err)
	}
	if !auto.Final.Complete || !auto.Final.Checked || auto.Final.CheckError != "" || auto.Final.Routed != 2 {
		t.Fatalf("auto blocker priority plan did not complete: final=%+v advice=%s", auto.Final, auto.Advice)
	}
	if auto.Final.BranchStates <= 0 || auto.Final.BranchStates > laneDetailDefaultBranchStates || auto.Final.BranchesTruncated {
		t.Fatalf("auto final branch states=%d truncated=%t, want 1..%d/false",
			auto.Final.BranchStates, auto.Final.BranchesTruncated, laneDetailDefaultBranchStates)
	}
	if len(auto.Attempts) == 0 {
		t.Fatalf("auto plan had no attempts: %+v", auto)
	}
	first := auto.Attempts[0]
	if first.Kind != "relayer" || first.DemandID != "dA" || first.Layer != 2 || first.Failure != "complete" {
		t.Fatalf("first auto attempt = %+v, want blocker dA relayer to L2", first)
	}
	if len(auto.Relayered) != 1 || auto.Relayered[0] != "dA" {
		t.Fatalf("relayered = %v, want [dA]", auto.Relayered)
	}
	hits, misses, size, evictions := shared.stats()
	if hits == 0 || misses == 0 || size == 0 {
		t.Fatalf("Auto did not reuse shared static bases: hits=%d misses=%d size=%d evictions=%d", hits, misses, size, evictions)
	}
	rhits, rmisses, rsize, revictions := shared.reservationStats()
	if rhits == 0 || rmisses == 0 || rsize == 0 {
		t.Fatalf("Auto did not reuse shared reservations: hits=%d misses=%d size=%d evictions=%d", rhits, rmisses, rsize, revictions)
	}
	if ehits, emiss, esize, _ := shared.escapeStats(); ehits == 0 || emiss == 0 || esize == 0 {
		t.Fatalf("Auto did not reuse shared escapes: hits=%d misses=%d size=%d", ehits, emiss, esize)
	}
	if ghits, gmiss, gsize, _ := shared.baseGridStats(); ghits == 0 || gmiss == 0 || gsize == 0 {
		t.Fatalf("Auto did not reuse shared base grids: hits=%d misses=%d size=%d", ghits, gmiss, gsize)
	}
	if bhits, bmiss, bsize, _ := shared.compiledBoardStats(); bhits == 0 || bmiss == 0 || bsize == 0 {
		t.Fatalf("Auto did not reuse compiled board snapshot: hits=%d misses=%d size=%d", bhits, bmiss, bsize)
	}
}
