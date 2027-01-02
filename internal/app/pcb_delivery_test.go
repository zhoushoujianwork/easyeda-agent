package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func deliveryTestRisk(key string, risks []deliveryResidualRisk) *deliveryResidualRisk {
	for i := range risks {
		if risks[i].Key == key {
			return &risks[i]
		}
	}
	return nil
}

func deliveryTestPassInput(t *testing.T) (riskTarget, riskGradeInput) {
	t.Helper()
	target := riskTestTarget()
	ev, err := parseDrcEvidence(riskTestEvidenceJSON(t, target, true, nil))
	if err != nil {
		t.Fatal(err)
	}
	return target, riskGradeInput{Evidence: ev, Target: &target, PreSim: riskTestPreSim()}
}

func deliveryTestPassRouting(target riskTarget) *routingEvidence {
	return &routingEvidence{
		Target: target,
		Checks: []routingCheck{
			{Kind: "ground", Status: "pass", Detail: "ok"},
			{Kind: "crossLayer", Status: "pass", Detail: "ok"},
			{Kind: "critical", Status: "pass", Detail: "ok"},
			{Kind: "returnPath", Status: "pass", Detail: "ok"},
		},
	}
}

func TestDeliveryConfidenceTruthTable(t *testing.T) {
	t.Run("routing not_provided still issues L3 but caps confidence at medium", func(t *testing.T) {
		_, in := deliveryTestPassInput(t)
		grade := evaluateRiskGrade(in)
		if grade.HighestLevel != "L3" || grade.Levels.L3.Status != "issued" {
			t.Fatalf("grade=%+v", grade)
		}
		c := evaluateDeliveryConfidence(grade)
		if c.Level != deliveryConfidenceMedium {
			t.Fatalf("confidence=%+v", c)
		}
		if got := strings.Join(c.Basis, "|"); got != "L1=pass|L2=pass|L3=issued|routing=not_provided" {
			t.Fatalf("basis=%q", got)
		}
		if !strings.Contains(c.Reason, "routing=not_provided") {
			t.Fatalf("reason=%q", c.Reason)
		}
	})

	cases := []struct {
		name       string
		mutate     func(t *testing.T, target riskTarget, in *riskGradeInput)
		wantLevel  string
		wantReason []string
		wantBasis  string
	}{
		{
			name: "high requires L3 issued and routing pass",
			mutate: func(t *testing.T, target riskTarget, in *riskGradeInput) {
				in.Routing = deliveryTestPassRouting(target)
			},
			wantLevel:  deliveryConfidenceHigh,
			wantReason: []string{"L1/L2 pass", "L3 issued", "routing=pass"},
			wantBasis:  "L1=pass|L2=pass|L3=issued|routing=pass",
		},
		{
			name: "DFM errors keep L1/L2 pass at medium",
			mutate: func(t *testing.T, target riskTarget, in *riskGradeInput) {
				in.Summary.Errors = 2
				in.Summary.Omitted = 1
			},
			wantLevel:  deliveryConfidenceMedium,
			wantReason: []string{"L1/L2 pass", "L3 not issued: dfmGate errors=2 incomplete=false"},
			wantBasis:  "L1=pass|L2=pass|L3=not_issued|routing=not_provided",
		},
		{
			name: "DFM incomplete keeps L1/L2 pass at medium",
			mutate: func(t *testing.T, target riskTarget, in *riskGradeInput) {
				in.DfmBlockers = []riskBlocker{{Code: riskBlockerDfmSilkUnavailable, Message: "silk unavailable"}}
			},
			wantLevel:  deliveryConfidenceMedium,
			wantReason: []string{"L1/L2 pass", "L3 not issued: dfmGate incomplete"},
			wantBasis:  "L1=pass|L2=pass|L3=not_issued|routing=not_provided",
		},
		{
			name: "routing pass without L3 stays medium",
			mutate: func(t *testing.T, target riskTarget, in *riskGradeInput) {
				in.Routing = deliveryTestPassRouting(target)
				in.Summary.Errors = 1
			},
			wantLevel:  deliveryConfidenceMedium,
			wantReason: []string{"L1/L2 pass", "L3 not issued: dfmGate errors=1"},
			wantBasis:  "L1=pass|L2=pass|L3=not_issued|routing=pass",
		},
		{
			name: "L1 failed is low",
			mutate: func(t *testing.T, target riskTarget, in *riskGradeInput) {
				ev, err := parseDrcEvidence(riskTestEvidenceJSON(t, target, false, []drcFlatViolation{{Rule: "Clearance Error", Net: "N1"}}))
				if err != nil {
					t.Fatal(err)
				}
				in.Evidence = ev
			},
			wantLevel:  deliveryConfidenceLow,
			wantReason: []string{"L1=fail (L1_FAILED)", "L2=not_evaluated"},
			wantBasis:  "L1=fail|L2=not_evaluated|L3=not_issued|routing=not_provided",
		},
		{
			name: "missing DRC evidence is low",
			mutate: func(t *testing.T, target riskTarget, in *riskGradeInput) {
				in.Evidence = nil
			},
			wantLevel:  deliveryConfidenceLow,
			wantReason: []string{"L1=not_evaluated (L1_NOT_EVALUATED)"},
			wantBasis:  "L1=not_evaluated|L2=not_evaluated|L3=not_issued|routing=not_provided",
		},
		{
			name: "DRC evidence target mismatch is low",
			mutate: func(t *testing.T, target riskTarget, in *riskGradeInput) {
				other := target
				other.SnapshotDigest = riskTestDigest('b')
				ev, err := parseDrcEvidence(riskTestEvidenceJSON(t, other, true, nil))
				if err != nil {
					t.Fatal(err)
				}
				in.Evidence = ev
			},
			wantLevel:  deliveryConfidenceLow,
			wantReason: []string{"L1=not_evaluated (L1_EVIDENCE_TARGET_MISMATCH)"},
			wantBasis:  "L1=not_evaluated|L2=not_evaluated|L3=not_issued|routing=not_provided",
		},
		{
			name: "target unstable is low",
			mutate: func(t *testing.T, target riskTarget, in *riskGradeInput) {
				in.Target = nil
				in.TargetStabilityError = "board target drifted"
			},
			wantLevel:  deliveryConfidenceLow,
			wantReason: []string{"L1=not_evaluated (CHECK_TARGET_UNSTABLE)"},
			wantBasis:  "L1=not_evaluated|L2=not_evaluated|L3=not_issued|routing=not_provided",
		},
		{
			name: "pre-sim disabled is low",
			mutate: func(t *testing.T, target riskTarget, in *riskGradeInput) {
				in.DisablePreSim = true
				in.PreSim = nil
			},
			wantLevel:  deliveryConfidenceLow,
			wantReason: []string{"L2=not_run (PRESIM_DISABLED)"},
			wantBasis:  "L1=pass|L2=not_run|L3=not_issued|routing=not_provided",
		},
		{
			name: "pre-sim high risk is low",
			mutate: func(t *testing.T, target riskTarget, in *riskGradeInput) {
				in.PreSim.Findings = append(in.PreSim.Findings, pcbCheckFinding{Type: "thermal-risk", Severity: "high", Confidence: "medium"})
			},
			wantLevel:  deliveryConfidenceLow,
			wantReason: []string{"L2=fail (PRESIM_HIGH_RISK)"},
			wantBasis:  "L1=pass|L2=fail|L3=not_issued|routing=not_provided",
		},
		{
			name: "pre-sim incomplete is low",
			mutate: func(t *testing.T, target riskTarget, in *riskGradeInput) {
				in.PreSim.DisabledRules = []string{"thermal-risk"}
			},
			wantLevel:  deliveryConfidenceLow,
			wantReason: []string{"L2=incomplete (PRESIM_RULES_DISABLED)"},
			wantBasis:  "L1=pass|L2=incomplete|L3=not_issued|routing=not_provided",
		},
		{
			name: "pre-sim missing is low",
			mutate: func(t *testing.T, target riskTarget, in *riskGradeInput) {
				in.PreSim = nil
			},
			wantLevel:  deliveryConfidenceLow,
			wantReason: []string{"L2=incomplete"},
			wantBasis:  "L1=pass|L2=incomplete|L3=not_issued|routing=not_provided",
		},
		{
			name: "routing fail is low",
			mutate: func(t *testing.T, target riskTarget, in *riskGradeInput) {
				in.Routing = &routingEvidence{Target: target, Checks: []routingCheck{
					{Kind: "ground", Status: "fail", Detail: "plane cut"},
					{Kind: "crossLayer", Status: "pass", Detail: "ok"},
				}}
			},
			wantLevel:  deliveryConfidenceLow,
			wantReason: []string{"L2=fail (ROUTING_FAIL)"},
			wantBasis:  "L1=pass|L2=fail|L3=not_issued|routing=fail",
		},
		{
			name: "routing incomplete is low",
			mutate: func(t *testing.T, target riskTarget, in *riskGradeInput) {
				in.Routing = &routingEvidence{Target: target, Checks: []routingCheck{
					{Kind: "critical", Status: "incomplete", Detail: "missing evidence"},
				}}
			},
			wantLevel:  deliveryConfidenceLow,
			wantReason: []string{"L2=incomplete (ROUTING_INCOMPLETE)"},
			wantBasis:  "L1=pass|L2=incomplete|L3=not_issued|routing=incomplete",
		},
		{
			name: "routing target mismatch is low",
			mutate: func(t *testing.T, target riskTarget, in *riskGradeInput) {
				other := target
				other.PouredDigest = riskTestDigest('d')
				in.Routing = deliveryTestPassRouting(other)
			},
			wantLevel:  deliveryConfidenceLow,
			wantReason: []string{"L2=incomplete (ROUTING_TARGET_MISMATCH)"},
			wantBasis:  "L1=pass|L2=incomplete|L3=not_issued|routing=incomplete",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target, in := deliveryTestPassInput(t)
			tc.mutate(t, target, &in)
			grade := evaluateRiskGrade(in)
			c := evaluateDeliveryConfidence(grade)
			if c.Level != tc.wantLevel {
				t.Fatalf("level=%q want %q; grade=%+v confidence=%+v", c.Level, tc.wantLevel, grade, c)
			}
			if got := strings.Join(c.Basis, "|"); got != tc.wantBasis {
				t.Fatalf("basis=%q want %q", got, tc.wantBasis)
			}
			for _, want := range tc.wantReason {
				if !strings.Contains(c.Reason, want) {
					t.Fatalf("reason=%q missing %q", c.Reason, want)
				}
			}
		})
	}

	// Every confidence level is always one of the three documented JSON values.
	for _, c := range []deliveryConfidenceReport{
		evaluateDeliveryConfidence(evaluateRiskGrade(riskGradeInput{})),
	} {
		if c.Level != deliveryConfidenceHigh && c.Level != deliveryConfidenceMedium && c.Level != deliveryConfidenceLow {
			t.Fatalf("unknown confidence level %q", c.Level)
		}
		if len(c.Basis) != 4 {
			t.Fatalf("basis must have four entries: %+v", c.Basis)
		}
	}
}

