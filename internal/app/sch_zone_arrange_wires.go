package app

// sch_zone_arrange_wires.go — plain wires that stay drawn through
// `sch zone-arrange --decouple-wires`.
//
// The apply deletes every wire on a moved part and reconnects each pin through a
// marker. For a wire that leaves its zone that is the point of decoupling; for
// the wire from a connector pin to its own pull-down it is damage — `sch check`
// wants a peripheral wired to its core, and a live agent run (2026-12-16)
// refused a passing plan because it would have cut three such wires. So a
// marker-less wire tree whose pins all belong to one planned zone is kept: the
// planner leaves its pins without terminals but with their way out free, and once
// every part has a place this file draws the tree again between the new pin
// positions with block-apply's wire planner (straight, one bend, branch, then the
// A* maze), under the same geometry rules, inside the zone's frame. A tree that
// cannot be drawn goes back to net ports and is listed with the reason; the plan
// is then computed again without it.
//
// The apply draws exactly the planned points (moveKernelOpts.Wires) and reads the
// page back: the pins must be joined by a real wire, not by name.

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// zaKeptWire is one plain-wire tree the plan keeps drawn.
type zaKeptWire struct {
	// Net is the name written on the wire; empty = the wire has none, and is drawn
	// without one again.
	Net  string   `json:"net,omitempty"`
	Zone string   `json:"zone"`
	Pins []string `json:"pins"` // DESIG:PIN, natural order
	// Wires are the polylines to draw, in page coordinates.
	Wires [][][2]float64 `json:"wires,omitempty"`
}

// zaWireFallback is a tree inside one zone that could not be drawn at the new
// positions and is joined by net ports instead (it is in Decoupled too).
type zaWireFallback struct {
	Net    string   `json:"net,omitempty"`
	Zone   string   `json:"zone"`
	Pins   []string `json:"pins"`
	Reason string   `json:"reason"`
}

// zaWireTreeKey identifies a wire tree by the pins it joins.
func zaWireTreeKey(pins []string) string {
	p := make([]string, len(pins))
	for i, s := range pins {
		p[i] = strings.ToUpper(s)
	}
	sort.Strings(p)
	return strings.Join(p, " ")
}

func zaIsPartComp(c layoutComp) bool {
	return c.ComponentType == "part" || c.ComponentType == "" || c.ComponentType == schLayoutPartType
}

// zaPinOutward is the side a pin leaves its part on: the measured direction,
// else the edge of the body it sticks out of.
func zaPinOutward(body layoutBBox, p layoutPin) string {
	if p.Rotation != nil {
		return outwardDirection(acPin{PinRotation: p.Rotation})
	}
	return zfPointSideOf(body, p.X, p.Y)
}

// 同一点可能位于不同导线树上。按物理连通分量去重，不按网名合并。
func zaWireRootsAt(wires []schGroupWire, roots []int) func(float64, float64) map[int]bool {
	return func(x, y float64) map[int]bool {
		out := map[int]bool{}
		for i, w := range wires {
			if w.hasPoint(x, y, schGroupEps) {
				out[roots[i]] = true
			}
		}
		return out
	}
}

