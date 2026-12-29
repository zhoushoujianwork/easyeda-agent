package route

import (
	"math"
	"sort"
)

type viaDemand struct {
	name        string
	net, source int
	sites       []int32
}

// ViaConflict returns a set of nets that cannot all escape on this grid
// and an upper bound on the number of mutually spaced first vias for them.
// No finding means unknown. In particular, partial routing may still succeed.
func ViaConflict(p *Problem) ([]string, int) {
	nets, capacity, _ := viaConflict(p, false)
	return nets, capacity
}

// ViaEscapeConflict also checks whether occupying a required opening
// blocks access to another. In that case the spacing alone may be legal.
func ViaEscapeConflict(p *Problem) (nets []string, capacity int, gated bool) {
	return viaConflict(p, true)
}

func viaConflict(p *Problem, checkAccess bool) ([]string, int, bool) {
	// Bound the extra work on open boards. Never count an incomplete flood.
	const maxPads = 64
	const maxRegion = 16384
	const maxSites = 512
	var needs []viaDemand
	left := maxPads
	flood := viaFlood{limit: maxRegion}
	for i, n := range p.Nets {
		if n.Join || len(n.Fan) > 0 || len(n.Pads) < 2 || len(n.Pads) > left {
			continue
		}
		left -= len(n.Pads)
		// Count each net only once, even when both ends need a via.
		var best []int32
		source := 0
		for j := range n.Pads {
			var sites []int32
			_, ok := flood.region(p, int16(i+1), n.Pads, j, &sites)
			if ok && len(sites) <= maxSites && (best == nil || len(sites) < len(best)) {
				best = sites
				source = j
			}
		}
		if best != nil {
			needs = append(needs, viaDemand{n.Name, i, source, best})
		}
	}
	if len(needs) < 2 {
		return nil, 0, false
	}
	sort.SliceStable(needs, func(i, j int) bool { return len(needs[i].sites) < len(needs[j].sites) })
	// Cover each prefix with boxes whose diagonal is strictly less than
	// the required spacing. Each box can hold at most one via. A loose cover
	// only misses a conflict, it cannot make a feasible prefix fail.
	gap := p.Rules.ViaD + p.Rules.Clr - 1e-6
	var boxes []viaBox
	var names []string
	budget := 96
	for _, d := range needs {
		names = append(names, d.name)
		sort.Slice(d.sites, func(i, j int) bool { return d.sites[i] < d.sites[j] })
	next:
		for _, c := range d.sites {
			x, y := int(c)%p.NX, int(c)/p.NX
			for i, b := range boxes {
				b.left, b.right = min(x, b.left), max(x, b.right)
				b.bottom, b.top = min(y, b.bottom), max(y, b.top)
				if math.Hypot(float64(b.right-b.left), float64(b.top-b.bottom))*p.Rules.Grid < gap {
					boxes[i] = b
					continue next
				}
			}
			boxes = append(boxes, viaBox{x, x, y, y})
			if len(boxes) > len(needs) {
				return nil, 0, false
			}
		}
		if len(boxes) < len(names) {
			return names, len(boxes), false
		}
		// Bound the extra floods across all tight prefixes.
		if checkAccess && len(names) == len(boxes) && len(names) >= 2 && len(names) <= 4 {
			if blockedOpening(p, needs[:len(names)], boxes, &flood, &budget) {
				return names, len(names) - 1, true
			}
		}
	}
	return nil, 0, false
}
