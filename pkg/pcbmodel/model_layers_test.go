package pcbmodel_test

// A4 model negatives: stackup declarations, plane nets and inner-layer copper
// must be classified, not silently dropped. These tests pin the diagnostics
// that the solvers rely on to fail closed on multi-layer input.

import (
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
)

func layerFixture(copper []pcbmodel.Layer) pcbmodel.Board {
	return pcbmodel.Board{
		SchemaVersion: 1,
		Units:         "mil",
		Outline:       pcbmodel.Outline{Source: "polygon", BBox: pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 100, MaxY: 100}, Points: []pcbmodel.Point{{0, 0}, {100, 0}, {100, 100}, {0, 100}}},
		Stackup:       pcbmodel.Stackup{Copper: copper},
		Rules:         pcbmodel.Rules{Source: "fixture", Clearance: 5, TrackTrack: 5, CopperToEdge: 5, TrackWidthMinimum: 4, ViaDiameter: 16, ViaDrill: 8},
		Components: []pcbmodel.Component{{
			Ref: "U1", Side: pcbmodel.LayerTop, Anchor: pcbmodel.Point{50, 50},
			BBox: pcbmodel.BBox{MinX: 40, MinY: 40, MaxX: 60, MaxY: 60},
			Pads: []pcbmodel.Pad{{Number: "1", Net: "SIG", Layer: pcbmodel.LayerTop, Center: pcbmodel.Point{50, 50}, Width: 10, Height: 10, Shape: "rect"}},
		}},
	}
}

func fourLayerStackup() []pcbmodel.Layer {
	return []pcbmodel.Layer{
		{ID: pcbmodel.LayerTop, Name: "TOP", Role: "signal"},
		{ID: 15, Name: "GND", Role: "plane", PlaneNet: "GND"},
		{ID: 16, Name: "PWR", Role: "plane", PlaneNet: "+3V3"},
		{ID: pcbmodel.LayerBottom, Name: "BOTTOM", Role: "signal"},
	}
}

func sixLayerStackup() []pcbmodel.Layer {
	return []pcbmodel.Layer{
		{ID: pcbmodel.LayerTop, Name: "TOP", Role: "signal"},
		{ID: 15, Name: "GND", Role: "plane", PlaneNet: "GND"},
		{ID: 16, Name: "PWR", Role: "plane", PlaneNet: "+3V3"},
		{ID: 17, Name: "GND2", Role: "plane", PlaneNet: "GND"},
		{ID: 18, Name: "PWR2", Role: "plane", PlaneNet: "+3V3"},
		{ID: pcbmodel.LayerBottom, Name: "BOTTOM", Role: "signal"},
	}
}

func TestBoardValidateAcceptsDeclaredFourAndSixLayerStackups(t *testing.T) {
	for name, copper := range map[string][]pcbmodel.Layer{"four": fourLayerStackup(), "six": sixLayerStackup()} {
		board := layerFixture(copper)
		if err := board.Validate(false); err != nil {
			t.Fatalf("%s-layer stackup with measured plane nets was rejected: %v", name, err)
		}
	}
}

