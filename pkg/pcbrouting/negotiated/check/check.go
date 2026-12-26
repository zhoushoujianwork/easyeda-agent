// Package check validates a routing plan with exact geometry, independently of the solver's grid.
package check

import (
	"fmt"
	"math"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/plane"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

type Violation struct {
	Kind string // track-track, track-via, via-via, track-pad, track-fixed, via-pad, via-fixed, edge, open, plane, via-hole, width
	A, B string
	X, Y float64
	Gap  float64
}

func (v Violation) String() string {
	return fmt.Sprintf("%s %s / %s at (%.1f, %.1f) gap %.2f", v.Kind, v.A, v.B, v.X, v.Y, v.Gap)
}

type Limits struct {
	Clr, ClrTT, Edge, ViaD float64
	Plane                  *plane.Options           // nil skips the power-plane check
	MinWidth               func(net string) float64 // nil skips the track-width check
}

type seg struct {
	net  string
	l    int
	w    float64
	a, b geom.Pt
}

// Plan checks the plan against itself and against the board (whose copper for the
// planned nets must already be stripped).
func Plan(b *board.Board, plans []route.PlanNet, lim Limits) []Violation {
	const eps = 1e-6
	lim.ClrTT = math.Max(lim.ClrTT, b.TrackClearance)
	for _, p := range plans {
		for _, l := range p.Lines {
			if l.Layer < 0 || l.Layer >= board.NL || (b.DualLayer && l.Layer >= 2) {
				return []Violation{{Kind: "layer", A: p.Net, X: l.X1, Y: l.Y1}}
			}
		}
	}
	var out []Violation
	var segs []seg
	type via struct {
		net string
		p   geom.Pt
	}
	var vias []via
	for _, p := range plans {
		for _, l := range p.Lines {
			segs = append(segs, seg{p.Net, l.Layer, p.Width, geom.Pt{X: l.X1, Y: l.Y1}, geom.Pt{X: l.X2, Y: l.Y2}})
		}
		for _, v := range p.Vias {
			vias = append(vias, via{p.Net, geom.Pt{X: v[0], Y: v[1]}})
		}
	}
	near := func(a, b seg, m float64) bool {
		return math.Min(a.a.X, a.b.X)-m <= math.Max(b.a.X, b.b.X) && math.Min(b.a.X, b.b.X)-m <= math.Max(a.a.X, a.b.X) &&
			math.Min(a.a.Y, a.b.Y)-m <= math.Max(b.a.Y, b.b.Y) && math.Min(b.a.Y, b.b.Y)-m <= math.Max(a.a.Y, a.b.Y)
	}
	for i := range segs {
		for j := i + 1; j < len(segs); j++ {
			a, c := segs[i], segs[j]
			if a.net == c.net || a.l != c.l || !near(a, c, 20) {
				continue
			}
			if d := geom.SegSeg(a.a, a.b, c.a, c.b) - a.w/2 - c.w/2; d < lim.ClrTT-eps {
				out = append(out, Violation{"track-track", a.net, c.net, a.a.X, a.a.Y, d})
			}
		}
	}
	r := lim.ViaD / 2
	for _, v := range vias {
		for _, s := range segs {
			if s.net == v.net {
				continue
			}
			if d := geom.SegPt(s.a, s.b, v.p) - s.w/2 - r; d < lim.Clr-eps {
				out = append(out, Violation{"track-via", s.net, v.net, v.p.X, v.p.Y, d})
			}
		}
	}
	for i := range vias {
		for j := i + 1; j < len(vias); j++ {
			if vias[i].net == vias[j].net {
				// two vias of one net may coincide (the applier dedupes) but their holes must not overlap
				if d := math.Hypot(vias[i].p.X-vias[j].p.X, vias[i].p.Y-vias[j].p.Y); d > 0.05 && d-r < lim.Edge-eps {
					out = append(out, Violation{"via-hole", vias[i].net, vias[j].net, vias[i].p.X, vias[i].p.Y, d - r})
				}
				continue
			}
			if d := math.Hypot(vias[i].p.X-vias[j].p.X, vias[i].p.Y-vias[j].p.Y) - 2*r; d < lim.Clr-eps {
				out = append(out, Violation{"via-via", vias[i].net, vias[j].net, vias[i].p.X, vias[i].p.Y, d})
			}
		}
	}
	// against the board
	edge := func(p geom.Pt) float64 {
		d := math.Inf(1)
		for k := range b.Outline {
			d = math.Min(d, geom.SegPt(b.Outline[k], b.Outline[(k+1)%len(b.Outline)], p))
		}
		return d
	}
	// a piece lying wholly inside one of its own pads adds no copper
	insideOwnPad := func(s seg) bool {
		for _, pd := range b.Pads {
			if pd.Net == s.net && pd.Layers>>s.l&1 == 1 && pd.Rect.Contains(s.a) && pd.Rect.Contains(s.b) {
				return true
			}
		}
		return false
	}
	for _, s := range segs {
		if insideOwnPad(s) {
			continue
		}
		for _, e := range []geom.Pt{s.a, s.b} {
			if d := edge(e) - s.w/2; d < lim.Edge-eps {
				out = append(out, Violation{"edge", s.net, "outline", e.X, e.Y, d})
			}
		}
		for _, pd := range b.Pads {
			if pd.Net == s.net || pd.Layers>>s.l&1 == 0 {
				continue
			}
			if pd.Rect.X1 < math.Min(s.a.X, s.b.X)-30 || pd.Rect.X0 > math.Max(s.a.X, s.b.X)+30 || pd.Rect.Y1 < math.Min(s.a.Y, s.b.Y)-30 || pd.Rect.Y0 > math.Max(s.a.Y, s.b.Y)+30 {
				continue
			}
			if d := geom.SegRect(s.a, s.b, pd.Rect) - s.w/2; d < lim.Clr-eps {
				out = append(out, Violation{"track-pad", s.net, pd.Key, s.a.X, s.a.Y, d})
			}
		}
		for _, f := range b.Segs {
			if f.Net == s.net || f.Layer != s.l {
				continue
			}
			if d := geom.SegSeg(s.a, s.b, geom.Pt{X: f.X1, Y: f.Y1}, geom.Pt{X: f.X2, Y: f.Y2}) - s.w/2 - f.W/2; d < math.Max(lim.Clr, lim.ClrTT)-eps {
				out = append(out, Violation{"track-fixed", s.net, f.Net, s.a.X, s.a.Y, d})
			}
		}
		for _, f := range b.Vias {
			if f.Net == s.net {
				continue
			}
			if d := geom.SegPt(s.a, s.b, geom.Pt{X: f.X, Y: f.Y}) - s.w/2 - f.D/2; d < lim.Clr-eps {
				out = append(out, Violation{"track-fixed", s.net, f.Net, f.X, f.Y, d})
			}
		}
		for _, bl := range b.Blocks {
			if bl.Layers>>s.l&1 == 0 || (bl.Net != "" && bl.Net == s.net) {
				continue
			}
			if d := geom.SegRect(s.a, s.b, bl.Rect) - s.w/2; d < 0 {
				out = append(out, Violation{"track-fixed", s.net, bl.Kind, s.a.X, s.a.Y, d})
			}
		}
	}
	for _, v := range vias {
		if d := edge(v.p) - r; d < lim.Edge-eps {
			out = append(out, Violation{"edge", v.net, "outline", v.p.X, v.p.Y, d})
		}
		for _, pd := range b.Pads {
			if pd.Net == v.net {
				continue
			}
			if d := geom.PtRect(v.p, pd.Rect) - r; d < lim.Clr-eps {
				out = append(out, Violation{"via-pad", v.net, pd.Key, v.p.X, v.p.Y, d})
			}
		}
		for _, f := range b.Segs {
			if f.Net == v.net {
				continue
			}
			if d := geom.SegPt(geom.Pt{X: f.X1, Y: f.Y1}, geom.Pt{X: f.X2, Y: f.Y2}, v.p) - r - f.W/2; d < lim.Clr-eps {
				out = append(out, Violation{"via-fixed", v.net, f.Net, v.p.X, v.p.Y, d})
			}
		}
		for _, f := range b.Vias {
			if f.Net == v.net {
				continue
			}
			if d := math.Hypot(f.X-v.p.X, f.Y-v.p.Y) - r - f.D/2; d < lim.Clr-eps {
				out = append(out, Violation{"via-fixed", v.net, f.Net, v.p.X, v.p.Y, d})
			}
		}
	}
	out = append(out, opens(b, plans)...)
	if lim.MinWidth != nil {
		for _, p := range plans {
			if w := lim.MinWidth(p.Net); len(p.Lines) > 0 && p.Width < w-eps {
				out = append(out, Violation{"width", p.Net, fmt.Sprintf("needs %.2f", w), p.Lines[0].X1, p.Lines[0].Y1, p.Width})
			}
		}
	}
	if lim.Plane != nil {
		for _, rep := range plane.Analyze(b, plans, *lim.Plane) {
			for _, d := range rep.Detached {
				out = append(out, Violation{"plane", rep.Net, d.Terminal, d.X, d.Y, 0})
			}
		}
	}
	return out
}

// opens verifies that every non-failed net's pads are joined by its plan copper.
func opens(b *board.Board, plans []route.PlanNet) []Violation {
	var out []Violation
	for _, p := range plans {
		if p.Failed {
			continue
		}
		pads := b.PadsOf(p.Net)
		if p.Join { // slot 0 stands for the net's copper already on the board
			want := map[string]bool{}
			for _, k := range p.Pads {
				want[k] = true
			}
			sel := []board.Pad{{Key: p.Net + "@copper", Rect: geom.Rect{X0: 1, Y0: 1}}}
			for _, pd := range pads {
				if want[pd.Key] {
					sel = append(sel, pd)
				}
			}
			pads = sel
		}
		if len(pads) < 2 {
			continue
		}
		// nodes: pads, then line endpoints, then vias
		n := len(pads) + 2*len(p.Lines) + len(p.Vias)
		par := make([]int, n)
		for i := range par {
			par[i] = i
		}
		var find func(int) int
		find = func(x int) int {
			for par[x] != x {
				par[x] = par[par[x]]
				x = par[x]
			}
			return x
		}
		union := func(a, c int) { par[find(a)] = find(c) }
		type node struct {
			p geom.Pt
			l int // -1 = all layers
		}
		var nodes []node
		for range pads {
			nodes = append(nodes, node{})
		}
		for i, l := range p.Lines {
			nodes = append(nodes, node{geom.Pt{X: l.X1, Y: l.Y1}, l.Layer}, node{geom.Pt{X: l.X2, Y: l.Y2}, l.Layer})
			union(len(pads)+2*i, len(pads)+2*i+1)
		}
		for _, v := range p.Vias {
			nodes = append(nodes, node{geom.Pt{X: v[0], Y: v[1]}, -1})
		}
		tol := p.Width/2 + 0.01
		for i := len(pads); i < n; i++ {
			a := nodes[i]
			// endpoint on a pad
			for k, pd := range pads {
				if (a.l < 0 || pd.Layers>>a.l&1 == 1) && geom.PtRect(a.p, pd.Rect) < 1e-6 {
					union(i, k)
				}
			}
			if p.Join {
				for _, f := range b.Segs {
					if f.Net == p.Net && (a.l < 0 || a.l == f.Layer) && geom.SegPt(geom.Pt{X: f.X1, Y: f.Y1}, geom.Pt{X: f.X2, Y: f.Y2}, a.p) <= f.W/2+p.Width/2 {
						union(i, 0)
					}
				}
				for _, f := range b.Vias {
					if f.Net == p.Net && math.Hypot(f.X-a.p.X, f.Y-a.p.Y) <= f.D/2 {
						union(i, 0)
					}
				}
			}
			// endpoint/via touching another line of the net (T-junctions included)
			for j, l := range p.Lines {
				if a.l >= 0 && a.l != l.Layer {
					continue
				}
				t := tol
				if a.l < 0 {
					t = 12
				}
				if geom.SegPt(geom.Pt{X: l.X1, Y: l.Y1}, geom.Pt{X: l.X2, Y: l.Y2}, a.p) <= t {
					union(i, len(pads)+2*j)
				}
			}
		}
		// existing same-net copper left on the board also joins pads
		for k := 1; k < len(pads); k++ {
			if find(k) != find(0) {
				out = append(out, Violation{"open", p.Net, pads[k].Key, pads[k].X, pads[k].Y, 0})
			}
		}
	}
	return out
}
