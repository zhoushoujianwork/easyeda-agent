package pcbsolve_test

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcblayout"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve"
)

func pad(number, net string, x, y float64) pcbmodel.Pad {
	return pcbmodel.Pad{Number: number, Net: net, Layer: 1, Center: pcbmodel.Point{x, y}, Width: 10, Height: 10, Shape: "rect"}
}

func solveBoard() pcbmodel.Board {
	return pcbmodel.Board{SchemaVersion: 1, Units: "mil", SemanticHash: "fixture-v1",
		Outline: pcbmodel.Outline{Source: "polygon", BBox: pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 300, MaxY: 220}, Points: []pcbmodel.Point{{0, 0}, {300, 0}, {300, 220}, {0, 220}}},
		Stackup: pcbmodel.Stackup{Copper: []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}},
		Rules:   pcbmodel.Rules{Source: "fixture", Clearance: 5, TrackTrack: 5, CopperToEdge: 5, TrackWidthMinimum: 4, ViaDiameter: 16, ViaDrill: 8},
		Components: []pcbmodel.Component{
			{Ref: "U1", Side: 1, Anchor: pcbmodel.Point{30, 100}, Locked: true, BBox: pcbmodel.BBox{MinX: 20, MinY: 65, MaxX: 40, MaxY: 135}, Pads: []pcbmodel.Pad{pad("1", "A", 30, 80), pad("2", "B", 30, 120)}},
			{Ref: "J1", Side: 1, Anchor: pcbmodel.Point{270, 100}, Locked: true, BBox: pcbmodel.BBox{MinX: 260, MinY: 65, MaxX: 280, MaxY: 135}, Pads: []pcbmodel.Pad{pad("1", "A", 270, 80), pad("2", "B", 270, 120)}},
			{Ref: "M1", Side: 1, Anchor: pcbmodel.Point{150, 100}, BBox: pcbmodel.BBox{MinX: 140, MinY: 70, MaxX: 160, MaxY: 130}, Pads: []pcbmodel.Pad{pad("1", "X", 150, 80), pad("2", "Y", 150, 120)}},
			{Ref: "C1", Side: 1, Anchor: pcbmodel.Point{180, 100}, BBox: pcbmodel.BBox{MinX: 170, MinY: 90, MaxX: 190, MaxY: 110}, Pads: []pcbmodel.Pad{pad("1", "X", 175, 100), pad("2", "GND", 185, 100)}},
		},
	}
}

func solveRequest() pcbsolve.Request {
	return pcbsolve.Request{SchemaVersion: 1, Units: "mil", MaxStates: 200000, MaxCandidates: 3,
		Layout:  pcblayout.Request{MinGap: 5, MaxStates: 100, MaxCandidates: 3, FixedRefs: []string{"U1", "J1"}, Groups: []pcblayout.Group{{ID: "blocker", AnchorRef: "M1", Refs: []string{"M1", "C1"}, Offsets: []pcblayout.Offset{{}, {Y: 60}}}}},
		Routing: pcbsolve.RoutingRequest{Step: 10, MaxDetour: 0, MaxStates: 100000, Demands: []pcbsolve.Demand{{ID: "a", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1}}, {ID: "b", Net: "B", From: "U1.2", To: "J1.2", Width: 4, Layers: []int{1}}}},
	}
}

func TestSharedBudgetExhaustionIsIncompleteWithoutMoveAttribution(t *testing.T) {
	board, req := solveBoard(), solveRequest()
	req.MaxStates = 2
	req.Layout.MaxStates = 1
	req.Routing.MaxStates = 100
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Status != pcbsolve.Incomplete || !rep.Exhausted || rep.States > rep.Budget {
		t.Fatalf("shared budget was not enforced: %+v", rep)
	}
	if len(rep.Candidates) != 0 {
		t.Fatalf("budget-exhausted solve returned candidate: %+v", rep.Candidates)
	}
}

func TestRouteFeedbackMovesWholeGroupAndPreservesFixedObjects(t *testing.T) {
	board, req := solveBoard(), solveRequest()
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || rep.Status != pcbsolve.Pass || len(rep.Candidates) != 1 {
		t.Fatalf("solve: %v %+v", err, rep)
	}
	if len(rep.Attempts) < 2 || rep.Attempts[0].Status == "found" || len(rep.Attempts[0].Blockers) == 0 {
		t.Fatalf("baseline did not produce actionable route feedback: %+v", rep.Attempts)
	}
	candidate := rep.Candidates[0]
	m, _ := candidate.Board.Component("M1")
	c, _ := candidate.Board.Component("C1")
	u, _ := candidate.Board.Component("U1")
	j, _ := candidate.Board.Component("J1")
	if m.Anchor != (pcbmodel.Point{150, 160}) || c.Anchor != (pcbmodel.Point{180, 160}) {
		t.Fatalf("whole group did not move: M=%v C=%v", m.Anchor, c.Anchor)
	}
	if u.Anchor != (pcbmodel.Point{30, 100}) || j.Anchor != (pcbmodel.Point{270, 100}) {
		t.Fatalf("fixed endpoints moved: U=%v J=%v", u.Anchor, j.Anchor)
	}
	if len(candidate.MoveReasons) == 0 || candidate.Metrics.MovedGroups != 1 || candidate.Metrics.NewVias != 0 {
		t.Fatalf("missing feedback evidence/metrics: %+v", candidate)
	}
	if err := pcbsolve.Check(context.Background(), board, req, candidate); err != nil {
		t.Fatalf("independent check rejected result: %v", err)
	}
}

