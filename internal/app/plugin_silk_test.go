package app

import (
	"encoding/json"
	"testing"
)

func TestPluginSilk(t *testing.T) {
	tools := silkTools()
	row := pluginObject{"primitiveId": "ref", "visible": true, "text": "U1", "layer": 3.0, "x": 0.0, "y": 1.0, "rotation": 0.0}
	rows := []any{row}
	calls := 0
	read := func(action string, _ pluginObject) (pluginObject, error) {
		calls++
		if action == "document.current" {
			return pluginObject{"uuid": "d", "parentProjectUuid": "p", "documentType": "pcb"}, nil
		}
		if action != "pcb.silk.list" {
			t.Fatal(action)
		}
		return pluginObject{"texts": rows, "count": float64(len(rows))}, nil
	}
	run := func(i int, items []pluginObject, fail bool) pluginObject {
		t.Helper()
		input := pluginObject{"documentUuid": "d"}
		if items != nil {
			input["items"] = items
		}
		b, _ := json.Marshal(input)
		r, e := runReadTool(tools[i], string(b), read)
		if (e != nil) != fail {
			t.Fatal(e, r)
		}
		return r
	}
	add := pluginObject{"text": "PA1", "x": 5, "y": 10, "layer": 3}
	move := pluginObject{"primitiveId": "ref", "text": "U1", "layer": 3, "x": 8, "y": 15, "rotation": -90}
	for _, bad := range [][]pluginObject{{add, add}, {move, move}, {{"text": "a", "layer": 1, "x": 2, "y": 3}}, {{"text": "a", "layer": 3, "x": 2, "y": 3, "action": "delete"}}, {{"text": "b", "layer": 3, "x": 2, "y": 3, "lineWidth": 0}}, make([]pluginObject, 21)} {
		run(1, bad, true)
	}
	run(2, []pluginObject{add}, true)
	if calls != 0 {
		t.Fatal(calls)
	}
	run(1, []pluginObject{{"text": "new", "layer": 3, "x": 0, "y": 1}}, true)
	if len(run(0, nil, false)["texts"].([]pluginObject)) != 1 {
		t.Fatal("list")
	}
	items := []pluginObject{move, add}
	steps := run(1, items, false)["steps"].([]pluginObject)
	if steps[0]["action"] != "pcb.silk.set" || steps[0]["payload"].(pluginObject)["text"] != nil || steps[1]["action"] != "pcb.silk.add" {
		t.Fatal(steps)
	}
	row["text"] = "U2"
	run(1, items, true)
	row["text"] = "U1"
	add["primitiveId"] = "new"
	if run(2, items, false)["verified"] != false {
		t.Fatal("missing")
	}
	rows = append(rows, pluginObject{"primitiveId": "new", "text": "PA1", "layer": 3.0, "x": 5.0, "y": 10.0, "visible": true})
	row["x"], row["y"], row["rotation"] = 8.0, 15.0, 270.0
	if run(2, items, false)["verified"] != true {
		t.Fatal("mismatch")
	}
	row["visible"] = false
	if run(2, items, false)["verified"] != false {
		t.Fatal("hidden")
	}
}
