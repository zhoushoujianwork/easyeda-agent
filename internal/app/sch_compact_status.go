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
	"errors"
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
		who := "方案落不了地(不是用户要求)"
		if rec.ByUser {
			who = "用户要求保留现布局(by-user)"
		}
		rep.Findings = append(rep.Findings, checkFinding{Type: "compact-layout-waived", Level: "info",
			Message: "本页已豁免紧凑布局 —— " + who + ",理由:" + rec.Reason + "(增删器件后失效)。总结里要写出这条豁免和理由"})
		rep.Summary.Total = len(rep.Findings)
		return
	}
	if !schCompactOwed(rec, parts) {
		return
	}
	rep.Findings = append(rep.Findings, checkFinding{Type: "compact-layout-pending", Level: "warn",
		Message: "本页还没落地紧凑布局(原理图收尾必做,先于画分区框、填图签):" +
			"`sch zone-arrange --auto-group --decouple-wires --out zone-plan.json`,pass 后同参数 `--apply --plan zone-plan.json`。" +
			"只规划不算。方案落不了地(非 pass、applyRefusal、有区内直连退回端口)时用 `sch compact-waive --reason \"<理由>\"` 书面豁免;方案能落地就不接受豁免,除非用户明确要求保留现布局(--by-user)"})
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
	return storeSchCompacted(cfg, window, workflow.SchCompacted{})
}

// storeSchCompacted writes the active page's record, landed or waived; the time
// and the page's parts are filled in here.
func storeSchCompacted(cfg *appConfig, window string, rec workflow.SchCompacted) error {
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
	rec.At, rec.Parts = nowRFC3339(), parts
	st.SchCompactedByPage[docUUID] = &rec
	return savePcbStageState(st)
}

// schCompactPlanError is a page that was read but could not be planned: the
// compaction cannot land as it stands, which is a reason to waive.
type schCompactPlanError struct{ Err error }

func (e *schCompactPlanError) Error() string { return e.Err.Error() }
func (e *schCompactPlanError) Unwrap() error { return e.Err }

// schCompactWaiveRefusal says why a waiver is not accepted for a page whose
// compaction could land as planned; "" accepts it. planErr is a planning failure:
// a page that was read but cannot be laid out is a reason to waive, a page that
// could not be read is not.
func schCompactWaiveRefusal(out *zoneArrangeOut, planErr error) string {
	if planErr != nil {
		var pa *zoneArrangePhaseAError
		var pe *schCompactPlanError
		if errors.As(planErr, &pa) || errors.As(planErr, &pe) {
			return ""
		}
		return "没能读取当前页,无法判断紧凑布局能不能落地:" + planErr.Error() + " —— 排除后重试"
	}
	if out.Verdict != "pass" || out.ApplyRefusal != "" || len(out.WireFallbacks) > 0 {
		return ""
	}
	msg := "方案能落地(verdict=pass,没有 applyRefusal,没有区内直连退回端口),不接受豁免"
	if n := len(out.KeptWires); n > 0 {
		msg += fmt.Sprintf(";本页 %d 处区内直连会保留为导线", n)
	}
	return msg + "。落地:`easyeda sch zone-arrange --auto-group --decouple-wires --out zone-plan.json`,再 `" +
		zaApplyCommand(true, zaDecoupleCrossZone, "", "zone-plan.json") + "`。只有用户明确要求保留现布局时才加 --by-user"
}

// planSchCompact plans the active page with the close-out flags, or, given the
// plan file that was reviewed (and the groups it was planned with), recomputes
// that plan the way --apply --plan would. Read-only.
func planSchCompact(cfg *appConfig, window, groupsPath, planPath string) (*zoneArrangeOut, error) {
	auto := zaAutoReq{On: true}
	var pinReq *zoneArrangePins
	if groupsPath != "" {
		g, err := readZoneArrangeGroups(groupsPath)
		if err != nil {
			return nil, err
		}
		auto.Groups = g
	}
	if planPath != "" {
		plan, err := readZoneArrangePlan(planPath)
		if err != nil {
			return nil, err
		}
		pinReq = pinsOfPlan(plan)
	}
	pinned, win, docUUID, err := pinZonePage(cfg, window)
	if err != nil {
		return nil, err
	}
	out, _, err := computeZoneArrange(pinned, win, docUUID, defaultPartitionOpts(), pinReq, auto, zaDecoupleCrossZone)
	if err != nil {
		return nil, &schCompactPlanError{Err: err}
	}
	return out, nil
}

