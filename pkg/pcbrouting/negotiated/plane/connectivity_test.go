package plane

import (
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

func TestCompareConnectivity(t *testing.T) {
	b := &board.Board{DualLayer: true, MaxX: 200, MaxY: 200, Outline: []geom.Pt{{}, {X: 200}, {X: 200, Y: 200}, {Y: 200}},
		Vias:   []board.Via{{Net: "GND", X: 40, Y: 100, D: 24}, {Net: "GND", X: 160, Y: 100, D: 24}},
		Planes: []board.Plane{{Net: "GND"}, {Net: "GND", Layer: 1}}}
	opts := DefaultOptions()
	top := route.Line{X1: 100, X2: 100, Y2: 200}
	bottom := top
	bottom.Layer = 1
	cut := []route.PlanNet{{Net: "SIG", Width: 6, Lines: []route.Line{top}}}
	check := func(f FixedLinks, bridged, lost, other int64) {
		t.Helper()
		got, err := CompareConnectivity(b, cut, "GND", opts, f)
		if err != nil || len(got) != 2 || got[0].Bridged != bridged || got[0].Unresolved != lost || got[1].Bridged != 0 || got[1].Unresolved != other {
			t.Fatalf("%+v %v", got, err)
		}
	}
	check(FixedLinks{}, 1, 0, 0)
	if len(Analyze(b, cut, opts)[0].Detached) != 1 {
		t.Fatal("lost local check")
	}
	cut[0].Lines = []route.Line{top, bottom}
	check(FixedLinks{}, 0, 1, 1)
	cut[0].Lines = []route.Line{top}
	b.Planes[1].Outline = []geom.Pt{{}, {X: 80}, {X: 80, Y: 200}, {Y: 200}}
	b.Segs = []board.Seg{{Net: "GND", Layer: 1, W: 6, X1: 40, Y1: 100, X2: 100, Y2: 100}, {Net: "GND", Layer: 1, W: 6, X1: 100, Y1: 100, X2: 160, Y2: 100}}
	check(FixedLinks{}, 0, 1, 0)
	check(FixedLinks{Tracks: true}, 1, 0, 0)
	b.Segs[1].Net = "VCC"
	check(FixedLinks{Tracks: true}, 0, 1, 0)
	b.Segs = nil
	b.Planes[1].Outline = nil
	for _, v := range b.Vias {
		b.Pads = append(b.Pads, board.Pad{Net: "GND", Key: "duplicate", Layers: 3, X: v.X, Y: v.Y, Rect: geom.Rect{X0: v.X - 6, X1: v.X + 6, Y0: 94, Y1: 106}})
	}
	b.Vias = nil
	check(FixedLinks{}, 0, 1, 0)
	check(FixedLinks{PlatedPads: map[int]bool{0: true}}, 0, 1, 0)
	check(FixedLinks{PlatedPads: map[int]bool{0: true, 1: true}}, 1, 0, 0)
	cut[0].Net = "GND"
	if _, err := CompareConnectivity(b, cut, "GND", opts, FixedLinks{}); err == nil {
		t.Fatal("accepted moving plane")
	}
	b.Planes = b.Planes[:1]
	if _, err := CompareConnectivity(b, nil, "GND", opts, FixedLinks{}); err == nil {
		t.Fatal("accepted missing pour")
	}
}
