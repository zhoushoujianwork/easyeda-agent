package app

// sch_zone_arrange_decouple.go — `sch zone-arrange --decouple-wires`: plan a
// page whose parts are joined by plain wires.
//
// The apply sweeps every wire tree on a moved part and reconnects each pin
// through a marker (ADR-0004); a pin joined to another part by a plain wire has
// no marker to rebuild from, so the plan carried no terminal for it and the
// apply gate refused the page. A wire tree that has a net name can be rebuilt
// electrically the same way a flagged one is: one net port of that name on each
// pin it joined. This file presents such a tree to the planner in that form —
// the tree removed, a short stub and a net port on each of its pins — so the
// planner, the terminal mapping and the apply gate all read one scene and need
// no case of their own. The move kernel still reads the live page: it deletes
// the real tree and lays the planned ports, and its netlist reconcile judges the
// result pin by pin.

import (
	"fmt"
	"sort"
	"strings"
)

// zaDecoupledNet is one plain-wire net the plan turns into net ports.
type zaDecoupledNet struct {
	Net  string   `json:"net"`
	Pins []string `json:"pins"` // DESIG:PIN, natural order
	// Generated: the wire had no name of its own; Net is one the plan made up
	// from the pin it hangs on (see zaGeneratedNet).
	Generated bool `json:"generated,omitempty"`
	// Aliases: other net names the tree's wires carried. The netlist put every
	// pin of the tree on Net; these names were only written on the wires.
	Aliases []string `json:"aliases,omitempty"`
}

// zaNetSource answers the two questions the page read cannot: which net names
// the whole project uses, and which net the netlist puts each pin on
// ("DESIG:PIN" upper-case → net). Each is asked at most once, and only when a
// tree needs it; ok=false means the read failed.
type zaNetSource struct {
	project func() (map[string]bool, bool)
	pinNet  func() (map[string]string, bool)
}

// zaGeneratedNet names an unnamed wire tree after one of its pins: the pin of the
// part with the most pins (the chip the net belongs to), ties by designator and
// pin number — "U2_5". A designator is unique in a project, so the name does not
// meet another page's net by accident the way a counter would.
func zaGeneratedNet(pins []string, pinCount map[string]int) string {
	best := ""
	for _, p := range pins {
		if zaIsShortPart(strings.SplitN(p, ":", 2)[0]) {
			continue // a placed short symbol is not what a net is named after
		}
		if best == "" {
			best = p
			continue
		}
		d, bd := strings.SplitN(p, ":", 2)[0], strings.SplitN(best, ":", 2)[0]
		if pinCount[d] != pinCount[bd] {
			if pinCount[d] > pinCount[bd] {
				best = p
			}
			continue
		}
		if tidyDesignatorLess(p, best) {
			best = p
		}
	}
	return strings.NewReplacer(":", "_", ".", "_", " ", "_").Replace(best)
}

const zaDecoupleIDPrefix = "decouple:"

// zaDecoupleStub is the length of the stub a decoupled pin gets in the planner's
// scene: one grid step. The planner lays its own stubs; this one only has to
// tie the pin to its port without reaching neighbouring wiring (live ceshi P1:
// a 20-unit stub from C11 reached the NRST wire that runs 20 above its pin).
const zaDecoupleStub = 5.0

// zaWireNetNamed reports whether a wire's net name is one a person or a tool
// gave it. The host names an unnamed net itself ("$1N12"); that name is not
// stable across edits, so a port carrying it would not rebuild the same net.
func zaWireNetNamed(net string) bool {
	net = strings.TrimSpace(net)
	return net != "" && !strings.HasPrefix(net, "$")
}

// zaDecoupleWires returns the scene with every marker-less wire tree replaced by
// net ports on its pins, and the nets it did that for. A tree with no name of
// its own gets a generated one (zaGeneratedNet). A tree is left as it is — and
// so still refused by the apply gate — when its wires carry two names and the
// netlist does not settle which one the pins are on, or when a stub it would
// need touches other wiring.
func zaDecoupleWires(comps []layoutComp, wires []schGroupWire) ([]layoutComp, []schGroupWire, []zaDecoupledNet) {
	return zaDecoupleWiresIn(comps, wires, zaNetSource{
		project: func() (map[string]bool, bool) { return nil, true },
		pinNet:  func() (map[string]string, bool) { return nil, false },
	})
}

