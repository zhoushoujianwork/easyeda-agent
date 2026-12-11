package app

// pcb_tidy.go — `easyeda pcb tidy`：一键整理布局的纯计算核。
//
// 现场问题（2026-12-11 PD 板案例录制）：布局完成的板上不少器件本体/丝印外框
// 互相压住、焊接空间不够，但 layout-lint 的 overlap/tight 按**焊盘并集**判
//（这是对的 —— 它证明可制造），DRC 也不查器件本体，于是“看起来叠在一起”的板
// 照样过了检查。refine 只会对齐网格，place-constrained 只管它自己新引入的问题。
// 缺的是一个**修**的动作：把已经叠在一起的器件推开到留够装配间距，再把摆得
// 太散的小件往有连线的邻居收紧。
//
// 判据（与 references/pcb-layout.md「观感与装配余量」一致）：
//   - 包络 = 渲染 bbox（含丝印外框与位号，非 IPC courtyard），同装配面才比较；
//   - 相邻包络至少留 gap（默认 20mil = 0.5mm；手焊 profile 的 minGap 更大时取大）；
//   - lint 已判为有意为之的 altFit 堆叠（同网集并联/装配选项）与连接器壳下垫件
//     不拆开 —— 与 layout-lint 单一口径，不把好板改坏。
//
// 算法（确定性，所有遍历按位号排序）：
//  1. separate：反复对每个冲突对沿穿透较小的轴做最小推开，按面积分摊位移
//     （小件多让，大件少让，不可动件不让），每轮合并后统一落位（Jacobi），并把
//     包络夹回板框内；
//  2. compact：可动小件（非连接器、非主芯片）沿“同网邻居焊盘重心”方向二分出
//     不产生新冲突的最大步长，减少无谓的松散；
//  3. 落 5mil 格（落格后仍无冲突才采用），超出位移预算的件整件放弃（保持原位）；
//  4. 用 layout-lint 同一个纯核（analyzePcbLayout）复算：任何 move 新引入的
//     短路/重叠/出板框都撤回，宁可留旧问题也不制造新问题。
//
// 只平移不旋转；已布线的板默认拒绝写入（搬件会扯断走线）。

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

const (
	tidyDefaultGapMil      = 20.0  // 0.5mm：完整包络之间的最小装配/观感间距
	tidyDefaultMaxShiftMil = 400.0 // 单件位移预算：超出说明需要重排，不是整理
	tidyGridMil            = 5.0
	tidySeparatePasses     = 300
	tidyCompactPasses      = 6
	tidyMainPins           = 8  // 不同焊盘数 ≥ 它视为主芯片：锚定不收紧
	tidyBigNetPads         = 12 // 焊盘数超过它的网（GND/电源母线）不当作“邻居”关系
	tidyEps                = 0.01
)

type pcbTidyOpts struct {
	GapMil      float64
	MaxShiftMil float64
	Compact     bool
	// Fixed 是额外指定不动的位号（大写）；锁定件与虚拟组固定成员由调用方并入。
	Fixed map[string]string
	// MoveConnectors 允许推动连接器/安装孔（默认它们是板边定位件，不动）。
	MoveConnectors bool
}

func defaultPcbTidyOpts() pcbTidyOpts {
	return pcbTidyOpts{GapMil: tidyDefaultGapMil, MaxShiftMil: tidyDefaultMaxShiftMil, Compact: true}
}

type pcbTidyConflict struct {
	A    string  `json:"a"`
	B    string  `json:"b"`
	Side string  `json:"side,omitempty"`
	Gap  float64 `json:"gapMil"` // 负数 = 包络相交深度
}

type pcbTidyPlan struct {
	GapMil          float64           `json:"gapMil"`
	Components      int               `json:"components"`
	Movable         int               `json:"movable"`
	ConflictsBefore []pcbTidyConflict `json:"conflictsBefore"`
	ConflictsAfter  []pcbTidyConflict `json:"conflictsAfter"`
	Moves           []refineMove      `json:"moves"`
	// Kept 是被护栏留在原位的件及原因（超预算 / 会引入新 blocking）。
	Kept           []string `json:"kept,omitempty"`
	BlockingBefore int      `json:"blockingBefore"`
	BlockingAfter  int      `json:"blockingAfter"`
	SpreadBefore   float64  `json:"neighborDistanceBeforeMil"`
	SpreadAfter    float64  `json:"neighborDistanceAfterMil"`
	Exempt         []string `json:"exemptPairs,omitempty"`
	Warnings       []string `json:"warnings,omitempty"`
}