func TestTinyIndependentEnumerationAgreesOnMinimumMoveVector(t *testing.T) {
	// Independent reference for this deliberately tiny discrete case. It does
	// not call production placement, routing or geometry helpers: two fixed
	// horizontal centerlines are checked against hand-enumerated pad squares.
	type point struct{ x, y float64 }
	offsets := []float64{0, 60}
	bestDistance := math.Inf(1)
	for _, dy := range offsets {
		obstacles := []point{{150, 80 + dy}, {150, 120 + dy}, {175, 100 + dy}, {185, 100 + dy}}
		legal := true
		for _, routeY := range []float64{80, 120} {
			for _, obstacle := range obstacles {
				// pad half extent 5 + route half width 2 + clearance 5.
				if obstacle.x > 30 && obstacle.x < 270 && math.Abs(obstacle.y-routeY) < 12 {
					legal = false
				}
			}
		}
		if legal && math.Abs(dy) < bestDistance {
			bestDistance = math.Abs(dy)
		}
	}
	if bestDistance != 60 {
		t.Fatalf("independent enumeration bug: best=%v", bestDistance)
	}
	report, err := pcbsolve.Solve(context.Background(), solveBoard(), solveRequest())
	if err != nil || len(report.Candidates) == 0 {
		t.Fatal(err)
	}
	if report.Candidates[0].Metrics.MovedGroups != 1 || report.Candidates[0].Metrics.TotalDistance != bestDistance {
		t.Fatalf("solver missed finite-model optimum: %+v", report.Candidates[0].Metrics)
	}
}

func TestTwoLayerSolveUsesMeasuredViaPairWhenTopIsBlocked(t *testing.T) {
	board := solveBoard()
	board.Components = board.Components[:2]
	board.Tracks = []pcbmodel.Track{{ID: "wall", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{150, 5}, {150, 215}}}}
	req := solveRequest()
	req.Layout.Groups = nil
	req.Layout.MaxCandidates = 1
	req.Routing.MaxDetour = 30
	req.Routing.Demands = []pcbsolve.Demand{{ID: "a", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1, 2}, MaxVias: 2}}
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || rep.Status != pcbsolve.Pass || len(rep.Candidates) != 1 {
		t.Fatalf("two-layer solve: %v %+v", err, rep)
	}
	candidate := rep.Candidates[0]
	if candidate.Metrics.NewVias != 2 || len(candidate.Routes) != 1 || len(candidate.Routes[0].Routes) != 3 || candidate.Routes[0].Routes[1].Layer != 2 {
		t.Fatalf("missing TOP/BOTTOM/TOP witness: %+v", candidate.Routes)
	}
	if err := pcbsolve.Check(context.Background(), board, req, candidate); err != nil {
		t.Fatal(err)
	}

	topOnly := req
	topOnly.Routing.Demands[0].Layers = []int{1}
	topOnly.Routing.Demands[0].MaxVias = 0
	blocked, err := pcbsolve.Solve(context.Background(), board, topOnly)
	if err != nil || blocked.Status == pcbsolve.Pass {
		t.Fatalf("TOP-only demand crossed wall: %v %+v", err, blocked)
	}
}

func TestTwoLayerSolveRoutesCrossFaceSMDWithOneVia(t *testing.T) {
	board := solveBoard()
	board.Components = board.Components[:2]
	board.Components[0].Pads[0].Layer = 2
	board.Components[1].Pads[0].Layer = 1
	req := solveRequest()
	req.Layout.Groups = nil
	req.Layout.MaxCandidates = 1
	req.Routing.MaxDetour = 30
	req.Routing.Demands = []pcbsolve.Demand{{ID: "cross", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1, 2}, MaxVias: 1}}
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || rep.Status != pcbsolve.Pass || len(rep.Candidates) != 1 {
		t.Fatalf("cross-face solve: %v %+v", err, rep)
	}
	candidate := rep.Candidates[0]
	if candidate.Metrics.NewVias != 1 || len(candidate.Routes) != 1 || len(candidate.Routes[0].Routes) != 2 {
		t.Fatalf("missing one-via cross-face witness: %+v", candidate.Routes)
	}
	if candidate.Routes[0].Routes[0].Layer != 2 || candidate.Routes[0].Routes[1].Layer != 1 {
		t.Fatalf("cross-face route did not start on L2 and end on L1: %+v", candidate.Routes[0].Routes)
	}
	if err := pcbsolve.Check(context.Background(), board, req, candidate); err != nil {
		t.Fatal(err)
	}
}

func TestTwoLayerSolveEscapesL2SMDToThroughHoleWithOneVia(t *testing.T) {
	board := solveBoard()
	board.Components = board.Components[:2]
	board.Components[0].Pads[0].Layer = 2
	board.Components[1].Pads[0].Layer = pcbmodel.LayerMulti
	board.Tracks = []pcbmodel.Track{{ID: "l2-wall", Net: "WALL", Layer: 2, Width: 4, Points: []pcbmodel.Point{{150, -10}, {150, 230}}}}
	req := solveRequest()
	req.Layout.Groups = nil
	req.Layout.MaxCandidates = 1
	req.Routing.MaxDetour = 30
	req.Routing.Demands = []pcbsolve.Demand{{ID: "escape", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1, 2}, MaxVias: 1}}
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || rep.Status != pcbsolve.Pass || len(rep.Candidates) != 1 {
		t.Fatalf("L2-to-through-hole solve: %v %+v", err, rep)
	}
	candidate := rep.Candidates[0]
	if candidate.Metrics.NewVias != 1 || len(candidate.Routes) != 1 || len(candidate.Routes[0].Routes) != 2 {
		t.Fatalf("missing one-via escape witness: %+v", candidate.Routes)
	}
	if candidate.Routes[0].Routes[0].Layer != 2 || candidate.Routes[0].Routes[1].Layer != 1 {
		t.Fatalf("escape route did not start on L2 and end on L1: %+v", candidate.Routes[0].Routes)
	}
	if err := pcbsolve.Check(context.Background(), board, req, candidate); err != nil {
		t.Fatal(err)
	}
}

