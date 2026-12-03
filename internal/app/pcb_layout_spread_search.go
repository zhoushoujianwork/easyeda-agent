package app

// pcb_layout_spread_search.go — `--spread` v2: a scored search over the poses
// (anchor and rotation) of the spreadable main chips.
//
// Every candidate is judged by the real result: the unchanged posed pipeline runs
// with the candidate as main poses, and the score adds the ratsnest length,
// crossings, congestion, P1/P2 issues (RF rules included), unplaced satellites
// and the RF chain length. Seeds are the v1 shelf pack, the current places and a
// force-directed layout, each legalised; simulated annealing then nudges, rotates
// and swaps chips. A cheap check (footprints inside the board, clear of
// blockers, keep-outs, antenna zones and each other; RF modules at the edge)
// runs before any evaluation. Deterministic: a fixed-seed generator and an
// evaluation budget, never the clock. The answer is never worse than the board
// as it is: without a better score the chips stay.

import (
	"fmt"
	"math"
	"strings"
)

const (
	spreadScoreCrossing   = 150.0
	spreadScoreCongestion = 20.0
	spreadScoreP2         = 400.0
	spreadScoreP1         = 5000.0
	spreadScoreUnplaced   = 20000.0
	spreadScoreRfChain    = 3.0
	spreadBudgetParts     = 7e4 // evaluations = this / parts^1.5, clamped (one evaluation costs ~parts^1.5)
	spreadBudgetMin       = 20
	spreadBudgetMax       = 400
	spreadSeed            = 0x5eed5eed
	spreadForceSteps      = 150
	spreadGridDiv         = 60.0 // legaliser grid: board min side / this
	spreadMinStepMil      = 10.0
	spreadStall           = 30  // annealing steps without a new best before the step halves
	spreadAttemptsFactor  = 400 // illegal candidates allowed per evaluation of budget (legality is cheap geometry; on a full board most random moves collide)
	spreadNoBetterMessage = "spread: no better placement found; left in place"
	spreadProbeTries      = 3    // probe mode: this many first tries all losing parts end the pass
	spreadRigidTolMil     = 1.0  // a group may come this much closer than its drawn clearance (rounding)
	spreadMinGain         = 0.05 // a spread that removes no crossing or problem must lower the score by at least 5% of it
)

type spreadPose struct{ x, y, rot float64 }

// lsSpreadScore / lsSpreadSummary: what a --spread run reports about itself.
type lsSpreadScore struct {
	Score       float64 `json:"score"`
	RatsnestMil float64 `json:"ratsnestMil"`
	Crossings   int     `json:"crossings"`
	RfIssues    int     `json:"rfIssues"`
}

// lsSpreadSkip is a main chip the spread left out, and why.
type lsSpreadSkip struct {
	Designator string `json:"designator"`
	Reason     string `json:"reason"` // locked | fixed-routing | fixed | angle | no-bbox
}

type lsSpreadSummary struct {
	Improved    bool           `json:"improved"`
	Outcome     string         `json:"outcome"` // improved | no-better | nothing-to-move | no-fit | no-outline
	Evaluations int            `json:"evaluations"`
	Mains       int            `json:"mains"`             // spreadable main chips, after exclusions
	Rejected    int            `json:"rejected"`          // evaluations refused for adding a P1, P2 or unplaced part
	Skipped     []lsSpreadSkip `json:"skipped,omitempty"` // main chips left out, by designator
	Before      lsSpreadScore  `json:"before"`
	After       lsSpreadScore  `json:"after"`
	// Best is the best candidate a no-better run found but did not take (its gain was too small to move parts for).
	Best *lsSpreadScore `json:"best,omitempty"`
}

type spreadSearch struct {
	p        *spreadPlan
	ap       []apComp // unposed board
	rf       rfCtx
	zones    []layoutBBox // antenna zones of antennas (they never move)
	rots     [][]float64  // allowed rotations per main
	eval     func([]spreadPose) (*lsResult, error)
	budget   int
	used     int
	rejected int // fresh evaluations the gate refused (score +Inf)
	cache    map[string]spreadEval
	rng      uint64
	found    bool         // a legal configuration other than the current one was evaluated
	cur      []spreadPose // the mains' current poses: an unchanged main is never re-posed
	base     spreadCounts // a candidate with more P1, P2 or unplaced parts is never taken
	repair   bool         // the current board has overlapping mains: more crossings are allowed
	pick     []spreadPose // best-scoring fresh evaluation that adds no crossings (the answer)
	mode     spreadMode
	rigid    *spreadRigid // groups and clearances (mode rigid)
	// probe mode: the fresh evaluations since the seeds and how many of them lost parts.
	probeFrom, lost int
	pickE           spreadEval
}