// tidyPart 是整理用的可变投影：包络随位移平移。
type tidyPart struct {
	idx      int
	des      string
	layer    int
	box      layoutBBox
	dx, dy   float64
	fixed    bool
	compact  bool // 允许收紧
	area     float64
	outside0 bool // 原本就有包络在板框外：不强行夹回
}

func (p *tidyPart) cur() layoutBBox {
	return layoutBBox{MinX: p.box.MinX + p.dx, MinY: p.box.MinY + p.dy, MaxX: p.box.MaxX + p.dx, MaxY: p.box.MaxY + p.dy}
}

func tidySideName(layer int) string {
	switch layer {
	case 1:
		return "top"
	case 2:
		return "bottom"
	}
	return ""
}

func tidyPairKey(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return a + "|" + b
}

// tidyGapOf 返回两包络的“欠缺量”：>0 表示离 gap 还差多少（含相交深度）。
// 两轴都欠缺才算冲突；返回各轴需要的推开量。
func tidyShortfall(a, b layoutBBox, gap float64) (px, py float64, conflict bool) {
	px = math.Min(a.MaxX, b.MaxX) - math.Max(a.MinX, b.MinX) + gap
	py = math.Min(a.MaxY, b.MaxY) - math.Max(a.MinY, b.MinY) + gap
	return px, py, px > tidyEps && py > tidyEps
}

func tidyConflicts(parts []*tidyPart, exempt map[string]bool, gap float64) []pcbTidyConflict {
	var out []pcbTidyConflict
	for i := 0; i < len(parts); i++ {
		for j := i + 1; j < len(parts); j++ {
			a, b := parts[i], parts[j]
			if !sameAssemblySide(a.layer, b.layer) || exempt[tidyPairKey(a.des, b.des)] {
				continue
			}
			ab, bb := a.cur(), b.cur()
			if _, _, c := tidyShortfall(ab, bb, gap); !c {
				continue
			}
			g := rectGap(ab, bb)
			if ox, oy, ov := overlapExtent(ab, bb); ov {
				g = -math.Min(ox, oy)
			}
			side := tidySideName(a.layer)
			if side == "" {
				side = tidySideName(b.layer)
			}
			out = append(out, pcbTidyConflict{A: a.des, B: b.des, Side: side, Gap: math.Round(g*10) / 10})
		}
	}
	return out
}