func TestTwoLayerSolveEscapesThroughHoleWithOneViaAndMaxViasOne(t *testing.T) {
	board := solveBoard()
	board.Components = board.Components[:2]
	board.Components[1].Pads[0].Layer = pcbmodel.LayerMulti
	board.Tracks = []pcbmodel.Track{{ID: "wall", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{150, 5}, {150, 215}}}}
	req := solveRequest()
	req.Layout.Groups = nil
	req.Layout.MaxCandidates = 1
	req.Routing.MaxDetour = 30
	req.Routing.Demands = []pcbsolve.Demand{{ID: "th", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1, 2}, MaxVias: 1}}
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || rep.Status != pcbsolve.Pass || len(rep.Candidates) != 1 {
		t.Fatalf("through-hole one-via solve: %v %+v", err, rep)
	}
	candidate := rep.Candidates[0]
	if candidate.Metrics.NewVias != 1 || len(candidate.Routes) != 1 || len(candidate.Routes[0].Routes) != 2 {
		t.Fatalf("missing one-via through-hole witness: %+v", candidate.Routes)
	}
	if candidate.Routes[0].Routes[0].Layer != 1 || candidate.Routes[0].Routes[1].Layer != 2 {
		t.Fatalf("one-via route did not leave L1 and reach the through-hole on L2: %+v", candidate.Routes[0].Routes)
	}
	if err := pcbsolve.Check(context.Background(), board, req, candidate); err != nil {
		t.Fatal(err)
	}
}

func TestTwoLayerSolveUsesBottomSideViaPairWhenBottomIsBlocked(t *testing.T) {
	board := solveBoard()
	board.Components = board.Components[:2]
	board.Components[0].Pads[0].Layer = 2
	board.Components[1].Pads[0].Layer = 2
	board.Tracks = []pcbmodel.Track{{ID: "wall", Net: "WALL", Layer: 2, Width: 4, Points: []pcbmodel.Point{{150, 5}, {150, 215}}}}
	req := solveRequest()
	req.Layout.Groups = nil
	req.Layout.MaxCandidates = 1
	req.Routing.MaxDetour = 30
	req.Routing.Demands = []pcbsolve.Demand{{ID: "b", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1, 2}, MaxVias: 2}}
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || rep.Status != pcbsolve.Pass || len(rep.Candidates) != 1 {
		t.Fatalf("bottom-side solve: %v %+v", err, rep)
	}
	candidate := rep.Candidates[0]
	if candidate.Metrics.NewVias != 2 || len(candidate.Routes) != 1 || len(candidate.Routes[0].Routes) != 3 || candidate.Routes[0].Routes[1].Layer != 1 {
		t.Fatalf("missing BOTTOM/TOP/BOTTOM witness: %+v", candidate.Routes)
	}
	if err := pcbsolve.Check(context.Background(), board, req, candidate); err != nil {
		t.Fatal(err)
	}
}

func TestCheckRejectsTamperedPathAndStaleBoard(t *testing.T) {
	board, req := solveBoard(), solveRequest()
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || len(rep.Candidates) != 1 {
		t.Fatal(err)
	}
	candidate := rep.Candidates[0]
	candidate.Routes[0].Routes[0].Points[0][0]++
	if err := pcbsolve.Check(context.Background(), board, req, candidate); err == nil {
		t.Fatal("tampered route accepted")
	}
	candidate = rep.Candidates[0]
	board.SemanticHash = "fresh-board"
	if err := pcbsolve.Check(context.Background(), board, req, candidate); err == nil {
		t.Fatal("stale board hash accepted")
	}
}

func TestFourLayerInnerSignalLayerRoutesWithoutVias(t *testing.T) {
	board := solveBoard()
	board.Stackup.Copper = []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 15, Name: "IN1", Role: "signal"}, {ID: 16, Name: "IN2", Role: "plane", PlaneNet: "GND"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}
	board.Components = board.Components[:2]
	board.Components[0].Pads[0].Layer = pcbmodel.LayerMulti
	board.Components[1].Pads[0].Layer = pcbmodel.LayerMulti
	req := solveRequest()
	req.Layout.Groups = nil
	req.Layout.MaxCandidates = 1
	req.Routing.MaxDetour = 30
	req.Routing.Demands = []pcbsolve.Demand{{ID: "inner", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{15}, MaxVias: 0}}
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || rep.Status != pcbsolve.Pass || len(rep.Candidates) != 1 {
		t.Fatalf("inner-layer solve: %v %+v", err, rep)
	}
	candidate := rep.Candidates[0]
	if len(candidate.Routes) != 1 || candidate.Routes[0].Routes[0].Layer != 15 || candidate.Metrics.NewVias != 0 {
		t.Fatalf("expected a via-free route on layer 15: %+v", candidate.Routes)
	}
	if err := pcbsolve.Check(context.Background(), board, req, candidate); err != nil {
		t.Fatal(err)
	}
}

// A four-layer stackup may take a same-layer detour through an inner signal
// layer using through vias; the middle segment runs on that inner layer.
func TestFourLayerDetourUsesInnerSignalLayer(t *testing.T) {
	board := solveBoard()
	board.Stackup.Copper = []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 15, Name: "IN1", Role: "signal"}, {ID: 16, Name: "IN2", Role: "plane", PlaneNet: "GND"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}
	board.Components = board.Components[:2]
	board.Tracks = []pcbmodel.Track{
		{ID: "top-wall", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{150, 5}, {150, 215}}},
		{ID: "bottom-wall", Net: "WALL", Layer: 2, Width: 4, Points: []pcbmodel.Point{{150, 5}, {150, 215}}},
	}
	req := solveRequest()
	req.Layout.Groups = nil
	req.Layout.MaxCandidates = 1
	req.Routing.MaxDetour = 30
	req.Routing.Demands = []pcbsolve.Demand{{ID: "detour", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1, 2, 15}, MaxVias: 2}}
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || rep.Status != pcbsolve.Pass || len(rep.Candidates) != 1 {
		t.Fatalf("inner detour solve: %v %+v", err, rep)
	}
	candidate := rep.Candidates[0]
	if candidate.Metrics.NewVias != 2 || len(candidate.Routes) != 1 || len(candidate.Routes[0].Routes) != 3 {
		t.Fatalf("expected a two-via inner detour: %+v", candidate.Routes)
	}
	if candidate.Routes[0].Routes[1].Layer != 15 {
		t.Fatalf("middle segment is not on the inner signal layer: %+v", candidate.Routes[0].Routes)
	}
	if err := pcbsolve.Check(context.Background(), board, req, candidate); err != nil {
		t.Fatal(err)
	}
}

