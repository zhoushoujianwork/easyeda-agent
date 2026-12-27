package app

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode"
)

const silkBatchLimit = 20

func silkTools() []pluginTool {
	text := pluginObject{"type": "string", "minLength": 1, "maxLength": 120}
	coord := pluginObject{"type": "number", "minimum": -100000, "maximum": 100000}
	style := pluginObject{"type": "number", "exclusiveMinimum": 0, "maximum": 1000}
	props := pluginObject{"primitiveId": text, "text": text, "layer": pluginObject{"type": "integer", "enum": []int{3, 4}}, "x": coord, "y": coord, "rotation": pluginObject{"type": "number", "minimum": -360, "maximum": 360}, "lineWidth": style, "fontSize": style}
	actions := []string{"document.current", "pcb.silk.list"}
	schema := func(p pluginObject, required ...string) pluginObject {
		return pluginObject{"type": "object", "additionalProperties": false, "properties": p, "required": required}
	}
	batch := func(verify bool) pluginObject {
		required := []string{"text", "layer", "x", "y"}
		if verify {
			required = append(required, "primitiveId")
		}
		return schema(pluginObject{"documentUuid": text, "items": pluginObject{"type": "array", "minItems": 1, "maxItems": silkBatchLimit, "items": schema(props, required...)}}, "documentUuid", "items")
	}
	return []pluginTool{
		{"pcb_silk_read", "读取活动 PCB 可见丝印文字和位号的 ID、坐标、层和样式，单位 mil。", schema(pluginObject{"documentUuid": text}, "documentUuid"), actions},
		{"pcb_silk_plan", "预检 1–20 项丝印添加或调整。每项 text、layer（3 顶 4 底）、x、y 必填，单位 mil。新增不传 primitiveId；移动或调整样式传原 ID、原文、原层。不改字、不删。只检查身份及锚点，仍须 pcb check。", batch(false), actions},
		{"pcb_silk_verify", "按写入回执的 primitiveId 逐项核实可见丝印文字、层、坐标及指定样式，不代表保存或间距检查通过。", batch(true), actions},
	}
}

func silkString(v any) bool {
	s, ok := v.(string)
	return ok && strings.TrimSpace(s) != "" && len([]rune(s)) <= 120 && strings.IndexFunc(s, unicode.IsControl) < 0
}

func silkArgs(id, input string) (string, []pluginObject, error) {
	var b pluginObject
	if len(input) > 24000 || json.Unmarshal([]byte(input), &b) != nil || !silkString(b["documentUuid"]) {
		return "", nil, fmt.Errorf("exact PCB documentUuid required")
	}
	doc := b["documentUuid"].(string)
	if id == "pcb_silk_read" && len(b) == 1 {
		return doc, nil, nil
	}
	rows, _ := b["items"].([]any)
	if id == "pcb_silk_read" || len(b) != 2 || len(rows) < 1 || len(rows) > silkBatchLimit {
		return "", nil, fmt.Errorf("expected 1-20 silk items")
	}
	seen := map[string]bool{}
	points := map[[3]float64]bool{}
	var items []pluginObject
	for i, raw := range rows {
		p, _ := raw.(pluginObject)
		err := fmt.Errorf("invalid silk item %d or duplicate id/anchor", i)
		if !silkString(p["text"]) || (p["layer"] != float64(3) && p["layer"] != float64(4)) || p["x"] == nil || p["y"] == nil {
			return "", nil, err
		}
		if v, exists := p["primitiveId"]; exists || id == "pcb_silk_verify" {
			if !silkString(v) || seen[v.(string)] {
				return "", nil, err
			}
			seen[v.(string)] = true
		}
		for k, v := range p {
			n, ok := v.(float64)
			switch k {
			case "text", "layer", "primitiveId":
			case "x", "y":
				if !ok || math.Abs(n) > 100000 {
					return "", nil, err
				}
			case "rotation":
				if !ok || math.Abs(n) > 360 {
					return "", nil, err
				}
			case "fontSize", "lineWidth":
				if !ok || n <= 0 || n > 1000 {
					return "", nil, err
				}
			default:
				return "", nil, err
			}
		}
		key := [3]float64{p["layer"].(float64), p["x"].(float64), p["y"].(float64)}
		if points[key] {
			return "", nil, err
		}
		points[key] = true
		items = append(items, p)
	}
	return doc, items, nil
}

