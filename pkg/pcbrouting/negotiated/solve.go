// Package negotiated coordinates offline congestion routing, rip-up and plane checks.
package negotiated

import (
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/check"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/plane"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

// NetSpec is one entry of the nets file: a bare name, or an object with a routing level
// (lower routes first and is frozen for later levels) and a track width.
type NetSpec struct {
	Net   string  `json:"net"`
	Level int     `json:"level"`
	Width float64 `json:"width"`
	// Join routes only Pads, to the net's copper already on the board (the net is not stripped).
	Join bool     `json:"join"`
	Pads []string `json:"pads"`
}

func stripSpecs(b *board.Board, specs []NetSpec) {
	strip := map[string]bool{}
	for _, n := range specs {
		if !n.Join {
			strip[n.Net] = true
		}
	}
	b.Strip(strip)
}

// nearby picks, from the movable nets, those with copper inside the pad bounding box
// (grown by margin) of a net that could not be routed.
func nearby(full *board.Board, failed []string, movable map[string]bool, margin float64) []string {
	hit := map[string]bool{}
	for _, f := range failed {
		pads := full.PadsOf(f)
		if len(pads) == 0 {
			continue
		}
		bx := geom.Rect{X0: math.Inf(1), Y0: math.Inf(1), X1: math.Inf(-1), Y1: math.Inf(-1)}
		for _, p := range pads {
			bx.X0, bx.Y0 = math.Min(bx.X0, p.Rect.X0-margin), math.Min(bx.Y0, p.Rect.Y0-margin)
			bx.X1, bx.Y1 = math.Max(bx.X1, p.Rect.X1+margin), math.Max(bx.Y1, p.Rect.Y1+margin)
		}
		for _, sg := range full.Segs {
			if movable[sg.Net] && geom.SegRect(geom.Pt{X: sg.X1, Y: sg.Y1}, geom.Pt{X: sg.X2, Y: sg.Y2}, bx) <= 0 {
				hit[sg.Net] = true
			}
		}
		for _, v := range full.Vias {
			if movable[v.Net] && geom.PtRect(geom.Pt{X: v.X, Y: v.Y}, bx) <= 0 {
				hit[v.Net] = true
			}
		}
	}
	out := make([]string, 0, len(hit))
	for n := range hit {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func names(specs []NetSpec) []string {
	out := make([]string, len(specs))
	for i, s := range specs {
		out[i] = s.Net
	}
	return out
}

// Options contains the measured constraints and optional movable-net allowlist.
// Budget bounds negotiation. Legalisation and plane checks can run longer.
type Options struct {
	Rules   route.Rules
	Classes *board.RuleSet
	Movable []string
	Fans    []route.Fanout
	Seeds   int
	Budget  time.Duration
	Log     func(string, ...any)
}

type Result struct {
	viaConflict                 bool
	Plans                       []route.PlanNet
	Moved, Gained, Lost, Failed []string
	Violations                  []check.Violation
	TimedOut                    bool
	RejectedLosses              []string // existing nets that a discarded trial failed to restore
}

// Solve works on clones. A partial result is diagnostic only, never a replacement plan.
func Solve(full *board.Board, requested []NetSpec, opt Options) (Result, error) {
	if full == nil || len(requested) == 0 || opt.Rules.Grid <= 0 || opt.Rules.Width <= 0 || opt.Seeds < 1 || opt.Seeds > 8 || opt.Budget <= 0 {
		return Result{}, fmt.Errorf("invalid board, nets, rules or search budget")
	}
	// Bound the direction-state arrays before allocating a grid per seed.
	nx := math.Ceil((full.MaxX-full.MinX)/opt.Rules.Grid) + 1
	ny := math.Ceil((full.MaxY-full.MinY)/opt.Rules.Grid) + 1
	if !(nx >= 2 && ny >= 2 && nx*ny*float64(opt.Seeds) <= 3000000) || len(requested)+len(opt.Movable) > 32767 {
		return Result{}, fmt.Errorf("invalid or excessive grid size; reduce parallel seeds")
	}
	for _, pad := range full.Pads {
		if pad.X < full.MinX || pad.X > full.MaxX || pad.Y < full.MinY || pad.Y > full.MaxY {
			return Result{}, fmt.Errorf("pad outside board bounds: %s", pad.Key)
		}
	}
	specs := append([]NetSpec(nil), requested...)
	seen := map[string]bool{}
	for _, n := range append(names(specs), opt.Movable...) {
		if n == "" || seen[n] || len(full.PadsOf(n)) < 2 {
			return Result{}, fmt.Errorf("empty, repeated or missing two pads: %q", n)
		}
		seen[n] = true
	}
	for i := range specs {
		if specs[i].Width == 0 {
			specs[i].Width = math.Max(opt.Rules.Width, opt.Classes.WidthFor(specs[i].Net))
		}
		if specs[i].Width <= 0 {
			return Result{}, fmt.Errorf("invalid width")
		}
	}
	fans := opt.Fans
	po := plane.DefaultOptions()
	if len(full.Planes) != 0 {
		po = po.WithOriginalCopper(full)
	}
	po.ViaD = opt.Rules.ViaD
	if opt.Classes != nil && opt.Classes.PourClearance > 0 {
		po.Clr = opt.Classes.PourClearance
	}
	var mu sync.Mutex
	log := func(f string, args ...any) {
		if opt.Log != nil {
			mu.Lock()
			defer mu.Unlock()
			opt.Log(f, args...)
		}
	}
	planes := plane.Layers(full)
	layerCost := [route.NL]float64{1, 1, 1.5}
	for l := 0; l < route.NL; l++ {
		if planes>>l&1 == 1 {
			layerCost[l] = 3
		}
	}
	start := time.Now()
	final := start.Add(opt.Budget)
	timedOut := false
	limits := check.Limits{Clr: opt.Rules.Clr, ClrTT: opt.Rules.ClrTT, Edge: opt.Rules.Edge, ViaD: opt.Rules.ViaD, Plane: &po, MinWidth: opt.Classes.WidthFor}
	// attempt routes specs on b (already stripped of them) until deadline
	attempt := func(b *board.Board, specs []NetSpec, deadline time.Time) []route.PlanNet {
		pristine := b.Clone()
		// a stage is one level and one track width; within a level wider tracks go first
		type stage struct {
			level int
			width float64
		}
		levels := map[stage][]NetSpec{}
		var order []stage
		for _, s := range specs {
			k := stage{s.Level, s.Width}
			if _, ok := levels[k]; !ok {
				order = append(order, k)
			}
			levels[k] = append(levels[k], s)
		}
		sort.Slice(order, func(i, j int) bool {
			if order[i].level != order[j].level {
				return order[i].level < order[j].level
			}
			return order[i].width > order[j].width
		})

		var all []route.PlanNet
		done := 0
		for li, lv := range order {
			group := levels[lv]
			rules := opt.Rules
			rules.Width = lv.width
			// split the remaining time between the remaining levels by net count
			left := len(specs) - done
			share := time.Until(deadline) * time.Duration(len(group)) / time.Duration(max(left, 1))
			stageEnd := time.Now().Add(max(share, 0))
			if li == len(order)-1 {
				stageEnd = deadline
			}
			nn := names(group)
			joins := map[string][]string{}
			for _, s := range group {
				if s.Join {
					joins[s.Net] = s.Pads
				}
			}
			p := route.BuildJoin(b, nn, fans, rules, joins)
			var blocked []bool
			if len(fans) == 0 && len(joins) == 0 {
				blocked = route.BlockedPairs(p)
				count := 0
				for _, v := range blocked {
					if v {
						count++
					}
				}
				if full.DualLayer && len(nn)-count >= 2 && time.Now().Before(stageEnd) {
					escapeBlocked(p, "keep partial search", log)
				}
				if count > 0 && count < len(nn) {
					log("skip %d blocked pairs in mixed group\n", count)
				}
				if count == len(nn) {
					log("fixed copper blocks all %d pairs on this grid\n", count)
					for _, n := range nn {
						all = append(all, route.PlanNet{Net: n, Width: rules.Width, Failed: true})
					}
					done += len(group)
					continue
				}
			}
			log("level %d: %d nets, width %.1f, grid %dx%d, budget %s\n", lv.level, len(nn), rules.Width, p.NX, p.NY, time.Until(stageEnd).Round(time.Second))
			if len(p.Unreachable) > 0 {
				log("  pads with no legal entry cell: %v\n", p.Unreachable)
			}
			type res struct {
				outs []route.NetOut
				cut  []route.PlanNet
				st   route.Stats
			}
			results := make([]res, opt.Seeds)
			var wg sync.WaitGroup
			for i := 0; i < opt.Seeds; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					o := route.Options{Blocked: blocked, Iters: 35, RipRounds: 60, Seed: int64(i), Margin: 0, Deadline: stageEnd, LayerCost: layerCost}
					var cut []route.PlanNet
					if planes != 0 { // nets that cut a plane lose the plane layers while the rest can still make room
						o.BanLayers = planes
						o.AuditLayers = func(outs []route.NetOut) map[string]uint8 {
							plans := route.ToPlan(p, outs)
							masks := plane.CulpritLayers(b, plans, po, o.Log)
							// Keep the first complete signal solution for a local plane retry.
							if len(masks) > 0 && cut == nil && len(plans) <= 4 && len(fans) == 0 && len(joins) == 0 {
								complete := true
								for _, pn := range plans {
									if pn.Failed {
										complete = false
										break
									}
								}
								if complete {
									cut = plans
								}
							}
							return masks
						}
					}
					if opt.Log != nil {
						o.Log = func(f string, a ...any) {
							log("  [%s seed %d] "+f+"\n", append([]any{time.Since(start).Round(time.Second), i}, a...)...)
						}
					}
					outs, st := route.Solve(p, o)
					results[i] = res{outs: outs, st: st, cut: cut}
				}(i)
			}
			wg.Wait()
			best := 0
			for i, r := range results {
				if r.st.Unrouted < results[best].st.Unrouted {
					best = i
				}
			}
			timedOut = timedOut || results[best].st.TimedOut
			plans := route.ToPlan(p, results[best].outs)
			if results[best].st.Unrouted > 0 {
				if q := retryPlane(b, results[best].cut, rules, layerCost, limits, stageEnd, log); q != nil {
					plans = q
					results[best].st.Unrouted = 0
				}
			}
			for _, pn := range plans { // freeze this level for the next ones
				if pn.Failed {
					continue
				}
				for _, l := range pn.Lines {
					b.Segs = append(b.Segs, board.Seg{Layer: l.Layer, Net: pn.Net, X1: l.X1, Y1: l.Y1, X2: l.X2, Y2: l.Y2, W: pn.Width})
				}
				for _, v := range pn.Vias {
					b.Vias = append(b.Vias, board.Via{Net: pn.Net, X: v[0], Y: v[1], D: rules.ViaD})
				}
			}
			all = append(all, plans...)
			done += len(group)
			log("level %d done: unrouted %d of %d (seed %d)\n", lv.level, results[best].st.Unrouted, len(nn), best)
		}
		hasCopper := false
		for _, pn := range all {
			if !pn.Failed {
				hasCopper = true
				break
			}
		}
		if planes != 0 && hasCopper {
			var pulled []string
			all, pulled = plane.Repair(pristine, all, fans, opt.Rules, po, route.Options{Iters: 35, RipRounds: 60, Margin: 0, Deadline: deadline, LayerCost: layerCost})
			if len(pulled) > 0 {
				sort.Strings(pulled)
				log("plane repair: %d net(s) cut a power plane and were rerouted off it: %v\n", len(pulled), pulled)
			}
		}
		return all
	}
	movable := map[string]bool{}
	for _, n := range opt.Movable {
		movable[n] = true
	}

	var best Result
	rejected := map[string]bool{}
	// Every attempt starts from the original board. Never let a failed
	// expansion replace a checked result from a smaller neighbourhood.
	evaluate := func(trial []NetSpec, moved []string, deadline time.Time) []string {
		// Every expansion appends its movable nets after the requests.
		// Re-freeze unrepairable copper and rebuild: restoring it may
		// disconnect another pair that looked reachable on the open grid.
		if len(fans) == 0 && len(moved) > 0 && uniformStage(trial) {
			for {
				blocked := screen(full, trial, opt.Rules)
				kept := append([]NetSpec(nil), trial[:len(requested)]...)
				for i, n := range trial[len(requested):] {
					if blocked[len(requested)+i] {
						log("retain fixed copper: %s cannot be rebuilt on this grid\n", n.Net)
						rejected[n.Net] = true
					} else {
						kept = append(kept, n)
					}
				}
				if len(kept) == len(trial) {
					break
				}
				trial = kept
				moved = names(trial[len(requested):])
				if len(moved) == 0 || !time.Now().Before(deadline) {
					return best.Failed
				}
			}
		}
		working := full.Clone()
		stripSpecs(working, trial)
		plans := attempt(working, trial, deadline)
		gains, losses := changes(plans, moved)
		var failed []string
		for _, p := range plans {
			if p.Failed {
				failed = append(failed, p.Net)
			}
		}
		sort.Strings(failed)
		if len(losses) > 0 {
			log("reject: existing routes lost %v; keep previous candidate\n", losses)
			for _, n := range losses {
				rejected[n] = true
			}
			return failed
		}
		if best.Plans != nil && len(best.Violations) == 0 && len(gains) <= len(best.Gained) {
			return failed
		}
		pristine := full.Clone()
		stripSpecs(pristine, trial)
		r := Result{Plans: plans, Moved: append([]string(nil), moved...), Gained: gains, Failed: failed}
		if len(gains) > 0 || len(moved) > 0 {
			r.Violations = check.Plan(pristine, plans, limits)
		}
		if best.Plans == nil || len(r.Violations) == 0 {
			best = r
		}
		return failed
	}
	var moved []string
	const rounds = 3
	for round := 0; round < rounds; round++ {
		deadline := final
		if len(movable) > 0 && round < rounds-1 {
			deadline = time.Now().Add(time.Until(final) / 2)
		}
		failed := evaluate(specs, moved, deadline)
		if len(failed) == 0 || len(movable) == 0 || round == rounds-1 || !time.Now().Before(final) {
			break
		}
		add := nearby(full, failed, movable, 60*float64(round+1))
		// A detour can depend on copper outside the pad bounding box.
		// Probe only allowlisted signals, with nearby ones first.
		if round == 0 && len(best.Gained) == 0 && len(fans) == 0 && uniformStage(specs) && (len(specs) > 1 || len(movable) > 1 || len(add) == 0) {
			if candidate := probeAlternatives(full, specs, add, opt, layerCost, limits, time.Now().Add(time.Until(final)*4/5), log); len(candidate.Gained) > 0 {
				best = extendGroup(full, specs, candidate, opt, layerCost, limits, time.Now().Add(time.Until(final)/2), log)
				if len(best.Failed) == 0 {
					break
				}
			}
			stop := time.Now().Add(time.Until(final) / 3)
			for _, n := range blockerOrder(add, movable) {
				if len(best.Gained) > 0 || !time.Now().Before(stop) {
					break
				}
				extra := movableSpec(full, n, opt)
				unlocked := unlocks(full, specs, extra, opt.Rules)
				if len(unlocked) == 0 {
					continue
				}
				log("try %s with reachable requests %v\n", n, names(unlocked))
				if len(specs) == 1 && len(add) < 2 {
					evaluate(append(specs, extra), []string{n}, stop)
				} else {
					for i, target := range unlocked {
						remaining := time.Until(stop)
						if remaining <= 0 {
							break
						}
						until := time.Now().Add(remaining / time.Duration(len(unlocked)-i))
						candidate := probePair(full, specs, target, extra, opt.Rules, layerCost, limits, until, log)
						if candidate.viaConflict && len(add) > 1 {
							candidate = probeDetour(full, specs, target, extra, add, opt, layerCost, limits, until, log)
						}
						log("pair %s + %s: gained %v, failed %v, violations %d\n", target.Net, n, candidate.Gained, candidate.Failed, len(candidate.Violations))
						for _, lost := range candidate.RejectedLosses {
							rejected[lost] = true
						}
						for _, lost := range candidate.Lost {
							rejected[lost] = true
						}
						if len(candidate.Gained) > 0 && len(candidate.Violations) == 0 {
							best = candidate
							break
						}
					}
				}
				if len(best.Gained) > 0 {
					break
				}
			}
			if len(best.Failed) == 0 && len(best.Violations) == 0 || !time.Now().Before(final) {
				break
			}
		}
		if len(add) == 0 {
			break
		}
		log("%d net(s) do not fit; trial with %d nearby routes: %v\n", len(failed), len(add), add)
		for _, n := range add {
			delete(movable, n)
			specs = append(specs, movableSpec(full, n, opt))
		}
		moved = append(moved, add...)
	}
	for n := range rejected {
		best.RejectedLosses = append(best.RejectedLosses, n)
	}
	sort.Strings(best.RejectedLosses)
	sort.Strings(best.Moved)
	best.TimedOut = timedOut
	return best, nil
}

func movableSpec(full *board.Board, n string, opt Options) NetSpec {
	w := math.Inf(1)
	for _, sg := range full.Segs {
		if sg.Net == n {
			w = math.Min(w, sg.W)
		}
	}
	if math.IsInf(w, 1) {
		w = 0
	}
	return NetSpec{Net: n, Width: math.Max(w, math.Max(opt.Rules.Width, opt.Classes.WidthFor(n)))}
}

func uniformStage(specs []NetSpec) bool {
	for _, sp := range specs {
		if sp.Join || sp.Width != specs[0].Width || sp.Level != specs[0].Level {
			return false
		}
	}
	return true
}

func screen(full *board.Board, trial []NetSpec, rules route.Rules) []bool {
	b := full.Clone()
	stripSpecs(b, trial)
	rules.Width = trial[0].Width
	return route.BlockedPairs(route.Build(b, names(trial), nil, rules))
}

// changes separates requested routes from repairs to pre-existing movable nets.
// These are solver outcomes, not a native DRC verdict.
func changes(plans []route.PlanNet, moved []string) (gains, losses []string) {
	old := map[string]bool{}
	for _, n := range moved {
		old[n] = true
	}
	for _, p := range plans {
		if p.Failed && old[p.Net] {
			losses = append(losses, p.Net)
		}
		if !p.Failed && !old[p.Net] {
			gains = append(gains, p.Net)
		}
	}
	sort.Strings(gains)
	sort.Strings(losses)
	return
}
