package app

import (
	"reflect"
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
