package route_test

import (
	"math/rand"
	"testing"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/check"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/plane"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

func newBoard(w, h float64) *board.Board {
	return &board.Board{MaxX: w, MaxY: h, Outline: []geom.Pt{{X: 0, Y: 0}, {X: w, Y: 0}, {X: w, Y: h}, {X: 0, Y: h}}}
}

func pad(b *board.Board, key, net string, layer int, x, y, w, h float64) {
	b.Pads = append(b.Pads, board.Pad{Key: key, Net: net, Layers: 1 << layer, X: x, Y: y, Rect: geom.Rect{X0: x - w/2, Y0: y - h/2, X1: x + w/2, Y1: y + h/2}})
}

var lim = check.Limits{Clr: 5.98, ClrTT: 4.02, Edge: 11.8, ViaD: 24}

func solve(t *testing.T, b *board.Board, nets []string) []route.PlanNet {
	t.Helper()
	p := route.Build(b, nets, nil, route.DefaultRules())
	outs, _ := route.Solve(p, route.Options{Iters: 30, RipRounds: 20})
	plans := route.ToPlan(p, outs)
	if vs := check.Plan(b, plans, lim); len(vs) > 0 {
		t.Fatalf("plan has %d violations, first: %s", len(vs), vs[0])
	}
	return plans
}

func failed(plans []route.PlanNet) (n int) {
	for _, p := range plans {
		if p.Failed {
			n++
		}
	}
	return
}

func TestStraight(t *testing.T) {
	b := newBoard(300, 200)
	pad(b, "A.1", "N1", 0, 50, 100, 20, 20)
	pad(b, "B.1", "N1", 0, 250, 100, 20, 20)
	plans := solve(t, b, []string{"N1"})
	if failed(plans) != 0 || len(plans[0].Vias) != 0 {
		t.Fatalf("want a via-free route, got failed=%d vias=%d", failed(plans), len(plans[0].Vias))
	}
}

// Two nets whose pads form a cross on one layer: one of them has to change layer or go around.
func TestCrossing(t *testing.T) {
	b := newBoard(300, 300)
	pad(b, "A.1", "H", 0, 40, 150, 20, 20)
	pad(b, "A.2", "H", 0, 260, 150, 20, 20)
	pad(b, "B.1", "V", 0, 150, 40, 20, 20)
	pad(b, "B.2", "V", 0, 150, 260, 20, 20)
	// walls keep both nets from simply walking around each other on the top layer
	b.Segs = append(b.Segs, board.Seg{Layer: 0, Net: "W", X1: 0, Y1: 100, X2: 300, Y2: 100, W: 10},
		board.Seg{Layer: 0, Net: "W", X1: 0, Y1: 200, X2: 300, Y2: 200, W: 10})
	plans := solve(t, b, []string{"H", "V"})
	if failed(plans) != 0 {
		t.Fatalf("both nets should route, %d failed", failed(plans))
	}
	if len(plans[0].Vias)+len(plans[1].Vias) == 0 {
		t.Fatalf("crossing behind walls needs at least one via")
	}
}

// A 0.4 mm-pitch pad row where every pad has to escape to a pad on the far side.
func TestFinePitchRow(t *testing.T) {
	b := newBoard(400, 400)
	var nets []string
	for i := 0; i < 8; i++ {
		n := string(rune('a' + i))
		nets = append(nets, n)
		pad(b, "J."+n, n, 1, 140+float64(i)*15.75, 100, 7.9, 25.6)
		pad(b, "U."+n, n, 0, 60+float64(7-i)*40, 320, 20, 30) // reversed order forces crossings
	}
	plans := solve(t, b, nets)
	if f := failed(plans); f != 0 {
		t.Fatalf("%d of 8 fine-pitch nets unrouted", f)
	}
}

// A pad fenced in on every layer cannot be routed; the solver must say so and Diagnose must flag it.
func TestEnclosedPad(t *testing.T) {
	b := newBoard(300, 300)
	pad(b, "A.1", "N1", 0, 150, 150, 20, 20)
	pad(b, "B.1", "N1", 0, 40, 40, 20, 20)
	for l := 0; l < board.NL; l++ {
		for _, s := range [][4]float64{{110, 110, 190, 110}, {190, 110, 190, 190}, {190, 190, 110, 190}, {110, 190, 110, 110}} {
			b.Segs = append(b.Segs, board.Seg{Layer: l, Net: "W", X1: s[0], Y1: s[1], X2: s[2], Y2: s[3], W: 10})
		}
	}
	p := route.Build(b, []string{"N1"}, nil, route.DefaultRules())
	outs, st := route.Solve(p, route.Options{Iters: 5, RipRounds: 3})
	if !outs[0].Failed || st.Unrouted != 1 || st.Iterations != 1 {
		t.Fatalf("enclosed pad must be reported unrouted")
	}
	// the cage is 30 mil wide inside: room for a via, so flag by reach, not by via count
	found := false
	for _, tr := range route.Diagnose(p, 3000) {
		if tr.Pad == "A.1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Diagnose did not report the enclosed pad")
	}
}

