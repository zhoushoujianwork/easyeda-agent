package app

import (
	"strings"
	"testing"
)

// #524:同一位号的多个子件不能被当成一个器件落地。
func TestZaMultiUnitRefusal(t *testing.T) {
	single := []layoutComp{
		{ID: "a", Designator: "U1", ComponentType: "part"},
		{ID: "b", Designator: "C1", ComponentType: "part"},
		{ID: "c", Designator: "C?", ComponentType: "part"},
		{ID: "d", Designator: "C?", ComponentType: "part"},
		{ID: "e", Designator: "GND", ComponentType: "netflag"},
		{ID: "f", Designator: "GND", ComponentType: "netflag"},
	}
	if err := zaMultiUnitRefusal(single); err != nil {
		t.Fatalf("no multi-unit part, got %v", err)
	}
	multi := append(single, layoutComp{ID: "g", Designator: "u1", ComponentType: "part"},
		layoutComp{ID: "h", Designator: "U1", ComponentType: ""})
	err := zaMultiUnitRefusal(multi)
	if err == nil || !strings.Contains(err.Error(), "U1(3 个子件)") || !strings.Contains(err.Error(), "compact-waive") {
		t.Fatalf("want multi-unit refusal for U1, got %v", err)
	}
	if _, _, berr := zaaBuildExec(&zoneArrangeOut{}, &zaScene{comps: multi}, defaultPartitionOpts()); berr == nil {
		t.Fatal("zaaBuildExec must refuse a page with a multi-unit part")
	}
	out := &zoneArrangeOut{Verdict: "pass", ApplyRefusal: err.Error()}
	if why := schCompactWaiveRefusal(out, nil); why != "" {
		t.Fatalf("waiver must be accepted when apply is refused, got %q", why)
	}
}