func silkMatches(row, p pluginObject) bool {
	for k, v := range p {
		if n, ok := v.(float64); ok {
			got, ok := row[k].(float64)
			if !ok {
				return false
			}
			delta := n - got
			if k == "rotation" {
				delta = math.Remainder(delta, 360)
			}
			if math.Abs(delta) > 0.001 {
				return false
			}
		} else if row[k] != v {
			return false
		}
	}
	return true
}

func readSilk(tool pluginTool, input string, read pluginRead) (pluginObject, error) {
	doc, items, err := silkArgs(tool.ID, input)
	if err != nil {
		return nil, err
	}
	page, err := read("document.current", pluginObject{})
	if err != nil {
		return nil, err
	}
	project, _ := page["parentProjectUuid"].(string)
	if project == "" || page["uuid"] != doc || page["documentType"] != "pcb" {
		return nil, fmt.Errorf("active PCB mismatch")
	}
	inventory, err := read("pcb.silk.list", pluginObject{})
	if err != nil {
		return nil, err
	}
	rows, ok := inventory["texts"].([]any)
	if !ok || inventory["count"] != float64(len(rows)) || inventory["partial"] == true {
		return nil, fmt.Errorf("incomplete silk inventory")
	}
	byID := map[string]pluginObject{}
	visible := []pluginObject{}
	for _, raw := range rows {
		row, _ := raw.(pluginObject)
		id, _ := row["primitiveId"].(string)
		if id == "" || byID[id] != nil {
			return nil, fmt.Errorf("ambiguous silk inventory")
		}
		byID[id] = row
		if row["visible"] != true {
			continue
		}
		compact := pluginObject{}
		for _, k := range []string{"primitiveId", "kind", "text", "layer", "x", "y", "rotation", "fontSize", "lineWidth"} {
			compact[k] = row[k]
		}
		visible = append(visible, compact)
	}
	out := pluginObject{"status": "ok", "documentUuid": doc, "projectUuid": project}
	if tool.ID == "pcb_silk_read" {
		out["texts"] = visible
		if data, _ := json.Marshal(out); len(data) > 60000 {
			return nil, fmt.Errorf("silk inventory too large; use pcb silk-list with filtering")
		}
		return out, nil
	}
	var steps, checks []pluginObject
	verified := true
	for _, p := range items {
		id, _ := p["primitiveId"].(string)
		row := byID[id]
		valid := row["visible"] == true && row["text"] == p["text"] && row["layer"] == p["layer"]
		if tool.ID == "pcb_silk_verify" {
			match := valid && silkMatches(row, p)
			verified = verified && match
			checks = append(checks, pluginObject{"primitiveId": id, "verified": match})
			continue
		}
		for _, r := range visible {
			if r["primitiveId"] != id && silkMatches(r, pluginObject{"layer": p["layer"], "x": p["x"], "y": p["y"]}) {
				return nil, fmt.Errorf("occupied silk anchor for %s", p["text"])
			}
		}
		if id == "" {
			steps = append(steps, pluginObject{"action": "pcb.silk.add", "payload": p})
			continue
		}
		if !valid || row["locked"] == true {
			return nil, fmt.Errorf("silk target unavailable or changed: %s", id)
		}
		payload := pluginObject{"primitiveIds": []string{id}}
		for _, k := range []string{"x", "y", "rotation", "fontSize", "lineWidth"} {
			if v, ok := p[k]; ok {
				payload[k] = v
			}
		}
		steps = append(steps, pluginObject{"action": "pcb.silk.set", "payload": payload})
	}
	if tool.ID == "pcb_silk_verify" {
		out["items"] = checks
		out["verified"] = verified
	} else {
		out["steps"] = steps
	}
	return out, nil
}