func TestBoardValidateRejectsMalformedStackupsWithSpecificDiagnostics(t *testing.T) {
	cases := []struct {
		name    string
		board   pcbmodel.Board
		wantSub string
	}{
		{
			name: "duplicate layer id",
			board: layerFixture([]pcbmodel.Layer{
				{ID: pcbmodel.LayerTop, Role: "signal"},
				{ID: 15, Role: "plane", PlaneNet: "GND"},
				{ID: 15, Role: "plane", PlaneNet: "GND"},
				{ID: pcbmodel.LayerBottom, Role: "signal"},
			}),
			wantSub: "duplicate copper layer 15",
		},
		{
			name: "unknown role",
			board: layerFixture([]pcbmodel.Layer{
				{ID: pcbmodel.LayerTop, Role: "signal"},
				{ID: 15, Role: "mixed"},
				{ID: 16, Role: "plane", PlaneNet: "+3V3"},
				{ID: pcbmodel.LayerBottom, Role: "signal"},
			}),
			wantSub: `unknown role "mixed"`,
		},
		{
			name: "empty role",
			board: layerFixture([]pcbmodel.Layer{
				{ID: pcbmodel.LayerTop, Role: ""},
				{ID: pcbmodel.LayerBottom, Role: "signal"},
			}),
			wantSub: "unknown role",
		},
		{
			name: "plane without net",
			board: layerFixture([]pcbmodel.Layer{
				{ID: pcbmodel.LayerTop, Role: "signal"},
				{ID: 15, Role: "plane"},
				{ID: 16, Role: "plane", PlaneNet: "+3V3"},
				{ID: pcbmodel.LayerBottom, Role: "signal"},
			}),
			wantSub: "plane layer 15 is missing its measured plane net",
		},
		{
			name: "pad on undeclared layer",
			board: func() pcbmodel.Board {
				board := layerFixture([]pcbmodel.Layer{{ID: pcbmodel.LayerTop, Role: "signal"}, {ID: pcbmodel.LayerBottom, Role: "signal"}})
				board.Components[0].Pads = append(board.Components[0].Pads, pcbmodel.Pad{Number: "2", Net: "SIG", Layer: 15, Center: pcbmodel.Point{55, 50}, Width: 10, Height: 10, Shape: "rect"})
				return board
			}(),
			wantSub: "uses undeclared layer 15",
		},
		{
			name: "track on undeclared inner layer",
			board: func() pcbmodel.Board {
				board := layerFixture([]pcbmodel.Layer{{ID: pcbmodel.LayerTop, Role: "signal"}, {ID: pcbmodel.LayerBottom, Role: "signal"}})
				board.Tracks = []pcbmodel.Track{{ID: "inner", Net: "SIG", Layer: 15, Width: 4, Points: []pcbmodel.Point{{10, 10}, {20, 10}}}}
				return board
			}(),
			wantSub: "track \"inner\" uses undeclared copper layer 15",
		},
		{
			name: "via between undeclared layers",
			board: func() pcbmodel.Board {
				board := layerFixture([]pcbmodel.Layer{{ID: pcbmodel.LayerTop, Role: "signal"}, {ID: pcbmodel.LayerBottom, Role: "signal"}})
				board.Vias = []pcbmodel.Via{{ID: "blind", Net: "SIG", At: pcbmodel.Point{50, 50}, From: 1, To: 15, Diameter: 16, Drill: 8}}
				return board
			}(),
			wantSub: "spans undeclared copper layer 1->15",
		},
		{
			name: "via without layer change",
			board: func() pcbmodel.Board {
				board := layerFixture([]pcbmodel.Layer{{ID: pcbmodel.LayerTop, Role: "signal"}, {ID: pcbmodel.LayerBottom, Role: "signal"}})
				board.Vias = []pcbmodel.Via{{ID: "flat", Net: "SIG", At: pcbmodel.Point{50, 50}, From: 1, To: 1, Diameter: 16, Drill: 8}}
				return board
			}(),
			wantSub: "does not change copper layer",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			err := test.board.Validate(false)
			if err == nil {
				t.Fatalf("malformed stackup was accepted")
			}
			if !strings.Contains(err.Error(), test.wantSub) {
				t.Fatalf("diagnostic %q does not mention %q", err, test.wantSub)
			}
		})
	}
}

func TestTwoLayerBoundaryReportsDeclaredLayerCount(t *testing.T) {
	for name, want := range map[string]string{"four": "declares 4", "six": "declares 6"} {
		board := layerFixture(fourLayerStackup())
		if name == "six" {
			board.Stackup.Copper = sixLayerStackup()
		}
		err := board.Validate(true)
		if err == nil {
			t.Fatalf("%s-layer board passed two-layer validation", name)
		}
		if !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "unsupported") {
			t.Fatalf("%s-layer diagnostic %q must state the declared count and that multi-layer solving is unsupported", name, err)
		}
	}
}
