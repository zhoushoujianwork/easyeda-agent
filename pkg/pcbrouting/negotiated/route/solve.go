package route

import (
	"math"
	"math/rand"
	"time"
)

// Options tune the search. Zero values are replaced by defaults.
type Options struct {
	RetryCorridor bool // retry failed local solves with shared clearance history

	Blocked   []bool  // fixed-copper exclusions from BlockedPairs, in problem order
	Iters     int     // negotiation iterations
	ViaCost   float64 // cost of a via in grid steps
	LayerCost [NL]float64
	PresInit  float64 // present-sharing factor after the first iteration
	PresGrow  float64 // multiplier per iteration
	PresCap   float64
	HistGain  float64 // history added to every overused cell per iteration
	RipRounds int     // rip-up & reroute rounds after legalisation
	Seed      int64   // 0 keeps input order
	Margin    int     // search window margin around a net's pads, in cells (0 = whole board)
	// Audit looks at the current routes and names nets that must stay off BanLayers
	// (they cut a power plane there). The solver bans those layers for the named nets
	// and reroutes them while the others can still make room. A net named again after
	// it was banned is given up.
	Audit func(outs []NetOut) []string
	// AuditLayers 指定每条网络影响的铜皮层，优先于 Audit。
	AuditLayers func([]NetOut) map[string]uint8
	BanLayers   uint8
	Deadline    time.Time // stop negotiating and ripping after this; the best legal state so far is returned
	Log         func(format string, a ...any)
}

func (o *Options) defaults() {
	if o.Iters == 0 {
		o.Iters = 35
	}
	if o.ViaCost == 0 {
		o.ViaCost = 60
	}
	if o.LayerCost == [NL]float64{} {
		o.LayerCost = [NL]float64{1, 1, 1.5}
	}
	if o.PresInit == 0 {
		o.PresInit = 0.5
	}
	if o.PresGrow == 0 {
		o.PresGrow = 1.5
	}
	if o.PresCap == 0 {
		o.PresCap = 2000
	}
	if o.HistGain == 0 {
		o.HistGain = 1
	}
	if o.Log == nil {
		o.Log = func(string, ...any) {}
	}
}

// Step is one grid cell of a routed path.
type Step struct {
	C int32
	L int8
}

// NetOut is the result for one net. Paths run from the newly reached pad back to the tree.
type NetOut struct {
	Name   string
	Failed bool
	Paths  [][]Step
	Vias   []int32
}

type Stats struct {
	PriorityTried bool // tried reserving earlier routes on the first negotiation pass
	TimedOut      bool
	Iterations    int
	SoftConflict  int // nets still in conflict when negotiation stopped
	Unrouted      int
}

type netState struct {
	potential []float32

	cells  []int32
	lays   []int8
	starts []int // path start offsets into cells
	vias   []int32
	banVia []int32 // cells this net may not drop a via on (they gave overlapping own vias before)
	ban    uint8   // layers this net may not run tracks on
	dead   bool    // given up: stays unrouted
	failed bool
	fT     [NL][]int32
	fV     []int32
}

type hnode struct {
	f float32
	s int32
}

type solver struct {
	p                *Problem
	o                Options
	n                int
	to               [NL][]uint16
	vo               []uint16
	ht               [NL][]float32
	hv               []float32
	po               [NL][]int16
	nets             []netState
	rtt2, rtv2, rvv2 int

	g     []float32
	prev  []int32
	stamp []int32
	cur   int32
	mark  []int32
	mcur  int32
	heap  []hnode

	intree [NL][]bool
	istgt  [NL][]int16
	tree   []Step
	hard   bool
	pen    float64
}

var dx8 = [8]int{1, 1, 0, -1, -1, -1, 0, 1}
var dy8 = [8]int{0, 1, 1, 1, 0, -1, -1, -1}

func (s *solver) push(f float32, st int32) {
	s.heap = append(s.heap, hnode{f, st})
	i := len(s.heap) - 1
	for i > 0 {
		p := (i - 1) / 2
		if s.heap[p].f <= f {
			break
		}
		s.heap[i] = s.heap[p]
		i = p
	}
	s.heap[i] = hnode{f, st}
}

