package app

// sch_compact_status.go — whether the active schematic page still owes the
// close-out compaction (`sch zone-arrange --apply`).
//
// Live runs (DEV, 2026-12-16) showed a hint that lives only in `sch check` is
// not enough: one agent planned but never applied, the next never ran
// `sch check` at all and trusted the lighter check inside `sch read`. Every run
// did save and read the page, so the hint rides on those too — but only while
// the page really owes it: zone-arrange --apply records the parts it covered,
// and a page whose current parts match that record is done.

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/zhoushoujianwork/easyeda-agent/internal/workflow"
)

// schPartSet is the sorted, upper-cased designator list of the real parts.
func schPartSet(comps []layoutComp) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range comps {
		if c.ComponentType != "part" && c.ComponentType != "" {
			continue
		}
		d := strings.ToUpper(strings.TrimSpace(label(c)))
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// schCompactCovers reports whether a record (landed or waived) still matches
// the page's current parts.
func schCompactCovers(rec *workflow.SchCompacted, parts []string) bool {
	if rec == nil || len(rec.Parts) != len(parts) {
		return false
	}
	for i := range parts {
		if rec.Parts[i] != parts[i] {
			return false
		}
	}
	return true
}

// schCompactOwed decides from a record and the page's current parts. A page
// with fewer than two parts has nothing to compact; a matching landed or
// waived record settles it.
func schCompactOwed(rec *workflow.SchCompacted, parts []string) bool {
	if len(parts) < 2 {
		return false
	}
	if rec == nil || len(rec.Parts) != len(parts) {
		return true
	}
	for i := range parts {
		if rec.Parts[i] != parts[i] {
			return true
		}
	}
	return false
}

// readSchPageParts reads the active schematic page's identity and parts.
func readSchPageParts(cfg *appConfig, window string) (project, docUUID string, parts []string, err error) {
	if project, err = resolveStageProject(cfg, window); err != nil {
		return
	}
	if docUUID, err = currentSchematicDocumentUUID(cfg, window); err != nil {
		return
	}
	res, err := requestAction(cfg, "schematic.components.list", window, map[string]any{"includeBBox": false, "includePins": false})
	if err != nil {
		return
	}
	comps, err := parseLayoutComps(res.Result)
	if err != nil {
		return
	}
	return project, docUUID, schPartSet(comps), nil
}

// schCompactState reads the active page's record and parts; known=false when
// it could not be told (not a schematic, read failed).
func schCompactState(cfg *appConfig, window string) (rec *workflow.SchCompacted, parts []string, known bool) {
	project, docUUID, parts, err := readSchPageParts(cfg, window)
	if err != nil {
		return nil, nil, false
	}
	st, err := loadPcbStageState(project)
	if err != nil {
		return nil, nil, false
	}
	return st.SchCompactedByPage[docUUID], parts, true
}

// applyCompactFinding folds the close-out compaction into a single-page check.
// Three live DEV runs (2026-12-16) showed agents fix every finding that turns
// `passed` false and skip a next-step hint that does not, so an owed page is a
// warn finding (passed:false, --strict blocks). A written waiver turns it into
// an info line that never blocks. Unknown status keeps only the hint: a page
// we could not read is not failed on a guess.
func applyCompactFinding(rep *checkReport, rec *workflow.SchCompacted, parts []string, known bool) {
	if !known {
		if blockingCheckFindings(*rep, false) == 0 {
			rep.NextSteps = schCompactNextSteps
		}
		return
	}
	if len(parts) >= 2 && rec != nil && rec.Waived && schCompactCovers(rec, parts) {
		rep.Findings = append(rep.Findings, checkFinding{Type: "compact-layout-waived", Level: "info",
			Message: "本页按书面理由不做紧凑布局:" + rec.Reason + "(增删器件后失效)"})
		rep.Summary.Total = len(rep.Findings)
		return
	}
	if !schCompactOwed(rec, parts) {
		return
	}
	rep.Findings = append(rep.Findings, checkFinding{Type: "compact-layout-pending", Level: "warn",
		Message: "本页还没落地紧凑布局(原理图收尾必做,先于画分区框、填图签):" +
			"`sch zone-arrange --auto-group --decouple-wires --out zone-plan.json`,pass 后同参数 `--apply --plan zone-plan.json`。" +
			"只规划不算;方案非 pass、被拒或有意保留现布局时,用 `sch compact-waive --reason \"<理由>\"` 书面豁免"})
	rep.Summary.CompactLayoutPending++
	rep.Summary.Total = len(rep.Findings)
	rep.Passed = false
	rep.NextSteps = schCompactNextSteps
}

// schCompactPending reports whether the active page owes the compaction.
// known=false means it could not be told (not a schematic, read failed).
func schCompactPending(cfg *appConfig, window string) (pending, known bool) {
	project, docUUID, parts, err := readSchPageParts(cfg, window)
	if err != nil {
		return false, false
	}
	st, err := loadPcbStageState(project)
	if err != nil {
		return false, false
	}
	return schCompactOwed(st.SchCompactedByPage[docUUID], parts), true
}

// recordSchCompacted stores that the compaction landed on the active page.
func recordSchCompacted(cfg *appConfig, window string) error {
	return storeSchCompacted(cfg, window, false, "")
}

// storeSchCompacted writes the active page's record, landed or waived.
func storeSchCompacted(cfg *appConfig, window string, waived bool, reason string) error {
	project, docUUID, parts, err := readSchPageParts(cfg, window)
	if err != nil {
		return err
	}
	st, err := loadPcbStageState(project)
	if err != nil {
		return err
	}
	if st.SchCompactedByPage == nil {
		st.SchCompactedByPage = map[string]*workflow.SchCompacted{}
	}
	st.SchCompactedByPage[docUUID] = &workflow.SchCompacted{At: nowRFC3339(), Parts: parts, Waived: waived, Reason: reason}
	return savePcbStageState(st)
}

// newSchCompactWaiveCmd registers `sch compact-waive`: the written exception
// to the close-out compaction finding, bound to the page's current parts.
func newSchCompactWaiveCmd(cfg *appConfig, window *string, stdout io.Writer) *cobra.Command {
	var reason string
	c := &cobra.Command{
		Use:   "compact-waive",
		Short: "Record a written reason for not compacting the active schematic page",
		Long: `sch check reports compact-layout-pending (warn: passed:false, --strict blocks)
until 'sch zone-arrange --apply' lands on the page. When the plan cannot land
(verdict not pass, applyRefusal) or the current layout is intentional, record
why. The waiver is tied to the page's current part designators: adding or
removing a part makes the page owe the compaction again. sch check then shows
the reason as an info line. Only the local workflow record is written; the
canvas is not touched.`,
		Args:    cobra.NoArgs,
		Example: `  easyeda sch compact-waive --reason "zone-arrange blocked: U1 区放不下,已拆页"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			reason = strings.TrimSpace(reason)
			if len([]rune(reason)) < 6 {
				return fmt.Errorf("--reason 必填,写明为什么不做紧凑布局(方案 verdict/拒绝原因或有意保留的理由)")
			}
			if err := storeSchCompacted(cfg, *window, true, reason); err != nil {
				return fmt.Errorf("compact-waive: %w", err)
			}
			fmt.Fprintf(stdout, "已记录:本页不做紧凑布局,理由:%s(增删器件后失效)\n", reason)
			return nil
		},
	}
	c.Flags().StringVar(&reason, "reason", "", "why this page is not compacted (required)")
	return c
}

// hintSchCompactPending writes the next step to w when the page owes it.
// Best-effort: an unknown status stays silent here (check shows it anyway).
func hintSchCompactPending(cfg *appConfig, window string, w io.Writer, lead string) {
	if pending, known := schCompactPending(cfg, window); known && pending {
		renderCheckNextSteps(checkReport{NextSteps: append([]string{lead + schCompactNextSteps[0]}, schCompactNextSteps[1:]...)}, w)
	}
}
