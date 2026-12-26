package pcbsolve

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcblayout"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

func TestLaneGuideChamferVariants(t *testing.T) {
	path := []LaneCell{
		{Layer: 1, Point: pcbmodel.Point{0, 0}},
		{Layer: 1, Point: pcbmodel.Point{20, 0}},
		{Layer: 1, Point: pcbmodel.Point{40, 0}},
		{Layer: 1, Point: pcbmodel.Point{40, 20}},
	}
	variants := laneGuideVariants(path, 1, 0, len(path), 10)
	if len(variants) != 2 {
		t.Fatalf("guide variants = %d, want chamfered+raw: %v", len(variants), variants)
	}
	raw := variants[1]
	if len(raw) != 4 || raw[2] != (pcbmodel.Point{40, 0}) {
		t.Fatalf("raw guide changed: %v", raw)
	}
	shaped := variants[0]
	foundDiagonal := false
	for i := 1; i < len(shaped); i++ {
		dx := shaped[i][0] - shaped[i-1][0]
		dy := shaped[i][1] - shaped[i-1][1]
		if dx != 0 && dy != 0 {
			if dx != 10 || dy != 10 {
				t.Fatalf("chamfer segment = (%v,%v), want 45-degree cut (10,10): %v", dx, dy, shaped)
			}
			foundDiagonal = true
		}
	}
	if !foundDiagonal {
		t.Fatalf("chamfered guide has no 45-degree corner: %v", shaped)
	}
	if got := laneGuideVariants(path, 1, 0, len(path), -1); len(got) != 1 {
		t.Fatalf("disabled chamfer variants = %d, want raw only", len(got))
	}
}

func TestLaneDetailFailureAnnotationAndRipUpOrders(t *testing.T) {
	req := RoutingRequest{Demands: []Demand{
		{ID: "d0", Net: "N0"},
		{ID: "d1", Net: "N1"},
		{ID: "d2", Net: "N2"},
	}}
	selected := map[int]pcbrouting.JointCandidate{
		0: {DemandID: "d0", Routes: []pcbrouting.LayerRoute{{
			ID: "d0", Net: "N0", Layer: 1, Width: 9.84,
			Points: []pcbmodel.Point{{0, 0}, {100, 0}},
		}}},
	}
	path := []LaneCell{
		{Layer: 1, Point: pcbmodel.Point{50, 0}},
		{Layer: 1, Point: pcbmodel.Point{60, 0}},
	}
	failure := annotateLaneFailure(req, selected, 1, path, 20, LaneDetailFailure{
		DemandID: "d1", Reason: "no-path-within-bounds", Layer: 1,
	})
	if failure.Reason != "exact-same-layer-conflict" {
		t.Fatalf("failure reason = %q, want exact-same-layer-conflict", failure.Reason)
	}
	if len(failure.Blockers) != 1 || failure.Blockers[0].DemandID != "d0" ||
		failure.Blockers[0].Layer != 1 || !failure.Blockers[0].SameLayer {
		t.Fatalf("blockers = %+v, want same-layer d0@L1", failure.Blockers)
	}
	summary := laneFailureSummary(failure)
	if !strings.Contains(summary, "exact-same-layer-conflict") || !strings.Contains(summary, "d0@L1") {
		t.Fatalf("failure summary = %q", summary)
	}

	orders := laneDetailRipUpOrders([]int{0, 1, 2}, 1, []int{0}, 2)
	wantFirst := []int{1, 0, 2}
	if len(orders) == 0 || !reflect.DeepEqual(orders[0], wantFirst) {
		t.Fatalf("first rip-up order = %v, want %v (all=%v)", orders, wantFirst, orders)
	}
	wantSingle := []int{1, 0, 2}
	found := false
	for _, order := range orders {
		if reflect.DeepEqual(order, wantSingle) {
			found = true
		}
	}
	if !found {
		t.Fatalf("single-blocker rip-up missing %v: %v", wantSingle, orders)
	}
}

func TestLaneDetailEmptyPathFailureDetail(t *testing.T) {
	board := escapeBoard()
	req := RoutingRequest{Demands: []Demand{{ID: "d0", Net: "N0"}}}
	assignment := LaneAssignment{Paths: [][]LaneCell{{}}}
	emitted := LaneDetailEmit(context.Background(), board, req, assignment, LaneDetailOptions{})
	failure, ok := emitted.FailureDetails[0]
	if !ok || failure.Reason != "empty-lane-path" || failure.DemandID != "d0" {
		t.Fatalf("empty path failure detail = %+v (failed=%v)", failure, emitted.Failed)
	}
	if len(failure.Branches) == 0 || !failure.Branches[0].Selected || failure.Branches[0].Routed != 0 {
		t.Fatalf("empty path failure branch record = %+v", failure.Branches)
	}
	if !strings.Contains(emitted.Failed[0], "empty-lane-path") {
		t.Fatalf("empty path failure summary = %q", emitted.Failed[0])
	}
}

func TestLaneGuideAlternatesAndAvoidCost(t *testing.T) {
	path := []LaneCell{
		{Layer: 1, Point: pcbmodel.Point{0, 0}},
		{Layer: 1, Point: pcbmodel.Point{20, 0}},
		{Layer: 1, Point: pcbmodel.Point{40, 0}},
		{Layer: 1, Point: pcbmodel.Point{40, 20}},
	}
	alternates := laneGuideVariantsFor(path, 1, 0, len(path), 10, true)
	if len(alternates) < 4 {
		t.Fatalf("alternate guide variants = %d, want 3 chamfers + raw: %v", len(alternates), alternates)
	}
	if !samePointSlice(alternates[len(alternates)-1], laneGuide(path, 1, 0, len(path))) {
		t.Fatalf("last alternate guide is not raw guide: %v", alternates)
	}
	avoid := laneAvoidCost([]pcbmodel.Point{{0, 0}, {100, 0}}, 20, 2)
	if avoid == nil {
		t.Fatal("avoid cost missing")
	}
	if got := avoid(pcbmodel.Point{50, 0}); got != 40 {
		t.Fatalf("avoid cost on corridor = %v, want 40", got)
	}
	if got := avoid(pcbmodel.Point{50, 10}); got != 20 {
		t.Fatalf("avoid cost 10 mil away = %v, want 20", got)
	}
	if got := avoid(pcbmodel.Point{50, 30}); got != 0 {
		t.Fatalf("avoid cost far away = %v, want 0", got)
	}
}