// spreadCounts are the problems a spread may never add: P1 (with overlapping
// main chips), P2, unplaced parts and airwire crossings. Trading them for shorter
// airwire is how a "better" score could hand back a worse board. P1, P2 and
// unplaced parts are a hard gate (worseThan: the search never steps there).
// Crossings are only checked on the answer (score keeps the best candidate that
// adds none): the search may pass through such states, otherwise it gets stuck
// (an inductor kept away from an antenna made 5341704A trade 22 crossings for 3k
// mil airwire, and a hard crossing gate then found nothing at all).
type spreadCounts struct{ p1, p2, unplaced, crossings int }

func spreadCountsOf(res *lsResult) spreadCounts {
	c := spreadCounts{p1: spreadMainOverlaps(res), unplaced: res.Metrics.Unplaced, crossings: res.Metrics.Crossings}
	for _, is := range res.Issues {
		switch is.Severity {
		case "P1":
			c.p1++
		case "P2":
			c.p2++
		}
	}
	return c
}

func (c spreadCounts) worseThan(b spreadCounts) bool {
	return c.p1 > b.p1 || c.p2 > b.p2 || c.unplaced > b.unplaced
}

// moved keys the poses of the mains that move by posed index; unchanged mains
// are left out so they keep their satellites.
func (s *spreadSearch) moved(cfg []spreadPose) map[int]spreadPose {
	m := make(map[int]spreadPose, len(cfg))
	for k, q := range cfg {
		if !spreadSamePose(q, s.cur[k]) {
			m[s.p.mains[k].idx] = q
		}
	}
	return m
}

// spreadSamePose: the main would not move.
func spreadSamePose(a, b spreadPose) bool {
	return math.Abs(a.x-b.x) <= simPosEps && math.Abs(a.y-b.y) <= simPosEps && simAngleDiff(a.rot, b.rot) <= simAngEps
}

type spreadEval struct {
	res   *lsResult
	score float64
}

// spreadRNG is splitmix64: tiny, fast and identical everywhere.
func (s *spreadSearch) next() uint64 {
	s.rng += 0x9e3779b97f4a7c15
	z := s.rng
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}
func (s *spreadSearch) float() float64 { return float64(s.next()>>11) / float64(1<<53) }
func (s *spreadSearch) intn(n int) int { return int(s.next() % uint64(n)) }

// spreadScore is the search objective of one result (lower is better).
func spreadScore(res *lsResult, rf rfCtx) (float64, lsSpreadScore) {
	p1, p2, rfn := 0, 0, 0
	for _, is := range res.Issues {
		if rfIssueMessage(is.Message) {
			rfn++
		}
		switch is.Severity {
		case "P1":
			p1++
		case "P2":
			p2++
		}
	}
	// Main chips on top of each other (a board drawn that way, or a bad candidate)
	// cost like a P1 each pair: the pipeline itself does not flag them.
	p1 += spreadMainOverlaps(res)
	m := res.Metrics
	score := m.RatsnestMil + spreadScoreCrossing*float64(m.Crossings) + spreadScoreCongestion*float64(m.CongestionPeak) +
		spreadScoreP2*float64(p2) + spreadScoreP1*float64(p1) + spreadScoreUnplaced*float64(m.Unplaced) +
		spreadScoreRfChain*rf.chainMil(res.Components)
	return score, lsSpreadScore{Score: round2(score), RatsnestMil: m.RatsnestMil, Crossings: m.Crossings, RfIssues: rfn}
}

// spreadMainOverlaps counts the pairs of main chips whose bboxes overlap on a
// shared side by more than spreadOverlapTolMil in both directions (chips drawn
// edge to edge are not overlapping).
func spreadMainOverlaps(res *lsResult) int {
	var mains []lsComponent
	for _, c := range res.Components {
		if c.Role == "main" && c.BBox != nil {
			mains = append(mains, c)
		}
	}
	n := 0
	for a := range mains {
		for b := a + 1; b < len(mains); b++ {
			if (mains[a].Layer == mains[b].Layer || mains[a].Layer == 0 || mains[b].Layer == 0) && spreadOverlapDeep(*mains[a].BBox, *mains[b].BBox) {
				n++
			}
		}
	}
	return n
}

