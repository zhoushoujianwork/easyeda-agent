package pcbmodel

import "testing"

func TestDrillTupleMil(t *testing.T) {
	for _, tc := range []struct {
		name          string
		raw, pad, mil float64
		ok            bool
	}{
		{"10 mil USB-C slot (#404)", 3.1496, 47.2, 31.496, true},
		{"mil USB-C slot (2026-12-10)", 31.496, 47.2, 31.496, true},
		{"10 mil header", 4.3308, 66, 43.308, true},
		{"mil header", 43.308, 66, 43.308, true},
		{"10 mil reading, pad unknown", 4.3308, 0, 43.308, true},
		{"ambiguous, pad unknown", 31.496, 0, 0, false},
		{"NPTH hole filling its pad", 1.0, 10, 10, true},
		{"no copper either way", 50, 47.2, 0, false},
		{"too big as 10 mil, undrillable as mil", 7, 66.9, 0, false},
		{"zero", 0, 47.2, 0, false},
	} {
		mil, ok := DrillTupleMil(tc.raw, tc.pad)
		if ok != tc.ok || ok && abs(mil-tc.mil) > 1e-9 {
			t.Errorf("%s: DrillTupleMil(%v, %v) = %v, %v; want %v, %v", tc.name, tc.raw, tc.pad, mil, ok, tc.mil, tc.ok)
		}
	}
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
