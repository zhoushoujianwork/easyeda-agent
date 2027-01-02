package plane

import (
	"reflect"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

func TestChannelsExcludeEdgeAndExistingCuts(t *testing.T) {
	b := &board.Board{DualLayer: true, MaxX: 300, MaxY: 200, Outline: []geom.Pt{{X: 0, Y: 0}, {X: 300, Y: 0}, {X: 300, Y: 200}, {X: 0, Y: 200}},
		Vias: []board.Via{{Net: "REF", X: 80, Y: 100, D: 24}, {Net: "REF", X: 260, Y: 100, D: 24}}, Planes: []board.Plane{{Net: "REF", Layer: 1}}}
	line := route.Line{Layer: 1, X1: 180, Y1: 20, X2: 180, Y2: 180}
	p := route.PlanNet{Net: "SIG", Width: 6, Lines: []route.Line{{Layer: 1, X1: 12, Y1: 20, X2: 12, Y2: 180}, line}}
	r, o := route.DefaultRules(), DefaultOptions()
	hints := Channels(b, p, r, o)
	if len(hints) != 3 {
		t.Fatal(hints)
	}
	for _, h := range hints {
		if h.Layer != 1 || h.Net != "REF" || h.X1 >= 180 || h.X2 <= 180 {
			t.Fatal(h)
		}
	}
	p.Lines[1].Y1, p.Lines[1].Y2 = line.Y2, line.Y1
	if reversed := Channels(b, p, r, o); !reflect.DeepEqual(reversed, hints) {
		t.Fatal(reversed)
	}
	b.Segs = []board.Seg{{Net: "FIXED", Layer: 1, W: 6, X1: 145, Y1: 0, X2: 145, Y2: 200}}
	if got := Channels(b, p, r, o); len(got) != 0 {
		t.Fatal("pre-existing cut", got)
	}
	ref := o.WithOriginalCopper(b)
	b.Segs = nil
	if got := Channels(b, p, r, ref); !reflect.DeepEqual(got, hints) {
		t.Fatal("a reference split masked the local detour", got)
	}
}
