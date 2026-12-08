package app

import "testing"

func TestFetchSchWirePolylinesPrefersTypedRead(t *testing.T) {
	cfg, daemon, cleanup := newAutolayoutTestDaemon(t, func(_ int, call autolayoutTestCall) string {
		switch call.Action {
		case "schematic.wire.list":
			return autolayoutOK("page-a", `{"count":2,"scope":"activePage","wires":[{"primitiveId":"w1","line":[0,0,40,0,40,0,40,20],"net":"VBUS"},{"primitiveId":"w2","line":[0,0,"x",1],"net":""}]}`)
		default:
			t.Errorf("unexpected action: %s", call.Action)
			return autolayoutOK("page-a", `{}`)
		}
	})
	defer cleanup()
	wires, source, err := fetchSchWirePolylinesSourced(cfg, "", "page-a")
	if err != nil {
		t.Fatal(err)
	}
	if source != schWireReadTyped {
		t.Fatalf("source = %q, want typed", source)
	}
	if len(wires) != 1 || wires[0].ID != "w1" || len(wires[0].ObservedSegments) != 2 {
		t.Fatalf("wires = %+v", wires)
	}
	for _, call := range daemon.snapshot() {
		if call.Action == "debug.exec_js" {
			t.Fatal("typed read must not touch debug.exec_js")
		}
	}
}

func TestFetchSchWirePolylinesFallsBackOnlyForUnknownAction(t *testing.T) {
	cfg, _, cleanup := newAutolayoutTestDaemon(t, func(_ int, call autolayoutTestCall) string {
		switch call.Action {
		case "schematic.wire.list":
			return `{"ok":false,"error":{"code":"UNKNOWN_ACTION","message":"Unknown action"}}`
		case "debug.exec_js":
			return autolayoutOK("page-a", `{"value":{"wires":[{"id":"w1","line":[410,600,410,530]}]}}`)
		default:
			return autolayoutOK("page-a", `{}`)
		}
	})
	defer cleanup()
	wires, source, err := fetchSchWirePolylinesSourced(cfg, "", "page-a")
	if err != nil {
		t.Fatal(err)
	}
	if source != schWireReadDebugExec || len(wires) != 1 || wires[0].ID != "w1" {
		t.Fatalf("source=%q wires=%+v", source, wires)
	}

	cfg2, daemon2, cleanup2 := newAutolayoutTestDaemon(t, func(_ int, call autolayoutTestCall) string {
		if call.Action == "schematic.wire.list" {
			return `{"ok":false,"error":{"code":"EDA_API_UNAVAILABLE","message":"host busy"}}`
		}
		return autolayoutOK("page-a", `{}`)
	})
	defer cleanup2()
	if _, _, err := fetchSchWirePolylinesSourced(cfg2, "", "page-a"); err == nil {
		t.Fatal("a typed read failure other than UNKNOWN_ACTION must surface, not fall back")
	}
	for _, call := range daemon2.snapshot() {
		if call.Action == "debug.exec_js" {
			t.Fatal("must not fall back to debug.exec_js on a real read failure")
		}
	}
}
