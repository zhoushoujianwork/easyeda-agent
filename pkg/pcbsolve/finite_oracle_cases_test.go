package pcbsolve_test

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcblayout"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve"
)

func oraclePad(number, net string, x, y, width, height float64) pcbmodel.Pad {
	return pcbmodel.Pad{Number: number, Net: net, Layer: 1, Center: pcbmodel.Point{x, y}, Width: width, Height: height, Shape: "rect"}
}

func oracleStraight(id string, layer int, from, to pcbmodel.Point) oraclePath {
	return oraclePath{ID: id, Segments: []oracleSegment{{Layer: layer, Points: []pcbmodel.Point{from, to}}}}
}

func oracleCaseA() (oracleModel, pcbsolve.Request) {
	board := pcbmodel.Board{
		SchemaVersion: 1, Units: "mil", SemanticHash: "finite-oracle-a",
		Outline: pcbmodel.Outline{Source: "polygon", BBox: pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 300, MaxY: 220}, Points: []pcbmodel.Point{{0, 0}, {300, 0}, {300, 220}, {0, 220}}},
		Stackup: pcbmodel.Stackup{Copper: []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}},
		Rules:   pcbmodel.Rules{Source: "fixture", Clearance: 5, TrackTrack: 5, CopperToEdge: 5, TrackWidthMinimum: 4, ViaDiameter: 16, ViaDrill: 8},
		Components: []pcbmodel.Component{
			{Ref: "U1", Side: 1, Anchor: pcbmodel.Point{30, 80}, Locked: true, BBox: pcbmodel.BBox{MinX: 20, MinY: 40, MaxX: 40, MaxY: 120}, Pads: []pcbmodel.Pad{oraclePad("1", "A", 30, 80, 10, 10), oraclePad("2", "B", 30, 140, 10, 10)}},
			{Ref: "J1", Side: 1, Anchor: pcbmodel.Point{270, 80}, Locked: true, BBox: pcbmodel.BBox{MinX: 260, MinY: 40, MaxX: 280, MaxY: 120}, Pads: []pcbmodel.Pad{oraclePad("1", "A", 270, 80, 10, 10), oraclePad("2", "B", 270, 140, 10, 10)}},
			{Ref: "M1", Side: 1, Anchor: pcbmodel.Point{150, 80}, BBox: pcbmodel.BBox{MinX: 140, MinY: 70, MaxX: 160, MaxY: 90}, Pads: []pcbmodel.Pad{oraclePad("1", "X", 150, 80, 10, 10)}},
			{Ref: "M2", Side: 1, Anchor: pcbmodel.Point{150, 140}, BBox: pcbmodel.BBox{MinX: 140, MinY: 130, MaxX: 160, MaxY: 150}, Pads: []pcbmodel.Pad{oraclePad("1", "Y", 150, 140, 10, 10)}},
		},
		Tracks: []pcbmodel.Track{
			{ID: "a-low", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{0, 70}, {300, 70}}},
			{ID: "a-high", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{0, 90}, {300, 90}}},
			{ID: "b-low", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{0, 130}, {300, 130}}},
			{ID: "b-high", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{0, 150}, {300, 150}}},
		},
	}
	model := oracleModel{
		Board:  board,
		MinGap: 5,
		Budget: 1000,
		Groups: []oracleGroup{
			{ID: "g1", AnchorRef: "M1", Refs: []string{"M1"}, Poses: []oraclePose{{Group: "g1"}, {Group: "g1", DY: 30}, {Group: "g1", DY: -30}}},
			{ID: "g2", AnchorRef: "M2", Refs: []string{"M2"}, Poses: []oraclePose{{Group: "g2"}, {Group: "g2", DY: 30}, {Group: "g2", DY: -30}}},
		},
		Demands: []oracleDemand{
			{ID: "a", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1}, MaxVias: 0, Paths: []oraclePath{oracleStraight("a-straight", 1, pcbmodel.Point{30, 80}, pcbmodel.Point{270, 80})}},
			{ID: "b", Net: "B", From: "U1.2", To: "J1.2", Width: 4, Layers: []int{1}, MaxVias: 0, Paths: []oraclePath{oracleStraight("b-straight", 1, pcbmodel.Point{30, 140}, pcbmodel.Point{270, 140})}},
		},
	}
	layout := pcblayout.Request{
		MinGap: 5, MaxStates: 1000, MaxCandidates: 3, FixedRefs: []string{"U1", "J1"},
		Groups: []pcblayout.Group{
			{ID: "g1", AnchorRef: "M1", Refs: []string{"M1"}, Offsets: []pcblayout.Offset{{}, {Y: 30}, {Y: -30}}},
			{ID: "g2", AnchorRef: "M2", Refs: []string{"M2"}, Offsets: []pcblayout.Offset{{}, {Y: 30}, {Y: -30}}},
		},
	}
	request := oracleProductionRequest(model, layout)
	request.Routing.MaxDetour = 40
	return model, request
}