func (s *solver) pop() hnode {
	h := s.heap
	t := h[0]
	x := h[len(h)-1]
	h = h[:len(h)-1]
	n := len(h)
	i := 0
	for {
		c := 2*i + 1
		if c >= n {
			break
		}
		if c+1 < n && h[c+1].f < h[c].f {
			c++
		}
		if h[c].f >= x.f {
			break
		}
		h[i] = h[c]
		i = c
	}
	if n > 0 {
		h[i] = x
	}
	s.heap = h
	return t
}

func (s *solver) disc(c int32, r2 int, list *[]int32) {
	nx, ny := s.p.NX, s.p.NY
	x, y := int(c)%nx, int(c)/nx
	r := int(math.Sqrt(float64(r2))) + 1
	for dy := -r; dy <= r; dy++ {
		yy := y + dy
		if yy < 0 || yy >= ny {
			continue
		}
		for dx := -r; dx <= r; dx++ {
			if dx*dx+dy*dy > r2 {
				continue
			}
			xx := x + dx
			if xx < 0 || xx >= nx {
				continue
			}
			k := int32(yy*nx + xx)
			if s.mark[k] == s.mcur {
				continue
			}
			s.mark[k] = s.mcur
			*list = append(*list, k)
		}
	}
}

// occupy adds (+1) or removes (-1) the clearance footprint of a net.
// Cells inside the net's own pads carry no new copper and are skipped.
func (s *solver) occupy(id int, sign int) {
	t := &s.nets[id]
	if sign > 0 {
		for l := 0; l < NL; l++ {
			t.fT[l] = t.fT[l][:0]
			s.mcur++
			for i, c := range t.cells {
				if int(t.lays[i]) == l && s.po[l][c] == 0 {
					s.disc(c, s.rtt2, &t.fT[l])
				}
			}
			for _, v := range t.vias {
				s.disc(v, s.rtv2, &t.fT[l])
			}
			for _, k := range t.fT[l] {
				s.to[l][k]++
			}
		}
		t.fV = t.fV[:0]
		s.mcur++
		for i, c := range t.cells {
			if s.po[t.lays[i]][c] == 0 {
				s.disc(c, s.rtv2, &t.fV)
			}
		}
		for _, v := range t.vias {
			s.disc(v, s.rvv2, &t.fV)
		}
		for _, k := range t.fV {
			s.vo[k]++
		}
		return
	}
	for l := 0; l < NL; l++ {
		for _, k := range t.fT[l] {
			s.to[l][k]--
		}
		t.fT[l] = t.fT[l][:0]
	}
	for _, k := range t.fV {
		s.vo[k]--
	}
	t.fV = t.fV[:0]
}

// conflicts counts overused cells of a net; its footprint must be removed first.
func (s *solver) conflicts(id int, addHist bool) int {
	t := &s.nets[id]
	n := 0
	for i, c := range t.cells {
		l := t.lays[i]
		if s.to[l][c] != 0 && s.po[l][c] == 0 {
			n++
			if addHist {
				s.ht[l][c] += float32(s.o.HistGain)
			}
		}
	}
	for _, v := range t.vias {
		if s.vo[v] != 0 {
			n++
			if addHist {
				s.hv[v] += float32(s.o.HistGain)
			}
		}
	}
	return n
}

// 使用移除前的去重列表和移除后的占用计数，避免把自身的线距算成竞争。
func (s *solver) recordCorridor(tracks [NL][]int32, vias []int32) {
	for l, cells := range tracks {
		for _, c := range cells {
			if s.to[l][c] != 0 {
				s.ht[l][c] += float32(s.o.HistGain)
			}
		}
	}
	for _, c := range vias {
		if s.vo[c] != 0 {
			s.hv[c] += float32(s.o.HistGain)
		}
	}
}

func (s *solver) clear(id int) {
	t := &s.nets[id]
	t.cells, t.lays, t.starts, t.vias = t.cells[:0], t.lays[:0], t.starts[:0], t.vias[:0]
	t.failed = true
}

func (s *solver) tadd(c int32, l int) {
	if s.intree[l][c] {
		return
	}
	s.intree[l][c] = true
	s.tree = append(s.tree, Step{c, int8(l)})
}

