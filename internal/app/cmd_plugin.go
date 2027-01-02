package app

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/zhoushoujianwork/easyeda-agent/internal/protocol"
	"github.com/zhoushoujianwork/easyeda-agent/internal/version"
)

type pluginObject = map[string]any
type pluginTool struct {
	ID          string       `json:"id"`
	Description string       `json:"description"`
	Input       pluginObject `json:"inputSchema"`
	Actions     []string     `json:"actions"`
}
type pluginCatalog struct {
	Schema  int                              `json:"schemaVersion"`
	Version string                           `json:"cliVersion"`
	Tools   []pluginTool                     `json:"tools"`
	Access  map[string]protocol.ActionAccess `json:"access"`
	Digest  string                           `json:"digest,omitempty"`
}

const pluginBatch = 8
const pluginLimit = 5

func readCatalog() (pluginCatalog, error) {
	object := func(properties pluginObject, required ...string) pluginObject {
		s := pluginObject{"type": "object", "properties": properties, "additionalProperties": false}
		if len(required) > 0 {
			s["required"] = required
		}
		return s
	}
	batch := func(item pluginObject) pluginObject {
		return object(pluginObject{"items": pluginObject{"type": "array", "minItems": 1, "maxItems": pluginBatch, "items": item}}, "items")
	}
	str := pluginObject{"type": "string", "minLength": 1, "maxLength": 120}
	search := object(pluginObject{"key": str, "query": str, "limit": pluginObject{"type": "integer", "minimum": 1, "maximum": pluginLimit}}, "key", "query")
	resolve := object(pluginObject{"key": str, "uuid": str, "libraryUuid": str}, "key", "uuid", "libraryUuid")
	c := pluginCatalog{Schema: 1, Version: version.Version, Access: map[string]protocol.ActionAccess{}, Tools: []pluginTool{
		{"project_context", "只读获取当前工程和活动文档，不切页。", object(pluginObject{}), []string{"project.current", "document.current"}},
		{"component_search", "一次批量查找 1–8 个器件，每项用唯一 key 和 query，例如 mcu 与 ATmega328P-AU。默认每项 3 个候选，仅重试失败项。", batch(search), []string{"schematic.library.search"}},
		{"component_resolve", "批量核实候选，传搜索返回的 uuid、libraryUuid 和唯一 key。缺失的封装或引脚不能视为已验证。", batch(resolve), []string{"library.device.get"}},
	}}
	c.Tools = append(c.Tools, schematicTools()...)
	c.Tools = append(c.Tools, placementTools()...)
	c.Tools = append(c.Tools, pluginTool{"command_guide", "一次查 1–8 个 CLI 命令的真实参数或子命令，代替逐条 --help。批量摆件或改过孔尺寸查 pcb modify 或 pcb via-modify，读取对应 items[].batchPlan。新建板框前查 pcb outline-round、pcb outline-get、pcb origin，按返回的 guidance 核对机械顺序。只传命令路径，不加 easyeda、参数或文件。支持 pcb/sch/doc/project/health/apply/lib/actions/call。不执行命令。", object(pluginObject{"commands": pluginObject{"type": "array", "minItems": 1, "maxItems": pluginBatch, "items": pluginObject{"type": "string", "minLength": 1, "maxLength": 100}}}, "commands"), []string{}})
	c.Tools = append(c.Tools, silkTools()...)
	specs := map[string]protocol.ActionSpec{}
	for _, s := range protocol.AllActions() {
		specs[s.Name] = s
	}
	for _, tool := range c.Tools {
		for _, name := range tool.Actions {
			s := specs[name]
			a := s.Access
			if s.Mutates || s.NeedsConfirm || a.SchemaVersion != 1 || a.Effect != "read" || a.Confirmation != "none" || a.Verification != "none" || a.Batch != "allowed" || a.Adapter != "" {
				return c, fmt.Errorf("unsafe plugin dependency %s", name)
			}
			c.Access[name] = a
		}
	}
	data, err := json.Marshal(c)
	if err != nil {
		return c, err
	}
	c.Digest = fmt.Sprintf("%x", sha256.Sum256(data))
	return c, nil
}

