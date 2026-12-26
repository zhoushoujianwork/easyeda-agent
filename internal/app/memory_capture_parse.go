package app

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// memoryRoleMap is the explicit mapping from source component/net identifiers
// to reusable role/slot IDs used when normalizing a connectivity snapshot.
type memoryRoleMap struct {
	SchemaVersion int               `json:"schemaVersion"`
	Components    map[string]string `json:"components"`
	Nets          map[string]string `json:"nets"`
}

func memoryParseRoleMap(raw []byte) (*memoryRoleMap, error) {
	var rm memoryRoleMap
	if err := memoryDecodeStrict(raw, &rm); err != nil {
		return nil, fmt.Errorf("role map JSON: %w", err)
	}
	if rm.SchemaVersion != 1 {
		return nil, fmt.Errorf("role map: unsupported schemaVersion %d", rm.SchemaVersion)
	}
	if len(rm.Components) == 0 && len(rm.Nets) == 0 {
		return nil, fmt.Errorf("role map: components or nets mapping is required")
	}
	for k, v := range rm.Components {
		if strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
			return nil, fmt.Errorf("role map: empty component mapping %q -> %q", k, v)
		}
	}
	for k, v := range rm.Nets {
		if strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
			return nil, fmt.Errorf("role map: empty net mapping %q -> %q", k, v)
		}
	}
	return &rm, nil
}

func memorySortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func memorySummaryTopFields(obj map[string]any, summary map[string]any) {
	keys := memorySortedKeys(obj)
	if len(keys) > 32 {
		keys = keys[:32]
	}
	summary["topLevelKeys"] = keys
}

func memorySummaryBool(obj map[string]any, key string, summary map[string]any, summaryKey string) (bool, bool) {
	v, ok := obj[key]
	if !ok {
		return false, false
	}
	b, ok := v.(bool)
	summary[summaryKey+"Present"] = true
	summary[summaryKey+"Valid"] = ok
	if ok {
		summary[summaryKey] = b
	}
	return b, ok
}

func memorySummaryCount(v any) (int, bool) {
	switch x := v.(type) {
	case []any:
		return len(x), true
	case json.Number:
		i, err := x.Int64()
		if err == nil && i >= 0 {
			return int(i), true
		}
	case float64:
		if x >= 0 {
			return int(x), true
		}
	}
	return 0, false
}

