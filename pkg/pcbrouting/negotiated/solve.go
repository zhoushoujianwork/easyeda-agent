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
	Plans                       []route.PlanNet
	Moved, Gained, Lost, Failed []string
	Violations                  []check.Violation
	TimedOut                    bool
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
	b := full.Clone()
	stripSpecs(b, specs)
	fans := opt.Fans
	po := plane.DefaultOptions()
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
	planes := plane.Layers(b)
	layerCost := [route.NL]float64{1, 1, 1.5}
	for l := 0; l < route.NL; l++ {
		if planes>>l&1 == 1 {
			layerCost[l] = 3
		}
	}
	start := time.Now()
	final := start.Add(opt.Budget)
	timedOut := false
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
		end := deadline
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
			log("level %d: %d nets, width %.1f, grid %dx%d, budget %s\n", lv.level, len(nn), rules.Width, p.NX, p.NY, time.Until(stageEnd).Round(time.Second))
			if len(p.Unreachable) > 0 {
				log("  pads with no legal entry cell: %v\n", p.Unreachable)
			}
			type res struct {
				outs []route.NetOut
				st   route.Stats
			}
			results := make([]res, opt.Seeds)
			var wg sync.WaitGroup
			for i := 0; i < opt.Seeds; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					o := route.Options{Iters: 35, RipRounds: 60, Seed: int64(i), Margin: 0, Deadline: stageEnd, LayerCost: layerCost}
					if planes != 0 { // nets that cut a plane lose the plane layers while the rest can still make room
						o.BanLayers = planes
						o.Audit = func(outs []route.NetOut) []string {
							return plane.Culprits(b, route.ToPlan(p, outs), po)
						}
					}
					if opt.Log != nil {
						o.Log = func(f string, a ...any) {
							log("  [%s seed %d] "+f+"\n", append([]any{time.Since(start).Round(time.Second), i}, a...)...)
						}
					}
					outs, st := route.Solve(p, o)
					results[i] = res{outs, st}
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
		if planes != 0 {
			var pulled []string
			// the stages can overrun while they legalise; the repair still gets its full share
			if t := time.Now().Add(opt.Budget / 5); t.After(end) {
				end = t
			}
			all, pulled = plane.Repair(pristine, all, fans, opt.Rules, po, route.Options{Iters: 35, RipRounds: 60, Margin: 0, Deadline: end, LayerCost: layerCost})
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
	var all []route.PlanNet
	var moved []string
	const rounds = 3
	for round := 0; ; round++ {
		deadline := final
		if len(movable) > 0 && round < rounds-1 { // leave time for a wider attempt
			deadline = time.Now().Add(time.Until(final) / 2)
		}
		if round > 0 {
			b = full.Clone()
			stripSpecs(b, specs)
		}
		all = attempt(b, specs, deadline)
		var failed []string
		for _, pn := range all {
			if pn.Failed {
				failed = append(failed, pn.Net)
			}
		}
		if len(failed) == 0 || len(movable) == 0 || round == rounds-1 || !time.Now().Before(final) {
			break
		}
		add := nearby(full, failed, movable, 60*float64(round+1))
		if len(add) == 0 {
			break
		}
		log("%d net(s) do not fit; ripping up %d routed net(s) near them and trying again: %v\n", len(failed), len(add), add)
		for _, n := range add {
			delete(movable, n)
			// the rule minimum, or with -keep-width the narrowest width the net was drawn with
			w := math.Inf(1)
			for _, sg := range full.Segs {
				if sg.Net == n {
					w = math.Min(w, sg.W)
				}
			}
			if math.IsInf(w, 1) {
				w = 0
			}
			specs = append(specs, NetSpec{Net: n, Width: math.Max(w, math.Max(opt.Rules.Width, opt.Classes.WidthFor(n)))})
		}
		moved = append(moved, add...)
	}

	sort.Strings(moved)
	gains, losses := changes(all, moved)
	pristine := full.Clone()
	stripSpecs(pristine, specs)
	limits := check.Limits{Clr: opt.Rules.Clr, ClrTT: opt.Rules.ClrTT, Edge: opt.Rules.Edge, ViaD: opt.Rules.ViaD, Plane: &po, MinWidth: opt.Classes.WidthFor}
	result := Result{Plans: all, Moved: moved, Gained: gains, Lost: losses, TimedOut: timedOut, Violations: check.Plan(pristine, all, limits)}
	for _, n := range all {
		if n.Failed {
			result.Failed = append(result.Failed, n.Net)
		}
	}
	sort.Strings(result.Failed)
	return result, nil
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