// planPcbTidy 在快照上计算整理方案（纯函数，不读写编辑器）。
func planPcbTidy(snap *boardSnapshot, opts pcbTidyOpts) pcbTidyPlan {
	if opts.GapMil <= 0 {
		opts.GapMil = tidyDefaultGapMil
	}
	if opts.MaxShiftMil <= 0 {
		opts.MaxShiftMil = tidyDefaultMaxShiftMil
	}
	plan := pcbTidyPlan{GapMil: opts.GapMil, Components: len(snap.Components)}
	outline := outlineBBoxOf(snap)
	if outline == nil {
		plan.Warnings = append(plan.Warnings, "board outline unavailable — parts are not kept inside the board and off-board is not re-checked")
	}

	// lint 纯核基线：有意的堆叠/壳下垫件豁免，blocking 计数作为“不得变坏”的底线。
	minGap := 0.0
	if snap.Rules != nil {
		minGap = snap.Rules.toPcbRules().clearanceMil
	}
	baseComps, basePads := snap.toLayoutComps()
	base := analyzePcbLayout(baseComps, basePads, outline, minGap)
	baseKeys := blockingKeySet(&base)
	plan.BlockingBefore = len(baseKeys)
	exempt := map[string]bool{}
	for _, f := range append(append([]pcbLFinding{}, base.AltFitStacks...), base.UnderShellPairs...) {
		exempt[tidyPairKey(f.A, f.B)] = true
		plan.Exempt = append(plan.Exempt, f.A+"↔"+f.B)
	}
	sort.Strings(plan.Exempt)

	// 投影可动集合。
	order := make([]int, 0, len(snap.Components))
	for i := range snap.Components {
		order = append(order, i)
	}
	sort.SliceStable(order, func(a, b int) bool {
		return snap.Components[order[a]].Designator < snap.Components[order[b]].Designator
	})
	var parts []*tidyPart
	byDes := map[string]*tidyPart{}
	noBox := 0
	for _, i := range order {
		c := snap.Components[i]
		if c.BBox == nil || !allFinite(c.X, c.Y, c.BBox.MinX, c.BBox.MinY, c.BBox.MaxX, c.BBox.MaxY) {
			noBox++
			continue
		}
		key := strings.ToUpper(strings.TrimSpace(c.Designator))
		p := &tidyPart{idx: i, des: c.Designator, layer: c.Layer, box: *c.BBox,
			area: math.Max(1, (c.BBox.MaxX-c.BBox.MinX)*(c.BBox.MaxY-c.BBox.MinY))}
		_, userFixed := opts.Fixed[key]
		edgePart := isBoardConnector(c) || tidyIsMountingHole(c) || tidyIsAntenna(c)
		p.fixed = userFixed || c.ID == "" || (edgePart && !opts.MoveConnectors)
		p.compact = !p.fixed && !edgePart && tidyDistinctPads(c) < tidyMainPins
		if outline != nil {
			p.outside0 = c.BBox.MinX < outline.MinX || c.BBox.MinY < outline.MinY || c.BBox.MaxX > outline.MaxX || c.BBox.MaxY > outline.MaxY
		}
		if !p.fixed {
			plan.Movable++
		}
		parts = append(parts, p)
		byDes[c.Designator] = p
	}
	if noBox > 0 {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("%d component(s) have no readable bbox — not checked and not moved", noBox))
	}
	plan.ConflictsBefore = tidyConflicts(parts, exempt, opts.GapMil)

	neighbors := tidyNeighborTargets(snap)
	plan.SpreadBefore = tidyNeighborSpread(snap, parts, neighbors)

	// 护栏拦下的件改为不可动后**整轮重算**：只把它退回原位会让邻居的推开量失去
	// 依据（邻居是按它也会让开算的），重算才能保证结果自洽。每轮至少多固定一件，
	// 必然收敛。
	for round := 0; round <= len(parts); round++ {
		for _, p := range parts {
			p.dx, p.dy = 0, 0
		}
		tidySeparate(parts, exempt, opts.GapMil, outline)
		if opts.Compact {
			tidyCompact(snap, parts, exempt, opts.GapMil, opts.MaxShiftMil, outline, neighbors)
		}
		tidySnapToGrid(snap, parts, exempt, opts.GapMil, outline)

		pinned := 0
		// 预算护栏：超预算的整件留在原位（截断会把件放到既不是原位也不是目标的位置）。
		for _, p := range parts {
			if p.fixed {
				continue
			}
			if s := math.Hypot(p.dx, p.dy); s > opts.MaxShiftMil {
				plan.Kept = append(plan.Kept, fmt.Sprintf("%s: needs %.0f mil > %.0f mil budget — left in place (rearrange this area with `pcb auto-place` / `pcb place-constrained` instead)", p.des, s, opts.MaxShiftMil))
				p.fixed, p.compact = true, false
				pinned++
			}
		}
		if pinned > 0 {
			continue
		}
		// lint 纯核复算：新引入短路/重叠/出板框的件固定后重算。
		moves := tidyMoves(snap, parts)
		virtual := buildVirtualComps(snap, tidyAsApMoves(moves))
		after := layoutOfVirtual(virtual, outline, minGap)
		plan.BlockingAfter = len(blockingKeySet(&after))
		for _, d := range newBlockingOffenders(&after, baseKeys, virtual) {
			if p := byDes[d]; p != nil && !p.fixed {
				plan.Kept = append(plan.Kept, d+": its move would introduce a short/overlap/off-board finding — left in place")
				p.fixed, p.compact = true, false
				pinned++
			}
		}
		if pinned == 0 {
			break
		}
	}
	for _, p := range parts {
		if p.fixed {
			p.dx, p.dy = 0, 0
		}
	}

	plan.Moves = tidyMoves(snap, parts)
	plan.ConflictsAfter = tidyConflicts(parts, exempt, opts.GapMil)
	plan.SpreadAfter = tidyNeighborSpread(snap, parts, neighbors)
	if plan.Moves == nil {
		plan.Moves = []refineMove{}
	}
	if plan.ConflictsBefore == nil {
		plan.ConflictsBefore = []pcbTidyConflict{}
	}
	if plan.ConflictsAfter == nil {
		plan.ConflictsAfter = []pcbTidyConflict{}
	}
	return plan
}

