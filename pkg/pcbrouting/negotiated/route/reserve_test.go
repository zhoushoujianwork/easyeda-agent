package route_test

import (
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

func TestReservePairVias(t *testing.T) {
	b := newBoard(300, 200)
	b.DualLayer = true
	for i, n := range []string{"A", "B"} {
		y := 50 + float64(i)*100
		pad(b, "J."+n, n, 0, 40, y, 10, 10)
		pad(b, "U."+n, n, 1, 260, y, 10, 10)
	}
	r := route.DefaultRules()
	r.Clr = 6
	p := route.Build(b, []string{"A", "B"}, nil, r)
	for i := range p.Sv {
		p.Sv[i] = -1
	}
	a, bad, far := p.Cell(130, 100), p.Cell(145, 110), p.Cell(160, 100)
	p.Sv[a], p.Sv[bad] = 0, 0
	if _, ok := route.ReservePairVias(p, 0); ok || p.Sv[a] != 0 || p.Sv[bad] != 0 {
		t.Fatal("infeasible assignment mutated the grid")
	}
	p.Sv[far] = 0
	for variant := 1; variant < 4; variant++ {
		alt := route.Build(b, []string{"A", "B"}, nil, r)
		copy(alt.Sv, p.Sv)
		cells, ok := route.ReservePairVias(alt, variant)
		if !ok || !((cells[0] == a && cells[1] == far) || (cells[0] == far && cells[1] == a)) {
			t.Fatalf("variant %d: %v", variant, cells)
		}
	}
	sites, ok := route.ReservePairVias(p, 0)
	if !ok || len(sites) != 2 || p.Sv[sites[0]] != 1 || p.Sv[sites[1]] != 2 || p.Sv[bad] != -1 {
		t.Fatalf("invalid reservation %v", sites)
	}
	outs, st := route.Solve(p, route.Options{Iters: 6})
	for i, o := range outs {
		if o.Failed || len(o.Vias) != 1 || o.Vias[0] != sites[i] {
			t.Fatalf("assignment not used: %+v %v", st, o.Vias)
		}
	}
}
