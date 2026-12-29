package route

import (
	"math"
	"math/bits"
)

// PairViaConflict proves that both two-pad nets need a via in a region
// too small for two via centres. A negative result proves nothing.
func PairViaConflict(p *Problem) bool {
	if len(p.Nets) != 2 {
		return false
	}
	for _, n := range p.Nets {
		if n.Join || len(n.Pads) != 2 || len(n.Fan) != 0 {
			return false
		}
	}
	var boxes [2][]viaBox
	for i, n := range p.Nets {
		for j, pad := range n.Pads {
			if b, ok := firstViaBox(p, int16(i+1), pad, n.Pads[1-j], nil); ok {
				boxes[i] = append(boxes[i], b)
			}
		}
	}
	for _, a := range boxes[0] {
		for _, b := range boxes[1] {
			dx := max(a.right-b.left, b.right-a.left)
			dy := max(a.top-b.bottom, b.top-a.bottom)
			if math.Hypot(float64(dx), float64(dy))*p.Rules.Grid < p.Rules.ViaD+p.Rules.Clr-1e-6 {
				return true
			}
		}
	}
	return false
}

type viaBox struct{ left, right, bottom, top int }

// Flood from a single-layer pad without changing layers. Every legal
// diagonal has an orthogonal detour on the static grid. Ignore congestion,
// turns and the destination layer of each via to overestimate the options.
func firstViaBox(p *Problem, id int16, src, dst PadCells, sites *[]int32) (viaBox, bool) {
	var f viaFlood
	return f.region(p, id, []PadCells{src, dst}, 0, sites)
}

type viaFlood struct {
	seen     []bool
	q        []int
	limit    int
	obstacle *viaDisk
}

// A limited flood must discard the entire region on overflow. A truncated
// set of sites could incorrectly rule out a valid assignment.
func (f *viaFlood) region(p *Problem, id int16, pads []PadCells, source int, sites *[]int32) (viaBox, bool) {
	src := pads[source]
	if src.Virtual || len(src.Cells) == 0 {
		return viaBox{}, false
	}
	mask := src.Masks[0]
	if mask == 0 || mask&(mask-1) != 0 {
		return viaBox{}, false
	}
	for _, m := range src.Masks {
		if m != mask {
			return viaBox{}, false
		}
	}
	layer := bits.TrailingZeros8(mask)
	if layer >= NL {
		return viaBox{}, false
	}
	if f.seen == nil {
		f.seen = make([]bool, p.NX*p.NY)
	}
	seen, q := f.seen, f.q[:0]
	defer func() {
		for _, c := range q {
			seen[c] = false
		}
		f.q = q
	}()
	for _, c := range src.Cells {
		seen[c] = true
		q = append(q, int(c))
	}
	visit := func(c int) {
		if f.obstacle != nil && f.obstacle.contains(c, p.NX) {
			return
		}
		if v := p.St[layer][c]; !seen[c] && (v == 0 || v == id) {
			seen[c] = true
			q = append(q, c)
		}
	}
	box := viaBox{p.NX, -1, p.NY, -1}
	for h := 0; h < len(q); h++ {
		if f.limit > 0 && len(q) > f.limit {
			return viaBox{}, false
		}
		c := q[h]
		x, y := c%p.NX, c/p.NX
		if v := p.Sv[c]; v == 0 || v == id {
			if sites != nil {
				*sites = append(*sites, int32(c))
			}
			box.left, box.right = min(box.left, x), max(box.right, x)
			box.bottom, box.top = min(box.bottom, y), max(box.top, y)
		}
		if x > 0 {
			visit(c - 1)
		}
		if x+1 < p.NX {
			visit(c + 1)
		}
		if y > 0 {
			visit(c - p.NX)
		}
		if y+1 < p.NY {
			visit(c + p.NX)
		}
	}
	for i, dst := range pads {
		if i == source {
			continue
		}
		if dst.Virtual || len(dst.Cells) == 0 {
			return viaBox{}, false
		}
		for j, c := range dst.Cells {
			if dst.Masks[j]&mask != 0 && seen[c] {
				return viaBox{}, false
			}
		}
	}
	return box, box.right >= 0
}
