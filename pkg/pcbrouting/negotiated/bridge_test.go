package negotiated

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/check"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/plane"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

func TestBridgeRepair(t *testing.T) {
	b, o := crossing(20)
	b.Pads = b.Pads[2:]
	b.Segs = nil
	b.Planes = []board.Plane{{Net: "GND", Layer: 0}}
	b.Vias = []board.Via{{Net: "GND", X: 45, Y: 100, D: 24}, {Net: "GND", X: 255, Y: 100, D: 24}}
	o.Rules.NoTrack = 0
	po := plane.DefaultOptions()
	lim := check.Limits{Clr: 6, ClrTT: 6, ViaD: 24, Edge: 12, Plane: &po}
	makeInput := func() []route.PlanNet {
		return []route.PlanNet{{Net: "OLD", Width: 6, Lines: []route.Line{
			{X1: 150, Y1: 20, X2: 150, Y2: 45}, {X1: 150, Y1: 45, X2: 150, Y2: 155}, {X1: 150, Y1: 155, X2: 150, Y2: 180},
		}}}
	}
	in := makeInput()
	if vs := check.Plan(b, in, lim); len(vs) != 1 || !onlyPlane(vs) {
		t.Fatal(vs)
	}
	run := func(d time.Time) []route.PlanNet {
		return bridgeRepair(b, in, o.Rules, lim, d, func(string, ...any) {})
	}
	until := time.Now().Add(3 * time.Second)
	q := run(until)
	if len(q) != 1 || len(q[0].Vias) != 2 || len(check.Plan(b, q, lim)) > 0 || !reflect.DeepEqual(in, makeInput()) {
		t.Fatalf("input=%+v result=%+v", in, q)
	}
	if run(time.Time{}) != nil {
		t.Fatal("deadline ignored")
	}
	o.Rules.NoTrack = 2
	if run(until) != nil {
		t.Fatal("used prohibited layer")
	}
	o.Rules.NoTrack = 0
	b.Blocks = []board.Block{{Kind: "keepout", Layers: 2, Rect: geom.Rect{X0: 0, Y0: 0, X1: 300, Y1: 200}}}
	if run(until) != nil {
		t.Fatal("crossed keepout")
	}
}

func TestBridgeRelocate(t *testing.T) {
	n := route.PlanNet{Net: "A", Width: 6, Vias: [][2]float64{{100, 100}}, Lines: []route.Line{
		{X1: 20, Y1: 40, X2: 40, Y2: 40}, {X1: 40, Y1: 40, X2: 100, Y2: 100}, {Layer: 1, X1: 100, Y1: 100, X2: 100, Y2: 180},
	}}
	if !bridgeVariants(n, 1, route.DefaultRules(), func(q route.PlanNet) bool {
		if len(q.Vias) != 1 || q.Vias[0] == n.Vias[0] || q.Lines[0].X2 != q.Vias[0][0] || q.Lines[1].X1 != q.Vias[0][0] {
			t.Fatal(q)
		}
		return true
	}) || n.Vias[0][0] != 100 {
		t.Fatal("no independent relocation")
	}
}

func TestAlternativeBlockers(t *testing.T) {
	b, o := crossing(60)
	o.Rules.NoTrack = 0
	o.Movable = []string{"OLD", "BACK"}
	b.Planes = []board.Plane{{Net: "GND", Layer: 1}}
	for _, p := range b.Pads[2:] {
		p.Net = "BACK"
		p.Key = "B" + p.Key
		p.Layers = 2
		b.Pads = append(b.Pads, p)
	}
	back := b.Segs[0]
	back.Net = "BACK"
	back.Layer = 1
	b.Segs = append(b.Segs, back)
	// Both old traces unlock both requests. Reversing request and
	// blocker enumeration must leave the short target and order unchanged.
	for _, x := range []float64{80, 220} {
		b.Pads = append(b.Pads, board.Pad{Key: fmt.Sprintf("S%g", x), Net: "SHORT", Layers: 1, X: x, Y: 130, Rect: geom.Rect{X0: x - 5, X1: x + 5, Y0: 125, Y1: 135}})
	}
	b.Segs[1].Y1 = 16
	for _, reverse := range []bool{false, true} {
		req := []NetSpec{{Net: "NEW", Width: 6}, {Net: "SHORT", Width: 6}}
		near := []string{"OLD", "BACK"}
		if reverse {
			req[0], req[1] = req[1], req[0]
			near[0], near[1] = near[1], near[0]
		}
		group := alternativeGroup(b, req, near, o, o.Rules, time.Now().Add(3*time.Second))
		if !reflect.DeepEqual(names(group), []string{"SHORT", "BACK", "OLD"}) {
			t.Fatal(group)
		}
	}
	b.Pads = b.Pads[:len(b.Pads)-2]
	original := b.Clone()
	trial := false
	o.Log = func(f string, args ...any) {
		if strings.HasPrefix(f, "alternative blockers:") {
			trial = true
		}
	}
	got, err := Solve(b, []NetSpec{{Net: "NEW"}}, o)
	if err != nil || !trial || !reflect.DeepEqual(got.Moved, []string{"BACK", "OLD"}) || len(got.Gained) != 1 || len(got.Lost)+len(got.Violations) != 0 || !reflect.DeepEqual(original, b) {
		t.Fatalf("%v trial=%v %+v", err, trial, got)
	}
}