func TestDeliveryResidualRisks(t *testing.T) {
	_, in := deliveryTestPassInput(t)
	preSim := in.PreSim
	preSim.Findings = []pcbCheckFinding{
		{Type: "return-path-risk", Severity: "medium", Confidence: "medium", Net: "SIG1", Message: "return gap A", Suggestion: "fix A", Evidence: map[string]any{"distanceMil": 120, "source": "geometry"}},
		{Type: "return-path-risk", Severity: "medium", Confidence: "high", Net: "SIG2", Message: "return gap B", Suggestion: "fix B", Evidence: map[string]any{"distanceMil": 340}},
		{Type: "power-noise-risk", Severity: "low", Confidence: "low", Net: "3V3", Message: "noise", Suggestion: "add cap"},
		{Type: "thermal-risk", Severity: "high", Confidence: "high", Net: "U1", Message: "hot"},
	}
	preSim.Limitations = []string{
		"pcb.report unavailable",
		"shared dynamic limitation",
		"covered by blocker",
		"covered by blocker",
		"",
	}
	preSim.Blockers = []riskBlocker{
		{Code: riskBlockerPresimStackupUnverified, Message: "stackup unavailable: covered by blocker detail"},
		{Code: riskBlockerPresimPourPlaneInventoryUnavailable, Message: "pour inventory unavailable"},
	}
	in.Summary = pcbCheckSummary{Errors: 2, Warnings: 2, Infos: 1, Omitted: 1, Total: 6}
	in.DfmBlockers = []riskBlocker{{Code: riskBlockerDfmSilkUnavailable, Message: "silk unavailable"}}
	grade := evaluateRiskGrade(in)

	findings := []pcbCheckFinding{
		{Type: "clearance", Level: "ERROR", Message: "err"},
		{Type: "silk-over-pad", Level: "WARN", Confidence: "high", Designator: "R1", Message: "silk A", Suggestion: "move silk", Evidence: map[string]any{"silkText": "R1"}},
		{Type: "silk-over-pad", Level: "WARN", Confidence: "high", Designator: "R2", Message: "silk B", Evidence: map[string]any{"silkText": "R2"}},
		{Type: "via-in-pad", Level: "WARN", Net: "GND", Message: "via in pad"},
		{Type: "fiducial-missing", Level: "INFO", Confidence: "medium", Message: "no fiducial 1"},
		{Type: "fiducial-missing", Level: "INFO", Confidence: "medium", Message: "no fiducial 2"},
	}
	rep := evaluateDelivery(deliveryInput{
		Grade:       grade,
		PreSim:      preSim,
		Findings:    findings,
		Limitations: []string{"dfm coverage note", "shared dynamic limitation", "covered by blocker"},
	})
	if rep.Version != pcbDeliveryVersion {
		t.Fatalf("version=%d", rep.Version)
	}

	// All grade blockers, routing gap, presim findings, DFM findings,
	// dynamic limitations (deduped across sources) and the boundary item.
	if len(rep.ResidualRisks) != 16 {
		t.Fatalf("residual risks=%d:\n%+v", len(rep.ResidualRisks), rep.ResidualRisks)
	}
	seen := map[string]bool{}
	for _, r := range rep.ResidualRisks {
		if r.Key == "" || seen[r.Key] {
			t.Fatalf("duplicate or empty key: %+v", r)
		}
		seen[r.Key] = true
		if r.Count < 1 || r.Status != deliveryStatusOpen || r.SourceRefs == nil || r.Summary == "" {
			t.Fatalf("incomplete risk item: %+v", r)
		}
	}

	// Blockers preserve codes and messages.
	high := deliveryTestRisk("PRESIM:blocker:"+riskBlockerPresimHighRisk, rep.ResidualRisks)
	if high == nil || high.Source != deliverySourcePreSim || high.Category != deliveryCategoryBlocker ||
		high.Severity != deliverySeverityBlocking || high.Suggestion == "" || high.Count != 1 ||
		!strings.Contains(strings.Join(high.SourceRefs, "|"), "riskGrade.levels.L2.blockers") ||
		!strings.Contains(strings.Join(high.SourceRefs, "|"), "preSim.findings") ||
		!strings.Contains(high.Summary, "high findings: thermal-risk ×1 [U1]") ||
		len(high.Members) != 1 || !strings.Contains(high.Members[0].Summary, "hot") ||
		!strings.Contains(high.Members[0].Summary, "[affected: U1]") {
		t.Fatalf("pre-sim blocker=%+v", high)
	}
	dfmErr := deliveryTestRisk("DFM:blocker:"+riskBlockerDfmErrorFindings, rep.ResidualRisks)
	if dfmErr == nil || dfmErr.Source != deliverySourceDfm || dfmErr.Severity != deliverySeverityBlocking ||
		!strings.Contains(dfmErr.Summary, "2 ERROR finding(s)") || !strings.Contains(dfmErr.Summary, "1 omitted") ||
		!strings.Contains(strings.Join(dfmErr.SourceRefs, "|"), "riskGrade.dfmGate") {
		t.Fatalf("DFM error blocker=%+v", dfmErr)
	}
	if r := deliveryTestRisk("DFM:blocker:"+riskBlockerDfmSilkUnavailable, rep.ResidualRisks); r == nil || r.Severity != deliverySeverityBlocking {
		t.Fatalf("DFM coverage blocker=%+v", r)
	}
	if r := deliveryTestRisk("PRESIM:blocker:"+riskBlockerPresimStackupUnverified, rep.ResidualRisks); r == nil {
		t.Fatalf("pre-sim stackup blocker missing")
	}
	if r := deliveryTestRisk("PRESIM:blocker:"+riskBlockerPresimPourPlaneInventoryUnavailable, rep.ResidualRisks); r == nil {
		t.Fatalf("pre-sim pour blocker missing")
	}

	// Routing gap is generated only for not_provided.
	gap := deliveryTestRisk(deliveryRoutingGapKey, rep.ResidualRisks)
	if gap == nil || gap.Source != deliverySourceRouting || gap.Category != deliveryCategoryCoverageGap ||
		gap.Severity != deliverySeverityMedium || gap.Summary != deliveryRoutingGapDetail || gap.Count != 1 {
		t.Fatalf("routing gap=%+v", gap)
	}

	// Pre-sim medium/low findings are grouped by type+severity; high is not
	// duplicated (covered by PRESIM_HIGH_RISK).
	if r := deliveryTestRisk("PRESIM:thermal-risk:high", rep.ResidualRisks); r != nil {
		t.Fatalf("high pre-sim finding must be covered by blocker only: %+v", r)
	}
	rp := deliveryTestRisk("PRESIM:return-path-risk:medium", rep.ResidualRisks)
	if rp == nil || rp.Category != deliveryCategoryFinding || rp.Severity != deliverySeverityMedium ||
		rp.Confidence != deliveryConfidenceMedium || rp.Count != 2 ||
		!strings.Contains(rp.Summary, "×2") || !strings.Contains(rp.Summary, "return gap A") ||
		!strings.Contains(rp.Summary, "[affected: SIG1, SIG2]") || rp.Suggestion != "fix A" ||
		!strings.Contains(strings.Join(rp.SourceRefs, "|"), "preSim.findings") {
		t.Fatalf("pre-sim medium group=%+v", rp)
	}
	if len(rp.Members) != 2 ||
		!strings.Contains(rp.Members[0].Summary, "return gap A") || !strings.Contains(rp.Members[0].Summary, "[affected: SIG1]") ||
		!strings.Contains(rp.Members[1].Summary, "return gap B") || !strings.Contains(rp.Members[1].Summary, "[affected: SIG2]") ||
		!strings.Contains(strings.Join(rp.Members[0].Evidence, "|"), "distanceMil=120") ||
		!strings.Contains(strings.Join(rp.Members[0].Evidence, "|"), "source=geometry") ||
		!strings.Contains(strings.Join(rp.Members[1].Evidence, "|"), "distanceMil=340") ||
		rp.Members[0].Suggestion != "fix A" || rp.Members[1].Suggestion != "fix B" {
		t.Fatalf("pre-sim group members=%+v", rp.Members)
	}
	pn := deliveryTestRisk("PRESIM:power-noise-risk:low", rep.ResidualRisks)
	if pn == nil || pn.Severity != deliverySeverityLow || pn.Confidence != deliveryConfidenceLow ||
		pn.Count != 1 || !strings.Contains(pn.Summary, "noise") || !strings.Contains(pn.Summary, "[affected: 3V3]") ||
		len(pn.Members) != 1 || !strings.Contains(pn.Members[0].Summary, "noise") {
		t.Fatalf("pre-sim low group=%+v", pn)
	}

	// DFM WARN/INFO are counted; ERROR is covered by DFM_ERROR_FINDINGS only.
	if r := deliveryTestRisk("DFM:ERROR:clearance", rep.ResidualRisks); r != nil {
		t.Fatalf("DFM ERROR must not be duplicated: %+v", r)
	}
	silk := deliveryTestRisk("DFM:WARN:silk-over-pad", rep.ResidualRisks)
	if silk == nil || silk.Source != deliverySourceDfm || silk.Severity != deliverySeverityMedium ||
		silk.Confidence != deliveryConfidenceHigh || silk.Count != 2 ||
		!strings.Contains(silk.Summary, "×2") || !strings.Contains(silk.Summary, "[affected: R1, R2]") ||
		silk.Suggestion != "move silk" || !strings.Contains(strings.Join(silk.SourceRefs, "|"), "summary.warnings") {
		t.Fatalf("DFM WARN group=%+v", silk)
	}
	if len(silk.Members) != 2 ||
		!strings.Contains(silk.Members[0].Summary, "silk A") || !strings.Contains(silk.Members[0].Summary, "[affected: R1]") ||
		!strings.Contains(silk.Members[1].Summary, "silk B") || !strings.Contains(silk.Members[1].Summary, "[affected: R2]") ||
		!strings.Contains(strings.Join(silk.Members[0].Evidence, "|"), "silkText=R1") ||
		!strings.Contains(strings.Join(silk.Members[1].Evidence, "|"), "silkText=R2") {
		t.Fatalf("DFM WARN members=%+v", silk.Members)
	}
	via := deliveryTestRisk("DFM:WARN:via-in-pad", rep.ResidualRisks)
	if via == nil || via.Severity != deliverySeverityMedium || via.Confidence != "" ||
		via.Count != 1 || !strings.Contains(via.Summary, "via in pad") || !strings.Contains(via.Summary, "[affected: GND]") ||
		len(via.Members) != 1 {
		t.Fatalf("DFM WARN single=%+v", via)
	}
	fid := deliveryTestRisk("DFM:INFO:fiducial-missing", rep.ResidualRisks)
	if fid == nil || fid.Severity != deliverySeverityInfo || fid.Confidence != deliveryConfidenceMedium ||
		fid.Count != 2 || !strings.Contains(fid.Summary, "×2") || !strings.Contains(fid.Summary, "no fiducial 1") ||
		!strings.Contains(strings.Join(fid.SourceRefs, "|"), "summary.infos") || len(fid.Members) != 2 {
		t.Fatalf("DFM INFO group=%+v", fid)
	}

	// Dynamic limitations are preserved once, skip blocker-covered entries,
	// and keep source attribution.
	lims := map[string]string{}
	for _, r := range rep.ResidualRisks {
		if r.Category == deliveryCategoryCoverageGap && r.Source != deliverySourceRouting {
			lims[r.Key] = r.Summary
		}
	}
	if len(lims) != 3 || lims["PRESIM:limitation:001"] != "pcb.report unavailable" ||
		lims["PRESIM:limitation:002"] != "shared dynamic limitation" ||
		lims["DFM:limitation:001"] != "dfm coverage note" {
		t.Fatalf("limitations=%+v", lims)
	}
	for _, r := range rep.ResidualRisks {
		if r.Category != deliveryCategoryBlocker && strings.Contains(r.Summary, "covered by blocker") {
			t.Fatalf("blocker-covered limitation was duplicated: %+v", r)
		}
		if strings.HasPrefix(r.Key, "PRESIM:limitation:") || strings.HasPrefix(r.Key, "DFM:limitation:") {
			if r.Summary != "pcb.report unavailable" && r.Summary != "shared dynamic limitation" && r.Summary != "dfm coverage note" {
				t.Fatalf("unexpected limitation entry: %+v", r)
			}
		}
	}

	// Text rendering shows member distinguishing summaries for multi-member
	// groups and keeps generic coverage-gap/boundary suggestions in JSON.
	var deliveryText bytes.Buffer
	renderDeliveryBlock(&rep, &deliveryText)
	rendered := deliveryText.String()
	for _, want := range []string{
		"members:", "return gap A", "return gap B", "silk A", "silk B",
		"suggestion: fix A", "suggestion: move silk",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("delivery text missing %q:\n%s", want, rendered)
		}
	}
	if strings.Contains(rendered, "打样前按需补充") || strings.Contains(rendered, "复核该限制") {
		t.Fatalf("generic suggestions leaked into text:\n%s", rendered)
	}

	// Boundary item is fixed last and verbatim.
	last := rep.ResidualRisks[len(rep.ResidualRisks)-1]
	if last.Key != deliveryBoundaryKey || last.Source != deliverySourceBoundary ||
		last.Category != deliveryCategoryBoundary || last.Severity != deliverySeverityInfo ||
		last.Summary != pcbRiskDisclaimer || last.Suggestion == "" ||
		!strings.Contains(strings.Join(last.SourceRefs, "|"), "riskGrade.levels.L3.disclaimer") {
		t.Fatalf("boundary=%+v", last)
	}

	// Sorting: boundary fixed last; otherwise blocking > high > medium > low >
	// info, then key ascending.
	for i := 0; i < len(rep.ResidualRisks)-2; i++ {
		a, b := rep.ResidualRisks[i], rep.ResidualRisks[i+1]
		if a.Category == deliveryCategoryBoundary || b.Category == deliveryCategoryBoundary {
			t.Fatalf("boundary not last: %+v then %+v", a, b)
		}
		ra, rb := deliverySeverityRank(a.Severity), deliverySeverityRank(b.Severity)
		if ra < rb || (ra == rb && a.Key > b.Key) {
			t.Fatalf("order violated at %d: %+v then %+v", i, a, b)
		}
	}
	// Blocking items come before all findings; medium WARN before dedicated
	// DFM INFO; and severity ranking is visible in the flat order.
	rankAt := map[string]int{}
	for i, r := range rep.ResidualRisks {
		if r.Category != deliveryCategoryBoundary {
			rankAt[r.Key] = i
		}
	}
	if rankAt["DFM:blocker:"+riskBlockerDfmErrorFindings] > rankAt[deliveryRoutingGapKey] ||
		rankAt[deliveryRoutingGapKey] > rankAt["DFM:INFO:fiducial-missing"] {
		t.Fatalf("unexpected ordering: %+v", rep.ResidualRisks)
	}

	t.Run("blockers dedupe by source and code, and synthesize DFM error blocker", func(t *testing.T) {
		rep := evaluateDelivery(deliveryInput{Grade: riskGradeReport{
			Blockers: []riskBlocker{
				{Code: riskBlockerL1Failed, Message: "m1"},
				{Code: riskBlockerL1Failed, Message: "m1"},
				{Code: riskBlockerL1Failed, Message: "m2"},
				{Code: riskBlockerCheckTargetUnstable, Message: "drift"},
			},
			DfmGate: riskDfmGate{Errors: 2, Omitted: 1},
		}})
		if len(rep.ResidualRisks) != 4 {
			t.Fatalf("risks=%+v", rep.ResidualRisks)
		}
		keys := make([]string, len(rep.ResidualRisks))
		for i, r := range rep.ResidualRisks {
			keys[i] = r.Key
		}
		want := []string{
			"DFM:blocker:" + riskBlockerDfmErrorFindings,
			"L1:blocker:" + riskBlockerCheckTargetUnstable,
			"L1:blocker:" + riskBlockerL1Failed,
			deliveryBoundaryKey,
		}
		if strings.Join(keys, "|") != strings.Join(want, "|") {
			t.Fatalf("keys=%v want %v", keys, want)
		}
		failed := rep.ResidualRisks[2]
		if failed.Count != 2 || !strings.Contains(failed.Summary, "×2") ||
			!strings.Contains(failed.Summary, "m1") || !strings.Contains(failed.Summary, "m2") {
			t.Fatalf("deduped blocker=%+v", failed)
		}
		synth := rep.ResidualRisks[0]
		if synth.Count != 2 || !strings.Contains(synth.Summary, "DFM_ERROR_FINDINGS ×2") ||
			!strings.Contains(synth.Summary, "omitted=1") {
			t.Fatalf("synthesized DFM error blocker=%+v", synth)
		}
		for _, r := range rep.ResidualRisks {
			if r.Key == deliveryRoutingGapKey {
				t.Fatalf("routing gap generated without not_provided: %+v", r)
			}
		}
	})

	t.Run("high pre-sim findings synthesize a missing blocker with type detail", func(t *testing.T) {
		rep := evaluateDelivery(deliveryInput{
			Grade: riskGradeReport{Levels: riskLevels{L2: riskL2{PreSim: riskL2PreSim{HighRisk: 2}}}},
			PreSim: &pcbPreSimReport{Findings: []pcbCheckFinding{
				{Type: "thermal-risk", Severity: "high", Net: "U1", Message: "hot", Evidence: map[string]any{"currentA": 2.0}},
				{Type: "return-path-risk", Severity: "high", Net: "SIG1", Message: "gap", Evidence: map[string]any{"viaCount": 3}},
			}},
		})
		r := deliveryTestRisk("PRESIM:blocker:"+riskBlockerPresimHighRisk, rep.ResidualRisks)
		if r == nil || r.Severity != deliverySeverityBlocking || r.Count != 2 || len(r.Members) != 2 ||
			!strings.Contains(r.Summary, "2 high-severity pre-sim finding(s)") ||
			!strings.Contains(r.Summary, "return-path-risk ×1 [SIG1]") ||
			!strings.Contains(r.Summary, "thermal-risk ×1 [U1]") ||
			!strings.Contains(strings.Join(r.SourceRefs, "|"), "preSim.findings") ||
			!strings.Contains(r.Members[0].Summary, "hot") ||
			!strings.Contains(strings.Join(r.Members[0].Evidence, "|"), "currentA=2") ||
			!strings.Contains(r.Members[1].Summary, "gap") ||
			!strings.Contains(strings.Join(r.Members[1].Evidence, "|"), "viaCount=3") {
			t.Fatalf("synthesized high-risk blocker=%+v", r)
		}
		if deliveryTestRisk("PRESIM:thermal-risk:high", rep.ResidualRisks) != nil {
			t.Fatalf("high finding must stay covered by blocker: %+v", rep.ResidualRisks)
		}
	})

	t.Run("member list is truncated while count keeps the full group size", func(t *testing.T) {
		findings := make([]pcbCheckFinding, 0, 10)
		for i := 0; i < 10; i++ {
			findings = append(findings, pcbCheckFinding{
				Type: "fiducial-missing", Level: "INFO", Message: fmt.Sprintf("missing %d", i),
				Designator: fmt.Sprintf("R%d", i),
			})
		}
		rep := evaluateDelivery(deliveryInput{Findings: findings})
		r := deliveryTestRisk("DFM:INFO:fiducial-missing", rep.ResidualRisks)
		if r == nil || r.Count != 10 || len(r.Members) != deliveryMemberLimit ||
			!strings.Contains(r.Members[deliveryMemberLimit-1].Summary, "missing 7") {
			t.Fatalf("truncated members=%+v", r)
		}
		var text bytes.Buffer
		renderDeliveryBlock(&rep, &text)
		out := text.String()
		if !strings.Contains(out, "×10:") || strings.Count(out, "      - ") != deliveryMemberLimit ||
			!strings.Contains(out, "missing 7") || strings.Contains(out, "missing 8") ||
			!strings.Contains(out, "fiducial-missing ×10") {
			t.Fatalf("text truncation output:\n%s", out)
		}
	})

	t.Run("empty grade still lists the boundary item", func(t *testing.T) {
		rep := evaluateDelivery(deliveryInput{Grade: riskGradeReport{}})
		if len(rep.ResidualRisks) != 1 || rep.ResidualRisks[0].Key != deliveryBoundaryKey ||
			rep.ResidualRisks[0].Summary != pcbRiskDisclaimer || rep.Confidence.Level != deliveryConfidenceLow {
			t.Fatalf("rep=%+v", rep)
		}
	})
}

