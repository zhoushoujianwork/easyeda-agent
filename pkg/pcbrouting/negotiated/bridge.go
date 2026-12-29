package negotiated

import (
	"math"
	"sort"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/check"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/plane"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

type bridgePoint = [2]float64

// Join two fixed anchors with an axial and a diagonal leg.
func bridgeLegs(layer int, a, b bridgePoint, diagFirst bool) []route.Line {
	dx, dy := b[0]-a[0], b[1]-a[1]
	d := min(math.Abs(dx), math.Abs(dy))
	x, y := math.Copysign(d, dx), math.Copysign(d, dy)
	m := bridgePoint{b[0] - x, b[1] - y}
	if diagFirst {
		m = bridgePoint{a[0] + x, a[1] + y}
	}
	var lines []route.Line
	for _, v := range []bridgePoint{m, b} {
		if a != v {
			lines = append(lines, route.Line{Layer: layer, X1: a[0], Y1: a[1], X2: v[0], Y2: v[1]})
		}
		a = v
	}
	return lines
}

func bridgeVariants(n route.PlanNet, i int, r route.Rules, try func(route.PlanNet) bool) bool {
	if r.Grid <= 0 || i < 1 || i+1 >= len(n.Lines) {
		return false
	}
	a, s, b := n.Lines[i-1], n.Lines[i], n.Lines[i+1]
	if s.Layer < 0 || s.Layer > 1 || a.Layer != s.Layer || a.X2 != s.X1 || a.Y2 != s.Y1 || s.X2 != b.X1 || s.Y2 != b.Y1 {
		return false
	}
	start, end := bridgePoint{a.X1, a.Y1}, bridgePoint{b.X2, b.Y2}
	join := func(vias []bridgePoint, parts ...[]route.Line) bool {
		m := n
		m.Vias = vias
		m.Lines = append([]route.Line{}, n.Lines[:i-1]...)
		for _, lines := range parts {
			m.Lines = append(m.Lines, lines...)
		}
		m.Lines = append(m.Lines, n.Lines[i+2:]...)
		return try(m)
	}
	dx, dy := s.X2-s.X1, s.Y2-s.Y1
	span := max(math.Abs(dx), math.Abs(dy))
	if span == 0 {
		return false
	}
	if b.Layer != s.Layer {
		// Move an existing layer change along the incoming track's extension.
		for j, v := range n.Vias {
			if v != (bridgePoint{s.X2, s.Y2}) {
				continue
			}
			u, w := a.X2-a.X1, a.Y2-a.Y1
			d := max(math.Abs(u), math.Abs(w))
			if d == 0 {
				return false
			}
			for k := 1; k < 9; k++ {
				step := math.Round(span*float64(k)/9/r.Grid) * r.Grid
				if step <= 0 || step >= span {
					continue
				}
				p := bridgePoint{s.X1 + u/d*step, s.Y1 + w/d*step}
				if u == 0 {
					p[1] = math.Round(p[1]/r.Grid) * r.Grid
				}
				if w == 0 {
					p[0] = math.Round(p[0]/r.Grid) * r.Grid
				}
				vias := append([]bridgePoint{}, n.Vias...)
				vias[j] = p
				if join(vias, bridgeLegs(s.Layer, start, p, false), bridgeLegs(b.Layer, p, end, true)) {
					return true
				}
			}
		}
		return false
	}
	// Shift a parallel section to the opposite layer and rejoin both anchors.
	if span < 2*r.ViaD || r.NoTrack>>uint(1-s.Layer)&1 != 0 {
		return false
	}
	ux, uy := dx/span, dy/span
	if math.Abs(ux) != 1 && ux != 0 || math.Abs(uy) != 1 && uy != 0 {
		return false
	}
	gap := r.ViaD + r.Clr
	snap := func(x float64) float64 { return math.Round(x/r.Grid) * r.Grid }
	for _, scale := range []float64{0, 1, -1, 2, -2, 3, -3} {
		shift := snap(scale * gap / math.Hypot(ux, uy))
		for _, frac := range []float64{.5, .375, .625} {
			mid := snap(span * frac)
			half := snap(gap * math.Sqrt2 / math.Hypot(ux, uy))
			point := func(t float64) bridgePoint { return bridgePoint{s.X1 + t*ux - shift*uy, s.Y1 + t*uy + shift*ux} }
			p, q := point(mid-half), point(mid+half)
			vias := append(n.Vias[:len(n.Vias):len(n.Vias)], p, q)
			for _, first := range []bool{false, true} {
				if join(vias, bridgeLegs(s.Layer, start, p, first), bridgeLegs(1-s.Layer, p, q, false), bridgeLegs(s.Layer, q, end, first)) {
					return true
				}
			}
		}
	}
	return false
}

// Virtual removal identifies a segment that cuts a pour. Never return a
// removal or a partial repair. Validate replacements against all original rules.
func bridgeRepair(b *board.Board, plans []route.PlanNet, r route.Rules, lim check.Limits, until time.Time, log func(string, ...any)) []route.PlanNet {
	if !b.DualLayer || lim.Plane == nil || r.Grid <= 0 || !time.Now().Before(until) {
		return nil
	}
	sig := lim
	sig.Plane = nil
	if len(check.Plan(b, plans, sig)) != 0 {
		return nil
	}
	count := plane.DetachmentCounter(b, *lim.Plane)
	best := count(plans)
	q := append([]route.PlanNet{}, plans...)
	for i, n := range q {
		for j, s := range n.Lines {
			if !time.Now().Before(until) {
				return nil
			}
			if j == 0 || j+1 == len(n.Lines) || math.Hypot(s.X2-s.X1, s.Y2-s.Y1) < r.ViaD {
				continue
			}
			q[i].Lines = append(n.Lines[:j:j], n.Lines[j+1:]...)
			score := count(q)
			q[i] = n
			if score >= best {
				continue
			}
			log("plane bridge trial %s segment %d\n", n.Net, j)
			if bridgeVariants(n, j, r, func(m route.PlanNet) bool {
				if !time.Now().Before(until) {
					return true
				}
				q[i] = m
				if bridgeClear(b, m, r) && len(check.Plan(b, q, sig)) == 0 {
					if k := count(q); k < best {
						log("plane bridge %s: %d -> %d detached\n", n.Net, best, k)
						best = k
						return true
					}
				}
				q[i] = n
				return false
			}) {
				break
			}
		}
		if best == 0 && len(check.Plan(b, q, lim)) == 0 {
			return q
		}
	}
	return nil
}

// If two different allowlisted routes each open the same blocked request,
// negotiate the three together before expanding to the whole neighbourhood.
func probeAlternatives(full *board.Board, requests []NetSpec, near []string, opt Options, costs [route.NL]float64, limits check.Limits, until time.Time, log func(string, ...any)) Result {
	if opt.Rules.NoTrack&3 != 0 || !full.DualLayer || len(full.Planes) == 0 || len(near) < 2 || limits.Plane == nil || !time.Now().Before(until) {
		return Result{}
	}
	r := opt.Rules
	r.Width = requests[0].Width
	fine := r
	fine.Grid = min(r.Grid, r.Width/3)
	nx, ny := math.Ceil((full.MaxX-full.MinX)/fine.Grid)+1, math.Ceil((full.MaxY-full.MinY)/fine.Grid)+1
	if !(nx*ny <= 3000000) {
		return Result{}
	}
	blocked := screen(full, requests, r)
	for _, v := range blocked {
		if !v {
			return Result{}
		}
	}
	trial := alternativeGroup(full, requests, near, opt, r, until)
	if len(trial) == 0 || !time.Now().Before(until) {
		return Result{}
	}
	b := full.Clone()
	stripSpecs(b, trial)
	log("alternative blockers: %v on %.3g mil grid\n", names(trial), fine.Grid)
	p := route.Build(b, names(trial), nil, fine)
	if !time.Now().Before(until) {
		return Result{}
	}
	out, st := route.Solve(p, route.Options{Iters: 5, RipRounds: 1, Deadline: until})
	if st.Unrouted != 0 {
		return Result{}
	}
	q := route.ToPlan(p, out)
	vs := check.Plan(b, q, limits)
	if len(vs) > 0 && onlyPlane(vs) {
		next, k := planeStep(b, q, r, costs, limits, until, log, len(vs))
		if next != nil {
			q = next
			log("alternative blockers: %d -> %d detached\n", len(vs), k)
		}
		if k > 0 {
			q = bridgeRepair(b, q, r, limits, until, log)
		}
	}
	if len(q) == len(trial) {
		if onlyPlane(vs) {
			q = trimPairs(b, q, r, limits, until, log)
		}
		return checkedPlans(b, requests, q, st, limits)
	}
	return Result{}
}

// Prefer a short request, then try the longer existing route first.
// Break length ties by board order rather than request or map iteration.
func alternativeGroup(full *board.Board, requests []NetSpec, near []string, opt Options, r route.Rules, until time.Time) []NetSpec {
	length := map[string]float64{}
	order := map[string]int{}
	for i, s := range full.Segs {
		if _, ok := order[s.Net]; !ok {
			order[s.Net] = i
		}
		length[s.Net] += math.Hypot(s.X2-s.X1, s.Y2-s.Y1)
	}
	names := append([]string{}, near...)
	sort.SliceStable(names, func(i, j int) bool {
		a, b := names[i], names[j]
		if length[a] != length[b] {
			return length[a] > length[b]
		}
		return order[a] < order[b]
	})
	unlocked := map[string][]NetSpec{}
	for _, name := range names[:min(len(names), 16)] {
		if !time.Now().Before(until) {
			return nil
		}
		if len(full.PadsOf(name)) != 2 {
			continue
		}
		extra := movableSpec(full, name, opt)
		for _, target := range unlocks(full, requests, extra, r) {
			unlocked[target.Net] = append(unlocked[target.Net], extra)
		}
	}
	targets := map[string]NetSpec{}
	for _, n := range requests {
		targets[n.Net] = n
	}
	var best []NetSpec
	span := math.Inf(1)
	for _, pad := range full.Pads {
		options := unlocked[pad.Net]
		if len(options) < 2 {
			continue
		}
		delete(unlocked, pad.Net)
		pads := full.PadsOf(pad.Net)
		d := math.Hypot(pads[0].X-pads[1].X, pads[0].Y-pads[1].Y)
		if d < span {
			span = d
			best = []NetSpec{targets[pad.Net], options[0], options[1]}
		}
	}
	return best
}

// A splice bypasses the grid. Check the router's pad and block exclusions
// and the whole segment at concave edges, not just its two anchors.
func bridgeClear(b *board.Board, n route.PlanNet, r route.Rules) bool {
	for _, v := range n.Vias {
		p := geom.Pt{X: v[0], Y: v[1]}
		for _, pad := range b.Pads {
			if pad.PointDistance(p) < r.PadVia {
				return false
			}
		}
		for _, bl := range b.Blocks {
			if bl.Layers&3 != 0 && bl.Net != n.Net && geom.PtRect(p, bl.Rect) < r.ViaD/2+blockGap(bl, r) {
				return false
			}
		}
	}
	for _, s := range n.Lines {
		a, c := geom.Pt{X: s.X1, Y: s.Y1}, geom.Pt{X: s.X2, Y: s.Y2}
		for i, p := range b.Outline {
			if geom.SegSeg(a, c, p, b.Outline[(i+1)%len(b.Outline)]) < n.Width/2+r.Edge-1e-6 {
				return false
			}
		}
		for _, bl := range b.Blocks {
			if bl.Layers>>s.Layer&1 != 0 && bl.Net != n.Net && geom.SegRect(a, c, bl.Rect) < n.Width/2+blockGap(bl, r) {
				return false
			}
		}
	}
	return true
}

func blockGap(bl board.Block, r route.Rules) float64 {
	if bl.Kind == "keepout" {
		return 1.5
	}
	return r.Clr
}