func TestCheckerCatchesViolations(t *testing.T) {
	b := newBoard(300, 300)
	pad(b, "A.1", "N1", 0, 50, 100, 20, 20)
	pad(b, "A.2", "N1", 0, 250, 100, 20, 20)
	pad(b, "B.1", "N2", 0, 150, 108, 10, 10)
	bad := []route.PlanNet{{Net: "N1", Width: 5, Lines: []route.Line{{Layer: 0, X1: 50, Y1: 100, X2: 250, Y2: 100}}}}
	vs := check.Plan(b, bad, lim)
	if len(vs) != 1 || vs[0].Kind != "track-pad" {
		t.Fatalf("want one track-pad violation, got %v", vs)
	}
	open := []route.PlanNet{{Net: "N1", Width: 5, Lines: []route.Line{{Layer: 0, X1: 50, Y1: 100, X2: 100, Y2: 100}}}}
	vs = check.Plan(b, open, lim)
	if len(vs) != 1 || vs[0].Kind != "open" {
		t.Fatalf("want one open violation, got %v", vs)
	}
}

// When the time budget is already spent the solver still returns a legal (possibly partial) plan.
func TestDeadlineReturnsLegalState(t *testing.T) {
	b := newBoard(400, 400)
	var nets []string
	for i := 0; i < 8; i++ {
		n := string(rune('a' + i))
		nets = append(nets, n)
		pad(b, "J."+n, n, 1, 140+float64(i)*15.75, 100, 7.9, 25.6)
		pad(b, "U."+n, n, 0, 60+float64(7-i)*40, 320, 20, 30)
	}
	p := route.Build(b, nets, nil, route.DefaultRules())
	outs, st := route.Solve(p, route.Options{Iters: 30, RipRounds: 20, Deadline: time.Now().Add(-time.Second)})
	if !st.TimedOut || st.Iterations != 1 {
		t.Fatalf("want a timed-out run after one iteration, got %+v", st)
	}
	if vs := check.Plan(b, route.ToPlan(p, outs), lim); len(vs) > 0 {
		t.Fatalf("timed-out plan must still be legal, first violation: %s", vs[0])
	}
}

// A pad at the end of a narrow dead-end corridor whose mouth is plugged by a capacitor:
// the tool must name the capacitor and propose moving it out of the way.
func TestSuggestMoveFreesTrappedPad(t *testing.T) {
	b := newBoard(300, 300)
	pad(b, "U1.1", "N1", 0, 150, 120, 8, 8)
	pad(b, "U2.1", "N1", 0, 60, 260, 20, 20)
	b.Pads[0].Comp, b.Pads[1].Comp = "U1", "U2"
	for l := 0; l < board.NL; l++ {
		for _, s := range [][4]float64{{135, 100, 135, 200}, {165, 100, 165, 200}, {135, 100, 165, 100}} {
			b.Segs = append(b.Segs, board.Seg{Layer: l, Net: "W", X1: s[0], Y1: s[1], X2: s[2], Y2: s[3], W: 4})
		}
	}
	pad(b, "C1.1", "X", 0, 143, 190, 8, 8)
	pad(b, "C1.2", "Y", 0, 157, 190, 8, 8)
	b.Pads[2].Comp, b.Pads[3].Comp = "C1", "C1"
	r := route.DefaultRules()
	p := route.Build(b, []string{"N1"}, nil, r)
	var tr *route.Trapped
	for _, x := range route.Diagnose(p, 3000) {
		if x.Pad == "U1.1" && x.ViaSites == 0 {
			tr = &x
		}
	}
	if tr == nil {
		t.Fatalf("U1.1 should be trapped")
	}
	if comps, _ := route.Blockers(b, *tr, r); len(comps) != 1 || comps[0] != "C1" {
		t.Fatalf("want C1 as the blocking component, got %v", comps)
	}
	moves := route.SuggestMoves(b, []string{"N1"}, nil, r, 3000, 3)
	if len(moves) != 1 || moves[0].Comp != "C1" {
		t.Fatalf("want one move of C1, got %+v", moves)
	}
	nb := b.Clone()
	nb.MoveComp("C1", moves[0].DX, moves[0].DY)
	plans := solve(t, nb, []string{"N1"})
	if failed(plans) != 0 {
		t.Fatalf("net must route after the suggested move")
	}
}

