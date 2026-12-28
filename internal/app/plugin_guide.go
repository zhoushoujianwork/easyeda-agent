package app

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Keep board setup advice local to the relevant skill indexes and command lookups.
// This is guidance, never a write approval or a reason to reshape an existing board.
const boardSetupGuide = "新板导入后先回读焊盘网络、层叠和规则，再为电源网着色（pcb config net-color --role power）。" +
	"顺序：板框与圆角 → 按需安装孔 → 显示原点 → 器件布局 → 布线与铺铜。" +
	"先 pcb outline-get。未指定外形的新矩形板优先用 pcb outline-round --rect x0,y0,x1,y1 --radius R --dry-run（mil），" +
	"按板边接口、孔和排针净距选 R，核对后按授权去掉 --dry-run 写入。保留指定直角、异形和已有板框，不为圆角覆盖缺口或已布铜板框。" +
	"用 pcb outline-get 核对中心线尺寸、原生圆弧（sourceArcs/nativeArcs）、线宽和锁定状态，不能用含描边的 bbox 推断尺寸。" +
	"孔位确定后用 pcb origin set --x X --y Y 设显示原点（默认板框左下角），pcb origin get 回读。改框后复核孔、接口和原点。"

const layoutReview = "同一快照中多颗器件位置已确定时，先查 command_guide 的 pcb modify，按 batchPlan 分批预检，避免逐颗调用。布线前按实测焊盘核对各电源脚到对应去耦电容的距离和回流路径，先修 decap-too-far。按插头外形与插拔方向复核 connector-plug-clearance，标出估算尺寸。"
const routingReview = "多颗过孔需要调整尺寸时，先查 command_guide 的 pcb via-modify，按 batchPlan 分批预检。按电流和规则区分电源干线、分支和信号线。pcb check 复查 width-under-spec、track-over-pad、parallel-coupling，优先修电源窄颈、穿过焊盘和无关网络长距离平行。保留有意耦合的差分对。改后保存重载，再核对 DRC、未连通和警告增减。"

func needsBoardSetup(parts []string) bool {
	if len(parts) == 0 || parts[0] != "pcb" {
		return false
	}
	if len(parts) == 1 {
		return true
	}
	switch parts[1] {
	case "import-changes", "outline", "outline-get", "outline-set", "outline-round", "outline-fit", "origin":
		return true
	}
	return false
}

// Only walk registered commands. Never parse flags, run hooks or execute commands.
// Return examples only for exact command lookups. No project data or authority
// is acquired here. Keep component moves on the CLI path for group integrity.
func pcbBatchGuide(command string) pluginObject {
	var step playbookStep
	switch command {
	case "pcb modify":
		step = playbookStep{ID: "move-1", Run: "pcb modify", Flags: map[string]any{"id": "<componentId>", "patch": `{"x":100,"y":200,"rotation":90}`}}
	case "pcb via-modify":
		step = playbookStep{ID: "via-1", Action: "pcb.via.modify", Payload: map[string]any{"primitiveId": "<viaId>", "diameter": 20}}
	default:
		return nil
	}
	return pluginObject{
		"example": playbook{Version: 1, RequireFullExecution: true, Meta: playbookMeta{Name: "pcb-batch", Project: "<projectUuid>", Doc: "<pcbUuid>"}, Steps: []playbookStep{step}},
		"usage":   "示例数值不可照搬。只合并同一最新板版本上已确定、互不依赖的同类操作。替换工程和 PCB UUID、图元 ID 和参数（mil，器件锚点，patch 为 JSON 字符串）。每项唯一步骤 ID，排除锁定项与未改项，不拆组。过孔核对孔径、环宽和间距。通过 files 提供 batch.json，先 apply batch.json --dry-run --json，仅校验队列。经宿主核对版本和审批后执行同一文件 apply batch.json --json。串行执行，失败可能部分生效，停下回读后重新规划，不重放。保存重载逐项核对，再查 DRC 和 pcb check。",
	}
}

func commandGuide(root *cobra.Command, input string) (pluginObject, error) {
	var body map[string][]string
	if len(input) > 4096 || json.Unmarshal([]byte(input), &body) != nil || len(body) != 1 || len(body["commands"]) < 1 || len(body["commands"]) > pluginBatch {
		return nil, fmt.Errorf("expected commands: 1-8 command paths without flags")
	}
	items := []pluginObject{}
	status := "ok"
	boardSetup, layout, routing := false, false, false
	for _, path := range body["commands"] {
		parts := strings.Fields(path)
		if len(parts) == 0 || len(parts) > 5 || len(path) > 100 {
			return nil, fmt.Errorf("invalid command path")
		}
		boardSetup = boardSetup || needsBoardSetup(parts)
		if len(parts) > 1 && parts[0] == "pcb" {
			switch parts[1] {
			case "layout-lint", "layout-score", "move", "import-changes":
				layout = true
			case "track", "route", "pour-fit", "drc":
				routing = true
			case "check":
				layout, routing = true, true
			}
		}
		c := root
		matched := true
		for i, part := range parts {
			if i == 0 {
				switch part {
				case "pcb", "sch", "doc", "project", "health", "apply", "lib", "actions", "call":
				default:
					return nil, fmt.Errorf("unsupported command group %q", part)
				}
			}
			var next *cobra.Command
			for _, sub := range c.Commands() {
				if !sub.Hidden && sub.Name() == part {
					next = sub
					break
				}
			}
			if next == nil {
				matched = false
				status = "partial"
				break
			}
			c = next
		}
		row := pluginObject{"query": path, "matched": matched, "usage": c.UseLine(), "summary": c.Short}
		var children []string
		for _, sub := range c.Commands() {
			if !sub.Hidden && sub.IsAvailableCommand() {
				children = append(children, sub.Name())
			}
		}
		if len(children) > 0 {
			row["subcommands"] = children
		}
		flags := map[string]string{}
		c.LocalFlags().VisitAll(func(f *pflag.Flag) {
			if !f.Hidden && f.Name != "help" && f.Name != "window" && f.Name != "project" {
				flags["--"+f.Name] = f.Value.Type() + " " + f.Usage
			}
		})
		row["flags"] = flags
		if matched {
			if batch := pcbBatchGuide(strings.Join(parts, " ")); batch != nil {
				row["batchPlan"] = batch
			}
		}
		items = append(items, row)
	}
	result := pluginObject{"status": status, "items": items}
	if boardSetup {
		result["guidance"] = boardSetupGuide
	}
	// 独立字段，不改变已签发板框指导的内容与回执。
	if layout {
		result["layoutReview"] = layoutReview
	}
	if routing {
		result["routingReview"] = routingReview
	}
	if b, err := json.Marshal(result); err != nil || len(b) > 60000 {
		return nil, fmt.Errorf("guide too large, request fewer commands")
	}
	return result, nil
}
