package negotiated

import (
	"sort"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/check"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

// Freeze only successfully replaced copper. An unresolved request may still
// have old copper and must remain an obstacle until that net is actually tried.
func frozenCandidate(full *board.Board, plans []route.PlanNet, viaD float64) *board.Board {
	b := full.Clone()
	strip := map[string]bool{}
	for _, n := range plans {
		if !n.Failed {
			strip[n.Net] = true
		}
	}
	b.Strip(strip)
	for _, n := range plans {
		if n.Failed {
			continue
		}
		for _, s := range n.Lines {
			b.Segs = append(b.Segs, board.Seg{Net: n.Net, Layer: s.Layer, W: n.Width, X1: s.X1, Y1: s.Y1, X2: s.X2, Y2: s.Y2})
		}
		for _, v := range n.Vias {
			b.Vias = append(b.Vias, board.Via{Net: n.Net, X: v[0], Y: v[1], D: viaD})
		}
	}
	return b
}

// Each group was checked against its own frozen snapshot. Check the union
// against the original stripped board as well, including every plane.
func combineGroups(full *board.Board, base, extra Result, lim check.Limits) Result {
	q := append([]route.PlanNet{}, base.Plans...)
	index := map[string]int{}
	for i, n := range q {
		index[n.Net] = i
	}
	for _, n := range extra.Plans {
		if n.Failed {
			continue
		}
		if i, exists := index[n.Net]; exists {
			if !q[i].Failed {
				return base
			}
			q[i] = n
		} else {
			index[n.Net] = len(q)
			q = append(q, n)
		}
	}
	moved := append(append([]string{}, base.Moved...), extra.Moved...)
	gained, lost := changes(q, moved)
	if len(gained) <= len(base.Gained) || len(lost) > 0 {
		return base
	}
	b := full.Clone()
	strip := map[string]bool{}
	var failed []string
	for _, n := range q {
		if n.Failed {
			failed = append(failed, n.Net)
		} else {
			strip[n.Net] = true
		}
	}
	b.Strip(strip)
	if len(check.Plan(b, q, lim)) != 0 {
		return base
	}
	sort.Strings(failed)
	return Result{Gained: gained, Plans: q, Moved: moved, Failed: failed}
}

func extendGroup(full *board.Board, specs []NetSpec, base Result, opt Options, costs [route.NL]float64, lim check.Limits, until time.Time, log func(string, ...any)) Result {
	for len(base.Failed) > 0 && time.Now().Before(until) {
		fixed := frozenCandidate(full, base.Plans, opt.Rules.ViaD)
		allowed := map[string]bool{}
		for _, n := range opt.Movable {
			allowed[n] = true
		}
		for _, n := range base.Moved {
			delete(allowed, n)
		}
		var remaining []NetSpec
		for i, s := range specs {
			if base.Plans[i].Failed {
				remaining = append(remaining, s)
			}
		}
		log("freeze %v and retry %d requests\n", base.Gained, len(remaining))
		r := opt.Rules
		r.Width = specs[0].Width
		var next Result
		// A net blocked even with all remaining requests removed cannot
		// be routed by itself while the others stay fixed.
		blocked := screen(fixed, remaining, r)
		for i, s := range remaining {
			if blocked[i] {
				continue
			}
			if !time.Now().Before(until) {
				return base
			}
			b := fixed.Clone()
			stripSpecs(b, []NetSpec{s})
			p := route.Build(b, []string{s.Net}, nil, r)
			if route.BlockedPairs(p)[0] {
				continue
			}
			out, st := route.Solve(p, route.Options{Iters: 1, RipRounds: 1, Deadline: until, LayerCost: costs})
			next = checkedLocal(b, remaining, p, out, st, lim)
			if len(next.Gained) > 0 {
				break
			}
		}
		if len(next.Gained) == 0 {
			next = probeAlternatives(fixed, remaining, nearby(fixed, base.Failed, allowed, 60), opt, costs, lim, until, log)
		}
		if len(next.Gained) == 0 {
			break
		}
		merged := combineGroups(full, base, next, lim)
		if len(merged.Gained) <= len(base.Gained) {
			break
		}
		log("retained %v with %v\n", base.Gained, next.Gained)
		base = merged
	}
	return base
}