func denseLanePath(layer int, coords ...pcbmodel.Point) []LaneCell {
	var out []LaneCell
	appendPoint := func(p pcbmodel.Point) {
		cell := LaneCell{Layer: layer, Point: p}
		if len(out) == 0 || out[len(out)-1].Layer != layer || out[len(out)-1].Point != p {
			out = append(out, cell)
		}
	}
	for i := 1; i < len(coords); i++ {
		a, b := coords[i-1], coords[i]
		dx, dy := b[0]-a[0], b[1]-a[1]
		steps := int(maxFloat(absFloat(dx), absFloat(dy)) / 20.0)
		if steps < 1 {
			steps = 1
		}
		for k := 0; k < steps; k++ {
			t := float64(k) / float64(steps)
			appendPoint(pcbmodel.Point{a[0] + dx*t, a[1] + dy*t})
		}
	}
	if len(coords) > 0 {
		appendPoint(coords[len(coords)-1])
	}
	return out
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func TestLaneDetailBlockerAlternativeRouteFixture(t *testing.T) {
	dir := filepath.Join("testdata", "lane", "blocker-detour-two")
	var board pcbmodel.Board
	var req Request
	readLaneJSON(t, filepath.Join(dir, "board.json"), &board)
	readLaneJSON(t, filepath.Join(dir, "request.json"), &req)
	if err := req.Validate(board); err != nil {
		t.Fatal(err)
	}
	// Both lane paths initially share the single-track upper gap (y=920).
	// dA can detour through the lower gap (y=120) only if its exact route
	// avoids dB's lane/route corridor; dB cannot reach the lower gap within
	// MaxDetour=700 (vertical separation is 800).
	pathA := denseLanePath(1,
		pcbmodel.Point{120, 900}, pcbmodel.Point{120, 920},
		pcbmodel.Point{560, 920}, pcbmodel.Point{560, 100},
		pcbmodel.Point{900, 100},
	)
	pathB := denseLanePath(1,
		pcbmodel.Point{200, 920}, pcbmodel.Point{860, 920},
	)
	assignment := LaneAssignment{Phase: 0, Flow: 2, Paths: [][]LaneCell{pathA, pathB}}
	opts := LaneDetailOptions{Pitch: 20, MaxDetour: 700, MaxStates: 300000, GuideWeight: 0.2, GuideChamfer: 10}
	// Multi-candidate routing offers both routes (upper-gap direct candidate
	// and lower-gap detour) when both are geometrically available.
	openCandidates, openFailure := laneDetailRouteCandidatesWithAvoid(
		context.Background(), board, req.Routing, req.Routing.Demands[0], pathA, nil,
		opts, laneAvoidGuides(pathB), laneDetailAvoidWeight, true, false, 3,
	)
	if len(openCandidates) < 2 || openFailure != nil {
		t.Fatalf("multi-candidate routing returned %d candidates (failure=%+v), want at least 2", len(openCandidates), openFailure)
	}
	// Selected-route avoidance covers the resampled exact route polyline as
	// well as lane corridors.
	bRoute, ok, bFailure := laneDetailRouteDetailed(context.Background(), board, req.Routing, req.Routing.Demands[1], pathB, nil, opts)
	if !ok {
		t.Fatalf("route dB for avoidance check: %+v", bFailure)
	}
	sampled := resampleLaneRoute(bRoute.Routes[0].Points, opts.Pitch, 32)
	avoidCost := combinedAvoidCost([][]pcbmodel.Point{sampled}, opts.Pitch, laneDetailAvoidWeight)
	if len(sampled) == 0 || avoidCost == nil || avoidCost(sampled[len(sampled)/2]) <= 0 {
		t.Fatalf("selected-route avoid cost missing: sampled=%d", len(sampled))
	}
	selectedCandidates, selectedFailure := laneDetailRouteCandidatesWithAvoid(
		context.Background(), board, req.Routing, req.Routing.Demands[0], pathA,
		[]pcbrouting.JointCandidate{bRoute}, opts, laneAvoidGuides(pathB),
		laneDetailAvoidWeight, true, true, 3,
	)
	if len(selectedCandidates) == 0 || selectedFailure != nil {
		t.Fatalf("selected-route avoidance produced %d candidates (failure=%+v)", len(selectedCandidates), selectedFailure)
	}
	// The initial order fails: dA takes the upper gap and blocks dB.
	failed := LaneDetailEmit(context.Background(), board, req.Routing, assignment, LaneDetailOptions{
		Pitch: 20, Orders: [][]int{{0, 1}}, Rounds: 1, ExactFallback: false,
	})
	if len(failed.Routes) >= 2 || len(failed.FailureDetails) == 0 {
		t.Fatalf("initial order unexpectedly succeeded or lacked failure detail: routes=%d failed=%v details=%+v", len(failed.Routes), failed.Failed, failed.FailureDetails)
	}
	failure, ok := failed.FailureDetails[1]
	if !ok || failure.DemandID != "dB" || failure.Reason != "exact-same-layer-conflict" {
		t.Fatalf("dB failure detail = %+v, want exact-same-layer-conflict", failed.FailureDetails)
	}
	foundBlocker := false
	for _, blocker := range failure.Blockers {
		if blocker.DemandID == "dA" && blocker.SameLayer {
			foundBlocker = true
		}
	}
	if !foundBlocker {
		t.Fatalf("dB failure lacks same-layer dA blocker: %+v", failure.Blockers)
	}
	// A second bounded attempt enables the blocker alternative route: dB is
	// routed first through the upper gap and dA detours through the lower gap.
	emitted := LaneDetailEmit(context.Background(), board, req.Routing, assignment, LaneDetailOptions{
		Pitch: 20, Orders: [][]int{{0, 1}}, Rounds: 2, ExactFallback: false,
	})
	if len(emitted.Routes) != 2 || len(emitted.Failed) != 0 {
		t.Fatalf("blocker alternative route did not emit both routes: routes=%d failed=%v", len(emitted.Routes), emitted.Failed)
	}
	candidate := Candidate{
		ID:               "lane-blocker-detour-two",
		BaseSemanticHash: board.SemanticHash,
		RequestHash:      hashRequest(req),
		Board:            board,
		Routes:           emitted.Routes,
		Metrics:          candidateMetrics(pcblayout.Candidate{}, emitted.Routes),
	}
	if err := Check(context.Background(), board, req, candidate); err != nil {
		t.Fatalf("blocker alternative route candidate failed independent Check: %v", err)
	}
}

func TestLaneDetailThreeNetworkCascadeFixture(t *testing.T) {
	dir := filepath.Join("testdata", "lane", "blocker-cascade-three")
	var board pcbmodel.Board
	var req Request
	readLaneJSON(t, filepath.Join(dir, "board.json"), &board)
	readLaneJSON(t, filepath.Join(dir, "request.json"), &req)
	if err := req.Validate(board); err != nil {
		t.Fatal(err)
	}
	// dA initially uses the upper gap and blocks dB; alternative candidates
	// include the middle gap (which blocks dC) and the lower gap (which leaves
	// both dB and dC a route).
	pathA := denseLanePath(1,
		pcbmodel.Point{120, 760}, pcbmodel.Point{120, 920},
		pcbmodel.Point{660, 920}, pcbmodel.Point{660, 100},
		pcbmodel.Point{1100, 100})
	pathB := denseLanePath(1, pcbmodel.Point{200, 920}, pcbmodel.Point{1100, 920})
	pathC := denseLanePath(1, pcbmodel.Point{200, 520}, pcbmodel.Point{1100, 520})
	assignment := LaneAssignment{Phase: 0, Flow: 3, Paths: [][]LaneCell{pathA, pathB, pathC}}
	opts := LaneDetailOptions{
		Pitch: 20, MaxDetour: 300, MaxStates: 300000,
		Orders: [][]int{{0, 1, 2}}, Rounds: 1, ExactFallback: false,
		MaxBranchStates: 32, MaxBranchRecords: 16,
	}
	failed := LaneDetailEmit(context.Background(), board, req.Routing, assignment, opts)
	if len(failed.Routes) >= 3 {
		t.Fatalf("initial order unexpectedly routed all demands: %v", failed.Failed)
	}
	failure, ok := failed.FailureDetails[1]
	if !ok || failure.DemandID != "dB" || failure.Reason != "exact-same-layer-conflict" {
		t.Fatalf("initial dB failure detail = %+v", failed.FailureDetails)
	}
	foundBlocker := false
	for _, blocker := range failure.Blockers {
		if blocker.DemandID == "dA" {
			foundBlocker = true
		}
	}
	if !foundBlocker {
		t.Fatalf("initial dB failure lacks dA blocker: %+v", failure.Blockers)
	}
	// Confirm multi-candidate routing offers at least two alternating dA routes
	// after dB's upper-gap route is selected.
	routeOpts := LaneDetailOptions{Pitch: 20, MaxDetour: 300, MaxStates: 300000, GuideWeight: 0.2, GuideChamfer: 10}
	bRoute, ok, bFailure := laneDetailRouteDetailed(context.Background(), board, req.Routing, req.Routing.Demands[1], pathB, nil, routeOpts)
	if !ok {
		t.Fatalf("route dB: %+v", bFailure)
	}
	candidates, candidateFailure := laneDetailRouteCandidatesWithAvoid(
		context.Background(), board, req.Routing, req.Routing.Demands[0], pathA,
		[]pcbrouting.JointCandidate{bRoute}, routeOpts, laneAvoidGuides(pathB),
		laneDetailAvoidWeight, true, true, 3,
	)
	if len(candidates) < 2 || candidateFailure != nil {
		t.Fatalf("dA cascade candidates = %d (failure=%+v), want at least 2", len(candidates), candidateFailure)
	}
	// Failed-net/subsequent-demand bounded branching is also enabled in
	// alternate attempts (secondary candidate count = 2).
	secondary, secondaryFailure := laneDetailRouteCandidatesWithAvoid(
		context.Background(), board, req.Routing, req.Routing.Demands[0], pathA, nil,
		routeOpts, nil, laneDetailAvoidWeight, true, false, laneDetailSecondaryCandidates,
	)
	if len(secondary) < 2 || secondaryFailure != nil {
		t.Fatalf("secondary bounded candidates = %d (failure=%+v), want at least 2", len(secondary), secondaryFailure)
	}
	// When a later demand keeps failing, branch scores and attempted candidates
	// are recorded, with the best partial branch marked selected.
	badAssignment := assignment
	badAssignment.Paths = [][]LaneCell{pathA, pathB, nil}
	_, badFailed, badFailures := laneDetailOrderDetailedWithAvoid(
		context.Background(), board, req.Routing, badAssignment, []int{1, 0, 2}, routeOpts,
		map[int][]laneDetailAvoid{0: laneAvoidGuides(pathB)}, true, true,
	)
	if len(badFailed) != 1 || badFailed[0] != 2 {
		t.Fatalf("bad cascade failed list = %v, want [2]", badFailed)
	}
	badFailure := badFailures[2]
	if len(badFailure.Branches) < 2 {
		t.Fatalf("bad cascade branch records = %+v, want multiple candidate attempts", badFailure.Branches)
	}
	selectedBranches := 0
	multiCandidateBranch := false
	for _, branch := range badFailure.Branches {
		if branch.Selected {
			selectedBranches++
		}
		if branch.DemandID == "dA" && branch.Candidate >= 1 && branch.Score != 0 {
			multiCandidateBranch = true
		}
	}
	if selectedBranches == 0 || !multiCandidateBranch {
		t.Fatalf("bad cascade branch records missing selection/score: %+v", badFailure.Branches)
	}
	capOpts := routeOpts
	capOpts.MaxBranchRecords = 1
	capOpts.MaxBranchStates = 32
	_, _, cappedFailures := laneDetailOrderDetailedWithAvoid(
		context.Background(), board, req.Routing, badAssignment, []int{1, 0, 2}, capOpts,
		map[int][]laneDetailAvoid{0: laneAvoidGuides(pathB)}, true, true,
	)
	cappedFailure := cappedFailures[2]
	if len(cappedFailure.Branches) > 1 || !cappedFailure.BranchesTruncated {
		t.Fatalf("branches record limit not enforced: branches=%d truncated=%t",
			len(cappedFailure.Branches), cappedFailure.BranchesTruncated)
	}
	// First candidate blocks dC while a later candidate leaves dC routable.
	_, firstCOK, _ := laneDetailRouteDetailedWithAvoid(
		context.Background(), board, req.Routing, req.Routing.Demands[2], pathC,
		[]pcbrouting.JointCandidate{bRoute, candidates[0]}, routeOpts, nil,
		laneDetailAvoidWeight, true, true,
	)
	if firstCOK {
		t.Fatal("first dA cascade candidate unexpectedly left dC routable")
	}
	alternateCOK := false
	for _, alternate := range candidates[1:] {
		if _, ok, _ := laneDetailRouteDetailedWithAvoid(
			context.Background(), board, req.Routing, req.Routing.Demands[2], pathC,
			[]pcbrouting.JointCandidate{bRoute, alternate}, routeOpts, nil,
			laneDetailAvoidWeight, true, true,
		); ok {
			alternateCOK = true
			break
		}
	}
	if !alternateCOK {
		t.Fatal("no later dA cascade candidate left dC routable")
	}
	// Recursive branching must skip the first dA candidate that blocks dC and
	// accept the second candidate; all three exact routes must pass Check.
	opts.Rounds = 2
	emitted := LaneDetailEmit(context.Background(), board, req.Routing, assignment, opts)
	if len(emitted.Routes) != 3 || len(emitted.Failed) != 0 {
		t.Fatalf("cascade blocker recursion emitted %d routes (failed=%v details=%+v), want 3", len(emitted.Routes), emitted.Failed, emitted.FailureDetails)
	}
	if emitted.BranchStates <= 0 || emitted.BranchStates > opts.MaxBranchStates || emitted.BranchesTruncated {
		t.Fatalf("cascade success branch states=%d truncated=%t, want 1..%d/false",
			emitted.BranchStates, emitted.BranchesTruncated, opts.MaxBranchStates)
	}
	// A one-state global branch budget must stop the recursion at dB and mark
	// the failure as branch-budget/truncated instead of exploring candidates.
	limited := opts
	limited.Rounds = 1
	limited.MaxBranchStates = 1
	limited.MaxBranchRecords = 4
	partial := LaneDetailEmit(context.Background(), board, req.Routing, assignment, limited)
	if !partial.BranchesTruncated || partial.BranchStates > 1 {
		t.Fatalf("limited branch budget states=%d truncated=%t, want <=1/true",
			partial.BranchStates, partial.BranchesTruncated)
	}
	limitedFailure, ok := partial.FailureDetails[1]
	if !ok || !limitedFailure.BranchBudgetExhausted || !limitedFailure.BranchesTruncated || limitedFailure.Reason != "branch-budget" {
		t.Fatalf("limited branch failure detail = %+v", partial.FailureDetails)
	}
	prunedBranch := false
	for _, branch := range limitedFailure.Branches {
		if branch.Pruned && branch.PruneReason == "branch-budget" {
			prunedBranch = true
		}
	}
	if !prunedBranch {
		t.Fatalf("limited branch failure lacks pruned branch-budget record: %+v", limitedFailure.Branches)
	}
	// A one-solve trajectory budget must stop after the first exact route and
	// report solve-budget rather than silently falling back to another solve.
	solveLimited := opts
	solveLimited.Rounds = 1
	solveLimited.MaxRouteSolves = 1
	solveLimited.MaxBranchRecords = 8
	solveEmitted := LaneDetailEmit(context.Background(), board, req.Routing, assignment, solveLimited)
	if !solveEmitted.SolveBudgetExhausted || solveEmitted.StateBudgetExhausted || !solveEmitted.BranchesTruncated || solveEmitted.RouteSolves > 1 {
		t.Fatalf("solve budget result = %+v, want solve-budget/exhausted/truncated/solves<=1", solveEmitted)
	}
	solveFailure, ok := solveEmitted.FailureDetails[1]
	if !ok || solveFailure.Reason != "solve-budget" || !solveFailure.SolveBudgetExhausted || solveFailure.StateBudgetExhausted {
		t.Fatalf("solve-budget failure detail = %+v", solveEmitted.FailureDetails)
	}
	// A small accumulated state budget must clip each SolveCost and stop the
	// trajectory with state-budget accounting.
	stateLimited := opts
	stateLimited.Rounds = 1
	stateLimited.MaxSolveStates = 1000
	stateLimited.MaxBranchRecords = 8
	stateEmitted := LaneDetailEmit(context.Background(), board, req.Routing, assignment, stateLimited)
	if !stateEmitted.StateBudgetExhausted || stateEmitted.SolveBudgetExhausted || !stateEmitted.BranchesTruncated || stateEmitted.SolveStates > 1000 {
		t.Fatalf("state budget result = %+v, want state-budget/exhausted/truncated/states<=1000", stateEmitted)
	}
	stateFailureFound := false
	for _, detail := range stateEmitted.FailureDetails {
		if detail.Reason == "state-budget" && detail.StateBudgetExhausted {
			stateFailureFound = true
		}
	}
	if !stateFailureFound {
		t.Fatalf("state-budget failure detail missing: %+v", stateEmitted.FailureDetails)
	}
	candidate := Candidate{
		ID:               "lane-blocker-cascade-three",
		BaseSemanticHash: board.SemanticHash,
		RequestHash:      hashRequest(req),
		Board:            board,
		Routes:           emitted.Routes,
		Metrics:          candidateMetrics(pcblayout.Candidate{}, emitted.Routes),
	}
	if err := Check(context.Background(), board, req, candidate); err != nil {
		t.Fatalf("cascade recursion candidate failed independent Check: %v", err)
	}
}

func TestLaneDetailRouteCacheReusesCandidates(t *testing.T) {
	dir := filepath.Join("testdata", "lane", "blocker-detour-two")
	var board pcbmodel.Board
	var req Request
	readLaneJSON(t, filepath.Join(dir, "board.json"), &board)
	readLaneJSON(t, filepath.Join(dir, "request.json"), &req)
	pathA := denseLanePath(1,
		pcbmodel.Point{120, 900}, pcbmodel.Point{120, 920},
		pcbmodel.Point{560, 920}, pcbmodel.Point{560, 100},
		pcbmodel.Point{900, 100},
	)
	pathB := denseLanePath(1, pcbmodel.Point{200, 920}, pcbmodel.Point{860, 920})
	cache := newLaneDetailRouteCache()
	opts := LaneDetailOptions{
		Pitch: 20, MaxDetour: 700, MaxStates: 300000,
		GuideWeight: 0.2, GuideChamfer: 10, routeCache: cache,
	}
	avoids := laneAvoidGuides(pathB)
	first, firstFail := laneDetailRouteCandidatesWithAvoid(
		context.Background(), board, req.Routing, req.Routing.Demands[0], pathA, nil,
		opts, avoids, laneDetailAvoidWeight, true, false, 3,
	)
	second, secondFail := laneDetailRouteCandidatesWithAvoid(
		context.Background(), board, req.Routing, req.Routing.Demands[0], pathA, nil,
		opts, avoids, laneDetailAvoidWeight, true, false, 3,
	)
	if len(first) == 0 || firstFail != nil || secondFail != nil {
		t.Fatalf("cached candidate routing failed: first=%d firstFail=%+v secondFail=%+v", len(first), firstFail, secondFail)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("cache changed candidates:\nfirst=%+v\nsecond=%+v", first, second)
	}
	if cache.misses != 1 || cache.hits < 1 {
		t.Fatalf("cache stats hits=%d misses=%d, want >=1/1", cache.hits, cache.misses)
	}
}

func TestLaneDetailRouteCachePrecomputedKey(t *testing.T) {
	dir := filepath.Join("testdata", "lane", "blocker-detour-two")
	var board pcbmodel.Board
	var req Request
	readLaneJSON(t, filepath.Join(dir, "board.json"), &board)
	readLaneJSON(t, filepath.Join(dir, "request.json"), &req)
	pathA := denseLanePath(1,
		pcbmodel.Point{120, 900}, pcbmodel.Point{120, 920},
		pcbmodel.Point{560, 920}, pcbmodel.Point{560, 100},
		pcbmodel.Point{900, 100},
	)
	pathB := denseLanePath(1, pcbmodel.Point{200, 920}, pcbmodel.Point{860, 920})
	assignment := LaneAssignment{Paths: [][]LaneCell{pathA, pathB}}
	cache := newLaneDetailRouteCache()
	opts := LaneDetailOptions{
		Pitch: 20, MaxDetour: 700, MaxStates: 300000,
		GuideWeight: 0.2, GuideChamfer: 10, routeCache: cache,
	}
	opts.keyState = newLaneDetailKeyState(board, req.Routing, assignment, opts)
	d := req.Routing.Demands[0]
	avoids := laneAvoidGuides(pathB)
	opts.avoidKeyTags = map[string]string{d.ID: laneAvoidListKey(avoids)}
	opts.selectedHash = laneHash{}
	opts.selectedHashSet = true
	first, firstFail := laneDetailRouteCandidatesWithAvoid(
		context.Background(), board, req.Routing, d, pathA, nil,
		opts, avoids, laneDetailAvoidWeight, true, false, 3,
	)
	second, secondFail := laneDetailRouteCandidatesWithAvoid(
		context.Background(), board, req.Routing, d, pathA, nil,
		opts, avoids, laneDetailAvoidWeight, true, false, 3,
	)
	if len(first) == 0 || firstFail != nil || secondFail != nil {
		t.Fatalf("precomputed-key cache routing failed: first=%d failures=%+v/%+v", len(first), firstFail, secondFail)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("precomputed-key cache changed candidates: %+v vs %+v", first, second)
	}
	if cache.misses != 1 || cache.hits < 1 {
		t.Fatalf("precomputed-key cache stats hits=%d misses=%d, want >=1/1", cache.hits, cache.misses)
	}
	// Returned candidates must not alias cached slices.
	second[0].Routes[0].Points[0] = pcbmodel.Point{-1, -1}
	third, thirdFail := laneDetailRouteCandidatesWithAvoid(
		context.Background(), board, req.Routing, d, pathA, nil,
		opts, avoids, laneDetailAvoidWeight, true, false, 3,
	)
	if thirdFail != nil || len(third) == 0 || third[0].Routes[0].Points[0] == (pcbmodel.Point{-1, -1}) {
		t.Fatalf("cache returned aliased candidate data: %+v fail=%+v", third, thirdFail)
	}
	base := laneDetailRouteCacheKey(board, req.Routing, d, pathA, nil, opts, avoids, laneDetailAvoidWeight, true, false, 3)
	variants := []struct {
		name string
		key  string
	}{
		{"avoidWeight", laneDetailRouteCacheKey(board, req.Routing, d, pathA, nil, opts, avoids, laneDetailAvoidWeight*2, true, false, 3)},
		{"maxCandidates", laneDetailRouteCacheKey(board, req.Routing, d, pathA, nil, opts, avoids, laneDetailAvoidWeight, true, false, 2)},
		{"alternateGuides", laneDetailRouteCacheKey(board, req.Routing, d, pathA, nil, opts, avoids, laneDetailAvoidWeight, false, false, 3)},
	}
	changedOpts := opts
	changedOpts.GuideChamfer = 7
	variants = append(variants, struct {
		name string
		key  string
	}{"guideChamfer", laneDetailRouteCacheKey(board, req.Routing, d, pathA, nil, changedOpts, avoids, laneDetailAvoidWeight, true, false, 3)})
	changedOpts = opts
	changedOpts.selectedHash = xorLaneHash(opts.selectedHash, laneCandidateHash(first[0]))
	variants = append(variants, struct {
		name string
		key  string
	}{"selectedHash", laneDetailRouteCacheKey(board, req.Routing, d, pathA, nil, changedOpts, avoids, laneDetailAvoidWeight, true, false, 3)})
	for _, variant := range variants {
		if variant.key == base {
			t.Fatalf("cache key did not change for %s", variant.name)
		}
	}
}

func TestLaneDetailCandidateBestFirstOrder(t *testing.T) {
	dir := filepath.Join("testdata", "lane", "blocker-detour-two")
	var board pcbmodel.Board
	var req Request
	readLaneJSON(t, filepath.Join(dir, "board.json"), &board)
	readLaneJSON(t, filepath.Join(dir, "request.json"), &req)
	pathA := denseLanePath(1,
		pcbmodel.Point{120, 900}, pcbmodel.Point{120, 920},
		pcbmodel.Point{560, 920}, pcbmodel.Point{560, 100},
		pcbmodel.Point{900, 100},
	)
	pathB := denseLanePath(1, pcbmodel.Point{200, 920}, pcbmodel.Point{860, 920})
	opts := LaneDetailOptions{
		Pitch: 20, MaxDetour: 700, MaxStates: 300000,
		GuideWeight: 0.2, GuideChamfer: 10,
	}
	avoids := laneAvoidGuides(pathB)
	candidates, failure := laneDetailRouteCandidatesWithAvoid(
		context.Background(), board, req.Routing, req.Routing.Demands[0], pathA, nil,
		opts, avoids, laneDetailAvoidWeight, true, false, 3,
	)
	if len(candidates) < 2 || failure != nil {
		t.Fatalf("candidates=%d failure=%+v, want >=2 candidates", len(candidates), failure)
	}
	order := laneDetailCandidateOrder(candidates, pathA, avoids, opts.Pitch)
	if len(order) != len(candidates) {
		t.Fatalf("order=%v, want permutation of %d candidates", order, len(candidates))
	}
	seen := make([]bool, len(candidates))
	prev := -1.0
	for _, index := range order {
		if index < 0 || index >= len(candidates) || seen[index] {
			t.Fatalf("order=%v is not a permutation", order)
		}
		seen[index] = true
		priority := laneDetailCandidatePriority(pathA, candidates[index], avoids, opts.Pitch)
		if priority < prev {
			t.Fatalf("order=%v not best-first: priority %.3f after %.3f", order, priority, prev)
		}
		prev = priority
	}
}

func TestLaneDetailGeometryMemoReuseAndIsolation(t *testing.T) {
	dir := filepath.Join("testdata", "lane", "blocker-detour-two")
	var board pcbmodel.Board
	var req Request
	readLaneJSON(t, filepath.Join(dir, "board.json"), &board)
	readLaneJSON(t, filepath.Join(dir, "request.json"), &req)
	pathA := denseLanePath(1,
		pcbmodel.Point{120, 900}, pcbmodel.Point{120, 920},
		pcbmodel.Point{560, 920}, pcbmodel.Point{560, 100},
		pcbmodel.Point{900, 100},
	)
	pathB := denseLanePath(1, pcbmodel.Point{200, 920}, pcbmodel.Point{860, 920})
	assignment := LaneAssignment{Paths: [][]LaneCell{pathA, pathB}}
	opts := LaneDetailOptions{
		Pitch: 20, MaxDetour: 700, MaxStates: 300000,
		GuideWeight: 0.2, GuideChamfer: 10,
	}
	opts.keyState = newLaneDetailKeyState(board, req.Routing, assignment, opts)
	d := req.Routing.Demands[0]
	demandTag := opts.keyState.demandPaths[d.ID]
	memo := newLaneDetailGeometryMemo()

	guides1 := memo.guideVariants(demandTag, pathA, 1, 0, len(pathA), 10, true)
	guides2 := memo.guideVariants(demandTag, pathA, 1, 0, len(pathA), 10, true)
	if !reflect.DeepEqual(guides1, guides2) || memo.guideHits != 1 || memo.guideMisses != 1 {
		t.Fatalf("guide memo reuse = hits %d misses %d guides=%v", memo.guideHits, memo.guideMisses, guides1)
	}
	guides3 := memo.guideVariants(demandTag, pathA, 1, 0, len(pathA), 10, false)
	if reflect.DeepEqual(guides1, guides3) || memo.guideMisses != 2 {
		t.Fatalf("guide memo alternate/chamfer isolation failed: misses=%d", memo.guideMisses)
	}

	clear1 := memo.segmentClear(board, d, 1, nil, demandTag, laneHash{})
	clear2 := memo.segmentClear(board, d, 1, nil, demandTag, laneHash{})
	if clear1 == nil || clear2 == nil || memo.clearHits != 1 || memo.clearMisses != 1 {
		t.Fatalf("clear memo reuse = hits %d misses %d", memo.clearHits, memo.clearMisses)
	}
	var otherHash laneHash
	otherHash[0] = 1
	memo.segmentClear(board, d, 1, nil, demandTag, otherHash)
	memo.segmentClear(board, d, 1, nil, demandTag+"-other", laneHash{})
	memo.segmentClear(board, d, 2, nil, demandTag, laneHash{})
	if memo.clearMisses != 4 {
		t.Fatalf("clear memo keys collided across selected/demand/layer: misses=%d", memo.clearMisses)
	}

	selected := []pcbrouting.JointCandidate{{
		DemandID: "blk",
		Routes: []pcbrouting.LayerRoute{{
			ID: "blk", Net: "NB", Layer: 1, Width: 8,
			Points: []pcbmodel.Point{{200, 920}, {860, 920}},
		}},
	}}
	selHash := hashSelectedCandidates(selected)
	groups1 := memo.selectedAvoidGroups(selected, selHash, 20)
	groups2 := memo.selectedAvoidGroups(selected, selHash, 20)
	if !reflect.DeepEqual(groups1, groups2) || memo.avoidHits != 1 || memo.avoidMisses != 1 {
		t.Fatalf("selected-avoid memo reuse = hits %d misses %d", memo.avoidHits, memo.avoidMisses)
	}
	wantSampled := resampleLaneRoute(selected[0].Routes[0].Points, 20, 32)
	if len(groups1[1]) != 1 || !reflect.DeepEqual(groups1[1][0], wantSampled) {
		t.Fatalf("selected-avoid memo changed resample: %v", groups1)
	}
	memo.selectedAvoidGroups(selected, selHash, 10)
	if memo.avoidMisses != 2 {
		t.Fatalf("selected-avoid memo ignored pitch: misses=%d", memo.avoidMisses)
	}

	entries := []laneDetailSelectedEntry{{index: 0, cand: selected[0]}}
	memo.blockers = newLaneBoundedMap[laneDetailBlockerKey, []LaneDetailBlocker](laneDetailDefaultGeometryEntries)
	blockers1 := memo.blockerDetails(req.Routing, entries, pathB, 1, 20, demandTag, selHash)
	blockers2 := memo.blockerDetails(req.Routing, entries, pathB, 1, 20, demandTag, selHash)
	if len(blockers1) == 0 || !reflect.DeepEqual(blockers1, blockers2) || memo.blockerHits != 1 || memo.blockerMisses != 1 {
		t.Fatalf("blocker memo reuse = hits %d misses %d blockers=%+v", memo.blockerHits, memo.blockerMisses, blockers1)
	}
	blockers1[0].DemandID = "tampered"
	blockers3 := memo.blockerDetails(req.Routing, entries, pathB, 1, 20, demandTag, selHash)
	if blockers3[0].DemandID == "tampered" {
		t.Fatalf("blocker memo returned aliased slice: %+v", blockers3)
	}
	memo.blockerDetails(req.Routing, entries, pathB, 2, 20, demandTag, selHash)
	if memo.blockerMisses != 2 {
		t.Fatalf("blocker memo ignored layer: misses=%d", memo.blockerMisses)
	}

	via1 := memo.viaLegalSites(board, d, req.Routing, nil, demandTag, 0, pcbmodel.Point{120, 800}, pcbmodel.Point{120, 900}, 20, laneHash{})
	via2 := memo.viaLegalSites(board, d, req.Routing, nil, demandTag, 0, pcbmodel.Point{120, 800}, pcbmodel.Point{120, 900}, 20, laneHash{})
	if !reflect.DeepEqual(via1, via2) || memo.viaHits != 1 || memo.viaMisses != 1 {
		t.Fatalf("via memo reuse = hits %d misses %d", memo.viaHits, memo.viaMisses)
	}
	memo.viaLegalSites(board, d, req.Routing, selected, demandTag, 0, pcbmodel.Point{120, 800}, pcbmodel.Point{120, 900}, 20, selHash)
	if memo.viaMisses != 2 {
		t.Fatalf("via memo ignored selected hash: misses=%d", memo.viaMisses)
	}
}

func TestLaneDetailGeometryMemoInRouteCandidates(t *testing.T) {
	dir := filepath.Join("testdata", "lane", "blocker-detour-two")
	var board pcbmodel.Board
	var req Request
	readLaneJSON(t, filepath.Join(dir, "board.json"), &board)
	readLaneJSON(t, filepath.Join(dir, "request.json"), &req)
	pathA := denseLanePath(1,
		pcbmodel.Point{120, 900}, pcbmodel.Point{120, 920},
		pcbmodel.Point{560, 920}, pcbmodel.Point{560, 100},
		pcbmodel.Point{900, 100},
	)
	pathB := denseLanePath(1, pcbmodel.Point{200, 920}, pcbmodel.Point{860, 920})
	assignment := LaneAssignment{Paths: [][]LaneCell{pathA, pathB}}
	memo := newLaneDetailGeometryMemo()
	opts := LaneDetailOptions{
		Pitch: 20, MaxDetour: 700, MaxStates: 300000,
		GuideWeight: 0.2, GuideChamfer: 10, geom: memo,
	}
	opts.keyState = newLaneDetailKeyState(board, req.Routing, assignment, opts)
	bRoute, ok, bFailure := laneDetailRouteDetailed(context.Background(), board, req.Routing, req.Routing.Demands[1], pathB, nil, opts)
	if !ok {
		t.Fatalf("route dB: %+v", bFailure)
	}
	avoids := laneAvoidGuides(pathB)
	first, firstFail := laneDetailRouteCandidatesWithAvoid(
		context.Background(), board, req.Routing, req.Routing.Demands[0], pathA,
		[]pcbrouting.JointCandidate{bRoute}, opts, avoids, laneDetailAvoidWeight, true, true, 3,
	)
	second, secondFail := laneDetailRouteCandidatesWithAvoid(
		context.Background(), board, req.Routing, req.Routing.Demands[0], pathA,
		[]pcbrouting.JointCandidate{bRoute}, opts, avoids, laneDetailAvoidWeight, true, true, 3,
	)
	if len(first) < 2 || firstFail != nil || secondFail != nil {
		t.Fatalf("memoized route candidates first=%d failures=%+v/%+v", len(first), firstFail, secondFail)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("memoized route candidates diverged: %+v vs %+v", first, second)
	}
	if memo.guideHits == 0 || memo.clearHits == 0 || memo.avoidHits == 0 {
		t.Fatalf("geometry memo not reused in route candidates: guides=%d/%d clears=%d/%d avoid=%d/%d",
			memo.guideHits, memo.guideMisses, memo.clearHits, memo.clearMisses, memo.avoidHits, memo.avoidMisses)
	}
	// An exhausted solve budget must stop mode exploration immediately and be
	// recorded by the early-stop counter.
	exhausted := newLaneDetailBudget(32, 1, 0)
	exhausted.solveExhausted = true
	budgetOpts := opts
	budgetOpts.solveBudget = exhausted
	beforeStops := memo.earlyStops
	if _, failure := laneDetailRouteCandidatesWithAvoid(
		context.Background(), board, req.Routing, req.Routing.Demands[0], pathA,
		nil, budgetOpts, avoids, laneDetailAvoidWeight, true, true, 3,
	); failure == nil || failure.Reason != "solve-budget" {
		t.Fatalf("exhausted solve budget failure = %+v", failure)
	}
	if memo.earlyStops != beforeStops+1 {
		t.Fatalf("early stop counter = %d, want %d", memo.earlyStops, beforeStops+1)
	}
}

func TestLaneDetailRouteModeDedupAndStopReasons(t *testing.T) {
	guides := [][]pcbmodel.Point{{{0, 0}, {100, 0}}, {{0, 0}, {0, 100}}}
	groups := [][]pcbmodel.Point{{{0, 50}, {100, 50}}}
	base := laneDetailRouteModeKeyFor(guides, nil, 0, laneDetailRouteMode{0, 0.2, 2})
	same := laneDetailRouteModeKeyFor(guides, nil, 0, laneDetailRouteMode{0, 0.2, 7.5})
	if base != same {
		t.Fatalf("empty avoid groups did not collapse avoid weight: %+v vs %+v", base, same)
	}
	zeroGuide1 := laneDetailRouteModeKeyFor(guides, groups, 0, laneDetailRouteMode{0, 0, 2})
	zeroGuide2 := laneDetailRouteModeKeyFor(guides, groups, 0, laneDetailRouteMode{1, 0, 2})
	if zeroGuide1 != zeroGuide2 {
		t.Fatalf("zero guide weight did not collapse guide index: %+v vs %+v", zeroGuide1, zeroGuide2)
	}
	positive := laneDetailRouteModeKeyFor(guides, groups, 0, laneDetailRouteMode{0, 0.2, 2})
	if positive == laneDetailRouteModeKeyFor(guides, groups, 0, laneDetailRouteMode{0, 0.2, 1}) {
		t.Fatal("avoid weight change did not change key")
	}
	if positive == laneDetailRouteModeKeyFor(guides, groups, 0, laneDetailRouteMode{1, 0.2, 2}) {
		t.Fatal("guide index change did not change key")
	}
	if positive == laneDetailRouteModeKeyFor(guides, groups, 1, laneDetailRouteMode{0, 0.2, 2}) {
		t.Fatal("diversify change did not change key")
	}
	if positive == laneDetailRouteModeKeyFor(guides, nil, 0, laneDetailRouteMode{0, 0.2, 2}) {
		t.Fatal("groups presence did not change key")
	}
	if positive == zeroGuide1 {
		t.Fatal("guide weight change did not change key")
	}

	for _, reason := range []string{"no-path-within-bounds", "state-budget", "grid-limit"} {
		if !laneDetailRouteReasonStopsLeg(reason, nil) {
			t.Fatalf("reason %q should stop leg", reason)
		}
	}
	for _, reason := range []string{"exact-same-layer-conflict", "exact-route-failed", ""} {
		if laneDetailRouteReasonStopsLeg(reason, nil) {
			t.Fatalf("reason %q unexpectedly stopped leg", reason)
		}
	}
	exhausted := newLaneDetailBudget(32, 1, 0)
	exhausted.solveExhausted = true
	if !laneDetailRouteReasonStopsLeg("exact-route-failed", exhausted) {
		t.Fatal("exhausted budget did not stop leg")
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if !laneDetailRouteErrorStopsLeg(canceled, context.Canceled, nil) {
		t.Fatal("canceled context did not stop leg")
	}
	if laneDetailRouteErrorStopsLeg(context.Background(), errors.New("route failed"), nil) {
		t.Fatal("generic error unexpectedly stopped leg")
	}
	if !laneDetailRouteErrorStopsLeg(context.Background(), context.DeadlineExceeded, nil) {
		t.Fatal("deadline error did not stop leg")
	}
}

func TestLaneDetailChoicePathSnapshot(t *testing.T) {
	cand0 := pcbrouting.JointCandidate{DemandID: "d0"}
	cand1 := pcbrouting.JointCandidate{DemandID: "d1"}
	cand2 := pcbrouting.JointCandidate{DemandID: "d2"}
	head := &laneDetailChoice{demand: 2, cand: cand2}
	head = &laneDetailChoice{demand: 0, cand: cand0, prev: head}
	head = &laneDetailChoice{demand: 1, cand: cand1, prev: head}
	entries := laneDetailChoiceEntries(head)
	if len(entries) != 3 || entries[0].index != 0 || entries[1].index != 1 || entries[2].index != 2 {
		t.Fatalf("choice entries not sorted by demand index: %+v", entries)
	}
	routes := laneDetailChoiceRoutes(head)
	if len(routes) != 3 || routes[0].DemandID != "d0" || routes[1].DemandID != "d1" || routes[2].DemandID != "d2" {
		t.Fatalf("choice routes not sorted by demand index: %+v", routes)
	}
	selected := laneDetailChoiceMap(head)
	if len(selected) != 3 || selected[0].DemandID != "d0" || selected[2].DemandID != "d2" {
		t.Fatalf("choice map = %+v", selected)
	}
	selected[0] = pcbrouting.JointCandidate{DemandID: "mutated"}
	if laneDetailChoiceRoutes(head)[0].DemandID != "d0" {
		t.Fatal("choice snapshot aliases returned map")
	}
	if !laneDetailChoiceHas(head, 1) || laneDetailChoiceHas(head, 3) {
		t.Fatal("choice membership lookup wrong")
	}
}

func TestLaneDetailCacheBoundsAndBaseSplit(t *testing.T) {
	memo := newLaneDetailGeometryMemoLimit(2)
	path := denseLanePath(1, pcbmodel.Point{0, 0}, pcbmodel.Point{40, 0})
	for i := 0; i < 3; i++ {
		_ = memo.guideVariants("d", path, 1, 0, len(path), float64(10+i), false)
	}
	if memo.guides.size() > 2 || memo.guides.evictions == 0 {
		t.Fatalf("geometry memo guide table not bounded: size=%d evictions=%d", memo.guides.size(), memo.guides.evictions)
	}
	board := directRouteBoard()
	d := Demand{ID: "D", Net: "A", Width: 8, Layers: []int{1}, MaxVias: 2}
	base1 := memo.clearBase(board, d, 1, "tag")
	base2 := memo.clearBase(board, d, 1, "tag")
	if base1 != base2 || memo.baseHits != 1 || memo.baseMisses != 1 {
		t.Fatalf("static clear base not reused across selected sets: hits=%d misses=%d", memo.baseHits, memo.baseMisses)
	}
	selected := []pcbrouting.JointCandidate{{
		DemandID: "S",
		Routes: []pcbrouting.LayerRoute{{
			ID: "S1", Net: "B", Layer: 1, Width: 8,
			Points: []pcbmodel.Point{{10, 10}, {100, 10}},
		}},
	}}
	selHash := hashSelectedCandidates(selected)
	r0 := memo.selectedReservation(base1, d, nil, "tag", 1, laneHash{})
	r1 := memo.selectedReservation(base1, d, selected, "tag", 1, selHash)
	r2 := memo.selectedReservation(base1, d, selected, "tag", 1, selHash)
	if r0 == nil || r1 == nil || r1 != r2 || memo.reserveHits != 1 || memo.reserveMisses != 2 {
		t.Fatalf("selected reservation memo reuse failed: hits=%d misses=%d", memo.reserveHits, memo.reserveMisses)
	}
	memo2 := newLaneDetailGeometryMemoLimit(8)
	clear1 := memo2.segmentClear(board, d, 1, nil, "tag", laneHash{})
	clear2 := memo2.segmentClear(board, d, 1, selected, "tag", selHash)
	if clear1 == nil || clear2 == nil || memo2.baseMisses != 1 || memo2.baseHits != 1 || memo2.reserveMisses != 2 {
		t.Fatalf("clear snapshot split counters: base hits=%d misses=%d reserve hits=%d misses=%d",
			memo2.baseHits, memo2.baseMisses, memo2.reserveHits, memo2.reserveMisses)
	}
	// Clears on identical selected hash still hit the composed closure.
	_ = memo2.segmentClear(board, d, 1, selected, "tag", selHash)
	if memo2.clearHits != 1 || memo2.clearMisses != 2 {
		t.Fatalf("composed clear memo hits=%d misses=%d", memo2.clearHits, memo2.clearMisses)
	}
	// A bounded geometry map evicts the oldest entry deterministically.
	if memo.guides.evictions == 0 {
		t.Fatal("bounded geometry map did not evict")
	}
	// Route cache is bounded too, and the oldest key is evicted first.
	cache := newLaneDetailRouteCacheLimit(2)
	cache.put(laneHash{1}, nil, nil)
	cache.put(laneHash{2}, nil, nil)
	if _, _, ok := cache.get(laneHash{1}); !ok {
		t.Fatal("route cache lost live oldest entry before eviction")
	}
	cache.put(laneHash{3}, nil, nil)
	if cache.entries.size() != 2 || cache.evictionCount() != 1 {
		t.Fatalf("route cache not bounded: size=%d evictions=%d", cache.entries.size(), cache.evictionCount())
	}
	if _, _, ok := cache.get(laneHash{1}); ok {
		t.Fatal("route cache did not evict oldest key a")
	}
	if _, _, ok := cache.get(laneHash{2}); !ok {
		t.Fatal("route cache unexpectedly evicted key b")
	}
	if cache.misses != 1 || cache.hits != 2 {
		t.Fatalf("route cache counts hits=%d misses=%d, want 2/1", cache.hits, cache.misses)
	}
}

func TestLaneDetailSharedBasesAcrossTrajectories(t *testing.T) {
	shared := newLaneDetailSharedBasesLimit(2)
	board := directRouteBoard()
	d := Demand{ID: "D", Net: "A", Width: 8, Layers: []int{1}, MaxVias: 2}
	memoA := newLaneDetailGeometryMemo()
	memoA.sharedBases = shared
	memoB := newLaneDetailGeometryMemo()
	memoB.sharedBases = shared
	baseA := memoA.clearBase(board, d, 1, "tagA")
	baseB := memoB.clearBase(board, d, 1, "tagB")
	if baseA == nil || baseA != baseB {
		t.Fatalf("static clear base not shared across trajectories: %p vs %p", baseA, baseB)
	}
	hits, misses, size, evictions := shared.stats()
	if hits != 1 || misses != 1 || size != 1 || evictions != 0 {
		t.Fatalf("shared base stats = hits=%d misses=%d size=%d evictions=%d, want 1/1/1/0", hits, misses, size, evictions)
	}
	d2 := d
	d2.Net = "B"
	baseC := memoB.clearBase(board, d2, 1, "tagC")
	baseL2 := memoB.clearBase(board, d, 2, "tagD")
	if baseC == baseA || baseL2 == baseA {
		t.Fatal("shared base key ignored demand geometry or layer")
	}
	hits, misses, size, evictions = shared.stats()
	if misses != 3 || size != 2 || evictions != 1 {
		t.Fatalf("shared base bound stats = hits=%d misses=%d size=%d evictions=%d, want 1/3/2/1", hits, misses, size, evictions)
	}
	// The evicted oldest demand/layer base is rebuilt on the next request from
	// another trajectory that does not hold it in its local memo.
	memoC := newLaneDetailGeometryMemo()
	memoC.sharedBases = shared
	_ = memoC.clearBase(board, d, 1, "tagE")
	if _, misses2, _, evictions2 := shared.stats(); misses2 != 4 || evictions2 != 2 {
		t.Fatalf("evicted shared base was not rebuilt: misses=%d evictions=%d", misses2, evictions2)
	}
}

func TestLaneDetailCandidateMetaCacheReuse(t *testing.T) {
	dir := filepath.Join("testdata", "lane", "blocker-detour-two")
	var board pcbmodel.Board
	var req Request
	readLaneJSON(t, filepath.Join(dir, "board.json"), &board)
	readLaneJSON(t, filepath.Join(dir, "request.json"), &req)
	pathA := denseLanePath(1,
		pcbmodel.Point{120, 900}, pcbmodel.Point{120, 920},
		pcbmodel.Point{560, 920}, pcbmodel.Point{560, 100},
		pcbmodel.Point{900, 100},
	)
	pathB := denseLanePath(1, pcbmodel.Point{200, 920}, pcbmodel.Point{860, 920})
	assignment := LaneAssignment{Paths: [][]LaneCell{pathA, pathB}}
	cache := newLaneDetailRouteCache()
	opts := LaneDetailOptions{
		Pitch: 20, MaxDetour: 700, MaxStates: 300000,
		GuideWeight: 0.2, GuideChamfer: 10, routeCache: cache,
	}
	opts.keyState = newLaneDetailKeyState(board, req.Routing, assignment, opts)
	d := req.Routing.Demands[0]
	avoids := laneAvoidGuides(pathB)
	opts.avoidKeyTags = map[string]string{d.ID: laneAvoidListKey(avoids)}
	opts.selectedHash = laneHash{}
	opts.selectedHashSet = true
	first, firstMetas, firstFail := laneDetailRouteCandidatesWithAvoidMeta(
		context.Background(), board, req.Routing, d, pathA, nil,
		opts, avoids, laneDetailAvoidWeight, true, false, 3,
	)
	second, secondMetas, secondFail := laneDetailRouteCandidatesWithAvoidMeta(
		context.Background(), board, req.Routing, d, pathA, nil,
		opts, avoids, laneDetailAvoidWeight, true, false, 3,
	)
	if len(first) < 2 || firstFail != nil || secondFail != nil {
		t.Fatalf("meta cache fixture candidates=%d failures=%+v/%+v", len(first), firstFail, secondFail)
	}
	if !reflect.DeepEqual(first, second) || !reflect.DeepEqual(firstMetas, secondMetas) {
		t.Fatalf("meta cache changed result:\nmetas %+v vs %+v", firstMetas, secondMetas)
	}
	wantMetas := laneDetailCandidateMetas(first, pathA, avoids, opts.Pitch)
	if !reflect.DeepEqual(firstMetas, wantMetas) {
		t.Fatalf("cached metas = %+v, want %+v", firstMetas, wantMetas)
	}
	for _, meta := range firstMetas {
		if meta.index < 0 || meta.index >= len(first) ||
			meta.hash != laneCandidateHash(first[meta.index]) ||
			meta.layer != laneDetailCandidateLayer(first[meta.index]) {
			t.Fatalf("bad candidate meta %+v", meta)
		}
	}
	if cache.misses != 1 || cache.hits < 1 {
		t.Fatalf("meta cache stats hits=%d misses=%d, want >=1/1", cache.hits, cache.misses)
	}
	secondMetas[0].priority = -999
	_, thirdMetas, _ := laneDetailRouteCandidatesWithAvoidMeta(
		context.Background(), board, req.Routing, d, pathA, nil,
		opts, avoids, laneDetailAvoidWeight, true, false, 3,
	)
	if thirdMetas[0].priority == -999 {
		t.Fatal("cached candidate meta slice aliased caller mutation")
	}
}

func TestLaneDetailGuideAndAvoidCostCaches(t *testing.T) {
	pitch := 20.0
	guides := [][]pcbmodel.Point{
		{{0, 0}, {10, 0}, {20, 0}},
		{{0, 10}, {20, 10}},
	}
	points := []pcbmodel.Point{{0, 0}, {5, 0}, {15, 10}, {30, 30}, {-5, 10}}
	guideCache := newLaneDetailGuideCostCache(guides, pitch)
	avoidCache := newLaneDetailAvoidCostCache(guides, pitch)
	for _, weight := range []float64{0, 0.2, 2, 8} {
		for i, guide := range guides {
			cached := guideCache.cost(i, weight)
			direct := laneGuideCost(guide, pitch, weight)
			if cached == nil || direct == nil {
				t.Fatalf("guide cache[%d] weight=%v nil: cached=%v direct=%v", i, weight, cached == nil, direct == nil)
			}
			for _, p := range points {
				if got, want := cached(p), direct(p); got != want {
					t.Fatalf("guide cost[%d] w=%v at %v = %v, want %v", i, weight, p, got, want)
				}
			}
		}
		cachedAvoid := avoidCache.cost(weight)
		directAvoid := combinedAvoidCost(guides, pitch, weight)
		if (cachedAvoid == nil) != (directAvoid == nil) {
			t.Fatalf("avoid cache weight=%v nil mismatch", weight)
		}
		if cachedAvoid != nil {
			for _, p := range points {
				if got, want := cachedAvoid(p), directAvoid(p); got != want {
					t.Fatalf("avoid cost w=%v at %v = %v, want %v", weight, p, got, want)
				}
			}
		}
	}
	guideHits, avoidHits := 0, 0
	for _, memo := range guideCache.memos {
		guideHits += memo.hits
	}
	for _, memo := range avoidCache.memos {
		avoidHits += memo.hits
	}
	if guideHits == 0 || avoidHits == 0 {
		t.Fatalf("base cost memo not reused across modes: guideHits=%d avoidHits=%d", guideHits, avoidHits)
	}
	if newLaneDetailGuideCostCache(nil, pitch).cost(0, 1) != nil {
		t.Fatal("empty guide cache returned non-nil cost")
	}
	if newLaneDetailAvoidCostCache([][]pcbmodel.Point{nil, {}}, pitch).cost(2) != nil {
		t.Fatal("empty avoid groups returned non-nil cost")
	}
	var grow [][]pcbmodel.Point
	dyn := newLaneDetailAvoidCostCache(grow, pitch)
	if dyn.cost(8) != nil {
		t.Fatal("empty dynamic avoid cache returned non-nil cost")
	}
	grow = append(grow, []pcbmodel.Point{{0, 0}, {10, 0}})
	dyn.sync(grow)
	cached8 := dyn.cost(8)
	if cached8 == nil {
		t.Fatal("dynamic avoid cache did not grow to first group")
	}
	for _, p := range points {
		_ = cached8(p)
	}
	grow = append(grow, []pcbmodel.Point{{0, 10}, {10, 10}})
	dyn.sync(grow)
	cached := dyn.cost(4)
	direct := combinedAvoidCost(grow, pitch, 4)
	for _, p := range points {
		if got, want := cached(p), direct(p); got != want {
			t.Fatalf("grown avoid cost at %v = %v, want %v", p, got, want)
		}
	}
	totalHits := 0
	for _, memo := range dyn.memos {
		totalHits += memo.hits
	}
	if totalHits == 0 || dyn.memos[0].hits == 0 {
		t.Fatalf("grown avoid memo had no cross-weight hits: total=%d firstHits=%d", totalHits, dyn.memos[0].hits)
	}
}

func TestLaneDetailSharedReservationAcrossTrajectories(t *testing.T) {
	shared := newLaneDetailSharedBasesLimits(4, 2)
	board := directRouteBoard()
	d := Demand{ID: "D", Net: "A", Width: 8, Layers: []int{1}, MaxVias: 2}
	selected := []pcbrouting.JointCandidate{{
		DemandID: "S",
		Routes: []pcbrouting.LayerRoute{{
			ID: "S1", Net: "B", Layer: 1, Width: 8,
			Points: []pcbmodel.Point{{10, 10}, {100, 10}},
		}},
		Vias: []pcbrouting.RouteVia{{ID: "SV1", Net: "B", At: pcbmodel.Point{50, 10}, Diameter: 12, Drill: 6}},
	}}
	selHash := hashSelectedCandidates(selected)
	memoA := newLaneDetailGeometryMemo()
	memoA.sharedBases = shared
	memoB := newLaneDetailGeometryMemo()
	memoB.sharedBases = shared
	baseA := memoA.clearBase(board, d, 1, "tagA")
	baseB := memoB.clearBase(board, d, 1, "tagB")
	if baseA == nil || baseA != baseB {
		t.Fatal("shared base missing before reservation test")
	}
	resA := memoA.selectedReservation(baseA, d, selected, "tagA", 1, selHash)
	resB := memoB.selectedReservation(baseB, d, selected, "tagB", 1, selHash)
	if resA == nil || resA != resB {
		t.Fatalf("reservation not shared across trajectories: %p vs %p", resA, resB)
	}
	hits, misses, size, evictions := shared.reservationStats()
	if hits != 1 || misses != 1 || size != 1 || evictions != 0 {
		t.Fatalf("shared reservation stats = hits=%d misses=%d size=%d evictions=%d, want 1/1/1/0",
			hits, misses, size, evictions)
	}
	// A different selected set builds a second bounded reservation entry.
	selected2 := []pcbrouting.JointCandidate{{
		DemandID: "S2",
		Routes: []pcbrouting.LayerRoute{{
			ID: "S2", Net: "B", Layer: 1, Width: 8,
			Points: []pcbmodel.Point{{20, 30}, {120, 30}},
		}},
	}}
	hash2 := hashSelectedCandidates(selected2)
	_ = memoB.selectedReservation(baseB, d, selected2, "tagS2", 1, hash2)
	if hits, misses, size, evictions := shared.reservationStats(); hits != 1 || misses != 2 || size != 2 || evictions != 0 {
		t.Fatalf("second shared reservation stats = %d/%d/%d/%d", hits, misses, size, evictions)
	}
	selected3 := []pcbrouting.JointCandidate{{
		DemandID: "S3",
		Routes: []pcbrouting.LayerRoute{{
			ID: "S3", Net: "B", Layer: 1, Width: 8,
			Points: []pcbmodel.Point{{30, 50}, {130, 50}},
		}},
	}}
	_ = memoB.selectedReservation(baseB, d, selected3, "tagS3", 1, hashSelectedCandidates(selected3))
	if hits, misses, size, evictions := shared.reservationStats(); hits != 1 || misses != 3 || size != 2 || evictions != 1 {
		t.Fatalf("bounded shared reservation stats = %d/%d/%d/%d", hits, misses, size, evictions)
	}
}

func TestLaneDetailReservationLayerRelevantCache(t *testing.T) {
	board := directRouteBoard()
	d := Demand{ID: "D", Net: "A", Width: 8, Layers: []int{1, 2}, MaxVias: 2}
	base := buildSegmentClearBase(board, d, 1)
	shared := newLaneDetailSharedBasesLimits(4, 4)
	memo := newLaneDetailGeometryMemo()
	memo.sharedBases = shared
	sel1 := []pcbrouting.JointCandidate{{
		DemandID: "S1",
		Routes: []pcbrouting.LayerRoute{{
			ID: "R1", Net: "B", Layer: 1, Width: 8,
			Points: []pcbmodel.Point{{10, 10}, {100, 10}},
		}},
	}}
	sel2 := []pcbrouting.JointCandidate{
		sel1[0],
		{
			DemandID: "S2",
			Routes: []pcbrouting.LayerRoute{{
				ID: "R2", Net: "C", Layer: 2, Width: 8,
				Points: []pcbmodel.Point{{20, 30}, {120, 30}},
			}},
		},
	}
	r1 := memo.selectedReservation(base, d, sel1, "tag", 1, hashSelectedCandidates(sel1))
	r2 := memo.selectedReservation(base, d, sel2, "tag", 1, hashSelectedCandidates(sel2))
	if r1 == nil || r1 != r2 || memo.reserveHits != 1 || memo.reserveMisses != 1 {
		t.Fatalf("layer-irrelevant selected change rebuilt reservation: hits=%d misses=%d", memo.reserveHits, memo.reserveMisses)
	}
	if hits, misses, size, _ := shared.reservationStats(); hits != 0 || misses != 1 || size != 1 {
		t.Fatalf("shared reservation stats after layer-irrelevant change = %d/%d/%d, want 0/1/1", hits, misses, size)
	}
	sel3 := []pcbrouting.JointCandidate{
		sel1[0],
		{
			DemandID: "S3",
			Vias: []pcbrouting.RouteVia{{
				ID: "V3", Net: "C", At: pcbmodel.Point{40, 20}, Diameter: 12, Drill: 6,
			}},
		},
	}
	r3 := memo.selectedReservation(base, d, sel3, "tag", 1, hashSelectedCandidates(sel3))
	if r3 == nil || r3 == r1 || memo.reserveMisses != 2 {
		t.Fatalf("layer-relevant via change did not rebuild reservation: misses=%d", memo.reserveMisses)
	}
	if hits, misses, size, _ := shared.reservationStats(); hits != 0 || misses != 2 || size != 2 {
		t.Fatalf("shared reservation stats after via change = %d/%d/%d, want 0/2/2", hits, misses, size)
	}
}

func TestLaneDetailSharedEscapeAndBaseGridCaches(t *testing.T) {
	shared := newLaneDetailSharedBases()
	board := directRouteBoard()
	d := Demand{ID: "D", Net: "A", From: "U1.1", To: "J1.1", Width: 8, Layers: []int{1, 2}, MaxVias: 2}
	e1 := escapePortsForDemandCached(shared, board, d, 20, 4)
	e2 := escapePortsForDemandCached(shared, board, d, 20, 4)
	if !reflect.DeepEqual(e1, e2) {
		t.Fatalf("cached escapes differ: %+v vs %+v", e1, e2)
	}
	if hits, misses, size, _ := shared.escapeStats(); hits != 1 || misses != 1 || size != 1 {
		t.Fatalf("escape cache stats = hits=%d misses=%d size=%d, want 1/1/1", hits, misses, size)
	}
	// Mutating returned escape ports must not poison the shared cache.
	if len(e2.From) > 0 && len(e2.From[0].Run) > 0 {
		e2.From[0].Run[0][0] = -9999
	}
	e3 := escapePortsForDemandCached(shared, board, d, 20, 4)
	if len(e3.From) > 0 && len(e3.From[0].Run) > 0 && e3.From[0].Run[0][0] == -9999 {
		t.Fatal("shared escape cache returned aliased Run slice")
	}
	req := LaneFlowRequest{Pitch: 20, Width: 8, Nets: []LaneFlowNet{{Starts: []LaneCell{{Layer: 1, Point: pcbmodel.Point{20, 20}}}, Goals: []LaneCell{{Layer: 1, Point: pcbmodel.Point{180, 180}}}}}, shared: shared}
	g1, ok1 := buildLaneBaseGridContext(context.Background(), board, req)
	g2, ok2 := buildLaneBaseGridContext(context.Background(), board, req)
	if !ok1 || !ok2 || !reflect.DeepEqual(g1, g2) {
		t.Fatalf("shared lane base grid mismatch: ok=%v/%v", ok1, ok2)
	}
	if hits, misses, size, _ := shared.baseGridStats(); hits != 1 || misses != 1 || size != 1 {
		t.Fatalf("base grid cache stats = hits=%d misses=%d size=%d, want 1/1/1", hits, misses, size)
	}
	if hits, misses, size, _ := shared.compiledBoardStats(); misses != 1 || size != 1 || hits == 0 {
		t.Fatalf("compiled board stats = hits=%d misses=%d size=%d", hits, misses, size)
	}
}

func TestLanePointCostMemoTableGrowAndPoolReuse(t *testing.T) {
	points := make([]pcbmodel.Point, 0, 301)
	for y := 0; y < 15; y++ {
		for x := 0; x < 20; x++ {
			points = append(points, pcbmodel.Point{float64(x) * 5, float64(y) * 5})
		}
	}
	points[0] = pcbmodel.Point{math.Copysign(0, -1), 0}
	points = append(points, pcbmodel.Point{0, 0})

	calls := 0
	fn := func(p pcbmodel.Point) float64 {
		calls++
		return p[0]*0.25 + p[1]*0.5 + 1
	}
	memo := newLaneDetailPointCostMemo(fn)
	for _, p := range points {
		if got, want := memo.cost(p), p[0]*0.25+p[1]*0.5+1; got != want {
			t.Fatalf("first cost(%v) = %v, want %v", p, got, want)
		}
	}
	for _, p := range points {
		if got, want := memo.cost(p), p[0]*0.25+p[1]*0.5+1; got != want {
			t.Fatalf("cached cost(%v) = %v, want %v", p, got, want)
		}
	}
	if calls != 300 || memo.calls != len(points)*2 || memo.hits != 302 {
		t.Fatalf("memo counters calls=%d totalCalls=%d hits=%d, want 300/%d/302", calls, memo.calls, memo.hits, len(points)*2)
	}
	memo.release()
	if memo.table != nil {
		t.Fatal("released memo kept table")
	}
	for i := 0; i < 16; i++ {
		memo2 := newLaneDetailPointCostMemo(func(p pcbmodel.Point) float64 { return -1 })
		if got := memo2.cost(points[i%len(points)]); got != -1 {
			t.Fatalf("fresh memo reused stale value %v", got)
		}
		memo2.release()
	}
	for i := 0; i < 16; i++ {
		table := acquireLanePointCostTable()
		if len(table.slots) >= lanePointCostInitialSlots {
			if _, ok := table.lookup(points[i%len(points)]); ok {
				t.Fatal("pooled table retained previous entries")
			}
		}
		releaseLanePointCostTable(table)
	}
}

func TestLaneHasherDeterministicAndFieldSensitive(t *testing.T) {
	candidate := pcbrouting.JointCandidate{
		DemandID: "d0",
		Routes: []pcbrouting.LayerRoute{{
			ID: "d0", Net: "N0", Layer: 1, Width: 9.84,
			Points: []pcbmodel.Point{{0, 0}, {20, 0}, {20, 20}},
		}},
		Vias: []pcbrouting.RouteVia{{
			ID: "d0/via-1", Net: "N0", From: 1, To: 2,
			At: pcbmodel.Point{20, 20}, Diameter: 31.5, Drill: 15.75,
		}},
	}
	base := laneCandidateHash(candidate)
	if base != laneCandidateHash(candidate) {
		t.Fatal("candidate hash is not deterministic")
	}
	if len(laneHashHex(base)) != 32 {
		t.Fatalf("hash hex len = %d, want 32", len(laneHashHex(base)))
	}
	variants := []func(*pcbrouting.JointCandidate){
		func(c *pcbrouting.JointCandidate) { c.DemandID = "d1" },
		func(c *pcbrouting.JointCandidate) { c.Routes[0].ID = "r1" },
		func(c *pcbrouting.JointCandidate) { c.Routes[0].Net = "N1" },
		func(c *pcbrouting.JointCandidate) { c.Routes[0].Layer = 2 },
		func(c *pcbrouting.JointCandidate) { c.Routes[0].Width = 12 },
		func(c *pcbrouting.JointCandidate) { c.Routes[0].Points[1][0] = 21 },
		func(c *pcbrouting.JointCandidate) { c.Vias[0].From = 3 },
		func(c *pcbrouting.JointCandidate) { c.Vias[0].At[1] = 21 },
		func(c *pcbrouting.JointCandidate) { c.Vias[0].Diameter = 10 },
	}
	for i, mutate := range variants {
		changed := candidate
		changed.Routes = append([]pcbrouting.LayerRoute(nil), candidate.Routes...)
		changed.Routes[0].Points = append([]pcbmodel.Point(nil), candidate.Routes[0].Points...)
		changed.Vias = append([]pcbrouting.RouteVia(nil), candidate.Vias...)
		mutate(&changed)
		if laneCandidateHash(changed) == base {
			t.Fatalf("variant %d produced identical hash", i)
		}
	}
}

func TestLaneGuidePointIndexMatchesDirect(t *testing.T) {
	points := []pcbmodel.Point{
		{120, 900}, {120, 880}, {120, 860}, {120, 840}, {120, 820},
		{140, 820}, {160, 820}, {180, 820}, {200, 820}, {220, 820},
		{220, 800}, {220, 780}, {240, 780}, {260, 780}, {280, 760},
	}
	for _, cellSize := range []float64{20, 5, 7.5} {
		index := newLaneGuidePointIndex(points, cellSize)
		if index == nil {
			t.Fatalf("index nil for cell size %v", cellSize)
		}
		direct := func(p pcbmodel.Point) float64 {
			best := math.Inf(1)
			for _, g := range points {
				dx, dy := p[0]-g[0], p[1]-g[1]
				if d := dx*dx + dy*dy; d < best {
					best = d
				}
			}
			return best
		}
		rng := rand.New(rand.NewSource(41))
		for i := 0; i < 500; i++ {
			p := pcbmodel.Point{rng.Float64()*400 - 100, rng.Float64()*400 - 50}
			if got, want := index.nearestSq(p), direct(p); got != want {
				t.Fatalf("nearestSq(%v) cell=%v = %v, want %v", p, cellSize, got, want)
			}
		}
		for _, p := range points {
			if got, want := index.nearestSq(p), 0.0; got != want {
				t.Fatalf("guide point %v distance = %v, want 0", p, got)
			}
		}
	}
	// More than 8 points must use the indexed path in the memoized cache and
	// still match laneGuideCost exactly.
	cache := newLaneDetailGuideCostCache([][]pcbmodel.Point{points}, 20)
	cached := cache.cost(0, 1)
	direct := laneGuideCost(points, 20, 1)
	for dx := -40.0; dx <= 360; dx += 13.5 {
		for dy := -30.0; dy <= 160; dy += 17.25 {
			p := pcbmodel.Point{dx, dy}
			if got, want := cached(p), direct(p); got != want {
				t.Fatalf("cached guide cost(%v) = %v, want %v", p, got, want)
			}
		}
	}
}