func oracleCaseB() (oracleModel, pcbsolve.Request) {
	board := pcbmodel.Board{
		SchemaVersion: 1, Units: "mil", SemanticHash: "finite-oracle-b",
		Outline: pcbmodel.Outline{Source: "polygon", BBox: pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 300, MaxY: 220}, Points: []pcbmodel.Point{{0, 0}, {300, 0}, {300, 220}, {0, 220}}},
		Stackup: pcbmodel.Stackup{Copper: []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}},
		Rules:   pcbmodel.Rules{Source: "fixture", Clearance: 5, TrackTrack: 5, CopperToEdge: 5, TrackWidthMinimum: 4, ViaDiameter: 16, ViaDrill: 8},
		Components: []pcbmodel.Component{
			{Ref: "U1", Side: 1, Anchor: pcbmodel.Point{30, 80}, Locked: true, BBox: pcbmodel.BBox{MinX: 20, MinY: 40, MaxX: 40, MaxY: 160}, Pads: []pcbmodel.Pad{oraclePad("1", "A", 30, 80, 10, 10), oraclePad("2", "B", 30, 140, 10, 10)}},
			{Ref: "J1", Side: 1, Anchor: pcbmodel.Point{270, 80}, Locked: true, BBox: pcbmodel.BBox{MinX: 260, MinY: 40, MaxX: 280, MaxY: 160}, Pads: []pcbmodel.Pad{oraclePad("1", "A", 270, 80, 10, 10), oraclePad("2", "B", 270, 140, 10, 10)}},
			{Ref: "M1", Side: 1, Anchor: pcbmodel.Point{100, 80}, BBox: pcbmodel.BBox{MinX: 85, MinY: 65, MaxX: 115, MaxY: 95}, Pads: []pcbmodel.Pad{oraclePad("1", "X", 100, 80, 30, 30)}},
			{Ref: "M2", Side: 1, Anchor: pcbmodel.Point{180, 140}, BBox: pcbmodel.BBox{MinX: 165, MinY: 125, MaxX: 195, MaxY: 155}, Pads: []pcbmodel.Pad{oraclePad("1", "Y", 180, 140, 30, 30)}},
			{Ref: "M3", Side: 1, Anchor: pcbmodel.Point{120, 180}, BBox: pcbmodel.BBox{MinX: 105, MinY: 165, MaxX: 135, MaxY: 195}, Pads: []pcbmodel.Pad{oraclePad("1", "Z", 120, 180, 30, 30)}},
		},
		Tracks: []pcbmodel.Track{
			{ID: "wall-0", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{150, 0}, {150, 30}}},
			{ID: "wall-1", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{150, 50}, {150, 70}}},
			{ID: "wall-2", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{150, 90}, {150, 130}}},
			{ID: "wall-3", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{150, 150}, {150, 220}}},
		},
	}
	model := oracleModel{
		Board:  board,
		MinGap: 5,
		Budget: 1000,
		Groups: []oracleGroup{
			{ID: "g1", AnchorRef: "M1", Refs: []string{"M1"}, Poses: []oraclePose{{Group: "g1"}, {Group: "g1", DY: 30}}},
			{ID: "g2", AnchorRef: "M2", Refs: []string{"M2"}, Poses: []oraclePose{{Group: "g2"}, {Group: "g2", DY: -30}}},
			{ID: "g3", AnchorRef: "M3", Refs: []string{"M3"}, Poses: []oraclePose{{Group: "g3"}, {Group: "g3", DY: 20}}},
		},
		Demands: []oracleDemand{
			{ID: "a", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1}, MaxVias: 0, Paths: []oraclePath{
				oracleStraight("a-direct", 1, pcbmodel.Point{30, 80}, pcbmodel.Point{270, 80}),
				{ID: "a-detour", Segments: []oracleSegment{{Layer: 1, Points: []pcbmodel.Point{{30, 80}, {70, 40}, {230, 40}, {270, 80}}}}},
			}},
			{ID: "b", Net: "B", From: "U1.2", To: "J1.2", Width: 4, Layers: []int{1}, MaxVias: 0, Paths: []oraclePath{
				oracleStraight("b-direct", 1, pcbmodel.Point{30, 140}, pcbmodel.Point{270, 140}),
				{ID: "b-detour", Segments: []oracleSegment{{Layer: 1, Points: []pcbmodel.Point{{30, 140}, {80, 140}, {140, 80}, {210, 80}, {270, 140}}}}},
			}},
		},
	}
	layout := pcblayout.Request{
		MinGap: 5, MaxStates: 2000, MaxCandidates: 3, FixedRefs: []string{"U1", "J1"},
		Groups: []pcblayout.Group{
			{ID: "g1", AnchorRef: "M1", Refs: []string{"M1"}, Offsets: []pcblayout.Offset{{}, {Y: 30}}},
			{ID: "g2", AnchorRef: "M2", Refs: []string{"M2"}, Offsets: []pcblayout.Offset{{}, {Y: -30}}},
			{ID: "g3", AnchorRef: "M3", Refs: []string{"M3"}, Offsets: []pcblayout.Offset{{}, {Y: 20}}},
		},
	}
	request := oracleProductionRequest(model, layout)
	request.Routing.MaxDetour = 60
	return model, request
}