func spreadOverlapDeep(a, b layoutBBox) bool {
	ox := math.Min(a.MaxX, b.MaxX) - math.Max(a.MinX, b.MinX)
	oy := math.Min(a.MaxY, b.MaxY) - math.Max(a.MinY, b.MinY)
	return ox > spreadOverlapTolMil && oy > spreadOverlapTolMil
}

func rfIssueMessage(msg string) bool {
	for _, pre := range []string{"inside the antenna clearance zone", "inductor ", "crystal ", "antenna ", rfIssueEdgeMessage} {
		if strings.HasPrefix(msg, pre) {
			return true
		}
	}
	return false
}

func spreadBudget(parts int) int {
	b := int(math.Round(spreadBudgetParts / math.Pow(math.Max(1, float64(parts)), 1.5)))
	return max(spreadBudgetMin, min(spreadBudgetMax, b))
}

// comp is main k at pose q.
func (s *spreadSearch) comp(k int, q spreadPose) apComp {
	return simTransform(s.ap[s.p.mains[k].idx], q.x, q.y, simNormDeg(q.rot))
}

func compBox(c apComp) layoutBBox {
	return layoutBBox{MinX: c.minX, MinY: c.minY, MaxX: c.maxX, MaxY: c.maxY}
}

// footprint is the bbox grown by half the planner gap, or by the (capped)
// satellite ring when the main owns satellites (spreadFootprintMargin), so two
// chips cannot be pushed so close that the decoupling parts of one have no room.
// An RF module keeps no margin on its antenna end (it sits on the board edge).
// zone is the module's antenna zone, or empty. Whether the satellites really fit
// is still for the real pipeline to say (unplaced and distance issues cost score).
func (s *spreadSearch) footprint(k int, c apComp) (fp layoutBBox, zone layoutBBox, hasZone, ok bool) {
	b := compBox(c)
	m := s.p.mains[k]
	fp = apInflate(b, spreadFootprintMargin(b.MaxX-b.MinX, b.MaxY-b.MinY, m.sat, m.satSide, s.p.gap))
	if !s.rf.modules[rfKey(c.designator)] {
		return fp, zone, false, true
	}
	_, z, side, isMod := rfModuleZone(b, apPadsRect(c))
	if !isMod {
		return fp, zone, false, true
	}
	if !rfModuleAtEdge(b, side, s.p.board) {
		return fp, zone, false, false
	}
	switch side {
	case 0:
		fp.MinX = b.MinX
	case 1:
		fp.MaxX = b.MaxX
	case 2:
		fp.MinY = b.MinY
	default:
		fp.MaxY = b.MaxY
	}
	return fp, z, true, true
}

// legalOne checks main k at q against the board, the blockers and the fixed
// antenna zones (not against the other mains).
func (s *spreadSearch) legalOne(k int, q spreadPose) (layoutBBox, layoutBBox, layoutBBox, bool, bool) {
	c := s.comp(k, q)
	fp, zone, hasZone, ok := s.footprint(k, c)
	if !ok || !s.p.fits(fp, s.p.mains[k].side) {
		return fp, zone, layoutBBox{}, false, false
	}
	b := compBox(c)
	for _, z := range s.zones {
		if apOverlapArea(b, z) > apEps {
			return fp, zone, b, hasZone, false
		}
	}
	return fp, zone, b, hasZone, true
}

type spreadPlaced struct {
	fp, zone, box layoutBBox
	hasZone       bool
	side          int
}

func (s *spreadSearch) clash(a, b spreadPlaced) bool {
	if sameSide(a.side, b.side) && apOverlaps(a.fp, b.fp) {
		return true
	}
	return a.hasZone && apOverlapArea(b.box, a.zone) > apEps || b.hasZone && apOverlapArea(a.box, b.zone) > apEps
}

func (s *spreadSearch) placed(k int, q spreadPose) (spreadPlaced, bool) {
	fp, zone, box, hasZone, ok := s.legalOne(k, q)
	return spreadPlaced{fp: fp, zone: zone, box: box, hasZone: hasZone, side: s.p.mains[k].side}, ok
}

