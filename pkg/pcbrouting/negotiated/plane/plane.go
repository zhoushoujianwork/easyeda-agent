// Package plane checks that routed copper does not break a poured power plane.
//
// A pour refills around whatever copper is on its layer. Tracks and vias of other
// nets therefore cut it, and a ring of them leaves the plane's own vias and pads on
// an island. The analysis rasterises the refilled plane, labels its connected
// pieces, and compares which terminals were joined through the plane before and
// after the plan is applied.
package plane

import (
	"fmt"
	"math"
	"sort"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

type originalCopper struct {
	segs []board.Seg
	vias []board.Via
}

// Strip may renumber plane vias by removing earlier signal vias. If the
// plane terminals themselves changed, keep the working-board comparison.
func (c *originalCopper) sameTerminals(net string, vias []board.Via) bool {
	old := c.vias
	for _, v := range vias {
		if v.Net != net {
			continue
		}
		for len(old) > 0 && old[0].Net != net {
			old = old[1:]
		}
		if len(old) == 0 || old[0] != v {
			return false
		}
		old = old[1:]
	}
	for _, v := range old {
		if v.Net == net {
			return false
		}
	}
	return true
}

// WithOriginalCopper snapshots tracks and vias before rip-up. Use only with
// clones of the same layout. Without a snapshot the supplied board is the baseline.
func (o Options) WithOriginalCopper(b *board.Board) Options {
	o.original = &originalCopper{segs: append([]board.Seg(nil), b.Segs...), vias: append([]board.Via(nil), b.Vias...)}
	return o
}

type Options struct {
	original *originalCopper
	Grid     float64 // raster pitch, mil
	Clr      float64 // pour-to-copper clearance, mil
	Neck     float64 // narrowest plane copper that still counts as a connection, mil
	Edge     float64 // pour-to-board-edge clearance, mil
	ViaD     float64 // diameter of plan vias, mil
}

func DefaultOptions() Options { return Options{Grid: 2.5, Clr: 8, Neck: 8, Edge: 11.8, ViaD: 24} }

// Detached is a plane terminal that the plan cut off from the terminals it used to
// share plane copper with.
type Detached struct {
	Terminal string
	X, Y     float64
}

type Report struct {
	Layer    int
	Net      string
	Pieces   int // connected pieces of the plane that carry at least one terminal, after the plan
	Detached []Detached
	// Culprits counts, per planned net, how many raster cells of its copper border the
	// islands the detached terminals sit on. Larger means more responsible.
	Culprits map[string]int
}

// Worst returns the planned net most responsible for the detached terminals, or "".
func (r Report) Worst() string {
	best, n := "", 0
	names := make([]string, 0, len(r.Culprits))
	for k := range r.Culprits {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if r.Culprits[k] > n {
			best, n = k, r.Culprits[k]
		}
	}
	return best
}

type term struct {
	pad  int // 原板焊盘序号，只有非过孔端子使用
	via  int // 原板通孔序号加一，焊盘为零
	key  string
	x, y float64
	rect geom.Rect
	r    float64
}

type raster struct {
	nx, ny int
	x0, y0 float64
	g      float64
	// 0 free, 1 blocked by the board, 2+k blocked only by planned net k
	cell []int32
}

func (rs *raster) win(x0, y0, x1, y1 float64) (i0, i1, j0, j1 int) {
	i0 = max(0, int((x0-rs.x0)/rs.g)-1)
	i1 = min(rs.nx-1, int((x1-rs.x0)/rs.g)+2)
	j0 = max(0, int((y0-rs.y0)/rs.g)-1)
	j1 = min(rs.ny-1, int((y1-rs.y0)/rs.g)+2)
	return
}

func (rs *raster) mark(a, c geom.Pt, e float64, v int32) {
	i0, i1, j0, j1 := rs.win(math.Min(a.X, c.X)-e, math.Min(a.Y, c.Y)-e, math.Max(a.X, c.X)+e, math.Max(a.Y, c.Y)+e)
	for j := j0; j <= j1; j++ {
		for i := i0; i <= i1; i++ {
			idx := j*rs.nx + i
			if rs.cell[idx] == 0 && geom.SegPt(a, c, geom.Pt{X: rs.x0 + float64(i)*rs.g, Y: rs.y0 + float64(j)*rs.g}) < e {
				rs.cell[idx] = v
			}
		}
	}
}

func (rs *raster) markRect(rc geom.Rect, e float64, v int32) {
	i0, i1, j0, j1 := rs.win(rc.X0-e, rc.Y0-e, rc.X1+e, rc.Y1+e)
	for j := j0; j <= j1; j++ {
		for i := i0; i <= i1; i++ {
			idx := j*rs.nx + i
			if rs.cell[idx] == 0 && geom.PtRect(geom.Pt{X: rs.x0 + float64(i)*rs.g, Y: rs.y0 + float64(j)*rs.g}, rc) < e {
				rs.cell[idx] = v
			}
		}
	}
}

func inside(poly []geom.Pt, x, y float64) (bool, float64) {
	in := false
	d := math.Inf(1)
	m := len(poly)
	for k := 0; k < m; k++ {
		a, c := poly[k], poly[(k+1)%m]
		if dd := geom.SegPt(a, c, geom.Pt{X: x, Y: y}); dd < d {
			d = dd
		}
		if (a.Y > y) != (c.Y > y) && x < (c.X-a.X)*(y-a.Y)/(c.Y-a.Y)+a.X {
			in = !in
		}
	}
	return in, d
}

// label returns the connected-piece id of every free cell (-1 for blocked cells).
func (rs *raster) label() []int32 {
	lab := make([]int32, len(rs.cell))
	for i := range lab {
		lab[i] = -1
	}
	var stack []int32
	next := int32(0)
	for s := range rs.cell {
		if rs.cell[s] != 0 || lab[s] >= 0 {
			continue
		}
		lab[s] = next
		stack = append(stack[:0], int32(s))
		for len(stack) > 0 {
			c := int(stack[len(stack)-1])
			stack = stack[:len(stack)-1]
			i, j := c%rs.nx, c/rs.nx
			for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				ii, jj := i+d[0], j+d[1]
				if ii < 0 || jj < 0 || ii >= rs.nx || jj >= rs.ny {
					continue
				}
				n := jj*rs.nx + ii
				if rs.cell[n] == 0 && lab[n] < 0 {
					lab[n] = next
					stack = append(stack, int32(n))
				}
			}
		}
		next++
	}
	return lab
}