func tidyIsMountingHole(c boardComp) bool {
	des := strings.ToUpper(strings.TrimSpace(c.Designator))
	return strings.HasPrefix(des, "MH") || (strings.HasPrefix(des, "H") && len(des) > 1 && des[1] >= '0' && des[1] <= '9')
}

// tidyIsAntenna：天线是机械定位件（与 auto-place 的 RF 约定一致），不推不收。
func tidyIsAntenna(c boardComp) bool {
	des := strings.ToUpper(strings.TrimSpace(c.Designator))
	return strings.HasPrefix(des, "ANT") || (strings.HasPrefix(des, "AE") && len(des) > 2 && des[2] >= '0' && des[2] <= '9') ||
		strings.Contains(strings.ToLower(c.Name+" "+c.Device), "antenna")
}

func tidyDistinctPads(c boardComp) int {
	seen := map[string]bool{}
	for _, p := range c.Pads {
		seen[p.Number] = true
	}
	return len(seen)
}

// tidySeparate 反复做最小推开直到无冲突或到轮数上限。
func tidySeparate(parts []*tidyPart, exempt map[string]bool, gap float64, outline *layoutBBox) {
	for pass := 0; pass < tidySeparatePasses; pass++ {
		ddx := make([]float64, len(parts))
		ddy := make([]float64, len(parts))
		hit := false
		for i := 0; i < len(parts); i++ {
			for j := i + 1; j < len(parts); j++ {
				a, b := parts[i], parts[j]
				if (a.fixed && b.fixed) || !sameAssemblySide(a.layer, b.layer) || exempt[tidyPairKey(a.des, b.des)] {
					continue
				}
				ab, bb := a.cur(), b.cur()
				px, py, c := tidyShortfall(ab, bb, gap)
				if !c {
					continue
				}
				hit = true
				// 份额：小件多让；不可动件不让。
				wa, wb := b.area/(a.area+b.area), a.area/(a.area+b.area)
				if a.fixed {
					wa, wb = 0, 1
				} else if b.fixed {
					wa, wb = 1, 0
				}
				acx, acy := (ab.MinX+ab.MaxX)/2, (ab.MinY+ab.MaxY)/2
				bcx, bcy := (bb.MinX+bb.MaxX)/2, (bb.MinY+bb.MaxY)/2
				need := 0.5 // 超推半 mil，避免浮点停在边界上反复
				if px <= py {
					dir := 1.0
					if acx < bcx || (acx == bcx && a.des < b.des) {
						dir = -1
					}
					ddx[i] += dir * (px + need) * wa
					ddx[j] -= dir * (px + need) * wb
				} else {
					dir := 1.0
					if acy < bcy || (acy == bcy && a.des < b.des) {
						dir = -1
					}
					ddy[i] += dir * (py + need) * wa
					ddy[j] -= dir * (py + need) * wb
				}
			}
		}
		if !hit {
			return
		}
		for i, p := range parts {
			if p.fixed {
				continue
			}
			p.dx += ddx[i]
			p.dy += ddy[i]
			tidyClampInside(p, outline)
		}
	}
}

