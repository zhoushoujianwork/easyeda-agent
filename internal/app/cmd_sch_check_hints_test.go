package app

import (
	"bytes"
	"strings"
	"testing"
)

// A check hint whose fix is a shipped command must name that command. The two
// below were the outliers: the floating-pin hint stopped at "mark intentional
// ones NC" while the per-pin breakdown it prints is exactly what
// `sch no-connect` consumes, and the marker-overlap hint described the manual
// fix while `sch destagger` plans the whole batch and rolls itself back on any
// electrical regression. Leaving the reader to discover them is the dead end
// issue #227 reported for the geometry guard.
func TestRenderCheckReportHintsNameTheFixingCommand(t *testing.T) {
	for _, tc := range []struct {
		name    string
		summary checkSummary
		want    []string
		absent  []string
	}{
		{
			name:    "floating pins name sch no-connect",
			summary: checkSummary{Total: 1, FloatingPins: 1, ComponentsWithFloating: 1},
			want:    []string{"floating pins", "sch no-connect", "--designator", "--pin"},
		},
		{
			name:    "marker overlap names sch destagger",
			summary: checkSummary{Total: 1, MarkerOverlaps: 1},
			want:    []string{"marker overlap", "sch destagger", "--apply"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			renderCheckReport(checkReport{Summary: tc.summary}, &b)
			out := b.String()
			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Errorf("hint missing %q:\n%s", w, out)
				}
			}
			for _, a := range tc.absent {
				if strings.Contains(out, a) {
					t.Errorf("hint still says %q:\n%s", a, out)
				}
			}
		})
	}
}

// A clean report must not advertise either command: a hint that fires with no
// finding behind it is how "恒报" noise starts (issue #181).
func TestRenderCheckReportCleanPageAdvertisesNoFixer(t *testing.T) {
	var b bytes.Buffer
	renderCheckReport(checkReport{Passed: true, Summary: checkSummary{}}, &b)
	out := b.String()
	for _, cmd := range []string{"sch destagger", "sch no-connect"} {
		if strings.Contains(out, cmd) {
			t.Errorf("clean report advertises %q:\n%s", cmd, out)
		}
	}
}

// The per-finding line is what an agent reads first, so it carries the command
// too — not only the trailing hint block.
func TestMarkerOverlapFindingNamesDestagger(t *testing.T) {
	var b bytes.Buffer
	renderCheckReport(checkReport{
		Summary: checkSummary{Total: 1, MarkerOverlaps: 1},
		Findings: []checkFinding{{
			Type:    "marker-overlap",
			Level:   "WARN",
			Message: "+3V3(netflag) 与 GND(netflag) 视觉重叠 28.50×12.50 — `sch destagger` 可自动搬(默认只算不动),或换方向/offset",
		}},
	}, &b)
	if !strings.Contains(b.String(), "sch destagger") {
		t.Errorf("per-finding line must carry the command:\n%s", b.String())
	}
}

// The schematic close-out compaction is a step, not a finding: it rides on the
// report only when the run set it (single page, no blocking finding), names the
// runnable two-step command with --auto-group --decouple-wires (a page without
// registered zones refuses the bare command), and never changes Total.
func TestRenderCheckReportPrintsCompactNextStepOnlyWhenSet(t *testing.T) {
	var clean bytes.Buffer
	renderCheckReport(checkReport{Passed: true}, &clean)
	if strings.Contains(clean.String(), "zone-arrange") {
		t.Fatalf("report without NextSteps advertises zone-arrange:\n%s", clean.String())
	}
	var b bytes.Buffer
	renderCheckReport(checkReport{Passed: true, NextSteps: schCompactNextSteps}, &b)
	out := b.String()
	for _, w := range []string{"下一步", "sch zone-arrange --auto-group --decouple-wires --out zone-plan.json", "--apply --plan zone-plan.json", "doc reload", "先于画分区框", "只规划不算做过", "sch compact-waive --reason"} {
		if !strings.Contains(out, w) {
			t.Errorf("next step missing %q:\n%s", w, out)
		}
	}
	if !strings.Contains(out, "✓ no findings") {
		t.Errorf("next step replaced the verdict line:\n%s", out)
	}
}

// 还欠紧凑布局:首行写明未通过,不再出现“✓”,并以非 0 退出(不带 --strict 也一样)。
func TestCheckReportSaysNotPassedWhileCompactionOwed(t *testing.T) {
	rep := checkReport{Passed: true, NextSteps: schCompactNextSteps,
		Findings: []checkFinding{{Type: "compact-layout-pending", Level: "warn"}}}
	rep.Summary.CompactLayoutPending = 1
	var b bytes.Buffer
	renderCheckReport(rep, &b)
	out := b.String()
	if !strings.HasPrefix(out, "✗ 未通过") {
		t.Fatalf("首行要写明未通过:\n%s", out)
	}
	if strings.Contains(out, "✓") {
		t.Fatalf("还欠紧凑布局却打了 ✓:\n%s", out)
	}
	if err := schCompactPendingError(rep); err == nil || !strings.Contains(err.Error(), "原理图未完成") {
		t.Fatalf("还欠紧凑布局要以非 0 退出:%v", err)
	}
	rep.Summary.CompactLayoutPending = 0
	if err := schCompactPendingError(rep); err != nil {
		t.Fatalf("不欠时不该报错:%v", err)
	}
}
