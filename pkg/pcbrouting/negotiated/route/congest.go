package route

import (
	"math"
	"sort"
	"sync"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
)

// BuildEscape rasterises only a window of the board and reduces every net that leaves the
// window to "its pads inside the window -> the window's border ring". Solving it tells how
// many nets can leave the area at the same time, which is what a dense part needs.
func BuildEscape(b *board.Board, nets []string, r Rules, win geom.Rect) *Problem {
	wb := b.Clone()
	wb.MinX, wb.MinY = math.Max(b.MinX, win.X0), math.Max(b.MinY, win.Y0)
	wb.MaxX, wb.MaxY = math.Min(b.MaxX, win.X1), math.Min(b.MaxY, win.Y1)
	p := Build(wb, nets, nil, r)
	inWin := func(x, y float64) bool { return x >= wb.MinX && x <= wb.MaxX && y >= wb.MinY && y <= wb.MaxY }
	var un []string
	for _, k := range p.Unreachable {
		for _, pd := range b.Pads {
			if pd.Key == k && inWin(pd.X, pd.Y) {
				un = append(un, k)
			}
		}
	}
	p.Unreachable = un
	const band = 2
	for i := range p.Nets {
		ni := &p.Nets[i]
		id := int16(i + 1)
		if len(ni.Pads) == 0 || len(ni.Pads) == len(b.PadsOf(ni.Name)) {
			continue // not here, or entirely local
		}
		ring := PadCells{Key: ni.Name + "@ring", Virtual: true, Rect: geom.Rect{X0: 1, Y0: 1}}
		for j := 0; j < p.NY; j++ {
			for x := 0; x < p.NX; x++ {
				if x >= band && x < p.NX-band && j >= band && j < p.NY-band {
					continue
				}
				idx := j*p.NX + x
				var m uint8
				for l := 0; l < NL; l++ {
					if o := p.St[l][idx]; o == 0 || o == id {
						m |= 1 << l
					}
				}
				if m != 0 {
					ring.Cells = append(ring.Cells, int32(idx))
					ring.Masks = append(ring.Masks, m)
				}
			}
		}
		if len(ring.Cells) > 0 {
			ni.Pads = append(ni.Pads, ring)
		}
	}
	return p
}

// EscapeReport says how many nets can leave the area around a dense component at the
// same time, and which small-component moves would let more of them out.
type EscapeReport struct {
	Comp         string
	Window       geom.Rect
	Demand       int      // nets that have to leave the window
	Escaped      int      // of those, how many got out together on the current layout
	Stuck        []string // nets that did not
	Moves        []Move
	EscapedAfter int
	StuckAfter   []string
	Culprits     []Culprit // what else holds the stuck nets back, by what-if removal
}

// Culprit is something the tool will not move itself: a large component or fixed copper.
// EscapedIfGone is the escape count with it taken out of the (already improved) layout.
type Culprit struct {
	Kind          string // component | fixed copper
	Name          string
	EscapedIfGone int
}

// CongestOptions tune the congestion analysis.
type CongestOptions struct {
	MinPads   int     // a component with at least this many pads on nets to route is analysed
	Ring      float64 // window = component pads' bounding box grown by this, mil
	MaxPads   int     // only components with at most this many pads may be moved
	MaxMoves  int     // moves suggested per component
	Neighbors int     // nearest movable components tried per step
	Workers   int
	Only      string // analyse just this component
	Log       func(format string, a ...any)
}

func (o *CongestOptions) defaults() {
	if o.MinPads == 0 {
		o.MinPads = 6
	}
	if o.Ring == 0 {
		o.Ring = 120
	}
	if o.MaxPads == 0 {
		o.MaxPads = 3
	}
	if o.MaxMoves == 0 {
		o.MaxMoves = 4
	}
	if o.Neighbors == 0 {
		o.Neighbors = 6
	}
	if o.Workers == 0 {
		o.Workers = 6
	}
	if o.Log == nil {
		o.Log = func(string, ...any) {}
	}
}

// escape solves the local escape problem and returns demand, escaped count and stuck nets.
func escape(b *board.Board, nets []string, r Rules, win geom.Rect) (int, int, []string) {
	p := BuildEscape(b, nets, r, win)
	outs, _ := Solve(p, Options{Iters: 25, RipRounds: 15})
	demand, esc := 0, 0
	var stuck []string
	for i, in := range p.Nets {
		leaves := false
		for _, pd := range in.Pads {
			leaves = leaves || pd.Virtual
		}
		if !leaves {
			continue
		}
		demand++
		if outs[i].Failed {
			stuck = append(stuck, in.Name)
		} else {
			esc++
		}
	}
	sort.Strings(stuck)
	return demand, esc, stuck
}