// zaZoneWireTrees lists the page's wire trees that carry no marker and join pins
// of two or more parts, all in one zone. Trees on a short symbol are left out
// (the tie path needs a name on both its sides), and so are trees whose wires
// carry two names.
func zaZoneWireTrees(zones map[string]*schZoneClaim, comps []layoutComp, wires []schGroupWire) []zaKeptWire {
	zoneOf := map[string]string{}
	for name, zc := range zones {
		if zc == nil {
			continue
		}
		for _, d := range zc.Parts {
			zoneOf[strings.ToUpper(d)] = name
		}
	}
	roots := tidyWireRoots(wires)
	type tree struct {
		net   string
		bad   bool
		zone  string
		pins  []string
		parts map[string]bool
	}
	trees := map[int]*tree{}
	for i, w := range wires {
		t := trees[roots[i]]
		if t == nil {
			t = &tree{parts: map[string]bool{}}
			trees[roots[i]] = t
		}
		if n := strings.TrimSpace(w.Net); n != "" {
			if t.net != "" && t.net != n {
				t.bad = true
			}
			t.net = n
		}
	}
	at := zaWireRootsAt(wires, roots)
	for _, c := range comps {
		if isSchMarker(c.ComponentType) && c.AnchorAvailable {
			for r := range at(c.X, c.Y) {
				trees[r].bad = true
			}
		}
		if !zaIsPartComp(c) && c.ComponentType != schShortSymbolType {
			continue
		}
		d := label(c)
		zone := zoneOf[strings.ToUpper(d)]
		for _, p := range c.Pins {
			for r := range at(p.X, p.Y) {
				t := trees[r]
				if zone == "" || !zaIsPartComp(c) || zaIsShortPart(d) || (t.zone != "" && t.zone != zone) {
					t.bad = true
					continue
				}
				t.zone = zone
				t.parts[strings.ToUpper(d)] = true
				t.pins = append(t.pins, d+":"+p.Number)
			}
		}
	}
	var out []zaKeptWire
	for _, t := range trees {
		if t.bad || len(t.parts) < 2 {
			continue
		}
		if !zaWireNetNamed(t.net) {
			t.net = "" // the host's own "$1N12" is not a name to write back
		}
		sort.Slice(t.pins, func(i, j int) bool { return tidyDesignatorLess(t.pins[i], t.pins[j]) })
		out = append(out, zaKeptWire{Net: t.net, Zone: t.zone, Pins: t.pins})
	}
	sort.Slice(out, func(i, j int) bool { return zaWireTreeKey(out[i].Pins) < zaWireTreeKey(out[j].Pins) })
	return out
}

// zaKeptPins maps every kept pin ("DESIG:PIN" upper-case) to its tree's key.
func zaKeptPins(kept []zaKeptWire) map[string]string {
	out := map[string]string{}
	for _, k := range kept {
		key := zaWireTreeKey(k.Pins)
		for _, p := range k.Pins {
			out[strings.ToUpper(p)] = key
		}
	}
	return out
}

// zaPlannedPart returns the part as the move kernel will leave it: the same grid
// snap, and for a part turned upright the same quarter turn and pin-midpoint
// centring (schMoveKernelWith, RotCandidates + CenterOnPins).
func zaPlannedPart(live layoutComp, m zaaMemberExec) (layoutComp, error) {
	shift := func(c layoutComp, dx, dy float64) layoutComp {
		c.X, c.Y = c.X+dx, c.Y+dy
		if c.BBox != nil {
			c.BBox = &layoutBBox{MinX: c.BBox.MinX + dx, MinY: c.BBox.MinY + dy, MaxX: c.BBox.MaxX + dx, MaxY: c.BBox.MaxY + dy}
		}
		pins := append([]layoutPin(nil), c.Pins...)
		for i := range pins {
			pins[i].X, pins[i].Y = pins[i].X+dx, pins[i].Y+dy
		}
		c.Pins = pins
		return c
	}
	if !m.Rotate {
		return shift(live, snap5(m.OrigX+m.DX)-live.X, snap5(m.OrigY+m.DY)-live.Y), nil
	}
	for _, turn := range []float64{90, 270} {
		sin := 1.0
		if turn == 270 {
			sin = -1
		}
		rot := func(x, y float64) (float64, float64) { // quarter turn about the anchor, counter-clockwise for 90
			return live.X - sin*(y-live.Y), live.Y + sin*(x-live.X)
		}
		c := live
		r := math.Mod(m.OrigRot+turn, 360)
		c.Rotation = &r
		if live.BBox != nil {
			x0, y0 := rot(live.BBox.MinX, live.BBox.MinY)
			x1, y1 := rot(live.BBox.MaxX, live.BBox.MaxY)
			c.BBox = &layoutBBox{MinX: minF(x0, x1), MinY: minF(y0, y1), MaxX: maxF(x0, x1), MaxY: maxF(y0, y1)}
		}
		c.Pins = append([]layoutPin(nil), live.Pins...)
		for i, p := range live.Pins {
			c.Pins[i].X, c.Pins[i].Y = rot(p.X, p.Y)
			if p.Rotation != nil {
				pr := math.Mod(*p.Rotation+turn, 360)
				c.Pins[i].Rotation = &pr
			}
		}
		if !zaaUprightOK(c.Pins, m.Terms) {
			continue
		}
		mx, my := zaaPinMidpoint(c.Pins)
		return shift(c, snap5(live.X+snap5(m.TargetCX-mx))-live.X, snap5(live.Y+snap5(m.TargetCY-my))-live.Y), nil
	}
	return layoutComp{}, fmt.Errorf("%s 转竖后两个姿态的引脚上下序都与方案不符", m.Desig)
}

