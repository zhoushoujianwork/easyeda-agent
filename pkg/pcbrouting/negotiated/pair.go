package negotiated

import (
	"sort"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/check"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

func blockerOrder(near []string, allowed map[string]bool) []string {
	seen := map[string]bool{}
	for _, n := range near {
		seen[n] = true
	}
	var rest []string
	for n := range allowed {
		if !seen[n] {
			rest = append(rest, n)
		}
	}
	sort.Strings(rest)
	return append(append([]string(nil), near...), rest...)
}

func unlocks(full *board.Board, specs []NetSpec, extra NetSpec, rules route.Rules) []NetSpec {
	trial := append(specs, extra)
	if !uniformStage(trial) {
		return nil
	}
	blocked := screen(full, trial, rules)
	if blocked[len(specs)] {
		return nil
	}
	var targets []NetSpec
	for i, s := range specs {
		if !blocked[i] && len(full.PadsOf(s.Net)) == 2 {
			targets = append(targets, s)
		}
	}
	return targets
}

// probePair tests one request against one blocker. Other requests keep
// their original copper and must remain explicit failures in the result.
func probePair(full *board.Board, requests []NetSpec, target, extra NetSpec, rules route.Rules, costs [route.NL]float64, limits check.Limits, deadline time.Time, log func(string, ...any)) Result {
	b := full.Clone()
	pair := []NetSpec{target, extra}
	stripSpecs(b, pair)
	rules.Width = target.Width
	p := route.Build(b, names(pair), nil, rules)
	blocked := route.BlockedPairs(p)
	if blocked[1] {
		return Result{Failed: []string{extra.Net}, Lost: []string{extra.Net}}
	}
	if blocked[0] || !time.Now().Before(deadline) {
		return Result{Failed: []string{target.Net}}
	}
	if route.PairViaConflict(p) {
		log("skip %s + %s: required vias cannot meet %.2f mil centre spacing\n", target.Net, extra.Net, rules.ViaD+rules.Clr)
		return Result{Failed: []string{target.Net}, viaConflict: true}
	}
	if full.DualLayer && escapeBlocked(p, "try detour", log) {
		return Result{Failed: []string{target.Net}, viaConflict: true}
	}
	outs, st := route.Solve(p, route.Options{Iters: 4, RipRounds: 2, Deadline: deadline, LayerCost: costs})
	return checkedLocal(b, requests, p, outs, st, limits)
}

func checkedLocal(b *board.Board, requests []NetSpec, p *route.Problem, outs []route.NetOut, st route.Stats, limits check.Limits) Result {
	return checkedPlans(b, requests, route.ToPlan(p, outs), st, limits)
}

func checkedPlans(b *board.Board, requests []NetSpec, plans []route.PlanNet, st route.Stats, limits check.Limits) Result {
	moved := []string{}
	for _, pn := range plans[1:] {
		moved = append(moved, pn.Net)
	}

	if st.Unrouted != 0 {
		var failed []string
		for _, pn := range plans {
			if pn.Failed {
				failed = append(failed, pn.Net)
			}
		}
		_, lost := changes(plans, moved)
		return Result{Failed: failed, Lost: lost}
	}
	if vs := check.Plan(b, plans, limits); len(vs) > 0 {
		return Result{Violations: vs}
	}
	r := Result{Gained: []string{plans[0].Net}, Moved: moved}
	for _, s := range requests {
		if s.Net == plans[0].Net {
			r.Plans = append(r.Plans, plans[0])
			continue
		}
		r.Failed = append(r.Failed, s.Net)
		r.Plans = append(r.Plans, route.PlanNet{Net: s.Net, Width: s.Width, Failed: true})
	}
	sort.Strings(r.Failed)
	r.Plans = append(r.Plans, plans[1:]...)
	return r
}

// 先试拆名单中第二条可动旧线，共用窄口时再定向试拆一条。若无法释放足够的换层空间，回到普通邻域搜索。
func probeDetour(full *board.Board, requests []NetSpec, target, extra NetSpec, near []string, opt Options, costs [route.NL]float64, limits check.Limits, deadline time.Time, log func(string, ...any)) Result {
	if !full.DualLayer {
		return Result{}
	}
	rules := opt.Rules
	rules.Width = target.Width
	for _, name := range near {
		if !time.Now().Before(deadline) {
			break
		}
		if name == extra.Net || len(full.PadsOf(name)) != 2 {
			continue
		}
		trial := []NetSpec{target, extra, movableSpec(full, name, opt)}
		if !uniformStage(trial) {
			continue
		}
		b := full.Clone()
		stripSpecs(b, trial)
		p := route.Build(b, names(trial), nil, rules)
		for variant := 0; variant < 4 && time.Now().Before(deadline); variant++ {
			if variant > 0 {
				p = route.Build(b, names(trial), nil, rules)
			}
			sites, ok := route.ReservePairVias(p, variant)
			if !ok {
				break
			}
			blocked := route.BlockedPairs(p)
			if blocked[0] || blocked[1] || blocked[2] || !time.Now().Before(deadline) {
				continue
			}
			if variant == 0 && len(near) > 1 {
				extraResult := probeChannel(full, b, requests, trial, near, opt, costs, limits, time.Now().Add(time.Until(deadline)/3), log)
				if len(extraResult.Gained) > 0 {
					return extraResult
				}
			}
			local := probeSplice(full, b, requests, trial, p, variant, costs, limits, time.Now().Add(time.Until(deadline)/2), log)
			if len(local.Gained) > 0 || !time.Now().Before(deadline) {
				return local
			}
			if escapeBlocked(p, "try next reservation", log) {
				continue
			}
			route.GuideTracks(p, full.Segs, name)
			log("via reservation %v for %s + %s, detour %s\n", sites, target.Net, extra.Net, name)
			outs, st := route.Solve(p, route.Options{Iters: 4, RipRounds: 2, Deadline: deadline, LayerCost: costs})
			result := checkedLocal(b, requests, p, outs, st, limits)
			result.RejectedLosses = local.Lost
			return result
		}
	}
	return Result{Failed: []string{target.Net}}
}

func escapeBlocked(p *route.Problem, next string, log func(string, ...any)) bool {
	nets, cap, gated := route.ViaEscapeConflict(p)
	if len(nets) == 0 {
		return false
	}
	if gated {
		log("via access: %v need %d first vias, one opening blocks another; %s\n", nets, len(nets), next)
	} else {
		log("via capacity: %v need %d first vias, at most %d fit on this grid; %s\n", nets, len(nets), cap, next)
	}
	return true
}
