package pcbrouting_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

func jointCandidate(demand, route string, y float64) pcbrouting.JointCandidate {
	return pcbrouting.JointCandidate{DemandID: demand, Routes: []pcbrouting.LayerRoute{{ID: route, Net: demand, Layer: 1, Width: 4, Points: []pcbrouting.Point{{0, y}, {100, y}}}}}
}

func TestSolveJointBacktracksWhenFirstRouteConsumesOnlySharedChannel(t *testing.T) {
	req := pcbrouting.JointRequest{MaxStates: 100, Demands: []pcbrouting.Demand{{ID: "A", Net: "A"}, {ID: "B", Net: "B"}}}
	factory := func(_ context.Context, d pcbrouting.Demand, selected []pcbrouting.JointCandidate, _ int) ([]pcbrouting.JointCandidate, int, string, error) {
		usedNarrow := false
		for _, c := range selected {
			for _, r := range c.Routes {
				usedNarrow = usedNarrow || r.ID == "narrow"
			}
		}
		if d.ID == "A" {
			return []pcbrouting.JointCandidate{jointCandidate("A", "narrow", 50), jointCandidate("A", "wide", 80)}, 2, "", nil
		}
		if usedNarrow {
			return nil, 1, "shared channel occupied", nil
		}
		return []pcbrouting.JointCandidate{jointCandidate("B", "narrow", 50)}, 1, "", nil
	}
	checker := func(_ context.Context, _ pcbrouting.Demand, candidate pcbrouting.JointCandidate, selected []pcbrouting.JointCandidate) error {
		for _, old := range selected {
			if old.Routes[0].ID == candidate.Routes[0].ID {
				return fmt.Errorf("route collision")
			}
		}
		return nil
	}
	result, err := pcbrouting.SolveJoint(context.Background(), req, factory, checker)
	if err != nil || result.Status != pcbrouting.Found || len(result.Selected) != 2 {
		t.Fatalf("joint solve: %+v %v", result, err)
	}
	for _, candidate := range result.Selected {
		if candidate.DemandID == "A" && candidate.Routes[0].ID != "wide" {
			t.Fatalf("solver did not backtrack A: %+v", result)
		}
	}
	if err := pcbrouting.CheckJoint(context.Background(), req, result.Selected, checker); err != nil {
		t.Fatal(err)
	}
}

func TestCheckJointRejectsTamperingAndMissingDemand(t *testing.T) {
	req := pcbrouting.JointRequest{MaxStates: 10, Demands: []pcbrouting.Demand{{ID: "A", Net: "A"}, {ID: "B", Net: "B"}}}
	checker := func(_ context.Context, d pcbrouting.Demand, c pcbrouting.JointCandidate, _ []pcbrouting.JointCandidate) error {
		if len(c.Routes) != 1 || c.Routes[0].Net != d.Net {
			return fmt.Errorf("net mismatch")
		}
		return nil
	}
	if err := pcbrouting.CheckJoint(context.Background(), req, []pcbrouting.JointCandidate{jointCandidate("A", "a", 10)}, checker); err == nil {
		t.Fatal("missing demand accepted")
	}
	tampered := []pcbrouting.JointCandidate{jointCandidate("A", "a", 10), jointCandidate("B", "b", 20)}
	tampered[1].Routes[0].Net = "A"
	if err := pcbrouting.CheckJoint(context.Background(), req, tampered, checker); err == nil {
		t.Fatal("tampered net accepted")
	}
}

// A greedily consumes B's only channel. Once B is routed first, the same
// single-route factory finds A's detour against B's actual reservation.
func orderConflictFactory(onCall func(pcbrouting.Demand, []pcbrouting.JointCandidate)) pcbrouting.CandidateFactory {
	return func(ctx context.Context, d pcbrouting.Demand, selected []pcbrouting.JointCandidate, _ int) ([]pcbrouting.JointCandidate, int, string, error) {
		if onCall != nil {
			onCall(d, selected)
		}
		if d.ID == "B" && len(selected) > 0 {
			return nil, 1, "shared channel occupied", nil
		}
		if d.ID == "A" && len(selected) > 0 {
			return []pcbrouting.JointCandidate{jointCandidate("A", "detour", 80)}, 1, "", nil
		}
		return []pcbrouting.JointCandidate{jointCandidate(d.ID, "shared", 50)}, 1, "", nil
	}
}

func orderConflictChecker(_ context.Context, _ pcbrouting.Demand, c pcbrouting.JointCandidate, selected []pcbrouting.JointCandidate) error {
	for _, prior := range selected {
		if prior.Routes[0].ID == c.Routes[0].ID {
			return fmt.Errorf("shared channel occupied")
		}
	}
	return nil
}