// A fine-pitch row in a chute whose mouth is crowded by three capacitors right in front of
// the pads: not all nets can leave. The congestion analysis must find moves that let more out.
func TestCongestionSuggestsMoves(t *testing.T) {
	b := newBoard(400, 400)
	var nets []string
	for i := 0; i < 8; i++ {
		n := string(rune('a' + i))
		nets = append(nets, n)
		pad(b, "J."+n, n, 1, 145+float64(i)*15.75, 100, 7.9, 25.6)
		b.Pads[len(b.Pads)-1].Comp = "J"
		pad(b, "U."+n, n, 0, 40+float64(i)*45, 370, 20, 20)
		b.Pads[len(b.Pads)-1].Comp = "U"
	}
	for l := 0; l < board.NL; l++ { // chute: closed below and at both sides, open towards +y
		for _, s := range [][4]float64{{120, 70, 290, 70}, {120, 70, 120, 230}, {290, 70, 290, 230}} {
			b.Segs = append(b.Segs, board.Seg{Layer: l, Net: "W", X1: s[0], Y1: s[1], X2: s[2], Y2: s[3], W: 6})
		}
	}
	for i, x := range []float64{160, 205, 250} { // capacitors plugging the chute just above the pads
		c := string(rune('1' + i))
		for k, dx := range []float64{-11, 11} {
			pad(b, "C"+c+"."+string(rune('1'+k)), "P"+c+string(rune('a'+k)), 1, x+dx, 132, 16, 18)
			b.Pads[len(b.Pads)-1].Comp = "C" + c
		}
	}
	reps := route.Congestion(b, nets, route.DefaultRules(), route.CongestOptions{Ring: 100, MaxMoves: 3})
	var rep *route.EscapeReport
	for i := range reps {
		if reps[i].Comp == "J" {
			rep = &reps[i]
		}
	}
	if rep == nil || rep.Demand != 8 {
		t.Fatalf("want a report for J with demand 8, got %+v", reps)
	}
	if rep.Escaped >= 8 {
		t.Fatalf("layout should be congested, but all %d escape", rep.Escaped)
	}
	if len(rep.Moves) == 0 || rep.EscapedAfter <= rep.Escaped {
		t.Fatalf("want moves that raise the escape count above %d, got %+v", rep.Escaped, rep)
	}
	t.Logf("escape %d -> %d of %d with moves %+v", rep.Escaped, rep.EscapedAfter, rep.Demand, rep.Moves)
}

// A join net: only the listed pad is routed, and it ends on the net's existing copper.
func TestJoinHooksPadToExistingCopper(t *testing.T) {
	b := newBoard(300, 300)
	pad(b, "C1.1", "GND", 0, 60, 60, 20, 20)
	pad(b, "C9.1", "GND", 0, 250, 250, 20, 20) // another GND pad the plan is not responsible for
	b.Segs = append(b.Segs, board.Seg{Layer: 1, Net: "GND", X1: 200, Y1: 40, X2: 200, Y2: 200, W: 12})
	r := route.DefaultRules()
	p := route.BuildJoin(b, []string{"GND"}, nil, r, map[string][]string{"GND": {"C1.1"}})
	outs, _ := route.Solve(p, route.Options{Iters: 5, RipRounds: 3})
	plans := route.ToPlan(p, outs)
	if plans[0].Failed || !plans[0].Join || len(plans[0].Pads) != 1 || len(plans[0].Vias) == 0 {
		t.Fatalf("want C1.1 hooked to the bottom-layer GND track through a via, got %+v", plans[0])
	}
	if vs := check.Plan(b, plans, lim); len(vs) > 0 {
		t.Fatalf("join plan has violations: %v", vs)
	}
	plans[0].Lines = plans[0].Lines[:1] // cut it short: the checker must notice the pad is no longer hooked up
	plans[0].Vias = nil
	if vs := check.Plan(b, plans, lim); len(vs) == 0 {
		t.Fatalf("checker missed an unhooked join pad")
	}
}