// legal checks a whole configuration.
func (s *spreadSearch) legal(cfg []spreadPose) bool {
	if s.rigid != nil {
		// A group left where it is drawn is as the designer made it, legal or not.
		for k := range cfg {
			if !spreadSamePose(cfg[k], s.cur[k]) && !s.rigidLegal(cfg, k) {
				return false
			}
		}
		return true
	}
	ps := make([]spreadPlaced, len(cfg))
	for k, q := range cfg {
		pl, ok := s.placed(k, q)
		if !ok {
			return false
		}
		for j := 0; j < k; j++ {
			if s.clash(ps[j], pl) {
				return false
			}
		}
		ps[k] = pl
	}
	return true
}

// legalMoved checks only the mains in moved, against the board, blockers, zones
// and every other main: a crowded board as drawn can still be improved one chip
// at a time.
func (s *spreadSearch) legalMoved(cfg []spreadPose, moved ...int) bool {
	for _, k := range moved {
		if s.rigid != nil {
			if !s.rigidLegal(cfg, k) {
				return false
			}
			continue
		}
		pk, ok := s.placed(k, cfg[k])
		if !ok {
			return false
		}
		for j := range cfg {
			if j == k {
				continue
			}
			pj, _ := s.placed(j, cfg[j])
			if s.clash(pk, pj) {
				return false
			}
		}
	}
	return true
}

// centreOf is the bbox centre of main k at q; poseAt is the pose whose bbox centre
// is (cx, cy) at rotation rot.
func (s *spreadSearch) centreOf(k int, q spreadPose) (float64, float64) {
	return compBox(s.comp(k, q)).centre()
}

func (s *spreadSearch) poseAt(k int, cx, cy, rot float64) spreadPose {
	ox, oy := s.centreOf(k, spreadPose{0, 0, rot})
	return spreadPose{round4(cx - ox), round4(cy - oy), rot}
}

func (b layoutBBox) centre() (float64, float64) { return (b.MinX + b.MaxX) / 2, (b.MinY + b.MaxY) / 2 }

// legalise keeps every legal main and moves each illegal one to the nearest legal
// grid place (any allowed rotation, its own first). Larger footprints go first.
func (s *spreadSearch) legalise(cfg []spreadPose) ([]spreadPose, bool) {
	out, stuck := s.legaliseStuck(cfg)
	return out, len(stuck) == 0
}

// legaliseStuck is legalise that carries on past a main with no legal place: it
// returns the mains (plan indices) it could not place, left at their pose in cfg
// and not counted against the others.
func (s *spreadSearch) legaliseStuck(cfg []spreadPose) ([]spreadPose, []int) {
	n := len(cfg)
	var stuck []int
	out := append([]spreadPose(nil), cfg...)
	order := make([]int, n)
	for k := range order {
		order[k] = k
	}
	area := func(k int) float64 { return s.p.W[k] * s.p.H[k] }
	for i := 1; i < n; i++ {
		for j := i; j > 0 && area(order[j]) > area(order[j-1]); j-- {
			order[j], order[j-1] = order[j-1], order[j]
		}
	}
	var done []spreadPlaced
	fitsWith := func(k int, q spreadPose) (spreadPlaced, bool) {
		pl, ok := s.placed(k, q)
		if !ok {
			return pl, false
		}
		for _, d := range done {
			if s.clash(d, pl) {
				return pl, false
			}
		}
		return pl, true
	}
	bd := s.p.board
	step := math.Max(spreadMinStepMil, math.Min(bd.MaxX-bd.MinX, bd.MaxY-bd.MinY)/spreadGridDiv)
	for _, k := range order {
		if pl, ok := fitsWith(k, out[k]); ok {
			done = append(done, pl)
			continue
		}
		tx, ty := s.centreOf(k, out[k])
		bestD := math.Inf(1)
		var best spreadPose
		var bestPl spreadPlaced
		rots := append([]float64{out[k].rot}, s.rots[k]...)
		for ri, rot := range rots {
			if ri > 0 && simAngleDiff(rot, out[k].rot) < simAngEps {
				continue
			}
			for gy := bd.MinY + step/2; gy < bd.MaxY; gy += step {
				for gx := bd.MinX + step/2; gx < bd.MaxX; gx += step {
					d := math.Hypot(gx-tx, gy-ty)
					if d >= bestD-1e-9 {
						continue
					}
					q := s.poseAt(k, gx, gy, rot)
					if pl, ok := fitsWith(k, q); ok {
						bestD, best, bestPl = d, q, pl
					}
				}
			}
		}
		if math.IsInf(bestD, 1) {
			stuck = append(stuck, k)
			continue
		}
		out[k] = best
		done = append(done, bestPl)
	}
	return out, stuck
}