func oracleCaseVia() (oracleModel, pcbsolve.Request) {
	board := pcbmodel.Board{
		SchemaVersion: 1, Units: "mil", SemanticHash: "finite-oracle-via",
		Outline: pcbmodel.Outline{Source: "polygon", BBox: pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 300, MaxY: 220}, Points: []pcbmodel.Point{{0, 0}, {300, 0}, {300, 220}, {0, 220}}},
		Stackup: pcbmodel.Stackup{Copper: []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}},
		Rules:   pcbmodel.Rules{Source: "fixture", Clearance: 5, TrackTrack: 5, CopperToEdge: 5, TrackWidthMinimum: 4, ViaDiameter: 16, ViaDrill: 8},
		Components: []pcbmodel.Component{
			{Ref: "U1", Side: 1, Anchor: pcbmodel.Point{30, 80}, Locked: true, BBox: pcbmodel.BBox{MinX: 20, MinY: 70, MaxX: 40, MaxY: 90}, Pads: []pcbmodel.Pad{oraclePad("1", "A", 30, 80, 10, 10)}},
			{Ref: "J1", Side: 1, Anchor: pcbmodel.Point{270, 80}, Locked: true, BBox: pcbmodel.BBox{MinX: 260, MinY: 70, MaxX: 280, MaxY: 90}, Pads: []pcbmodel.Pad{oraclePad("1", "A", 270, 80, 10, 10)}},
			{Ref: "M1", Side: 1, Anchor: pcbmodel.Point{60, 180}, BBox: pcbmodel.BBox{MinX: 50, MinY: 170, MaxX: 70, MaxY: 190}, Pads: []pcbmodel.Pad{oraclePad("1", "X", 60, 180, 10, 10)}},
			{Ref: "M2", Side: 1, Anchor: pcbmodel.Point{240, 180}, BBox: pcbmodel.BBox{MinX: 230, MinY: 170, MaxX: 250, MaxY: 190}, Pads: []pcbmodel.Pad{oraclePad("1", "Y", 240, 180, 10, 10)}},
		},
		Tracks: []pcbmodel.Track{{ID: "wall", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{150, 5}, {150, 215}}}},
	}
	via := func(at pcbmodel.Point, from, to int) oracleVia {
		return oracleVia{At: at, From: from, To: to, Diameter: 16, Drill: 8}
	}
	model := oracleModel{
		Board:  board,
		MinGap: 5,
		Budget: 20,
		Groups: []oracleGroup{
			{ID: "g1", AnchorRef: "M1", Refs: []string{"M1"}, Poses: []oraclePose{{Group: "g1"}, {Group: "g1", DY: 20}}},
			{ID: "g2", AnchorRef: "M2", Refs: []string{"M2"}, Poses: []oraclePose{{Group: "g2"}, {Group: "g2", DY: 20}}},
		},
		Demands: []oracleDemand{{ID: "a", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1, 2}, MaxVias: 2, Paths: []oraclePath{
			{
				ID: "near-vias",
				Segments: []oracleSegment{
					{Layer: 1, Points: []pcbmodel.Point{{30, 80}, {40, 80}}},
					{Layer: 2, Points: []pcbmodel.Point{{40, 80}, {260, 80}}},
					{Layer: 1, Points: []pcbmodel.Point{{260, 80}, {270, 80}}},
				},
				Vias: []oracleVia{via(pcbmodel.Point{40, 80}, 1, 2), via(pcbmodel.Point{260, 80}, 2, 1)},
			},
			{
				ID: "outer-vias",
				Segments: []oracleSegment{
					{Layer: 1, Points: []pcbmodel.Point{{30, 80}, {30, 90}}},
					{Layer: 2, Points: []pcbmodel.Point{{30, 90}, {270, 90}}},
					{Layer: 1, Points: []pcbmodel.Point{{270, 90}, {270, 80}}},
				},
				Vias: []oracleVia{via(pcbmodel.Point{30, 90}, 1, 2), via(pcbmodel.Point{270, 90}, 2, 1)},
			},
		}}},
	}
	layout := pcblayout.Request{
		MinGap: 5, MaxStates: 20, MaxCandidates: 1, FixedRefs: []string{"U1", "J1"},
		Groups: []pcblayout.Group{
			{ID: "g1", AnchorRef: "M1", Refs: []string{"M1"}, Offsets: []pcblayout.Offset{{}, {Y: 20}}},
			{ID: "g2", AnchorRef: "M2", Refs: []string{"M2"}, Offsets: []pcblayout.Offset{{}, {Y: 20}}},
		},
	}
	request := oracleProductionRequest(model, layout)
	request.Routing.MaxDetour = 30
	request.Routing.MaxStates = 100000
	request.MaxStates = 150000
	request.MaxCandidates = 1
	return model, request
}

