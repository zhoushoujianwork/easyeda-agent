package route

import "math"

// A cover with as many boxes as nets must use every box exactly once.
// For each possible placement in one box, some other box must remain
// reachable by a different net. Test a superset of those routes, even
// allowing the placing net itself to stand in for another net.
func blockedOpening(p *Problem, needs []viaDemand, boxes []viaBox, f *viaFlood, budget *int) bool {
	if p.Rules.Width <= 0 || p.Rules.Grid <= 0 {
		return false
	}
	for i, b := range boxes {
		if *budget < len(needs) {
			return false
		}
		if !b.seals(p, needs, boxes, i, f, budget) {
			continue
		}
		return true
	}
	return false
}

type viaDisk struct{ x, y, r2 float64 }

func (d viaDisk) contains(c, nx int) bool {
	dx, dy := float64(c%nx)-d.x, float64(c/nx)-d.y
	return dx*dx+dy*dy < d.r2
}

// Only exclude the disk common to every placement in this rectangle.
// A static legal diagonal still has an orthogonal detour outside a disk:
// at least one of its other corners is as far from the centre as the
// nearer endpoint. Keep source cells to overestimate escape options.
func (b viaBox) seals(p *Problem, needs []viaDemand, boxes []viaBox, occupied int, f *viaFlood, budget *int) bool {
	if *budget < len(needs) {
		return false
	}
	// Subdivision can create empty corners that were never legal sites.
	tight := viaBox{p.NX, -1, p.NY, -1}
	for _, d := range needs {
		for _, c := range d.sites {
			x, y := int(c)%p.NX, int(c)/p.NX
			if x < b.left || x > b.right || y < b.bottom || y > b.top {
				continue
			}
			tight.left, tight.right = min(tight.left, x), max(tight.right, x)
			tight.bottom, tight.top = min(tight.bottom, y), max(tight.top, y)
		}
	}
	if tight.right < 0 {
		return true
	}
	b = tight
	dx, dy := b.right-b.left, b.top-b.bottom
	radius := ((p.Rules.ViaD+p.Rules.Width)/2+p.Rules.Clr-1e-6)/p.Rules.Grid - math.Hypot(float64(dx), float64(dy))/2
	if radius <= 0 {
		return false
	}
	disk := viaDisk{float64(b.left+b.right) / 2, float64(b.bottom+b.top) / 2, radius * radius}
	reached := 1 << occupied
	for _, d := range needs {
		*budget--
		var sites []int32
		f.obstacle = &disk
		f.region(p, int16(d.net+1), p.Nets[d.net].Pads, d.source, &sites)
		f.obstacle = nil
		// Obstacles only shrink a previously complete flood. Never use
		// partial results even if the flood limit changes in the future.
		if f.limit > 0 && len(f.q) > f.limit {
			return false
		}
		for _, c := range sites {
			x, y := int(c)%p.NX, int(c)/p.NX
			for j, z := range boxes {
				if x >= z.left && x <= z.right && y >= z.bottom && y <= z.top {
					reached |= 1 << j
				}
			}
		}
		if reached == (1<<len(boxes))-1 {
			break
		}
	}
	if reached != (1<<len(boxes))-1 {
		return true
	}
	if dx == 0 && dy == 0 {
		return false
	}
	// A loose disk was inconclusive. Both halves must prove obstruction.
	a, z := b, b
	if dx >= dy {
		a.right = b.left + dx/2
		z.left = a.right + 1
	} else {
		a.top = b.bottom + dy/2
		z.bottom = a.top + 1
	}
	return a.seals(p, needs, boxes, occupied, f, budget) && z.seals(p, needs, boxes, occupied, f, budget)
}

// Search in increasing rank sum, preserving the original tie order. If
// none of the bounded probes succeeds, retain the original reservation:
// the solver may still escape using another via outside this pair.
func accessiblePair(p *Problem, choices [2][]int32, source *[2]int, gap, trackGap float64) []int32 {
	var fallback []int32
	f := viaFlood{limit: 16384}
	budget := 32
	reaches := func(i int, target, other int32) bool {
		c := int(other)
		radius := (trackGap - 1e-6) / p.Rules.Grid
		f.obstacle = &viaDisk{float64(c % p.NX), float64(c / p.NX), radius * radius}
		var sites []int32
		f.region(p, int16(i+1), p.Nets[i].Pads, source[i], &sites)
		if len(f.q) > f.limit {
			return true
		}
		for _, s := range sites {
			if s == target {
				return true
			}
		}
		return false
	}
	a, b := choices[0], choices[1]
	for rank := 0; rank < len(a)+len(b)-1; rank++ {
		for i := max(0, rank-len(b)+1); i <= min(rank, len(a)-1); i++ {
			u, v := a[i], b[rank-i]
			x, y := p.XY(u)
			s, t := p.XY(v)
			if math.Hypot(x-s, y-t) < gap {
				continue
			}
			if fallback == nil {
				fallback = []int32{u, v}
			}
			if reaches(0, u, v) && reaches(1, v, u) {
				return []int32{u, v}
			}
			budget--
			if budget == 0 {
				return fallback
			}
		}
	}
	return fallback
}