// The declared-order pass fails here (B cannot follow A); the deterministic
// restart with the failing demand first must complete it.
func TestSolveJointBacktracksDemandOrder(t *testing.T) {
	req := pcbrouting.JointRequest{MaxStates: 100, Demands: []pcbrouting.Demand{{ID: "A", Net: "A"}, {ID: "B", Net: "B"}}}
	retriedOrder := false
	factory := orderConflictFactory(func(_ pcbrouting.Demand, selected []pcbrouting.JointCandidate) {
		retriedOrder = retriedOrder || len(selected) == 1 && selected[0].DemandID == "B"
	})
	result, err := pcbrouting.SolveJoint(context.Background(), req, factory, orderConflictChecker)
	if err != nil || result.Status != pcbrouting.Found || len(result.Selected) != 2 {
		t.Fatalf("order restart failed: %+v %v", result, err)
	}
	if result.Restarts == 0 {
		t.Fatalf("declared-order pass should have failed and restarted: %+v", result)
	}
	if !retriedOrder {
		t.Fatal("restart did not reorder the demands after the declared-order pass failed")
	}
	if err := pcbrouting.CheckJoint(context.Background(), req, result.Selected, orderConflictChecker); err != nil {
		t.Fatal(err)
	}
}

// A greedy declared-order pass must short-circuit backtracking when it finds a
// complete, checker-accepted set, and it must charge one factory call per
// demand.
func TestSolveJointDeclaredOrderPassFindsSolutionWithoutBacktracking(t *testing.T) {
	req := pcbrouting.JointRequest{MaxStates: 100, Demands: []pcbrouting.Demand{{ID: "A", Net: "A"}, {ID: "B", Net: "B"}, {ID: "C", Net: "C"}}}
	calls := 0
	factory := func(_ context.Context, d pcbrouting.Demand, selected []pcbrouting.JointCandidate, _ int) ([]pcbrouting.JointCandidate, int, string, error) {
		calls++
		return []pcbrouting.JointCandidate{jointCandidate(d.ID, d.ID+"-only", 40+float64(len(selected)))}, 2, "", nil
	}
	checker := func(context.Context, pcbrouting.Demand, pcbrouting.JointCandidate, []pcbrouting.JointCandidate) error {
		return nil
	}
	result, err := pcbrouting.SolveJoint(context.Background(), req, factory, checker)
	if err != nil || result.Status != pcbrouting.Found || len(result.Selected) != 3 {
		t.Fatalf("declared-order pass: %+v %v", result, err)
	}
	if !result.WarmStart {
		t.Fatalf("warm start not recorded: %+v", result)
	}
	if calls != 3 {
		t.Fatalf("declared-order pass made %d factory calls, want 3", calls)
	}
	if result.States != 3*(1+2) {
		t.Fatalf("state accounting = %d, want %d", result.States, 3*(1+2))
	}
	if err := pcbrouting.CheckJoint(context.Background(), req, result.Selected, checker); err != nil {
		t.Fatal(err)
	}
}

