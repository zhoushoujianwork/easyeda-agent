package route

import (
	"fmt"
	"math"
	"sort"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
)

// Blockers names what hems a trapped pad in: components whose pads, and fixed nets whose
// copper, lie within reach of the pad's pocket.
func Blockers(b *board.Board, t Trapped, r Rules) (comps, nets []string) {
	box := geom.Rect{X0: t.X0, Y0: t.Y0, X1: t.X1, Y1: t.Y1}
	near := r.ViaD/2 + r.Clr + r.Grid
	cs, ns := map[string]bool{}, map[string]bool{}
	for _, p := range b.Pads {
		if p.Key == t.Pad || p.Net == t.Net && p.Net != "" {
			continue
		}
		dx := math.Max(math.Max(p.Rect.X0-box.X1, box.X0-p.Rect.X1), 0)
		dy := math.Max(math.Max(p.Rect.Y0-box.Y1, box.Y0-p.Rect.Y1), 0)
		if math.Hypot(dx, dy) < near {
			cs[p.Comp] = true
		}
	}
	for _, s := range b.Segs {
		if geom.SegRect(geom.Pt{X: s.X1, Y: s.Y1}, geom.Pt{X: s.X2, Y: s.Y2}, box) < near+s.W/2 {
			ns[s.Net] = true
		}
	}
	for _, v := range b.Vias {
		if geom.PtRect(geom.Pt{X: v.X, Y: v.Y}, box) < near+v.D/2 {
			ns[v.Net+" (via)"] = true
		}
	}
	for k := range cs {
		comps = append(comps, k)
	}
	for k := range ns {
		nets = append(nets, k)
	}
	sort.Strings(comps)
	sort.Strings(nets)
	return
}

// Move is a suggested component displacement that frees a trapped pad.
type Move struct {
	Pad, Comp string
	DX, DY    float64
	Note      string
}

func trappedSet(p *Problem, maxCells int) map[string]bool {
	m := map[string]bool{}
	for _, t := range Diagnose(p, maxCells) {
		if t.ViaSites == 0 {
			m[t.Pad] = true
		}
	}
	return m
}

// SuggestMoves tries small shifts of the small components around each trapped pad and
// returns, per pad, the shortest shift that frees it without trapping another pad,
// overlapping other pads or leaving the board. Copper attached to a moved component has
// to be redone by the caller; fixed vias and tracks are never moved, only reported.
func SuggestMoves(b *board.Board, nets []string, fans []Fanout, r Rules, maxCells, maxPads int) []Move {
	p0 := Build(b, nets, fans, r)
	base := trappedSet(p0, maxCells)
	padCount := map[string]int{}
	for _, p := range b.Pads {
		padCount[p.Comp]++
	}
	var out []Move
	for _, t := range Diagnose(p0, maxCells) {
		if t.ViaSites != 0 {
			continue
		}
		comps, fixed := Blockers(b, t, r)
		own := ""
		for _, p := range b.Pads {
			if p.Key == t.Pad {
				own = p.Comp
			}
		}
		var best *Move
		for _, c := range comps {
			if c == own || padCount[c] > maxPads {
				continue
			}
			for _, dist := range []float64{20, 40, 60, 80} {
				if best != nil && math.Hypot(best.DX, best.DY) <= dist {
					break
				}
				for k := 0; k < 8; k++ {
					dx, dy := float64(dx8[k])*dist, float64(dy8[k])*dist
					if dx8[k] != 0 && dy8[k] != 0 {
						dx, dy = dx*0.7071, dy*0.7071
					}
					nb := b.Clone()
					nb.MoveComp(c, dx, dy)
					if !placementOK(nb, c, r) {
						continue
					}
					now := trappedSet(Build(nb, nets, fans, r), maxCells)
					if now[t.Pad] {
						continue
					}
					worse := false
					for k := range now {
						if !base[k] {
							worse = true
						}
					}
					if worse {
						continue
					}
					best = &Move{Pad: t.Pad, Comp: c, DX: math.Round(dx), DY: math.Round(dy), Note: "redo the copper attached to " + c}
					break
				}
			}
		}
		if best != nil {
			out = append(out, *best)
		} else {
			out = append(out, Move{Pad: t.Pad, Note: fmt.Sprintf("no small-component move frees it; blocked by components %v and fixed copper %v", comps, fixed)})
		}
	}
	return out
}

// placementOK: the moved component stays on the board and keeps clearance to every other pad.
func placementOK(b *board.Board, comp string, r Rules) bool {
	for _, p := range b.Pads {
		if p.Comp != comp {
			continue
		}
		if p.Rect.X0 < b.MinX+r.Edge || p.Rect.Y0 < b.MinY+r.Edge || p.Rect.X1 > b.MaxX-r.Edge || p.Rect.Y1 > b.MaxY-r.Edge {
			return false
		}
		for _, q := range b.Pads {
			if q.Comp == comp || q.Layers&p.Layers == 0 {
				continue
			}
			dx := math.Max(math.Max(p.Rect.X0-q.Rect.X1, q.Rect.X0-p.Rect.X1), 0)
			dy := math.Max(math.Max(p.Rect.Y0-q.Rect.Y1, q.Rect.Y0-p.Rect.Y1), 0)
			if math.Hypot(dx, dy) < r.Clr {
				return false
			}
		}
	}
	return true
}
