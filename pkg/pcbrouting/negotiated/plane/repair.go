package plane

import (
	"sort"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

// Layers is the bit mask of layer indices that carry a poured plane.
func Layers(b *board.Board) (m uint8) {
	for _, pl := range b.Planes {
		m |= 1 << pl.Layer
	}
	return
}

// pull strips, in place, a small set of planned nets whose removal leaves no plane
// terminal detached, and returns their names. It takes the net bordering the islands
// most until the planes are whole, then puts back every net the planes survive.
func pull(b *board.Board, plans []route.PlanNet, at map[string]int, o Options, onCut func(string, Report)) []string {
	// Cache at most two grids; extra pours are evaluated one at a time.
	var fixed []baseline
	for _, pl := range b.Planes[:min(2, len(b.Planes))] {
		fixed = append(fixed, prepare(b, pl, o))
	}
	evaluate := func() []Report {
		var reports []Report
		for _, base := range fixed {
			reports = append(reports, base.evaluate(plans))
		}
		for _, pl := range b.Planes[len(fixed):] {
			reports = append(reports, prepare(b, pl, o).evaluate(plans))
		}
		return reports
	}
	var pulled []string
	saved := map[string]route.PlanNet{}
	for {
		worst, n := "", 0
		for _, rep := range evaluate() {
			if w := rep.Worst(); w != "" && rep.Culprits[w] > n {
				worst, n = w, rep.Culprits[w]
			}
		}
		if worst == "" {
			break
		}
		i := at[worst]
		saved[worst] = plans[i]
		plans[i].Lines, plans[i].Vias, plans[i].Failed = []route.Line{}, [][2]float64{}, true
		pulled = append(pulled, worst)
	}
	clean := func(restoring string) bool {
		ok := true
		for _, rep := range evaluate() {
			if len(rep.Detached) > 0 {
				if onCut == nil || restoring == "" {
					return false
				}
				onCut(restoring, rep)
				ok = false
			}
		}
		return ok
	}
	if len(pulled) == 0 || !clean("") {
		return pulled
	}
	var kept []string
	for k := len(pulled) - 1; k >= 0; k-- {
		n := pulled[k]
		gone := plans[at[n]]
		plans[at[n]] = saved[n]
		if !clean(n) {
			plans[at[n]] = gone
			kept = append(kept, n)
		}
	}
	return kept
}

// Culprits names a small set of planned nets that have to leave the plan for the
// planes to stay whole. The plan itself is not changed.
func Culprits(b *board.Board, plans []route.PlanNet, o Options) []string {
	plans = append([]route.PlanNet(nil), plans...)
	at := map[string]int{}
	for i, p := range plans {
		at[p.Net] = i
	}
	return pull(b, plans, at, o, nil)
}

// CulpritLayers 在逐网放回候选时记录新断开的铜皮层。不能恢复干净基线时保留全层限制。
func CulpritLayers(b *board.Board, plans []route.PlanNet, o Options, log func(string, ...any)) map[string]uint8 {
	plans = append([]route.PlanNet(nil), plans...)
	at := map[string]int{}
	for i, p := range plans {
		at[p.Net] = i
	}
	masks := map[string]uint8{}
	pulled := pull(b, plans, at, o, func(name string, rep Report) {
		masks[name] |= 1 << rep.Layer
		if log != nil {
			d := rep.Detached[0]
			log("plane cut %q L%d by %q: %d detached, first %q at (%g,%g) mil", rep.Net, rep.Layer, name, len(rep.Detached), d.Terminal, d.X, d.Y)
		}
	})
	for _, name := range pulled {
		if masks[name] == 0 {
			masks[name] = Layers(b)
		}
	}
	return masks
}

// Repair makes a plan safe for the board's power planes. While the plan detaches plane
// terminals it pulls the planned net bordering the islands most, then reroutes the pulled
// nets with tracks forbidden on the plane layers, the rest of the plan frozen as fixed
// copper. A net that still cuts a plane after that (its vias alone do) is left unrouted.
// It returns the new plan and the names of the nets it pulled.
func Repair(b *board.Board, plans []route.PlanNet, fans []route.Fanout, rules route.Rules, o Options, so route.Options) ([]route.PlanNet, []string) {
	mask := Layers(b)
	if mask == 0 {
		return plans, nil
	}
	plans = append([]route.PlanNet(nil), plans...)
	at := map[string]int{}
	for i, p := range plans {
		at[p.Net] = i
	}
	tried := map[string]bool{}
	var all []string
	for round := 0; round < 4; round++ {
		pulled := pull(b, plans, at, o, nil)
		if len(pulled) == 0 {
			break
		}
		all = append(all, pulled...)
		byWidth := map[float64][]string{}
		for _, n := range pulled {
			if !tried[n] {
				tried[n] = true
				byWidth[plans[at[n]].Width] = append(byWidth[plans[at[n]].Width], n)
			}
		}
		widths := make([]float64, 0, len(byWidth))
		for w := range byWidth {
			widths = append(widths, w)
		}
		sort.Float64s(widths)
		for _, w := range widths {
			if !so.Deadline.IsZero() && !time.Now().Before(so.Deadline) {
				break
			}
			nets := byWidth[w]
			fb := b.Clone()
			joins := map[string][]string{}
			for _, p := range plans {
				if p.Failed {
					continue
				}
				for _, l := range p.Lines {
					fb.Segs = append(fb.Segs, board.Seg{Layer: l.Layer, Net: p.Net, X1: l.X1, Y1: l.Y1, X2: l.X2, Y2: l.Y2, W: p.Width})
				}
				for _, v := range p.Vias {
					fb.Vias = append(fb.Vias, board.Via{Net: p.Net, X: v[0], Y: v[1], D: rules.ViaD})
				}
			}
			for _, n := range nets {
				if p := plans[at[n]]; p.Join {
					joins[n] = p.Pads
				}
			}
			r := rules
			r.Width, r.NoTrack = w, mask
			pr := route.BuildJoin(fb, nets, fans, r, joins)
			outs, _ := route.Solve(pr, so)
			for _, pn := range route.ToPlan(pr, outs) {
				if pn.Join && len(pn.Pads) == 0 {
					pn.Pads = plans[at[pn.Net]].Pads
				}
				plans[at[pn.Net]] = pn
			}
		}
	}
	return plans, all
}