// forceSeed pulls each main toward the parts it connects to (its RF chip toward
// the antenna), pushes overlapping footprints apart and keeps them on the board.
func (s *spreadSearch) forceSeed(cur []spreadPose, antPull [][2]float64) []spreadPose {
	n := len(cur)
	cx, cy := make([]float64, n), make([]float64, n)
	for k, q := range cur {
		cx[k], cy[k] = s.centreOf(k, q)
	}
	bd := s.p.board
	maxW := 1.0
	for k := 0; k < n; k++ {
		maxW = math.Max(maxW, s.p.total(k))
	}
	for it := 0; it < spreadForceSteps; it++ {
		nx, ny := append([]float64(nil), cx...), append([]float64(nil), cy...)
		for k := 0; k < n; k++ {
			fx, fy, wt := 0.0, 0.0, 0.0
			for j := 0; j < n; j++ {
				if w := s.p.wMM[k][j]; w > 0 && j != k {
					fx, fy, wt = fx+w*(cx[j]-cx[k]), fy+w*(cy[j]-cy[k]), wt+w
				}
			}
			for o, w := range s.p.wMO[k] {
				if w > 0 {
					fx, fy, wt = fx+w*(s.p.obst[o][0]-cx[k]), fy+w*(s.p.obst[o][1]-cy[k]), wt+w
				}
			}
			if !math.IsNaN(antPull[k][0]) {
				w := 2 * maxW
				fx, fy, wt = fx+w*(antPull[k][0]-cx[k]), fy+w*(antPull[k][1]-cy[k]), wt+w
			}
			if wt > 0 {
				nx[k] += 0.3 * fx / wt
				ny[k] += 0.3 * fy / wt
			}
		}
		for a := 0; a < n; a++ {
			for b := a + 1; b < n; b++ {
				ox := (s.p.W[a]+s.p.W[b])/2 - math.Abs(nx[a]-nx[b])
				oy := (s.p.H[a]+s.p.H[b])/2 - math.Abs(ny[a]-ny[b])
				if ox <= 0 || oy <= 0 {
					continue
				}
				if ox < oy {
					d := ox / 2
					if nx[a] < nx[b] || nx[a] == nx[b] && a < b {
						d = -d
					}
					nx[a], nx[b] = nx[a]+d, nx[b]-d
				} else {
					d := oy / 2
					if ny[a] < ny[b] || ny[a] == ny[b] && a < b {
						d = -d
					}
					ny[a], ny[b] = ny[a]+d, ny[b]-d
				}
			}
		}
		for k := 0; k < n; k++ {
			hw, hh := math.Min(s.p.W[k], bd.MaxX-bd.MinX)/2, math.Min(s.p.H[k], bd.MaxY-bd.MinY)/2
			nx[k] = math.Max(bd.MinX+hw, math.Min(bd.MaxX-hw, nx[k]))
			ny[k] = math.Max(bd.MinY+hh, math.Min(bd.MaxY-hh, ny[k]))
		}
		cx, cy = nx, ny
	}
	out := make([]spreadPose, n)
	for k := range out {
		out[k] = s.poseAt(k, cx[k], cy[k], cur[k].rot)
	}
	return out
}

func spreadKey(cfg []spreadPose) string {
	var b strings.Builder
	for _, q := range cfg {
		fmt.Fprintf(&b, "%.3f,%.3f,%.0f;", q.x, q.y, simNormDeg(q.rot))
	}
	return b.String()
}