// detach removes the fixed copper hanging off a component's pads (stub and the via it ends in),
// because it has to be redone once the component moves.
func detach(b *board.Board, comp string) {
	type end struct {
		p   geom.Pt
		net string
	}
	var far []end
	var keep []board.Seg
	for _, s := range b.Segs {
		a, c := geom.Pt{X: s.X1, Y: s.Y1}, geom.Pt{X: s.X2, Y: s.Y2}
		hit := 0
		for _, pd := range b.Pads {
			if pd.Comp != comp || pd.Net != s.Net || pd.Layers>>s.Layer&1 == 0 {
				continue
			}
			if pd.PointDistance(a) == 0 {
				hit |= 1
			}
			if pd.PointDistance(c) == 0 {
				hit |= 2
			}
		}
		switch hit {
		case 0:
			keep = append(keep, s)
		case 1:
			far = append(far, end{c, s.Net})
		case 2:
			far = append(far, end{a, s.Net})
		}
	}
	b.Segs = keep
	var vk []board.Via
	for _, v := range b.Vias {
		drop := false
		for _, e := range far {
			if e.net == v.Net && math.Hypot(e.p.X-v.X, e.p.Y-v.Y) < 1 {
				drop = true
			}
		}
		if !drop {
			vk = append(vk, v)
		}
	}
	b.Vias = vk
}

// clearOfCopper: the component's pads keep clearance to foreign fixed copper.
func clearOfCopper(b *board.Board, comp string, r Rules) bool {
	for _, p := range b.Pads {
		if p.Comp != comp {
			continue
		}
		for _, s := range b.Segs {
			if s.Net == p.Net || p.Layers>>s.Layer&1 == 0 {
				continue
			}
			if geom.SegRect(geom.Pt{X: s.X1, Y: s.Y1}, geom.Pt{X: s.X2, Y: s.Y2}, p.Rect)-s.W/2 < r.Clr {
				return false
			}
		}
		for _, v := range b.Vias {
			if v.Net != p.Net && geom.PtRect(geom.Pt{X: v.X, Y: v.Y}, p.Rect)-v.D/2 < r.Clr {
				return false
			}
		}
	}
	return true
}

// Congestion analyses every dense component and, where nets cannot all leave, searches for
// small-component moves that raise the number that can. Each candidate move is judged by
// actually re-solving the local escape problem, not by a heuristic.
func Congestion(b *board.Board, nets []string, r Rules, o CongestOptions) []EscapeReport {
	o.defaults()
	routed := map[string]bool{}
	for _, n := range nets {
		routed[n] = true
	}
	padCount, sigPads := map[string]int{}, map[string]int{}
	box := map[string]geom.Rect{}
	for _, p := range b.Pads {
		padCount[p.Comp]++
		if routed[p.Net] {
			sigPads[p.Comp]++
		}
		if bx, ok := box[p.Comp]; ok {
			box[p.Comp] = geom.Rect{X0: math.Min(bx.X0, p.Rect.X0), Y0: math.Min(bx.Y0, p.Rect.Y0), X1: math.Max(bx.X1, p.Rect.X1), Y1: math.Max(bx.Y1, p.Rect.Y1)}
		} else {
			box[p.Comp] = p.Rect
		}
	}
	var dense []string
	for c, n := range sigPads {
		if n >= o.MinPads && (o.Only == "" || o.Only == c) {
			dense = append(dense, c)
		}
	}
	sort.Strings(dense)
	var reports []EscapeReport
	for _, comp := range dense {
		bx := box[comp]
		win := geom.Rect{X0: bx.X0 - o.Ring, Y0: bx.Y0 - o.Ring, X1: bx.X1 + o.Ring, Y1: bx.Y1 + o.Ring}
		rep := EscapeReport{Comp: comp, Window: win}
		rep.Demand, rep.Escaped, rep.Stuck = escape(b, nets, r, win)
		rep.EscapedAfter, rep.StuckAfter = rep.Escaped, rep.Stuck
		o.Log("%s: %d of %d nets escape", comp, rep.Escaped, rep.Demand)
		cur := b
		for step := 0; step < o.MaxMoves && len(rep.StuckAfter) > 0; step++ {
			// where the stuck nets start inside the window
			var hot []geom.Pt
			stuck := map[string]bool{}
			for _, n := range rep.StuckAfter {
				stuck[n] = true
			}
			in := func(p board.Pad) bool { return p.X >= win.X0 && p.X <= win.X1 && p.Y >= win.Y0 && p.Y <= win.Y1 }
			for _, p := range cur.Pads {
				if stuck[p.Net] && in(p) {
					hot = append(hot, geom.Pt{X: p.X, Y: p.Y})
				}
			}
			seen := map[string]float64{}
			for _, p := range cur.Pads {
				if p.Comp == comp || padCount[p.Comp] > o.MaxPads || !in(p) {
					continue
				}
				d := math.Inf(1)
				for _, h := range hot {
					d = math.Min(d, math.Hypot(h.X-p.X, h.Y-p.Y))
				}
				if old, ok := seen[p.Comp]; !ok || d < old {
					seen[p.Comp] = d
				}
			}
			var cands []string
			for c := range seen {
				cands = append(cands, c)
			}
			sort.Slice(cands, func(i, j int) bool {
				if seen[cands[i]] != seen[cands[j]] {
					return seen[cands[i]] < seen[cands[j]]
				}
				return cands[i] < cands[j]
			})
			if len(cands) > o.Neighbors {
				cands = cands[:o.Neighbors]
			}
			type trial struct {
				comp   string
				dx, dy float64
				nb     *board.Board
				esc    int
				stuck  []string
			}
			var trials []*trial
			for _, c := range cands {
				for _, dist := range []float64{30, 60} {
					for k := 0; k < 8; k++ {
						dx, dy := float64(dx8[k])*dist, float64(dy8[k])*dist
						if dx8[k] != 0 && dy8[k] != 0 {
							dx, dy = math.Round(dx*0.7071), math.Round(dy*0.7071)
						}
						nb := cur.Clone()
						detach(nb, c)
						nb.MoveComp(c, dx, dy)
						if placementOK(nb, c, r) && clearOfCopper(nb, c, r) {
							trials = append(trials, &trial{comp: c, dx: dx, dy: dy, nb: nb})
						}
					}
				}
			}
			o.Log("%s: step %d, %d candidate moves of %v", comp, step+1, len(trials), cands)
			sem := make(chan struct{}, o.Workers)
			var wg sync.WaitGroup
			for _, t := range trials {
				wg.Add(1)
				sem <- struct{}{}
				go func(t *trial) {
					defer wg.Done()
					_, t.esc, t.stuck = escape(t.nb, nets, r, win)
					<-sem
				}(t)
			}
			wg.Wait()
			var best *trial
			for _, t := range trials {
				if t.esc <= rep.EscapedAfter {
					continue
				}
				if best == nil || t.esc > best.esc || t.esc == best.esc && math.Hypot(t.dx, t.dy) < math.Hypot(best.dx, best.dy) {
					best = t
				}
			}
			if best == nil {
				break
			}
			rep.Moves = append(rep.Moves, Move{Comp: best.comp, DX: best.dx, DY: best.dy, Note: "redo the copper attached to " + best.comp})
			rep.EscapedAfter, rep.StuckAfter = best.esc, best.stuck
			cur = best.nb
			o.Log("%s: move %s by (%+.0f, %+.0f) -> %d of %d escape", comp, best.comp, best.dx, best.dy, best.esc, rep.Demand)
		}
		if len(rep.StuckAfter) > 0 {
			rep.Culprits = culprits(cur, nets, r, win, comp, padCount, routed, o, rep.EscapedAfter)
		}
		reports = append(reports, rep)
	}
	return reports
}

