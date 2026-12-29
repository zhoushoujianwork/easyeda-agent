package route

import (
	"math"
	"sort"
)

// ViaConflict returns a set of nets that cannot all escape on this grid
// and an upper bound on the number of mutually spaced first vias for them.
// No finding means unknown. In particular, partial routing may still succeed.
func ViaConflict(p *Problem) ([]string, int) {
	// Bound the extra work on open boards. Never count an incomplete flood.
	const maxPads = 64
	const maxRegion = 16384
	const maxSites = 512
	type demand struct {
		name  string
		sites []int32
	}
	var needs []demand
	left := maxPads
	flood := viaFlood{limit: maxRegion}
	for i, n := range p.Nets {
		if n.Join || len(n.Fan) > 0 || len(n.Pads) < 2 || len(n.Pads) > left {
			continue
		}
		left -= len(n.Pads)
		// Count each net only once, even when both ends need a via.
		var best []int32
		for j := range n.Pads {
			var sites []int32
			_, ok := flood.region(p, int16(i+1), n.Pads, j, &sites)
			if ok && len(sites) <= maxSites && (best == nil || len(sites) < len(best)) {
				best = sites
			}
		}
		if best != nil {
			needs = append(needs, demand{n.Name, best})
		}
	}
	if len(needs) < 2 {
		return nil, 0
	}
	sort.SliceStable(needs, func(i, j int) bool { return len(needs[i].sites) < len(needs[j].sites) })
	// Cover each prefix with boxes whose diagonal is strictly less than
	// the required spacing. Each box can hold at most one via. A loose cover
	// only misses a conflict, it cannot make a feasible prefix fail.
	gap := p.Rules.ViaD + p.Rules.Clr - 1e-6
	var boxes []viaBox
	var names []string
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
			if len(boxes) >= len(needs) {
				return nil, 0
			}
		}
		if len(boxes) < len(names) {
			return names, len(boxes)
		}
	}
	return nil, 0
}