func TestSolveJointAccountsFactoryStatesBeforeCancellation(t *testing.T) {
	req := pcbrouting.JointRequest{MaxStates: 100, Demands: []pcbrouting.Demand{{ID: "A", Net: "A"}}}
	factory := func(_ context.Context, _ pcbrouting.Demand, _ []pcbrouting.JointCandidate, _ int) ([]pcbrouting.JointCandidate, int, string, error) {
		return nil, 7, "canceled", context.Canceled
	}
	result, err := pcbrouting.SolveJoint(context.Background(), req, factory, func(context.Context, pcbrouting.Demand, pcbrouting.JointCandidate, []pcbrouting.JointCandidate) error {
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("factory cancellation was lost: %+v %v", result, err)
	}
	if result.States != 8 {
		t.Fatalf("cancelled factory states were not accounted: %+v", result)
	}
}

// A local candidate-search cap on one branch must not hide a concrete
// deterministic rejection observed for another demand.
func TestSolveJointKeepsDeterministicReasonWhenAnotherBranchIsLimited(t *testing.T) {
	const noRoute = "no route for demand B within declared layers/via budget"
	req := pcbrouting.JointRequest{MaxStates: 100, Demands: []pcbrouting.Demand{{ID: "A", Net: "A"}, {ID: "B", Net: "B"}}}
	factory := func(_ context.Context, d pcbrouting.Demand, _ []pcbrouting.JointCandidate, _ int) ([]pcbrouting.JointCandidate, int, string, error) {
		if d.ID == "A" {
			return []pcbrouting.JointCandidate{jointCandidate("A", "a", 50)}, 1, "state-budget", nil
		}
		return nil, 1, noRoute, nil
	}
	checker := func(context.Context, pcbrouting.Demand, pcbrouting.JointCandidate, []pcbrouting.JointCandidate) error {
		return nil
	}
	result, err := pcbrouting.SolveJoint(context.Background(), req, factory, checker)
	if err != nil || result.Status != pcbrouting.Incomplete {
		t.Fatalf("joint solve: %+v %v", result, err)
	}
	if !result.Limited {
		t.Fatalf("limited branch not recorded: %+v", result)
	}
	if result.Reason != noRoute {
		t.Fatalf("deterministic reason hidden by candidate-search cap: %q", result.Reason)
	}
}

// Without a concrete factory rejection the bounded result keeps the generic
// candidate-search-limited reason.
func TestSolveJointReportsCandidateSearchLimitedWithoutDeterministicReason(t *testing.T) {
	req := pcbrouting.JointRequest{MaxStates: 100, Demands: []pcbrouting.Demand{{ID: "A", Net: "A"}, {ID: "B", Net: "B"}}}
	factory := func(_ context.Context, d pcbrouting.Demand, _ []pcbrouting.JointCandidate, _ int) ([]pcbrouting.JointCandidate, int, string, error) {
		if d.ID == "A" {
			return []pcbrouting.JointCandidate{jointCandidate("A", "a", 50)}, 1, "state-budget", nil
		}
		return nil, 1, "", nil
	}
	checker := func(context.Context, pcbrouting.Demand, pcbrouting.JointCandidate, []pcbrouting.JointCandidate) error {
		return nil
	}
	result, err := pcbrouting.SolveJoint(context.Background(), req, factory, checker)
	if err != nil || result.Status != pcbrouting.Incomplete || !result.Limited {
		t.Fatalf("joint solve: %+v %v", result, err)
	}
	if result.Reason != "candidate-search-limited" {
		t.Fatalf("expected candidate-search-limited, got %q", result.Reason)
	}
}

func TestSolveJointOrderBacktrackingHonorsBudgetAndCancellation(t *testing.T) {
	req := pcbrouting.JointRequest{MaxStates: 100, Demands: []pcbrouting.Demand{{ID: "A", Net: "A"}, {ID: "B", Net: "B"}}}
	// The declared-order pass fails after A (B cannot follow it) and costs 4
	// states, so these caps leave no room for the restart pass: the solver must
	// report exhaustion, not a solution, and never exceed the cap.
	for _, budget := range []int{1, 4, 5} {
		bounded := req
		bounded.MaxStates = budget
		factory := orderConflictFactory(nil)
		result, err := pcbrouting.SolveJoint(context.Background(), bounded, factory, orderConflictChecker)
		if err != nil || result.Status != pcbrouting.Incomplete || !result.Exhausted || result.States > budget || len(result.Selected) > 0 {
			t.Fatalf("order retries escaped budget %d: %+v %v", budget, result, err)
		}
	}
	// 8 states cover the failed pass plus the restart that routes B then A.
	for _, budget := range []int{8, 12, 100} {
		bounded := req
		bounded.MaxStates = budget
		retriedOrder := false
		factory := orderConflictFactory(func(_ pcbrouting.Demand, selected []pcbrouting.JointCandidate) {
			retriedOrder = retriedOrder || len(selected) == 1 && selected[0].DemandID == "B"
		})
		result, err := pcbrouting.SolveJoint(context.Background(), bounded, factory, orderConflictChecker)
		if err != nil || result.Status != pcbrouting.Found || result.Restarts == 0 || !retriedOrder {
			t.Fatalf("budget %d did not exercise the restart pass: %+v %v", budget, result, err)
		}
		if result.States > budget {
			t.Fatalf("budget %d exceeded: %+v", budget, result)
		}
		if err := pcbrouting.CheckJoint(context.Background(), req, result.Selected, orderConflictChecker); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	factory := orderConflictFactory(func(_ pcbrouting.Demand, selected []pcbrouting.JointCandidate) {
		if len(selected) == 1 && selected[0].DemandID == "B" {
			cancel()
		}
	})
	result, err := pcbrouting.SolveJoint(ctx, req, factory, orderConflictChecker)
	if !errors.Is(err, context.Canceled) || result.Status == pcbrouting.Found || len(result.Selected) > 0 {
		t.Fatalf("cancellation during alternative order was lost: %+v %v", result, err)
	}
}