// A same-net through via that lands on an inner plane is recorded as a plane
// stitch, and the independent Check recomputes it from board geometry.
func TestFourLayerPlaneStitchIsVerifiedIndependently(t *testing.T) {
	board := solveBoard()
	board.Stackup.Copper = []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 15, Name: "IN1", Role: "plane", PlaneNet: "A"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}
	board.Components = board.Components[:2]
	board.Components[1].Pads[0].Layer = pcbmodel.LayerBottom
	board.Regions = []pcbmodel.Region{{ID: "plane-a", Kind: "copper", Net: "A", Layer: 15,
		Contours: [][]pcbmodel.Point{{{10, 10}, {290, 10}, {290, 210}, {10, 210}}}}}
	req := solveRequest()
	req.Layout.Groups = nil
	req.Layout.MaxCandidates = 1
	req.Routing.MaxDetour = 30
	req.Routing.Demands = []pcbsolve.Demand{{ID: "gnd", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1, 2}, MaxVias: 1}}
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || rep.Status != pcbsolve.Pass || len(rep.Candidates) != 1 {
		t.Fatalf("plane stitch solve: %v %+v", err, rep)
	}
	candidate := rep.Candidates[0]
	if candidate.Metrics.NewVias != 1 || len(candidate.PlaneStitches) != 1 || candidate.PlaneStitches[0].Layer != 15 {
		t.Fatalf("missing plane stitch witness: vias=%d stitches=%+v", candidate.Metrics.NewVias, candidate.PlaneStitches)
	}
	if err := pcbsolve.Check(context.Background(), board, req, candidate); err != nil {
		t.Fatal(err)
	}
	tampered := candidate
	tampered.PlaneStitches = append([]pcbsolve.PlaneStitch(nil), candidate.PlaneStitches...)
	tampered.PlaneStitches[0].Layer = 16
	if err := pcbsolve.Check(context.Background(), board, req, tampered); err == nil {
		t.Fatal("tampered plane stitch accepted")
	}
}

// An opt-in demand may be completed through a same-net plane: each pad reaches
// a via on the same filled island and the plane carries the connection.
func TestPlaneTerminationCompletesDemandThroughPlane(t *testing.T) {
	board := solveBoard()
	board.Stackup.Copper = []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 15, Name: "IN1", Role: "plane", PlaneNet: "A"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}
	board.Components = board.Components[:2]
	board.Components[1].Pads[0].Layer = pcbmodel.LayerBottom
	board.Regions = []pcbmodel.Region{{ID: "plane-a", Kind: "copper", Net: "A", Layer: 15,
		Contours: [][]pcbmodel.Point{{{10, 10}, {290, 10}, {290, 210}, {10, 210}}}}}
	board.Tracks = []pcbmodel.Track{
		{ID: "top-wall", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{150, 5}, {150, 215}}},
		{ID: "bottom-wall", Net: "WALL", Layer: 2, Width: 4, Points: []pcbmodel.Point{{150, 5}, {150, 215}}},
	}
	req := solveRequest()
	req.Layout.Groups = nil
	req.Layout.MaxCandidates = 1
	req.Routing.MaxDetour = 30
	req.Routing.Demands = []pcbsolve.Demand{{ID: "gnd", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1, 2}, MaxVias: 2, AllowPlaneTermination: true}}
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || rep.Status != pcbsolve.Pass || len(rep.Candidates) != 1 {
		t.Fatalf("plane termination solve: %v %+v", err, rep)
	}
	candidate := rep.Candidates[0]
	if candidate.Metrics.NewVias != 2 || len(candidate.PlaneStitches) != 2 || len(candidate.Routes[0].Routes) != 2 {
		t.Fatalf("missing plane-termination witness: vias=%d stitches=%+v routes=%+v",
			candidate.Metrics.NewVias, candidate.PlaneStitches, candidate.Routes)
	}
	if err := pcbsolve.Check(context.Background(), board, req, candidate); err != nil {
		t.Fatal(err)
	}
}

func TestPlaneTerminationRequiresPlaneAndTwoVias(t *testing.T) {
	board := solveBoard()
	board.Stackup.Copper = []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 15, Name: "IN1", Role: "plane", PlaneNet: "GND"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}
	req := solveRequest()
	req.Routing.Demands = []pcbsolve.Demand{{ID: "a", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1, 2}, MaxVias: 2, AllowPlaneTermination: true}}
	if _, err := pcbsolve.Solve(context.Background(), board, req); err == nil || !strings.Contains(err.Error(), "no plane carries net") {
		t.Fatalf("plane termination without a same-net plane was accepted: %v", err)
	}
	// Same-net plane exists, but one via is not enough for two pad escapes.
	board.Stackup.Copper[1].PlaneNet = "A"
	req.Routing.Demands[0].MaxVias = 1
	if _, err := pcbsolve.Solve(context.Background(), board, req); err == nil || !strings.Contains(err.Error(), "fewer than two vias") {
		t.Fatalf("plane termination with one via was accepted: %v", err)
	}
}

