package negotiated

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/check"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/plane"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

func TestShortcutProtectsPour(t *testing.T) {
	b, o := crossing(20)
	b.Pads = b.Pads[2:]
	b.Segs = nil
	o.Rules.NoTrack = 0
	po := plane.DefaultOptions()
	lim := check.Limits{Clr: 6, ClrTT: 6, ViaD: 24, Edge: 12, Plane: &po}
	n := route.PlanNet{Net: "OLD", Width: 6, Vias: []bridgePoint{{150, 55}, {150, 145}}, Lines: []route.Line{
		{X1: 150, Y1: 20, X2: 150, Y2: 55}, {Layer: 1, X1: 150, Y1: 55, X2: 150, Y2: 145}, {X1: 150, Y1: 145, X2: 150, Y2: 180},
	}}
	run := func(d time.Time) route.PlanNet {
		return trimPairs(b, []route.PlanNet{n}, o.Rules, lim, d, func(string, ...any) {})[0]
	}
	d := time.Now().Add(time.Second)
	if m := run(d); len(m.Vias) != 0 || len(m.Lines) != 1 || trackLength(m.Lines) != 160 || !reflect.DeepEqual(run(time.Time{}), n) {
		t.Fatal(m)
	}
	b.Planes = []board.Plane{{Net: "GND", Layer: 0}}
	b.Vias = []board.Via{{Net: "GND", X: 45, Y: 100, D: 24}, {Net: "GND", X: 255, Y: 100, D: 24}}
	if len(check.Plan(b, []route.PlanNet{n}, lim)) != 0 || !reflect.DeepEqual(run(d), n) {
		t.Fatal("lost return path")
	}
	n.Lines[1].Y1++
	if len(shortcuts(n)) != 0 {
		t.Fatal("accepted broken chain")
	}
}

func TestRetainAndExtend(t *testing.T) {
	b, o := crossing(60)
	o.Rules.NoTrack = 0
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
	for _, p := range b.Pads[:2] {
		p.Net = "NEXT"
		p.Key = "N" + p.Key
		p.Y += 32
		p.Rect.Y0 += 32
		p.Rect.Y1 += 32
		b.Pads = append(b.Pads, p)
	}
	o.Movable = []string{"OLD", "BACK"}
	retained := false
	o.Log = func(f string, args ...any) {
		if strings.HasPrefix(f, "retained ") {
			retained = true
		}
	}
	initial := b.Clone()
	res, err := Solve(b, []NetSpec{{Net: "NEW"}, {Net: "NEXT"}}, o)
	if err != nil || !retained || len(res.Gained) != 2 || len(res.Plans) != 4 || len(res.Moved) != 2 || len(res.Failed)+len(res.Lost)+len(res.Violations) != 0 || !reflect.DeepEqual(initial, b) {
		t.Fatalf("%v retained=%v %+v", err, retained, res)
	}
}

func TestChainRollback(t *testing.T) {
	b, _ := crossing(20)
	a := route.PlanNet{Net: "NEW", Width: 6, Lines: []route.Line{{X1: 20, Y1: 100, X2: 280, Y2: 100}}}
	base := Result{Plans: []route.PlanNet{a, {Net: "OLD", Failed: true}}, Gained: []string{"NEW"}, Failed: []string{"OLD"}}
	fixed := frozenCandidate(b, base.Plans, 24)
	if len(fixed.Segs) != 2 || fixed.Segs[0] != b.Segs[0] || len(b.Segs) != 1 {
		t.Fatal("lost unresolved copper or mutated input")
	}
	lim := check.Limits{Clr: 6, ClrTT: 6, ViaD: 24, Edge: 12}
	for _, n := range []route.PlanNet{a, {Net: "OLD", Width: 6, Lines: []route.Line{{X1: 150, Y1: 20, X2: 150, Y2: 180}}}} {
		if got := combineGroups(b, base, Result{Plans: []route.PlanNet{n}}, lim); !reflect.DeepEqual(got, base) || !base.Plans[1].Failed {
			t.Fatal(got)
		}
	}
}