// A plane via ringed by signal tracks on the plane layer is cut off; the repair moves
// the offending net off the plane layer and the plane is whole again.
func TestPlaneRepair(t *testing.T) {
	b := newBoard(400, 400)
	b.Planes = []board.Plane{{Layer: 2, Net: "VCC", Outline: b.Outline}}
	b.Vias = []board.Via{{Net: "VCC", X: 100, Y: 200, D: 24}, {Net: "VCC", X: 300, Y: 200, D: 24}}
	pad(b, "A.1", "S", 0, 200, 40, 20, 20)
	pad(b, "A.2", "S", 0, 200, 360, 20, 20)
	// a hand-made plan: S crosses the whole board on the plane layer, between the two vias
	cut := []route.PlanNet{{Net: "S", Width: 5, Vias: [][2]float64{{200, 80}, {200, 320}}, Lines: []route.Line{
		{Layer: 0, X1: 200, Y1: 40, X2: 200, Y2: 80}, {Layer: 2, X1: 200, Y1: 80, X2: 200, Y2: 320}, {Layer: 0, X1: 200, Y1: 320, X2: 200, Y2: 360},
		{Layer: 2, X1: 200, Y1: 80, X2: 0, Y2: 80}, {Layer: 2, X1: 200, Y1: 80, X2: 400, Y2: 80},
		{Layer: 2, X1: 200, Y1: 320, X2: 200, Y2: 400}, {Layer: 2, X1: 200, Y1: 80, X2: 200, Y2: 0}}}}
	po := plane.DefaultOptions()
	rep := plane.Analyze(b, cut, po)
	if len(rep) != 1 || len(rep[0].Detached) != 1 || rep[0].Worst() != "S" {
		t.Fatalf("want one detached terminal blamed on S, got %+v", rep)
	}
	lp := lim
	lp.Plane = &po
	if vs := check.Plan(b, cut, lp); len(vs) == 0 {
		t.Fatal("checker missed the cut plane")
	}
	fixed, pulled := plane.Repair(b, cut, nil, route.DefaultRules(), po, route.Options{Iters: 30, RipRounds: 20})
	if len(pulled) != 1 || failed(fixed) != 0 {
		t.Fatalf("want S pulled and rerouted, got pulled=%v failed=%d", pulled, failed(fixed))
	}
	for _, l := range fixed[0].Lines {
		if l.Layer == 2 {
			t.Fatal("rerouted net still runs on the plane layer")
		}
	}
	if vs := check.Plan(b, fixed, lp); len(vs) > 0 {
		t.Fatalf("repaired plan has %d violations, first: %s", len(vs), vs[0])
	}
}

// Two vias of one net 7.5 mil apart have overlapping holes; the checker must say so.
func TestSameNetViaHoles(t *testing.T) {
	b := newBoard(300, 200)
	pad(b, "A.1", "N", 0, 50, 100, 20, 20)
	pad(b, "B.1", "N", 0, 250, 100, 20, 20)
	plan := []route.PlanNet{{Net: "N", Width: 5, Vias: [][2]float64{{150, 100}, {157.5, 100}},
		Lines: []route.Line{{Layer: 0, X1: 50, Y1: 100, X2: 250, Y2: 100}}}}
	vs := check.Plan(b, plan, lim)
	if len(vs) != 1 || vs[0].Kind != "via-hole" {
		t.Fatalf("want one via-hole violation, got %v", vs)
	}
}

// A net narrower than its class allows is a violation.
func TestWidthRule(t *testing.T) {
	b := newBoard(300, 200)
	pad(b, "A.1", "N", 0, 50, 100, 20, 20)
	pad(b, "B.1", "N", 0, 250, 100, 20, 20)
	plan := []route.PlanNet{{Net: "N", Width: 5, Lines: []route.Line{{Layer: 0, X1: 50, Y1: 100, X2: 250, Y2: 100}}}}
	lw := lim
	lw.MinWidth = func(string) float64 { return 6 }
	vs := check.Plan(b, plan, lw)
	if len(vs) != 1 || vs[0].Kind != "width" {
		t.Fatalf("want one width violation, got %v", vs)
	}
}

