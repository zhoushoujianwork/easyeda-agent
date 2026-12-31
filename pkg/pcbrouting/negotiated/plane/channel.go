package plane

import (
	"math"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

// Channels suggests alternative clearances across a trace near a detached
// terminal. Each segment is a separate search hint, never physical copper.
// b already includes the other routes that must remain fixed.
func Channels(b *board.Board, candidate route.PlanNet, rules route.Rules, o Options) []board.Seg {
	if rules.Grid <= 0 || o.Grid <= 0 || candidate.Failed {
		return nil
	}
	// Isolate the cut caused by this trace relative to its fixed neighbors.
	// The full plan still has to pass the original-board comparison.
	o.original = nil
	for _, pl := range b.Planes {
		if pl.Net == candidate.Net {
			continue
		}
		base := prepare(b, pl, o)
		rs, nets, after := base.rasterize([]route.PlanNet{candidate})
		rep := base.report(rs, nets, after)
		if len(rep.Detached) == 0 {
			continue
		}
		// Project the first detached terminal onto the closest trace. The trace
		// can cross the reserved strip by changing layers on either side.
		t := rep.Detached[0]
		// A track along the board edge may be closer than the actual cut.
		// Require copper on both sides in two different pieces.
		piece := func(x, y float64) int32 {
			i, j := int(math.Round((x-rs.x0)/rs.g)), int(math.Round((y-rs.y0)/rs.g))
			if i < 0 || j < 0 || i >= rs.nx || j >= rs.ny {
				return -1
			}
			return after[j*rs.nx+i]
		}
		reach := candidate.Width/2 + o.Clr + o.Neck/2 + o.Grid
		best := math.Inf(1)
		var x, y, dx, dy float64
		for _, s := range candidate.Lines {
			if s.Layer != pl.Layer {
				continue
			}
			a, b := s.X2-s.X1, s.Y2-s.Y1
			length := math.Hypot(a, b)
			if length == 0 {
				continue
			}
			a, b = a/length, b/length
			u := max(0., min(length, (t.X-s.X1)*a+(t.Y-s.Y1)*b))
			px, py := s.X1+a*u, s.Y1+b*u
			left, right := piece(px-b*reach, py+a*reach), piece(px+b*reach, py-a*reach)
			if left < 0 || right < 0 || left == right {
				continue
			}
			if d := math.Hypot(px-t.X, py-t.Y); d < best {
				x, y, dx, dy, best = px, py, a, b, d
			}
		}
		if math.IsInf(best, 1) {
			continue
		}
		// Canonical orientation makes reversed input segments equivalent.
		if dy < 0 || dy == 0 && dx < 0 {
			dx, dy = -dx, -dy
		}
		half := rules.ViaD + candidate.Width
		offset := math.Ceil(o.Neck/(2*rules.Grid)) * rules.Grid
		width := o.Neck + 2*math.Max(0, o.Clr-rules.Clr)
		var out []board.Seg
		for _, slope := range []float64{1, -1, 0} {
			cx, cy := x+dx*offset*slope, y+dy*offset*slope
			u, v := half*(dy-dx*slope), half*(-dx-dy*slope)
			out = append(out, board.Seg{Net: pl.Net, Layer: pl.Layer, W: width, X1: cx - u, Y1: cy - v, X2: cx + u, Y2: cy + v})
		}
		return out
	}
	return nil
}
