package plane

import (
	"reflect"
	"testing"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

func TestBaselineRestoresPlaneAfterRemovingCandidate(t *testing.T) {
	b := &board.Board{MaxX: 200, MaxY: 200, Outline: []geom.Pt{{X: 0, Y: 0}, {X: 200, Y: 0}, {X: 200, Y: 200}, {X: 0, Y: 200}}, Vias: []board.Via{{Net: "GND", X: 40, Y: 100, D: 24}, {Net: "GND", X: 160, Y: 100, D: 24}}, Planes: []board.Plane{{Layer: 0, Net: "GND"}}}
	opts := DefaultOptions()
	base := prepare(b, b.Planes[0], opts)
	cut := []route.PlanNet{{Net: "SIG", Width: 6, Lines: []route.Line{{Layer: 0, X1: 100, Y1: 0, X2: 100, Y2: 200}}}}
	clean := Analyze(b, nil, opts)[0]
	if clean.Pieces != 1 || len(clean.Detached) != 0 {
		t.Fatal(clean)
	}
	for range 2 {
		got := base.evaluate(cut)
		if len(got.Detached) != 1 || !reflect.DeepEqual(got, Analyze(b, cut, opts)[0]) {
			t.Fatal(got)
		}
		if restored := base.evaluate(nil); !reflect.DeepEqual(restored, clean) {
			t.Fatalf("candidate leaked into baseline: %+v", restored)
		}
	}

	plans, pulled := Repair(b, cut, nil, route.DefaultRules(), opts, route.Options{Deadline: time.Now().Add(-time.Second), Log: func(string, ...any) { t.Fatal("started repair after deadline") }})
	if len(pulled) != 1 || !plans[0].Failed || len(plans[0].Lines) != 0 || len(cut[0].Lines) != 1 {
		t.Fatalf("expired repair must remove the cut without rerouting: %+v", plans)
	}
}

// 两面都有铜皮，信号连接两个通孔。直走顶层会切断地，底层可绕开。
func TestLayerSpecificReroute(t *testing.T) {
	b := &board.Board{DualLayer: true, MaxX: 200, MaxY: 200,
		Outline: []geom.Pt{{X: 0, Y: 0}, {X: 200, Y: 0}, {X: 200, Y: 200}, {X: 0, Y: 200}},
		Vias:    []board.Via{{Net: "GND", X: 40, Y: 100, D: 24}, {Net: "GND", X: 160, Y: 100, D: 24}},
		Planes:  []board.Plane{{Layer: 0, Net: "GND"}, {Layer: 1, Net: "VCC"}}}
	for i, y := range []float64{28, 172} {
		b.Pads = append(b.Pads, board.Pad{Key: []string{"A", "B"}[i], Net: "S", Layers: 3, X: 100, Y: y, Rect: geom.Rect{X0: 95, Y0: y - 5, X1: 105, Y1: y + 5}})
	}
	p := route.Build(b, []string{"S"}, nil, route.DefaultRules())
	opts := DefaultOptions()
	so := route.Options{Iters: 5, BanLayers: Layers(b), LayerCost: [route.NL]float64{1, 2, 2}}
	so.Audit = func(out []route.NetOut) []string { return Culprits(b, route.ToPlan(p, out), opts) }
	if _, st := route.Solve(p, so); st.Unrouted != 1 {
		t.Fatal("expected both layers banned", st)
	}
	so.Audit = nil
	seen := false
	so.AuditLayers = func(out []route.NetOut) map[string]uint8 {
		masks := CulpritLayers(b, route.ToPlan(p, out), opts, nil)
		if len(masks) > 0 {
			if masks["S"] != 1 {
				t.Fatal(masks)
			}
			seen = true
		}
		return masks
	}
	out, st := route.Solve(p, so)
	plans := route.ToPlan(p, out)
	if !seen || st.Unrouted != 0 || len(plans[0].Lines) == 0 {
		t.Fatal(seen, st, plans)
	}
	for _, l := range plans[0].Lines {
		if l.Layer != 1 {
			t.Fatal(l)
		}
	}
	for _, rep := range Analyze(b, plans, opts) {
		if len(rep.Detached) != 0 {
			t.Fatal(rep)
		}
	}
	b.Planes[1].Net = "GND"
	plans[0].Lines = append(plans[0].Lines, route.Line{Layer: 0, X1: 100, Y1: 28, X2: 100, Y2: 172})
	if m := CulpritLayers(b, plans, opts, nil); m["S"] != 3 {
		t.Fatal(m)
	}
}

func TestCircleCornersDoNotBlockOrConnect(t *testing.T) {
	b := &board.Board{MaxX: 200, MaxY: 200, Outline: []geom.Pt{{}, {X: 200}, {X: 200, Y: 200}, {Y: 200}},
		Pads: []board.Pad{{Layers: 1, Net: "S", X: 100, Y: 100, Radius: 30, Rect: geom.Rect{X0: 70, Y0: 70, X1: 130, Y1: 130}}}}
	o := DefaultOptions()
	o.Grid = 1
	pl := board.Plane{Net: "GND"}
	rs := prepare(b, pl, o).grid
	if rs.cell[130*rs.nx+130] != 0 || rs.cell[129*rs.nx+129] == 0 {
		t.Fatal("round obstacle clearance")
	}
	b.Pads[0].Net = "GND"
	base := prepare(b, pl, o)
	labels := make([]int32, len(rs.cell))
	for i := range labels {
		labels[i] = -1
	}
	labels[125*rs.nx+125] = 1
	if base.grid.piece(labels, base.terms[0]) != -1 {
		t.Fatal("contact in empty corner")
	}
	labels[120*rs.nx+120] = 1
	if base.grid.piece(labels, base.terms[0]) != 1 {
		t.Fatal("missed contact")
	}
}

func TestOriginalCopperPreservesGroupsPerLayer(t *testing.T) {
	b := &board.Board{MaxX: 200, MaxY: 200, Outline: []geom.Pt{{X: 0, Y: 0}, {X: 200, Y: 0}, {X: 200, Y: 200}, {X: 0, Y: 200}},
		Planes: []board.Plane{{Layer: 0, Net: "GND"}, {Layer: 1, Net: "GND"}},
		Segs:   []board.Seg{{Net: "SIG", X1: 70, X2: 70, Y2: 200, W: 6}, {Net: "FIXED", X1: 30, X2: 40, Y1: 30, Y2: 30, W: 6}},
		Vias:   []board.Via{{Net: "SIG", X: 70, Y: 35, D: 20}, {Net: "GND", X: 40, Y: 100, D: 24}, {Net: "GND", X: 100, Y: 100, D: 24}, {Net: "GND", X: 160, Y: 100, D: 24}}}
	opts := DefaultOptions().WithOriginalCopper(b)
	b.Strip(map[string]bool{"SIG": true})
	old := []route.PlanNet{{Net: "SIG", Width: 6, Lines: []route.Line{{X1: 70, X2: 70, Y2: 200}}}}
	if got := DetachmentCounter(b, DefaultOptions())(old); got != 1 {
		t.Fatal(got)
	}
	count := DetachmentCounter(b, opts)
	if got := Analyze(b, nil, opts)[0]; got.Pieces != 1 {
		t.Fatalf("old copper leaked into candidate: %+v", got)
	}
	for _, tc := range []struct {
		x           float64
		layer, want int
	}{{70, 0, 0}, {130, 0, 1}, {70, 1, 1}, {70, 0, 0}} {
		old[0].Lines[0] = route.Line{X1: tc.x, X2: tc.x, Y2: 200, Layer: tc.layer}
		reports := Analyze(b, old, opts)
		if got := count(old); got != tc.want || len(reports[tc.layer].Detached) != tc.want {
			t.Fatalf("%+v: count=%d reports=%+v", tc, got, reports)
		}
	}
	b.Vias = b.Vias[:2]
	if got := DetachmentCounter(b, opts)(old); got != 1 {
		t.Fatalf("changed plane terminals should use working board: %d", got)
	}
}
