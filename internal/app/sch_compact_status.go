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
	"io"
	"sort"
	"strings"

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

// schCompactOwed decides from a record and the page's current parts. A page
// with fewer than two parts has nothing to compact.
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
	st.SchCompactedByPage[docUUID] = &workflow.SchCompacted{At: nowRFC3339(), Parts: parts}
	return savePcbStageState(st)
}

// hintSchCompactPending writes the next step to w when the page owes it.
// Best-effort: an unknown status stays silent here (check shows it anyway).
func hintSchCompactPending(cfg *appConfig, window string, w io.Writer, lead string) {
	if pending, known := schCompactPending(cfg, window); known && pending {
		renderCheckNextSteps(checkReport{NextSteps: append([]string{lead + schCompactNextSteps[0]}, schCompactNextSteps[1:]...)}, w)
	}
}
