// Package route turns a board into a grid problem and solves it with
// negotiated-congestion routing (PathFinder, McMurchie & Ebeling 1995) followed
// by hard legalisation and rip-up & reroute.
package route

import (
	"math"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
)

const NL = board.NL

// Rules are the design rules the solver honours, in mil.
type Rules struct {
	Grid    float64 // grid pitch
	Width   float64 // track width for routed nets
	Clr     float64 // copper clearance to pads, fixed copper, vias
	ClrTT   float64 // track-to-track clearance between routed nets
	Edge    float64 // copper to board edge
	ViaD    float64 // via outer diameter
	PadVia  float64 // minimum distance from a via centre to any SMD pad it is not allowed to sit on
	NoTrack uint8   // layers (bit per index) the routed nets may cross with vias but not run tracks on
}

func DefaultRules() Rules {
	return Rules{Grid: 2.5, Width: 5, Clr: 6.05, ClrTT: 4.6, Edge: 12.8, ViaD: 24, PadVia: 13}
}

// Fanout is hand-designed escape copper for one pad: a bottom/top stub ending in a via.
// The solver treats the via as the pad.
type Fanout struct {
	Net   string       `json:"net"`
	Pad   string       `json:"pad"`
	Layer int          `json:"layer"` // layer index of the stub
	Via   [2]float64   `json:"via"`
	Pts   [][2]float64 `json:"pts"`
}

type PadCells struct {
	Radius  float64
	Key     string
	Virtual bool // a target that is not copper (the window ring of an escape problem)
	X, Y    float64
	Rect    geom.Rect
	Cells   []int32
	Masks   []uint8
}

type NetIn struct {
	guide [NL][]bool
	Name  string
	Join  bool // route the listed pads to the net's existing copper
	Pads  []PadCells
	Fan   []Fanout
}

// Problem is the rasterised board: owner maps say who may put a track centre
// (St) or a via centre (Sv) on a cell. 0 = anyone, -1 = nobody, k = net k only.
type Problem struct {
	Rules       Rules
	NX, NY      int
	X0, Y0      float64
	St          [NL][]int16
	Sv          []int16
	Nets        []NetIn
	Unreachable []string // pads with no legal entry cell
}

func (p *Problem) XY(c int32) (float64, float64) {
	return p.X0 + float64(int(c)%p.NX)*p.Rules.Grid, p.Y0 + float64(int(c)/p.NX)*p.Rules.Grid
}

func (p *Problem) Cell(x, y float64) int32 {
	i := int(math.Round((x - p.X0) / p.Rules.Grid))
	j := int(math.Round((y - p.Y0) / p.Rules.Grid))
	return int32(j*p.NX + i)
}

func put(m []int16, idx int, id int16) {
	if m[idx] == 0 {
		m[idx] = id
	} else if m[idx] != id {
		m[idx] = -1
	}
}

// Build rasterises the board for the given nets. Copper of those nets must
// already be stripped from the board; everything left is an obstacle.
func Build(b *board.Board, nets []string, fans []Fanout, r Rules) *Problem {
	return BuildJoin(b, nets, fans, r, nil)
}

