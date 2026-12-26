package app

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// ── sch check: reconstructed per-item design check ──────────────────────────
//
// The EDA schematic DRC API (eda.sch_Drc.check) returns only an aggregate
// {count,type} — the per-item detail the UI panel shows is not exposed by any
// public API. schematic.check reconstructs the actionable findings from the
// primitives directly (connector side). Rule 1: floating pins via geometric
// connectivity CROSS-CHECKED against the JSON-authoritative netlist — a net in
// the netlist drops #15-class geometric false positives, while geometry that
// touches a pin the netlist puts on no net surfaces as a geom-net-mismatch
// (suspected missed report). This file renders that report and (with --strict)
// gates on it. Output is by designator + pin number — feed it straight into
// `sch no-connect`.
//
// Every finding carries a kebab-case rule Type (same convention as pcb check),
// so findings can be counted/gated per rule. Connector-produced types:
//
//	floating-pin        WARN  pin with no wire and no NC marker
//	geom-net-mismatch   WARN  wire touches pin but netlist puts it on no net
//	net-marker-mismatch WARN  netflag/port/label name ≠ the wire's net name
//	multi-net-wire      WARN  one wire primitive carrying multiple net names
//	wire-contact        ERROR foreign endpoint/T/collinear contact (same-primitive
//	                          bends excluded). Finding carries segments and at.
//	wire-crossing       WARN  two wires cross mid-segment; level is info when the
//	                          bare interior X is fully witnessed, error otherwise
//	wire-over-pin       WARN  a wire body runs through a pin it doesn't end on
//	zero-length-wire    WARN  degenerate zero-length segment
//	dangling-wire       WARN  wire end anchored to nothing (incl. orphan stubs)
//	polarity-convention-outlier WARN cap whose rail-side pin contradicts the
//	                          same-page majority (#183 phase 1; MLCC numbering is
//	                          arbitrary, so a consistency hint, not an assertion)
//
// checkSummary mirrors these with one per-type count field each.

