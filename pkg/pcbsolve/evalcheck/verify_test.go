package evalcheck_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve/evalcheck"
)

func loadCase(t *testing.T) (pcbmodel.Board, pcbsolve.Request, []pcbrouting.JointCandidate) {
	t.Helper()
	return loadNamedCase(t, "fixed-route-order")
}

func loadNamedCase(t *testing.T, name string) (pcbmodel.Board, pcbsolve.Request, []pcbrouting.JointCandidate) {
	t.Helper()
	dir := filepath.Join("..", "testdata", name)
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
	if raw, err := os.ReadFile(filepath.Join(dir, "witness.json")); err == nil {
		if err := json.Unmarshal(raw, &witness); err != nil {
			t.Fatalf("decode witness.json: %v", err)
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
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

func TestVerifyPublishedMultilayerWitnesses(t *testing.T) {
	cases := []struct {
		name string
		vias int
	}{
		{"two-layer-via", 2},
		{"four-layer-inner", 0},
		{"four-layer-inner-detour", 2},
		{"four-layer-plane-stitch", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			board, request, witness := loadNamedCase(t, tc.name)
			report, err := evalcheck.Verify(board, request, witness)
			if err != nil {
				t.Fatal(err)
			}
			if report.Status != evalcheck.Pass {
				t.Fatalf("witness should pass: %+v", report)
			}
			if report.RouteLength <= 0 || report.NewVias != tc.vias {
				t.Fatalf("unexpected witness metrics: %+v", report)
			}
			joined := strings.Join(report.Unsupported, ",")
			if !strings.Contains(joined, "plane-zone-and-fill-connectivity") || !strings.Contains(joined, "pad-shape-exact-clearance") {
				t.Fatalf("report must keep explicit unsupported boundaries: %+v", report.Unsupported)
			}
		})
	}
}

func TestVerifyRejectsViaWitnessOverBudget(t *testing.T) {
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
	if report.Status != evalcheck.Fail {
		t.Fatalf("via over maxVias must fail: %+v", report)
	}
}

func TestVerifyRejectsMalformedViaWitness(t *testing.T) {
	cases := map[string]func(*pcbsolve.Request, []pcbrouting.JointCandidate){
		"max via budget": func(req *pcbsolve.Request, witness []pcbrouting.JointCandidate) {
			req.Routing.Demands[0].MaxVias = 1
		},
		"undeclared span layer": func(_ *pcbsolve.Request, witness []pcbrouting.JointCandidate) {
			witness[0].Vias[0].To = 99
		},
		"same layer span": func(_ *pcbsolve.Request, witness []pcbrouting.JointCandidate) {
			witness[0].Vias[0].To = witness[0].Vias[0].From
		},
		"wrong via size": func(_ *pcbsolve.Request, witness []pcbrouting.JointCandidate) {
			witness[0].Vias[0].Diameter = 20
		},
		"missing chain via": func(_ *pcbsolve.Request, witness []pcbrouting.JointCandidate) {
			witness[0].Vias = witness[0].Vias[:1]
		},
		"extra unused via": func(_ *pcbsolve.Request, witness []pcbrouting.JointCandidate) {
			witness[0].Vias = append(witness[0].Vias, witness[0].Vias[0])
		},
		"undeclared route layer": func(_ *pcbsolve.Request, witness []pcbrouting.JointCandidate) {
			witness[0].Routes[1].Layer = 15
		},
		"wrong declared width": func(req *pcbsolve.Request, witness []pcbrouting.JointCandidate) {
			witness[0].Routes[0].Width = 5
		},
	}

	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			board, request, witness := loadNamedCase(t, "two-layer-via")
			edit(&request, witness)
			report, err := evalcheck.Verify(board, request, witness)
			if err != nil {
				t.Fatal(err)
			}
			if report.Status != evalcheck.Fail {
				t.Fatalf("malformed witness must fail: %+v", report)
			}
		})
	}
}