// BuildJoin is Build with "join" nets: for a net in joins only the listed pads are routed,
// and their target is the net's copper already on the board (which must not be stripped).
// It is how a moved part's power and ground pads get hooked back up.
func BuildJoin(b *board.Board, nets []string, fans []Fanout, r Rules, joins map[string][]string) *Problem {
	r.ClrTT = math.Max(r.ClrTT, b.TrackClearance)
	g := r.Grid
	p := &Problem{Rules: r, X0: b.MinX, Y0: b.MinY}
	p.NX = int(math.Ceil((b.MaxX-b.MinX)/g)) + 1
	p.NY = int(math.Ceil((b.MaxY-b.MinY)/g)) + 1
	n := p.NX * p.NY
	ids := map[string]int16{}
	for i, name := range nets {
		ids[name] = int16(i + 1)
	}
	owner := func(net string) int16 {
		if id, ok := ids[net]; ok {
			return id
		}
		return -1
	}
	var sv [NL][]int16
	for l := 0; l < NL; l++ {
		p.St[l] = make([]int16, n)
		sv[l] = make([]int16, n)
	}
	et := r.Width/2 + r.Clr
	ev := r.ViaD/2 + r.Clr

	// Only segments within the larger clearance can affect this row.
	// This also retains every crossing used by the point-in-polygon test.
	reach := math.Max(r.Width, r.ViaD)/2 + r.Edge
	var edges []int
	for j := 0; j < p.NY; j++ {
		y := p.Y0 + float64(j)*g
		edges = edges[:0]
		m := len(b.Outline)
		for k, a := range b.Outline {
			c := b.Outline[(k+1)%m]
			if y+reach >= math.Min(a.Y, c.Y) && y-reach <= math.Max(a.Y, c.Y) {
				edges = append(edges, k)
			}
		}
		for i := 0; i < p.NX; i++ {
			x := p.X0 + float64(i)*g
			pt := geom.Pt{X: x, Y: y}
			d := math.Inf(1)
			inside := false
			for _, k := range edges {
				a, c := b.Outline[k], b.Outline[(k+1)%m]
				if dd := geom.SegPt(a, c, pt); dd < d {
					d = dd
				}
				if (a.Y > y) != (c.Y > y) {
					if x < (c.X-a.X)*(y-a.Y)/(c.Y-a.Y)+a.X {
						inside = !inside
					}
				}
			}
			idx := j*p.NX + i
			if !inside || d < r.Width/2+r.Edge {
				for l := 0; l < NL; l++ {
					p.St[l][idx] = -1
				}
			}
			if !inside || d < r.ViaD/2+r.Edge {
				for l := 0; l < NL; l++ {
					sv[l][idx] = -1
				}
			}
		}
	}
	for l := 0; l < NL; l++ {
		if (b.DualLayer && l >= 2) || r.NoTrack>>l&1 == 1 {
			for idx := range p.St[l] {
				p.St[l][idx] = -1
			}
		}
	}
	win := func(x0, y0, x1, y1 float64) (i0, i1, j0, j1 int) {
		i0 = max(0, int((x0-p.X0)/g)-1)
		i1 = min(p.NX-1, int((x1-p.X0)/g)+2)
		j0 = max(0, int((y0-p.Y0)/g)-1)
		j1 = min(p.NY-1, int((y1-p.Y0)/g)+2)
		return
	}
	rect := func(m *[NL][]int16, layers uint8, rc geom.Rect, e float64, id int16) {
		i0, i1, j0, j1 := win(rc.X0-e, rc.Y0-e, rc.X1+e, rc.Y1+e)
		for j := j0; j <= j1; j++ {
			for i := i0; i <= i1; i++ {
				if geom.PtRect(geom.Pt{X: p.X0 + float64(i)*g, Y: p.Y0 + float64(j)*g}, rc) < e {
					for l := 0; l < NL; l++ {
						if layers>>l&1 == 1 {
							put(m[l], j*p.NX+i, id)
						}
					}
				}
			}
		}
	}
	seg := func(m *[NL][]int16, layers uint8, a, c geom.Pt, e float64, id int16) {
		i0, i1, j0, j1 := win(math.Min(a.X, c.X)-e, math.Min(a.Y, c.Y)-e, math.Max(a.X, c.X)+e, math.Max(a.Y, c.Y)+e)
		for j := j0; j <= j1; j++ {
			for i := i0; i <= i1; i++ {
				if geom.SegPt(a, c, geom.Pt{X: p.X0 + float64(i)*g, Y: p.Y0 + float64(j)*g}) < e {
					for l := 0; l < NL; l++ {
						if layers>>l&1 == 1 {
							put(m[l], j*p.NX+i, id)
						}
					}
				}
			}
		}
	}
	all := uint8(1<<NL - 1)
	if b.DualLayer {
		all = 3
	}
	trackMargin := math.Max(et, r.Width/2+r.ClrTT)
	for _, pd := range b.Pads {
		id := owner(pd.Net)
		if pd.Radius > 0 {
			c := geom.Pt{X: pd.X, Y: pd.Y}
			seg(&p.St, pd.Layers, c, c, et+pd.Radius, id)
			seg(&sv, pd.Layers, c, c, ev+pd.Radius, id)
			if r.PadVia > 0 {
				seg(&sv, pd.Layers, c, c, r.PadVia+pd.Radius, -2)
			}
			continue
		}
		rect(&p.St, pd.Layers, pd.Rect, et, id)
		rect(&sv, pd.Layers, pd.Rect, ev, id)
		rect(&sv, pd.Layers, pd.Rect, r.PadVia, -2) // nobody, not even the owner, drops a via on a pad
	}
	for _, bl := range b.Blocks {
		id := owner(bl.Net)
		if bl.Net == "" {
			id = -1
		}
		e1, e2 := et, ev
		if bl.Kind == "keepout" {
			e1, e2 = r.Width/2+1.5, r.ViaD/2+1.5
		}
		rect(&p.St, bl.Layers, bl.Rect, e1, id)
		rect(&sv, bl.Layers, bl.Rect, e2, id)
	}
	for _, s := range b.Segs {
		a, c := geom.Pt{X: s.X1, Y: s.Y1}, geom.Pt{X: s.X2, Y: s.Y2}
		seg(&p.St, 1<<s.Layer, a, c, trackMargin+s.W/2, owner(s.Net))
		seg(&sv, 1<<s.Layer, a, c, ev+s.W/2, owner(s.Net))
	}
	for _, v := range b.Vias {
		c := geom.Pt{X: v.X, Y: v.Y}
		seg(&p.St, all, c, c, et+v.D/2, owner(v.Net))
		seg(&sv, all, c, c, ev+v.D/2, owner(v.Net))
	}
	fanOf := map[string][]Fanout{}
	for _, f := range fans {
		fanOf[f.Net] = append(fanOf[f.Net], f)
		id := owner(f.Net)
		for k := 0; k+1 < len(f.Pts); k++ {
			a, c := geom.Pt{X: f.Pts[k][0], Y: f.Pts[k][1]}, geom.Pt{X: f.Pts[k+1][0], Y: f.Pts[k+1][1]}
			seg(&p.St, 1<<f.Layer, a, c, trackMargin+r.Width/2, id)
			seg(&sv, 1<<f.Layer, a, c, ev+r.Width/2, id)
		}
		c := geom.Pt{X: f.Via[0], Y: f.Via[1]}
		seg(&p.St, all, c, c, et+r.ViaD/2, id)
		seg(&sv, all, c, c, ev+r.ViaD/2, id)
	}
	// a via exists on every layer: merge the per-layer via maps
	p.Sv = make([]int16, n)
	for idx := 0; idx < n; idx++ {
		var v int16
		for l := 0; l < NL; l++ {
			a := sv[l][idx]
			switch {
			case a == 0:
			case a < 0:
				v = -1
			case v == 0:
				v = a
			case v != a:
				v = -1
			}
			if v == -1 {
				break
			}
		}
		p.Sv[idx] = v
	}
	// pad entry cells
	for i, name := range nets {
		id := int16(i + 1)
		ni := NetIn{Name: name, Fan: fanOf[name]}
		fanPad := map[string]Fanout{}
		for _, f := range ni.Fan {
			fanPad[f.Pad] = f
		}
		joinPads, isJoin := joins[name]
		ni.Join = isJoin
		want := map[string]bool{}
		for _, k := range joinPads {
			want[k] = true
		}
		for _, pd := range b.PadsOf(name) {
			if isJoin && !want[pd.Key] {
				continue
			}
			pc := PadCells{Key: pd.Key, X: pd.X, Y: pd.Y, Rect: pd.Rect}
			if f, ok := fanPad[pd.Key]; ok {
				pc.X, pc.Y = f.Via[0], f.Via[1]
				pc.Rect = geom.Rect{X0: pc.X, Y0: pc.Y, X1: pc.X, Y1: pc.Y}
				pc.Cells = []int32{p.Cell(pc.X, pc.Y)}
				pc.Masks = []uint8{all}
				ni.Pads = append(ni.Pads, pc)
				continue
			}
			pc.Radius = pd.Radius
			rc := pd.Rect
			s := math.Min(2, math.Min((rc.X1-rc.X0)/2-0.1, (rc.Y1-rc.Y0)/2-0.1))
			i0, i1, j0, j1 := win(rc.X0, rc.Y0, rc.X1, rc.Y1)
			for j := j0; j <= j1; j++ {
				for ii := i0; ii <= i1; ii++ {
					x, y := p.X0+float64(ii)*g, p.Y0+float64(j)*g
					if pd.Radius > 0 && math.Hypot(x-pd.X, y-pd.Y) > pd.Radius-s {
						continue
					}
					if x < rc.X0+s || x > rc.X1-s || y < rc.Y0+s || y > rc.Y1-s {
						continue
					}
					idx := j*p.NX + ii
					var m uint8
					for l := 0; l < NL; l++ {
						if pd.Layers>>l&1 == 1 && (p.St[l][idx] == 0 || p.St[l][idx] == id) {
							m |= 1 << l
						}
					}
					if m != 0 {
						pc.Cells = append(pc.Cells, int32(idx))
						pc.Masks = append(pc.Masks, m)
					}
				}
			}
			if len(pc.Cells) == 0 {
				p.Unreachable = append(p.Unreachable, pd.Key)
				continue
			}
			ni.Pads = append(ni.Pads, pc)
		}
		if isJoin {
			cu := PadCells{Key: name + "@copper", Rect: geom.Rect{X0: 1, Y0: 1}}
			seen := map[int32]int{}
			add := func(x, y float64, m uint8) {
				c := p.Cell(x, y)
				if int(c) < 0 || int(c) >= n {
					return
				}
				var ok uint8
				for l := 0; l < NL; l++ {
					if m>>l&1 == 1 && (p.St[l][c] == 0 || p.St[l][c] == id) {
						ok |= 1 << l
					}
				}
				if ok == 0 {
					return
				}
				if k, dup := seen[c]; dup {
					cu.Masks[k] |= ok
					return
				}
				seen[c] = len(cu.Cells)
				cu.Cells = append(cu.Cells, c)
				cu.Masks = append(cu.Masks, ok)
			}
			for _, s := range b.Segs {
				if s.Net != name {
					continue
				}
				steps := int(math.Hypot(s.X2-s.X1, s.Y2-s.Y1)/(g/2)) + 1
				for k := 0; k <= steps; k++ {
					t := float64(k) / float64(steps)
					add(s.X1+(s.X2-s.X1)*t, s.Y1+(s.Y2-s.Y1)*t, 1<<s.Layer)
				}
			}
			for _, v := range b.Vias {
				if v.Net == name {
					add(v.X, v.Y, all)
				}
			}
			if len(cu.Cells) > 0 {
				ni.Pads = append(ni.Pads, cu)
			}
		}
		p.Nets = append(p.Nets, ni)
	}
	return p
}
