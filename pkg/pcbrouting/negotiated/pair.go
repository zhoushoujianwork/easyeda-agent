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
		return Result{Failed: []string{target.Net}}
	}
	outs, st := route.Solve(p, route.Options{Iters: 4, RipRounds: 2, Deadline: deadline, LayerCost: costs})
	plans := route.ToPlan(p, outs)
	if st.Unrouted != 0 {
		var failed []string
		for _, pn := range plans {
			if pn.Failed {
				failed = append(failed, pn.Net)
			}
		}
		_, lost := changes(plans, []string{extra.Net})
		return Result{Failed: failed, Lost: lost}
	}
	if vs := check.Plan(b, plans, limits); len(vs) > 0 {
		return Result{Violations: vs}
	}
	r := Result{Gained: []string{target.Net}, Moved: []string{extra.Net}}
	for _, s := range requests {
		if s.Net == target.Net {
			r.Plans = append(r.Plans, plans[0])
			continue
		}
		r.Failed = append(r.Failed, s.Net)
		r.Plans = append(r.Plans, route.PlanNet{Net: s.Net, Width: s.Width, Failed: true})
	}
	sort.Strings(r.Failed)
	r.Plans = append(r.Plans, plans[1])
	return r
}
