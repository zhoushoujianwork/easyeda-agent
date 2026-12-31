package negotiated

import (
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/check"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/plane"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

// 只在原网格的副本上封住一条短截线。两网各自可达、封住后均不可达，
// 且截线上任意两格都放不下两条线时，优先试移相邻过孔所属的旧网。
// 这是选择试算范围的启发式，不用来判定无解。
func sharedChannel(b *board.Board, p *route.Problem, allowed map[string]bool, until time.Time) string {
	if len(p.Nets) < 2 || len(p.Nets[0].Pads) != 2 || len(p.Nets[1].Pads) != 2 || !time.Now().Before(until) {
		return ""
	}
	q := *p
	q.Nets = p.Nets[:2]
	if blocked := route.BlockedPairs(&q); blocked[0] || blocked[1] {
		return ""
	}
	g := p.Rules.Grid
	pitch := p.Rules.Width + p.Rules.ClrTT
	// Bound repeated floods independently of the number of vias.
	budget := 12
	var scratch []int16
	for _, v := range b.Vias {
		if !allowed[v.Net] {
			continue
		}
		c := p.Cell(v.X, v.Y)
		if c < 0 || int(c) >= p.NX*p.NY {
			continue
		}
		for l := 0; l < 2; l++ {
			for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				if budget == 0 || !time.Now().Before(until) {
					return ""
				}
				i, j := int(c)%p.NX, int(c)/p.NX
				var cut []int
				for k := 1; float64(k)*g <= v.D/2+p.Rules.Width/2+p.Rules.Clr+pitch+g; k++ {
					i += d[0]
					j += d[1]
					if i < 0 || i >= p.NX || j < 0 || j >= p.NY {
						break
					}
					idx := j*p.NX + i
					if p.St[l][idx] != 0 {
						if len(cut) > 0 {
							break
						}
						continue
					}
					cut = append(cut, idx)
				}
				if len(cut) == 0 || float64(len(cut)-1)*g >= pitch-1e-6 {
					continue
				}
				scratch = append(scratch[:0], p.St[l]...)
				q.St[l] = scratch
				for _, k := range cut {
					q.St[l][k] = -1
				}
				budget--
				blocked := route.BlockedPairs(&q)
				q.St[l] = p.St[l]
				if blocked[0] && blocked[1] {
					return v.Net
				}
			}
		}
	}
	return ""
}

func probeChannel(full, b *board.Board, requests, trial []NetSpec, near []string, opt Options, costs [route.NL]float64, limits check.Limits, deadline time.Time, log func(string, ...any)) Result {
	rules := opt.Rules
	rules.Width = trial[0].Width
	allowed := map[string]bool{}
	for _, n := range near {
		allowed[n] = true
	}
	for _, s := range trial {
		delete(allowed, s.Net)
	}
	if len(allowed) == 0 || !time.Now().Before(deadline) {
		return Result{}
	}
	p := route.Build(b, names(trial), nil, rules)
	name := sharedChannel(b, p, allowed, deadline)
	if name == "" || !time.Now().Before(deadline) || len(full.PadsOf(name)) != 2 {
		return Result{}
	}
	extra := movableSpec(full, name, opt)
	if extra.Width != rules.Width {
		return Result{}
	}
	work := b.Clone()
	stripSpecs(work, []NetSpec{extra})
	nets := append(names(trial), name)
	grid := route.Build(work, nets, nil, rules)
	for _, bad := range route.BlockedPairs(grid) {
		if bad {
			return Result{}
		}
	}
	if !time.Now().Before(deadline) {
		return Result{}
	}
	log("shared channel %s + %s: try %s with %s\n", nets[0], nets[1], name, nets[2])
	out, st := route.Solve(grid, route.Options{Iters: 14, RipRounds: 2, Deadline: deadline, LayerCost: costs})
	res := checkedLocal(work, requests, grid, out, st, limits)
	if len(res.Violations) > 0 {
		if q := retryPlane(work, route.ToPlan(grid, out), rules, costs, limits, deadline, log); q != nil {
			return checkedPlans(work, requests, q, st, limits)
		}
	}
	return res
}

