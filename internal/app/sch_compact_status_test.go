package app

import (
	"reflect"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/internal/workflow"
)

// Only real parts count, by designator, case- and order-insensitive.
func TestSchPartSetKeepsRealPartsOnly(t *testing.T) {
	comps := []layoutComp{
		{Designator: "u1", ComponentType: "part"},
		{Designator: "C2", ComponentType: "part"},
		{Designator: "GND", ComponentType: "netflag"},
		{Designator: "C1"},
		{Designator: "U1", ComponentType: "part"},
	}
	if got := schPartSet(comps); !reflect.DeepEqual(got, []string{"C1", "C2", "U1"}) {
		t.Fatalf("parts: %v", got)
	}
}

// A page owes the compaction until zone-arrange --apply recorded exactly its
// current parts; adding or removing a part makes it owed again.
func TestSchCompactOwed(t *testing.T) {
	parts := []string{"C1", "C2", "U1"}
	rec := &workflow.SchCompacted{Parts: []string{"C1", "C2", "U1"}}
	for _, tc := range []struct {
		name  string
		rec   *workflow.SchCompacted
		parts []string
		want  bool
	}{
		{"never applied", nil, parts, true},
		{"applied, unchanged", rec, parts, false},
		{"part added since", rec, []string{"C1", "C2", "D1", "U1"}, true},
		{"part swapped since", rec, []string{"C1", "C3", "U1"}, true},
		{"single part page", nil, []string{"U1"}, false},
	} {
		if got := schCompactOwed(tc.rec, tc.parts); got != tc.want {
			t.Errorf("%s: owed=%v want %v", tc.name, got, tc.want)
		}
	}
}

// An owed page fails the check (warn: passed:false, --strict blocks); a landed
// or waived record for the same parts clears it; a waiver shows as info; an
// unreadable status never fails the page on a guess.
func TestApplyCompactFinding(t *testing.T) {
	parts := []string{"C1", "C2", "U1"}
	clean := func() checkReport { return checkReport{Passed: true} }
	types := func(rep checkReport) []string {
		var out []string
		for _, f := range rep.Findings {
			out = append(out, f.Type+":"+f.Level)
		}
		return out
	}

	rep := clean()
	applyCompactFinding(&rep, nil, parts, true)
	if rep.Passed || rep.Summary.CompactLayoutPending != 1 || rep.Summary.Total != 1 || len(rep.NextSteps) == 0 {
		t.Fatalf("owed page: passed=%v summary=%+v next=%d", rep.Passed, rep.Summary, len(rep.NextSteps))
	}
	if got := types(rep); !reflect.DeepEqual(got, []string{"compact-layout-pending:warn"}) {
		t.Fatalf("owed findings: %v", got)
	}
	if blockingCheckFindings(rep, true) != 1 || blockingCheckFindings(rep, false) != 0 {
		t.Fatalf("owed page must block only under --strict")
	}

	rep = clean()
	applyCompactFinding(&rep, &workflow.SchCompacted{Parts: parts}, parts, true)
	if !rep.Passed || len(rep.Findings) != 0 || len(rep.NextSteps) != 0 {
		t.Fatalf("landed page: %+v", rep)
	}

	rep = clean()
	applyCompactFinding(&rep, &workflow.SchCompacted{Parts: parts, Waived: true, Reason: "blocked: U1 放不下"}, parts, true)
	if !rep.Passed || !reflect.DeepEqual(types(rep), []string{"compact-layout-waived:info"}) {
		t.Fatalf("waived page: passed=%v %v", rep.Passed, types(rep))
	}
	if m := rep.Findings[0].Message; !strings.Contains(m, "blocked: U1 放不下") || !strings.Contains(m, "不是用户要求") || !strings.Contains(m, "总结") {
		t.Fatalf("waiver line must carry the reason, who asked, and the summary duty: %s", m)
	}
	rep = clean()
	applyCompactFinding(&rep, &workflow.SchCompacted{Parts: parts, Waived: true, Reason: "保留手工排布", ByUser: true}, parts, true)
	if m := rep.Findings[0].Message; !rep.Passed || !strings.Contains(m, "by-user") {
		t.Fatalf("by-user waiver: passed=%v %s", rep.Passed, m)
	}

	rep = clean()
	applyCompactFinding(&rep, &workflow.SchCompacted{Parts: parts, Waived: true, Reason: "old"}, []string{"C1", "C2", "D1", "U1"}, true)
	if rep.Passed || rep.Summary.CompactLayoutPending != 1 {
		t.Fatalf("waiver must lapse when parts change: %+v", rep.Summary)
	}

	rep = clean()
	applyCompactFinding(&rep, nil, nil, false)
	if !rep.Passed || len(rep.Findings) != 0 || len(rep.NextSteps) == 0 {
		t.Fatalf("unknown status: passed=%v findings=%d next=%d", rep.Passed, len(rep.Findings), len(rep.NextSteps))
	}
}
