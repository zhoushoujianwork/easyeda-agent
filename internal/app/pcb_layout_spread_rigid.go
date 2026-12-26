package app

import "math"

// spreadMode is how a spread pass moves a chip's satellites.
type spreadMode int

const (
	// spreadModePlain: every satellite of a moved chip is re-planned (and the
	// chips near it are reflowed).
	spreadModePlain spreadMode = iota
	// spreadModeProbe: plain, but a rigid pass follows, so the pass ends early
	// when its first tries all lose parts.
	spreadModeProbe
	// spreadModeRigid: a chip moves together with its satellites as one rigid
	// group (simulate's rigid option); nothing in the group is re-planned.
	spreadModeRigid
)

// spreadRigid is what a rigid search checks a group against: every other part
// on the board as it stands (raw bodies, not grown), the no-components regions
// and the other groups. A part may come no closer to its neighbours than the
// designer put it (its drawn clearance), and never closer than the planner gap
// demands when the drawing left more room.
type spreadRigid struct {
	obst  []spreadMember  // parts that are neither a spread main nor one of their satellites
	req   map[int]float64 // posed index → required clearance (mains and satellites)
	cache map[spreadGroupKey][]spreadMember
}

type spreadMember struct {
	idx  int
	box  layoutBBox
	side int
}

type spreadGroupKey struct {
	k int
	q spreadPose
}

// spreadBoxGap is the clearance between two boxes: the larger of the x and y
// separations, negative (the overlap depth) when they overlap.
func spreadBoxGap(a, b layoutBBox) float64 {
	gx := math.Max(a.MinX-b.MaxX, b.MinX-a.MaxX)
	gy := math.Max(a.MinY-b.MaxY, b.MinY-a.MaxY)
	return math.Max(gx, gy)
}

func newSpreadRigid(s *spreadSearch, posed []apComp, cur []spreadPose) *spreadRigid {
	r := &spreadRigid{req: map[int]float64{}, cache: map[spreadGroupKey][]spreadMember{}}
	for _, i := range s.p.obstIdx {
		c := posed[i]
		r.obst = append(r.obst, spreadMember{idx: i, box: compBox(c), side: c.side()})
	}
	s.rigid = r
	groups := make([][]spreadMember, len(cur))
	for k := range cur {
		groups[k] = s.groupAt(k, cur[k])
	}
	for k, g := range groups {
		for _, m := range g {
			d := s.p.gap
			for _, o := range r.obst {
				if sameSide(m.side, o.side) {
					d = math.Min(d, spreadBoxGap(m.box, o.box))
				}
			}
			for j, h := range groups {
				if j == k {
					continue
				}
				for _, o := range h {
					if sameSide(m.side, o.side) {
						d = math.Min(d, spreadBoxGap(m.box, o.box))
					}
				}
			}
			r.req[m.idx] = math.Max(0, d)
		}
	}
	return r
}

// groupAt is main k at pose q with its satellites carried along (simFollow, as
// simulate's rigid option places them): the bodies, main first.
func (s *spreadSearch) groupAt(k int, q spreadPose) []spreadMember {
	key := spreadGroupKey{k, q}
	if g, ok := s.rigid.cache[key]; ok {
		return g
	}
	mi := s.p.mains[k].idx
	from := s.ap[mi]
	from.pads = nil
	to := simTransform(from, q.x, q.y, simNormDeg(q.rot))
	g := []spreadMember{{idx: mi, box: compBox(to), side: to.side()}}
	if s.p.satIdx != nil {
		for _, si := range s.p.satIdx[k] {
			sat := s.ap[si]
			side := sat.side() // from the pads; the transform below drops them
			sat.pads = nil
			f := simFollow(from, to, sat)
			g = append(g, spreadMember{idx: si, box: compBox(f), side: side})
		}
	}
	s.rigid.cache[key] = g
	return g
}

// rigidLegal checks group k at cfg[k]: every body inside the board, off the
// no-components regions of its side, and at least its drawn clearance (less the
// rounding tolerance) from every other part and group on its side. The chip
// itself also keeps off antenna zones, and an RF module keeps its antenna end on
// the board edge.
func (s *spreadSearch) rigidLegal(cfg []spreadPose, k int) bool {
	r := s.rigid
	bd := s.p.board
	g := s.groupAt(k, cfg[k])
	if s.rf.modules[rfKey(s.ap[s.p.mains[k].idx].designator)] {
		if _, _, _, ok := s.footprint(k, s.comp(k, cfg[k])); !ok {
			return false
		}
	}
	for _, z := range s.zones {
		if apOverlapArea(g[0].box, z) > apEps {
			return false
		}
	}
	for _, m := range g {
		b := m.box
		if b.MinX < bd.MinX-spreadRigidTolMil || b.MinY < bd.MinY-spreadRigidTolMil || b.MaxX > bd.MaxX+spreadRigidTolMil || b.MaxY > bd.MaxY+spreadRigidTolMil || !spreadPolyOK(s.p.poly, apInflate(b, -spreadRigidTolMil)) {
			return false
		}
		for _, ko := range s.p.keepouts {
			if sameSide(m.side, ko.side) && apOverlapArea(b, ko.box) > apEps {
				return false
			}
		}
		need := r.req[m.idx] - spreadRigidTolMil
		for _, o := range r.obst {
			if sameSide(m.side, o.side) && spreadBoxGap(b, o.box) < need {
				return false
			}
		}
		for j := range cfg {
			if j == k {
				continue
			}
			for _, o := range s.groupAt(j, cfg[j]) {
				if sameSide(m.side, o.side) && spreadBoxGap(b, o.box) < math.Min(r.req[m.idx], r.req[o.idx])-spreadRigidTolMil {
					return false
				}
			}
		}
	}
	return true
}