// retryPlane reroutes one signal at a time. Only a fully checked replacement
// can supersede the original search, including when the detour adds vias.
func retryPlane(b *board.Board, plans []route.PlanNet, rules route.Rules, costs [route.NL]float64, limits check.Limits, deadline time.Time, log func(string, ...any)) []route.PlanNet {
	if limits.Plane == nil || len(b.Planes) == 0 || len(plans) == 0 || len(plans) > 4 || !time.Now().Before(deadline) {
		return nil
	}
	for _, n := range plans {
		if n.Failed || n.Join {
			return nil
		}
	}
	// Keep improvements private until the complete plan passes. Rebuild
	// each frozen board from the latest candidate, never from search hints.
	initial := check.Plan(b, plans, limits)
	remaining := len(initial)
	if !onlyPlane(initial) {
		// Preserve the original single-pass retry for a mixed failure.
		remaining = 0
	}
	for pass := 0; pass < len(plans); pass++ {
		next, count := planeStep(b, plans, rules, costs, limits, deadline, log, remaining)
		if next == nil {
			return nil
		}
		if count == 0 {
			return next
		}
		log("plane retry retained: %d -> %d detached, still invalid\n", remaining, count)
		plans, remaining = next, count
	}
	return nil
}

func planeStep(b *board.Board, plans []route.PlanNet, rules route.Rules, costs [route.NL]float64, limits check.Limits, deadline time.Time, log func(string, ...any), best int) ([]route.PlanNet, int) {
	var candidate []route.PlanNet
	for i, n := range plans {
		if !time.Now().Before(deadline) {
			break
		}
		fixed := b.Clone()
		for j, m := range plans {
			if i == j {
				continue
			}
			for _, s := range m.Lines {
				fixed.Segs = append(fixed.Segs, board.Seg{Net: m.Net, Layer: s.Layer, W: m.Width, X1: s.X1, Y1: s.Y1, X2: s.X2, Y2: s.Y2})
			}
			for _, v := range m.Vias {
				fixed.Vias = append(fixed.Vias, board.Via{Net: m.Net, X: v[0], Y: v[1], D: rules.ViaD})
			}
		}
		rules.Width = n.Width
		guides := plane.Channels(fixed, n, rules, *limits.Plane)
		if len(guides) == 0 {
			continue
		}
		// A local crossing may be impossible. Also try a soft preference
		// for the opposite side without placing any artificial obstacle.
		for k := 0; k <= len(guides); k++ {
			if !time.Now().Before(deadline) {
				return candidate, best
			}
			trialCosts := costs
			if k < len(guides) {
				guide := guides[k]
				log("plane channel %s L%d: retry %s across (%.2f,%.2f)-(%.2f,%.2f) mil\n", guide.Net, guide.Layer, n.Net, guide.X1, guide.Y1, guide.X2, guide.Y2)
				fixed.Segs = append(fixed.Segs, guide)
			} else {
				if !b.DualLayer || guides[0].Layer < 0 || guides[0].Layer > 1 {
					break
				}
				layer := guides[0].Layer
				trialCosts[1-layer], trialCosts[layer] = 1, 3
				if trialCosts == costs {
					break
				}
				log("plane retry %s: prefer L%d\n", n.Net, 1-layer)
			}
			grid := route.Build(fixed, []string{n.Net}, nil, rules)
			if k < len(guides) {
				fixed.Segs = fixed.Segs[:len(fixed.Segs)-1]
			}
			if len(grid.Unreachable) > 0 || route.BlockedPairs(grid)[0] || !time.Now().Before(deadline) {
				continue
			}
			out, st := route.Solve(grid, route.Options{Iters: 1, LayerCost: trialCosts, Deadline: deadline})
			if st.Unrouted != 0 {
				continue
			}
			q := append([]route.PlanNet(nil), plans...)
			q[i] = route.ToPlan(grid, out)[0]
			vs := check.Plan(b, q, limits)
			if len(vs) == 0 {
				log("plane channel restored by %s\n", n.Net)
				return q, 0
			}
			if len(vs) < best && onlyPlane(vs) {
				candidate, best = q, len(vs)
			}
		}
	}
	return candidate, best
}

func onlyPlane(vs []check.Violation) bool {
	for _, v := range vs {
		if v.Kind != "plane" {
			return false
		}
	}
	return true
}