// score evaluates a legal configuration once (cached); ok is false when the
// budget is spent or the pipeline refused it.
func (s *spreadSearch) score(cfg []spreadPose) (spreadEval, bool) {
	key := spreadKey(cfg)
	if e, hit := s.cache[key]; hit {
		return e, true
	}
	if s.used >= s.budget {
		return spreadEval{}, false
	}
	s.used++
	res, err := s.eval(cfg)
	if err != nil {
		return spreadEval{}, false
	}
	sc, _ := spreadScore(res, s.rf)
	if spreadCountsOf(res).worseThan(s.base) {
		sc = math.Inf(1) // adds a problem: never taken, whatever it saves
		s.rejected++
		if res.Metrics.Unplaced > s.base.unplaced {
			s.lost++
		}
	}
	// Probe: when the first tries after the seeds all lose parts, re-planning
	// around a moved chip cannot work on this board; leave the time to the rigid pass.
	if s.mode == spreadModeProbe && s.probeFrom > 0 && s.used-s.probeFrom == spreadProbeTries && s.lost == spreadProbeTries {
		s.budget = s.used
	}
	e := spreadEval{res: res, score: sc}
	s.cache[key] = e
	if !math.IsInf(sc, 1) && (s.repair || res.Metrics.Crossings <= s.base.crossings) && (s.pick == nil || sc < s.pickE.score-1e-9) {
		s.pick, s.pickE = append([]spreadPose(nil), cfg...), e
	}
	return e, true
}

// run searches from the current configuration cur (whose result is base) and
// returns the best configuration and its evaluation.
//
// An illegal current configuration (overlapping chips, a module off the edge) is
// no candidate: any legal one beats it.
func (s *spreadSearch) run(cur []spreadPose, base spreadEval, seed1 []spreadPose, antPull [][2]float64) ([]spreadPose, spreadEval) {
	best, bestE := cur, base
	type start struct {
		cfg []spreadPose
		e   spreadEval
	}
	starts := []start{{cur, base}}
	seeds := [][]spreadPose{seed1, cur, s.forceSeed(cur, antPull)}
	if s.rigid != nil {
		seeds = nil // packed and force layouts break every group on a dense board
	}
	for _, sd := range seeds {
		if sd == nil {
			continue
		}
		l, ok := s.legalise(sd)
		if !ok || !s.legal(l) {
			continue
		}
		e, ok := s.score(l)
		if !ok {
			continue
		}
		s.found = true
		if math.IsInf(e.score, 1) {
			continue // a seed that adds problems is no start for annealing
		}
		dup := false
		for _, st := range starts {
			dup = dup || spreadKey(st.cfg) == spreadKey(l)
		}
		if !dup {
			starts = append(starts, start{l, e})
		}
		if e.score < bestE.score-1e-9 {
			best, bestE = l, e
		}
	}
	s.probeFrom, s.lost = s.used, 0
	// Anneal from every start in turn (best first), sharing what is left of the budget.
	for a := 1; a < len(starts); a++ {
		for b := a; b > 0 && starts[b].e.score < starts[b-1].e.score; b-- {
			starts[b], starts[b-1] = starts[b-1], starts[b]
		}
	}
	for i, st := range starts {
		limit := s.used + (s.budget-s.used)/(len(starts)-i)
		if c, e := s.anneal(st.cfg, st.e, limit); e.score < bestE.score-1e-9 {
			best, bestE = c, e
		}
	}
	return best, bestE
}

// anneal improves one start until s.used reaches limit and returns the best it saw.
func (s *spreadSearch) anneal(start []spreadPose, startE spreadEval, limit int) ([]spreadPose, spreadEval) {
	n := len(start)
	bd := s.p.board
	step0 := math.Min(bd.MaxX-bd.MinX, bd.MaxY-bd.MinY) / 8
	step := step0
	best, bestE := start, startE
	state, stateE := append([]spreadPose(nil), start...), startE
	t0 := math.Max(1, 0.02*startE.score)
	first := s.used
	attempts, stall := 0, 0
	maxAttempts := spreadAttemptsFactor * max(1, limit-first)
	for s.used < limit && attempts < maxAttempts {
		attempts++
		cand := append([]spreadPose(nil), state...)
		k := s.intn(n)
		moved := []int{k}
		switch r := s.float(); {
		case r < 0.5 || n == 1 && r < 0.75:
			a, l := 2*math.Pi*s.float(), step*(0.25+s.float())
			cand[k].x = round4(cand[k].x + l*math.Cos(a))
			cand[k].y = round4(cand[k].y + l*math.Sin(a))
		case r < 0.75 || n == 1:
			if len(s.rots[k]) < 2 {
				continue
			}
			cx, cy := s.centreOf(k, cand[k])
			rot := s.rots[k][s.intn(len(s.rots[k]))]
			if simAngleDiff(rot, cand[k].rot) < simAngEps {
				continue
			}
			cand[k] = s.poseAt(k, cx, cy, rot) // turn in place
		default:
			j := s.intn(n - 1)
			if j >= k {
				j++
			}
			ax, ay := s.centreOf(k, cand[k])
			bx, by := s.centreOf(j, cand[j])
			cand[k] = s.poseAt(k, bx, by, cand[k].rot)
			cand[j] = s.poseAt(j, ax, ay, cand[j].rot)
			moved = append(moved, j)
		}
		narrow := func() {
			// Narrow the step; at the floor, restart wide from the best (a new basin).
			step, stall = step/2, 0
			if step < spreadMinStepMil {
				step = step0
			}
			state, stateE = append([]spreadPose(nil), best...), bestE
		}
		if !s.legalMoved(cand, moved...) {
			if stall++; stall >= 4*spreadStall {
				narrow()
			}
			continue
		}
		e, ok := s.score(cand)
		if !ok {
			break
		}
		s.found = s.found || s.legal(cand)
		temp := t0 * math.Pow(1e-4, float64(s.used-first)/float64(max(1, limit-first)))
		if e.score < stateE.score || s.float() < math.Exp(-(e.score-stateE.score)/temp) {
			state, stateE = cand, e
		}
		if e.score < bestE.score-1e-9 {
			best, bestE, stall = cand, e, 0
		} else if stall++; stall >= spreadStall {
			narrow()
		}
	}
	return best, bestE
}