// zaPlannedScene is the page as the plan leaves it, before the kept wires: every
// part at its final place, and every planned terminal's stub and marker box.
type zaPlannedScene struct {
	parts map[string]layoutComp // upper-case designator
	stubs []bapWireRoute        // Member = the pin, Net = its net
	flags map[string][]layoutBBox
	marks []layoutComp
}

func zaPlanScene(scene *zaScene, execs []zaaMemberExec) (*zaPlannedScene, error) {
	live := map[string]layoutComp{}
	for _, c := range scene.comps {
		if zaIsPartComp(c) {
			live[strings.ToUpper(label(c))] = c
		}
	}
	out := &zaPlannedScene{parts: map[string]layoutComp{}, flags: map[string][]layoutBBox{}}
	for _, m := range execs {
		d := strings.ToUpper(m.Desig)
		c, err := zaPlannedPart(live[d], m)
		if err != nil {
			return nil, err
		}
		out.parts[d] = c
		for _, t := range m.Terms {
			x, y, ok := tidyPinCoord(c.Pins, t.Pin)
			if !ok {
				return nil, fmt.Errorf("%s:%s 不在器件的引脚里", m.Desig, t.Pin)
			}
			pts := [][2]float64{{x, y}}
			off := t.Offset
			if off <= 0 {
				off = zfStub
			}
			if t.Jog != "" {
				x, y = endpointFor(x, y, moveConnJog, t.Jog)
				pts = append(pts, [2]float64{x, y})
			}
			ex, ey := endpointFor(x, y, off, t.Dir)
			pts = append(pts, [2]float64{ex, ey})
			out.stubs = append(out.stubs, bapWireRoute{Kind: "stub", Net: t.Net, Member: label(c) + ":" + t.Pin, Points: pts})
			box := predictedMarkerBBox(ex, ey, t.Kind, t.Dir, t.Net)
			out.flags[d] = append(out.flags[d], box)
			kind := "netflag"
			if strings.HasPrefix(t.Kind, "net_port") {
				kind = "netport"
			}
			out.marks = append(out.marks, layoutComp{ID: "stub:" + m.Desig + ":" + t.Pin, ComponentType: kind, Net: t.Net,
				X: ex, Y: ey, AnchorAvailable: true, BBox: &box})
		}
	}
	return out, nil
}