// A plane demand is verified independently: a pad either already overlaps the
// plane or reaches it through one short escape and via.
func TestPlaneDemandViaEscapeAndCoveredPad(t *testing.T) {
	board := solveBoard()
	board.Stackup.Copper = []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 15, Name: "IN1", Role: "plane", PlaneNet: "A"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}
	board.Components = board.Components[:2]
	board.Regions = []pcbmodel.Region{{ID: "plane-a", Kind: "copper", Net: "A", Layer: 15,
		Contours: [][]pcbmodel.Point{{{10, 10}, {290, 10}, {290, 210}, {10, 210}}}}}
	req := solveRequest()
	req.Layout.Groups = nil
	req.Layout.MaxCandidates = 1
	req.Routing.MaxDetour = 30
	req.Routing.PlaneDemands = []pcbsolve.PlaneDemand{{ID: "pd", Net: "A", Pad: "U1.1", MaxVias: 1}}
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || rep.Status != pcbsolve.Pass || len(rep.Candidates) != 1 {
		t.Fatalf("plane demand solve: %v %+v", err, rep)
	}
	candidate := rep.Candidates[0]
	if len(candidate.PlaneTerminations) != 1 || len(candidate.PlaneTerminations[0].Vias) != 1 {
		t.Fatalf("missing plane escape witness: %+v", candidate.PlaneTerminations)
	}
	if rep.Attempts[0].PlaneDemands != 1 || rep.Attempts[0].PlaneDemandsMet != 1 || rep.Attempts[0].PlaneStitchVias != 1 {
		t.Fatalf("plane statistics wrong: %+v", rep.Attempts[0])
	}
	if err := pcbsolve.Check(context.Background(), board, req, candidate); err != nil {
		t.Fatal(err)
	}
	forged := candidate
	forged.PlaneTerminations = append([]pcbsolve.PlaneTermination(nil), candidate.PlaneTerminations...)
	forged.PlaneTerminations[0].Vias = nil
	forged.PlaneTerminations[0].Routes = nil
	if err := pcbsolve.Check(context.Background(), board, req, forged); err == nil {
		t.Fatal("forged covered-pad termination accepted")
	}
}

func TestPlaneDemandCoveredThroughHoleNeedsNoVia(t *testing.T) {
	board := solveBoard()
	board.Stackup.Copper = []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 15, Name: "IN1", Role: "plane", PlaneNet: "A"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}
	board.Components = board.Components[:2]
	board.Components[0].Pads[0].Layer = pcbmodel.LayerMulti
	board.Components[0].Pads[0].Drill = 6
	board.Regions = []pcbmodel.Region{{ID: "plane-a", Kind: "copper", Net: "A", Layer: 15,
		Contours: [][]pcbmodel.Point{{{10, 10}, {290, 10}, {290, 210}, {10, 210}}}}}
	req := solveRequest()
	req.Layout.Groups = nil
	req.Layout.MaxCandidates = 1
	req.Routing.PlaneDemands = []pcbsolve.PlaneDemand{{ID: "pd", Net: "A", Pad: "U1.1", MaxVias: 0}}
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || rep.Status != pcbsolve.Pass || len(rep.Candidates) != 1 {
		t.Fatalf("covered plane demand solve: %v %+v", err, rep)
	}
	term := rep.Candidates[0].PlaneTerminations
	if len(term) != 1 || len(term[0].Vias) != 0 || rep.Attempts[0].PlaneStitchVias != 0 {
		t.Fatalf("covered pad should need no via: %+v", term)
	}
	if err := pcbsolve.Check(context.Background(), board, req, rep.Candidates[0]); err != nil {
		t.Fatal(err)
	}
}

func TestPlaneDemandUnreachableIsReportedSeparately(t *testing.T) {
	board := solveBoard()
	board.Stackup.Copper = []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 15, Name: "IN1", Role: "plane", PlaneNet: "A"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}
	board.Components = board.Components[:2]
	board.Regions = []pcbmodel.Region{{ID: "plane-a", Kind: "copper", Net: "A", Layer: 15,
		Contours: [][]pcbmodel.Point{{{10, 10}, {290, 10}, {290, 210}, {10, 210}}}}}
	req := solveRequest()
	req.Layout.Groups = nil
	req.Layout.MaxCandidates = 1
	req.Routing.PlaneDemands = []pcbsolve.PlaneDemand{{ID: "pd", Net: "A", Pad: "U1.1", MaxVias: 0}}
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil {
		t.Fatal(err)
	}
	// The two-point candidate stays valid; the unmet plane pad is reported.
	if rep.Status != pcbsolve.Pass || len(rep.Candidates) != 1 {
		t.Fatalf("two-point candidate lost: %+v", rep)
	}
	attempt := rep.Attempts[0]
	if attempt.PlaneDemands != 1 || attempt.PlaneDemandsMet != 0 || len(attempt.PlaneUnmet) != 1 || attempt.PlaneUnmet[0] != "pd" {
		t.Fatalf("unmet plane demand not reported: %+v", attempt)
	}
	if len(rep.Candidates[0].PlaneTerminations) != 0 {
		t.Fatalf("unmet plane demand produced a termination: %+v", rep.Candidates[0].PlaneTerminations)
	}
	if err := pcbsolve.Check(context.Background(), board, req, rep.Candidates[0]); err != nil {
		t.Fatal(err)
	}
}

