package evalcheck_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve/evalcheck"
)

func loadCase(t *testing.T) (pcbmodel.Board, pcbsolve.Request, []pcbrouting.JointCandidate) {
	t.Helper()
	dir := filepath.Join("..", "testdata", "fixed-route-order")
	var board pcbmodel.Board
	var request pcbsolve.Request
	var witness []pcbrouting.JointCandidate
	read := func(name string, dst any) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
	}
	read("board.json", &board)
	read("request.json", &request)
	read("witness.json", &witness)
	return board, request, witness
}

func TestVerifyPublishedWitness(t *testing.T) {
	board, request, witness := loadCase(t)
	report, err := evalcheck.Verify(board, request, witness)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != evalcheck.Pass {
		t.Fatalf("witness should pass: %+v", report)
	}
	if report.RouteLength <= 0 || report.Bends != 4 {
		t.Fatalf("unexpected witness metrics: %+v", report)
	}
	if len(report.CheckedRules) == 0 || len(report.Unsupported) == 0 {
		t.Fatal("report must declare what it covered and what it did not")
	}
}

func TestVerifyRejectsCrossingStraightRoute(t *testing.T) {
	board, request, witness := loadCase(t)
	for i := range witness {
		if witness[i].DemandID == "a" {
			witness[i].Routes[0].Points = []pcbmodel.Point{{30, 100}, {270, 100}}
		}
	}
	report, err := evalcheck.Verify(board, request, witness)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != evalcheck.Fail {
		t.Fatalf("crossing witness should fail: %+v", report)
	}
}

func TestVerifyRejectsWrongNetAndThinTrack(t *testing.T) {
	board, request, witness := loadCase(t)
	for i := range witness {
		if witness[i].DemandID == "b" {
			witness[i].Routes[0].Net = "A"
		}
	}
	report, err := evalcheck.Verify(board, request, witness)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != evalcheck.Fail {
		t.Fatalf("wrong net should fail: %+v", report)
	}

	_, _, witness = loadCase(t)
	for i := range witness {
		if witness[i].DemandID == "a" {
			witness[i].Routes[0].Width = 3
		}
	}
	report, err = evalcheck.Verify(board, request, witness)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != evalcheck.Fail {
		t.Fatalf("thin track should fail: %+v", report)
	}
}

func TestVerifyDeclaresViaWitnessUnsupported(t *testing.T) {
	board, request, witness := loadCase(t)
	for i := range witness {
		if witness[i].DemandID == "a" {
			witness[i].Vias = []pcbrouting.RouteVia{{ID: "v1", Net: "A", At: pcbmodel.Point{80, 100}, Diameter: 16, Drill: 8, From: 1, To: 2}}
		}
	}
	report, err := evalcheck.Verify(board, request, witness)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != evalcheck.Unsupported {
		t.Fatalf("via witness must be declared unsupported: %+v", report)
	}
}

func TestVerifyIgnoresUnrelatedExistingCopper(t *testing.T) {
	cases := map[string]func(*pcbmodel.Board){
		"same-net tracks joined at one point": func(b *pcbmodel.Board) {
			b.Tracks = []pcbmodel.Track{
				{ID: "g1", Net: "GND", Layer: 1, Width: 4, Points: []pcbmodel.Point{{20, 20}, {60, 20}}},
				{ID: "g2", Net: "GND", Layer: 1, Width: 4, Points: []pcbmodel.Point{{60, 20}, {60, 40}}},
			}
		},
		"other-net track on the other layer": func(b *pcbmodel.Board) {
			b.Tracks = []pcbmodel.Track{{ID: "bot", Net: "GND", Layer: 2, Width: 4, Points: []pcbmodel.Point{{200, 20}, {200, 180}}}}
		},
		"same-net track touching the witness": func(b *pcbmodel.Board) {
			b.Tracks = []pcbmodel.Track{{ID: "a2", Net: "A", Layer: 1, Width: 4, Points: []pcbmodel.Point{{150, 70}, {150, 40}}}}
		},
		"via sitting on its own existing track": func(b *pcbmodel.Board) {
			b.Tracks = []pcbmodel.Track{{ID: "g", Net: "GND", Layer: 1, Width: 4, Points: []pcbmodel.Point{{20, 160}, {60, 160}}}}
			b.Vias = []pcbmodel.Via{{ID: "gv", Net: "GND", At: pcbmodel.Point{60, 160}, Diameter: 16, Drill: 8, From: 1, To: 2}}
		},
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			board, request, witness := loadCase(t)
			edit(&board)
			report, err := evalcheck.Verify(board, request, witness)
			if err != nil {
				t.Fatal(err)
			}
			if report.Status != evalcheck.Pass {
				t.Fatalf("unrelated copper must not fail the witness: %+v", report)
			}
		})
	}
}

func TestVerifyRejectsForeignCopperOnRoute(t *testing.T) {
	cases := map[string]func(*pcbmodel.Board){
		"other-net pad on route a": func(b *pcbmodel.Board) {
			b.Components = append(b.Components, pcbmodel.Component{
				Ref: "CX", Side: 1, Anchor: pcbmodel.Point{150, 70}, Locked: true,
				BBox: pcbmodel.BBox{MinX: 145, MinY: 65, MaxX: 155, MaxY: 75},
				Pads: []pcbmodel.Pad{{Number: "1", Net: "C", Layer: 1, Center: pcbmodel.Point{150, 70}, Width: 6, Height: 6, Shape: "circle"}},
			})
		},
		"other-net through-hole pad on route a": func(b *pcbmodel.Board) {
			b.Components = append(b.Components, pcbmodel.Component{
				Ref: "JX", Side: 2, Anchor: pcbmodel.Point{150, 70}, Locked: true,
				BBox: pcbmodel.BBox{MinX: 145, MinY: 65, MaxX: 155, MaxY: 75},
				Pads: []pcbmodel.Pad{{Number: "1", Net: "C", Layer: pcbmodel.LayerMulti, Center: pcbmodel.Point{150, 70}, Width: 6, Height: 6, Shape: "circle"}},
			})
		},
		"other-net track crossing on the same layer": func(b *pcbmodel.Board) {
			b.Tracks = []pcbmodel.Track{{ID: "c", Net: "C", Layer: 1, Width: 4, Points: []pcbmodel.Point{{200, 20}, {200, 180}}}}
		},
		"other-net via on route a": func(b *pcbmodel.Board) {
			b.Vias = []pcbmodel.Via{{ID: "cv", Net: "C", At: pcbmodel.Point{150, 70}, Diameter: 16, Drill: 8, From: 1, To: 2}}
		},
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			board, request, witness := loadCase(t)
			edit(&board)
			report, err := evalcheck.Verify(board, request, witness)
			if err != nil {
				t.Fatal(err)
			}
			if report.Status != evalcheck.Fail {
				t.Fatalf("foreign copper on the route must fail the witness: %+v", report)
			}
		})
	}
}