func newPluginCmd(cfg *appConfig, out io.Writer) *cobra.Command {
	root := &cobra.Command{Use: "plugin", Short: "Read-only engineering tools"}
	root.AddCommand(&cobra.Command{Use: "catalog", Short: "Print offline tool schemas", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		c, err := readCatalog()
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(c)
	}})
	root.AddCommand(&cobra.Command{Use: "status", Short: "Summarize CLI, active Skill and read tools offline", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		c, err := readCatalog()
		if err != nil {
			return err
		}
		ids := make([]string, 0, len(c.Tools))
		for _, t := range c.Tools {
			ids = append(ids, t.ID)
		}
		skill := resolveActiveSkill()
		return json.NewEncoder(out).Encode(pluginObject{"schemaVersion": 1, "cliVersion": c.Version, "skill": skill, "catalog": c.Digest, "tools": ids, "readOnly": true})
	}})
	var window, input, digest string
	run := &cobra.Command{Use: "run TOOL", Short: "Execute a read tool against a pinned window", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		c, err := readCatalog()
		if err != nil {
			return err
		}
		if digest != c.Digest || strings.TrimSpace(window) == "" {
			return fmt.Errorf("current --catalog digest and --window required")
		}
		for _, tool := range c.Tools {
			if args[0] != tool.ID {
				continue
			}
			if tool.ID == "command_guide" {
				result, err := commandGuide(cmd.Root(), input)
				if err != nil {
					return err
				}
				result["tool"], result["catalog"], result["cliVersion"] = tool.ID, digest, c.Version
				return json.NewEncoder(out).Encode(result)
			}
			var bindingErr error
			var project, document string
			schematic := tool.ID == "schematic_read" || tool.ID == "schematic_check" || tool.ID == "schematic_plan" || tool.ID == "design_verify"
			expectedType := ""
			if schematic {
				expectedType = "schematic"
			} else if strings.HasPrefix(tool.ID, "pcb_silk_") {
				expectedType = "pcb"
			}
			result, err := runReadTool(tool, input, func(action string, p pluginObject) (pluginObject, error) {
				if bindingErr != nil {
					return nil, bindingErr
				}
				r, err := requestAction(cfg, action, window, p)
				if err != nil {
					return nil, err
				}
				if r.WindowID != "" && r.WindowID != window {
					bindingErr = fmt.Errorf("window changed")
					return nil, bindingErr
				}
				if cfg.project != "" && r.Context != nil && r.Context.ProjectUUID != "" && !strings.EqualFold(r.Context.ProjectUUID, cfg.project) {
					bindingErr = fmt.Errorf("project changed")
					return nil, bindingErr
				}
				if action == "project.current" && cfg.project != "" && !strings.EqualFold(resultString(r, "uuid"), cfg.project) {
					bindingErr = fmt.Errorf("project changed")
					return nil, bindingErr
				}
				if expectedType != "" {
					if action == "document.current" {
						project = resultString(r, "parentProjectUuid")
						document = resultString(r, "uuid")
					}
					if r.WindowID != window || r.Context == nil || r.Context.DocumentType != expectedType || r.Context.ProjectUUID != project || r.Context.DocumentUUID != document {
						return nil, fmt.Errorf("%s response context missing or changed; refresh project_context", expectedType)
					}
				}
				return r.Result, nil
			})
			if err != nil {
				return err
			}
			if bindingErr != nil {
				return bindingErr
			}
			result["tool"] = tool.ID
			result["catalog"] = digest
			result["cliVersion"] = c.Version
			return json.NewEncoder(out).Encode(result)
		}
		return fmt.Errorf("unknown read tool")
	}}
	run.Flags().StringVar(&window, "window", "", "bound EasyEDA window ID")
	run.Flags().StringVar(&digest, "catalog", "", "digest from plugin catalog")
	run.Flags().StringVar(&input, "input", "{}", "JSON tool arguments")
	root.AddCommand(run)
	return root
}

// Validate the complete batch before the first connector call.
func pluginItems(tool pluginTool, input string) ([]pluginObject, error) {
	var body pluginObject
	if len(input) > 16384 || json.Unmarshal([]byte(input), &body) != nil || body == nil {
		return nil, fmt.Errorf("expected JSON object")
	}
	if tool.ID == "project_context" {
		if len(body) != 0 {
			return nil, fmt.Errorf("context takes no arguments")
		}
		return nil, nil
	}
	rows, ok := body["items"].([]any)
	if !ok || len(body) != 1 || len(rows) < 1 || len(rows) > pluginBatch {
		return nil, fmt.Errorf("expected 1-%d items", pluginBatch)
	}
	schema := tool.Input["properties"].(pluginObject)["items"].(pluginObject)["items"].(pluginObject)
	seen := map[string]bool{}
	var items []pluginObject
	for i, row := range rows {
		item, _ := row.(pluginObject)
		for _, field := range schema["required"].([]string) {
			if item[field] == nil {
				return nil, fmt.Errorf("item %d missing %s", i, field)
			}
		}
		for field, v := range item {
			if _, ok := schema["properties"].(pluginObject)[field]; !ok {
				return nil, fmt.Errorf("unexpected item field %s", field)
			}
			if field == "limit" {
				n, _ := v.(float64)
				if n < 1 || n > pluginLimit || float64(int(n)) != n {
					return nil, fmt.Errorf("invalid limit")
				}
				continue
			}
			s, _ := v.(string)
			if strings.TrimSpace(s) == "" || utf8.RuneCountInString(s) > 120 {
				return nil, fmt.Errorf("invalid %s", field)
			}
		}
		k := item["key"].(string)
		if seen[k] {
			return nil, fmt.Errorf("duplicate key %s", k)
		}
		seen[k] = true
		items = append(items, item)
	}
	return items, nil
}