// tidyClampInside 把包络夹回板框内（原本就在框外的件不强求，框比件小时也放弃）。
func tidyClampInside(p *tidyPart, outline *layoutBBox) {
	if outline == nil || p.outside0 {
		return
	}
	b := p.cur()
	if b.MaxX-b.MinX > outline.MaxX-outline.MinX || b.MaxY-b.MinY > outline.MaxY-outline.MinY {
		return
	}
	if b.MinX < outline.MinX {
		p.dx += outline.MinX - b.MinX
	} else if b.MaxX > outline.MaxX {
		p.dx -= b.MaxX - outline.MaxX
	}
	if b.MinY < outline.MinY {
		p.dy += outline.MinY - b.MinY
	} else if b.MaxY > outline.MaxY {
		p.dy -= b.MaxY - outline.MaxY
	}
}

// tidyFree 判断 p 落在当前偏移时是否与所有同面件保持 gap 且在板框内。
func tidyFree(p *tidyPart, parts []*tidyPart, exempt map[string]bool, gap float64, outline *layoutBBox) bool {
	b := p.cur()
	if outline != nil && !p.outside0 {
		if b.MinX < outline.MinX-tidyEps || b.MinY < outline.MinY-tidyEps || b.MaxX > outline.MaxX+tidyEps || b.MaxY > outline.MaxY+tidyEps {
			return false
		}
	}
	for _, o := range parts {
		if o == p || !sameAssemblySide(p.layer, o.layer) || exempt[tidyPairKey(p.des, o.des)] {
			continue
		}
		if _, _, c := tidyShortfall(b, o.cur(), gap); c {
			return false
		}
	}
	return true
}

// tidyNeighborTargets：每件 → 同网（非大网）其它件焊盘的坐标列表，按件索引。
func tidyNeighborTargets(snap *boardSnapshot) map[int][][2]float64 {
	netPads := map[string][]struct {
		comp int
		x, y float64
	}{}
	for i, c := range snap.Components {
		for _, p := range c.Pads {
			if strings.TrimSpace(p.Net) == "" || !allFinite(p.X, p.Y) {
				continue
			}
			netPads[p.Net] = append(netPads[p.Net], struct {
				comp int
				x, y float64
			}{i, p.X, p.Y})
		}
	}
	out := map[int][][2]float64{}
	nets := make([]string, 0, len(netPads))
	for n := range netPads {
		nets = append(nets, n)
	}
	sort.Strings(nets)
	for _, n := range nets {
		pads := netPads[n]
		if len(pads) > tidyBigNetPads || isGndNetName(n) {
			continue
		}
		for _, a := range pads {
			for _, b := range pads {
				if a.comp != b.comp {
					out[a.comp] = append(out[a.comp], [2]float64{b.x, b.y})
				}
			}
		}
	}
	return out
}

// tidyNeighborSpread 是所有可收紧件到其邻居重心的距离之和（报告用，越小越紧凑）。
func tidyNeighborSpread(snap *boardSnapshot, parts []*tidyPart, nb map[int][][2]float64) float64 {
	sum := 0.0
	for _, p := range parts {
		if !p.compact {
			continue
		}
		pts := nb[p.idx]
		if len(pts) == 0 {
			continue
		}
		tx, ty := tidyCentroid(pts)
		b := p.cur()
		sum += math.Hypot(tx-(b.MinX+b.MaxX)/2, ty-(b.MinY+b.MaxY)/2)
	}
	return math.Round(sum)
}

func tidyCentroid(pts [][2]float64) (float64, float64) {
	var x, y float64
	for _, q := range pts {
		x += q[0]
		y += q[1]
	}
	return x / float64(len(pts)), y / float64(len(pts))
}

