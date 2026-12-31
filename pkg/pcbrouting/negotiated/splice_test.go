package negotiated

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/check"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

func TestCutChain(t *testing.T) {
	p := &route.Problem{Rules: route.DefaultRules(), NX: 121, NY: 121}
	center := geom.Pt{X: 150, Y: 150}
	for _, tc := range []struct {
		name string
		path []joint
		want []joint
		vias int
	}{
		{"through", []joint{{40, 150, 0}, {260, 150, 0}}, []joint{{87.5, 150, 0}, {212.5, 150, 0}}, 0},
		{"reverse", []joint{{150, 260, 1}, {150, 40, 1}}, []joint{{150, 212.5, 1}, {150, 87.5, 1}}, 0},
		{"layers", []joint{{40, 40, 1}, {60, 60, 1}, {60, 60, 0}, {150, 150, 0}, {150, 150, 1}, {260, 260, 1}}, []joint{{107.5, 107.5, 0}, {192.5, 192.5, 1}}, 1},
		{"off grid", []joint{{40, 151, 0}, {260, 151, 0}}, nil, 0},
		{"multiple crossings", []joint{{40, 150, 0}, {260, 150, 0}, {260, 160, 0}, {40, 160, 0}}, nil, 0},
		{"first pad", []joint{{140, 150, 0}, {260, 150, 0}}, []joint{{212.5, 150, 0}}, 0},
		{"last pad", []joint{{40, 150, 1}, {150, 150, 1}, {150, 150, 0}, {155, 150, 0}}, []joint{{87.5, 150, 1}}, 0},
		{"both pads", []joint{{140, 150, 0}, {150, 150, 0}}, nil, 0},
		{"reentry", []joint{{140, 150, 0}, {260, 150, 0}, {260, 160, 0}, {40, 160, 0}}, nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := cutChain(tc.path, p, center, 60.1)
			if ok != (tc.want != nil) || ok && (!reflect.DeepEqual(got.ends, tc.want) || len(got.keep.Vias) != tc.vias) {
				t.Fatalf("%+v %v", got, ok)
			}
		})
	}
}

func TestCopperChain(t *testing.T) {
	b, o := crossing(60)
	b.Segs = []board.Seg{{Net: "NEW", X1: 150, Y1: 100, X2: 280, Y2: 100, Layer: 1, W: 6}, {Net: "NEW", X1: 150, Y1: 100, X2: 20, Y2: 100, W: 6}}
	b.Pads[1].Layers = 2
	if copperChain(b, "NEW", o.Rules) != nil {
		t.Fatal("missing via")
	}
	b.Vias = []board.Via{{Net: "NEW", X: 150, Y: 100, D: o.Rules.ViaD}}
	if got := copperChain(b, "NEW", o.Rules); !reflect.DeepEqual(got, []joint{{20, 100, 0}, {150, 100, 0}, {150, 100, 1}, {280, 100, 1}}) {
		t.Fatal(got)
	}
	b.Vias[0].D++
	if copperChain(b, "NEW", o.Rules) != nil {
		t.Fatal("unexpected via size")
	}
	b.Vias[0].D--
	b.Segs = append(b.Segs, board.Seg{Net: "NEW", X1: 150, Y1: 100, X2: 150, Y2: 160, W: 6})
	if copperChain(b, "NEW", o.Rules) != nil {
		t.Fatal("branch accepted")
	}
}

func TestTerminalSplice(t *testing.T) {
	b, o := crossing(60)
	b.Segs = nil
	b.Pads = nil
	for i, name := range []string{"A", "B", "C"} {
		y := float64(40 + i*55)
		for _, x := range []float64{30.25, 269.75} {
			b.Pads = append(b.Pads, board.Pad{Net: name, Key: fmt.Sprintf("%s.%g", name, x), X: x, Y: y, Layers: 1, Rect: geom.Rect{X0: x - 5, Y0: y - 5, X1: x + 5, Y1: y + 5}})
		}
	}
	for _, first := range []bool{true, false} {
		full := b.Clone()
		full.Segs = []board.Seg{{Net: "C", W: 6, X1: 30.25, Y1: 150, X2: 269.75, Y2: 150}}
		path := copperChain(full, "C", o.Rules)
		names := []string{"A", "B", "C"}
		grid := route.Build(b, names, nil, o.Rules)
		idx := 1
		if first {
			idx = 0
		}
		cut, ok := cutChain(path, grid, geom.Pt{X: path[idx].x, Y: 150}, 65)
		if !ok || len(cut.keep.Lines) != 1 || cut.padFirst != first {
			t.Fatal(cut)
		}
		work := b.Clone()
		l := cut.keep.Lines[0]
		work.Segs = []board.Seg{{Net: "C", W: 6, X1: l.X1, Y1: l.Y1, X2: l.X2, Y2: l.Y2}}
		p := route.Build(work, names, nil, o.Rules)
		original := p.Nets[2].Pads
		p.Nets[2].Pads = original[:1]
		if cut.reachable(p) {
			t.Fatal("missing terminal accepted")
		}
		p.Nets[2].Pads = original
		if !cut.reachable(p) || !reflect.DeepEqual(original[idx], p.Nets[2].Pads[idx]) || !p.Nets[2].Pads[1-idx].Virtual {
			t.Fatal("wrong terminal", first)
		}
		outs, st := route.Solve(p, route.Options{Iters: 4, Deadline: time.Now().Add(2 * time.Second)})
		plans := route.ToPlan(p, outs)
		plans[2].Lines = append(plans[2].Lines, l)
		limits := check.Limits{Clr: o.Rules.Clr, ClrTT: o.Rules.ClrTT, ViaD: o.Rules.ViaD, Edge: o.Rules.Edge, MinWidth: func(string) float64 { return 6 }}
		if v := check.Plan(b, plans, limits); st.Unrouted != 0 || len(v) > 0 {
			t.Fatalf("first=%v unrouted=%d violations=%v", first, st.Unrouted, v)
		}
	}
}

func TestFoldedTerminal(t *testing.T) {
	p := &route.Problem{Rules: route.DefaultRules(), NX: 121, NY: 121}
	path := []joint{{100, 100, 1}, {100, 250, 1}, {155, 250, 1}, {155, 20, 1}}
	center := geom.Pt{X: 100, Y: 100}
	pitch := p.Rules.ViaD + p.Rules.Clr
	for _, scale := range []float64{2, 3, 4} {
		if _, ok := cutChain(path, p, center, scale*pitch); ok {
			t.Fatal("multiple crossings accepted", scale)
		}
	}
	cut, ok := cutChain(path, p, center, pitch)
	if !ok || !cut.padFirst || len(cut.keep.Lines) != 3 || cut.ends[0] != (joint{100, 132.5, 1}) {
		t.Fatal(cut)
	}
}
