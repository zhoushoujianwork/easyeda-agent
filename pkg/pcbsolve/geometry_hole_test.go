package pcbsolve

import (
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

func holeBoard() pcbmodel.Board {
	return pcbmodel.Board{
		SchemaVersion: 1,
		Units:         "mil",
		SemanticHash:  "hole-fixture",
		Outline: pcbmodel.Outline{
			Source: "polygon",
			BBox:   pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 400, MaxY: 400},
			Points: []pcbmodel.Point{{0, 0}, {400, 0}, {400, 400}, {0, 400}},
		},
		Stackup: pcbmodel.Stackup{Copper: []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}},
		Rules: pcbmodel.Rules{
			Source:            "fixture",
			Clearance:         2,
			TrackTrack:        2,
			CopperToEdge:      2,
			TrackWidthMinimum: 2,
			ViaDiameter:       12,
			ViaDrill:          8,
			HoleClearance:     6,
			HoleToHole:        10,
		},
	}
}

func TestViaClearRejectsThroughHolePadDrillSpacing(t *testing.T) {
	board := holeBoard()
	board.Components = []pcbmodel.Component{{
		Ref: "J1",
		Pads: []pcbmodel.Pad{{
			Number: "1", Net: "GND", Layer: pcbmodel.LayerMulti,
			Center: pcbmodel.Point{50, 50}, Width: 20, Height: 20, Shape: "circle", Drill: 8,
		}},
	}}
	demand := Demand{ID: "N1", Net: "N1"}
	if viaClear(board, demand, pcbmodel.Point{50, 50}, nil, nil) {
		t.Fatal("via on the pad drill was accepted")
	}
	if viaClear(board, demand, pcbmodel.Point{65, 50}, nil, nil) {
		t.Fatal("via inside hole-to-hole spacing was accepted")
	}
	if !viaClear(board, demand, pcbmodel.Point{70, 50}, nil, nil) {
		t.Fatal("via outside pad copper and hole spacing was rejected")
	}
}

func TestViaClearRejectsHoleClearanceToDifferentNetTrack(t *testing.T) {
	board := holeBoard()
	board.Tracks = []pcbmodel.Track{{ID: "T1", Net: "GND", Layer: 1, Width: 4, Points: []pcbmodel.Point{{80, 0}, {80, 100}}}}
	demand := Demand{ID: "N1", Net: "N1"}
	if viaClear(board, demand, pcbmodel.Point{70, 50}, nil, nil) {
		t.Fatal("via inside hole clearance to a different-net track was accepted")
	}
	if !viaClear(board, demand, pcbmodel.Point{60, 50}, nil, nil) {
		t.Fatal("via outside hole clearance was rejected")
	}
}

func TestViaClearRejectsEarlierReservationHole(t *testing.T) {
	board := holeBoard()
	demand := Demand{ID: "N1", Net: "N1"}
	selected := []pcbrouting.JointCandidate{{
		DemandID: "N1",
		Vias:     []pcbrouting.RouteVia{{ID: "N1/v1", Net: "N1", At: pcbmodel.Point{100, 50}, Diameter: 12, Drill: 8}},
	}}
	if viaClear(board, demand, pcbmodel.Point{90, 50}, selected, nil) {
		t.Fatal("via inside an earlier reservation's hole spacing was accepted")
	}
	if !viaClear(board, demand, pcbmodel.Point{80, 50}, selected, nil) {
		t.Fatal("via outside reservation hole spacing was rejected")
	}
}
