package app

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPluginPlacement(t *testing.T) {
	tools := placementTools()
	id := strings.Repeat("a", 32)
	part := pluginObject{"designator": "R1", "uuid": id, "libraryUuid": "lib", "x": 10, "y": 20}
	var components []any = []any{}
	calls := 0
	device := pluginObject{"uuid": id, "libraryUuid": "lib"}
	read := func(action string, p pluginObject) (pluginObject, error) {
		calls++
		switch action {
		case "document.current":
			return pluginObject{"parentProjectUuid": "project", "uuid": "doc", "documentType": "schematic"}, nil
		case "schematic.components.list":
			return pluginObject{"components": components}, nil
		case "library.device.get":
			return pluginObject{"device": device}, nil
		default:
			t.Fatalf("unexpected action %v", action)
			return nil, nil
		}
	}
	request := func(i int, parts ...pluginObject) (pluginObject, error) {
		b, _ := json.Marshal(pluginObject{"documentUuid": "doc", "placements": parts})
		return runReadTool(tools[i], string(b), read)
	}
	if _, err := request(0, part, part); err == nil {
		t.Fatal("duplicate accepted")
	}
	part["force"] = true
	if _, err := request(0, part); err == nil || calls != 0 {
		t.Fatal("override accepted")
	}
	delete(part, "force")
	device["uuid"] = "other"
	if _, err := request(0, part); err == nil {
		t.Fatal("wrong identity")
	}
	device["uuid"] = id
	plan, err := request(0, part)
	if err != nil || plan["steps"].([]pluginObject)[0]["action"] != "schematic.component.place" {
		t.Fatal(plan, err)
	}
	placed := pluginObject{"primitiveId": "e1", "componentType": "part", "designator": "R1", "x": float64(10), "y": float64(20), "device": device}
	components = []any{placed}
	if _, err := request(0, part); err == nil {
		t.Fatal("existing ref accepted")
	}
	if r, e := request(1, part); e != nil || r["verified"] != true {
		t.Fatal(r, e)
	}
	placed["x"] = float64(11)
	if r, e := request(1, part); e != nil || r["verified"] != false || r["status"] != "partial" {
		t.Fatal(r, e)
	}
	placed["designator"] = "R2"
	placed["x"] = float64(10)
	if _, err := request(0, part); err == nil {
		t.Fatal("occupied anchor accepted")
	}
}