// zaDrawKeptWires draws every kept tree at the planned positions. It returns the
// trees with their polylines, or the index of the first tree that cannot be
// drawn and why.
func zaDrawKeptWires(out *zoneArrangeOut, planned *zaPlannedScene, kept []zaKeptWire, opts partitionOpts) ([]zaKeptWire, int, string) {
	done := append([]zaKeptWire(nil), kept...)
	members := map[string][]string{}
	frame := map[string]layoutBBox{}
	for _, z := range out.Zones {
		for _, g := range z.Groups {
			members[z.Name] = append(members[z.Name], strings.ToUpper(g.Designator))
		}
		for _, p := range out.Arrange.Placed {
			if p.Name == z.Name { // inside the frame, clear of the title and note bands
				frame[z.Name] = layoutBBox{MinX: p.Rect.MinX + schAnchorGrid, MaxX: p.Rect.MaxX - schAnchorGrid,
					MinY: p.Rect.MinY + zaaZoneNoteBand(z, opts.TitleBand), MaxY: p.Rect.MaxY - opts.TitleBand}
			}
		}
	}
	// Short trees first: they have the least room to go around.
	order := make([]int, len(kept))
	span := make([]float64, len(kept))
	for i, k := range kept {
		order[i] = i
		b, has := layoutBBox{}, false
		for _, ref := range k.Pins {
			d, num, _ := strings.Cut(ref, ":")
			if x, y, ok := tidyPinCoord(planned.parts[strings.ToUpper(d)].Pins, num); ok {
				zfGrow(&b, &has, layoutBBox{MinX: x, MinY: y, MaxX: x, MaxY: y})
			}
		}
		span[i] = (b.MaxX - b.MinX) + (b.MaxY - b.MinY)
	}
	sort.SliceStable(order, func(a, b int) bool { return span[order[a]] < span[order[b]] })
	var drawn []bapWireRoute
	var drawnNets []bapNet
	for _, i := range order {
		k := kept[i]
		// The zone alone: frames never overlap and wires stay inside this one.
		in := bapWireInput{Bounds: &layoutBBox{}}
		*in.Bounds = frame[k.Zone]
		var raw []any
		for _, d := range members[k.Zone] {
			c := planned.parts[d]
			c.ComponentType = schLayoutPartType
			in.Comps = append(in.Comps, c)
			pins := []any{}
			for _, p := range c.Pins {
				q := acPin{X: p.X, Y: p.Y, Designator: label(c), PinNumber: p.Number, OwnerBBox: c.BBox, PinRotation: p.Rotation}
				in.Scene.Pins = append(in.Scene.Pins, q)
				pin := map[string]any{"pinNumber": p.Number, "x": p.X, "y": p.Y}
				if p.Rotation != nil {
					pin["rotation"] = *p.Rotation
				}
				pins = append(pins, pin)
			}
			raw = append(raw, map[string]any{"primitiveId": c.ID, "designator": label(c), "componentType": "part", "pins": pins,
				"bbox": map[string]any{"minX": c.BBox.MinX, "minY": c.BBox.MinY, "maxX": c.BBox.MaxX, "maxY": c.BBox.MaxY}})
			in.Scene.Flags = append(in.Scene.Flags, planned.flags[d]...)
			for _, s := range planned.stubs {
				if strings.EqualFold(strings.SplitN(s.Member, ":", 2)[0], d) {
					in.Preset = append(in.Preset, s)
					in.AllNets = append(in.AllNets, bapNet{Net: s.Net, Members: []string{s.Member}})
				}
			}
		}
		in.Raw = map[string]any{"components": raw}
		in.Preset = append(in.Preset, drawn...)
		in.AllNets = append(in.AllNets, drawnNets...)
		routes, why := zaDrawTree(in, "kept-"+zaWireTreeKey(k.Pins), k.Pins, planned.parts)
		if why != "" {
			return nil, i, why
		}
		for _, r := range routes {
			done[i].Wires = append(done[i].Wires, r.Points)
			drawn = append(drawn, r)
		}
		drawnNets = append(drawnNets, bapNet{Net: "kept-" + zaWireTreeKey(k.Pins), Members: k.Pins})
	}
	return done, -1, ""
}