// tidyCompact 让可收紧件沿邻居重心方向走到最近的合法位置（二分最大步长）。
// 邻居焊盘坐标取规划前的值：主芯片与连接器不收紧，目标稳定、结果确定。
// 收紧量受位移预算约束（留一格余量给落格），收紧永远不会让件超预算被弃。
func tidyCompact(snap *boardSnapshot, parts []*tidyPart, exempt map[string]bool, gap, maxShift float64, outline *layoutBBox, nb map[int][][2]float64) {
	for pass := 0; pass < tidyCompactPasses; pass++ {
		movedAny := false
		for _, p := range parts {
			if !p.compact || len(nb[p.idx]) == 0 {
				continue
			}
			tx, ty := tidyCentroid(nb[p.idx])
			b := p.cur()
			vx, vy := tx-(b.MinX+b.MaxX)/2, ty-(b.MinY+b.MaxY)/2
			// 只走到“包络边缘贴近目标”为止，不追求压到焊盘上。
			dist := math.Hypot(vx, vy)
			half := math.Hypot(b.MaxX-b.MinX, b.MaxY-b.MinY) / 2
			if dist <= half+gap {
				continue
			}
			scale := (dist - half - gap) / dist
			vx, vy = vx*scale, vy*scale
			ox, oy := p.dx, p.dy
			lo, hi := 0.0, 1.0
			for k := 0; k < 14; k++ {
				mid := (lo + hi) / 2
				p.dx, p.dy = ox+vx*mid, oy+vy*mid
				if math.Hypot(p.dx, p.dy) <= maxShift-tidyGridMil && tidyFree(p, parts, exempt, gap, outline) {
					lo = mid
				} else {
					hi = mid
				}
			}
			p.dx, p.dy = ox+vx*lo, oy+vy*lo
			if !tidyFree(p, parts, exempt, gap, outline) || math.Hypot(vx*lo, vy*lo) < 1 {
				p.dx, p.dy = ox, oy
				continue
			}
			movedAny = true
		}
		if !movedAny {
			return
		}
	}
}

// tidySnapToGrid 把移动过的件的锚点落到 5mil 格；四个最近格点都冲突就保留原偏移。
func tidySnapToGrid(snap *boardSnapshot, parts []*tidyPart, exempt map[string]bool, gap float64, outline *layoutBBox) {
	for _, p := range parts {
		if p.fixed || (math.Abs(p.dx) < tidyEps && math.Abs(p.dy) < tidyEps) {
			continue
		}
		c := snap.Components[p.idx]
		ox, oy := p.dx, p.dy
		fx, fy := math.Floor((c.X+ox)/tidyGridMil)*tidyGridMil, math.Floor((c.Y+oy)/tidyGridMil)*tidyGridMil
		cands := [][2]float64{{fx, fy}, {fx + tidyGridMil, fy}, {fx, fy + tidyGridMil}, {fx + tidyGridMil, fy + tidyGridMil}}
		sort.SliceStable(cands, func(i, j int) bool {
			return math.Hypot(cands[i][0]-c.X-ox, cands[i][1]-c.Y-oy) < math.Hypot(cands[j][0]-c.X-ox, cands[j][1]-c.Y-oy)
		})
		snapped := false
		for _, g := range cands {
			p.dx, p.dy = g[0]-c.X, g[1]-c.Y
			if tidyFree(p, parts, exempt, gap, outline) {
				snapped = true
				break
			}
		}
		if !snapped {
			p.dx, p.dy = ox, oy
		}
	}
}

// tidyMoves 把偏移量换成 refineMove（锚点坐标）。
func tidyMoves(snap *boardSnapshot, parts []*tidyPart) []refineMove {
	var out []refineMove
	for _, p := range parts {
		if p.fixed || (math.Abs(p.dx) < tidyEps && math.Abs(p.dy) < tidyEps) {
			continue
		}
		c := snap.Components[p.idx]
		out = append(out, refineMove{ID: c.ID, Designator: c.Designator,
			FromX: c.X, FromY: c.Y, ToX: c.X + p.dx, ToY: c.Y + p.dy,
			HasOriginal: c.ID != "",
			Why:         fmt.Sprintf("shift (%.0f, %.0f) mil", p.dx, p.dy)})
	}
	return out
}

func tidyAsApMoves(moves []refineMove) []apMove {
	out := make([]apMove, 0, len(moves))
	for _, m := range moves {
		out = append(out, apMove{ID: m.ID, Designator: m.Designator, NewX: m.ToX, NewY: m.ToY})
	}
	return out
}