// A net the audit names is taken off the banned layer and still gets routed another way.
func TestAuditBansLayer(t *testing.T) {
	b := newBoard(900, 300)
	pad(b, "A.1", "S", 0, 100, 40, 20, 20)
	pad(b, "A.2", "S", 0, 100, 260, 20, 20)
	// top and bottom are walled except for a gap at the far right: the inner layer is the short way
	for _, l := range []uint8{1, 2} {
		b.Blocks = append(b.Blocks, board.Block{Layers: l, Net: "", Rect: geom.Rect{X0: 0, Y0: 145, X1: 840, Y1: 155}, Kind: "keepout"})
	}
	p := route.Build(b, []string{"S"}, nil, route.DefaultRules())
	inner := func(outs []route.NetOut) bool {
		for _, path := range outs[0].Paths {
			for _, st := range path {
				if st.L == 2 {
					return true
				}
			}
		}
		return false
	}
	outs, _ := route.Solve(p, route.Options{Iters: 30, RipRounds: 20})
	if outs[0].Failed || !inner(outs) {
		t.Fatalf("setup: the unconstrained route should take the inner layer (failed=%v)", outs[0].Failed)
	}
	calls := 0
	outs, _ = route.Solve(p, route.Options{Iters: 30, RipRounds: 20, BanLayers: 1 << 2, Audit: func(o []route.NetOut) []string {
		calls++
		if inner(o) {
			return []string{"S"}
		}
		return nil
	}})
	if calls == 0 || outs[0].Failed || inner(outs) {
		t.Fatalf("want S routed off the inner layer, got calls=%d failed=%v inner=%v", calls, outs[0].Failed, inner(outs))
	}
	if vs := check.Plan(b, route.ToPlan(p, outs), lim); len(vs) > 0 {
		t.Fatalf("plan has %d violations, first: %s", len(vs), vs[0])
	}
}

func TestTwoLayerSnapshot(t *testing.T) {
	b := newBoard(200, 200)
	b.DualLayer = true
	b.TrackClearance = 6
	pad(b, "A.1", "N", 0, 40, 100, 10, 10)
	pad(b, "B.1", "N", 0, 160, 100, 10, 10)
	p := route.Build(b, []string{"N"}, nil, route.DefaultRules())
	if p.Rules.ClrTT != 6 {
		t.Fatal("lost measured clearance")
	}
	for _, v := range p.St[2] {
		if v != -1 {
			t.Fatal("inner layer left available")
		}
	}
	if failed(solve(t, b, []string{"N"})) != 0 {
		t.Fatal("top layer route failed")
	}
	bad := []route.PlanNet{{Net: "N", Width: 6, Lines: []route.Line{{Layer: 2, X1: 40, Y1: 100, X2: 160, Y2: 100}}}}
	if v := check.Plan(b, bad, lim); len(v) != 1 || v[0].Kind != "layer" {
		t.Fatal(v)
	}
}

func TestMeasuredClearanceAgainstFixedTrack(t *testing.T) {
	b := newBoard(200, 200)
	b.TrackClearance = 8
	b.Segs = []board.Seg{{Layer: 0, Net: "fixed", X1: 40, Y1: 113, X2: 160, Y2: 113, W: 6}}
	pad(b, "A.1", "N", 0, 40, 100, 10, 10)
	pad(b, "B.1", "N", 0, 160, 100, 10, 10)
	plan := []route.PlanNet{{Net: "N", Width: 6, Lines: []route.Line{{Layer: 0, X1: 40, Y1: 100, X2: 160, Y2: 100}}}}
	v := check.Plan(b, plan, lim)
	if len(v) != 1 || v[0].Kind != "track-fixed" {
		t.Fatal(v)
	}
	r := route.DefaultRules()
	r.Width = 6
	p := route.Build(b, []string{"N"}, nil, r)
	if p.St[0][p.Cell(100, 100)] != -1 {
		t.Fatal("fixed track clearance ignored")
	}
}

// 两条直线之间的第三条线从右侧穿入，需为平行线和换层留出间距。
func TestRetryCorridor(t *testing.T) {
	b := newBoard(150, 150)
	b.DualLayer = true
	pad(b, "A.1", "A", 0, 60, 120, 10, 10)
	pad(b, "A.2", "A", 0, 60, 30, 10, 10)
	pad(b, "B.1", "B", 0, 120, 120, 10, 10)
	pad(b, "B.2", "B", 0, 60, 90, 10, 10)
	pad(b, "C.1", "C", 0, 90, 30, 10, 10)
	pad(b, "C.2", "C", 0, 90, 120, 10, 10)
	p := route.Build(b, []string{"A", "B", "C"}, nil, route.DefaultRules())
	opts := route.Options{Iters: 4, RipRounds: 2, LayerCost: [3]float64{3, 3, 1.5}, RetryCorridor: true}
	out, st := route.Solve(p, opts)
	if st.Unrouted != 0 {
		t.Fatal(st)
	}
	if vs := check.Plan(b, route.ToPlan(p, out), lim); len(vs) != 0 {
		t.Fatal(vs)
	}

	opts.Deadline = time.Now().Add(-time.Second)
	if _, late := route.Solve(p, opts); !late.TimedOut || late.Iterations != 1 {
		t.Fatal(late)
	}
}