// zaDrawTree joins one tree's pins. The pin of the part with the most pins is
// the host the others are drawn to.
func zaDrawTree(in bapWireInput, net string, pins []string, parts map[string]layoutComp) ([]bapWireRoute, string) {
	count := func(ref string) int { return len(parts[strings.ToUpper(strings.SplitN(ref, ":", 2)[0])].Pins) }
	host := pins[0]
	for _, p := range pins[1:] {
		if count(p) > count(host) {
			host = p
		}
	}
	for _, p := range pins {
		q, err := resolvePinCoord(in.Scene, p)
		if err != nil {
			return nil, err.Error()
		}
		if q.PinRotation == nil {
			return nil, p + " 没有实测引出方向"
		}
	}
	in.Nets = []bapNet{{Net: net, Members: pins}}
	in.AllNets = append(in.AllNets, in.Nets...)
	in.Attach = map[string]string{}
	hostDesig, _, _ := strings.Cut(host, ":")
	for _, p := range pins {
		if d, _, _ := strings.Cut(p, ":"); d != hostDesig {
			in.Attach[d] = host
		}
	}
	p := newBapWirePlanner(in)
	preset := len(p.routes)
	wp := p.plan()
	// 按路由两端并查:正对直线(facing)可能以另一只成员脚为 Host,只认 Member
	// 会把 Host 那只脚漏成“没接上”,再画一遍或整棵退回端口。
	parent := map[string]string{}
	var find func(string) string
	find = func(x string) string {
		if px, ok := parent[x]; ok && px != x {
			parent[x] = find(px)
			return parent[x]
		}
		return x
	}
	union := func(a, b string) { parent[find(a)] = find(b) }
	for _, r := range p.routes[preset:] {
		to := r.Host
		if to == "" {
			to = host
		}
		union(r.Member, to)
	}
	for _, m := range pins {
		if find(m) == find(host) {
			continue
		}
		r, why := p.mazeRoute(m, net)
		if r == nil {
			for _, f := range wp.Fallback {
				if f.Member == m && !strings.Contains(f.Reason, why) {
					why = f.Reason + ";" + why
				}
			}
			return nil, m + " 接不到 " + host + ":" + why
		}
		p.add(*r)
		union(m, host)
	}
	routes := append([]bapWireRoute(nil), p.routes[preset:]...)
	for i := range routes {
		routes[i].Points = bapCompactRoute(routes[i].Points)
	}
	return routes, ""
}

// zaMoveWireTrees turns the plan's kept wires into what the move kernel draws. An
// unnamed tree also gets a name no other net in the project has: the netlist is
// judged through it, and its pins are reconnected under it should the wire fail.
func zaMoveWireTrees(out *zoneArrangeOut, scene *zaScene, projectNets func() (map[string]bool, error)) ([]moveWireTree, error) {
	if len(out.KeptWires) == 0 {
		return nil, nil
	}
	if scene.planned == nil {
		return nil, fmt.Errorf("方案保留了区内直连,却没有落位后的引脚位置(内部不一致)—— 未改动画布")
	}
	var taken map[string]bool
	pinCount := map[string]int{}
	for _, c := range scene.planned.parts {
		pinCount[label(c)] = len(c.Pins)
	}
	var trees []moveWireTree
	for _, k := range out.KeptWires {
		if len(k.Wires) == 0 {
			return nil, fmt.Errorf("区内直连 %s 没有重画的折线(内部不一致)—— 未改动画布", strings.Join(k.Pins, "–"))
		}
		t := moveWireTree{Net: k.Net, Name: k.Net, Pins: map[string][2]float64{}, Lines: k.Wires}
		if t.Name == "" {
			if taken == nil {
				nets, err := projectNets()
				if err != nil {
					return nil, fmt.Errorf("读不到全工程网络名,没有名字的区内直连无法对账 —— 未改动画布:%w", err)
				}
				taken = map[string]bool{}
				for n := range nets {
					taken[strings.ToUpper(n)] = true
				}
				for _, d := range out.Decoupled {
					taken[strings.ToUpper(d.Net)] = true
				}
			}
			base := zaGeneratedNet(k.Pins, pinCount)
			t.Name = base
			for n := 2; taken[strings.ToUpper(t.Name)]; n++ {
				t.Name = fmt.Sprintf("%s_%d", base, n)
			}
			taken[strings.ToUpper(t.Name)] = true
		}
		for _, ref := range k.Pins {
			d, num, _ := strings.Cut(strings.ToUpper(ref), ":")
			x, y, ok := tidyPinCoord(scene.planned.parts[d].Pins, num)
			if !ok {
				return nil, fmt.Errorf("%s 不在落位后的引脚里(内部不一致)—— 未改动画布", ref)
			}
			t.Pins[d+":"+num] = [2]float64{x, y}
		}
		trees = append(trees, t)
	}
	return trees, nil
}