func TestPcbCheckDeliveryIntegration(t *testing.T) {
	cfg := newClearanceCheckFixture(t, 20, func(results map[string]map[string]any) {
		results["pcb.layers.list"] = map[string]any{
			"copperLayerCount": 2,
			"layers": []any{
				map[string]any{"id": 1, "name": "TopLayer", "type": "SIGNAL"},
				map[string]any{"id": 2, "name": "BottomLayer", "type": "SIGNAL"},
			},
		}
	})
	snap, err := fetchBoardSnapshot(cfg, "w1", boardSnapshotOpts{withSilk: true, withRules: true, withLayers: true, withCopper: true})
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	target, err := buildRiskTarget("w1", snap)
	if err != nil {
		t.Fatalf("target: %v", err)
	}
	dir := t.TempDir()
	writeEvidence := func(name string, raw []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	passPath := writeEvidence("pass.json", riskTestEvidenceJSON(t, *target, true, nil))
	failPath := writeEvidence("fail.json", riskTestEvidenceJSON(t, *target, false, []drcFlatViolation{{Rule: "Clearance Error", Net: "N1"}}))
	routingPassPath := writeEvidence("routing-pass.json", mustJSON(t, map[string]any{
		"schemaVersion": 1, "reportKind": "pcb-routing", "target": target,
		"checks": []routingCheck{
			{Kind: "ground", Status: "pass", Detail: "ok"},
			{Kind: "crossLayer", Status: "pass", Detail: "ok"},
			{Kind: "critical", Status: "pass", Detail: "ok"},
			{Kind: "returnPath", Status: "pass", Detail: "ok"},
		},
	}))

	run := func(opts pcbCheckOptions) (*pcbCheckReport, map[string]json.RawMessage) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if err := runPcbCheckWithOptions(cfg, "w1", 3, nil, false, true, opts, &stdout, &stderr); err != nil {
			t.Fatalf("pcb check %+v: %v\nstderr=%s", opts, err, stderr.String())
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(stdout.Bytes(), &raw); err != nil {
			t.Fatalf("decode raw: %v\n%s", err, stdout.String())
		}
		var rep pcbCheckReport
		if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
			t.Fatalf("decode report: %v\n%s", err, stdout.String())
		}
		return &rep, raw
	}

	// L3 issued but routing evidence not submitted: confidence capped at medium,
	// routing gap present, boundary last, and legacy fields unchanged.
	rep, raw := run(pcbCheckOptions{DrcEvidencePath: passPath})
	if _, ok := raw["delivery"]; !ok {
		t.Fatalf("delivery missing from JSON: %s", raw)
	}
	if _, ok := raw["riskGrade"]; !ok {
		t.Fatalf("riskGrade missing from JSON")
	}
	if rep.Delivery == nil || rep.Delivery.Version != pcbDeliveryVersion ||
		rep.Delivery.Confidence.Level != deliveryConfidenceMedium {
		t.Fatalf("delivery=%+v", rep.Delivery)
	}
	if got := strings.Join(rep.Delivery.Confidence.Basis, "|"); got != "L1=pass|L2=pass|L3=issued|routing=not_provided" {
		t.Fatalf("basis=%q", got)
	}
	if rep.RiskGrade == nil || rep.RiskGrade.Version != pcbRiskGradeVersion || rep.RiskGrade.HighestLevel != "L3" ||
		rep.RiskGrade.Levels.L3.Status != "issued" || rep.RiskGrade.Levels.L3.Disclaimer != pcbRiskDisclaimer {
		t.Fatalf("riskGrade=%+v", rep.RiskGrade)
	}
	if !rep.Passed || rep.Incomplete {
		t.Fatalf("legacy passed/incomplete changed: passed=%t incomplete=%t", rep.Passed, rep.Incomplete)
	}
	if deliveryTestRisk(deliveryRoutingGapKey, rep.Delivery.ResidualRisks) == nil {
		t.Fatalf("routing gap missing: %+v", rep.Delivery.ResidualRisks)
	}
	if last := rep.Delivery.ResidualRisks[len(rep.Delivery.ResidualRisks)-1]; last.Key != deliveryBoundaryKey ||
		last.Summary != pcbRiskDisclaimer || last.Category != deliveryCategoryBoundary {
		t.Fatalf("boundary not last: %+v", last)
	}

	// Routing evidence pass + L3 issued: high confidence and no routing gap.
	rep, _ = run(pcbCheckOptions{DrcEvidencePath: passPath, RoutingEvidencePath: routingPassPath})
	if rep.Delivery == nil || rep.Delivery.Confidence.Level != deliveryConfidenceHigh {
		t.Fatalf("confidence=%+v", rep.Delivery)
	}
	if got := strings.Join(rep.Delivery.Confidence.Basis, "|"); got != "L1=pass|L2=pass|L3=issued|routing=pass" {
		t.Fatalf("basis=%q", got)
	}
	if rep.RiskGrade == nil || rep.RiskGrade.HighestLevel != "L3" {
		t.Fatalf("riskGrade=%+v", rep.RiskGrade)
	}
	if deliveryTestRisk(deliveryRoutingGapKey, rep.Delivery.ResidualRisks) != nil {
		t.Fatalf("routing gap must disappear: %+v", rep.Delivery.ResidualRisks)
	}

	// Failing DRC: low confidence retains the L1 blocker, but riskGrade
	// semantics and top-level reasons stay unchanged.
	rep, _ = run(pcbCheckOptions{DrcEvidencePath: failPath})
	if rep.Delivery == nil || rep.Delivery.Confidence.Level != deliveryConfidenceLow {
		t.Fatalf("confidence=%+v", rep.Delivery)
	}
	if got := strings.Join(rep.Delivery.Confidence.Basis, "|"); got != "L1=fail|L2=not_evaluated|L3=not_issued|routing=not_provided" {
		t.Fatalf("basis=%q", got)
	}
	l1 := deliveryTestRisk("L1:blocker:"+riskBlockerL1Failed, rep.Delivery.ResidualRisks)
	if l1 == nil || l1.Category != deliveryCategoryBlocker || l1.Severity != deliverySeverityBlocking {
		t.Fatalf("L1 blocker=%+v", l1)
	}
	if rep.RiskGrade == nil || rep.RiskGrade.HighestLevel != "none" || rep.RiskGrade.Levels.L1.Status != "fail" {
		t.Fatalf("riskGrade=%+v", rep.RiskGrade)
	}

	// Text order: header -> three Risk grade lines -> Delivery confidence ->
	// Residual risks -> details, with the L3 disclaimer verbatim.
	var text bytes.Buffer
	renderPcbCheckReport(*rep, &text)
	out := text.String()
	order := []string{
		"PCB check (DFM):",
		"Risk grade:",
		"  L1 DRC pass:",
		"  L2 heuristic/pre-sim risk pass (no high-risk):",
		"  L3 prototyping advice:",
		"Delivery confidence:",
		"Residual risks (",
		"\nPre-sim heuristic review",
	}
	pos := -1
	for _, marker := range order {
		idx := strings.Index(out, marker)
		if idx < 0 {
			t.Fatalf("missing %q in:\n%s", marker, out)
		}
		if idx <= pos {
			t.Fatalf("%q out of order in:\n%s", marker, out)
		}
		pos = idx
	}
	if !strings.Contains(out, "Delivery confidence: LOW — L1=fail (L1_FAILED); L2=not_evaluated") {
		t.Fatalf("delivery confidence text missing:\n%s", out)
	}
	if !strings.Contains(out, "  - [BLOCKING] L1/blocker L1:blocker:L1_FAILED ×1: ") {
		t.Fatalf("blocker line missing:\n%s", out)
	}
	if !strings.Contains(out, pcbRiskDisclaimer) {
		t.Fatalf("disclaimer missing:\n%s", out)
	}
	if strings.Contains(out, "打样前按需补充") {
		t.Fatalf("text output should omit generic boundary suggestions:\n%s", out)
	}

	// Text fallback: a report carrying RiskGrade but no precomputed Delivery
	// still renders the delivery block (text output always has it).
	noDelivery := *rep
	noDelivery.Delivery = nil
	text.Reset()
	renderPcbCheckReport(noDelivery, &text)
	if !strings.Contains(text.String(), "Delivery confidence: LOW — ") ||
		!strings.Contains(text.String(), "Residual risks (") {
		t.Fatalf("fallback delivery block missing:\n%s", text.String())
	}
	// A report without riskGrade (legacy pre-sim-only callers) stays unchanged.
	text.Reset()
	renderPcbCheckReport(pcbCheckReport{Summary: pcbCheckSummary{}}, &text)
	if strings.Contains(text.String(), "Delivery confidence:") || strings.Contains(text.String(), "Residual risks (") {
		t.Fatalf("unexpected delivery block without riskGrade:\n%s", text.String())
	}
}

