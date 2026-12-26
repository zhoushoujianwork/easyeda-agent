package app

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const schematicPageLimit = 25

var snapshotPattern = regexp.MustCompile("^[a-f0-9]{64}$")

func schematicTools() []pluginTool {
	schema := func(check bool) pluginObject {
		properties := pluginObject{
			"documentUuid": pluginObject{"type": "string", "minLength": 1, "maxLength": 120, "description": "project_context 返回的活动原理图页 UUID，不切换页面"},
			"snapshot":     pluginObject{"type": "string", "pattern": snapshotPattern.String(), "description": "续读或检查已读电路时传上次的 snapshot"},
			"offset":       pluginObject{"type": "integer", "minimum": 0, "maximum": 10000000},
			"limit":        pluginObject{"type": "integer", "minimum": 1, "maximum": schematicPageLimit},
		}
		if !check {
			properties["section"] = pluginObject{"type": "string", "enum": []string{"components", "nets", "floatingPins"}}
		}
		return pluginObject{"type": "object", "properties": properties, "required": []string{"documentUuid"}, "additionalProperties": false}
	}
	return []pluginTool{
		{"schematic_read", "只读当前原理图，默认每页最多 25 个器件及其引脚。只查连接时优先用 nets，不必遍历所有器件。可选 nets、floatingPins。续读传 nextOffset 作为 offset，并传 snapshot 和相同 section。网络未知不能推断悬空。", schema(false), []string{"document.current", "schematic.read"}},
		{"schematic_check", "检查当前原理图电气连接，返回摘要和分页 findings。续读用 nextOffset 和 nextSnapshot 分别作为 offset 和 snapshot。电气通过不代表图面收尾完成。按实际 findings 局部修正，保留已正确的布局和网络。无宿主 delivery 结果时另跑 sch check --json；仍需保存和原生 DRC。", schema(true), []string{"document.current", "schematic.read", "schematic.check"}},
	}
}

type schematicQuery struct {
	document, section, snapshot string
	offset, limit               int
}

func parseSchematicQuery(tool pluginTool, input string) (schematicQuery, error) {
	q := schematicQuery{section: "components", limit: schematicPageLimit}
	if tool.ID == "schematic_check" {
		q.section = "findings"
		q.limit = 10
	}
	var fields pluginObject
	if len(input) > 4096 || json.Unmarshal([]byte(input), &fields) != nil {
		return q, fmt.Errorf("expected JSON object")
	}
	for k, v := range fields {
		spec, ok := tool.Input["properties"].(pluginObject)[k].(pluginObject)
		if !ok {
			return q, fmt.Errorf("unexpected argument %s", k)
		}
		s, _ := v.(string)
		switch k {
		case "documentUuid":
			q.document = s
		case "section":
			if s != "components" && s != "nets" && s != "floatingPins" {
				return q, fmt.Errorf("invalid section")
			}
			q.section = s
		case "snapshot":
			if !snapshotPattern.MatchString(s) {
				return q, fmt.Errorf("invalid snapshot")
			}
			q.snapshot = s
		case "offset", "limit":
			n, ok := v.(float64)
			if !ok || n < float64(spec["minimum"].(int)) || n > float64(spec["maximum"].(int)) || n != float64(int(n)) {
				return q, fmt.Errorf("invalid %s", k)
			}
			if k == "limit" {
				q.limit = int(n)
			} else {
				q.offset = int(n)
			}
		}
	}
	if strings.TrimSpace(q.document) == "" || len([]rune(q.document)) > 120 {
		return q, fmt.Errorf("documentUuid required; read project_context first")
	}
	if q.offset > 0 && q.snapshot == "" {
		return q, fmt.Errorf("pagination requires snapshot")
	}
	return q, nil
}

// This digest binds pages of a semantic read. It is not a write authorization,
// a full source revision or evidence that a document was saved.
func schematicSnapshot(project, document string, r pluginObject) (string, error) {
	for _, k := range []string{"components", "nets", "floatingPins"} {
		if _, ok := r[k].([]any); !ok {
			return "", fmt.Errorf("missing schematic evidence: %s", k)
		}
	}
	data, err := json.Marshal([]any{project, document, r["components"], r["nets"], r["floatingPins"], r["netlistAvailable"]})
	if err != nil {
		return "", err
	}
	return sha256Hex(data), nil
}

