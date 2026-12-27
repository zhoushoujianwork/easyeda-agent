package route_test

import (
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
	"testing"
)

func TestPairViaConflict(t *testing.T) {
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
	p.Sv[p.Cell(130, 100)] = 0
	p.Sv[p.Cell(145, 110)] = 0
	if !route.PairViaConflict(p) {
		t.Fatal("both routes need vias in one narrow opening")
	}
	// Exactly the required separation must remain available.
	far := p.Cell(160, 100)
	p.Sv[far] = 0
	if route.PairViaConflict(p) {
		t.Fatal("legal boundary spacing pruned")
	}
	p.Sv[far] = -1
	// One pair can stay on its source layer.
	for i := range p.Nets[1].Pads[1].Masks {
		p.Nets[1].Pads[1].Masks[i] = 3
	}
	if route.PairViaConflict(p) {
		t.Fatal("optional via treated as mandatory")
	}
}