// 固定随机种子，每轮对比同一批 120 个双层三网样本，统计完整且通过离线检查的方案。
func BenchmarkCorridorRetry(b *testing.B) {
	var baseline, recovered, lost int
	for i := 0; i < b.N; i++ {
		rng := rand.New(rand.NewSource(1))
		for sample := 0; sample < 120; sample++ {
			board := newBoard(150, 150)
			board.DualLayer = true
			nets := []string{"A", "B", "C"}
			for j, k := range rng.Perm(16)[:6] {
				pad(board, string(rune('a'+j)), nets[j/2], 0, float64(30+30*(k%4)), float64(30+30*(k/4)), 10, 10)
			}
			p := route.Build(board, nets, nil, route.DefaultRules())
			valid := func(retry bool) bool {
				out, st := route.Solve(p, route.Options{Iters: 4, RipRounds: 2, LayerCost: [3]float64{3, 3, 1.5}, RetryCorridor: retry})
				return st.Unrouted == 0 && len(check.Plan(board, route.ToPlan(p, out), lim)) == 0
			}
			before, after := valid(false), valid(true)
			if before {
				baseline++
			}
			if before && !after {
				lost++
			}
			if !before && after {
				recovered++
			}
		}
	}
	b.ReportMetric(float64(baseline)/float64(b.N), "baseline/op")
	b.ReportMetric(float64(recovered)/float64(b.N), "recovered/op")
	b.ReportMetric(float64(lost)/float64(b.N), "lost/op")
}

func TestRoundPadCornerClearance(t *testing.T) {
	b := newBoard(240, 240)
	pad(b, "C", "fixed", 0, 100, 100, 60, 60)
	b.Pads[0].Radius = 30
	r := route.DefaultRules()
	r.Grid = 1
	r.Width = 6
	r.Clr = 6
	lim := check.Limits{Clr: r.Clr, ViaD: r.ViaD}
	g := route.Build(b, []string{"S"}, nil, r)
	for _, tc := range []struct {
		x            float64
		via, blocked bool
	}{
		{128, false, false}, {127, false, true}, {134, true, false}, {133, true, true},
	} {
		c := g.Cell(tc.x, tc.x)
		blocked := g.St[0][c] != 0
		n := route.PlanNet{Net: "S", Width: r.Width}
		if tc.via {
			blocked = g.Sv[c] != 0
			n.Vias = [][2]float64{{tc.x, tc.x}}
		} else {
			n.Lines = []route.Line{{X1: tc.x - 10, Y1: tc.x + 10, X2: tc.x + 10, Y2: tc.x - 10}}
		}
		vv := check.Plan(b, []route.PlanNet{n}, lim)
		if blocked != tc.blocked || (len(vv) > 0) != tc.blocked {
			t.Fatalf("%+v grid %v violations %v", tc, blocked, vv)
		}
	}
	own := route.Build(b, []string{"fixed"}, nil, r)
	for _, c := range own.Nets[0].Pads[0].Cells {
		x, y := own.XY(c)
		if b.Pads[0].PointDistance(geom.Pt{X: x, Y: y}) > 0 {
			t.Fatal("entry outside circle", x, y)
		}
	}
}

func TestRoundPadCornerIsNotAnEndpoint(t *testing.T) {
	b := newBoard(240, 240)
	pad(b, "C", "S", 0, 100, 100, 60, 60)
	b.Pads[0].Radius = 30
	pad(b, "D", "S", 0, 180, 180, 20, 20)
	for _, x := range []float64{128, 120} {
		p := route.PlanNet{Net: "S", Width: 6, Lines: []route.Line{{X1: x, Y1: x, X2: 180, Y2: 180}}}
		vv := check.Plan(b, []route.PlanNet{p}, check.Limits{})
		if x == 128 && (len(vv) != 1 || vv[0].Kind != "open") || x == 120 && len(vv) != 0 {
			t.Fatalf("endpoint %g: %v", x, vv)
		}
	}
}
