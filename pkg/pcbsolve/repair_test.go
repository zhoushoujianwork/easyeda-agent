package pcbsolve

import (
	"context"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

// A zero repair budget must leave the partial set untouched and report failure
// without doing any work.
func TestRepairRoutesHonorsEmptyBudget(t *testing.T) {
	board := directRouteBoard()
	req := RoutingRequest{
		Step: 10, MaxDetour: 30, MaxStates: 100_000,
		Demands: []Demand{{ID: "D1", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1}}},
	}
	out, states, ok, err := repairRoutes(context.Background(), board, req, nil, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ok || states != 0 || len(out) != 0 {
		t.Fatalf("empty budget repair did work: ok=%v states=%d out=%d", ok, states, len(out))
	}
}

// A zero negotiation budget must not reroute anything.
func TestNegotiateRoutesHonorsEmptyBudget(t *testing.T) {
	board := directRouteBoard()
	req := RoutingRequest{
		Step: 10, MaxDetour: 30, MaxStates: 100_000,
		Demands: []Demand{{ID: "D1", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1}}},
	}
	out, states, ok, err := negotiateRoutes(context.Background(), board, req, nil, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ok || states != 0 || len(out) != 0 {
		t.Fatalf("empty budget negotiation did work: ok=%v states=%d out=%d", ok, states, len(out))
	}
}

func TestRepairHelpersDeepCopyAndRemove(t *testing.T) {
	in := []pcbrouting.JointCandidate{{
		DemandID: "a",
		Routes:   []pcbrouting.LayerRoute{{ID: "r"}},
		Vias:     []pcbrouting.RouteVia{{ID: "v"}},
	}}
	out := cloneCandidates(in)
	out[0].Routes[0].ID = "x"
	out[0].Vias[0].ID = "y"
	if in[0].Routes[0].ID != "r" || in[0].Vias[0].ID != "v" {
		t.Fatal("cloneCandidates aliased the input slices")
	}
	if got := removeString([]string{"a", "b", "a"}, "a"); len(got) != 1 || got[0] != "b" {
		t.Fatalf("removeString = %v", got)
	}
}