func oracleCaseChallenge() (oracleModel, pcbsolve.Request) {
	board := pcbmodel.Board{
		SchemaVersion: 1, Units: "mil", SemanticHash: "finite-oracle-challenge",
		Outline: pcbmodel.Outline{Source: "polygon", BBox: pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 300, MaxY: 220}, Points: []pcbmodel.Point{{0, 0}, {300, 0}, {300, 220}, {0, 220}}},
		Stackup: pcbmodel.Stackup{Copper: []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}},
		Rules:   pcbmodel.Rules{Source: "fixture", Clearance: 5, TrackTrack: 5, CopperToEdge: 5, TrackWidthMinimum: 4, ViaDiameter: 16, ViaDrill: 8},
		Components: []pcbmodel.Component{
			{Ref: "U1", Side: 1, Anchor: pcbmodel.Point{30, 80}, Locked: true, BBox: pcbmodel.BBox{MinX: 20, MinY: 60, MaxX: 40, MaxY: 130}, Pads: []pcbmodel.Pad{oraclePad("1", "A", 30, 80, 10, 10), oraclePad("2", "B", 30, 110, 14, 14)}},
			{Ref: "J1", Side: 1, Anchor: pcbmodel.Point{270, 80}, Locked: true, BBox: pcbmodel.BBox{MinX: 260, MinY: 60, MaxX: 280, MaxY: 130}, Pads: []pcbmodel.Pad{oraclePad("1", "A", 270, 80, 10, 10), oraclePad("2", "B", 270, 110, 14, 14)}},
			{Ref: "M1", Side: 1, Anchor: pcbmodel.Point{60, 180}, BBox: pcbmodel.BBox{MinX: 50, MinY: 170, MaxX: 70, MaxY: 190}, Pads: []pcbmodel.Pad{oraclePad("1", "X", 60, 180, 10, 10)}},
			{Ref: "M2", Side: 1, Anchor: pcbmodel.Point{240, 180}, BBox: pcbmodel.BBox{MinX: 230, MinY: 170, MaxX: 250, MaxY: 190}, Pads: []pcbmodel.Pad{oraclePad("1", "Y", 240, 180, 10, 10)}},
		},
		Tracks: []pcbmodel.Track{
			{ID: "wall-low", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{150, 0}, {150, 16}}},
			{ID: "wall-mid", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{150, 38}, {150, 94}}},
			{ID: "wall-high", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{150, 126}, {150, 220}}},
		},
	}
	model := oracleModel{
		Board:  board,
		MinGap: 5,
		Budget: 100,
		Groups: []oracleGroup{
			{ID: "g1", AnchorRef: "M1", Refs: []string{"M1"}, Poses: []oraclePose{{Group: "g1"}, {Group: "g1", DY: 20}}},
			{ID: "g2", AnchorRef: "M2", Refs: []string{"M2"}, Poses: []oraclePose{{Group: "g2"}, {Group: "g2", DY: 20}}},
		},
		Demands: []oracleDemand{
			{ID: "a", Net: "A", From: "U1.1", To: "J1.1", Width: 4, Layers: []int{1}, MaxVias: 0, Paths: []oraclePath{
				{ID: "a-wide", Segments: []oracleSegment{{Layer: 1, Points: []pcbmodel.Point{{30, 80}, {60, 80}, {90, 110}, {210, 110}, {240, 80}, {270, 80}}}}},
				{ID: "a-narrow", Segments: []oracleSegment{{Layer: 1, Points: []pcbmodel.Point{{30, 80}, {30, 54}, {57, 27}, {243, 27}, {270, 54}, {270, 80}}}}},
			}},
			{ID: "b", Net: "B", From: "U1.2", To: "J1.2", Width: 8, Layers: []int{1}, MaxVias: 0, Paths: []oraclePath{
				oracleStraight("b-wide", 1, pcbmodel.Point{30, 110}, pcbmodel.Point{270, 110}),
			}},
		},
	}
	layout := pcblayout.Request{
		MinGap: 5, MaxStates: 100, MaxCandidates: 3, FixedRefs: []string{"U1", "J1"},
		Groups: []pcblayout.Group{
			{ID: "g1", AnchorRef: "M1", Refs: []string{"M1"}, Offsets: []pcblayout.Offset{{}, {Y: 20}}},
			{ID: "g2", AnchorRef: "M2", Refs: []string{"M2"}, Offsets: []pcblayout.Offset{{}, {Y: 20}}},
		},
	}
	request := oracleProductionRequest(model, layout)
	request.Routing.MaxDetour = 80
	return model, request
}