// nearOwnVia reports whether a via at c would overlap a via the net already has
// (an earlier branch or a fanout) without being that same via.
func (s *solver) nearOwnVia(t *netState, in *NetIn, c int32) bool {
	nx := int32(s.p.NX)
	x, y := int(c%nx), int(c/nx)
	near := func(v int32) bool {
		dx, dy := int(v%nx)-x, int(v/nx)-y
		d := dx*dx + dy*dy
		return d != 0 && d <= s.rvv2
	}
	for _, v := range t.vias {
		if near(v) {
			return true
		}
	}
	for _, v := range t.banVia {
		if v == c {
			return true
		}
	}
	for _, f := range in.Fan {
		if near(s.p.Cell(f.Via[0], f.Via[1])) {
			return true
		}
	}
	return false
}

// routeNet routes the net and makes sure no two of its own vias overlap. The search
// only knows the vias of earlier branches, so one path changing layer twice within a
// via's width slips through; when that happens the later via's cell is banned for this
// net and the net is routed again.
func (s *solver) routeNet(id int) bool {
	t := &s.nets[id]
	nx := int32(s.p.NX)
	for try := 0; ; try++ {
		failed := s.routeOnce(id)
		if failed || try == 4 {
			return failed
		}
		clash := int32(-1)
	scan:
		for i := range t.vias {
			for j := i + 1; j < len(t.vias); j++ {
				dx, dy := int(t.vias[i]%nx-t.vias[j]%nx), int(t.vias[i]/nx-t.vias[j]/nx)
				if d := dx*dx + dy*dy; d != 0 && d <= s.rvv2 {
					clash = t.vias[j]
					break scan
				}
			}
		}
		if clash < 0 {
			return false
		}
		t.banVia = append(t.banVia, clash)
	}
}

