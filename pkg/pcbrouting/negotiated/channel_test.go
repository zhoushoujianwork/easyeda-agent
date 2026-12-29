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

func TestSharedChannel(t *testing.T) {
	b, o := crossing(20)
	b.Segs = nil
	b.Pads[0].X, b.Pads[0].Y = 130, 20
	b.Pads[1].X, b.Pads[1].Y = 130, 180
	for i := range b.Pads {
		p := &b.Pads[i]
		p.Rect = geom.Rect{X0: p.X - 4, X1: p.X + 4, Y0: p.Y - 4, Y1: p.Y + 4}
	}
	b.Vias = []board.Via{{Net: "SIDE", X: 120, Y: 100, D: 24}}
	b.Segs = []board.Seg{{Net: "WALL", X1: 0, Y1: 100, X2: 120, Y2: 100, W: 6}, {Net: "WALL", X1: 157, Y1: 100, X2: 300, Y2: 100, W: 6}}
	o.Rules.NoTrack = 2
	o.Rules.ClrTT = 6
	until := time.Now().Add(time.Second)
	test := func(want string) {
		p := route.Build(b, []string{"NEW", "OLD"}, nil, o.Rules)
		original := append([]int16(nil), p.St[0]...)
		if got := sharedChannel(b, p, map[string]bool{"SIDE": true}, until); got != want {
			t.Fatalf("got %q want %q", got, want)
		}
		if !reflect.DeepEqual(p.St[0], original) || sharedChannel(b, p, nil, until) != "" || sharedChannel(b, p, map[string]bool{"SIDE": true}, time.Time{}) != "" {
			t.Fatal("modified grid or ignored eligibility")
		}
	}
	test("SIDE")
	b.Segs[1].X1 = 192
	test("")
	b.Segs[1].X1 = 141
	test("")
}

func TestPlaneChannelSolve(t *testing.T) {
	b, o := crossing(20)
	b.Segs = nil
	b.Pads = b.Pads[2:]
	b.Planes = []board.Plane{{Net: "GND", Layer: 0}}
	b.Vias = []board.Via{{Net: "GND", X: 45, Y: 100, D: 24}, {Net: "GND", X: 255, Y: 100, D: 24}}
	o.Rules.NoTrack = 0
	o.Movable = nil
	var log strings.Builder
	o.Log = func(f string, a ...any) { log.WriteString(f) }
	got, err := Solve(b, []NetSpec{{Net: "OLD"}}, o)
	if err != nil || len(got.Gained) != 1 || len(got.Violations) != 0 || !strings.Contains(log.String(), "plane channel restored") || len(got.Plans[0].Vias) < 2 {
		t.Fatalf("err=%v result=%+v log=%s", err, got, log.String())
	}
	if len(b.Segs) != 0 || len(b.Vias) != 2 {
		t.Fatal("search guide leaked into board")
	}
	for _, s := range got.Plans[0].Lines {
		if s.Layer == 0 && s.X1 != s.X2 && s.Y1 == 100 {
			t.Fatal("guide leaked into signal")
		}
	}
}