// simSpreadSearch is the --spread entry: the poses of the spreadable mains keyed
// by posed index (nil: they stay), the summary and any issue to report.
func simSpreadSearch(ap, posed []apComp, opt apOptions, pre apPlanInfo, movable map[int]bool, lockedRoute []bool, poly [][2]float64,
	rf rfCtx, base *lsResult, mode spreadMode, eval func(map[int]spreadPose) (*lsResult, error)) (map[int]spreadPose, *lsSpreadSummary, []lsIssue) {
	baseScore, baseSum := spreadScore(base, rf)
	sum := &lsSpreadSummary{Before: baseSum, After: baseSum, Evaluations: 1}
	// A main with no legal place anywhere (the board as drawn is too crowded)
	// stays where it is as an obstacle and the others are spread around it.
	pinned := map[int]bool{}
	var p *spreadPlan
	var s *spreadSearch
	var cur, seed1 []spreadPose
	var antPull [][2]float64
	for {
		var info spreadInfo
		var extra []lsIssue
		p, info, extra = spreadSetup(posed, opt, pre, movable, lockedRoute, poly, pinned)
		sum.Mains, sum.Skipped = info.mains, info.skipped
		if p == nil {
			sum.Outcome = info.outcome
			if info.outcome == spreadOutcomeNoFit && spreadMainOverlaps(base) > 0 {
				extra = spreadNoFit(true)
			}
			return nil, sum, extra
		}
		s, cur, seed1, antPull = newSpreadSearch(ap, posed, opt, pre, p, rf)
		if mode == spreadModeRigid {
			break // nothing to pin: a group that cannot move stays as drawn
		}
		_, stuck := s.legaliseStuck(cur)
		if len(stuck) == 0 {
			break
		}
		for _, k := range stuck {
			pinned[p.mains[k].idx] = true
		}
	}
	// Only mains that move are posed, in the search and in the answer alike: a
	// posed main frees its satellites, so posing an unchanged one would score a
	// re-planned neighbourhood the answer never delivers.
	s.cur, s.mode = cur, mode
	if mode == spreadModeRigid {
		s.rigid = newSpreadRigid(s, posed, cur)
	}
	s.base = spreadCountsOf(base)
	s.repair = spreadMainOverlaps(base) > 0
	s.eval = func(cfg []spreadPose) (*lsResult, error) { return eval(s.moved(cfg)) }
	baseE := spreadEval{res: base, score: baseScore}
	s.cache[spreadKey(cur)] = baseE
	s.run(cur, baseE, seed1, antPull)
	best, bestE := s.pick, s.pickE // the best candidate that adds no problem, crossings included
	sum.Evaluations, sum.Rejected = s.used, s.rejected
	if !s.found && spreadMainOverlaps(base) > 0 {
		sum.Outcome = spreadOutcomeNoFit
		return nil, sum, spreadNoFit(true) // overlapping chips and no legal place for them
	}
	if best == nil || !s.gainEnough(baseScore, bestE.score, spreadCountsOf(bestE.res)) || len(s.moved(best)) == 0 {
		sum.Outcome = spreadOutcomeNoBetter
		if best != nil && len(s.moved(best)) > 0 && bestE.score < baseScore {
			_, b := spreadScore(bestE.res, rf)
			sum.Best = &b
		}
		return nil, sum, []lsIssue{{Severity: "P3", Message: spreadNoBetterMessage, Fix: "the chips are already placed better than any spread found; move them by hand if needed"}}
	}
	_, sum.After = spreadScore(bestE.res, rf)
	sum.Improved, sum.Outcome = true, spreadOutcomeImproved
	return s.moved(best), sum, nil
}