// zaWirePinNets adds the pins of unnamed kept trees to the pins whose net is
// judged under another name than the netlist gives it.
func zaWirePinNets(m map[string]string, trees []moveWireTree) map[string]string {
	for _, t := range trees {
		if t.Net != "" {
			continue
		}
		for ref := range t.Pins {
			m[ref] = t.Name
		}
	}
	return m
}

// zaPinsAsPlanned reports whether a part's measured pins are where the plan put
// them. A part the plan did not work out positions for passes.
func zaPinsAsPlanned(planned *zaPlannedScene, desig string, pins []layoutPin) bool {
	if planned == nil {
		return true
	}
	for _, p := range planned.parts[strings.ToUpper(desig)].Pins {
		x, y, ok := tidyPinCoord(pins, p.Number)
		if !ok || math.Abs(x-p.X) > moveWirePinEps || math.Abs(y-p.Y) > moveWirePinEps {
			return false
		}
	}
	return true
}

// zaLandedRead is the planned page in the shape of components.list with wires,
// for the checks that judge a read page.
func zaLandedRead(out *zoneArrangeOut, scene *zaScene) (map[string]any, error) {
	planned := scene.planned
	if planned == nil {
		var err error
		if planned, err = zaPlanScene(scene, scene.execs); err != nil {
			return nil, err
		}
	}
	nets := map[string]string{}
	var comps, wires []any
	line := func(net string, pts [][2]float64) {
		for i := 1; i < len(pts); i++ {
			wires = append(wires, map[string]any{"net": net, "x0": pts[i-1][0], "y0": pts[i-1][1], "x1": pts[i][0], "y1": pts[i][1]})
		}
	}
	for _, s := range planned.stubs {
		nets[strings.ToUpper(s.Member)] = s.Net
		line(s.Net, s.Points)
	}
	for _, k := range out.KeptWires {
		net := k.Net
		if net == "" {
			net = "kept-" + zaWireTreeKey(k.Pins)
		}
		for _, p := range k.Pins {
			nets[strings.ToUpper(p)] = net
		}
		for _, w := range k.Wires {
			line(net, w)
		}
	}
	for _, m := range planned.marks {
		comps = append(comps, map[string]any{"componentType": m.ComponentType, "net": m.Net, "x": m.X, "y": m.Y})
	}
	refs := make([]string, 0, len(planned.parts))
	for d := range planned.parts {
		refs = append(refs, d)
	}
	sort.Strings(refs)
	for _, d := range refs {
		c := planned.parts[d]
		pins := []any{}
		for _, p := range c.Pins {
			net := nets[d+":"+strings.ToUpper(p.Number)]
			pins = append(pins, map[string]any{"pinNumber": p.Number, "x": p.X, "y": p.Y, "net": net, "noConnected": net == ""})
		}
		comps = append(comps, map[string]any{"componentType": "part", "designator": label(c), "pinsAvailable": true, "pins": pins})
	}
	return map[string]any{"components": comps, "wires": wires, "wiresAvailable": true}, nil
}

// zaMarkWireJoined sets WireJoined on the zones whose parts reach their core over
// the kept wires alone, by the same ruler as `sch check` peripheral-not-direct.
func zaMarkWireJoined(out *zoneArrangeOut, scene *zaScene) {
	keeps := map[string]bool{}
	for _, k := range out.KeptWires {
		keeps[k.Zone] = true
	}
	if len(keeps) == 0 {
		return
	}
	read, err := zaLandedRead(out, scene)
	if err != nil {
		return
	}
	for i, z := range out.Zones {
		if !keeps[z.Name] {
			continue
		}
		g := &schGroup{ID: z.Name, Name: z.Name}
		for _, m := range z.Groups {
			if !zaIsShortPart(m.Designator) {
				g.Members = append(g.Members, m.Designator)
			}
		}
		out.Zones[i].WireJoined = len(peripheralDirectFindingsFor(read, []*schGroup{g})) == 0
	}
}

