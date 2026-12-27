package app

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

var placementRef = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_]{0,30}[0-9]$")
var placementDevice = regexp.MustCompile("^[a-fA-F0-9]{32}$")

func placementTools() []pluginTool {
	text := pluginObject{"type": "string", "minLength": 1, "maxLength": 120}
	point := pluginObject{"type": "number", "minimum": -100000, "maximum": 100000}
	part := pluginObject{"type": "object", "additionalProperties": false, "required": []string{"uuid", "libraryUuid", "designator", "x", "y"},
		"properties": pluginObject{"uuid": pluginObject{"type": "string", "pattern": placementDevice.String()}, "libraryUuid": text,
			"designator": pluginObject{"type": "string", "pattern": placementRef.String()}, "x": point, "y": point}}
	props := pluginObject{"documentUuid": text, "placements": pluginObject{"type": "array", "minItems": 1, "maxItems": pluginBatch, "items": part}}
	schema := pluginObject{"type": "object", "additionalProperties": false, "properties": props, "required": []string{"documentUuid", "placements"}}
	return []pluginTool{
		{"schematic_plan", "只读预检当前页新增 1–8 个单元件符号的器件，使用库 uuid、libraryUuid、位号和原理图坐标。核对库身份、位号及锚点。不执行写入，不证明几何无重叠。", schema, []string{"document.current", "schematic.components.list", "library.device.get"}},
		{"design_verify", "回读当前原理图，逐项核实 placements 中的位号、器件库身份和坐标。不代表已保存或电路检查通过。", schema, []string{"document.current", "schematic.components.list"}},
	}
}

func placementInput(input string) (string, []pluginObject, error) {
	var body pluginObject
	if len(input) > 16384 || json.Unmarshal([]byte(input), &body) != nil || len(body) != 2 {
		return "", nil, fmt.Errorf("expected documentUuid and placements")
	}
	doc, _ := body["documentUuid"].(string)
	rows, _ := body["placements"].([]any)
	if strings.TrimSpace(doc) == "" || len([]rune(doc)) > 120 || len(rows) < 1 || len(rows) > pluginBatch {
		return "", nil, fmt.Errorf("exact page and 1-%d placements required", pluginBatch)
	}
	refs := map[string]bool{}
	points := map[[2]float64]bool{}
	var parts []pluginObject
	for i, v := range rows {
		p, _ := v.(pluginObject)
		id, _ := p["uuid"].(string)
		lib, _ := p["libraryUuid"].(string)
		ref, _ := p["designator"].(string)
		x, xok := p["x"].(float64)
		y, yok := p["y"].(float64)
		if len(p) != 5 || !placementDevice.MatchString(id) || lib == "" || strings.TrimSpace(lib) != lib || len([]rune(lib)) > 120 || !placementRef.MatchString(ref) || !xok || !yok || x < -100000 || x > 100000 || y < -100000 || y > 100000 {
			return "", nil, fmt.Errorf("invalid library identity, designator or coordinate at placement %d", i)
		}
		k, xy := strings.ToUpper(ref), [2]float64{x, y}
		if refs[k] || points[xy] {
			return "", nil, fmt.Errorf("duplicate designator or anchor: %s", ref)
		}
		refs[k], points[xy] = true, true
		parts = append(parts, p)
	}
	return doc, parts, nil
}

func placementRead(tool pluginTool, input string, read pluginRead) (pluginObject, error) {
	doc, parts, err := placementInput(input)
	if err != nil {
		return nil, err
	}
	page, err := read("document.current", pluginObject{})
	if err != nil {
		return nil, err
	}
	project, _ := page["parentProjectUuid"].(string)
	if project == "" || page["uuid"] != doc || page["documentType"] != "schematic" {
		return nil, fmt.Errorf("active schematic page mismatch")
	}
	plan := tool.ID == "schematic_plan"
	r, err := read("schematic.components.list", pluginObject{"allPages": false, "includeDeviceIdentity": !plan})
	if err != nil {
		return nil, err
	}
	rows, ok := r["components"].([]any)
	if !ok {
		return nil, fmt.Errorf("missing component inventory")
	}
	byRef := map[string][]pluginObject{}
	for _, row := range rows {
		part, ok := row.(pluginObject)
		if !ok {
			return nil, fmt.Errorf("invalid component record")
		}
		ref, _ := part["designator"].(string)
		key := strings.ToUpper(ref)
		byRef[key] = append(byRef[key], part)
	}
	out := pluginObject{"projectUuid": project, "documentUuid": doc, "status": "ok"}
	var items []pluginObject
	for _, p := range parts {
		ref := p["designator"].(string)
		matches := byRef[strings.ToUpper(ref)]
		if plan {
			if len(matches) > 0 {
				return nil, fmt.Errorf("designator already present: %s", ref)
			}
			for _, row := range rows {
				c := row.(pluginObject)
				if c["x"] == p["x"] && c["y"] == p["y"] {
					return nil, fmt.Errorf("occupied anchor: %s", ref)
				}
			}
			asset, err := read("library.device.get", pluginObject{"uuid": p["uuid"], "libraryUuid": p["libraryUuid"]})
			if err != nil {
				return nil, err
			}
			d, _ := asset["device"].(pluginObject)
			if d["uuid"] != p["uuid"] || d["libraryUuid"] != p["libraryUuid"] {
				return nil, fmt.Errorf("device identity mismatch for %s", ref)
			}
			items = append(items, pluginObject{"action": "schematic.component.place", "payload": p})
			continue
		}
		item := pluginObject{"designator": ref, "verified": false}
		if len(matches) == 1 {
			c := matches[0]
			d, _ := c["device"].(pluginObject)
			pid, _ := c["primitiveId"].(string)
			if c["componentType"] == "part" && pid != "" && c["designator"] == ref && c["deviceIdentityError"] == nil && c["deviceIdentityCompatibilityError"] == nil && d["uuid"] == p["uuid"] && d["libraryUuid"] == p["libraryUuid"] && c["x"] == p["x"] && c["y"] == p["y"] {
				item["verified"] = true
				item["primitiveId"] = pid
			}
		}
		if item["verified"] != true {
			out["status"] = "partial"
		}
		items = append(items, item)
	}
	if plan {
		out["steps"] = items
	} else {
		out["items"] = items
		out["verified"] = out["status"] == "ok"
	}
	return out, nil
}