// PlaneCoverage is independent of routing success: it measures pad-to-plane
// coverage against existing board copper only.
func TestPlaneCoverageWithoutRoutedCandidate(t *testing.T) {
	board := solveBoard()
	board.Stackup.Copper = []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 15, Name: "IN1", Role: "plane", PlaneNet: "A"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}
	board.Components = board.Components[:2]
	board.Regions = []pcbmodel.Region{{ID: "plane-a", Kind: "copper", Net: "A", Layer: 15, Rules: []string{"plane"},
		Contours: [][]pcbmodel.Point{{{10, 10}, {290, 10}, {290, 210}, {10, 210}}}}}
	routing := solveRequest().Routing
	routing.PlaneDemands = []pcbsolve.PlaneDemand{
		{ID: "covered", Net: "A", Pad: "U1.1", MaxVias: 0},
		{ID: "uncovered", Net: "A", Pad: "J1.1", MaxVias: 0},
	}
	terms, unmet, _, err := pcbsolve.PlaneCoverage(context.Background(), board, routing)
	if err != nil {
		t.Fatal(err)
	}
	if len(terms) != 0 || len(unmet) != 2 {
		t.Fatalf("SMD pads not on the plane layer must be unmet with maxVias=0: terms=%v unmet=%v", terms, unmet)
	}
	board.Components[0].Pads[0].Layer = pcbmodel.LayerMulti
	board.Components[0].Pads[0].Drill = 6
	routing.PlaneDemands[0].MaxVias = 0
	terms, unmet, _, err = pcbsolve.PlaneCoverage(context.Background(), board, routing)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, term := range terms {
		if term.DemandID == "covered" && len(term.Vias) == 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("covered through-hole pad not reported met: terms=%v unmet=%v", terms, unmet)
	}
}

// A plane group must land every member on the same island.
func TestPlaneGroupRequiresSameIsland(t *testing.T) {
	board := solveBoard()
	board.Outline = pcbmodel.Outline{Source: "polygon", BBox: pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 1000, MaxY: 300}, Points: []pcbmodel.Point{{0, 0}, {1000, 0}, {1000, 300}, {0, 300}}}
	board.Stackup.Copper = []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 15, Name: "IN1", Role: "plane", PlaneNet: "A"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}
	board.Components = []pcbmodel.Component{
		{Ref: "U1", Side: 1, Anchor: pcbmodel.Point{100, 100}, Pads: []pcbmodel.Pad{{Number: "1", Net: "A", Layer: 1, Center: pcbmodel.Point{100, 100}, Width: 10, Height: 10, Shape: "rect"}}},
		{Ref: "J1", Side: 1, Anchor: pcbmodel.Point{900, 100}, Pads: []pcbmodel.Pad{{Number: "1", Net: "A", Layer: 1, Center: pcbmodel.Point{900, 100}, Width: 20, Height: 20, Shape: "rect"}}},
	}
	left := pcbmodel.Region{ID: "left", Kind: "copper", Net: "A", Layer: 15, Rules: []string{"plane"},
		Contours: [][]pcbmodel.Point{{{10, 10}, {300, 10}, {300, 290}, {10, 290}}}}
	right := pcbmodel.Region{ID: "right", Kind: "copper", Net: "A", Layer: 15, Rules: []string{"plane"},
		Contours: [][]pcbmodel.Point{{{700, 10}, {990, 10}, {990, 290}, {700, 290}}}}
	board.Regions = []pcbmodel.Region{left, right}
	routing := solveRequest().Routing
	routing.PlaneDemands = []pcbsolve.PlaneDemand{
		{ID: "a", Net: "A", Pad: "U1.1", MaxVias: 1, Group: "g"},
		{ID: "b", Net: "A", Pad: "J1.1", MaxVias: 1, Group: "g"},
	}
	// Islands are far apart, so one island cannot host both pads.
	terms, unmet, _, err := pcbsolve.PlaneCoverage(context.Background(), board, routing)
	if err != nil {
		t.Fatal(err)
	}
	if len(terms) != 0 || len(unmet) != 2 {
		t.Fatalf("group split across islands should be unmet: terms=%v unmet=%v", terms, unmet)
	}
	// A single wide island lets the group succeed with one shared region.
	board.Regions = []pcbmodel.Region{{ID: "wide", Kind: "copper", Net: "A", Layer: 15, Rules: []string{"plane"},
		Contours: [][]pcbmodel.Point{{{10, 10}, {990, 10}, {990, 290}, {10, 290}}}}}
	terms, unmet, _, err = pcbsolve.PlaneCoverage(context.Background(), board, routing)
	if err != nil {
		t.Fatal(err)
	}
	if len(terms) != 2 || len(unmet) != 0 {
		t.Fatalf("group on one island should be met: terms=%v unmet=%v", terms, unmet)
	}
	if terms[0].PlaneRegion != terms[1].PlaneRegion || terms[0].PlaneLayer != terms[1].PlaneLayer {
		t.Fatalf("group members landed on different islands: %+v", terms)
	}
}

func TestPlaneGroupRejectsMixedNets(t *testing.T) {
	board := solveBoard()
	board.Stackup.Copper = []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 15, Name: "IN1", Role: "plane", PlaneNet: "A"}, {ID: 16, Name: "IN2", Role: "plane", PlaneNet: "B"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}
	req := solveRequest()
	req.Routing.PlaneDemands = []pcbsolve.PlaneDemand{
		{ID: "pa", Net: "A", Pad: "U1.1", MaxVias: 1, Group: "g"},
		{ID: "pb", Net: "B", Pad: "U1.2", MaxVias: 1, Group: "g"},
	}
	if _, err := pcbsolve.Solve(context.Background(), board, req); err == nil || !strings.Contains(err.Error(), "mixes nets") {
		t.Fatalf("group mixing nets was accepted: %v", err)
	}
}

