package app

// sch_move_kernel_wires.go — wires the caller planned between moved parts.
//
// `sch zone-arrange` keeps the wires that stay inside one zone: the sweep still
// deletes them with everything else, and the kernel draws them again along the
// planned points once the parts stand where the plan put them. A tree whose pins
// are not where it was planned, or whose wire the host refuses, is not half
// drawn on purpose: its pins are left to the marker reconnect so nothing ends up
// open, and the caller's own read-back reports that the wire is missing.

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// moveWireTree is one planned tree.
type moveWireTree struct {
	// Net is written on the wires; empty draws them without a name.
	Net string
	// Name is what the tree's net is judged under (and what its pins are
	// reconnected as if the wire cannot be drawn). For an unnamed wire the host
	// makes up a new "$…" name every time, so the netlist is read through it.
	Name  string
	Pins  map[string][2]float64 // "DESIG:PIN" upper-case → planned position
	Lines [][][2]float64
}

const moveWirePinEps = 0.6

// moveKernelNameWires renames the net of each unnamed planned tree to the name it
// is judged under, when the netlist shows all its pins together on one net the
// host named itself. Extra pins on that net stay on it and show up as a
// difference.
func moveKernelNameWires(live map[string]map[string]bool, trees []moveWireTree) map[string]map[string]bool {
	rename := map[string]string{}
	for _, t := range trees {
		if t.Net != "" || t.Name == "" {
			continue
		}
		on, n := "", 0
		for net, pins := range live {
			for ref := range pins {
				if _, ok := t.Pins[strings.ToUpper(strings.Replace(ref, ".", ":", 1))]; ok {
					if on == "" || on == net {
						on = net
						n++
					}
				}
			}
		}
		if n == len(t.Pins) && on != "" && !zaWireNetNamed(on) {
			rename[on] = t.Name
		}
	}
	if len(rename) == 0 {
		return live
	}
	out := map[string]map[string]bool{}
	for net, pins := range live {
		to := net
		if r, ok := rename[net]; ok {
			to = r
		}
		if out[to] == nil {
			out[to] = map[string]bool{}
		}
		for ref := range pins {
			out[to][ref] = true
		}
	}
	return out
}

// drawPlannedWires draws each tree and returns the pins of those drawn in full,
// plus one note per tree that was not.
//
// A tree is drawn whole or not at all: the wire ids on the page are read before
// it, and if any of its lines fails the wires it already drew are deleted again
// (and read back gone), so its pins go to the marker reconnect on a clean page.
// A create the host reports as failed may still have landed (#256 timeouts);
// before a retry the page is read again, and a new wire counts as that line.
func drawPlannedWires(ops moveKernelOps, trees []moveWireTree, retryDelay time.Duration) (drawn map[string]bool, notes []string) {
	drawn = map[string]bool{}
	settled := map[string][]layoutPin{}
	wireIDs := func() (map[string]bool, error) {
		segs, _, err := ops.wireSnapshot()
		if err != nil {
			return nil, err
		}
		ids := map[string]bool{}
		for _, s := range segs {
			if s.WireID != "" {
				ids[s.WireID] = true
			}
		}
		return ids, nil
	}
	for _, t := range trees {
		why := ""
		for ref, at := range t.Pins {
			d, num, _ := strings.Cut(ref, ":")
			pins, ok := settled[d]
			if !ok {
				var err error
				if pins, err = ops.settledPins(d); err != nil {
					why = err.Error()
					break
				}
				settled[d] = pins
			}
			x, y, found := tidyPinCoord(pins, num)
			if !found || math.Abs(x-at[0]) > moveWirePinEps || math.Abs(y-at[1]) > moveWirePinEps {
				why = fmt.Sprintf("%s 落在 (%g,%g),方案是 (%g,%g)", ref, x, y, at[0], at[1])
				break
			}
		}
		var known map[string]bool
		if why == "" && len(t.Lines) > 0 {
			var err error
			if known, err = wireIDs(); err != nil {
				why = "读导线快照:" + err.Error()
			}
		}
		baseline := map[string]bool{}
		for id := range known {
			baseline[id] = true
		}
		for i := 0; why == "" && i < len(t.Lines); i++ {
			// The host refuses writes for a few seconds after a netlist export
			// (#256). A refused create usually made nothing, but a timed-out one
			// can land: read the page before retrying so the line is not doubled.
			err := ops.createPolyline(t.Lines[i], t.Net)
			for n := 0; err != nil && n < 2; n++ {
				now, rerr := wireIDs()
				if rerr != nil {
					err = fmt.Errorf("%v;复读导线:%v", err, rerr)
					break
				}
				landed := false
				for id := range now {
					if !known[id] {
						landed = true
					}
				}
				known = now
				if landed {
					err = nil
					break
				}
				time.Sleep(retryDelay)
				err = ops.createPolyline(t.Lines[i], t.Net)
			}
			if err != nil {
				why = err.Error()
				break
			}
			if now, rerr := wireIDs(); rerr == nil {
				known = now
			}
		}
		if why != "" {
			if left := moveWireCleanup(ops, baseline, wireIDs); left != "" {
				why += ";" + left
			}
			notes = append(notes, "直连 "+t.Name+" 没有画回导线:"+why)
			continue
		}
		for ref := range t.Pins {
			drawn[ref] = true
		}
	}
	return drawn, notes
}

// moveWireCleanup deletes the wires a failed tree drew (every id not in the
// baseline) and reads back that they are gone. It returns what could not be
// cleaned, or "".
func moveWireCleanup(ops moveKernelOps, baseline map[string]bool, wireIDs func() (map[string]bool, error)) string {
	if baseline == nil {
		return ""
	}
	now, err := wireIDs()
	if err != nil {
		return "读不到页面,半画的导线未清理:" + err.Error()
	}
	var extra []string
	for id := range now {
		if !baseline[id] {
			extra = append(extra, id)
		}
	}
	if len(extra) == 0 {
		return ""
	}
	sort.Strings(extra)
	if err := ops.deleteBatch(extra); err != nil {
		return "删除半画的导线失败:" + err.Error()
	}
	left, err := ops.present(extra)
	if err != nil {
		return "删除后回读失败:" + err.Error()
	}
	if len(left) > 0 {
		return "半画的导线删后仍在:" + strings.Join(left, ",")
	}
	return ""
}