func TestFiniteOracleChallengeSet(t *testing.T) {
	model, request := oracleCaseChallenge()
	result, err := oracleEnumerate(model)
	if err != nil {
		t.Fatalf("challenge oracle enumeration: %v", err)
	}
	if result.Status != oracleOptimal || result.Best == nil {
		t.Fatalf("challenge must be feasible in the finite model: %+v", result)
	}
	t.Logf("challenge oracle leaves=%d optimum=%+v paths=%s", result.Leaves, result.Best.Metrics, oracleAssignmentPaths(result.Best))
	report, err := pcbsolve.Solve(context.Background(), model.Board, request)
	if err != nil {
		t.Fatalf("challenge production solve: %v", err)
	}
	oracleRecordChallenge(t, model, result, report)
}

func oracleAssignmentPaths(assignment *oracleAssignment) string {
	ids := make([]string, 0, len(assignment.Paths))
	for id := range assignment.Paths {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, id+"="+assignment.Paths[id].ID)
	}
	return strings.Join(parts, ",")
}

func TestFiniteOracleCases(t *testing.T) {
	cases := []struct {
		name  string
		build func() (oracleModel, pcbsolve.Request)
	}{
		{name: "two-groups-forced-move", build: oracleCaseA},
		{name: "three-groups-path-choice", build: oracleCaseB},
		{name: "two-layer-via-span", build: oracleCaseVia},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			model, request := test.build()
			result, err := oracleEnumerate(model)
			if err != nil {
				t.Fatalf("oracle enumeration: %v", err)
			}
			if result.Status != oracleOptimal || result.Best == nil {
				t.Fatalf("oracle did not complete the finite model: %+v", result)
			}
			t.Logf("oracle leaves=%d budget=%d optimum=%+v", result.Leaves, result.Budget, result.Best.Metrics)
			report, err := pcbsolve.Solve(context.Background(), model.Board, request)
			if err != nil {
				t.Fatalf("production solve: %v", err)
			}
			oracleAssertProductionOptimal(t, model, result, report)
		})
	}
}