// routeOnce builds the net's tree pad by pad. It returns true when a pad could not be reached.
func (s *solver) routeOnce(id int) bool {
	p := s.p
	in := &p.Nets[id]
	t := &s.nets[id]
	nid := int16(id + 1)
	nx, ny, N := p.NX, p.NY, s.n
	t.cells, t.lays, t.starts, t.vias = t.cells[:0], t.lays[:0], t.starts[:0], t.vias[:0]
	t.failed = false
	if len(in.Pads) < 2 {
		return false
	}
	if t.dead {
		t.failed = true
		return true
	}
	for _, st := range s.tree {
		s.intree[st.L][st.C] = false
	}
	s.tree = s.tree[:0]
	done := make([]bool, len(in.Pads))
	done[0] = true
	addPad := func(k int) {
		pd := &in.Pads[k]
		for i, c := range pd.Cells {
			for l := 0; l < NL; l++ {
				if pd.Masks[i]>>l&1 == 1 {
					s.tadd(c, l)
				}
			}
		}
	}
	addPad(0)
	// search window around all pads of the net
	wx0, wy0, wx1, wy1 := 0, 0, nx-1, ny-1
	if s.o.Margin > 0 {
		wx0, wy0, wx1, wy1 = nx, ny, 0, 0
		for _, pd := range in.Pads {
			for _, c := range pd.Cells {
				x, y := int(c)%nx, int(c)/nx
				wx0, wx1, wy0, wy1 = min(wx0, x), max(wx1, x), min(wy0, y), max(wy1, y)
			}
		}
	}
	remaining := len(in.Pads) - 1
	var tgtCells []Step
	for remaining > 0 {
		for _, st := range tgtCells {
			s.istgt[st.L][st.C] = 0
		}
		tgtCells = tgtCells[:0]
		bx0, by0, bx1, by1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for k := range in.Pads {
			if done[k] {
				continue
			}
			pd := &in.Pads[k]
			for i, c := range pd.Cells {
				for l := 0; l < NL; l++ {
					if pd.Masks[i]>>l&1 == 1 {
						s.istgt[l][c] = int16(k + 1)
						tgtCells = append(tgtCells, Step{c, int8(l)})
					}
				}
				x, y := float64(int(c)%nx), float64(int(c)/nx)
				bx0, bx1, by0, by1 = math.Min(bx0, x), math.Max(bx1, x), math.Min(by0, y), math.Max(by1, y)
			}
		}
		heur := func(x, y, l int) float32 {
			if t.potential != nil {
				return t.potential[l*N+y*nx+x]
			}
			dx := math.Max(math.Max(bx0-float64(x), float64(x)-bx1), 0)
			dy := math.Max(math.Max(by0-float64(y), float64(y)-by1), 0)
			return float32(math.Max(dx, dy) + 0.4142*math.Min(dx, dy))
		}
		goal := int32(-1)
		margins := []int{s.o.Margin, s.o.Margin * 4, 0}
		if s.o.Margin == 0 {
			margins = []int{0}
		}
		for _, mg := range margins {
			x0, y0, x1, y1 := 0, 0, nx-1, ny-1
			if mg > 0 {
				x0, y0, x1, y1 = max(0, wx0-mg), max(0, wy0-mg), min(nx-1, wx1+mg), min(ny-1, wy1+mg)
			}
			s.cur++
			s.heap = s.heap[:0]
			for _, st := range s.tree {
				si := (int32(st.L)*int32(N)+st.C)*9 + 8
				s.g[si], s.stamp[si], s.prev[si] = 0, s.cur, -1
				s.push(heur(int(st.C)%nx, int(st.C)/nx, int(st.L)), si)
			}
			for len(s.heap) > 0 {
				h := s.pop()
				st := h.s
				d := int(st % 9)
				lc := st / 9
				l := int(lc) / N
				c := lc % int32(N)
				g := s.g[st]
				x, y := int(c)%nx, int(c)/nx
				if h.f > g+heur(x, y, l)+1e-3 {
					continue
				}
				if s.istgt[l][c] != 0 {
					goal = st
					break
				}
				for k := 0; k < 8 && t.ban>>l&1 == 0; k++ {
					turn := 0
					if d < 8 {
						turn = k - d
						if turn < 0 {
							turn = -turn
						}
						if turn > 4 {
							turn = 8 - turn
						}
						if turn > 2 {
							continue
						}
					}
					a, b := x+dx8[k], y+dy8[k]
					if a < x0 || a > x1 || b < y0 || b > y1 {
						continue
					}
					c2 := int32(b*nx + a)
					if o := p.St[l][c2]; o != 0 && o != nid {
						continue
					}
					if s.hard && s.to[l][c2] != 0 && s.po[l][c2] != nid {
						continue
					}
					diag := dx8[k] != 0 && dy8[k] != 0
					if diag {
						o1, o2 := p.St[l][y*nx+a], p.St[l][b*nx+x]
						if (o1 != 0 && o1 != nid) || (o2 != 0 && o2 != nid) {
							continue
						}
					}
					step := 1.0
					if diag {
						step = 1.4142
					}
					cost := step * s.o.LayerCost[l] * (1 + float64(s.ht[l][c2])) * (1 + s.pen*float64(s.to[l][c2]))
					if guide := in.guide[l]; guide != nil && !guide[c2] {
						cost *= 1.5
					}
					switch turn {
					case 1:
						cost += 1.5
					case 2:
						cost += 4
					}
					ng := g + float32(cost)
					s2 := (int32(l)*int32(N)+c2)*9 + int32(k)
					if s.stamp[s2] != s.cur || ng < s.g[s2] {
						s.stamp[s2], s.g[s2], s.prev[s2] = s.cur, ng, st
						s.push(ng+heur(a, b, l), s2)
					}
				}
				if o := p.Sv[c]; (o == 0 || o == nid) && !(s.hard && s.vo[c] != 0) && !s.nearOwnVia(t, in, c) {
					for l2 := 0; l2 < NL; l2++ {
						if l2 == l || t.ban>>l2&1 == 1 {
							continue
						}
						if o2 := p.St[l2][c]; o2 != 0 && o2 != nid {
							continue
						}
						if s.hard && s.to[l2][c] != 0 && s.po[l2][c] != nid {
							continue
						}
						ng := g + float32(s.o.ViaCost*(1+float64(s.hv[c]))*(1+s.pen*float64(s.vo[c])))
						s2 := (int32(l2)*int32(N)+c)*9 + 8
						if s.stamp[s2] != s.cur || ng < s.g[s2] {
							s.stamp[s2], s.g[s2], s.prev[s2] = s.cur, ng, st
							s.push(ng+heur(x, y, l2), s2)
						}
					}
				}
			}
			if goal >= 0 {
				break
			}
		}
		if goal < 0 {
			t.failed = true
			break
		}
		gl := int(goal/9) / N
		gc := (goal / 9) % int32(N)
		k := int(s.istgt[gl][gc]) - 1
		done[k] = true
		remaining--
		t.starts = append(t.starts, len(t.cells))
		pc, pl := int32(-1), -1
		for st := goal; st >= 0; st = s.prev[st] {
			lc := st / 9
			l := int(lc) / N
			c := lc % int32(N)
			if c == pc && l != pl {
				t.vias = append(t.vias, c)
			}
			if !(c == pc && l == pl) {
				t.cells = append(t.cells, c)
				t.lays = append(t.lays, int8(l))
			}
			s.tadd(c, l)
			pc, pl = c, l
		}
		addPad(k)
	}
	for _, st := range tgtCells {
		s.istgt[st.L][st.C] = 0
	}
	return t.failed
}