// zaReadDirectFindings reads the page and judges peripheral-not-direct against
// its groups. landed, when given, first records that plan's groups on a copy, so
// the page is judged as `sch check` will judge it once the apply has finished.
func zaReadDirectFindings(cfg *appConfig, win, docUUID string, landed *zoneArrangeOut) ([]checkFinding, error) {
	project, err := resolveStageProject(cfg, win)
	if err != nil {
		return nil, err
	}
	st, err := loadPcbStageState(project)
	if err != nil {
		return nil, err
	}
	var groups []*schGroup
	for _, g := range st.GroupsForPage(docUUID) {
		if g != nil {
			c := *g
			groups = append(groups, &c)
		}
	}
	if landed != nil {
		cp := &pcbStageState{}
		cp.SetGroupsForPage(docUUID, groups)
		zaRegisterAutoGroups(cp, docUUID, landed)
		groups = cp.GroupsForPage(docUUID)
	}
	if len(groups) == 0 {
		return nil, nil
	}
	res, err := requestAutolayoutAction(cfg, "schematic.components.list", win,
		map[string]any{"includePins": true, "includeWires": true}, docUUID, "zone-arrange 外围直连")
	if err != nil {
		return nil, err
	}
	return peripheralDirectFindingsFor(res.Result, groups), nil
}

// zaNewDirectFindings lists the modules judged not direct after the apply that
// were not before it.
func zaNewDirectFindings(before, after []checkFinding) []string {
	had := map[string]bool{}
	for _, f := range before {
		had[f.Designator] = true
	}
	var out []string
	for _, f := range after {
		if !had[f.Designator] {
			out = append(out, f.Message)
		}
	}
	return out
}

// zaKeptTreeErrors reads a page and lists the kept trees that are not there as a
// drawn wire: every pin on one wire tree that carries no marker and no other pin.
func zaKeptTreeErrors(kept []zaKeptWire, comps []layoutComp, wires []schGroupWire) []string {
	roots := tidyWireRoots(wires)
	rootsAt := func(x, y float64) map[int]bool {
		out := map[int]bool{}
		for i, w := range wires {
			if w.hasPoint(x, y, schGroupEps) {
				out[roots[i]] = true
			}
		}
		return out
	}
	on := map[int]map[string]bool{} // root → pins and markers on it
	put := func(ref string, x, y float64) {
		for r := range rootsAt(x, y) {
			if on[r] == nil {
				on[r] = map[string]bool{}
			}
			on[r][ref] = true
		}
	}
	for _, c := range comps {
		switch {
		case isSchMarker(c.ComponentType) && c.AnchorAvailable:
			put("标记 "+c.Net, c.X, c.Y)
		case zaIsPartComp(c):
			for _, p := range c.Pins {
				put(strings.ToUpper(label(c)+":"+p.Number), p.X, p.Y)
			}
		}
	}
	var out []string
	for _, k := range kept {
		want := zaWireTreeKey(k.Pins)
		ok, near := false, ""
		for _, refs := range on {
			list := make([]string, 0, len(refs))
			for r := range refs {
				list = append(list, r)
			}
			got := zaWireTreeKey(list)
			if got == want {
				ok = true
			} else if refs[strings.ToUpper(k.Pins[0])] {
				near = got
			}
		}
		if !ok {
			if near == "" {
				near = "没有导线"
			}
			out = append(out, fmt.Sprintf("%s(%s 上现在是:%s)", strings.Join(k.Pins, "–"), k.Pins[0], near))
		}
	}
	return out
}
