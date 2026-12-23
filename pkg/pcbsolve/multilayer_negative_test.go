package pcbsolve_test

// A4 model negatives at the solver boundary. The production solver supports
// 2..4 declared copper layers, including inner-layer tracks, copper regions
// and through vias. Stackups beyond four layers and blind/buried via spans
// must be rejected with a diagnostic instead of being silently approximated.
// A "no candidates found" report is not an acceptable substitute for an
// explicit unsupported rejection.

import (
	"context"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcblayout"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbsolve"
)

func negativeFourLayer() []pcbmodel.Layer {
	return []pcbmodel.Layer{
		{ID: 1, Name: "TOP", Role: "signal"},
		{ID: 15, Name: "GND", Role: "plane", PlaneNet: "GND"},
		{ID: 16, Name: "PWR", Role: "plane", PlaneNet: "+3V3"},
		{ID: 2, Name: "BOTTOM", Role: "signal"},
	}
}

func negativeSixLayer() []pcbmodel.Layer {
	return []pcbmodel.Layer{
		{ID: 1, Name: "TOP", Role: "signal"},
		{ID: 15, Name: "GND", Role: "plane", PlaneNet: "GND"},
		{ID: 16, Name: "PWR", Role: "plane", PlaneNet: "+3V3"},
		{ID: 17, Name: "GND2", Role: "plane", PlaneNet: "GND"},
		{ID: 18, Name: "PWR2", Role: "plane", PlaneNet: "+3V3"},
		{ID: 2, Name: "BOTTOM", Role: "signal"},
	}
}

func TestMultilayerStackupsFailClosedWithDiagnostic(t *testing.T) {
	cases := []struct {
		name    string
		copper  []pcbmodel.Layer
		mutate  func(*pcbmodel.Board)
		wantSub []string
	}{
		{name: "six-layer with planes", copper: negativeSixLayer(), wantSub: []string{"declares 6", "unsupported"}},
		{
			name:   "four-layer blind via",
			copper: negativeFourLayer(),
			mutate: func(board *pcbmodel.Board) {
				board.Vias = []pcbmodel.Via{{ID: "blind", Net: "A", At: pcbmodel.Point{100, 100}, From: 1, To: 15, Diameter: 16, Drill: 8}}
			},
			wantSub: []string{"blind/buried", "unsupported", "1->15"},
		},
		{
			name:   "four-layer buried via",
			copper: negativeFourLayer(),
			mutate: func(board *pcbmodel.Board) {
				board.Vias = []pcbmodel.Via{{ID: "buried", Net: "A", At: pcbmodel.Point{100, 100}, From: 15, To: 16, Diameter: 16, Drill: 8}}
			},
			wantSub: []string{"blind/buried", "unsupported", "15->16"},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			board, req := solveBoard(), solveRequest()
			board.Stackup.Copper = test.copper
			if test.mutate != nil {
				test.mutate(&board)
			}
			// The model itself can describe this board; only the solver refuses
			// the unsupported stackup or via span.
			if err := board.Validate(false); err != nil {
				t.Fatalf("model rejected a well-formed multilayer board before the solver did: %v", err)
			}
			report, err := pcbsolve.Solve(context.Background(), board, req)
			if err == nil {
				t.Fatalf("solver claimed %s", test.name)
			}
			if report.Status != pcbsolve.Fail || len(report.Candidates) != 0 {
				t.Fatalf("%s rejection must be an explicit failure without candidates: %+v", test.name, report)
			}
			for _, sub := range test.wantSub {
				if !strings.Contains(err.Error(), sub) {
					t.Fatalf("%s diagnostic %q does not mention %q", test.name, err, sub)
				}
			}
		})
	}
}

func TestFourLayerInnerCopperIsAccepted(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*pcbmodel.Board)
	}{
		{name: "four-layer with planes"},
		{
			name: "four-layer inner-layer track",
			mutate: func(board *pcbmodel.Board) {
				board.Tracks = []pcbmodel.Track{{ID: "inner", Net: "A", Layer: 15, Width: 4, Points: []pcbmodel.Point{{60, 100}, {120, 100}}}}
			},
		},
		{
			name: "four-layer inner-layer copper region",
			mutate: func(board *pcbmodel.Board) {
				board.Regions = []pcbmodel.Region{{ID: "pour", Kind: "copper", Net: "GND", Layer: 15, Points: []pcbmodel.Point{{60, 60}, {120, 60}, {120, 120}, {60, 120}}}}
			},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			board, req := solveBoard(), solveRequest()
			board.Stackup.Copper = negativeFourLayer()
			if test.mutate != nil {
				test.mutate(&board)
			}
			if err := board.Validate(false); err != nil {
				t.Fatalf("model rejected a well-formed four-layer board: %v", err)
			}
			report, err := pcbsolve.Solve(context.Background(), board, req)
			if err != nil || report.Status != pcbsolve.Pass || len(report.Candidates) == 0 {
				t.Fatalf("four-layer solve failed: %v %+v", err, report)
			}
		})
	}
}

func TestTwoLayerBoardWithUndeclaredInnerCopperFailsClosed(t *testing.T) {
	board, req := solveBoard(), solveRequest()
	board.Tracks = []pcbmodel.Track{{ID: "inner", Net: "A", Layer: 15, Width: 4, Points: []pcbmodel.Point{{60, 80}, {120, 80}}}}

	if err := board.Validate(false); err == nil || !strings.Contains(err.Error(), "undeclared copper layer 15") {
		t.Fatalf("inner-layer copper was not classified: %v", err)
	}
	report, err := pcbsolve.Solve(context.Background(), board, req)
	if err == nil || report.Status != pcbsolve.Fail || len(report.Candidates) != 0 {
		t.Fatalf("solver accepted undeclared inner-layer copper: %v %+v", err, report)
	}
	if !strings.Contains(err.Error(), "undeclared copper layer 15") {
		t.Fatalf("solve diagnostic %q does not name the undeclared layer", err)
	}
}

func TestLayoutAndCheckRejectUnsupportedStackupAndViaSpans(t *testing.T) {
	board, req := solveBoard(), solveRequest()
	board.Stackup.Copper = negativeSixLayer()

	if _, err := pcblayout.Generate(board, req.Layout); err == nil || !strings.Contains(err.Error(), "declares 6") || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("layout generator did not fail closed on a six-layer board: %v", err)
	}
	if err := pcbsolve.Check(context.Background(), board, req, pcbsolve.Candidate{}); err == nil || !strings.Contains(err.Error(), "declares 6") || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("candidate check did not fail closed on a six-layer board: %v", err)
	}

	board, req = solveBoard(), solveRequest()
	board.Stackup.Copper = negativeFourLayer()
	board.Vias = []pcbmodel.Via{{ID: "blind", Net: "A", At: pcbmodel.Point{100, 100}, From: 1, To: 15, Diameter: 16, Drill: 8}}
	if err := pcbsolve.Check(context.Background(), board, req, pcbsolve.Candidate{}); err == nil || !strings.Contains(err.Error(), "blind/buried") || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("candidate check did not fail closed on a blind via span: %v", err)
	}
}