func TestFiniteOracleBudgetExhaustionIsUnknown(t *testing.T) {
	model, _ := oracleCaseB()
	model.Budget = 3
	result, err := oracleEnumerate(model)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != oracleUnknown || result.Best != nil || !result.Stopped {
		t.Fatalf("limited enumeration must stay unknown and make no optimum claim: %+v", result)
	}
	if result.Visited <= model.Budget {
		t.Fatalf("budget was not actually exercised: visited=%d leaves=%d budget=%d", result.Visited, result.Leaves, model.Budget)
	}
}

func TestFiniteOracleInfeasibleCase(t *testing.T) {
	model, request := oracleCaseA()
	// A full-height wall on the only declared layer blocks every declared
	// path, so complete enumeration must report infeasible rather than merely
	// failing to find a solution.
	model.Board.SemanticHash = "finite-oracle-infeasible"
	model.Board.Tracks = append(model.Board.Tracks,
		pcbmodel.Track{ID: "barrier", Net: "WALL", Layer: 1, Width: 4, Points: []pcbmodel.Point{{110, 0}, {110, 220}}})
	result, err := oracleEnumerate(model)
	if err != nil {
		t.Fatalf("infeasible oracle enumeration: %v", err)
	}
	if result.Status != oracleInfeasible || result.Best != nil {
		t.Fatalf("blocked finite model must be infeasible: %+v", result)
	}
	if result.Visited == 0 {
		t.Fatalf("infeasible enumeration did not visit any search node")
	}
	report, err := pcbsolve.Solve(context.Background(), model.Board, request)
	if err != nil {
		t.Fatalf("infeasible production solve: %v", err)
	}
	if len(report.Candidates) > 0 {
		t.Fatalf("production returned a candidate that the independently enumerated model declares infeasible: status=%s reason=%s", report.Status, report.Reason)
	}
	t.Logf("INFEASIBLE: production status=%s reason=%s", report.Status, report.Reason)
}