type checkPinDetail struct {
	Number string  `json:"number"`
	Name   string  `json:"name,omitempty"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
}

// checkPoint is a finding's anchor coordinate. Named (not an anonymous struct) so
// the Go-side geometric rules can construct it, while the JSON shape stays exactly
// what the connector emits for `at`.
type checkPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// checkOverlapSide describes the OTHER primitive in a pairwise geometric finding
// (marker-overlap), so a caller has both primitive IDs + types to act on. See #148.
type checkOverlapSide struct {
	PrimitiveId   string      `json:"primitiveId"`
	ComponentType string      `json:"componentType,omitempty"`
	Designator    string      `json:"designator,omitempty"`
	Net           string      `json:"net,omitempty"`
	BBox          *layoutBBox `json:"bbox,omitempty"`
}

type checkFinding struct {
	Type              string           `json:"type"`
	Level             string           `json:"level"`
	Designator        string           `json:"designator,omitempty"`
	PrimitiveId       string           `json:"primitiveId,omitempty"`
	WirePrimitiveId   string           `json:"wirePrimitiveId,omitempty"`
	MarkerPrimitiveId string           `json:"markerPrimitiveId,omitempty"`
	WireNet           string           `json:"wireNet,omitempty"`
	MarkerNet         string           `json:"markerNet,omitempty"`
	Nets              []string         `json:"nets,omitempty"`
	Pins              []string         `json:"pins,omitempty"`
	PinDetails        []checkPinDetail `json:"pinDetails,omitempty"`
	// Count 是规则专属槽:floating-pin=悬空脚数 / multi-net-wire=异名数 /
	// polarity-convention-outlier=同页多数派票数(majorityCount)。
	Count    int               `json:"count,omitempty"`
	Message  string            `json:"message,omitempty"`
	At       *checkPoint       `json:"at,omitempty"`
	Segments []checkSegmentRef `json:"segments,omitempty"`
	// Geometric marker rules (issues #146/#147/#148), computed Go-side from the
	// components.list bboxes/anchors — the electrical check never sees them.
	ComponentType    string            `json:"componentType,omitempty"`    // primary primitive's type
	PrimitiveIds     []string          `json:"primitiveIds,omitempty"`     // duplicate-net-marker: ALL coincident ids; marker-overlap: [a,b]
	SuggestKeepId    string            `json:"suggestKeepId,omitempty"`    // duplicate-net-marker: id to keep
	SuggestDeleteIds []string          `json:"suggestDeleteIds,omitempty"` // duplicate-net-marker: ids to prim-delete
	BBox             *layoutBBox       `json:"bbox,omitempty"`             // primary primitive bbox (titleblock/marker overlap)
	Keepout          *layoutBBox       `json:"keepout,omitempty"`          // titleblock-overlap: the keep-out rect
	Other            *checkOverlapSide `json:"other,omitempty"`            // marker-overlap: the B side
	OverlapX         float64           `json:"overlapX,omitempty"`         // overlap extent (marker/titleblock)
	OverlapY         float64           `json:"overlapY,omitempty"`
}

type checkSegmentRef struct {
	PrimitiveId  string `json:"primitiveId"`
	SegmentIndex int    `json:"segmentIndex"`
	RawEncoding  string `json:"rawEncoding,omitempty"`
}

type checkSummary struct {
	FloatingPins           int `json:"floatingPins"`
	ComponentsWithFloating int `json:"componentsWithFloating"`
	GeomNetMismatches      int `json:"geomNetMismatches"`
	NetMarkerMismatches    int `json:"netMarkerMismatches"`
	MultiNetWires          int `json:"multiNetWires"`
	WireContacts           int `json:"wireContacts"`
	WireCrossings          int `json:"wireCrossings"`
	WireOverPins           int `json:"wireOverPins"`
	ZeroLengthWires        int `json:"zeroLengthWires"`
	DanglingWires          int `json:"danglingWires"`
	// Go-side geometric marker rules (issues #146/#147/#148).
	DuplicateNetMarkers int `json:"duplicateNetMarkers"`
	TitleblockOverlaps  int `json:"titleblockOverlaps"`
	// Any part/marker/wire leaving the sheet's usable area (sheet-boundary ruler).
	OutOfSheet     int `json:"outOfSheet"`
	MarkerOverlaps int `json:"markerOverlaps"`
	// Layout-organization rule (铁律 #15): a multi-module page with zero functional
	// zone frames. Mechanical backstop so "分区分区" is enforced by
	// the check, not by remembering the rule (which is unreliable — it was skipped
	// twice in one session before this existed).
	MissingPartitions int `json:"missingPartitions"`
	// Same-tree redundant markers (anchors differ so duplicate-net-marker misses).
	RedundantNetMarkers int `json:"redundantNetMarkers"`
	// Readability rule: netports standing vertical (rotation 90/270) render their
	// net name sideways — the "标签折起来" fail on dense pin columns.
	FoldedNetLabels int `json:"foldedNetLabels"`
	// Orientation rule: a netflag whose stored rotation contradicts its stub
	// direction per the orientation truth table (reversed/upside-down flag).
	ReversedNetFlags int `json:"reversedNetFlags"`
	// Polarity-convention outliers (#183 phase 1): caps whose rail-side pin
	// number contradicts the same-page supermajority — the mechanically
	// detectable core of a reversed tantalum that once sailed through this gate.
	PolarityConventionOutliers int `json:"polarityConventionOutliers"`
	// CompactLayoutPending: the page still owes the close-out compaction
	// (zone-arrange --apply) and has no written waiver.
	CompactLayoutPending int `json:"compactLayoutPending"`
	Total                int `json:"total"`
}

type checkReport struct {
	Passed   bool           `json:"passed"`
	Summary  checkSummary   `json:"summary"`
	Findings []checkFinding `json:"findings"`
	// NextSteps is the workflow step that follows a check with no blocking
	// finding on one page: the schematic close-out compaction. It is a step,
	// not a finding — it never counts toward Total, Passed or --strict.
	NextSteps []string `json:"nextSteps,omitempty"`
}

// schCompactNextSteps is the close-out a drawn page owes once `sch check` has
// no blocking finding: one compaction pass with the same planner the EdaDesk
// 布局方案 button uses (--auto-group --decouple-wires, so a page the agent drew
// without registered zones still plans), applied only from the reviewed plan,
// then save → reload → readback. Agents that never read the Skill's stage
// table still see it here; it says when to skip so a re-check does not loop.
var schCompactNextSteps = []string{
	"原理图收尾第一步：紧凑布局。先于画分区框、填图签；missing-partition / missing-titleblock 等交付项不阻塞它，落地后再补。本页还没落地过紧凑布局，或之后又改过器件/连线，就做：",
	"easyeda sch zone-arrange --auto-group --decouple-wires --out zone-plan.json   # 只规划不写，看 verdict 与 applyRefusal",
	"easyeda sch zone-arrange --auto-group --decouple-wires --apply --plan zone-plan.json   # verdict=pass 且无 applyRefusal 就紧接着落地，自带 save",
	"doc reload → sch check / sch connectivity 回读对账，再 `sch zone-draw --mode partition` 画框、`sch titleblock` 填图签",
	"只规划不算做过；区内直连会保留为导线，不是豁免理由。方案落不了地时用 `sch compact-waive --reason \"<理由>\"` 书面豁免（能落地会被拒绝，除非用户明确要求保留现布局 --by-user），并在总结里写出豁免和理由。落地或豁免后 sch check 不再报，增删器件后重新需要",
}

