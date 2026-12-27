package pcbsolve

import (
	"math"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
)

func escapeBoard() pcbmodel.Board {
	return pcbmodel.Board{
		SchemaVersion: 1, Units: "mil", SemanticHash: "escape-fixture",
		Outline: pcbmodel.Outline{Source: "polygon", BBox: pcbmodel.BBox{MinX: 0, MinY: 0, MaxX: 700, MaxY: 400},
			Points: []pcbmodel.Point{{0, 0}, {700, 0}, {700, 400}, {0, 400}}},
		Stackup: pcbmodel.Stackup{Copper: []pcbmodel.Layer{{ID: 1, Name: "TOP", Role: "signal"}, {ID: 2, Name: "BOTTOM", Role: "signal"}}},
		Rules:   pcbmodel.Rules{Source: "fixture", Clearance: 7.87, TrackTrack: 7.87, CopperToEdge: 7.87, TrackWidthMinimum: 9.84, ViaDiameter: 31.5, ViaDrill: 15.75, HoleClearance: 9.84, HoleToHole: 9.84},
	}
}

func escapePad(number, net string, x, y, w, h, rotation float64) pcbmodel.Pad {
	return pcbmodel.Pad{Number: number, Net: net, Layer: 1, Center: pcbmodel.Point{x, y}, Width: w, Height: h, Rotation: rotation, Shape: "rect"}
}

func escapeDemand(from, to string) Demand {
	return Demand{ID: "D1", Net: "A", From: from, To: to, Width: 9.84, Layers: []int{1, 2}, MaxVias: 2}
}

func longAxisDirs(pad pcbmodel.Pad) map[int]bool {
	axis := pad.Rotation
	if pad.Height >= pad.Width {
		axis += 90
	}
	index := int(math.Round((axis*math.Pi/180)/(math.Pi/4))) % 8
	if index < 0 {
		index += 8
	}
	return map[int]bool{index: true, (index + 4) % 8: true}
}

func TestEscapePortsFollowLongAxisInQFNRow(t *testing.T) {
	board := escapeBoard()
	middle := escapePad("3", "A", 140, 200, 11.81, 23.62, 0)
	board.Components = []pcbmodel.Component{
		{Ref: "U1", Side: 1, Anchor: pcbmodel.Point{140, 200}, Pads: []pcbmodel.Pad{
			escapePad("1", "X", 100, 200, 11.81, 23.62, 0),
			escapePad("2", "X", 120, 200, 11.81, 23.62, 0),
			middle,
			escapePad("4", "X", 160, 200, 11.81, 23.62, 0),
			escapePad("5", "X", 180, 200, 11.81, 23.62, 0),
		}},
		{Ref: "J1", Side: 1, Anchor: pcbmodel.Point{600, 200}, Pads: []pcbmodel.Pad{escapePad("1", "A", 600, 200, 10, 10, 0)}},
	}
	ports := EscapePorts(board, escapeDemand("U1.3", "J1.1"), middle, 1, 20, 2)
	if len(ports) == 0 {
		t.Fatal("QFN middle pad has no legal escape")
	}
	long := longAxisDirs(middle)
	for _, port := range ports {
		if !long[port.Direction] {
			t.Fatalf("QFN escape direction %d is not the pad long axis %v", port.Direction, long)
		}
		if port.Length < 20 {
			t.Fatalf("escape length %v shorter than one lane pitch", port.Length)
		}
	}
}

func TestEscapePortsConnectorHasMultipleDirections(t *testing.T) {
	board := escapeBoard()
	pad := escapePad("1", "A", 200, 200, 100, 100, 0)
	board.Components = []pcbmodel.Component{
		{Ref: "J1", Side: 1, Anchor: pcbmodel.Point{200, 200}, Pads: []pcbmodel.Pad{pad}},
		{Ref: "U1", Side: 1, Anchor: pcbmodel.Point{500, 200}, Pads: []pcbmodel.Pad{escapePad("1", "A", 500, 200, 10, 10, 0)}},
	}
	ports := EscapePorts(board, escapeDemand("J1.1", "U1.1"), pad, 1, 20, 2)
	if len(ports) < 2 {
		t.Fatalf("connector pad should expose multiple escapes, got %d", len(ports))
	}
}

func TestEscapePortsRespectRotatedLongAxis(t *testing.T) {
	board := escapeBoard()
	pad := escapePad("1", "A", 300, 200, 10, 30, 270)
	board.Components = []pcbmodel.Component{
		{Ref: "J1", Side: 1, Anchor: pcbmodel.Point{300, 200}, Pads: []pcbmodel.Pad{pad}},
		{Ref: "U1", Side: 1, Anchor: pcbmodel.Point{550, 200}, Pads: []pcbmodel.Pad{escapePad("1", "A", 550, 200, 10, 10, 0)}},
	}
	ports := EscapePorts(board, escapeDemand("J1.1", "U1.1"), pad, 1, 20, 2)
	if len(ports) == 0 {
		t.Fatal("rotated pad has no legal escape")
	}
	long := longAxisDirs(pad)
	for _, port := range ports {
		if !long[port.Direction] {
			t.Fatalf("rotated escape direction %d is not the pad long axis %v", port.Direction, long)
		}
	}
}

func TestEscapePortsRejectBlockedDirection(t *testing.T) {
	board := escapeBoard()
	pad := escapePad("1", "A", 300, 200, 12, 12, 0)
	board.Components = []pcbmodel.Component{
		{Ref: "J1", Side: 1, Anchor: pcbmodel.Point{300, 200}, Pads: []pcbmodel.Pad{pad}},
		{Ref: "U1", Side: 1, Anchor: pcbmodel.Point{540, 200}, Pads: []pcbmodel.Pad{escapePad("1", "A", 540, 200, 10, 10, 0)}},
		{Ref: "X1", Side: 1, Anchor: pcbmodel.Point{321, 200}, Pads: []pcbmodel.Pad{escapePad("1", "X", 321, 200, 12, 12, 0)}},
	}
	ports := EscapePorts(board, escapeDemand("J1.1", "U1.1"), pad, 1, 20, 4)
	for _, port := range ports {
		if port.Direction == 0 {
			t.Fatalf("east escape should be blocked by the neighbour pad")
		}
	}
}

func TestEscapePortsForThroughHolePadUseEveryAllowedLayer(t *testing.T) {
	board := escapeBoard()
	through := escapePad("1", "A", 200, 200, 30, 30, 0)
	through.Layer = pcbmodel.LayerMulti
	through.Drill = 15.75
	smd := escapePad("1", "A", 500, 200, 30, 30, 0)
	board.Components = []pcbmodel.Component{
		{Ref: "J1", Side: 1, Anchor: through.Center, Pads: []pcbmodel.Pad{through}},
		{Ref: "J2", Side: 1, Anchor: smd.Center, Pads: []pcbmodel.Pad{smd}},
	}
	escapes := EscapePortsForDemand(board, escapeDemand("J1.1", "J2.1"), 20, 2)
	if len(escapes.From) == 0 {
		t.Fatal("through-hole pad has no escape")
	}
	layers := map[int]bool{}
	for _, port := range escapes.From {
		layers[port.Layer] = true
	}
	if !layers[1] || !layers[2] {
		t.Fatalf("through-hole pad layers = %v, want both 1 and 2", layers)
	}
	if len(escapes.To) == 0 {
		t.Fatal("SMD pad has no escape")
	}
	for _, port := range escapes.To {
		if port.Layer != 1 {
			t.Fatalf("SMD pad escape on layer %d, want its own layer 1", port.Layer)
		}
	}
}