type pluginRead func(string, pluginObject) (pluginObject, error)

func runReadTool(tool pluginTool, input string, read pluginRead) (pluginObject, error) {
	if strings.HasPrefix(tool.ID, "pcb_silk_") {
		return readSilk(tool, input, read)
	}
	if tool.ID == "schematic_plan" || tool.ID == "design_verify" {
		return placementRead(tool, input, read)
	}
	if tool.ID == "schematic_read" || tool.ID == "schematic_check" {
		q, err := parseSchematicQuery(tool, input)
		if err != nil {
			return nil, err
		}
		return readSchematic(q, read)
	}
	items, err := pluginItems(tool, input)
	if err != nil {
		return nil, err
	}
	result := pluginObject{"status": "ok"}
	if tool.ID == "project_context" {
		p, err := read(tool.Actions[0], pluginObject{})
		if err != nil {
			return nil, err
		}
		id, _ := p["uuid"].(string)
		if id == "" {
			return nil, fmt.Errorf("missing project uuid")
		}
		result["project"] = p
		d, err := read(tool.Actions[1], pluginObject{})
		if err != nil || d["parentProjectUuid"] != id || d["uuid"] == nil {
			result["status"] = "partial"
			result["documentStatus"] = "unknown"
		} else {
			result["document"] = d
		}
		return result, nil
	}
	// The connector processes requests in order. Do not saturate its queue.
	rows := make([]pluginObject, 0, len(items))
	for _, item := range items {
		row := readComponent(tool, item, read)
		data, err := json.Marshal(row)
		if err != nil || len(data) > 7500 {
			row = pluginObject{"status": "too_large", "hint": "reduce limit or inspect this asset separately"}
		}
		row["key"] = item["key"]
		if row["status"] != "ok" {
			result["status"] = "partial"
		}
		rows = append(rows, row)
	}
	result["items"] = rows
	return result, nil
}

func readComponent(tool pluginTool, item pluginObject, read pluginRead) pluginObject {
	action := tool.Actions[0]
	if tool.ID == "component_search" {
		limit := 3
		if n, ok := item["limit"].(float64); ok {
			limit = int(n)
		}
		r, err := read(action, pluginObject{"query": item["query"], "limit": limit + 1})
		if err != nil {
			return pluginObject{"status": "error", "error": err.Error()}
		}
		candidates, ok := r["components"].([]any)
		if !ok {
			return pluginObject{"status": "unknown"}
		}
		if len(candidates) == 0 {
			return pluginObject{"status": "empty", "candidates": candidates}
		}
		return pluginObject{"status": "ok", "candidates": candidates[:min(limit, len(candidates))], "truncated": len(candidates) > limit}
	}
	r, err := read(action, pluginObject{"uuid": item["uuid"], "libraryUuid": item["libraryUuid"]})
	if err != nil {
		return pluginObject{"status": "error", "error": err.Error()}
	}
	d, _ := r["device"].(pluginObject)
	if d["uuid"] != item["uuid"] || d["libraryUuid"] != item["libraryUuid"] {
		return pluginObject{"status": "identity_mismatch"}
	}
	row := pluginObject{"status": "ok", "pinStatus": "unknown", "footprintStatus": "unknown"}
	for _, k := range []string{"uuid", "libraryUuid", "name", "symbolUuid", "footprintUuid", "footprintName", "supplierId", "manufacturerId"} {
		if d[k] != nil {
			row[k] = d[k]
		}
	}
	if id, _ := d["footprintUuid"].(string); id != "" {
		row["footprintStatus"] = "reported"
	}
	if pins, ok := d["pins"].([]any); ok && len(pins) > 0 {
		row["pins"] = pins
		row["pinStatus"] = "reported"
	}
	return row
}