// piece is the plane piece a terminal's own copper touches (-1 when it touches none).
func (rs *raster) piece(lab []int32, t term) int32 {
	rc := geom.Rect{X0: t.rect.X0 - t.r, Y0: t.rect.Y0 - t.r, X1: t.rect.X1 + t.r, Y1: t.rect.Y1 + t.r}
	i0, i1, j0, j1 := rs.win(rc.X0, rc.Y0, rc.X1, rc.Y1)
	count := map[int32]int{}
	for j := j0; j <= j1; j++ {
		for i := i0; i <= i1; i++ {
			if l := lab[j*rs.nx+i]; l >= 0 && geom.PtRect(geom.Pt{X: rs.x0 + float64(i)*rs.g, Y: rs.y0 + float64(j)*rs.g}, t.rect) <= t.r {
				count[l]++
			}
		}
	}
	best, n := int32(-1), 0
	for l, c := range count {
		if c > n || (c == n && l < best) {
			best, n = l, c
		}
	}
	return best
}

// Analyze reports, for every plane on the board, the terminals the plan detaches.
// b is the board without the planned nets' own old copper.
func Analyze(b *board.Board, plans []route.PlanNet, o Options) []Report {
	var out []Report
	for _, pl := range b.Planes {
		out = append(out, prepare(b, pl, o).evaluate(plans))
	}
	return out
}

