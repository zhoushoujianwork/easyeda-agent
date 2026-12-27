package negotiated

import (
	"reflect"
	"testing"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/check"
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