// The editor can assign uniqueId shortly after save/reload. Only refresh an
// unbound first page, before returning any cursor. Never merge two snapshots.
func pendingPageIDs(q schematicQuery, r pluginObject) bool {
	if q.section != "components" || q.offset != 0 || q.snapshot != "" {
		return false
	}
	rows, _ := r["components"].([]any)
	if len(rows) <= q.limit {
		return false
	}
	for _, raw := range rows {
		row, _ := raw.(pluginObject)
		if row["componentType"] == "part" && row["uniqueId"] == "" {
			return true
		}
	}
	return false
}

func readSchematic(q schematicQuery, read pluginRead) (pluginObject, error) {
	page, err := read("document.current", pluginObject{})
	if err != nil {
		return nil, err
	}
	project, _ := page["parentProjectUuid"].(string)
	if project == "" || page["uuid"] != q.document || page["documentType"] != "schematic" {
		return nil, fmt.Errorf("active schematic page mismatch; refresh project_context")
	}
	fetch := func() (pluginObject, string, error) {
		r, e := read("schematic.read", pluginObject{"allPages": false, "includeCheck": false})
		if e != nil {
			return nil, "", e
		}
		hash, e := schematicSnapshot(project, q.document, r)
		return r, hash, e
	}
	r, snapshot, err := fetch()
	if err != nil {
		return nil, err
	}
	if pendingPageIDs(q, r) {
		time.Sleep(250 * time.Millisecond)
		r, snapshot, err = fetch()
		if err != nil {
			return nil, err
		}
	}
	if q.snapshot != "" && (q.section != "findings" || q.offset == 0) && snapshot != q.snapshot {
		return nil, fmt.Errorf("schematic snapshot changed; restart from offset 0")
	}
	out := pluginObject{"projectUuid": project, "documentUuid": q.document, "snapshot": snapshot, "status": "ok", "section": q.section, "offset": q.offset,
		"componentCount": len(r["components"].([]any)), "netlistAvailable": r["netlistAvailable"] == true}
	if r["netlistAvailable"] == true {
		out["netCount"] = len(r["nets"].([]any))
		out["floatingPinCount"] = len(r["floatingPins"].([]any))
	} else {
		out["status"] = "partial"
		out["networkStatus"] = "unknown"
		if q.section == "nets" || q.section == "floatingPins" {
			return out, nil
		}
	}
	cursor := snapshot
	rows, _ := r[q.section].([]any)
	if q.section == "findings" {
		check, e := read("schematic.check", pluginObject{"allPages": false})
		if e != nil {
			return nil, e
		}
		_, after, e := fetch()
		if e != nil {
			return nil, e
		}
		if after != snapshot {
			return nil, fmt.Errorf("schematic changed during check; discard findings")
		}
		passed, ok := check["passed"].(bool)
		findings, hasRows := check["findings"].([]any)
		summary, hasSummary := check["summary"].(pluginObject)
		if !ok || !hasRows || !hasSummary {
			return nil, fmt.Errorf("incomplete schematic check")
		}
		if r["netlistAvailable"] == true || !passed {
			out["passed"] = passed
		}
		data, e := json.Marshal([]any{snapshot, check})
		if e != nil {
			return nil, e
		}
		cursor = sha256Hex(data)
		if q.offset > 0 && q.snapshot != cursor {
			return nil, fmt.Errorf("check results changed; restart from offset 0")
		}
		out["scope"] = "electrical"
		out["summary"] = summary
		rows = findings
	}
	if q.offset > len(rows) {
		return nil, fmt.Errorf("offset exceeds result count")
	}
	end := min(len(rows), q.offset+q.limit)
	out["total"] = len(rows)
	// Leave room for the CLI envelope under Desk's 64 KiB output limit.
	for {
		out[q.section] = rows[q.offset:end]
		if end < len(rows) {
			out["nextOffset"] = end
			out["nextSnapshot"] = cursor
		}
		data, e := json.Marshal(out)
		if e != nil {
			return nil, e
		}
		if len(data) <= 60*1024 {
			return out, nil
		}
		if end <= q.offset+1 {
			return nil, fmt.Errorf("single result exceeds output budget; inspect with a focused CLI query")
		}
		end--
	}
}