type strategy int

const (
	standard strategy = iota
	sharedClearance
	priorityLanes
)

// Solve routes every net of the problem.
func Solve(p *Problem, o Options) ([]NetOut, Stats) {
	o.defaults()
	out, st := solve(p, o, standard)
	if !o.RetryCorridor || o.Audit != nil || o.AuditLayers != nil {
		return out, st
	}
	// 依次重试共享间距和优先占道。只在上一次仍有缺线时启动，沿用同一截止时间。
	for _, pass := range []strategy{sharedClearance, priorityLanes} {
		if st.Unrouted == 0 || st.TimedOut || (!o.Deadline.IsZero() && !time.Now().Before(o.Deadline)) {
			break
		}
		priority := pass == priorityLanes
		if priority && !pairedSplice(p) {
			break
		}
		alt, next := solve(p, o, pass)
		next.Iterations += st.Iterations
		if next.Unrouted < st.Unrouted {
			out, st = alt, next
		} else {
			st.Iterations, st.TimedOut = next.Iterations, next.TimedOut
		}
		st.PriorityTried = priority
	}
	return out, st
}

func solve(p *Problem, o Options, mode strategy) ([]NetOut, Stats) {
	r := p.Rules
	N := p.NX * p.NY
	s := &solver{p: p, o: o, n: N}
	sq := func(v float64) int { return int(math.Floor(v*v - 1e-6)) }
	s.rtt2 = sq((r.Width + r.ClrTT) / r.Grid)
	s.rtv2 = sq((r.Width/2 + r.ViaD/2 + r.Clr) / r.Grid)
	s.rvv2 = sq((r.ViaD + r.Clr) / r.Grid)
	for l := 0; l < NL; l++ {
		s.to[l] = make([]uint16, N)
		s.ht[l] = make([]float32, N)
		s.po[l] = make([]int16, N)
		s.intree[l] = make([]bool, N)
		s.istgt[l] = make([]int16, N)
	}
	s.vo = make([]uint16, N)
	s.hv = make([]float32, N)
	s.mark = make([]int32, N)
	ns := NL * N * 9
	s.g = make([]float32, ns)
	s.prev = make([]int32, ns)
	s.stamp = make([]int32, ns)
	nn := len(p.Nets)
	s.nets = make([]netState, nn)
	for i, in := range p.Nets {
		if len(o.Blocked) == nn {
			s.nets[i].dead = o.Blocked[i]
		}
		for _, pd := range in.Pads {
			if pd.Virtual {
				continue
			}
			for k, c := range pd.Cells {
				for l := 0; l < NL; l++ {
					if pd.Masks[k]>>l&1 == 1 {
						s.po[l][c] = int16(i + 1)
					}
				}
			}
		}
	}
	order := make([]int, nn)
	for i := range order {
		order[i] = i
	}
	if o.Seed != 0 {
		rand.New(rand.NewSource(o.Seed)).Shuffle(nn, func(i, j int) { order[i], order[j] = order[j], order[i] })
	}
	var st Stats
	mkOut := func(i int, cells []int32, lays []int8, starts []int, vias []int32, failed bool) NetOut {
		no := NetOut{Name: p.Nets[i].Name, Failed: failed, Vias: vias}
		for k, a := range starts {
			e := len(cells)
			if k+1 < len(starts) {
				e = starts[k+1]
			}
			path := make([]Step, 0, e-a)
			for j := a; j < e; j++ {
				path = append(path, Step{cells[j], lays[j]})
			}
			no.Paths = append(no.Paths, path)
		}
		return no
	}
	// audit bans the plane layers for the nets the callback names and returns their indices
	audit := func() []int {
		if (o.Audit == nil && o.AuditLayers == nil) || o.BanLayers == 0 {
			return nil
		}
		outs := make([]NetOut, nn)
		for i := range s.nets {
			t := &s.nets[i]
			outs[i] = mkOut(i, t.cells, t.lays, t.starts, t.vias, t.failed)
		}
		var masks map[string]uint8
		if o.AuditLayers != nil {
			masks = o.AuditLayers(outs)
		} else {
			masks = map[string]uint8{}
			for _, name := range o.Audit(outs) {
				masks[name] = o.BanLayers
			}
		}
		var hit []int
		for i, in := range p.Nets {
			mask := masks[in.Name] & o.BanLayers
			if mask == 0 {
				continue
			}
			t := &s.nets[i]
			if t.ban&mask == mask {
				// 已禁走该层仍有切断，可能是过孔。退回原来的全层限制。
				if t.ban == o.BanLayers {
					t.dead = true
				}
				mask = o.BanLayers
			}
			t.ban |= mask
			hit = append(hit, i)
		}
		if len(hit) > 0 {
			o.Log("audit: %d net(s) taken off the plane layers", len(hit))
		}
		return hit
	}
	// --- negotiation
	late := func() bool { return !o.Deadline.IsZero() && time.Now().After(o.Deadline) }
	for it := 0; it < o.Iters; it++ {
		if it > 0 && late() {
			st.TimedOut = true
			break
		}
		st.Iterations = it + 1
		s.pen = 0
		if mode == priorityLanes && it == 0 {
			// 首轮就对先走网络的线距和过孔范围加价，允许必要的临时冲突。
			s.pen = 8
		}
		if it > 0 {
			s.pen = math.Min(o.PresCap, o.PresInit*math.Pow(o.PresGrow, float64(it-1)))
		}
		nfail := 0
		for _, i := range order {
			if it > 0 {
				s.occupy(i, -1)
				if !s.nets[i].failed && s.conflicts(i, false) == 0 {
					s.occupy(i, 1)
					continue
				}
			}
			if mode == priorityLanes && it == 0 {
				if !late() {
					s.nets[i].potential = s.potential(i)
				}
				if late() {
					// 不把半轮试算当成合法方案，交还上一轮结果。
					return nil, Stats{TimedOut: true, Iterations: st.Iterations, Unrouted: nn}
				}
			}
			if s.routeNet(i) && !s.nets[i].dead {
				nfail++
			}
			s.occupy(i, 1)
		}
		nconf, cells := 0, 0
		for i := 0; i < nn; i++ {
			tracks, vias := s.nets[i].fT, s.nets[i].fV
			s.occupy(i, -1)
			if c := s.conflicts(i, mode == standard); c > 0 {
				if mode != standard {
					s.recordCorridor(tracks, vias)
				}
				nconf++
				cells += c
			}
			s.occupy(i, 1)
		}
		o.Log("it %d pen %.2f fail %d conflict-nets %d cells %d", it, s.pen, nfail, nconf, cells)
		st.SoftConflict = nconf
		// With no route on the first pass and only two-terminal nets,
		// there is no competing copper to negotiate or rip up. Let the
		// caller widen the movable set instead of retrying the same grid.
		if it == 0 && nn > 0 && nfail == nn && nconf == 0 && !late() {
			empty := true
			for i, net := range p.Nets {
				if len(net.Pads) != 2 || len(s.nets[i].cells) != 0 || len(s.nets[i].banVia) != 0 {
					empty = false
					break
				}
			}
			if empty {
				out := make([]NetOut, nn)
				for i := range out {
					out[i] = NetOut{Name: p.Nets[i].Name, Failed: true}
				}
				st.Unrouted = nn
				return out, st
			}
		}
		done := nfail == 0 && nconf == 0
		if done { // while nets still overlap the routes are too unsettled to blame anyone
			if hit := audit(); len(hit) > 0 {
				for _, i := range hit {
					s.nets[i].failed = true // rerouted next iteration, the others negotiate around it
				}
				done = false
			}
		}
		if done {
			break
		}
	}
	if st.SoftConflict > 0 {
		s.logHotspots()
	}
	// --- legalise: drop the worst offenders until what is left is clean
	for {
		worst, wc := -1, 0
		for i := 0; i < nn; i++ {
			if len(s.nets[i].cells) == 0 {
				continue
			}
			s.occupy(i, -1)
			c := s.conflicts(i, false)
			s.occupy(i, 1)
			if c > wc {
				wc, worst = c, i
			}
		}
		if worst < 0 {
			break
		}
		s.occupy(worst, -1)
		s.clear(worst)
		s.occupy(worst, 1)
	}
	s.hard, s.pen = true, 0
	hardPass := func(skip int) {
		for pass := 0; pass < 2; pass++ {
			for i := 0; i < nn; i++ {
				if late() {
					st.TimedOut = true
					return
				}
				if !s.nets[i].failed || i == skip || s.nets[i].dead {
					continue
				}
				s.occupy(i, -1)
				if s.routeNet(i) {
					s.clear(i)
				}
				s.occupy(i, 1)
			}
		}
	}
	hardPass(-1)
	// --- rip-up & reroute, keeping the best state seen
	type snap struct {
		cells  []int32
		lays   []int8
		starts []int
		vias   []int32
		failed bool
	}
	best := make([]snap, nn)
	bestFail := math.MaxInt
	save := func() int {
		nf := 0
		for i := range s.nets {
			if s.nets[i].failed {
				nf++
			}
		}
		if nf < bestFail {
			bestFail = nf
			for i := range s.nets {
				t := &s.nets[i]
				best[i] = snap{append([]int32(nil), t.cells...), append([]int8(nil), t.lays...), append([]int(nil), t.starts...), append([]int32(nil), t.vias...), t.failed}
			}
		}
		return nf
	}
	rip := make([]int, nn)
	var fm [NL][]bool
	for l := 0; l < NL; l++ {
		fm[l] = make([]bool, N)
	}
	fvm := make([]bool, N)
	drop := func(hit []int) {
		for _, i := range hit {
			s.occupy(i, -1)
			s.clear(i)
			s.occupy(i, 1)
		}
	}
	countFailed := func() (nf int) {
		for i := range s.nets {
			if s.nets[i].failed {
				nf++
			}
		}
		return
	}
	auditLimit := (NL+1)*nn + 2
	for guard := 0; guard < auditLimit; guard++ { // the legal state must not cut a plane before it can be kept
		hit := audit()
		if len(hit) == 0 {
			break
		}
		drop(hit)
		hardPass(-1)
	}
	audits := 0
	for round := 0; ; round++ {
		if countFailed() < bestFail && audits < auditLimit && !late() {
			if hit := audit(); len(hit) > 0 { // an improvement that cuts a plane is not one
				audits++
				drop(hit)
				hardPass(-1)
				round--
				continue
			}
		}
		nf := save()
		o.Log("rr round %d failed %d best %d", round, nf, bestFail)
		if nf == 0 || round >= o.RipRounds {
			break
		}
		if late() {
			st.TimedOut = true
			break
		}
		f := -1
		for k := 0; k < nn; k++ {
			i := (k + round*7) % nn
			if s.nets[i].failed && !s.nets[i].dead && (f < 0 || rip[i] < rip[f]) {
				f = i
			}
		}
		if f < 0 {
			break
		}
		t := &s.nets[f]
		s.occupy(f, -1)
		s.hard, s.pen = false, 40+10*float64(rip[f])
		rip[f]++
		if s.routeNet(f) {
			s.clear(f)
			s.occupy(f, 1)
			rip[f] += 100
			s.hard = true
			continue
		}
		for i, c := range t.cells {
			if s.po[t.lays[i]][c] != int16(f+1) {
				fm[t.lays[i]][c] = true
			}
		}
		for _, v := range t.vias {
			fvm[v] = true
		}
		var blockers []int
		for i := 0; i < nn; i++ {
			if i == f {
				continue
			}
			o2 := &s.nets[i]
			hit := false
			for l := 0; l < NL && !hit; l++ {
				for _, k := range o2.fT[l] {
					if fm[l][k] {
						hit = true
						break
					}
				}
			}
			for _, k := range o2.fV {
				if hit {
					break
				}
				if fvm[k] {
					hit = true
				}
			}
			if hit {
				blockers = append(blockers, i)
			}
		}
		for i, c := range t.cells {
			fm[t.lays[i]][c] = false
		}
		for _, v := range t.vias {
			fvm[v] = false
		}
		for _, i := range blockers {
			s.occupy(i, -1)
			s.clear(i)
		}
		s.occupy(f, 1)
		s.hard, s.pen = true, 0
		hardPass(f)
	}
	out := make([]NetOut, nn)
	for i := range best {
		b := best[i]
		no := mkOut(i, b.cells, b.lays, b.starts, b.vias, b.failed)
		if b.failed {
			st.Unrouted++
		}
		out[i] = no
	}
	return out, st
}