// A baseline is local to a single fixed board and pour. Trial plans
// can be removed and restored without rasterizing the outline again.
type baseline struct {
	grid  raster
	layer int
	net   string
	opts  Options
	terms []term
	was   []int32
}

func prepare(b *board.Board, pl board.Plane, o Options) baseline {
	g := o.Grid
	rs := &raster{x0: b.MinX, y0: b.MinY, g: g}
	rs.nx = int(math.Ceil((b.MaxX-b.MinX)/g)) + 1
	rs.ny = int(math.Ceil((b.MaxY-b.MinY)/g)) + 1
	rs.cell = make([]int32, rs.nx*rs.ny)
	for j := 0; j < rs.ny; j++ {
		for i := 0; i < rs.nx; i++ {
			x, y := rs.x0+float64(i)*g, rs.y0+float64(j)*g
			in, d := inside(b.Outline, x, y)
			ok := in && d >= o.Edge+o.Neck/2
			if ok && len(pl.Outline) >= 3 {
				in2, d2 := inside(pl.Outline, x, y)
				ok = in2 || d2 < g
			}
			if !ok {
				rs.cell[j*rs.nx+i] = 1
			}
		}
	}
	e := o.Clr + o.Neck/2
	bit := uint8(1) << pl.Layer
	var terms []term
	for i, pd := range b.Pads {
		if pd.Layers&bit == 0 {
			continue
		}
		if pd.Radius > 0 {
			c := geom.Pt{X: pd.X, Y: pd.Y}
			if pd.Net == pl.Net {
				terms = append(terms, term{pad: i, key: pd.Key, x: pd.X, y: pd.Y, rect: geom.Rect{X0: pd.X, Y0: pd.Y, X1: pd.X, Y1: pd.Y}, r: pd.Radius})
			} else {
				rs.mark(c, c, e+pd.Radius, 1)
			}
			continue
		}
		if pd.Net == pl.Net {
			terms = append(terms, term{pad: i, key: pd.Key, x: pd.X, y: pd.Y, rect: pd.Rect})
		} else {
			rs.markRect(pd.Rect, e, 1)
		}
	}
	for _, bl := range b.Blocks {
		if bl.Layers&bit != 0 && (bl.Net != pl.Net || bl.Kind != "fill") {
			rs.markRect(bl.Rect, e, 1)
		}
	}
	// Pads, blocks and outline are shared. Only the working raster receives
	// frozen routes and candidate copper. Old copper affects the comparison only.
	beforeGrid := *rs
	if o.original != nil && o.original.sameTerminals(pl.Net, b.Vias) {
		beforeGrid.cell = append([]int32(nil), rs.cell...)
		beforeGrid.markCopper(pl, o.original.segs, o.original.vias, e)
	}
	rs.markCopper(pl, b.Segs, b.Vias, e)
	for i, v := range b.Vias {
		if v.Net == pl.Net {
			terms = append(terms, term{via: i + 1, key: fmt.Sprintf("via(%.1f,%.1f)", v.X, v.Y), x: v.X, y: v.Y, rect: geom.Rect{X0: v.X, Y0: v.Y, X1: v.X, Y1: v.Y}, r: v.D / 2})
		}
	}
	before := beforeGrid.label()
	was := make([]int32, len(terms))
	for i, t := range terms {
		was[i] = beforeGrid.piece(before, t)
	}
	return baseline{grid: *rs, layer: pl.Layer, net: pl.Net, opts: o, terms: terms, was: was}
}

func (rs *raster) markCopper(pl board.Plane, segs []board.Seg, vias []board.Via, e float64) {
	for _, s := range segs {
		if s.Layer == pl.Layer && s.Net != pl.Net {
			rs.mark(geom.Pt{X: s.X1, Y: s.Y1}, geom.Pt{X: s.X2, Y: s.Y2}, s.W/2+e, 1)
		}
	}
	for _, v := range vias {
		if v.Net != pl.Net {
			c := geom.Pt{X: v.X, Y: v.Y}
			rs.mark(c, c, v.D/2+e, 1)
		}
	}
}

