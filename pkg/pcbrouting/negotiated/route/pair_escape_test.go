package route_test

import (
	"testing"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/check"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

func TestEscapePair(t *testing.T) {
	b := newBoard(300, 200)
	b.DualLayer = true
	b.MinX, b.MinY = -100, -100
	names := []string{"A", "B"}
	for i, n := range names {
		y := 50 + float64(i)*100
		pad(b, "J."+n, n, 0, 40, y, 10, 10)
		pad(b, "U."+n, n, 1, 260, y, 10, 10)
	}
	rules := route.DefaultRules()
	build := func() *route.Problem {
		p := route.Build(b, names, nil, rules)
		for i := range p.Sv {
			p.Sv[i] = -1
		}
		for _, y := range []float64{50, 150} {
			p.Sv[p.Cell(220, y)] = 0
		}
		return p
	}
	p := build()
	before := p.Nets[0].Pads[0].Cells[0]
	fans, ok := route.EscapePair(p, 0, time.Time{})
	if p.Nets[0].Pads[0].Cells[0] != before {
		t.Fatal("modified original pad")
	}
	if !ok || len(fans) != 2 {
		t.Fatalf("missing fanouts: %v", fans)
	}
	for i, f := range fans {
		y := 50 + float64(i)*100
		if f.Via != [2]float64{220, y} || f.Pad != "J."+names[i] || f.Pts[0] != f.Via || f.Pts[len(f.Pts)-1] != [2]float64{40, y} {
			t.Fatalf("wrong endpoints: %+v", f)
		}
	}
	full := route.Build(b, names, fans, rules)
	outs, st := route.Solve(full, route.Options{})
	if st.Unrouted != 0 {
		t.Fatal(st)
	}
	plans := route.ToPlan(full, outs)
	if vs := check.Plan(b, plans, lim); len(vs) > 0 {
		t.Fatal(vs)
	}
	for i, plan := range plans {
		if len(plan.Vias) != 1 || plan.Vias[0] != fans[i].Via {
			t.Fatal(plan)
		}
	}
	// 两个焊盘各自可达，但单格出口容不下两条引线。
	narrow := build()
	gap := int(narrow.Cell(150, 100))
	for y := 0; y < narrow.NY; y++ {
		if y != gap/narrow.NX {
			narrow.St[0][y*narrow.NX+gap%narrow.NX] = -1
		}
	}
	if blocked := route.BlockedPairs(narrow); blocked[0] || blocked[1] {
		t.Fatal(blocked)
	}
	if f, reserved := route.EscapePair(narrow, 0, time.Time{}); !reserved || len(f) != 0 {
		t.Fatalf("shared bottleneck accepted: %v", f)
	}
	if f, reserved := route.EscapePair(build(), 0, time.Now().Add(-time.Second)); !reserved || len(f) != 0 {
		t.Fatal("started expired escape")
	}
}