// newSchCompactWaiveCmd registers `sch compact-waive`: the written exception
// to the close-out compaction finding, bound to the page's current parts.
func newSchCompactWaiveCmd(cfg *appConfig, window *string, stdout io.Writer) *cobra.Command {
	var reason, groupsPath, planPath string
	var byUser bool
	c := &cobra.Command{
		Use:   "compact-waive",
		Short: "Record a written reason for not compacting the active schematic page",
		Long: `sch check reports compact-layout-pending (warn: passed:false, --strict blocks)
until 'sch zone-arrange --apply' lands on the page. When the plan cannot land,
record why. This command plans the page first, exactly as
'sch zone-arrange --auto-group --decouple-wires' does (with --plan/--groups: the
plan you reviewed, recomputed on the current page), and refuses the waiver
when that plan can land: verdict pass, no applyRefusal, and no wire inside a zone
that had to become net ports (wireFallbacks). --by-user skips that: pass it only
when the user has said they want to keep the current layout, never on your own
judgment. Say in the final summary that the page was waived and why. The waiver is tied to the page's current part designators: adding or
removing a part makes the page owe the compaction again. sch check then shows
the reason as an info line. Only the local workflow record is written; the
canvas is not touched.`,
		Args: cobra.NoArgs,
		Example: `  easyeda sch compact-waive --reason "zone-arrange blocked: U1 区放不下,已拆页"
  easyeda sch compact-waive --groups groups.json --plan zone-plan.json --reason "方案 U1 区 applyRefusal:…"
  easyeda sch compact-waive --by-user --reason "用户要求保留手工排布"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			reason = strings.TrimSpace(reason)
			if len([]rune(reason)) < 6 {
				return fmt.Errorf("--reason 必填,写明为什么不做紧凑布局(方案 verdict/拒绝原因或有意保留的理由)")
			}
			if !byUser {
				out, perr := planSchCompact(cfg, *window, groupsPath, planPath)
				if why := schCompactWaiveRefusal(out, perr); why != "" {
					return fmt.Errorf("compact-waive: %s", why)
				}
				if perr != nil {
					reason += "(规划失败:" + perr.Error() + ")"
				}
			}
			if err := storeSchCompacted(cfg, *window, workflow.SchCompacted{Waived: true, Reason: reason, ByUser: byUser}); err != nil {
				return fmt.Errorf("compact-waive: %w", err)
			}
			fmt.Fprintf(stdout, "已记录:本页不做紧凑布局,理由:%s(增删器件后失效)。总结里要写出这条豁免和理由\n", reason)
			return nil
		},
	}
	c.Flags().StringVar(&reason, "reason", "", "why this page is not compacted (required)")
	c.Flags().StringVar(&groupsPath, "groups", "", "the groups file the plan was made with (as given to sch zone-arrange --groups)")
	c.Flags().StringVar(&planPath, "plan", "", "the plan file that was reviewed (sch zone-arrange --out): judge that plan, recomputed on the current page")
	c.Flags().BoolVar(&byUser, "by-user", false, "the user explicitly asked to keep the current layout: record the waiver even though the plan could land (shown as by-user in sch check)")
	return c
}

// hintSchCompactPending writes the next step to w when the page owes it.
// Best-effort: an unknown status stays silent here (check shows it anyway).
func hintSchCompactPending(cfg *appConfig, window string, w io.Writer, lead string) {
	if pending, known := schCompactPending(cfg, window); known && pending {
		renderCheckNextSteps(checkReport{NextSteps: append([]string{lead + schCompactNextSteps[0]}, schCompactNextSteps[1:]...)}, w)
	}
}
