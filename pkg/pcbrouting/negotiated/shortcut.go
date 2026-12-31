package negotiated

import (
	"math"
	"sort"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/check"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/plane"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

type shortcut struct {
	first, last int
	viaA, viaB  bridgePoint
	legs        []route.Line
	saved       float64
}

func trackLength(lines []route.Line) float64 {
	var total float64
	for _, s := range lines {
		total += math.Hypot(s.X2-s.X1, s.Y2-s.Y1)
	}
	return total
}

// Only splice a continuous two-terminal chain. Each adjacent pair of layer
// transitions offers a possible shortcut back on the original layer.
func shortcuts(n route.PlanNet) []shortcut {
	if n.Failed || n.Join || len(n.Vias) < 2 || len(n.Lines) > 256 {
		return nil
	}
	vias := map[bridgePoint]bool{}
	for _, v := range n.Vias {
		vias[v] = true
	}
	var cuts []int
	for i := 1; i < len(n.Lines); i++ {
		a, b := n.Lines[i-1], n.Lines[i]
		if a.X2 != b.X1 || a.Y2 != b.Y1 {
			return nil
		}
		if a.Layer != b.Layer {
			v := bridgePoint{b.X1, b.Y1}
			if !vias[v] {
				return nil
			}
			delete(vias, v)
			cuts = append(cuts, i)
		}
	}
	if len(cuts) != len(n.Vias) {
		return nil
	}
	var out []shortcut
	for k := 1; k < len(cuts); k++ {
		a, b := cuts[k-1], cuts[k]
		left, right := max(0, a-8), min(len(n.Lines), b+8)
		if k > 1 {
			left = max(left, cuts[k-2])
		}
		if k+1 < len(cuts) {
			right = min(right, cuts[k+1])
		}
		for i := left; i < a; i++ {
			for j := b; j < right; j++ {
				x, y := n.Lines[i], n.Lines[j]
				if x.Layer != y.Layer {
					continue
				}
				before := trackLength(n.Lines[i : j+1])
				for _, first := range []bool{false, true} {
					legs := bridgeLegs(x.Layer, bridgePoint{x.X1, x.Y1}, bridgePoint{y.X2, y.Y2}, first)
					saved := before - trackLength(legs)
					if len(legs) > 0 && saved >= 0 {
						out = append(out, shortcut{i, j, bridgePoint{n.Lines[a].X1, n.Lines[a].Y1}, bridgePoint{n.Lines[b].X1, n.Lines[b].Y1}, legs, saved})
					}
					if len(legs) <= 1 {
						break
					}
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].saved != out[j].saved {
			return out[i].saved > out[j].saved
		}
		return out[i].last-out[i].first > out[j].last-out[j].first
	})
	return out
}

func (s shortcut) apply(n route.PlanNet) route.PlanNet {
	lines := append([]route.Line{}, n.Lines[:s.first]...)
	n.Lines = append(append(lines, s.legs...), n.Lines[s.last+1:]...)
	vias := make([]bridgePoint, 0, len(n.Vias)-2)
	for _, v := range n.Vias {
		if v != s.viaA && v != s.viaB {
			vias = append(vias, v)
		}
	}
	n.Vias = vias
	return n
}

// Reduce a checked group without changing the board used for plane comparison.
func trimPairs(b *board.Board, plans []route.PlanNet, r route.Rules, lim check.Limits, until time.Time, log func(string, ...any)) []route.PlanNet {
	if !b.DualLayer || !time.Now().Before(until) {
		return plans
	}
	sig := lim
	sig.Plane = nil
	var count func([]route.PlanNet) int
	q := append([]route.PlanNet{}, plans...)
	for i, n := range q {
		if len(b.PadsOf(n.Net)) != 2 {
			continue
		}
		for _, s := range shortcuts(n) {
			if !time.Now().Before(until) {
				return q
			}
			m := s.apply(n)
			if !bridgeClear(b, m, r) {
				continue
			}
			q[i] = m
			if len(check.Plan(b, q, sig)) == 0 {
				if count == nil && lim.Plane != nil {
					count = plane.DetachmentCounter(b, *lim.Plane)
				}
				if (count == nil || count(q) == 0) && len(check.Plan(b, q, lim)) == 0 {
					log("shortcut %s: removed two vias, saved %.2f mil\n", n.Net, s.saved)
					break
				}
			}
			q[i] = n
		}
	}
	return q
}
