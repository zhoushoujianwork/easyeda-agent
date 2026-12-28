package app

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPluginSchematic(t *testing.T) {
	tools := schematicTools()
	doc := pluginObject{"uuid": "d", "parentProjectUuid": "p", "documentType": "schematic"}
	circuit := pluginObject{"components": []any{"U1", "U2"}, "nets": []any{"VCC"}, "floatingPins": []any{"U1.1"}, "netlistAvailable": true}
	check := pluginObject{"passed": false, "summary": pluginObject{}, "findings": []any{"first", "second"}}
	drift := false
	calls := 0
	read := func(action string, p pluginObject) (pluginObject, error) {
		calls++
		switch action {
		case "document.current":
			return doc, nil
		case "schematic.read":
			if p["allPages"] != false || p["includeCheck"] != false {
				t.Fatal(p)
			}
			return circuit, nil
		case "schematic.check":
			if drift {
				circuit["nets"] = []any{"GND"}
			}
			return check, nil
		default:
			t.Fatal(action)
			return nil, nil
		}
	}
	run := func(i int, fields pluginObject, want string) pluginObject {
		t.Helper()
		fields["documentUuid"] = "d"
		b, _ := json.Marshal(fields)
		r, e := runReadTool(tools[i], string(b), read)
		if want != "" {
			if e == nil || !strings.Contains(e.Error(), want) || r != nil {
				t.Fatal(r, e, want)
			}
		} else if e != nil {
			t.Fatal(e)
		}
		return r
	}
	for _, bad := range []pluginObject{{"window": "x"}, {"allPages": true}, {"limit": 0}, {"limit": 26}, {"offset": 0.5}, {"section": "unknown"}, {"snapshot": nil}, {"offset": 1}} {
		fields := bad
		fields["documentUuid"] = "d"
		b, _ := json.Marshal(fields)
		if _, err := runReadTool(tools[0], string(b), read); err == nil {
			t.Fatal(fields)
		}
	}
	if calls != 0 {
		t.Fatal(calls)
	}
	doc["documentType"] = "pcb"
	run(0, pluginObject{}, "mismatch")
	doc["documentType"] = "schematic"
	doc["uuid"] = "other"
	run(0, pluginObject{}, "mismatch")
	if calls != 2 {
		t.Fatal(calls)
	}
	doc["uuid"] = "d"
	first := run(0, pluginObject{"limit": 1}, "")
	second := run(0, pluginObject{"snapshot": first["nextSnapshot"], "offset": first["nextOffset"]}, "")
	if second["components"].([]any)[0] != "U2" || second["nextOffset"] != nil {
		t.Fatal(second)
	}
	results := run(1, pluginObject{"snapshot": first["snapshot"], "limit": 1}, "")
	if results["passed"] != false {
		t.Fatal(results)
	}
	next := pluginObject{"snapshot": results["nextSnapshot"], "offset": results["nextOffset"]}
	if run(1, next, "")["findings"].([]any)[0] != "second" {
		t.Fatal(next)
	}
	check["findings"] = []any{"changed", "second"}
	run(1, next, "results changed")
	drift = true
	run(1, pluginObject{}, "during check")
	drift = false
	run(0, pluginObject{"snapshot": first["snapshot"]}, "snapshot changed")
	circuit["netlistAvailable"] = false
	check["passed"] = true
	check["findings"] = []any{}
	for _, section := range []string{"nets", "floatingPins"} {
		r := run(0, pluginObject{"section": section}, "")
		if r["status"] != "partial" || r[section] != nil || r["floatingPinCount"] != nil {
			t.Fatal(r)
		}
	}
	if r := run(1, pluginObject{}, ""); r["passed"] != nil || r["status"] != "partial" {
		t.Fatal(r)
	}
	circuit["components"] = []any{strings.Repeat("a", 32000), strings.Repeat("b", 32000)}
	if r := run(0, pluginObject{}, ""); r["nextOffset"] != 1 {
		t.Fatal("expected byte-limited page")
	}
	circuit["components"] = []any{strings.Repeat("a", 65000)}
	run(0, pluginObject{}, "budget")
}

func TestPluginSchematicPendingIDs(t *testing.T) {
	q := schematicQuery{document: "d", section: "components", limit: 1}
	reads := 0
	id := ""
	read := func(action string, _ pluginObject) (pluginObject, error) {
		if action == "document.current" {
			return pluginObject{"uuid": "d", "documentType": "schematic", "parentProjectUuid": "p"}, nil
		}
		reads++
		row := pluginObject{"componentType": "part", "uniqueId": id}
		id = "assigned"
		return pluginObject{"components": []any{row, "R2"}, "nets": []any{}, "floatingPins": []any{}}, nil
	}
	first, err := readSchematic(q, read)
	if err != nil || reads != 2 || first["components"].([]any)[0].(pluginObject)["uniqueId"] != "assigned" {
		t.Fatal(first, reads, err)
	}
	q.snapshot = first["nextSnapshot"].(string)
	q.offset = 1
	if _, err = readSchematic(q, read); err != nil || reads != 3 {
		t.Fatal(reads, err)
	}
	// An empty ID after a cursor was issued must still invalidate the read.
	id = ""
	if _, err = readSchematic(q, read); err == nil || reads != 4 {
		t.Fatal(reads, err)
	}
	q.offset = 0
	id = ""
	if _, err = readSchematic(q, read); err == nil || reads != 5 {
		t.Fatal(reads, err)
	}
	q.snapshot = ""
	q.limit = 2
	id = ""
	if _, err = readSchematic(q, read); err != nil || reads != 6 {
		t.Fatal(reads, err)
	}
}
