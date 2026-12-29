package negotiated

import (
	"math"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/check"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

type joint struct {
	x, y  float64
	layer int
}

// 只接收两焊盘间无分支的完整链。换层必须由原有过孔明确连接。
func copperChain(b *board.Board, net string, r route.Rules) []joint {
	pads := b.PadsOf(net)
	if len(pads) != 2 {
		return nil
	}
	links := map[joint][]joint{}
	edges := 0
	add := func(a, z joint) { links[a] = append(links[a], z); links[z] = append(links[z], a); edges++ }
	for _, s := range b.Segs {
		if s.Net != net {
			continue
		}
		if s.W != r.Width || s.Layer < 0 || s.Layer > 1 || (s.X1 == s.X2 && s.Y1 == s.Y2) {
			return nil
		}
		add(joint{s.X1, s.Y1, s.Layer}, joint{s.X2, s.Y2, s.Layer})
	}
	for _, v := range b.Vias {
		if v.Net != net {
			continue
		}
		if v.D != r.ViaD {
			return nil
		}
		add(joint{v.X, v.Y, 0}, joint{v.X, v.Y, 1})
	}
	onPad := func(a joint, p board.Pad) bool {
		return p.Layers>>a.layer&1 != 0 && p.PointDistance(geom.Pt{X: a.x, Y: a.y}) < 1e-6
	}
	var path []joint
	for a, out := range links {
		if len(out) > 2 {
			return nil
		}
		if len(out) == 1 && onPad(a, pads[0]) {
			path = append(path, a)
		}
	}
	if len(path) != 1 {
		return nil
	}
	for len(path) <= edges {
		i := len(path) - 1
		for _, next := range links[path[i]] {
			if i == 0 || next != path[i-1] {
				path = append(path, next)
				break
			}
		}
		if len(path) == i+1 {
			return nil
		}
	}
	if !onPad(path[edges], pads[1]) {
		return nil
	}
	return path
}

type splice struct {
	ends     []joint // 不含真实焊盘，只记录保留铜上的切点
	padFirst bool    // 单切点时，窗口内是否为原链的起点
	keep     route.PlanNet
}

// 沿旧线寻找落在网格上的切点，不吸附或平移原铜。只替换进入窗口的连续一段。
func cutChain(path []joint, p *route.Problem, center geom.Pt, radius float64) (splice, bool) {
	var s splice
	inside := func(a joint) bool { return math.Hypot(a.x-center.X, a.y-center.Y) <= radius }
	if len(path) < 2 {
		return s, false
	}
	start, end := inside(path[0]), inside(path[len(path)-1])
	if start && end {
		return s, false
	}
	want := 2
	if start || end {
		want = 1
		s.padFirst = start
	}
	for i, a := range path[:len(path)-1] {
		z := path[i+1]
		if a.layer != z.layer {
			if !inside(a) {
				s.keep.Vias = append(s.keep.Vias, [2]float64{a.x, a.y})
			}
			continue
		}
		if geom.SegPt(geom.Pt{X: a.x, Y: a.y}, geom.Pt{X: z.x, Y: z.y}, center) >= radius && !inside(a) && !inside(z) {
			s.keep.Lines = append(s.keep.Lines, route.Line{Layer: a.layer, X1: a.x, Y1: a.y, X2: z.x, Y2: z.y})
			continue
		}
		// 一条长线可能穿过整个窗口，两个端点都需要保留。
		for _, side := range [][2]joint{{a, z}, {z, a}} {
			start, end := side[0], side[1]
			if inside(start) {
				continue
			}
			anchor, ok := cutPoint(start, end, p, center, radius)
			if !ok {
				return splice{}, false
			}
			s.ends = append(s.ends, anchor)
			s.keep.Lines = append(s.keep.Lines, route.Line{Layer: start.layer, X1: start.x, Y1: start.y, X2: anchor.x, Y2: anchor.y})
		}
	}
	return s, len(s.ends) == want
}

// 求直线进入圆形窗口的交点，再沿原线向外取第一个网格点。
func cutPoint(a, z joint, p *route.Problem, center geom.Pt, radius float64) (joint, bool) {
	dx, dy := z.x-a.x, z.y-a.y
	if dx != 0 && dy != 0 && math.Abs(dx) != math.Abs(dy) {
		return joint{}, false
	}
	length := math.Hypot(dx, dy)
	if length == 0 {
		return joint{}, false
	}
	ux, uy := dx/length, dy/length
	x, y := center.X-a.x, center.Y-a.y
	normal := x*uy - y*ux
	dist := x*ux + y*uy - math.Sqrt(math.Max(0, radius*radius-normal*normal))
	axis, origin, dir := a.x, p.X0, ux
	if dx == 0 {
		axis, origin, dir = a.y, p.Y0, uy
	}
	step := math.Copysign(p.Rules.Grid, dir)
	d := (origin + math.Floor((axis+dist*dir-origin)/step)*step - axis) / dir
	if d <= 0 || d >= length {
		return joint{}, false
	}
	x, y = a.x+d*ux, a.y+d*uy
	gx, gy := p.XY(p.Cell(x, y))
	if math.Abs(gx-x)+math.Abs(gy-y) > 1e-7 || gx < p.X0 || gy < p.Y0 || gx > p.X0+float64(p.NX-1)*p.Rules.Grid || gy > p.Y0+float64(p.NY-1)*p.Rules.Grid {
		return joint{}, false
	}
	return joint{gx, gy, a.layer}, true
}

func probeSplice(full, base *board.Board, requests, trial []NetSpec, grid *route.Problem, variant int, costs [route.NL]float64, limits check.Limits, deadline time.Time, log func(string, ...any)) Result {
	name := trial[2].Net
	path := copperChain(full, name, grid.Rules)
	if len(path) == 0 {
		return Result{}
	}
	var center geom.Pt
	best := math.Inf(1)
	for _, v := range full.Vias {
		if v.Net != trial[1].Net {
			continue
		}
		for _, pad := range grid.Nets[0].Pads {
			if d := math.Hypot(v.X-pad.X, v.Y-pad.Y); d < best {
				best = d
				center = geom.Pt{X: v.X, Y: v.Y}
			}
		}
	}
	if math.IsInf(best, 1) {
		return Result{}
	}
	// 折返线可能在大窗口内多次进出。最后只为单端尝试更小的窗口。
	for _, scale := range []float64{2, 3, 4, 1} {
		if !time.Now().Before(deadline) {
			break
		}
		radius := scale * (grid.Rules.ViaD + grid.Rules.Clr)
		cut, ok := cutChain(path, grid, center, radius)
		if !ok || (scale == 1 && len(cut.ends) != 1) {
			continue
		}
		work := base.Clone()
		for _, l := range cut.keep.Lines {
			work.Segs = append(work.Segs, board.Seg{Net: name, Layer: l.Layer, X1: l.X1, Y1: l.Y1, X2: l.X2, Y2: l.Y2, W: grid.Rules.Width})
		}
		for _, v := range cut.keep.Vias {
			work.Vias = append(work.Vias, board.Via{Net: name, X: v[0], Y: v[1], D: grid.Rules.ViaD})
		}
		p := route.Build(work, names(trial), nil, grid.Rules)
		fans, ok := route.EscapePair(p, variant, deadline)
		if !ok {
			continue
		}
		var fixed *route.Problem
		if len(fans) == 2 && time.Now().Before(deadline) {
			candidate := route.Build(work, names(trial), fans, grid.Rules)
			if cut.reachable(candidate) {
				log("pair escape %s + %s: vias %v %v\n", fans[0].Pad, fans[1].Pad, fans[0].Via, fans[1].Via)
				fixed = candidate
			}
		}
		if fixed != nil {
			p = fixed
		} else {
			if !time.Now().Before(deadline) || !cut.reachable(p) {
				continue
			}
			log("pair escape unavailable for %s + %s, keep reservation\n", trial[0].Net, trial[1].Net)
		}
		if !time.Now().Before(deadline) {
			break
		}
		log("splice %s: %.1f mil, anchors %v, retained %d tracks and %d vias\n", name, radius, cut.ends, len(cut.keep.Lines), len(cut.keep.Vias))
		outs, st := route.Solve(p, route.Options{
			RetryCorridor: fixed != nil, Iters: 4, RipRounds: 2, Deadline: deadline, LayerCost: costs,
		})
		if st.PriorityTried {
			log("priority retry %s + %s: %d unrouted after %d iterations\n", trial[0].Net, trial[1].Net, st.Unrouted, st.Iterations)
		} else if st.Iterations > 4 {
			log("corridor retry %s + %s: %d unrouted after %d iterations\n", trial[0].Net, trial[1].Net, st.Unrouted, st.Iterations)
		}
		plans := route.ToPlan(p, outs)
		plans[2].Lines = append(plans[2].Lines, cut.keep.Lines...)
		plans[2].Vias = append(plans[2].Vias, cut.keep.Vias...)
		result := checkedPlans(base, requests, plans, st, limits)
		if st.Unrouted != 0 {
			log("splice result %s: failed %v, checks not run\n", name, result.Failed)
		} else {
			log("splice result %s: gained %v, violations %d\n", name, result.Gained, len(result.Violations))
		}
		return result
	}
	return Result{}
}

// 固定引线后，原切点和三个网络仍须可达。使用候选自己的网格，避免污染回退方案。
func (cut splice) reachable(p *route.Problem) bool {
	for _, n := range p.Nets[:2] {
		if len(n.Pads) != 2 {
			return false
		}
	}
	// copperChain 和 Build 均按 PadsOf 顺序处理。若网格丢掉了不可达
	// 焊盘，就不能再按位置选端点。保留真实焊盘的所有入口和层掩码。
	original := p.Nets[2].Pads
	var pads []route.PadCells
	if len(cut.ends) == 1 {
		if len(original) != 2 {
			return false
		}
		if cut.padFirst {
			pads = append(pads, original[0])
		}
	}
	for _, a := range cut.ends {
		c := p.Cell(a.x, a.y)
		if v := p.St[a.layer][c]; v != 0 && v != 3 {
			return false
		}
		pads = append(pads, route.PadCells{Virtual: true, X: a.x, Y: a.y, Cells: []int32{c}, Masks: []uint8{1 << a.layer}})
	}
	if len(cut.ends) == 1 && !cut.padFirst {
		pads = append(pads, original[1])
	}
	if len(pads) != 2 {
		return false
	}
	p.Nets[2].Pads = pads
	blocked := route.BlockedPairs(p)
	return !blocked[0] && !blocked[1] && !blocked[2]
}