// Check rejects a group whose members land on different islands even when each
// witness is valid on its own.
func TestPlaneGroupCheckRejectsSplitIslands(t *testing.T) {
	board := solveBoard()
	board.Stackup.Copper = []pcbmodel.Layer{
		{ID: 1, Name: "TOP", Role: "signal"},
		{ID: 15, Name: "IN1", Role: "plane", PlaneNet: "B"},
		{ID: 16, Name: "IN2", Role: "plane", PlaneNet: "B"},
		{ID: 2, Name: "BOTTOM", Role: "signal"},
	}
	shape := [][]pcbmodel.Point{{{20, 20}, {280, 20}, {280, 200}, {20, 200}}}
	board.Regions = []pcbmodel.Region{
		{ID: "p", Kind: "copper", Net: "B", Layer: 15, Rules: []string{"plane"}, Contours: shape},
		{ID: "p", Kind: "copper", Net: "B", Layer: 16, Rules: []string{"plane"}, Contours: shape},
	}
	req := solveRequest()
	req.Layout.Groups = nil
	req.Layout.MaxCandidates = 1
	req.Routing.PlaneDemands = []pcbsolve.PlaneDemand{
		{ID: "pa", Net: "B", Pad: "U1.2", MaxVias: 1, Group: "g"},
		{ID: "pb", Net: "B", Pad: "J1.2", MaxVias: 1, Group: "g"},
	}
	board.Components = board.Components[:2]
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || rep.Status != pcbsolve.Pass || len(rep.Candidates) != 1 {
		t.Fatalf("group solve: %v %+v", err, rep)
	}
	candidate := rep.Candidates[0]
	if err := pcbsolve.Check(context.Background(), board, req, candidate); err != nil {
		t.Fatalf("same-island group rejected: %v", err)
	}
	// Both plane layers share identical geometry, so moving one witness to the
	// other island still passes its own verification but breaks the group.
	split := candidate
	split.PlaneTerminations = append([]pcbsolve.PlaneTermination(nil), candidate.PlaneTerminations...)
	target := 0
	moved := split.PlaneTerminations[target]
	moved.PlaneLayer = 16
	moved.Vias = append([]pcbrouting.RouteVia(nil), moved.Vias...)
	moved.Vias[0].To = 16
	split.PlaneTerminations[target] = moved
	if err := pcbsolve.Check(context.Background(), board, req, split); err == nil || !strings.Contains(err.Error(), "different islands") {
		t.Fatalf("split-island group accepted: %v", err)
	}
}

// Plane layers remain non-routing space even though vias may pass through them.
func TestMultilayerPlaneLayerIsNotRoutable(t *testing.T) {
	board := solveBoard()
	board.Stackup.Copper = []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 15, Name: "IN1", Role: "signal"}, {ID: 16, Name: "IN2", Role: "plane", PlaneNet: "GND"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}
	plane := solveRequest()
	plane.Routing.Demands[0].Layers = []int{16}
	plane.Routing.Demands[0].MaxVias = 0
	if _, err := pcbsolve.Solve(context.Background(), board, plane); err == nil || !strings.Contains(err.Error(), "plane or duplicate layer") {
		t.Fatalf("plane layer demand not refused: %v", err)
	}
}

func TestExistingDifferentNetCopperRegionBlocksTracksAndVias(t *testing.T) {
	board := solveBoard()
	board.Components = board.Components[:2]
	board.Regions = []pcbmodel.Region{{ID: "fixed-copper", Kind: "copper", Net: "GND", Layer: 1, Points: []pcbmodel.Point{{140, 5}, {160, 5}, {160, 215}, {140, 215}}}}
	req := solveRequest()
	req.Layout.Groups = nil
	req.Layout.MaxCandidates = 1
	req.Routing.MaxDetour = 20
	req.Routing.Demands = []pcbsolve.Demand{{ID: "a", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1}, MaxVias: 0}}
	rep, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Status == pcbsolve.Pass {
		t.Fatalf("route crossed different-net materialized copper: %+v", rep.Candidates)
	}
}

func TestMetamorphicTranslationRotationAndInputOrderPreserveConclusion(t *testing.T) {
	baseBoard, baseReq := solveBoard(), solveRequest()
	base, err := pcbsolve.Solve(context.Background(), baseBoard, baseReq)
	if err != nil || len(base.Candidates) == 0 {
		t.Fatal(err)
	}
	assertEquivalent := func(name string, board pcbmodel.Board, req pcbsolve.Request) {
		t.Helper()
		report, err := pcbsolve.Solve(context.Background(), board, req)
		if err != nil || report.Status != base.Status || len(report.Candidates) == 0 {
			t.Fatalf("%s: %v %+v", name, err, report)
		}
		a, b := base.Candidates[0].Metrics, report.Candidates[0].Metrics
		if a.MovedGroups != b.MovedGroups || a.Rotations != b.Rotations || a.NewVias != b.NewVias || math.Abs(a.TotalDistance-b.TotalDistance) > 1e-6 || math.Abs(a.RouteLength-b.RouteLength) > 1e-6 || a.Bends != b.Bends {
			t.Fatalf("%s changed electrical/metric conclusion: base=%+v got=%+v", name, a, b)
		}
		if err := pcbsolve.Check(context.Background(), board, req, report.Candidates[0]); err != nil {
			t.Fatalf("%s independent check: %v", name, err)
		}
	}

	translated := transformSolveBoard(baseBoard, pcbmodel.Transform{DX: 400, DY: -250})
	translated.SemanticHash = "translated"
	assertEquivalent("translate", translated, baseReq)

	rotation := pcbmodel.Transform{Pivot: pcbmodel.Point{150, 110}, RotationDelta: 90}
	rotated := transformSolveBoard(baseBoard, rotation)
	rotated.SemanticHash = "rotated"
	rotatedReq := baseReq
	rotatedReq.Layout.Groups = append([]pcblayout.Group(nil), baseReq.Layout.Groups...)
	for i := range rotatedReq.Layout.Groups {
		rotatedReq.Layout.Groups[i].Offsets = append([]pcblayout.Offset(nil), rotatedReq.Layout.Groups[i].Offsets...)
		for j, offset := range rotatedReq.Layout.Groups[i].Offsets {
			rotatedReq.Layout.Groups[i].Offsets[j] = pcblayout.Offset{X: -offset.Y, Y: offset.X}
		}
	}
	assertEquivalent("rotate-90", rotated, rotatedReq)

	reorderedBoard := baseBoard
	reorderedBoard.Components = append([]pcbmodel.Component(nil), baseBoard.Components...)
	slices.Reverse(reorderedBoard.Components)
	reorderedReq := baseReq
	reorderedReq.Routing.Demands = append([]pcbsolve.Demand(nil), baseReq.Routing.Demands...)
	slices.Reverse(reorderedReq.Routing.Demands)
	assertEquivalent("input-order", reorderedBoard, reorderedReq)
}