// culprits removes, one at a time, each large component and each fixed net's copper inside
// the window and re-solves, to say which of them the stuck nets are really waiting for.
func culprits(b *board.Board, nets []string, r Rules, win geom.Rect, comp string, padCount map[string]int, routed map[string]bool, o CongestOptions, base int) []Culprit {
	inPt := func(x, y float64) bool { return x >= win.X0 && x <= win.X1 && y >= win.Y0 && y <= win.Y1 }
	comps, fixed := map[string]bool{}, map[string]bool{}
	for _, p := range b.Pads {
		if p.Comp != comp && padCount[p.Comp] > o.MaxPads && inPt(p.X, p.Y) {
			comps[p.Comp] = true
		}
	}
	for _, s := range b.Segs {
		if !routed[s.Net] && (inPt(s.X1, s.Y1) || inPt(s.X2, s.Y2)) {
			fixed[s.Net] = true
		}
	}
	for _, v := range b.Vias {
		if !routed[v.Net] && inPt(v.X, v.Y) {
			fixed[v.Net] = true
		}
	}
	type trial struct {
		c  Culprit
		nb *board.Board
	}
	var trials []*trial
	for c := range comps {
		nb := b.Clone()
		var keep []board.Pad
		for _, p := range nb.Pads {
			// keep the pads that belong to nets being routed: they still have to be reached
			if p.Comp != c || routed[p.Net] {
				keep = append(keep, p)
			}
		}
		nb.Pads = keep
		trials = append(trials, &trial{Culprit{Kind: "component", Name: c}, nb})
	}
	for n := range fixed {
		nb := b.Clone()
		nb.Strip(map[string]bool{n: true})
		trials = append(trials, &trial{Culprit{Kind: "fixed copper", Name: n}, nb})
	}
	sem := make(chan struct{}, o.Workers)
	var wg sync.WaitGroup
	for _, t := range trials {
		wg.Add(1)
		sem <- struct{}{}
		go func(t *trial) {
			defer wg.Done()
			_, t.c.EscapedIfGone, _ = escape(t.nb, nets, r, win)
			<-sem
		}(t)
	}
	wg.Wait()
	var out []Culprit
	for _, t := range trials {
		if t.c.EscapedIfGone > base {
			out = append(out, t.c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].EscapedIfGone != out[j].EscapedIfGone {
			return out[i].EscapedIfGone > out[j].EscapedIfGone
		}
		return out[i].Name < out[j].Name
	})
	return out
}