// runSchCheck runs the reconstructed design check, renders it, and (only with
// strict) returns a non-zero exit when there are findings. By default it is
// informational — floating IO pins are normal on an MCU board until NC-marked.
func runSchCheck(cfg *appConfig, window string, allPages, strict, asJSON bool, overlapEps float64, stdout, stderr io.Writer) error {
	payload := map[string]any{}
	if allPages {
		payload["allPages"] = true
	}
	res, err := requestAction(cfg, "schematic.check", window, payload)
	if err != nil {
		return err
	}

	rep, perr := parseCheckReport(res.Result)
	if perr != nil {
		if b, mErr := json.MarshalIndent(res.Result, "", "  "); mErr == nil {
			_, _ = stdout.Write(b)
			fmt.Fprintln(stdout)
		}
		return perr
	}

	// Go-side geometric marker rules (issues #146/#147/#148): the connector's
	// electrical schematic.check can't see coincident net markers, a netport that
	// landed on the A4 title block, or a marker body overlapping a part/marker —
	// those are pure bbox/anchor geometry. Compute them here from the SAME
	// components.list `sch layout-lint` uses, and fold the findings into the report
	// so `sch check` is the single delivery gate. Best-effort: a components.list
	// failure leaves the electrical findings intact.
	mergeMarkerGeomFindings(cfg, window, allPages, overlapEps, &rep, stderr)
	if !allPages {
		rec, parts, known := schCompactState(cfg, window)
		applyCompactFinding(&rep, rec, parts, known)
	}

	if asJSON {
		// Wrap the reconstructed report in the same {id,type,version,ok,result}
		// envelope the transparent commands (sch list/read/place) stream, so a
		// uniform-envelope parser reading result.findings works here too (#66).
		if err := encodeResultEnvelope(res, rep, stdout); err != nil {
			return err
		}
	} else {
		renderCheckReport(rep, stdout)
	}

	// --strict blocks only on blocking-level findings (fatal/error/warn); info
	// findings — e.g. titleblock-overlap against an ESTIMATED (non-A4) keep-out,
	// issue #172 — are advisory and never gate.
	if strict {
		if n := blockingCheckFindings(rep, true); n > 0 {
			return fmt.Errorf("sch check: %d blocking finding(s) (--strict; info 级不计入)", n)
		}
	}
	// 收尾紧凑布局没落地也没书面豁免:原理图不算完成。不带 --strict 也以非 0
	// 退出 —— 只在文字里提示时,agent 把它当成普通警告跳过(DEV 复测 5 次实录)。
	if err := schCompactPendingError(rep); err != nil {
		return err
	}
	return nil
}

// schCompactPendingError is the exit error for a page that still owes the
// close-out compaction, or nil.
func schCompactPendingError(rep checkReport) error {
	if rep.Summary.CompactLayoutPending == 0 {
		return nil
	}
	return fmt.Errorf("sch check: 原理图未完成 —— 还欠收尾紧凑布局(compact-layout-pending);按上面“下一步”规划并 --apply 落地,方案落不了地时用 `sch compact-waive --plan <方案> --reason …` 书面豁免")
}

func renderCheckNextSteps(rep checkReport, w io.Writer) {
	for i, step := range rep.NextSteps {
		if i == 0 {
			fmt.Fprintln(w, "下一步 → "+step)
			continue
		}
		fmt.Fprintln(w, "  "+step)
	}
}

func parseCheckReport(result map[string]any) (checkReport, error) {
	var rep checkReport
	if result == nil {
		return rep, fmt.Errorf("empty check result")
	}
	b, err := json.Marshal(result)
	if err != nil {
		return rep, err
	}
	if err := json.Unmarshal(b, &rep); err != nil {
		return rep, fmt.Errorf("unexpected check result shape: %w", err)
	}
	return rep, nil
}

