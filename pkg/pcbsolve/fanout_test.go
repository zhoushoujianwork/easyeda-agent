package pcbsolve

import (
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
)

func TestFanoutLanesCountEmptyCorridor(t *testing.T) {
	board := escapeBoard()
	demand := escapeDemand("J1.1", "J2.1")
	cut := FanoutCut{Layer: 1, A: pcbmodel.Point{100, 100}, B: pcbmodel.Point{100, 300}}
	lanes := FanoutLanes(board, demand, cut, 20)
	if len(lanes) != 11 {
		t.Fatalf("empty corridor lanes = %d, want 11", len(lanes))
	}
}

func TestFanoutLanesDropInsideKeepout(t *testing.T) {
	board := escapeBoard()
	board.Regions = []pcbmodel.Region{{
		ID: "keep", Kind: "rule", Layer: pcbmodel.LayerMulti, Rules: []string{"no-wires"},
		Points: []pcbmodel.Point{{80, 150}, {120, 150}, {120, 250}, {80, 250}},
	}}
	demand := escapeDemand("J1.1", "J2.1")
	cut := FanoutCut{Layer: 1, A: pcbmodel.Point{100, 100}, B: pcbmodel.Point{100, 300}}
	lanes := FanoutLanes(board, demand, cut, 20)
	if len(lanes) != 4 {
		t.Fatalf("corridor lanes with keepout = %d, want 4: %v", len(lanes), lanes)
	}
}

func TestFanoutLanesLeaveOnlyGapsBetweenPads(t *testing.T) {
	board := escapeBoard()
	board.Components = []pcbmodel.Component{{Ref: "U1", Side: 1, Anchor: pcbmodel.Point{260, 200},
		Pads: []pcbmodel.Pad{
			escapePad("1", "X", 200, 200, 40, 40, 0),
			escapePad("2", "X", 260, 200, 40, 40, 0),
			escapePad("3", "X", 320, 200, 40, 40, 0),
		}}}
	demand := escapeDemand("J1.1", "J2.1")
	cut := FanoutCut{Layer: 1, A: pcbmodel.Point{150, 200}, B: pcbmodel.Point{370, 200}}
	lanes := FanoutLanes(board, demand, cut, 20)
	if len(lanes) != 2 {
		t.Fatalf("pad row lanes = %d, want 2 (cut ends beyond the pads): %v", len(lanes), lanes)
	}
	for _, p := range lanes {
		for _, c := range board.Components {
			for _, pad := range c.Pads {
				if padPointDistance(pad, p) < pad.Width/2+board.Rules.Clearance {
					t.Fatalf("lane %v is inside pad %s.%s clearance", p, c.Ref, pad.Number)
				}
			}
		}
	}
}