// memoryBuildCaptureSummary derives deterministic, private-data-free summary
// fields from a captured original output. It never executes or trusts the
// content; unknown formats still keep the original bytes and report jsonValid.
// The returned resultOverride is used for fail-closed key gates (save/reload/
// diff/DRC/status style outputs).
func memoryBuildCaptureSummary(kind, sourceID string, raw []byte, rm *memoryRoleMap, roleMapSHA string) (summary map[string]any, normalized any, resultOverride string, err error) {
	summary = map[string]any{
		"sha256":    memorySHA256Hex(raw),
		"bytes":     len(raw),
		"jsonValid": json.Valid(raw),
	}
	if !json.Valid(raw) {
		summary["json"] = false
		return summary, nil, "", nil
	}
	summary["json"] = true
	parsed, err := memoryDecodeAny(raw)
	if err != nil {
		return summary, nil, "", nil
	}
	obj, isObj := parsed.(map[string]any)
	if !isObj {
		switch parsed.(type) {
		case []any:
			summary["topLevelType"] = "array"
		case string:
			summary["topLevelType"] = "string"
		case bool:
			summary["topLevelType"] = "boolean"
		default:
			summary["topLevelType"] = "scalar"
		}
		if kind == "connectivity-readback" {
			return nil, nil, "", fmt.Errorf("connectivity source must be a JSON object with components/nets")
		}
		return summary, nil, "", nil
	}
	summary["topLevelType"] = "object"
	memorySummaryTopFields(obj, summary)
	// Standard CLI response envelopes put the operation payload under result.
	// Save/diff/DRC/readback kinds inspect that payload; an explicit ok:false
	// envelope fails closed.
	effective := obj
	envelopeOK := true
	if resObj, ok := obj["result"].(map[string]any); ok {
		if okb, has := obj["ok"].(bool); has {
			summary["envelopeOk"] = okb
			envelopeOK = okb
			effective = resObj
		}
	}

	switch kind {
	case "save":
		b, ok := memorySummaryBool(effective, "saved", summary, "saved")
		if !ok || !b || !envelopeOK {
			resultOverride = "incomplete"
		}
	case "reload":
		completedSet := false
		if b, ok := memorySummaryBool(effective, "completed", summary, "completed"); ok {
			completedSet = true
			if !b || !envelopeOK {
				resultOverride = "incomplete"
			}
		}
		if status, ok := effective["status"].(string); ok {
			summary["status"] = status
			switch strings.ToLower(status) {
			case "passed", "pass", "ok", "success", "succeeded":
				if !completedSet {
					summary["completed"] = true
					summary["completedValid"] = true
					completedSet = true
				}
				if !envelopeOK {
					resultOverride = "incomplete"
				}
			case "fail", "failed", "error", "incomplete", "blocked":
				summary["completed"] = false
				summary["completedValid"] = true
				completedSet = true
				resultOverride = "incomplete"
			}
		}
		if !completedSet || summary["completed"] != true {
			resultOverride = "incomplete"
		}
	case "diff":
		if b, ok := memorySummaryBool(effective, "matched", summary, "matched"); ok {
			if !b || !envelopeOK {
				resultOverride = "fail"
			}
		} else if v, present := effective["matched"]; present {
			summary["matchedInvalid"] = fmt.Sprintf("%T", v)
			resultOverride = "fail"
		}
		if cov, ok := effective["coverage"].(map[string]any); ok {
			keys := memorySortedKeys(cov)
			summary["coverageKeys"] = keys
		}
		if mm, ok := effective["mismatches"].([]any); ok {
			summary["mismatchCount"] = len(mm)
		}
	case "drc", "connectivity-check":
		if b, ok := memorySummaryBool(effective, "passed", summary, "passed"); ok {
			if !b || !envelopeOK {
				resultOverride = "fail"
			}
		} else if status, ok := effective["status"].(string); ok {
			summary["status"] = status
			switch strings.ToLower(status) {
			case "fail", "failed", "error":
				resultOverride = "fail"
			case "incomplete", "unknown", "blocked":
				resultOverride = "incomplete"
			}
		}
		if f, ok := memorySummaryCount(effective["findings"]); ok {
			summary["findingCount"] = f
		}
		if f, ok := memorySummaryCount(effective["violations"]); ok {
			summary["violationCount"] = f
		}
		if f, ok := memorySummaryCount(effective["total"]); ok {
			summary["totalCount"] = f
		}
	case "layout-check", "visual-check":
		if b, ok := memorySummaryBool(effective, "passed", summary, "passed"); ok {
			if !b || !envelopeOK {
				resultOverride = "fail"
			}
		}
		if status, ok := effective["status"].(string); ok {
			summary["status"] = status
			switch strings.ToLower(status) {
			case "fail", "failed", "error":
				if resultOverride == "" {
					resultOverride = "fail"
				}
			case "incomplete", "unknown", "blocked":
				if resultOverride == "" {
					resultOverride = "incomplete"
				}
			}
		}
		if f, ok := memorySummaryCount(effective["findings"]); ok {
			summary["findingCount"] = f
		}
	case "route-readback", "write-reconcile", "selection-check":
		if b, ok := memorySummaryBool(effective, "matched", summary, "matched"); ok {
			if !b || !envelopeOK {
				resultOverride = "fail"
			}
		}
		if b, ok := memorySummaryBool(effective, "passed", summary, "passed"); ok {
			if !b || !envelopeOK {
				resultOverride = "fail"
			}
		}
		if nets, ok := effective["perNet"].([]any); ok {
			summary["netCount"] = len(nets)
		}
	case "lib-readback":
		libObj := effective
		if comps, ok := effective["components"].([]any); ok {
			summary["componentCount"] = len(comps)
			if len(comps) > 0 {
				if first, ok := comps[0].(map[string]any); ok {
					libObj = first
				}
			}
		}
		for _, pair := range [][2]string{
			{"part", "name"}, {"libraryUuid", "libraryUuid"}, {"deviceUuid", "deviceUuid"},
			{"lcsc", "lcsc"}, {"package", "footprintName"}, {"symbol", "symbolName"}, {"footprint", "footprintName"},
		} {
			if s, ok := libObj[pair[1]].(string); ok && s != "" {
				summary[pair[0]] = s
				continue
			}
			if s, ok := libObj[pair[0]].(string); ok && s != "" {
				summary[pair[0]] = s
			}
		}
		if _, ok := summary["deviceUuid"]; !ok {
			if s, ok := libObj["uuid"].(string); ok && s != "" {
				summary["deviceUuid"] = s
			}
		}
		if pins, ok := libObj["pins"].([]any); ok {
			summary["pinCount"] = len(pins)
		}
		if n, ok := memorySummaryCount(libObj["pinCount"]); ok {
			summary["pinCount"] = n
		}
	case "connectivity-readback":
		if rm == nil {
			return nil, nil, "", fmt.Errorf("connectivity-readback requires --role-map")
		}
		mapped, sum, err := memoryMapConnectivity(sourceID, obj, rm, roleMapSHA)
		if err != nil {
			return nil, nil, "", err
		}
		normalized = mapped
		for k, v := range sum {
			summary[k] = v
		}
		if roleMapSHA != "" {
			summary["roleMapSha256"] = roleMapSHA
		}
		// Keep sourceID visible for machine summary traceability only.
		summary["sourceId"] = sourceID
	case "plan":
		if n, ok := memorySummaryCount(effective["components"]); ok {
			summary["componentCount"] = n
		}
		if b, ok := memorySummaryBool(effective, "pass", summary, "pass"); ok && (!b || !envelopeOK) {
			resultOverride = "fail"
		}
	}
	return summary, normalized, resultOverride, nil
}