// TestPcbCheckDeliveryIntegrationRealFindings exercises the delivery layer on
// findings produced by the real DFM and pre-sim engines (not hand-built
// deliveryInput): a silk-over-pad WARN, a fiducial-missing INFO, a declared
// analog power-noise-risk MEDIUM and a name-heuristic critical-net-length LOW.
func TestPcbCheckDeliveryIntegrationRealFindings(t *testing.T) {
	pad := func(id, number, net string, x, y float64) map[string]any {
		return map[string]any{
			"primitiveId": id, "padNumber": number, "net": net, "layer": 1,
			"x": x, "y": y, "shape": []any{"ELLIPSE", 10, 10}, "rotation": 0, "width": 10, "height": 10,
		}
	}
	cfg := newClearanceCheckFixture(t, 20, func(results map[string]map[string]any) {
		comps := results["pcb.components.list"]["components"].([]any)
		// X1 supplies a clock-heuristic net; J1's 27 extra top pads push the
		// board over the SMT-scale threshold for fiducial-missing.
		comps = append(comps, map[string]any{
			"primitiveId": "x1", "designator": "X1", "name": "crystal", "layer": 1, "x": 450, "y": 600, "rotation": 0,
			"pads": []any{pad("xp1", "1", "XTAL_CLK", 0, 600), pad("xp2", "2", "XTAL_CLK", 900, 600)},
		})
		jPads := make([]any, 0, 27)
		for i := 0; i < 27; i++ {
			jPads = append(jPads, pad(fmt.Sprintf("jp%d", i), fmt.Sprintf("%d", i+1), "", 300+float64(i)*20, 300))
		}
		comps = append(comps, map[string]any{
			"primitiveId": "j1", "designator": "J1", "name": "header", "layer": 1, "x": 560, "y": 300, "rotation": 0, "pads": jPads,
		})
		results["pcb.components.list"]["components"] = comps
		lines := results["pcb.line.list"]["lines"].([]any)
		lines = append(lines, map[string]any{
			"primitiveId": "clk", "net": "XTAL_CLK", "layer": 1,
			"startX": 0, "startY": 600, "endX": 900, "endY": 600, "lineWidth": 8,
		})
		results["pcb.line.list"]["lines"] = lines
		results["pcb.layers.list"] = map[string]any{
			"copperLayerCount": 2,
			"layers": []any{
				map[string]any{"id": 1, "name": "TopLayer", "type": "SIGNAL"},
				map[string]any{"id": 2, "name": "BottomLayer", "type": "SIGNAL"},
			},
		}
		results["pcb.silk.list"] = map[string]any{"texts": []any{
			map[string]any{
				"primitiveId": "silk1", "kind": "string", "text": "TEST", "layer": 3,
				"x": -10, "y": -10, "fontSize": 20, "rotation": 0,
				"visible": true, "visibilityAvailability": "available",
				"bbox": map[string]any{"minX": -10, "minY": -10, "maxX": 10, "maxY": 10},
			},
			map[string]any{
				"primitiveId": "silk2", "kind": "string", "text": "TEST2", "layer": 3,
				"x": 40, "y": 10, "fontSize": 20, "rotation": 0,
				"visible": true, "visibilityAvailability": "available",
				"bbox": map[string]any{"minX": 40, "minY": 10, "maxX": 60, "maxY": 30},
			},
		}}
		hf := results["pcb.footprint.holes"]
		hf["components"] = append(hf["components"].([]any),
			map[string]any{"primitiveId": "x1", "designator": "X1", "footprintKey": "fp1"},
			map[string]any{"primitiveId": "j1", "designator": "J1", "footprintKey": "fp1"},
		)
	})

	snap, err := fetchBoardSnapshot(cfg, "w1", boardSnapshotOpts{withSilk: true, withRules: true, withLayers: true, withCopper: true})
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	target, err := buildRiskTarget("w1", snap)
	if err != nil {
		t.Fatalf("target: %v", err)
	}
	dir := t.TempDir()
	write := func(name string, raw []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	drcPath := write("drc-pass.json", riskTestEvidenceJSON(t, *target, true, nil))
	routingPath := write("routing-pass.json", mustJSON(t, map[string]any{
		"schemaVersion": 1, "reportKind": "pcb-routing", "target": target,
		"checks": []routingCheck{
			{Kind: "ground", Status: "pass", Detail: "ok"},
			{Kind: "crossLayer", Status: "pass", Detail: "ok"},
			{Kind: "critical", Status: "pass", Detail: "ok"},
			{Kind: "returnPath", Status: "pass", Detail: "ok"},
		},
	}))

	var stdout, stderr bytes.Buffer
	opts := pcbCheckOptions{
		DrcEvidencePath:     drcPath,
		RoutingEvidencePath: routingPath,
		PreSimAll:           true,
		PreSimConfig: pcbPreSimConfig{
			NetDeclarations:        map[string]pcbPreSimNetDecl{"N1": {Type: "analog_sensitive"}},
			AnalogRailMaxLengthMil: 10,
		},
	}
	if err := runPcbCheckWithOptions(cfg, "w1", 3, nil, false, true, opts, &stdout, &stderr); err != nil {
		t.Fatalf("pcb check: %v\nstderr=%s", err, stderr.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(stdout.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw: %v\n%s", err, stdout.String())
	}
	var rep pcbCheckReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("decode report: %v\n%s", err, stdout.String())
	}
	if rep.Delivery == nil || rep.Delivery.Confidence.Level != deliveryConfidenceHigh {
		t.Fatalf("delivery=%+v", rep.Delivery)
	}
	if rep.RiskGrade == nil || rep.RiskGrade.HighestLevel != "L3" || rep.RiskGrade.Levels.L3.Status != "issued" {
		t.Fatalf("riskGrade=%+v preSim=%+v findings=%+v", rep.RiskGrade, rep.PreSim, rep.Findings)
	}

	// Top-level schema: evidence was renamed to sourceRefs; grouped finding
	// items carry members with member-level evidence.
	type rawResidual struct {
		Key        string                   `json:"key"`
		SourceRefs []string                 `json:"sourceRefs"`
		Evidence   []string                 `json:"evidence"`
		Members    []deliveryResidualMember `json:"members"`
	}
	var rawDelivery struct {
		ResidualRisks []rawResidual `json:"residualRisks"`
	}
	if err := json.Unmarshal(raw["delivery"], &rawDelivery); err != nil {
		t.Fatalf("decode raw delivery: %v", err)
	}
	for _, item := range rawDelivery.ResidualRisks {
		if item.Evidence != nil {
			t.Fatalf("top-level residual evidence must be sourceRefs, got evidence=%v", item.Evidence)
		}
		if item.SourceRefs == nil {
			t.Fatalf("missing sourceRefs on %+v", item)
		}
	}

	power := deliveryTestRisk("PRESIM:power-noise-risk:medium", rep.Delivery.ResidualRisks)
	if power == nil || power.Count < 1 || len(power.Members) != power.Count || power.Severity != deliverySeverityMedium {
		t.Fatalf("real medium pre-sim risk=%+v findings=%+v", power, rep.PreSim.Findings)
	}
	if !strings.Contains(power.Members[0].Summary, "N1") || len(power.Members[0].Evidence) == 0 ||
		!strings.Contains(strings.Join(power.Members[0].Evidence, "|"), "routedLengthMil=100") ||
		!strings.Contains(strings.Join(power.Members[0].Evidence, "|"), "minWidthMil=8") ||
		!strings.Contains(strings.Join(power.Members[0].Evidence, "|"), "lengthBudgetMil=10") ||
		!strings.Contains(strings.Join(power.Members[0].Evidence, "|"), "widthBudgetMil=9.84") ||
		!strings.Contains(strings.Join(power.Members[0].Evidence, "|"), "classification=declared-analog-sensitive") ||
		!strings.Contains(strings.Join(power.SourceRefs, "|"), "preSim.findings") {
		t.Fatalf("real medium member details=%+v", power.Members[0])
	}
	clock := deliveryTestRisk("PRESIM:critical-net-length:low", rep.Delivery.ResidualRisks)
	if clock == nil || clock.Count < 1 || len(clock.Members) == 0 ||
		!strings.Contains(clock.Members[0].Summary, "XTAL_CLK") {
		t.Fatalf("real low pre-sim risk=%+v findings=%+v", clock, rep.PreSim.Findings)
	}
	silk := deliveryTestRisk("DFM:WARN:silk-over-pad", rep.Delivery.ResidualRisks)
	if silk == nil || silk.Count != 2 || len(silk.Members) != 2 ||
		!strings.Contains(silk.Members[0].Summary, "silk text TEST overlaps pad R1.1") ||
		!strings.Contains(silk.Members[1].Summary, "silk text TEST2 overlaps pad R2.1") ||
		len(silk.Members[0].Evidence) != 0 ||
		!strings.Contains(strings.Join(silk.SourceRefs, "|"), "summary.warnings") {
		t.Fatalf("real silk WARN=%+v findings=%+v", silk, rep.Findings)
	}
	fid := deliveryTestRisk("DFM:INFO:fiducial-missing", rep.Delivery.ResidualRisks)
	if fid == nil || fid.Count != 1 || fid.Severity != deliverySeverityInfo ||
		!strings.Contains(fid.Summary, "fiducial") || fid.Confidence != "" {
		t.Fatalf("real fiducial INFO=%+v findings=%+v", fid, rep.Findings)
	}

	// Text rendering stays ordered and shows member distinctions for groups
	// with multiple findings while keeping generic boundary suggestion out.
	stdout.Reset()
	stderr.Reset()
	if err := runPcbCheckWithOptions(cfg, "w1", 3, nil, false, false, opts, &stdout, &stderr); err != nil {
		t.Fatalf("text pcb check: %v\nstderr=%s", err, stderr.String())
	}
	out := stdout.String()
	for _, marker := range []string{
		"Risk grade: L3", "L3 prototyping advice: ISSUED",
		"Delivery confidence: HIGH — ", "Residual risks (",
		"DFM:WARN:silk-over-pad ×2:", "members:",
		"silk text TEST overlaps pad R1.1", "silk text TEST2 overlaps pad R2.1",
		"fiducial-missing",
		"PRESIM:power-noise-risk:medium", "PRESIM:critical-net-length:low",
		"BOUNDARY:scope",
	} {
		if !strings.Contains(out, marker) {
			t.Fatalf("text output missing %q:\n%s", marker, out)
		}
	}
	if strings.Contains(out, "打样前按需补充") {
		t.Fatalf("text output should omit generic boundary suggestion:\n%s", out)
	}
}
