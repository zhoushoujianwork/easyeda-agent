package app

import (
	"encoding/json"
	"fmt"
	"strings"
)

// filterSchListAttributes narrows a schematic.components.list response with
// pagePrimitives to the requested attribute records. A full page can carry
// thousands of attributes (hidden part fields included), which agents could
// not read whole; this returns exactly the records attribute-move needs as
// expected, plus the ids that were not found. Other result fields are dropped.
func filterSchListAttributes(raw []byte, ids, parents []string) ([]byte, error) {
	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("decode sch list response: %w", err)
	}
	result, _ := env["result"].(map[string]any)
	page, _ := result["pagePrimitives"].(map[string]any)
	all, ok := page["attributes"].([]any)
	if !ok {
		return nil, fmt.Errorf("sch list response has no pagePrimitives.attributes; the connector may predate --include-page-primitives")
	}
	want, parentSet := map[string]bool{}, map[string]bool{}
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			want[id] = false
		}
	}
	for _, id := range parents {
		if id = strings.TrimSpace(id); id != "" {
			parentSet[id] = false
		}
	}
	matched := []any{}
	for _, item := range all {
		rec, _ := item.(map[string]any)
		id, _ := rec["primitiveId"].(string)
		parent, _ := rec["ParentPrimitiveId"].(string)
		_, byID := want[id]
		_, byParent := parentSet[parent]
		if byID {
			want[id] = true
		}
		if byParent {
			parentSet[parent] = true
		}
		if byID || byParent {
			matched = append(matched, rec)
		}
	}
	var missing []string
	for _, list := range []struct {
		order []string
		seen  map[string]bool
		tag   string
	}{{ids, want, "attribute"}, {parents, parentSet, "parent"}} {
		for _, id := range list.order {
			id = strings.TrimSpace(id)
			if found, asked := list.seen[id]; asked && !found {
				missing = append(missing, list.tag+":"+id)
				list.seen[id] = true // report once
			}
		}
	}
	filtered := map[string]any{"pagePrimitives": map[string]any{"attributes": matched}, "attributeCount": len(all), "matched": len(matched)}
	if len(missing) > 0 {
		filtered["missing"] = missing
	}
	for _, k := range []string{"documentUuid", "projectUuid", "page", "document"} {
		if v, ok := result[k]; ok {
			filtered[k] = v
		}
	}
	env["result"] = filtered
	out, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	out = append(out, '\n')
	if len(missing) > 0 {
		return out, fmt.Errorf("attribute records not found on the active page: %s", strings.Join(missing, ", "))
	}
	return out, nil
}
