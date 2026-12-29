package negotiated

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

// A synthetic single signal layer. The old trace blocks the centre.
// Moving its middle stretch around NEW is possible only if its pads
// leave enough room to reach the far side.
func crossing(gap float64) (*board.Board, Options) {
	b := &board.Board{DualLayer: true, MaxX: 300, MaxY: 200, Outline: []geom.Pt{{X: 0, Y: 0}, {X: 300, Y: 0}, {X: 300, Y: 200}, {X: 0, Y: 200}}}
	add := func(net, key string, x, y float64) {
		b.Pads = append(b.Pads, board.Pad{Net: net, Key: key, X: x, Y: y, Layers: 1, Rect: geom.Rect{X0: x - 5, Y0: y - 5, X1: x + 5, Y1: y + 5}})
	}
	add("NEW", "J.1", 20, 100)
	add("NEW", "J.2", 280, 100)
	add("OLD", "U.1", 150, gap)
	add("OLD", "U.2", 150, 200-gap)
	b.Segs = []board.Seg{{Net: "OLD", X1: 150, Y1: 18, X2: 150, Y2: 182, W: 6}}
	r := route.DefaultRules()
	r.Width = 6
	r.NoTrack = 2
	return b, Options{Rules: r, Seeds: 1, Budget: 5 * time.Second, Movable: []string{"OLD"}}
}

func TestPreserveExistingNet(t *testing.T) {
	b, o := crossing(20)
	orig := b.Clone()
	got, err := Solve(b, []NetSpec{{Net: "NEW"}}, o)
	if err != nil || len(got.Moved) != 0 || len(got.Lost) != 0 || len(got.Gained) != 0 || len(got.Plans) != 1 || !got.Plans[0].Failed || !reflect.DeepEqual(orig, b) {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestSingleBlockerImprovesCoverage(t *testing.T) {
	b, o := crossing(60)
	b.Pads = append(b.Pads, board.Pad{Key: "R.1", Net: "OTHER", Layers: 1, X: 50, Y: 150, Rect: geom.Rect{X0: 45, Y0: 145, X1: 55, Y1: 155}}, board.Pad{Key: "R.2", Net: "OTHER", Layers: 1, X: 80, Y: 150, Rect: geom.Rect{X0: 75, Y0: 145, X1: 85, Y1: 155}})
	b.Segs = append(b.Segs, board.Seg{Net: "OTHER", X1: 50, Y1: 150, X2: 80, Y2: 150, W: 6})
	o.Movable = append(o.Movable, "OTHER")
	orig := b.Clone()
	got, err := Solve(b, []NetSpec{{Net: "NEW"}}, o)
	if err != nil || !reflect.DeepEqual(got.Moved, []string{"OLD"}) || len(got.Lost) != 0 || len(got.Gained) != 1 || len(got.Failed) != 0 || len(got.Violations) != 0 || !reflect.DeepEqual(orig, b) {
		t.Fatalf("%+v %v", got, err)
	}
}

// The original copper crosses a strip that the current rules make
// impassable to the replacement. Keep it before starting negotiation.
func TestRetainBlockedMovable(t *testing.T) {
	b, o := crossing(20)
	b.Segs = append(b.Segs, board.Seg{Net: "FIXED", X1: 0, Y1: 75, X2: 300, Y2: 75, W: 6})
	orig := b.Clone()
	o.Log = func(format string, args ...any) {
		if strings.HasPrefix(format, "level ") {
			t.Errorf("unexpected search %s", format)
		}
	}
	got, err := Solve(b, []NetSpec{{Net: "NEW"}}, o)
	if err != nil || !reflect.DeepEqual(got.RejectedLosses, []string{"OLD"}) || len(got.Moved) != 0 || len(got.Gained) != 0 || !reflect.DeepEqual(orig, b) {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestViaCapacityRetainsPartialSearch(t *testing.T) {
	b := &board.Board{DualLayer: true, MaxX: 120, MaxY: 80, Outline: []geom.Pt{{X: 0, Y: 0}, {X: 120, Y: 0}, {X: 120, Y: 80}, {X: 0, Y: 80}}}
	var specs []NetSpec
	for i, name := range []string{"A", "B", "C"} {
		specs = append(specs, NetSpec{Net: name})
		y := float64(20 + i*20)
		for j, x := range []float64{20, 100} {
			b.Pads = append(b.Pads, board.Pad{Net: name, Key: []string{"J.", "U."}[j] + name, X: x, Y: y, Layers: 1 << j, Rect: geom.Rect{X0: x - 5, Y0: y - 5, X1: x + 5, Y1: y + 5}})
		}
	}
	r := route.DefaultRules()
	r.ViaD = 40
	warned := false
	got, err := Solve(b, specs, Options{Rules: r, Seeds: 1, Budget: 5 * time.Second, Log: func(format string, args ...any) {
		if strings.HasPrefix(format, "via capacity:") {
			warned = true
		}
	}})
	if err != nil || !warned || len(got.Gained) != 1 || len(got.Failed) != 2 || len(got.Violations) > 0 {
		t.Fatalf("warning=%v result=%+v err=%v", warned, got, err)
	}
}
