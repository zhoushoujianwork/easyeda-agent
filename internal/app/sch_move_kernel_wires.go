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
func drawPlannedWires(ops moveKernelOps, trees []moveWireTree, retryDelay time.Duration) (drawn map[string]bool, notes []string) {
	drawn = map[string]bool{}
	settled := map[string][]layoutPin{}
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
		for i := 0; why == "" && i < len(t.Lines); i++ {
			// The host refuses writes for a few seconds after a netlist export
			// (#256); a refused create made nothing, so a paced retry is safe.
			err := ops.createPolyline(t.Lines[i], t.Net)
			for n := 0; err != nil && n < 2; n++ {
				time.Sleep(retryDelay)
				err = ops.createPolyline(t.Lines[i], t.Net)
			}
			if err != nil {
				why = err.Error()
			}
		}
		if why != "" {
			notes = append(notes, "直连 "+t.Name+" 没有画回导线:"+why)
			continue
		}
		for ref := range t.Pins {
			drawn[ref] = true
		}
	}
	return drawn, notes
}
