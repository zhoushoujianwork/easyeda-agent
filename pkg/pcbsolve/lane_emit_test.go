package pcbsolve

import (
	"context"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcblayout"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
)

func TestLaneEmitConnectsPadsAndPassesCheck(t *testing.T) {
	board := escapeBoard()
	from := escapePad("1", "A", 100, 200, 20, 20, 0)
	to := escapePad("1", "A", 600, 200, 20, 20, 0)
	board.Components = []pcbmodel.Component{
		{Ref: "J1", Side: 1, Anchor: from.Center, Pads: []pcbmodel.Pad{from}},
		{Ref: "J2", Side: 1, Anchor: to.Center, Pads: []pcbmodel.Pad{to}},
	}
	demand := escapeDemand("J1.1", "J2.1")
	req := Request{SchemaVersion: 1, Units: "mil", MaxStates: 2_000_000, MaxCandidates: 1,
		Layout:  pcblayout.Request{MinGap: 0, MaxStates: 1, MaxCandidates: 1},
		Routing: RoutingRequest{Step: 20, MaxDetour: 1000, MaxStates: 2_000_000, Demands: []Demand{demand}}}

	escapes := EscapePortsForDemand(board, demand, 20, 4)
	net := LaneFlowNet{}
	for _, port := range escapes.From {
		net.Starts = append(net.Starts, LaneCell{Layer: port.Layer, Point: port.End, Run: append([]pcbmodel.Point(nil), port.Run...)})
	}
	for _, port := range escapes.To {
		net.Goals = append(net.Goals, LaneCell{Layer: port.Layer, Point: port.End, Run: append([]pcbmodel.Point(nil), port.Run...)})
	}
	assignment := LaneAssign(board, LaneFlowRequest{Pitch: 20, Width: 9.84, Nets: []LaneFlowNet{net}}, LaneAssignOptions{})
	if assignment.Flow != 1 {
		t.Fatalf("assignment flow = %d, want 1 (unassigned %v)", assignment.Flow, assignment.Unassigned)
	}
	emitted := LaneEmit(context.Background(), board, req.Routing, assignment, LaneEmitOptions{Pitch: 20})
	if len(emitted.Routes) != 1 {
		t.Fatalf("emitted routes = %d, failed = %v", len(emitted.Routes), emitted.Failed)
	}
	candidate := Candidate{
		ID:               "lane-emit",
		BaseSemanticHash: board.SemanticHash,
		RequestHash:      hashRequest(req),
		Board:            board,
		Routes:           emitted.Routes,
		Metrics:          candidateMetrics(pcblayout.Candidate{}, emitted.Routes),
	}
	if err := Check(context.Background(), board, req, candidate); err != nil {
		t.Fatal(err)
	}
}

func TestLaneDetailEmitConnectsPadsAndPassesCheck(t *testing.T) {
	board := escapeBoard()
	from := escapePad("1", "A", 100, 200, 20, 20, 0)
	to := escapePad("1", "A", 600, 200, 20, 20, 0)
	board.Components = []pcbmodel.Component{
		{Ref: "J1", Side: 1, Anchor: from.Center, Pads: []pcbmodel.Pad{from}},
		{Ref: "J2", Side: 1, Anchor: to.Center, Pads: []pcbmodel.Pad{to}},
	}
	demand := escapeDemand("J1.1", "J2.1")
	req := Request{SchemaVersion: 1, Units: "mil", MaxStates: 2_000_000, MaxCandidates: 1,
		Layout:  pcblayout.Request{MinGap: 0, MaxStates: 1, MaxCandidates: 1},
		Routing: RoutingRequest{Step: 20, MaxDetour: 1000, MaxStates: 2_000_000, Demands: []Demand{demand}}}

	escapes := EscapePortsForDemand(board, demand, 20, 4)
	net := LaneFlowNet{}
	for _, port := range escapes.From {
		net.Starts = append(net.Starts, LaneCell{Layer: port.Layer, Point: port.End, Run: append([]pcbmodel.Point(nil), port.Run...)})
	}
	for _, port := range escapes.To {
		net.Goals = append(net.Goals, LaneCell{Layer: port.Layer, Point: port.End, Run: append([]pcbmodel.Point(nil), port.Run...)})
	}
	assignment := LaneAssign(board, LaneFlowRequest{Pitch: 20, Width: 9.84, Nets: []LaneFlowNet{net}}, LaneAssignOptions{})
	if assignment.Flow != 1 {
		t.Fatalf("assignment flow = %d, want 1", assignment.Flow)
	}
	emitted := LaneDetailEmit(context.Background(), board, req.Routing, assignment, LaneDetailOptions{Pitch: 20, ExactFallback: true})
	if len(emitted.Routes) != 1 {
		t.Fatalf("detail emitted routes = %d, failed = %v", len(emitted.Routes), emitted.Failed)
	}
	candidate := Candidate{
		ID:               "lane-detail",
		BaseSemanticHash: board.SemanticHash,
		RequestHash:      hashRequest(req),
		Board:            board,
		Routes:           emitted.Routes,
		Metrics:          candidateMetrics(pcblayout.Candidate{}, emitted.Routes),
	}
	if err := Check(context.Background(), board, req, candidate); err != nil {
		t.Fatal(err)
	}
}
