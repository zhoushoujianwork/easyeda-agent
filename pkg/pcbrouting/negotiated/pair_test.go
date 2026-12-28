package negotiated

import (
	"reflect"
	"testing"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/check"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

func TestPairKeepsOtherRequestsExplicit(t *testing.T) {
	b, o := crossing(60)
	orig := b.Clone()
	target := NetSpec{Net: "NEW", Width: 6}
	old := NetSpec{Net: "OLD", Width: 6}
	requests := []NetSpec{{Net: "DEFER", Width: 6}, target}
	r := probePair(b, requests, target, old, o.Rules, [route.NL]float64{1, 1, 1}, check.Limits{Clr: o.Rules.Clr, ClrTT: o.Rules.ClrTT, Edge: o.Rules.Edge, ViaD: o.Rules.ViaD}, time.Now().Add(o.Budget), t.Logf)
	if !reflect.DeepEqual(r.Gained, []string{"NEW"}) || !reflect.DeepEqual(r.Moved, []string{"OLD"}) || !reflect.DeepEqual(r.Failed, []string{"DEFER"}) || len(r.Plans) != 3 || !r.Plans[0].Failed || r.Plans[1].Failed || r.Plans[2].Failed || !reflect.DeepEqual(orig, b) {
		t.Fatalf("%+v", r)
	}
}

func TestDistantDetourBlocker(t *testing.T) {
	b, o := crossing(20)
	for i, y := range []float64{35, 35, 157, 180} {
		p := &b.Pads[i]
		p.Y = y
		p.Rect.Y0, p.Rect.Y1 = y-5, y+5
	}
	b.Segs[0].Y1, b.Segs[0].Y2 = 130, 185
	b.Segs = append(b.Segs, board.Seg{Net: "FIXED", X1: 150, Y1: 0, X2: 150, Y2: 116, W: 6})
	if len(nearby(b, []string{"NEW"}, map[string]bool{"OLD": true}, 60)) != 0 {
		t.Fatal("fixture must require a detour")
	}
	orig := b.Clone()
	got, err := Solve(b, []NetSpec{{Net: "NEW"}}, o)
	if err != nil || len(got.Gained) != 1 || len(got.Violations) > 0 || !reflect.DeepEqual(got.Moved, []string{"OLD"}) || !reflect.DeepEqual(b, orig) {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestPairRejectsWidthViolation(t *testing.T) {
	b, o := crossing(60)
	target := NetSpec{Net: "NEW", Width: 6}
	limits := check.Limits{MinWidth: func(string) float64 { return 8 }}
	r := probePair(b, []NetSpec{target}, target, NetSpec{Net: "OLD", Width: 6}, o.Rules, [route.NL]float64{1, 1, 1}, limits, time.Now().Add(o.Budget), t.Logf)
	if len(r.Violations) == 0 || len(r.Gained) != 0 || len(r.Plans) != 0 {
		t.Fatalf("invalid candidate accepted: %+v", r)
	}
}

func TestDetourChecksBothOldNets(t *testing.T) {
	b, o := crossing(60)
	o.Rules.NoTrack = 0
	b.MaxY = 300
	b.Outline[2].Y, b.Outline[3].Y = 300, 300
	b.Segs = nil
	for i, name := range []string{"NEW", "OLD", "SIDE"} {
		for j, x := range []float64{40, 260} {
			y := 50 + 100*float64(i)
			pd := board.Pad{Key: name + string(rune('1'+j)), Net: name, Layers: 1, X: x, Y: y}
			if j == 1 && i < 2 {
				pd.Layers = 2
			}
			pd.Rect = geom.Rect{X0: x - 5, Y0: y - 5, X1: x + 5, Y1: y + 5}
			if i < 2 {
				b.Pads[2*i+j] = pd
			} else {
				b.Pads = append(b.Pads, pd)
			}
		}
	}
	b.Segs = []board.Seg{{Net: "SIDE", X1: 40, Y1: 250, X2: 260, Y2: 250, W: 6}, {Net: "OLD", X1: 40, Y1: 150, X2: 150, Y2: 150, W: 6}, {Layer: 1, Net: "OLD", X1: 150, Y1: 150, X2: 260, Y2: 150, W: 6}}
	b.Vias = []board.Via{{Net: "OLD", X: 150, Y: 150, D: 24}}
	orig := b.Clone()
	target := NetSpec{Net: "NEW", Width: 6}
	limits := check.Limits{Clr: o.Rules.Clr, ClrTT: o.Rules.ClrTT, Edge: o.Rules.Edge, ViaD: o.Rules.ViaD}
	run := func() Result {
		return probeDetour(b, []NetSpec{target}, target, NetSpec{Net: "OLD", Width: 6}, []string{"OLD", "SIDE"}, o, [route.NL]float64{1, 1, 1}, limits, time.Now().Add(o.Budget), t.Logf)
	}
	got := run()
	if !reflect.DeepEqual(got.Gained, []string{"NEW"}) || !reflect.DeepEqual(got.Moved, []string{"OLD", "SIDE"}) || len(got.Plans) != 3 || len(got.Violations) != 0 || !reflect.DeepEqual(orig, b) {
		t.Fatalf("failed=%v violations=%v moved=%v", got.Failed, got.Violations, got.Moved)
	}
	// 切点以外的两段铜必须保留，不能由整网回退掩盖局部失败。
	side := got.Plans[2].Lines
	if len(side) < 3 || !reflect.DeepEqual(side[len(side)-2:], []route.Line{
		{Layer: 0, X1: 40, Y1: 250, X2: 82.5, Y2: 250},
		{Layer: 0, X1: 260, Y1: 250, X2: 217.5, Y2: 250},
	}) {
		t.Fatalf("missing retained ends: %+v", side)
	}
	limits.MinWidth = func(net string) float64 {
		if net == "SIDE" {
			return 8
		}
		return 6
	}
	if bad := run(); len(bad.Violations) == 0 || len(bad.Gained) > 0 || len(bad.Plans) > 0 {
		t.Fatal("side trace violation accepted")
	}
}