// zaDecoupleWiresIn is zaDecoupleWires with the project's net names. A net port
// joins every port of its name on every page, so a generated name must be new
// to the whole project, not only to this page. projectNets is asked once, and
// only when the page has an unnamed tree to name; when it cannot answer
// (ok=false) no name is generated and those trees stay as they are.
//
// A tree whose wires carry two names is one net all the same: the host merges
// touching wires and keeps one name (live 2026-12-03: a TA wire and a TB wire
// drawn to touch came back as one wire named TA, both pins on TA). Where a read
// still shows two, the netlist decides — the tree takes the net its pins are
// on, provided they agree and it is one of the names written on the wires.
func zaDecoupleWiresIn(comps []layoutComp, wires []schGroupWire, src zaNetSource) ([]layoutComp, []schGroupWire, []zaDecoupledNet) {
	return zaDecoupleWiresExcept(comps, wires, src, nil)
}

// zaDecoupleWiresExcept is zaDecoupleWiresIn leaving alone the trees the plan
// keeps as drawn wires (zaWireTreeKey of their pins).
func zaDecoupleWiresExcept(comps []layoutComp, wires []schGroupWire, src zaNetSource, keep map[string]bool) ([]layoutComp, []schGroupWire, []zaDecoupledNet) {
	projectNets := src.project
	roots := tidyWireRoots(wires)
	type pinOn struct {
		desig string
		body  layoutBBox
		pin   layoutPin
	}
	type tree struct {
		root int
		net  string
		ok   bool
		gen  bool
		also []string // other names on the tree's wires, when they disagree
		pins []pinOn
	}
	trees := map[int]*tree{}
	for i, w := range wires {
		t := trees[roots[i]]
		if t == nil {
			t = &tree{root: roots[i], ok: true}
			trees[roots[i]] = t
		}
		switch n := strings.TrimSpace(w.Net); {
		case n == "":
		case t.net == "":
			t.net = n
		case t.net != n:
			seen := false
			for _, a := range t.also {
				seen = seen || a == n
			}
			if !seen {
				t.also = append(t.also, n)
			}
		}
	}
	onTree := func(root int, x, y float64) bool {
		for i, w := range wires {
			if roots[i] == root && w.hasPoint(x, y, schGroupEps) {
				return true
			}
		}
		return false
	}
	for _, c := range comps {
		if isSchMarker(c.ComponentType) {
			if !c.AnchorAvailable {
				continue
			}
			for _, t := range trees {
				if onTree(t.root, c.X, c.Y) {
					t.ok = false // a marker's own tree: the existing path rebuilds it
				}
			}
			continue
		}
		if (c.ComponentType != "part" && c.ComponentType != "" && c.ComponentType != schLayoutPartType) || c.BBox == nil {
			continue
		}
		for _, p := range c.Pins {
			for _, t := range trees {
				if onTree(t.root, p.X, p.Y) {
					t.pins = append(t.pins, pinOn{desig: label(c), body: *c.BBox, pin: p})
				}
			}
		}
	}
	// Names already on the page: a generated name must not join one of them.
	taken := map[string]bool{}
	pinCount := map[string]int{}
	for _, c := range comps {
		if isSchMarker(c.ComponentType) {
			taken[c.Net] = true
		} else if c.BBox != nil {
			pinCount[label(c)] = len(c.Pins)
		}
	}
	for _, w := range wires {
		taken[strings.TrimSpace(w.Net)] = true
	}
	var cand []*tree
	for _, t := range trees {
		real := false
		for _, p := range t.pins {
			real = real || !zaIsShortPart(p.desig)
		}
		if len(keep) > 0 {
			refs := make([]string, len(t.pins))
			for i, p := range t.pins {
				refs[i] = p.desig + ":" + p.pin.Number
			}
			if keep[zaWireTreeKey(refs)] {
				continue
			}
		}
		if t.ok && real { // a tree that joins only short symbols has no part to rebuild from
			cand = append(cand, t)
		}
	}
	sort.Slice(cand, func(i, j int) bool { return cand[i].root < cand[j].root })
	// Name the unnamed trees, in tree order so the result does not depend on map
	// order. A name already in use — on this page or any other — gets a numeric
	// suffix rather than joining that net.
	asked, known := false, true
	var pinNet map[string]string
	pinAsked, pinKnown := false, false
	named := cand[:0]
	for _, t := range cand {
		if len(t.also) > 0 {
			if !pinAsked {
				pinAsked = true
				pinNet, pinKnown = src.pinNet()
			}
			if !pinKnown {
				continue
			}
			names := append([]string{t.net}, t.also...)
			net, agree := "", true
			for _, p := range t.pins {
				n := pinNet[strings.ToUpper(p.desig+":"+p.pin.Number)]
				if net == "" {
					net = n
				}
				agree = agree && n != "" && n == net
			}
			written := false
			var rest []string
			for _, n := range names {
				if n == net {
					written = true
				} else {
					rest = append(rest, n)
				}
			}
			if !agree || !written {
				continue
			}
			sort.Strings(rest)
			t.net, t.also = net, rest
		}
		if zaWireNetNamed(t.net) {
			named = append(named, t)
			continue
		}
		if !asked {
			asked = true
			var all map[string]bool
			if all, known = projectNets(); known {
				for n := range all {
					taken[n] = true
				}
			}
		}
		if !known {
			continue
		}
		refs := make([]string, len(t.pins))
		for i, p := range t.pins {
			refs[i] = p.desig + ":" + p.pin.Number
		}
		base := zaGeneratedNet(refs, pinCount)
		if base == "" {
			continue
		}
		name := base
		for n := 2; taken[name] || taken[strings.ToUpper(name)]; n++ {
			name = fmt.Sprintf("%s_%d", base, n)
		}
		t.net, t.gen = name, true
		taken[name] = true
		named = append(named, t)
	}
	cand = named

	build := func(use []*tree) ([]layoutComp, []schGroupWire) {
		drop := map[int]bool{}
		for _, t := range use {
			drop[t.root] = true
		}
		outW := make([]schGroupWire, 0, len(wires))
		for i, w := range wires {
			if !drop[roots[i]] {
				outW = append(outW, w)
			}
		}
		outC := append([]layoutComp(nil), comps...)
		for _, t := range use {
			for _, p := range t.pins {
				dir := zfPointSideOf(p.body, p.pin.X, p.pin.Y)
				ax, ay := endpointFor(p.pin.X, p.pin.Y, zaDecoupleStub, dir)
				_, box := zfTermGeomCanon(p.pin.X, p.pin.Y, zaDecoupleStub, dir, "net_port_bi", t.net, 0)
				id := zaDecoupleIDPrefix + p.desig + ":" + p.pin.Number
				outW = append(outW, schGroupWire{ID: id, Net: t.net,
					Points:           []float64{p.pin.X, p.pin.Y, ax, ay},
					ObservedSegments: [][4]float64{{p.pin.X, p.pin.Y, ax, ay}}})
				b := box
				outC = append(outC, layoutComp{ID: id, ComponentType: "netport", Net: t.net,
					X: ax, Y: ay, AnchorAvailable: true, BBox: &b})
			}
		}
		return outC, outW
	}
	// A stub that lands on other wiring would join two nets in the planner's
	// eyes. Drop such a tree and rebuild until every remaining stub stands alone.
	for {
		outC, outW := build(cand)
		newRoots := tidyWireRoots(outW)
		size := map[int]int{}
		rootOf := map[string]int{}
		for i, w := range outW {
			size[newRoots[i]]++
			rootOf[w.ID] = newRoots[i]
		}
		var markers []layoutComp
		for _, c := range outC {
			if isSchMarker(c.ComponentType) {
				markers = append(markers, c)
			}
		}
		var keep []*tree
		for _, t := range cand {
			good := true
			for _, p := range t.pins {
				id := zaDecoupleIDPrefix + p.desig + ":" + p.pin.Number
				m, hasM, onWire := tidyPinAttachment(p.pin.X, p.pin.Y, outW, newRoots, markers)
				if !onWire || !hasM || m.ID != id || size[rootOf[id]] != 1 {
					good = false
					break
				}
			}
			if good {
				keep = append(keep, t)
			}
		}
		if len(keep) == len(cand) {
			var nets []zaDecoupledNet
			for _, t := range cand {
				n := zaDecoupledNet{Net: t.net, Generated: t.gen, Aliases: t.also}
				for _, p := range t.pins {
					n.Pins = append(n.Pins, p.desig+":"+p.pin.Number)
				}
				sort.Slice(n.Pins, func(i, j int) bool { return tidyDesignatorLess(n.Pins[i], n.Pins[j]) })
				nets = append(nets, n)
			}
			sort.Slice(nets, func(i, j int) bool {
				if nets[i].Net != nets[j].Net {
					return nets[i].Net < nets[j].Net
				}
				return strings.Join(nets[i].Pins, ",") < strings.Join(nets[j].Pins, ",")
			})
			return outC, outW, nets
		}
		cand = keep
	}
}

