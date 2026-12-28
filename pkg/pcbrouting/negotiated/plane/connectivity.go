package plane

import (
	"fmt"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/board"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/geom"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting/negotiated/route"
)

// ConnectivityReport 只诊断同一片铜内原本相连、试布后分开的端子对。各铜皮分别计数。
// Bridged 模型找到了替代路径，Unresolved 表示此模型未找到。
// 两者都不改变逐层检查的结果，也不能证明回流质量。
type ConnectivityReport struct {
	Layer               int
	Net                 string
	Bridged, Unresolved int64
}

// FixedLinks 可额外纳入既有同网线段和已核实的金属化通孔焊盘。
// PlatedPads 使用同一 b.Pads 的下标。缺少孔壁和跨层证据时留空。
type FixedLinks struct {
	Tracks     bool
	PlatedPads map[int]bool
}

type contacts struct {
	parent []int
	links  map[int]int
}

func (g *contacts) root(i int) int {
	for i != g.parent[i] {
		g.parent[i] = g.parent[g.parent[i]]
		i = g.parent[i]
	}
	return i
}

// 每个端子在每片铜皮上都有独立节点。用板内过孔序号跨层合并，
// 不按显示名称、舍入后的坐标或多层焊盘掩码推断孔壁导通。
func (g *contacts) add(base baseline, plans []route.PlanNet, fixed FixedLinks) ([]int, []int32) {
	rs, _, labels := base.rasterize(plans)
	pieces := map[int32]int{}
	nodes := make([]int, len(base.terms))
	local := make([]int32, len(nodes))
	for i, t := range base.terms {
		id := len(g.parent)
		g.parent = append(g.parent, id)
		nodes[i] = id
		piece := rs.piece(labels, t)
		local[i] = piece
		if piece >= 0 {
			if first, ok := pieces[piece]; ok {
				g.parent[id] = g.root(first)
			} else {
				pieces[piece] = id
			}
		}
		link := t.via
		if link == 0 && fixed.PlatedPads[t.pad] {
			link = -1 - t.pad
		}
		if link != 0 {
			if prev, ok := g.links[link]; ok {
				g.parent[g.root(id)] = g.root(prev)
			} else {
				g.links[link] = id
			}
		}
	}
	return nodes, local
}

// 连接与同层端子或其他线段直接接触的固定线段。端子沿用网格模型的矩形或圆形。
// 不推断线段中途和铜皮的接触，只作为诊断。
func (g *contacts) tracks(base baseline, nodes []int, segs []board.Seg) {
	type trace struct {
		a, b geom.Pt
		r    float64
		id   int
	}
	var prev []trace
	for _, s := range segs {
		if s.Net != base.net || s.Layer != base.layer || s.W <= 0 {
			continue
		}
		a, b := geom.Pt{X: s.X1, Y: s.Y1}, geom.Pt{X: s.X2, Y: s.Y2}
		id := len(g.parent)
		g.parent = append(g.parent, id)
		for i, t := range base.terms {
			if geom.SegRect(a, b, t.rect) <= s.W/2+t.r {
				g.parent[g.root(nodes[i])] = g.root(id)
			}
		}
		for _, x := range prev {
			if geom.SegSeg(a, b, x.a, x.b) <= s.W/2+x.r {
				g.parent[g.root(x.id)] = g.root(id)
			}
		}
		prev = append(prev, trace{a, b, s.W / 2, id})
	}
}

// CompareConnectivity 在双层板上对照静态铜皮与信号试布。只读，不作为写入判据。
// 只计算原有端子对，输入铜皮网络须保持固定。
func CompareConnectivity(b *board.Board, plans []route.PlanNet, net string, o Options, fixed FixedLinks) ([]ConnectivityReport, error) {
	if !b.DualLayer || net == "" || o.Grid <= 0 {
		return nil, fmt.Errorf("need a two-layer board, plane net and positive grid")
	}
	for _, p := range plans {
		if p.Net == net && !p.Failed {
			return nil, fmt.Errorf("plane net %q must stay fixed", net)
		}
	}
	g := contacts{links: map[int]int{}}
	type layer struct {
		nodes      []int
		was, local []int32
	}
	var layers []layer
	var reports []ConnectivityReport
	var mask uint8
	for _, pl := range b.Planes {
		if pl.Net != net {
			continue
		}
		if pl.Layer != 0 && pl.Layer != 1 {
			return nil, fmt.Errorf("invalid layer %d", pl.Layer)
		}
		mask |= 1 << pl.Layer
		base := prepare(b, pl, o)
		nodes, local := g.add(base, plans, fixed)
		if fixed.Tracks {
			g.tracks(base, nodes, b.Segs)
		}
		layers = append(layers, layer{nodes, base.was, local})
		reports = append(reports, ConnectivityReport{Layer: pl.Layer, Net: net})
	}
	if mask != 3 {
		return nil, fmt.Errorf("need %q pours on both layers", net)
	}
	// 按原连通分量和跨层连通分量分桶，避免枚举所有端子对。
	for j, l := range layers {
		same := map[[2]int32]int64{}
		old := map[int32]int64{}
		joint := map[[2]int]int64{}
		for i, id := range l.nodes {
			w := l.was[i]
			if w < 0 {
				continue
			}
			key := [2]int{int(w), g.root(id)}
			reports[j].Unresolved += old[w] - joint[key]
			reports[j].Bridged += joint[key]
			if l.local[i] >= 0 {
				local := [2]int32{w, l.local[i]}
				reports[j].Bridged -= same[local]
				same[local]++
			}
			old[w]++
			joint[key]++
		}
	}
	return reports, nil
}