func TestVerifyChecksThroughViaOnIntermediateLayers(t *testing.T) {
	cases := map[string]func(*pcbmodel.Board){
		"foreign track on intermediate layer": func(b *pcbmodel.Board) {
			b.Tracks = append(b.Tracks, pcbmodel.Track{ID: "inner-wall", Net: "C", Layer: 2, Width: 4, Points: []pcbmodel.Point{{60, 60}, {60, 100}}})
		},
		"foreign existing via near via": func(b *pcbmodel.Board) {
			b.Vias = append(b.Vias, pcbmodel.Via{ID: "cv", Net: "C", At: pcbmodel.Point{60, 90}, Diameter: 16, Drill: 8, From: 1, To: 2})
		},
		"foreign pad on intermediate layer": func(b *pcbmodel.Board) {
			b.Components = append(b.Components, pcbmodel.Component{
				Ref: "CX", Side: 1, Anchor: pcbmodel.Point{60, 80}, Locked: true,
				BBox: pcbmodel.BBox{MinX: 55, MinY: 75, MaxX: 65, MaxY: 85},
				Pads: []pcbmodel.Pad{{Number: "1", Net: "C", Layer: 2, Center: pcbmodel.Point{60, 80}, Width: 6, Height: 6, Shape: "circle"}},
			})
		},
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			board, request, witness := loadNamedCase(t, "four-layer-inner-detour")
			edit(&board)
			report, err := evalcheck.Verify(board, request, witness)
			if err != nil {
				t.Fatal(err)
			}
			if report.Status != evalcheck.Fail {
				t.Fatalf("through via must check every physical layer: %+v", report)
			}
		})
	}
}

func TestVerifyRejectsTooCloseWitnessVias(t *testing.T) {
	board, request, witness := loadNamedCase(t, "two-layer-via")
	board.Tracks = nil
	c := &witness[0]
	c.Routes[0].Points = []pcbmodel.Point{{30, 80}, {100, 80}}
	c.Routes[1].Points = []pcbmodel.Point{{100, 80}, {115, 80}}
	c.Routes[2].Points = []pcbmodel.Point{{115, 80}, {270, 80}}
	c.Vias[0].At = pcbmodel.Point{100, 80}
	c.Vias[1].At = pcbmodel.Point{115, 80}
	report, err := evalcheck.Verify(board, request, witness)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != evalcheck.Fail {
		t.Fatalf("witness vias closer than spacing must fail: %+v", report)
	}
}

func TestVerifyRejectsRegionViolations(t *testing.T) {
	cases := map[string]func(*pcbmodel.Board){
		"rule no-wires region": func(b *pcbmodel.Board) {
			b.Regions = append(b.Regions, pcbmodel.Region{ID: "keepout", Kind: "rule", Layer: 1, Rules: []string{"no-wires"}, Points: []pcbmodel.Point{{100, 60}, {120, 60}, {120, 80}, {100, 80}}})
		},
		"foreign copper region": func(b *pcbmodel.Board) {
			b.Regions = append(b.Regions, pcbmodel.Region{ID: "copper-c", Kind: "copper", Net: "C", Layer: 1, Points: []pcbmodel.Point{{100, 40}, {120, 40}, {120, 140}, {100, 140}}})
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
				t.Fatalf("region violation must fail: %+v", report)
			}
		})
	}
}

func TestVerifyDeclaresPlaneTerminationUnsupported(t *testing.T) {
	board, request, _ := loadNamedCase(t, "four-layer-plane-termination")
	witness := []pcbrouting.JointCandidate{{
		DemandID: "gnd",
		Routes: []pcbrouting.LayerRoute{
			{ID: "gnd/from", Net: "A", Layer: 1, Width: 4, Points: []pcbmodel.Point{{30, 80}, {55, 80}}},
			{ID: "gnd/to", Net: "A", Layer: 2, Width: 4, Points: []pcbmodel.Point{{270, 80}, {245, 80}}},
		},
		Vias: []pcbrouting.RouteVia{
			{ID: "gnd/v1", Net: "A", At: pcbmodel.Point{55, 80}, Diameter: 16, Drill: 8, From: 1, To: 15},
			{ID: "gnd/v2", Net: "A", At: pcbmodel.Point{245, 80}, Diameter: 16, Drill: 8, From: 2, To: 15},
		},
	}}
	report, err := evalcheck.Verify(board, request, witness)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != evalcheck.Unsupported {
		t.Fatalf("plane termination witness must be declared unsupported: %+v", report)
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