// zaRegisterAutoGroups records the plan's automatic groups as virtual groups of
// the page, so the next plan reads them as registered zones. It returns the
// names it recorded. A group whose members are all in a recorded group already
// is skipped.
func zaRegisterAutoGroups(st *pcbStageState, docUUID string, out *zoneArrangeOut) []string {
	groups := st.GroupsForPage(docUUID)
	// The apply swept every wire on the planned parts and rebuilt each pin's
	// connection through its own flag or port — decoupled wires and shared power
	// stubs alike (live ceshi P1: the LDO's capacitors, wired to U1 before, came
	// back joined by +5V/+3V3 flags). Every group it laid out is label-joined,
	// except a zone whose parts reach their core over the wires the plan kept.
	decoupled := map[string]bool{}
	wireJoined := map[string]bool{}
	for _, z := range out.Zones {
		for _, g := range z.Groups {
			wireJoined[strings.ToUpper(g.Designator)] = z.WireJoined
			decoupled[strings.ToUpper(g.Designator)] = true
		}
	}
	touches := func(members []string) bool {
		for _, m := range members {
			if d := strings.ToUpper(m); decoupled[d] && !wireJoined[d] {
				return true
			}
		}
		return false
	}
	for _, g := range groups {
		// A block instance is judged as one module across its groups, and the wires
		// between those groups' zones are ports now.
		if g != nil && (touches(g.Members) || (g.Instance != "" && len(g.Members) > 0 && decoupled[strings.ToUpper(g.Members[0])])) {
			g.LabelJoined = true
		}
	}
	taken := map[string]bool{}
	for _, g := range groups {
		if g != nil {
			taken[g.Name] = true
		}
	}
	var names []string
	// A saved group takes real designators only. A package may straddle
	// zones, so never register a partial group or persist its planner keys.
	units := map[string]bool{}
	for _, key := range out.UnitKeys {
		units[key] = true
	}
zone:
	for _, z := range out.Zones {
		for _, member := range z.Groups {
			if units[member.Designator] {
				continue zone
			}
		}
		if z.Origin != zaOriginAuto {
			continue
		}
		name := strings.TrimPrefix(z.Name, "auto_")
		if name == "" || taken[name] {
			name = z.Name
		}
		g := &schGroup{ID: nextGroupID(groups), Name: name, At: nowRFC3339()}
		for _, m := range z.Groups {
			if !zaIsShortPart(m.Designator) { // a stand-in, not a designator on the page
				g.Members = append(g.Members, m.Designator)
			}
		}
		if len(g.Members) == 0 {
			continue
		}
		g.LabelJoined = touches(g.Members)
		groups = append(groups, g)
		taken[name] = true
		names = append(names, name)
	}
	st.SetGroupsForPage(docUUID, groups)
	return names
}