// gainEnough reports whether a candidate is worth moving parts for. Repairing
// overlapping chips needs no minimum. Otherwise the candidate must remove a P1 or
// unplaced part, cut crossings or P2 by spreadMinGain of the board's count, or
// lower the score by at least spreadMinGain of it: a smaller gain is not worth
// moving every chip and clearing its routing (a sample board: 16 parts moved for
// 1.6% of airwire, nothing else).
func (s *spreadSearch) gainEnough(baseScore, score float64, got spreadCounts) bool {
	return spreadMeaningful(baseScore, score, s.base, got, s.repair)
}

// spreadMeaningful is the gainEnough rule on plain numbers, so the final result
// of a spread can be held to it as well as the search's own evaluation.
func spreadMeaningful(baseScore, score float64, base, got spreadCounts, repair bool) bool {
	if score > baseScore-1e-6 {
		return false
	}
	if repair {
		return true
	}
	// A serious problem gone (P1, an unplaced part) always counts. Crossings and P2
	// count when they fall by spreadMinGain of what the board had (at least one):
	// on a dense board a handful fewer is noise next to the parts it moves
	// (C3: 138 parts for 5 of 2024 crossings; RK3568-2: 33 parts for 2 of 8266).
	if got.p1 < base.p1 || got.unplaced < base.unplaced {
		return true
	}
	if spreadFellEnough(base.crossings, got.crossings) || spreadFellEnough(base.p2, got.p2) {
		return true
	}
	return score <= baseScore*(1-spreadMinGain)
}

// spreadFellEnough reports whether a count fell from was to now by at least
// spreadMinGain of was, and by at least one.
func spreadFellEnough(was, now int) bool {
	return now < was && float64(was-now) >= math.Max(1, float64(was)*spreadMinGain)
}

// newSpreadSearch sets up the search over plan p: the current poses, the packed
// seed, the allowed rotations, the antenna zones and the pull of each RF chip
// toward its antenna.
func newSpreadSearch(ap, posed []apComp, opt apOptions, pre apPlanInfo, p *spreadPlan, rf rfCtx) (*spreadSearch, []spreadPose, []spreadPose, [][2]float64) {
	seedPos, _, packed := p.packSeed()
	s := &spreadSearch{p: p, ap: ap, rf: rf, budget: spreadBudget(len(ap)), used: 1, cache: map[string]spreadEval{}, rng: spreadSeed}
	n := len(p.mains)
	s.rots = make([][]float64, n)
	cur := make([]spreadPose, n)
	var seed1 []spreadPose
	if packed {
		seed1 = make([]spreadPose, n)
	}
	antPull := make([][2]float64, n)
	for k, m := range p.mains {
		c := posed[m.idx]
		r0 := simNormDeg(c.rotation)
		cur[k] = spreadPose{c.x, c.y, r0}
		if packed {
			seed1[k] = spreadPose{seedPos[k][0], seedPos[k][1], r0}
		}
		for d := 0.0; d < 360; d += 90 {
			s.rots[k] = append(s.rots[k], simNormDeg(r0+d))
		}
		antPull[k] = [2]float64{math.NaN(), math.NaN()}
	}
	// Fixed antennas: their zones block the mains, and the chip of a chain is pulled to its antenna.
	for i, c := range posed {
		if !isAntennaComp(c) || !c.hasBBox {
			continue
		}
		box := compBox(c)
		chip, has := pre.AntChip[i]
		tx, ty := box.centre()
		if has {
			tx, ty = posed[chip].bboxCenter()
			for k, m := range p.mains {
				if m.idx == chip {
					antPull[k][0], antPull[k][1] = box.centre()
				}
			}
		} else if opt.board != nil {
			tx, ty = opt.board.centre()
		}
		s.zones = append(s.zones, rfAntennaZone(box, tx, ty))
	}
	return s, cur, seed1, antPull
}
