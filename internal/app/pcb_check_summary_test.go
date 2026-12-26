package app

import (
	"fmt"
	"strings"
	"testing"
)

// #405 ①: each finding is counted once, at its own level.
func TestTallyPcbCheckLevelsCountsEachFindingOnce(t *testing.T) {
	rep := pcbCheckReport{Findings: []pcbCheckFinding{
		{Type: "clearance", Level: "ERROR"},
		{Type: "dangling-end", Level: "WARN"},
		{Type: "acute-angle", Level: "WARN"},
		{Type: "via-crosses-plane", Level: "INFO"},
	}}
	tallyPcbCheckLevels(&rep)
	s := rep.Summary
	if s.Errors != 1 || s.Warnings != 2 || s.Infos != 1 || s.Total != 4 {
		t.Fatalf("summary = errors %d warnings %d infos %d total %d, want 1/2/1/4", s.Errors, s.Warnings, s.Infos, s.Total)
	}
}

// #405 ②: past the listing cap, the rest is counted (not listed) and no
// marker line pollutes findings or the counts.
func TestAddClearanceFindingsCountsOmittedViolations(t *testing.T) {
	const n = pcbCheckClearanceListCap + 7
	var all []pcbCheckFinding
	for i := 0; i < n; i++ {
		all = append(all, pcbCheckFinding{Type: "clearance", Level: "ERROR", Primitives: []string{fmt.Sprintf("t%d", i)}})
	}
	rep := pcbCheckReport{Findings: []pcbCheckFinding{{Type: "dangling-end", Level: "WARN"}}}
	addClearanceFindings(&rep, all)
	tallyPcbCheckLevels(&rep)
	s := rep.Summary
	if len(rep.Findings) != 1+pcbCheckClearanceListCap {
		t.Fatalf("listed %d findings, want %d", len(rep.Findings), 1+pcbCheckClearanceListCap)
	}
	if s.Clearance != n || s.Omitted != 7 || s.Errors != n || s.Warnings != 1 || s.Total != n+1 {
		t.Fatalf("summary = %+v, want clearance %d omitted 7 errors %d warnings 1 total %d", s, n, n, n+1)
	}
	if s.Errors+s.Warnings+s.Infos != s.Total || s.Total != len(rep.Findings)+s.Omitted {
		t.Fatalf("totals are not conserved: %+v with %d listed", s, len(rep.Findings))
	}
	for _, f := range rep.Findings {
		if f.Type == "clearance" && len(f.Primitives) == 0 {
			t.Fatalf("a truncation marker leaked into findings: %+v", f)
		}
	}
	if len(rep.Limitations) != 1 || !strings.Contains(rep.Limitations[0], "7 more clearance") {
		t.Fatalf("omission must be explained in limitations: %v", rep.Limitations)
	}
}

// #405 ③: a gap equal to the rule (up to float noise) passes, as in native DRC;
// a gap clearly under it still fails and the message keeps the deciding digits.
func TestFindClearanceBoundaryEqualsRulePasses(t *testing.T) {
	// Two 6 mil tracks whose centerlines are 12 mil apart minus float noise:
	// edge gap 6 mil against a 6 mil rule.
	atRule := []pcbTrack{
		{ID: "a", Net: "A", Layer: 1, X1: 0, Y1: 0, X2: 100, Y2: 0, Width: 6},
		{ID: "b", Net: "B", Layer: 1, X1: 0, Y1: 12 - 1e-9, X2: 100, Y2: 12 - 1e-9, Width: 6},
	}
	if out := findClearanceViolations(atRule, nil, nil, nil, 6, 6); len(out) != 0 {
		t.Fatalf("edge gap equal to the rule must pass, got %+v", out)
	}
	under := []pcbTrack{
		{ID: "a", Net: "A", Layer: 1, X1: 0, Y1: 0, X2: 100, Y2: 0, Width: 6},
		{ID: "b", Net: "B", Layer: 1, X1: 0, Y1: 11.95, X2: 100, Y2: 11.95, Width: 6},
	}
	out := findClearanceViolations(under, nil, nil, nil, 6, 6)
	if len(out) != 1 || !strings.Contains(out[0].Message, "5.95mil") {
		t.Fatalf("5.95 mil under a 6 mil rule must fail and say 5.95, got %+v", out)
	}
	if got := fmtMil(6.93); got != "6.93" {
		t.Fatalf("fmtMil(6.93) = %q, rule digits must survive", got)
	}
	if got := fmtMil(6); got != "6.0" {
		t.Fatalf("fmtMil(6) = %q", got)
	}
}

// #405 ④: equal-size floating islands come out in the same order whatever
// order the tracks were read in.
func TestFloatingTrackIslandsStableOrder(t *testing.T) {
	islandA := []pcbTrack{
		{ID: "a1", Net: "N1", Layer: 1, X1: 0, Y1: 0, X2: 100, Y2: 0, Width: 6},
		{ID: "a2", Net: "N1", Layer: 1, X1: 100, Y1: 0, X2: 100, Y2: 100, Width: 6},
	}
	islandB := []pcbTrack{
		{ID: "b1", Net: "N2", Layer: 1, X1: 500, Y1: 0, X2: 600, Y2: 0, Width: 6},
		{ID: "b2", Net: "N2", Layer: 1, X1: 600, Y1: 0, X2: 600, Y2: 100, Width: 6},
	}
	order := func(tracks []pcbTrack) string {
		var ids []string
		for _, f := range findFloatingTrackIslands(tracks, nil, nil, nil, nil) {
			ids = append(ids, strings.Join(f.Primitives, ","))
		}
		return strings.Join(ids, " | ")
	}
	want := order(append(append([]pcbTrack{}, islandA...), islandB...))
	if want != "a1,a2 | b1,b2" {
		t.Fatalf("unexpected island order %q", want)
	}
	for i := 0; i < 20; i++ {
		if got := order(append(append([]pcbTrack{}, islandB...), islandA...)); got != want {
			t.Fatalf("run %d: island order %q, want %q", i, got, want)
		}
	}
}
