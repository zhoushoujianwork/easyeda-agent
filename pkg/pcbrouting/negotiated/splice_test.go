package negotiated

import (
	"reflect"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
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
		{"pad inside", []joint{{140, 150, 0}, {260, 150, 0}}, nil, 0},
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
