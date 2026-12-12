package pcbmodel

// DrillTupleMil converts one size from a pad's raw drill tuple (getState_Hole,
// e.g. ["SLOT", w, h]) to mil.
//
// The host has reported that tuple in two units. Through 2026-12-03 it read in
// 10 mil (live: a 2.54 mm header ["ROUND", 4.3308] = 1.1 mm; a USB-C shell
// slot ["SLOT", 3.1496, 5.9055] = 0.8 × 1.5 mm, #404). On 2026-12-10 the same
// TYPE-C-31-M-12 shell slot read ["SLOT", 31.496, 59.055] and the board's
// Excellon export put a 0.8 mm drill there, i.e. mil. The unit is therefore
// decided per pad from its copper: a plated drill is never as wide as its pad,
// so a size whose 10 mil reading exceeds the pad's smallest copper extent
// padMinMil must already be mil. A non-plated hole may equal its pad, so a
// reading that exactly fills the pad keeps the older 10 mil unit.
//
// A reading below MinDrillMil is never mil. With the pad size unknown
// (padMinMil <= 0) such a reading is taken as 10 mil and anything else is
// ambiguous (ok false). ok is also false for a non-positive size or one that
// fits the pad in neither unit.
func DrillTupleMil(raw, padMinMil float64) (mil float64, ok bool) {
	if !(raw > 0) {
		return 0, false
	}
	if padMinMil <= 0 {
		if raw < MinDrillMil {
			return raw * 10, true
		}
		return 0, false
	}
	switch {
	case raw*10 <= padMinMil+drillFitEps:
		return raw * 10, true
	case raw >= MinDrillMil && raw <= padMinMil+drillFitEps:
		return raw, true
	}
	return 0, false
}

// MinDrillMil is 0.2 mm, the smallest pad drill the board houses we target
// offer; a tuple size under it is never read as mil.
const MinDrillMil = 7.874

const drillFitEps = 1e-6