// checkLevelBlocks is the ONE severity ruler for whether a check finding blocks
// (issue #172): fatal/error always block; warn (and any unknown level — fail
// closed) blocks only under strict; info NEVER blocks — it exists precisely for
// hits against estimated geometry (e.g. a fallback-ratio titleblock keep-out)
// that need human confirmation, and promoting it would re-create the false-
// positive gate the level was introduced to prevent. Both `sch check --strict`
// and the gate's check stage must call this, not re-derive it.
func checkLevelBlocks(level string, strict bool) bool {
	switch strings.ToLower(level) {
	case "fatal", "error":
		return true
	case "info":
		return false
	default:
		return strict
	}
}

// blockingCheckFindings counts the findings that block at the given strictness.
func blockingCheckFindings(rep checkReport, strict bool) int {
	n := 0
	for _, f := range rep.Findings {
		if checkLevelBlocks(f.Level, strict) {
			n++
		}
	}
	return n
}

func checkLevelTag(level string) string {
	switch strings.ToLower(level) {
	case "fatal":
		return "FATAL"
	case "error":
		return "ERROR"
	case "warn":
		return "WARN"
	case "info":
		return "INFO"
	default:
		return "?????"
	}
}

func renderCheckReport(rep checkReport, w io.Writer) {
	defer renderCheckNextSteps(rep, w)
	s := rep.Summary
	if s.CompactLayoutPending > 0 {
		fmt.Fprintln(w, "✗ 未通过:原理图未完成 —— 还欠收尾紧凑布局(compact-layout-pending),落地或书面豁免前不能当作完成")
	}
	fmt.Fprintf(w, "sch check: %d finding(s) — %d floating pin(s)/%d comp, %d geom-net mismatch(es), %d net-marker mismatch(es), %d multi-net wire(s), %d wire-contact(s), %d wire-crossing(s), %d wire-over-pin(s), %d zero-length wire(s), %d dangling wire(s), %d duplicate-net-marker(s), %d titleblock-overlap(s), %d out-of-sheet, %d marker-overlap(s), %d missing-deliverable(partition/titleblock), %d folded-net-label(s), %d redundant-net-marker(s), %d reversed-net-flag(s), %d polarity-convention outlier(s), %d compact-layout-pending\n",
		s.Total, s.FloatingPins, s.ComponentsWithFloating, s.GeomNetMismatches, s.NetMarkerMismatches, s.MultiNetWires, s.WireContacts, s.WireCrossings, s.WireOverPins, s.ZeroLengthWires, s.DanglingWires, s.DuplicateNetMarkers, s.TitleblockOverlaps, s.OutOfSheet, s.MarkerOverlaps, s.MissingPartitions, s.FoldedNetLabels, s.RedundantNetMarkers, s.ReversedNetFlags, s.PolarityConventionOutliers, s.CompactLayoutPending)

	for _, f := range rep.Findings {
		tag := checkLevelTag(f.Level)
		msg := f.Message
		if msg == "" {
			msg = f.Type
		}
		// Rule-type column aligned with renderPcbCheckReport's %-17s style so sch
		// and pcb findings can be grepped/gated the same way by type name.
		line := fmt.Sprintf("  %-5s  %-17s  ", tag, f.Type)
		// Prefer the human designator; fall back to the primitiveId so a finding on
		// a component with an empty designator is still identifiable.
		switch {
		case f.Designator != "":
			line += f.Designator + "  "
		case f.PrimitiveId != "":
			line += f.PrimitiveId + "  "
		case f.WirePrimitiveId != "":
			line += f.WirePrimitiveId + "  "
		case f.MarkerPrimitiveId != "":
			line += f.MarkerPrimitiveId + "  "
		}
		line += msg
		if len(f.Pins) > 0 {
			line += "  [" + strings.Join(f.Pins, ",") + "]"
		}
		if f.WireNet != "" || f.MarkerNet != "" {
			line += fmt.Sprintf("  marker=%s wire=%s", f.MarkerNet, f.WireNet)
		}
		if len(f.Nets) > 0 {
			line += "  nets=[" + strings.Join(f.Nets, ",") + "]"
		}
		if f.At != nil {
			line += fmt.Sprintf("  @(%.2f,%.2f)", f.At.X, f.At.Y)
		}
		fmt.Fprintln(w, line)
		// Per-pin breakdown (floating-pin): pin number/name + coords so the report is
		// actionable without a second lookup.
		for _, pd := range f.PinDetails {
			label := pd.Number
			if pd.Name != "" {
				label += " (" + pd.Name + ")"
			}
			fmt.Fprintf(w, "          pin %s  @(%.2f,%.2f)\n", label, pd.X, pd.Y)
		}
	}

	if rep.Passed && s.CompactLayoutPending > 0 {
		fmt.Fprintln(w, "✗ 没有阻塞项,但还欠收尾紧凑布局 —— 原理图未完成,按下一步落地")
		return
	}
	if rep.Passed {
		if len(rep.Findings) == 0 {
			fmt.Fprintln(w, "✓ no findings")
		} else {
			fmt.Fprintf(w, "✓ no blocking findings (%d advisory finding(s))\n", len(rep.Findings))
		}
		return
	}
	if s.FloatingPins > 0 {
		// The per-pin breakdown printed above is the exact input `sch no-connect`
		// takes, so name it: a hint that stops at "mark intentional ones NC"
		// leaves the reader to discover the command that consumes its own output.
		fmt.Fprintln(w, "→ floating pins: wire them, or mark the intentional ones NC — the listed pins are exactly what `sch no-connect --designator <REF> --pin <n>[,<n>]` takes")
	}
	if s.GeomNetMismatches > 0 {
		// Geometry touches the pin but the authoritative netlist has no net for it —
		// recompile the netlist, or fix the wire so it electrically connects.
		fmt.Fprintln(w, "→ geom-net mismatch: wire touches pin but netlist has no net — recompile netlist, or fix the stub so it truly connects")
	}
	if s.WireContacts > 0 {
		fmt.Fprintln(w, "→ wire-contact: 导网导线的端点、T 接或共线重叠是真实电气接触 - 拉开或改走; 无接点交叉不在此列")
	}
	if s.WireCrossings > 0 || s.WireOverPins > 0 {
		fmt.Fprintln(w, "→ routing: reroute crossings in clear channels (L-bends); never run a wire through a pin")
	}
	if s.NetMarkerMismatches > 0 || s.MultiNetWires > 0 {
		fmt.Fprintln(w, "→ net names: fix mismatched flags/ports/labels before treating schematic DRC as clean")
	}
	if s.ZeroLengthWires > 0 || s.DanglingWires > 0 {
		fmt.Fprintln(w, "→ stray wires: delete the zero-length/dangling segments (sch prim-delete --ids <wirePrimitiveId>)")
	}
	if s.DuplicateNetMarkers > 0 {
		fmt.Fprintln(w, "→ duplicate markers: a partial autoconnect stacked coincident flags/ports — sch prim-delete the suggested IDs (keep one)")
	}
	if s.TitleblockOverlaps > 0 {
		fmt.Fprintln(w, "→ title-block: a part/marker/wire intrudes the 图签 keep-out, or a visible text sits on a table line — move it out / into its cell (cell bboxes: sch sheet-geometry --exact)")
	}
	if s.MarkerOverlaps > 0 {
		// `sch destagger` exists for exactly this finding and is safe by default
		// (plans only; --apply re-runs this very check per move and rolls the
		// batch back on any electrical regression). Describing the manual fix
		// while withholding the command is the same dead end #227 reported.
		fmt.Fprintln(w, "→ marker overlap: net markers cover a part/each other — `sch destagger` plans the fix (add --apply to land it; it re-verifies and rolls back on any electrical regression), or re-run autoconnect with more offset")
	}
	// 交付三件套共用一个聚合计数槽,所以**提示行不能读那个槽** —— 读了就会在只有
	// missing-titleblock(图签写入当前禁用,必然长亮)的页上印出「→ missing-partition:
	// 没画功能分区框」,引着人反复去查明明画好的框。2026-08-17 已经把汇总行改成
	// missing-deliverable,这一行是同一处错漏下来的另一半(issue #181「恒报 2」)。
	// 逐条明细带真实类型,提示行按真实类型分别给。
	for _, line := range missingDeliverableHints(rep.Findings) {
		fmt.Fprintln(w, line)
	}

	if s.RedundantNetMarkers > 0 {
		fmt.Fprintln(w, "→ redundant-net-marker: 同一线树上同网标志重复(修补残留)— 按 suggestDeleteIds `sch prim-delete` 清冗余(保留一个)")
	}
	if s.FoldedNetLabels > 0 {
		fmt.Fprintln(w, "→ folded-net-label: netport 竖排、网名侧向难读 — `sch disconnect` 后重连(autoconnect 现已惩罚竖排,水平错列优先),或显式 --direction left|right")
	}
	if s.PolarityConventionOutliers > 0 {
		fmt.Fprintln(w, "→ polarity: verify the flagged caps' rail pin against the page majority (钽/电解 reverse = thermal-runaway/fire risk); MLCC numbering is arbitrary — ignore if non-polarized (#183)")
	}
}