func transformSolveBoard(board pcbmodel.Board, transform pcbmodel.Transform) pcbmodel.Board {
	out := board
	out.Outline.Points = make([]pcbmodel.Point, len(board.Outline.Points))
	box := pcbmodel.BBox{MinX: math.Inf(1), MinY: math.Inf(1), MaxX: math.Inf(-1), MaxY: math.Inf(-1)}
	for i, point := range board.Outline.Points {
		out.Outline.Points[i] = transform.Point(point)
		box.MinX, box.MaxX = math.Min(box.MinX, out.Outline.Points[i][0]), math.Max(box.MaxX, out.Outline.Points[i][0])
		box.MinY, box.MaxY = math.Min(box.MinY, out.Outline.Points[i][1]), math.Max(box.MaxY, out.Outline.Points[i][1])
	}
	out.Outline.BBox = box
	out.Components = make([]pcbmodel.Component, len(board.Components))
	for i, component := range board.Components {
		out.Components[i] = transform.Component(component)
	}
	out.Tracks = make([]pcbmodel.Track, len(board.Tracks))
	for i, track := range board.Tracks {
		out.Tracks[i] = transform.Track(track)
	}
	out.Vias = make([]pcbmodel.Via, len(board.Vias))
	for i, via := range board.Vias {
		out.Vias[i] = transform.Via(via)
	}
	out.Regions = make([]pcbmodel.Region, len(board.Regions))
	for i, region := range board.Regions {
		out.Regions[i] = transform.Region(region)
	}
	return out
}

func TestThroughHolePadBlocksBothCopperLayers(t *testing.T) {
	board := solveBoard()
	board.Components = board.Components[:2]
	board.Components[0].Pads[0].Layer = pcbmodel.LayerMulti
	board.Components[1].Pads[0].Layer = pcbmodel.LayerMulti
	board.Components = append(board.Components, pcbmodel.Component{Ref: "TH1", Side: 1, Anchor: pcbmodel.Point{150, 80}, BBox: pcbmodel.BBox{MinX: 145, MinY: 75, MaxX: 155, MaxY: 85}, Pads: []pcbmodel.Pad{{Number: "1", Net: "BLOCK", Layer: pcbmodel.LayerMulti, Center: pcbmodel.Point{150, 80}, Width: 12, Height: 12, Shape: "circle"}}})
	req := solveRequest()
	req.Layout.Groups = nil
	req.Layout.MaxCandidates = 1
	req.Routing.Demands = []pcbsolve.Demand{{ID: "a", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{2}, MaxVias: 0}}
	report, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status == pcbsolve.Pass {
		t.Fatalf("BOTTOM route crossed through-hole pad: %+v", report.Candidates)
	}
}

func TestRoutingExhaustionDoesNotTriggerFurtherMoveAttribution(t *testing.T) {
	board, req := solveBoard(), solveRequest()
	layout, err := pcblayout.Generate(board, req.Layout)
	if err != nil {
		t.Fatal(err)
	}
	req.MaxStates = layout.States + 1
	req.Routing.MaxStates = 100
	report, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Exhausted || len(report.Candidates) != 0 || len(report.Attempts) != 1 {
		t.Fatalf("budget exhaustion was treated as route feedback: %+v", report)
	}
}

func TestRouteFeedbackCanDisplaceASecondCompleteGroup(t *testing.T) {
	board, req := solveBoard(), solveRequest()
	board.Components = append(board.Components,
		pcbmodel.Component{Ref: "M2", Side: 1, Anchor: pcbmodel.Point{150, 160}, BBox: pcbmodel.BBox{MinX: 140, MinY: 140, MaxX: 160, MaxY: 180}, Pads: []pcbmodel.Pad{pad("1", "Z", 150, 150), pad("2", "W", 150, 170)}},
		pcbmodel.Component{Ref: "C2", Side: 1, Anchor: pcbmodel.Point{180, 160}, BBox: pcbmodel.BBox{MinX: 170, MinY: 150, MaxX: 190, MaxY: 170}, Pads: []pcbmodel.Pad{pad("1", "Z", 175, 160), pad("2", "GND", 185, 160)}},
	)
	req.Layout.Groups = append(req.Layout.Groups, pcblayout.Group{ID: "dependent", AnchorRef: "M2", Refs: []string{"M2", "C2"}, Offsets: []pcblayout.Offset{{}, {X: 60}}})
	report, err := pcbsolve.Solve(context.Background(), board, req)
	if err != nil || report.Status != pcbsolve.Pass || len(report.Candidates) == 0 {
		t.Fatalf("multi-group solve: %v %+v", err, report)
	}
	candidate := report.Candidates[0]
	if candidate.Metrics.MovedGroups != 2 {
		t.Fatalf("dependent group did not make way as a complete group: %+v", candidate)
	}
	m2, _ := candidate.Board.Component("M2")
	c2, _ := candidate.Board.Component("C2")
	if m2.Anchor != (pcbmodel.Point{210, 160}) || c2.Anchor != (pcbmodel.Point{240, 160}) {
		t.Fatalf("dependent group projection is incomplete: M2=%v C2=%v", m2.Anchor, c2.Anchor)
	}
	if err := pcbsolve.Check(context.Background(), board, req, candidate); err != nil {
		t.Fatal(err)
	}
}