// memoryMapConnectivity maps a raw connectivity-like JSON object into role/slot
// IDs. Unmapped components/nets fail closed; no geometry or coordinates are kept.
func memoryMapConnectivity(_ string, obj map[string]any, rm *memoryRoleMap, roleMapSHA string) (map[string]any, map[string]any, error) {
	rawComponents, ok := obj["components"].([]any)
	if !ok {
		return nil, nil, fmt.Errorf("connectivity source missing components array")
	}
	rawNets, ok := obj["nets"].([]any)
	if !ok {
		return nil, nil, fmt.Errorf("connectivity source missing nets array")
	}
	compLookup := map[string]string{} // source id/ref -> role
	mappedComponents := []any{}
	seenRoles := map[string]bool{}
	for i, c := range rawComponents {
		cm, ok := c.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf("components[%d] must be an object", i)
		}
		var sourceIDs []string
		for _, k := range []string{"id", "ref"} {
			if s, ok := cm[k].(string); ok && s != "" {
				sourceIDs = append(sourceIDs, s)
			}
		}
		if len(sourceIDs) == 0 {
			return nil, nil, fmt.Errorf("components[%d] has no id/ref", i)
		}
		role := ""
		for _, sid := range sourceIDs {
			if r, ok := rm.Components[sid]; ok {
				role = r
				break
			}
		}
		if role == "" {
			return nil, nil, fmt.Errorf("unmapped component %q", sourceIDs[0])
		}
		if seenRoles[role] {
			return nil, nil, fmt.Errorf("duplicate mapped component role %q", role)
		}
		seenRoles[role] = true
		for _, sid := range sourceIDs {
			compLookup[sid] = role
		}
		mc := map[string]any{"id": role, "role": role}
		if sr, ok := cm["role"].(string); ok && sr != "" {
			mc["role"] = sr
		}
		mappedComponents = append(mappedComponents, mc)
	}
	netLookup := map[string]string{} // source id/name -> slot
	mappedNets := []any{}
	seenSlots := map[string]bool{}
	for i, n := range rawNets {
		nm, ok := n.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf("nets[%d] must be an object", i)
		}
		var sourceIDs []string
		for _, k := range []string{"id", "name"} {
			if s, ok := nm[k].(string); ok && s != "" {
				sourceIDs = append(sourceIDs, s)
			}
		}
		if len(sourceIDs) == 0 {
			return nil, nil, fmt.Errorf("nets[%d] has no id/name", i)
		}
		slot := ""
		for _, sid := range sourceIDs {
			if r, ok := rm.Nets[sid]; ok {
				slot = r
				break
			}
		}
		if slot == "" {
			return nil, nil, fmt.Errorf("unmapped net %q", sourceIDs[0])
		}
		if seenSlots[slot] {
			return nil, nil, fmt.Errorf("duplicate mapped net slot %q", slot)
		}
		seenSlots[slot] = true
		for _, sid := range sourceIDs {
			netLookup[sid] = slot
		}
		mn := map[string]any{"id": slot}
		for _, k := range []string{"name", "scope", "role"} {
			if s, ok := nm[k].(string); ok && s != "" {
				mn[k] = s
			}
		}
		mappedNets = append(mappedNets, mn)
	}
	mapped := map[string]any{
		"schemaVersion": 1,
		"components":    mappedComponents,
		"nets":          mappedNets,
	}
	pinNetCount := 0
	rawPinNet, hasPinNet := obj["pinNet"].([]any)
	if !hasPinNet {
		rawPinNet, hasPinNet = obj["connections"].([]any)
	}
	if hasPinNet {
		out := make([]any, 0, len(rawPinNet))
		for i, e := range rawPinNet {
			em, ok := e.(map[string]any)
			if !ok {
				return nil, nil, fmt.Errorf("pinNet[%d] must be an object", i)
			}
			cid, _ := em["componentId"].(string)
			nid, _ := em["netId"].(string)
			role, ok := compLookup[cid]
			if !ok {
				return nil, nil, fmt.Errorf("pinNet[%d]: unmapped component %q", i, cid)
			}
			slot, ok := netLookup[nid]
			if !ok {
				return nil, nil, fmt.Errorf("pinNet[%d]: unmapped net %q", i, nid)
			}
			me := map[string]any{"componentId": role, "netId": slot}
			for _, k := range []string{"pinNumber", "connectionKind"} {
				if s, ok := em[k].(string); ok {
					me[k] = s
				}
			}
			if _, has := me["connectionKind"]; !has {
				if s, ok := em["kind"].(string); ok {
					me["connectionKind"] = s
				}
			}
			out = append(out, me)
			pinNetCount++
		}
		mapped["pinNet"] = out
	}
	pinCount := 0
	if arr, ok := obj["pins"].([]any); ok {
		out := make([]any, 0, len(arr))
		for i, e := range arr {
			em, ok := e.(map[string]any)
			if !ok {
				return nil, nil, fmt.Errorf("pins[%d] must be an object", i)
			}
			cid, _ := em["componentId"].(string)
			role, ok := compLookup[cid]
			if !ok {
				return nil, nil, fmt.Errorf("pins[%d]: unmapped component %q", i, cid)
			}
			mp := map[string]any{"componentId": role}
			for _, k := range []string{"number", "name", "direction", "connectionState"} {
				if s, ok := em[k].(string); ok {
					mp[k] = s
				}
			}
			if nid, ok := em["netId"].(string); ok && nid != "" {
				slot, ok := netLookup[nid]
				if !ok {
					return nil, nil, fmt.Errorf("pins[%d]: unmapped net %q", i, nid)
				}
				mp["netId"] = slot
			}
			if nc, ok := em["noConnected"].(bool); ok {
				mp["noConnected"] = nc
			}
			out = append(out, mp)
			pinCount++
		}
		mapped["pins"] = out
	}
	moduleCount := 0
	if arr, ok := obj["modules"].([]any); ok {
		out := make([]any, 0, len(arr))
		for i, e := range arr {
			em, ok := e.(map[string]any)
			if !ok {
				return nil, nil, fmt.Errorf("modules[%d] must be an object", i)
			}
			mm := map[string]any{}
			if id, ok := em["id"].(string); ok {
				mm["id"] = id
			}
			if core, ok := em["core"].(string); ok {
				if role, ok := compLookup[core]; ok {
					mm["core"] = role
				} else {
					return nil, nil, fmt.Errorf("modules[%d]: unmapped core %q", i, core)
				}
			}
			if members, ok := em["members"].([]any); ok {
				ms := make([]any, 0, len(members))
				for _, mv := range members {
					msStr, _ := mv.(string)
					role, ok := compLookup[msStr]
					if !ok {
						return nil, nil, fmt.Errorf("modules[%d]: unmapped member %q", i, msStr)
					}
					ms = append(ms, role)
				}
				mm["members"] = ms
			}
			if ports, ok := em["ports"].([]any); ok {
				ps := make([]any, 0, len(ports))
				for j, pv := range ports {
					pm, ok := pv.(map[string]any)
					if !ok {
						return nil, nil, fmt.Errorf("modules[%d].ports[%d] must be an object", i, j)
					}
					port := map[string]any{}
					if nid, ok := pm["netId"].(string); ok {
						slot, ok := netLookup[nid]
						if !ok {
							return nil, nil, fmt.Errorf("modules[%d].ports[%d]: unmapped net %q", i, j, nid)
						}
						port["netId"] = slot
					}
					if dir, ok := pm["direction"].(string); ok {
						port["direction"] = dir
					}
					ps = append(ps, port)
				}
				mm["ports"] = ps
			}
			out = append(out, mm)
			moduleCount++
		}
		mapped["modules"] = out
	}
	roleIDs := make([]string, 0, len(seenRoles))
	for r := range seenRoles {
		roleIDs = append(roleIDs, r)
	}
	sort.Strings(roleIDs)
	slotIDs := make([]string, 0, len(seenSlots))
	for s := range seenSlots {
		slotIDs = append(slotIDs, s)
	}
	sort.Strings(slotIDs)
	summary := map[string]any{
		"mapped":         true,
		"componentRoles": roleIDs,
		"componentCount": len(roleIDs),
		"netSlots":       slotIDs,
		"netCount":       len(slotIDs),
		"pinNetCount":    pinNetCount,
		"pinCount":       pinCount,
		"moduleCount":    moduleCount,
	}
	if roleMapSHA != "" {
		summary["roleMapSha256"] = roleMapSHA
	}
	return mapped, summary, nil
}
