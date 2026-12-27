package plane

import (
	"reflect"
	"testing"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

func TestBaselineRestoresPlaneAfterRemovingCandidate(t *testing.T) {
	b := &board.Board{MaxX: 200, MaxY: 200, Outline: []geom.Pt{{X: 0, Y: 0}, {X: 200, Y: 0}, {X: 200, Y: 200}, {X: 0, Y: 200}}, Vias: []board.Via{{Net: "GND", X: 40, Y: 100, D: 24}, {Net: "GND", X: 160, Y: 100, D: 24}}, Planes: []board.Plane{{Layer: 0, Net: "GND"}}}
	opts := DefaultOptions()
	base := prepare(b, b.Planes[0], opts)
	cut := []route.PlanNet{{Net: "SIG", Width: 6, Lines: []route.Line{{Layer: 0, X1: 100, Y1: 0, X2: 100, Y2: 200}}}}
	clean := Analyze(b, nil, opts)[0]
	if clean.Pieces != 1 || len(clean.Detached) != 0 {
		t.Fatal(clean)
	}
	for range 2 {
		got := base.evaluate(cut)
		if len(got.Detached) != 1 || !reflect.DeepEqual(got, Analyze(b, cut, opts)[0]) {
			t.Fatal(got)
		}
		if restored := base.evaluate(nil); !reflect.DeepEqual(restored, clean) {
			t.Fatalf("candidate leaked into baseline: %+v", restored)
		}
	}

	plans, pulled := Repair(b, cut, nil, route.DefaultRules(), opts, route.Options{Deadline: time.Now().Add(-time.Second), Log: func(string, ...any) { t.Fatal("started repair after deadline") }})
	if len(pulled) != 1 || !plans[0].Failed || len(plans[0].Lines) != 0 || len(cut[0].Lines) != 1 {
		t.Fatalf("expired repair must remove the cut without rerouting: %+v", plans)
	}
}