func (base baseline) rasterize(plans []route.PlanNet) (raster, []string, []int32) {
	o := base.opts
	e := o.Clr + o.Neck/2
	rs := base.grid
	rs.cell = append([]int32(nil), rs.cell...)
	var nets []string
	for _, p := range plans {
		if p.Failed || p.Net == base.net {
			continue
		}
		v := int32(2 + len(nets))
		nets = append(nets, p.Net)
		for _, l := range p.Lines {
			if l.Layer == base.layer {
				rs.mark(geom.Pt{X: l.X1, Y: l.Y1}, geom.Pt{X: l.X2, Y: l.Y2}, p.Width/2+e, v)
			}
		}
		for _, vv := range p.Vias {
			c := geom.Pt{X: vv[0], Y: vv[1]}
			rs.mark(c, c, o.ViaD/2+e, v)
		}
	}
	return rs, nets, rs.label()
}

func (base baseline) evaluate(plans []route.PlanNet) Report {
	return base.report(base.rasterize(plans))
}

func (base baseline) report(rs raster, nets []string, after []int32) Report {
	rep := Report{Layer: base.layer, Net: base.net, Culprits: map[string]int{}}
	terms, was := base.terms, base.was
	now := make([]int32, len(terms))
	used := map[int32]bool{}
	for i, t := range terms {
		now[i] = rs.piece(after, t)
		if now[i] >= 0 {
			used[now[i]] = true
		}
	}
	rep.Pieces = len(used)
	// terminals that shared a piece before must still share one
	groups := map[int32][]int{}
	for i, w := range was {
		if w >= 0 {
			groups[w] = append(groups[w], i)
		}
	}
	islands := map[int32]bool{}
	var lost []int
	for _, idx := range groups {
		count := map[int32]int{}
		for _, i := range idx {
			if now[i] >= 0 {
				count[now[i]]++
			}
		}
		keep, n := int32(-1), 0
		for l, c := range count {
			if c > n || (c == n && l < keep) {
				keep, n = l, c
			}
		}
		for _, i := range idx {
			if now[i] != keep || keep < 0 {
				lost = append(lost, i)
				if now[i] >= 0 {
					islands[now[i]] = true
				}
			}
		}
	}
	sort.Ints(lost)
	for _, i := range lost {
		rep.Detached = append(rep.Detached, Detached{Terminal: terms[i].key, X: terms[i].x, Y: terms[i].y})
	}
	if len(lost) == 0 {
		return rep
	}
	// who borders the islands; a swallowed terminal blames whatever covers it
	for c, l := range after {
		if l < 0 || !islands[l] {
			continue
		}
		i, j := c%rs.nx, c/rs.nx
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			ii, jj := i+d[0], j+d[1]
			if ii < 0 || jj < 0 || ii >= rs.nx || jj >= rs.ny {
				continue
			}
			if v := rs.cell[jj*rs.nx+ii]; v >= 2 {
				rep.Culprits[nets[v-2]]++
			}
		}
	}
	for _, i := range lost {
		if now[i] >= 0 {
			continue
		}
		t := terms[i]
		i0, i1, j0, j1 := rs.win(t.rect.X0-t.r, t.rect.Y0-t.r, t.rect.X1+t.r, t.rect.Y1+t.r)
		for j := j0; j <= j1; j++ {
			for ii := i0; ii <= i1; ii++ {
				if v := rs.cell[j*rs.nx+ii]; v >= 2 {
					rep.Culprits[nets[v-2]]++
				}
			}
		}
	}
	return rep
}

// DetachmentCounter caches the unmodified pours for repeated local trials.
// The returned count ranks search hints only. Always validate the final plan.
func DetachmentCounter(b *board.Board, o Options) func([]route.PlanNet) int {
	var bases []baseline
	for _, pl := range b.Planes {
		bases = append(bases, prepare(b, pl, o))
	}
	return func(p []route.PlanNet) int {
		total := 0
		for _, base := range bases {
			total += len(base.evaluate(p).Detached)
		}
		return total
	}
}