func TestFiniteOracleRejectsInvalidPathGeometry(t *testing.T) {
	cases := []struct {
		name   string
		points []pcbmodel.Point
		ok     bool
	}{
		{name: "straight", points: []pcbmodel.Point{{0, 0}, {10, 0}}, ok: true},
		{name: "diagonal-45", points: []pcbmodel.Point{{0, 0}, {10, 10}}, ok: true},
		{name: "turn-45", points: []pcbmodel.Point{{0, 0}, {10, 0}, {20, 10}}, ok: true},
		{name: "turn-90", points: []pcbmodel.Point{{0, 0}, {10, 0}, {10, 10}}, ok: false},
		{name: "diagonal-30", points: []pcbmodel.Point{{0, 0}, {10, 5}}, ok: false},
		{name: "degenerate-step", points: []pcbmodel.Point{{0, 0}, {0, 0}, {10, 0}}, ok: false},
	}
	for _, test := range cases {
		err := oracleCheckSegmentGeometry(oracleSegment{Layer: 1, Points: test.points})
		if test.ok && err != nil {
			t.Errorf("%s: valid geometry rejected: %v", test.name, err)
		}
		if !test.ok && err == nil {
			t.Errorf("%s: invalid geometry accepted", test.name)
		}
	}
}

func TestFiniteOracleRejectsViaWithoutLayerChange(t *testing.T) {
	model, _ := oracleCaseVia()
	demand := model.Demands[0]
	path := oraclePath{
		ID: "fake-via",
		Segments: []oracleSegment{
			{Layer: 1, Points: []pcbmodel.Point{{30, 80}, {40, 80}}},
			{Layer: 2, Points: []pcbmodel.Point{{40, 80}, {260, 80}}},
		},
		Vias: []oracleVia{{At: pcbmodel.Point{40, 80}, From: 1, To: 1, Diameter: 16, Drill: 8}},
	}
	if err := oracleCheckPath(model.Board, demand, path, nil); err == nil {
		t.Fatal("layer transition without a matching via span was accepted")
	}
}

func TestFiniteOracleViaSpanRules(t *testing.T) {
	model, _ := oracleCaseVia()
	// A two-layer via must change layer and include both physical layers.
	layers, err := oracleViaSpanLayers(model.Board, oracleVia{From: 1, To: 2})
	if err != nil || len(layers) != 2 || layers[0] != 1 || layers[1] != 2 {
		t.Fatalf("valid two-layer span rejected: layers=%v err=%v", layers, err)
	}
	if _, err := oracleViaSpanLayers(model.Board, oracleVia{From: 1, To: 1}); err == nil {
		t.Fatal("zero-span via accepted")
	}
	if _, err := oracleViaSpanLayers(model.Board, oracleVia{From: 1, To: 3}); err == nil {
		t.Fatal("via using a missing layer accepted")
	}

	fourLayer := model.Board
	fourLayer.Stackup.Copper = []pcbmodel.Layer{
		{ID: 1, Name: "TOP", Role: "signal"},
		{ID: 15, Name: "GND", Role: "plane", PlaneNet: "GND"},
		{ID: 16, Name: "PWR", Role: "plane", PlaneNet: "+3V3"},
		{ID: 20, Name: "BOTTOM", Role: "signal"},
	}
	if _, err := oracleViaSpanLayers(fourLayer, oracleVia{From: 1, To: 15}); err == nil {
		t.Fatal("blind via 1->15 on a four-layer stackup was guessed as supported")
	}
	if _, err := oracleViaSpanLayers(fourLayer, oracleVia{From: 15, To: 20}); err == nil {
		t.Fatal("blind via 15->20 on a four-layer stackup accepted")
	}
	if _, err := oracleViaSpanLayers(fourLayer, oracleVia{From: 15, To: 16}); err == nil {
		t.Fatal("buried via 15->16 on a four-layer stackup accepted")
	}
	if _, err := oracleViaSpanLayers(fourLayer, oracleVia{From: 1, To: 20}); err != nil {
		t.Fatalf("through via 1->20 rejected: %v", err)
	}
}
