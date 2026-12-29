package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func riskTestDigest(c byte) string { return strings.Repeat(string(c), 64) }

func riskTestTarget() riskTarget {
	return riskTarget{
		ReloadID: newFixtureReloadID(), PouredDigest: riskTestDigest('c'), WindowID: "w1",
		Context: riskTargetContext{
			ProjectUUID:  "P1",
			DocumentUUID: "PCB1",
			DocumentType: "pcb",
			TabID:        "tab1",
		},
		SnapshotDigest: riskTestDigest('a'),
	}
}

func riskTestEvidenceJSON(t *testing.T, target riskTarget, passed bool, violations []drcFlatViolation) []byte {
	t.Helper()
	if violations == nil {
		violations = []drcFlatViolation{}
	}
	counts := map[string]int{}
	netSets := map[string]map[string]bool{}
	for _, v := range violations {
		counts[v.Rule]++
		if v.Net != "" {
			if netSets[v.Rule] == nil {
				netSets[v.Rule] = map[string]bool{}
			}
			netSets[v.Rule][v.Net] = true
		}
	}
	netCounts := map[string]int{}
	for rule, set := range netSets {
		netCounts[rule] = len(set)
	}
	report := map[string]any{
		"schemaVersion": 1,
		"reportKind":    "pcb-drc",
		"context": map[string]any{
			"projectUuid": target.Context.ProjectUUID, "projectName": "fixture",
			"documentUuid": target.Context.DocumentUUID, "documentType": target.Context.DocumentType, "tabId": target.Context.TabID,
		},
		"windowId": target.WindowID, "createdAt": time.Now().UTC().Format(time.RFC3339Nano),
		"passed": passed, "total": len(violations), "counts": counts, "netCounts": netCounts,
		"violations":   violations,
		"nativeResult": map[string]any{"passed": passed},
		"target":       target,
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func riskTestEvidenceMap(t *testing.T, target riskTarget, passed bool, violations []drcFlatViolation) map[string]any {
	t.Helper()
	raw := riskTestEvidenceJSON(t, target, passed, violations)
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func riskTestPreSim() *pcbPreSimReport {
	return &pcbPreSimReport{
		Enabled:  true,
		Findings: []pcbCheckFinding{{Severity: "medium", Confidence: "high"}}, Summary: pcbPreSimSummary{HighConfidence: 1},
		Blockers: []riskBlocker{},
	}
}

func TestParseDrcEvidenceValidation(t *testing.T) {
	target := riskTestTarget()
	violation := drcFlatViolation{Rule: "Clearance Error", Net: "N1"}
	base := func() map[string]any {
		return riskTestEvidenceMap(t, target, true, nil)
	}
	mutate := func(fn func(map[string]any)) []byte {
		m := base()
		fn(m)
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}

	// Valid passing and failing evidence.
	validRaw := mustJSON(t, base())
	if _, err := parseDrcEvidence(validRaw); err != nil {
		t.Fatalf("valid passing evidence rejected: %v", err)
	}
	// PowerShell 5 `>` writes UTF-16LE with BOM; editors may add a UTF-8 BOM.
	utf16LE := []byte{0xFF, 0xFE}
	for _, r := range string(validRaw) {
		utf16LE = append(utf16LE, byte(r), byte(r>>8))
	}
	for name, raw := range map[string][]byte{
		"utf8 bom": append([]byte{0xEF, 0xBB, 0xBF}, validRaw...),
		"utf16le":  utf16LE,
		"utf16be": append([]byte{0xFE, 0xFF}, func() []byte {
			b := []byte{}
			for _, r := range string(validRaw) {
				b = append(b, byte(r>>8), byte(r))
			}
			return b
		}()...),
	} {
		ev, err := parseDrcEvidence(raw)
		if err != nil {
			t.Errorf("%s valid evidence rejected: %v", name, err)
			continue
		}
		if ev.EvidenceSHA256 != sha256Hex(raw) {
			t.Errorf("%s evidence SHA256 must hash original file bytes", name)
		}
	}
	failed := riskTestEvidenceMap(t, target, false, []drcFlatViolation{violation})
	if _, err := parseDrcEvidence(mustJSON(t, failed)); err != nil {
		t.Fatalf("valid failing evidence rejected: %v", err)
	}
	zeroFailed := riskTestEvidenceMap(t, target, false, nil)
	ev, err := parseDrcEvidence(mustJSON(t, zeroFailed))
	if err != nil || ev.Passed || ev.Total != 0 {
		t.Fatalf("passed:false zero-violation evidence: ev=%+v err=%v", ev, err)
	}

	for name, raw := range map[string][]byte{
		"not object":               []byte(`[]`),
		"trailing data":            append(mustJSON(t, base()), []byte(` {}`)...),
		"missing reportKind":       mutate(func(m map[string]any) { delete(m, "reportKind") }),
		"wrong reportKind":         mutate(func(m map[string]any) { m["reportKind"] = "other" }),
		"missing schemaVersion":    mutate(func(m map[string]any) { delete(m, "schemaVersion") }),
		"wrong schemaVersion":      mutate(func(m map[string]any) { m["schemaVersion"] = 2 }),
		"passed missing":           mutate(func(m map[string]any) { delete(m, "passed") }),
		"passed null":              mutate(func(m map[string]any) { m["passed"] = nil }),
		"passed string":            mutate(func(m map[string]any) { m["passed"] = "true" }),
		"violations missing":       mutate(func(m map[string]any) { delete(m, "violations") }),
		"violations null":          mutate(func(m map[string]any) { m["violations"] = nil }),
		"violations empty rule":    mutate(func(m map[string]any) { m["violations"] = []any{map[string]any{"rule": ""}} }),
		"total mismatch":           mutate(func(m map[string]any) { m["total"] = 1 }),
		"counts mismatch":          mutate(func(m map[string]any) { m["counts"] = map[string]any{"Clearance Error": 1} }),
		"counts extra key":         mutate(func(m map[string]any) { m["counts"] = map[string]any{"Clearance Error": 0} }),
		"netCounts mismatch":       mutate(func(m map[string]any) { m["netCounts"] = map[string]any{"Clearance Error": 1} }),
		"nativeResult missing":     mutate(func(m map[string]any) { delete(m, "nativeResult") }),
		"nativeResult mismatch":    mutate(func(m map[string]any) { m["nativeResult"] = map[string]any{"passed": false} }),
		"nativeResult null passed": mutate(func(m map[string]any) { m["nativeResult"] = map[string]any{"passed": nil} }),
		"target missing":           mutate(func(m map[string]any) { delete(m, "target") }),
		"targetError present":      mutate(func(m map[string]any) { m["targetError"] = "snapshot failed" }),
		"target digest invalid":    mutate(func(m map[string]any) { m["target"].(map[string]any)["snapshotDigest"] = "abc" }),
		"target documentType": mutate(func(m map[string]any) {
			m["target"].(map[string]any)["context"].(map[string]any)["documentType"] = "schematic"
		}),
		"top windowId mismatch":  mutate(func(m map[string]any) { m["windowId"] = "other" }),
		"top context mismatch":   mutate(func(m map[string]any) { m["context"].(map[string]any)["documentUuid"] = "other" }),
		"createdAt invalid":      mutate(func(m map[string]any) { m["createdAt"] = "yesterday" }),
		"createdAt missing":      mutate(func(m map[string]any) { delete(m, "createdAt") }),
		"passed true with total": mutate(func(m map[string]any) { m["total"] = 1 }),
		"passed true with violation": mutate(func(m map[string]any) {
			v := []any{map[string]any{"rule": "Clearance Error", "net": "N1"}}
			m["violations"], m["total"], m["counts"], m["netCounts"] = v, 1, map[string]any{"Clearance Error": 1}, map[string]any{"Clearance Error": 1}
		}),
	} {
		if _, err := parseDrcEvidence(raw); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestRiskGradeTruthTable(t *testing.T) {
	target := riskTestTarget()
	validPass := func() *drcEvidence {
		ev, err := parseDrcEvidence(riskTestEvidenceJSON(t, target, true, nil))
		if err != nil {
			t.Fatal(err)
		}
		return ev
	}
	validFail := func() *drcEvidence {
		ev, err := parseDrcEvidence(riskTestEvidenceJSON(t, target, false, []drcFlatViolation{{Rule: "Clearance Error", Net: "N1"}}))
		if err != nil {
			t.Fatal(err)
		}
		return ev
	}
	base := func() riskGradeInput {
		return riskGradeInput{Evidence: validPass(), Target: &target, PreSim: riskTestPreSim()}
	}

	t.Run("L3 pass", func(t *testing.T) {
		g := evaluateRiskGrade(base())
		if g.HighestLevel != "L3" || g.Levels.L1.Status != "pass" || g.Levels.L2.Status != "pass" ||
			g.Levels.L3.Status != "issued" || !g.Levels.L3.Recommended || g.Levels.L3.Disclaimer != pcbRiskDisclaimer ||
			!g.DfmGate.PassedForL3 || len(g.Blockers) != 0 {
			t.Fatalf("grade=%+v", g)
		}
	})

	t.Run("L1 fail keeps L2 diagnostics and blockers", func(t *testing.T) {
		in := base()
		in.Evidence = validFail()
		in.PreSim.Blockers = []riskBlocker{{Code: riskBlockerPresimDeclaredConstraintsUnavailable, Message: "constraints"}}
		g := evaluateRiskGrade(in)
		if g.HighestLevel != "none" || g.Levels.L1.Status != "fail" || g.Levels.L2.Status != "not_evaluated" {
			t.Fatalf("grade=%+v", g)
		}
		if !g.Levels.L2.PreSim.Run || g.Levels.L2.PreSim.MediumRisk != 1 || len(g.Levels.L2.Blockers) != 1 ||
			g.Levels.L2.Blockers[0].Code != riskBlockerPresimDeclaredConstraintsUnavailable {
			t.Fatalf("L2 diagnostics lost: %+v", g.Levels.L2)
		}
		if len(g.Levels.L3.Blockers) == 0 || g.Levels.L3.Status != "not_issued" {
			t.Fatalf("L3=%+v", g.Levels.L3)
		}
		if b := findRiskBlocker(g.Levels.L1.Blockers, riskBlockerL1Failed); b == nil || !strings.Contains(b.Message, "1 violation") {
			t.Fatalf("L1 blockers=%+v", g.Levels.L1.Blockers)
		}
	})

	t.Run("no evidence", func(t *testing.T) {
		in := base()
		in.Evidence = nil
		g := evaluateRiskGrade(in)
		if g.HighestLevel != "unverified" || g.Levels.L1.Status != "not_evaluated" || g.Levels.L2.Status != "not_evaluated" ||
			findRiskBlocker(g.Levels.L1.Blockers, riskBlockerL1NotEvaluated) == nil || g.Levels.L3.Status != "not_issued" {
			t.Fatalf("grade=%+v", g)
		}
	})

	t.Run("target mismatch", func(t *testing.T) {
		in := base()
		other := target
		other.SnapshotDigest = riskTestDigest('b')
		in.Target = &other
		g := evaluateRiskGrade(in)
		if g.HighestLevel != "unverified" || g.Levels.L1.Status != "not_evaluated" || g.Levels.L1.Evidence == nil ||
			g.Levels.L1.Evidence.TargetMatched || findRiskBlocker(g.Levels.L1.Blockers, riskBlockerL1TargetMismatch) == nil ||
			g.Levels.L3.Status != "not_issued" {
			t.Fatalf("grade=%+v", g)
		}
	})

	t.Run("target unstable", func(t *testing.T) {
		in := base()
		in.Target = nil
		in.TargetStabilityError = "board target drifted"
		g := evaluateRiskGrade(in)
		if g.HighestLevel != "unverified" || g.Levels.L1.Status != "not_evaluated" ||
			findRiskBlocker(g.Levels.L1.Blockers, riskBlockerCheckTargetUnstable) == nil {
			t.Fatalf("grade=%+v", g)
		}
	})

	t.Run("high pre-sim finding", func(t *testing.T) {
		in := base()
		in.PreSim.Findings = append(in.PreSim.Findings, pcbCheckFinding{Severity: "high", Confidence: "medium"})
		g := evaluateRiskGrade(in)
		if g.HighestLevel != "L1" || g.Levels.L2.Status != "fail" ||
			findRiskBlocker(g.Levels.L2.Blockers, riskBlockerPresimHighRisk) == nil {
			t.Fatalf("grade=%+v", g)
		}
	})

	t.Run("pre-sim disabled", func(t *testing.T) {
		in := base()
		in.DisablePreSim = true
		in.PreSim = nil
		g := evaluateRiskGrade(in)
		if g.HighestLevel != "L1" || g.Levels.L2.Status != "not_run" || g.Levels.L2.PreSim.Run ||
			findRiskBlocker(g.Levels.L2.Blockers, riskBlockerPresimDisabled) == nil {
			t.Fatalf("grade=%+v", g)
		}
		// L1 not pass still reports not_evaluated while keeping the blocker.
		in.Evidence = nil
		g = evaluateRiskGrade(in)
		if g.Levels.L2.Status != "not_evaluated" || findRiskBlocker(g.Levels.L2.Blockers, riskBlockerPresimDisabled) == nil {
			t.Fatalf("L1-gated L2=%+v", g.Levels.L2)
		}
	})

	t.Run("disabled rules and presim blocker", func(t *testing.T) {
		in := base()
		in.PreSim.DisabledRules = []string{"thermal-risk"}
		g := evaluateRiskGrade(in)
		if g.Levels.L2.Status != "incomplete" || g.HighestLevel != "L1" ||
			findRiskBlocker(g.Levels.L2.Blockers, riskBlockerPresimRulesDisabled) == nil {
			t.Fatalf("grade=%+v", g)
		}
		in = base()
		in.PreSim.Blockers = []riskBlocker{{Code: riskBlockerPresimStackupUnverified, Message: "stackup"}}
		g = evaluateRiskGrade(in)
		if g.Levels.L2.Status != "incomplete" || findRiskBlocker(g.Levels.L2.Blockers, riskBlockerPresimStackupUnverified) == nil {
			t.Fatalf("grade=%+v", g)
		}
	})

	t.Run("DFM gate", func(t *testing.T) {
		// Warnings alone do not block L3.
		in := base()
		in.Summary.Warnings = 2
		g := evaluateRiskGrade(in)
		if g.HighestLevel != "L3" || g.DfmGate.Warnings != 2 || g.DfmGate.Errors != 0 || !g.DfmGate.PassedForL3 {
			t.Fatalf("warnings gate=%+v", g)
		}
		// Errors block L3 but keep L2 pass and highest L2.
		in = base()
		in.Summary.Errors = 2
		in.Summary.Omitted = 1
		g = evaluateRiskGrade(in)
		if g.HighestLevel != "L2" || g.Levels.L2.Status != "pass" || g.Levels.L3.Status != "not_issued" ||
			g.DfmGate.PassedForL3 || g.DfmGate.Errors != 2 || g.DfmGate.Omitted != 1 ||
			findRiskBlocker(g.Levels.L3.Blockers, riskBlockerDfmErrorFindings) == nil {
			t.Fatalf("errors gate=%+v", g)
		}
		// Structured coverage blocker makes dfmGate incomplete with stable codes.
		in = base()
		in.DfmBlockers = []riskBlocker{{Code: riskBlockerDfmSilkUnavailable, Message: "silk"}}
		g = evaluateRiskGrade(in)
		if g.HighestLevel != "L2" || g.DfmGate.Incomplete != true || g.DfmGate.PassedForL3 ||
			len(g.DfmGate.Blockers) != 1 || g.DfmGate.Blockers[0].Code != riskBlockerDfmSilkUnavailable ||
			findRiskBlocker(g.Levels.L3.Blockers, riskBlockerDfmIncomplete) == nil ||
			findRiskBlocker(g.Levels.L3.Blockers, riskBlockerDfmSilkUnavailable) == nil {
			t.Fatalf("incomplete gate=%+v", g)
		}
		// Existing rep.Incomplete with no structured blocker still blocks L3.
		in = base()
		in.Incomplete = true
		g = evaluateRiskGrade(in)
		if g.DfmGate.Incomplete != true || g.HighestLevel != "L2" ||
			findRiskBlocker(g.Levels.L3.Blockers, riskBlockerDfmIncomplete) == nil {
			t.Fatalf("legacy incomplete=%+v", g)
		}
	})
}

func TestPresimBlockersAndH2Geometry(t *testing.T) {
	in := presimTestInput()
	in.DeclaredConstraintsKnown = false
	rep := buildPcbPreSimReport(in)
	if findRiskBlocker(rep.Blockers, riskBlockerPresimDeclaredConstraintsUnavailable) == nil {
		t.Fatalf("missing constraints blocker: %+v", rep.Blockers)
	}

	in = presimTestInput()
	in.Report = pcbBoardReport{Limitations: []string{
		"pcb.report unavailable: boom — net lengths / diff-pair skew fall back to summed track lengths",
		"pcb.report netsError: partial",
	}}
	rep = buildPcbPreSimReport(in)
	if findRiskBlocker(rep.Blockers, riskBlockerPresimReportUnavailable) == nil ||
		findRiskBlocker(rep.Blockers, riskBlockerPresimReportPartial) == nil {
		t.Fatalf("report blockers missing: %+v", rep.Blockers)
	}

	in = presimTestInput()
	in.PoursKnown = false
	in.Stackup = pcbStackupInfo{OrderKnown: false}
	rep = buildPcbPreSimReport(in)
	if findRiskBlocker(rep.Blockers, riskBlockerPresimPourPlaneInventoryUnavailable) == nil ||
		findRiskBlocker(rep.Blockers, riskBlockerPresimStackupUnverified) == nil {
		t.Fatalf("pour/stackup blockers missing: %+v", rep.Blockers)
	}

	in = presimTestInput()
	in.Stackup = pcbStackupInfo{Order: []int{1, 15, 16, 2}, OrderKnown: true}
	in.Planes = []pcbPlaneLayer{{Layer: 15}}
	rep = buildPcbPreSimReport(in)
	if findRiskBlocker(rep.Blockers, riskBlockerPresimBlindPlaneUnjudged) == nil {
		t.Fatalf("blind plane blocker missing: %+v", rep.Blockers)
	}

	in = presimTestInput()
	in.Config.DisabledRules = []string{"thermal-risk"}
	rep = buildPcbPreSimReport(in)
	if findRiskBlocker(rep.Blockers, riskBlockerPresimRulesDisabled) == nil {
		t.Fatalf("disabled rules blocker missing: %+v", rep.Blockers)
	}

	// Non-blocking diagnostic limitations stay limitations only.
	in = presimTestInput()
	cfg := defaultPcbPreSimConfig()
	cfg.NetDeclarations = map[string]pcbPreSimNetDecl{"TYPO_NET": {Type: "clock", MaxLengthMil: 100}}
	in.Config = cfg
	in.PoursKnown = true
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	rep = buildPcbPreSimReport(in)
	if len(rep.Blockers) != 0 || len(rep.Limitations) == 0 {
		t.Fatalf("non-blocking limitation became blocker: blockers=%+v lims=%v", rep.Blockers, rep.Limitations)
	}

	// H2: inventory missing, capture failed, arcs unavailable.
	cov := pcbGeometryCoverage{ComponentsInventoryKnown: true, PadsInventoryKnown: false, MissingPadInventoryComponents: []string{"U1"}}
	in = presimTestInput()
	in.Coverage = &cov
	rep = buildPcbPreSimReport(in)
	if findRiskBlocker(rep.Blockers, riskBlockerPresimPadInventoryIncomplete) == nil {
		t.Fatalf("pad inventory blocker missing: %+v", rep.Blockers)
	}

	cov = pcbGeometryCoverage{ComponentsInventoryKnown: true, PadsInventoryKnown: true, TotalPads: 1,
		UnverifiedPads: []pcbUnverifiedPad{{Designator: "U1", PadNumber: "1", Reason: "shape capture failed", CaptureFailed: true}}}
	in = presimTestInput()
	in.Coverage = &cov
	in.ArcsUnavailable = true
	in.ArcsError = "arcs capture failed"
	rep = buildPcbPreSimReport(in)
	if findRiskBlocker(rep.Blockers, riskBlockerPresimPadCaptureIncomplete) == nil ||
		findRiskBlocker(rep.Blockers, riskBlockerPresimArcsUnavailable) == nil {
		t.Fatalf("capture/arcs blockers missing: %+v", rep.Blockers)
	}

	// Shape precision degradation alone does not block L2 (it blocks L3 via DFM).
	cov = pcbGeometryCoverage{ComponentsInventoryKnown: true, PadsInventoryKnown: true, TotalPads: 1,
		UnsupportedGeometryPads: 1,
		UnverifiedPads:          []pcbUnverifiedPad{{Designator: "U1", PadNumber: "1", Status: "unsupported", Reason: "unsupported pad shape"}}}
	in = presimTestInput()
	in.Pads = []pcbPadP{{Designator: "U1", Number: "1", Net: "N1", Layer: 1}}
	in.Stackup = pcbStackupInfo{Order: []int{1, 2}, OrderKnown: true}
	in.Coverage = &cov
	rep = buildPcbPreSimReport(in)
	if len(rep.Blockers) != 0 {
		t.Fatalf("shape-only precision degradation must not block L2: %+v", rep.Blockers)
	}
}

func TestPcbCheckRiskGradeIntegration(t *testing.T) {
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
	other := *target
	other.SnapshotDigest = riskTestDigest('b')
	mismatchPath := writeEvidence("mismatch.json", riskTestEvidenceJSON(t, other, true, nil))

	run := func(path string) *pcbCheckReport {
		var stdout, stderr bytes.Buffer
		if err := runPcbCheckWithOptions(cfg, "w1", 3, nil, false, true, pcbCheckOptions{DrcEvidencePath: path}, &stdout, &stderr); err != nil {
			t.Fatalf("pcb check with %s: %v", filepath.Base(path), err)
		}
		var rep pcbCheckReport
		if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
			t.Fatalf("decode report: %v\n%s", err, stdout.String())
		}
		return &rep
	}

	rep := run(passPath)
	if rep.Target == nil || rep.Target.SnapshotDigest != target.SnapshotDigest || rep.RiskGrade == nil {
		t.Fatalf("target/riskGrade missing: %+v", rep)
	}
	if rep.RiskGrade.HighestLevel != "L3" || rep.RiskGrade.Levels.L1.Status != "pass" ||
		rep.RiskGrade.Levels.L2.Status != "pass" || rep.RiskGrade.Levels.L3.Status != "issued" ||
		rep.RiskGrade.Levels.L3.Disclaimer != pcbRiskDisclaimer || !rep.RiskGrade.DfmGate.PassedForL3 {
		t.Fatalf("expected L3: grade=%+v dfm=%+v preSim=%+v", rep.RiskGrade, rep.RiskGrade.DfmGate, rep.PreSim)
	}

	routingPath := writeEvidence("routing.json", mustJSON(t, map[string]any{"schemaVersion": 1, "reportKind": "pcb-routing", "target": target, "checks": []routingCheck{{Kind: "ground", Status: "fail", Detail: "plane cut"}}}))
	var buf bytes.Buffer
	if err := runPcbCheckWithOptions(cfg, "w1", 3, nil, false, true, pcbCheckOptions{DrcEvidencePath: passPath, RoutingEvidencePath: routingPath}, &buf, &buf); err != nil {
		t.Fatal(err)
	}
	var veto pcbCheckReport
	if err := json.Unmarshal(buf.Bytes(), &veto); err != nil || veto.RiskGrade == nil || veto.RiskGrade.HighestLevel != "L1" || veto.RiskGrade.Levels.L3.Recommended {
		t.Fatalf("expected routing veto: %v %s", err, buf.String())
	}
	rep = run(failPath)
	if rep.RiskGrade.HighestLevel != "none" || rep.RiskGrade.Levels.L1.Status != "fail" ||
		rep.RiskGrade.Levels.L2.Status != "not_evaluated" || !rep.RiskGrade.Levels.L2.PreSim.Run ||
		rep.RiskGrade.Levels.L3.Status != "not_issued" {
		t.Fatalf("expected L1 fail with L2 diagnostics: %+v", rep.RiskGrade)
	}

	rep = run(mismatchPath)
	if rep.RiskGrade.HighestLevel != "unverified" || rep.RiskGrade.Levels.L1.Status != "not_evaluated" ||
		rep.RiskGrade.Levels.L1.Evidence == nil || rep.RiskGrade.Levels.L1.Evidence.TargetMatched ||
		findRiskBlocker(rep.RiskGrade.Levels.L1.Blockers, riskBlockerL1TargetMismatch) == nil ||
		rep.RiskGrade.Levels.L3.Status != "not_issued" {
		t.Fatalf("expected target mismatch rejection: %+v", rep.RiskGrade)
	}

	// Text rendering keeps the fixed three-line block before details and the
	// disclaimer verbatim.
	var text bytes.Buffer
	renderPcbCheckReport(*rep, &text)
	out := text.String()
	if !strings.Contains(out, "Risk grade: UNVERIFIED") ||
		!strings.Contains(out, "L1 DRC pass: NOT EVALUATED") ||
		!strings.Contains(out, "L2 heuristic/pre-sim risk pass (no high-risk): NOT EVALUATED") ||
		!strings.Contains(out, "L3 prototyping advice: NOT ISSUED") {
		t.Fatalf("risk block missing:\n%s", out)
	}
}

func TestGatherDFMCoverageBlockersOnSkipBranches(t *testing.T) {
	failAction := func(target string) func(string, int, map[string]any) {
		return func(action string, _ int, response map[string]any) {
			if action != target {
				return
			}
			response["ok"] = false
			response["error"] = map[string]any{"code": "INJECTED", "message": "injected failure for " + target}
			delete(response, "result")
		}
	}
	cases := []struct {
		name         string
		wantCode     string
		hook         func(string, int, map[string]any)
		mutate       func(map[string]map[string]any)
		wantAlsoCode string
	}{
		{
			name: "geometry coverage", wantCode: riskBlockerDfmGeometryCoverage,
			mutate: func(results map[string]map[string]any) { results["pcb.components.list"] = map[string]any{} },
		},
		{
			name: "arcs unavailable", wantCode: riskBlockerDfmArcsUnavailable,
			mutate: func(results map[string]map[string]any) {
				results["pcb.line.list"]["arcsAvailable"] = false
			},
		},
		{
			name: "silk unavailable", wantCode: riskBlockerDfmSilkUnavailable,
			hook: failAction("pcb.silk.list"),
		},
		{
			name: "constraints unavailable", wantCode: riskBlockerDfmConstraintsUnavailable,
			hook: failAction("pcb.constraint.list"),
		},
		{
			name: "slot data unavailable", wantCode: riskBlockerDfmSlotDataUnavailable,
			hook: failAction("pcb.fill.list"),
		},
		{
			name: "outline unavailable", wantCode: riskBlockerDfmOutlineUnavailable,
			hook: failAction("pcb.outline.get"),
		},
		{
			name: "zone unavailable", wantCode: riskBlockerDfmZoneCheckUnavailable,
			hook: failAction("project.current"),
		},
		{
			name: "connector snapshot unavailable", wantCode: riskBlockerDfmConnectorUnavailable,
			// Call 2 of pcb.outline.get is the connector snapshot's identity read;
			// returning a different window makes pcbCaptureEvidence reject it.
			hook: func(action string, call int, response map[string]any) {
				if action == "pcb.outline.get" && call == 2 {
					response["windowId"] = "other-window"
				}
			},
		},
		{
			name: "antenna context unavailable", wantCode: riskBlockerDfmAntennaIncomplete,
			wantAlsoCode: riskBlockerDfmStackupUnavailable,
			hook:         failAction("pcb.layers.list"),
			mutate: func(results map[string]map[string]any) {
				comps := results["pcb.components.list"]["components"].([]any)
				comps = append(comps, map[string]any{
					"primitiveId": "a1", "designator": "AE1", "name": "ESP32-S3-WROOM-1", "layer": 1, "x": 0, "y": 0, "rotation": 0,
					"bbox": map[string]any{"minX": 0, "minY": 0, "maxX": 100, "maxY": 200},
					"pads": []any{map[string]any{"primitiveId": "ap1", "padNumber": "1", "net": "GND", "layer": 12, "x": 10, "y": 10, "shape": []any{"ELLIPSE", 10, 10}, "rotation": 0, "width": 10, "height": 10}},
				})
				results["pcb.components.list"]["components"] = comps
			},
		},
		{
			name: "pour inventory unavailable", wantCode: riskBlockerDfmPourInventory,
			hook: failAction("pcb.pour.list"),
		},
		{
			name: "stackup unavailable", wantCode: riskBlockerDfmStackupUnavailable,
			hook: failAction("pcb.layers.list"),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mutate []func(map[string]map[string]any)
			if tc.mutate != nil {
				mutate = append(mutate, tc.mutate)
			}
			cfg := newClearanceCheckFixtureWithHook(t, 20, tc.hook, mutate...)
			var stderr bytes.Buffer
			rep, err := gatherPcbCheckReport(cfg, "w1", 3, nil, &stderr)
			if err != nil {
				t.Fatalf("gather: %v\nstderr=%s", err, stderr.String())
			}
			if findRiskBlocker(rep.dfmBlockers, tc.wantCode) == nil {
				t.Fatalf("missing %s; blockers=%+v", tc.wantCode, rep.dfmBlockers)
			}
			if tc.wantAlsoCode != "" && findRiskBlocker(rep.dfmBlockers, tc.wantAlsoCode) == nil {
				t.Fatalf("missing %s; blockers=%+v", tc.wantAlsoCode, rep.dfmBlockers)
			}
		})
	}
}

func TestGatherH2GeometryBlockersIntegration(t *testing.T) {
	// Missing components inventory reaches both DFM coverage and L2 pad inventory.
	cfg := newClearanceCheckFixture(t, 20, func(results map[string]map[string]any) {
		results["pcb.components.list"] = map[string]any{}
	})
	var stderr bytes.Buffer
	rep, err := gatherPcbCheckReportWithOptions(cfg, "w1", 3, nil, &stderr, pcbCheckOptions{})
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	if rep.PreSim == nil || findRiskBlocker(rep.PreSim.Blockers, riskBlockerPresimPadInventoryIncomplete) == nil {
		t.Fatalf("missing H2 pad inventory blocker: %+v", rep.PreSim)
	}
	if findRiskBlocker(rep.dfmBlockers, riskBlockerDfmGeometryCoverage) == nil {
		t.Fatalf("missing DFM geometry blocker: %+v", rep.dfmBlockers)
	}

	// Arc inventory failure reaches both DFM and L2.
	cfg = newClearanceCheckFixture(t, 20, func(results map[string]map[string]any) {
		results["pcb.line.list"]["arcsAvailable"] = false
	})
	stderr.Reset()
	rep, err = gatherPcbCheckReportWithOptions(cfg, "w1", 3, nil, &stderr, pcbCheckOptions{})
	if err != nil {
		t.Fatalf("gather arcs: %v", err)
	}
	if rep.PreSim == nil || findRiskBlocker(rep.PreSim.Blockers, riskBlockerPresimArcsUnavailable) == nil {
		t.Fatalf("missing H2 arcs blocker: %+v", rep.PreSim)
	}
}

func TestPcbCheckTargetDriftAndCaptureMismatchAreUnstable(t *testing.T) {
	// Pre/post snapshot drift: corrupt the post-check footprint-holes identity.
	cfg := newClearanceCheckFixtureWithHook(t, 20, func(action string, call int, response map[string]any) {
		if action == "pcb.footprint.holes" && call == 2 {
			response["windowId"] = "other-window"
		}
	}, func(results map[string]map[string]any) {
		results["pcb.layers.list"] = map[string]any{
			"copperLayerCount": 2,
			"layers": []any{
				map[string]any{"id": 1, "name": "TopLayer", "type": "SIGNAL"},
				map[string]any{"id": 2, "name": "BottomLayer", "type": "SIGNAL"},
			},
		}
	})
	var stdout, stderr bytes.Buffer
	if err := runPcbCheckWithOptions(cfg, "w1", 3, nil, false, true, pcbCheckOptions{}, &stdout, &stderr); err != nil {
		t.Fatalf("check with target drift: %v", err)
	}
	var rep pcbCheckReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Target != nil || rep.RiskGrade == nil || findRiskBlocker(rep.RiskGrade.Levels.L1.Blockers, riskBlockerCheckTargetUnstable) == nil ||
		rep.RiskGrade.HighestLevel != "unverified" {
		t.Fatalf("drift not reported as unstable: target=%+v grade=%+v", rep.Target, rep.RiskGrade)
	}

	// Gather capture identity mismatch with stable pre/post snapshots:
	// pcb.silk.list call 2 is inside gather (call 1 is pre-snapshot, call 3 is post-snapshot).
	cfg = newClearanceCheckFixtureWithHook(t, 20, func(action string, call int, response map[string]any) {
		if action == "pcb.silk.list" && call == 2 {
			response["context"] = map[string]any{"projectUuid": "project", "projectName": "fixture", "documentUuid": "other-board", "documentType": "pcb", "tabId": "tab"}
		}
	}, func(results map[string]map[string]any) {
		results["pcb.layers.list"] = map[string]any{
			"copperLayerCount": 2,
			"layers": []any{
				map[string]any{"id": 1, "name": "TopLayer", "type": "SIGNAL"},
				map[string]any{"id": 2, "name": "BottomLayer", "type": "SIGNAL"},
			},
		}
	})
	stdout.Reset()
	stderr.Reset()
	if err := runPcbCheckWithOptions(cfg, "w1", 3, nil, false, true, pcbCheckOptions{}, &stdout, &stderr); err != nil {
		t.Fatalf("check with capture mismatch: %v", err)
	}
	rep = pcbCheckReport{}
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Target != nil || rep.RiskGrade == nil || findRiskBlocker(rep.RiskGrade.Levels.L1.Blockers, riskBlockerCheckTargetUnstable) == nil {
		t.Fatalf("capture mismatch not reported as unstable: target=%+v grade=%+v", rep.Target, rep.RiskGrade)
	}
}

func TestPcbCheckDrcEvidenceHardErrors(t *testing.T) {
	cfg := newClearanceCheckFixture(t, 20)
	dir := t.TempDir()
	for name, content := range map[string]string{
		"missing.json":    "",
		"bad-json.json":   "{not json",
		"wrong-kind.json": `{"reportKind":"other","schemaVersion":1}`,
	} {
		path := filepath.Join(dir, name)
		if name == "missing.json" {
			path = filepath.Join(dir, "does-not-exist.json")
		} else if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		err := runPcbCheckWithOptions(cfg, "w1", 3, nil, false, true, pcbCheckOptions{DrcEvidencePath: path}, &stdout, &stderr)
		if err == nil {
			t.Errorf("%s: malformed drc evidence accepted; stdout=%s", name, stdout.String())
		}
		if stdout.Len() != 0 {
			t.Errorf("%s: report emitted despite hard evidence error: %s", name, stdout.String())
		}
	}
}

func TestPcbCheckDFMCoverageBlockerDoesNotRewriteLegacyPassed(t *testing.T) {
	cfg := newClearanceCheckFixture(t, 20, func(results map[string]map[string]any) {
		// Invalid silk inventory: silk-flipped check is skipped.
		results["pcb.silk.list"] = map[string]any{}
	})
	var stderr bytes.Buffer
	rep, err := gatherPcbCheckReport(cfg, "w1", 3, nil, &stderr)
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	if findRiskBlocker(rep.dfmBlockers, riskBlockerDfmSilkUnavailable) == nil {
		t.Fatalf("missing DFM silk blocker: %+v", rep.dfmBlockers)
	}
	if !rep.Passed || rep.Incomplete {
		t.Fatalf("legacy passed/incomplete semantics changed: passed=%v incomplete=%v", rep.Passed, rep.Incomplete)
	}
	// The evaluator turns that structured blocker into dfmGate incomplete /
	// passedForL3=false without touching passed/--strict.
	target := riskTestTarget()
	grade := evaluateRiskGrade(riskGradeInput{
		Evidence:    &drcEvidence{CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Passed: true, Target: target, EvidenceSHA256: riskTestDigest('a')},
		Target:      &target,
		PreSim:      riskTestPreSim(),
		DfmBlockers: rep.dfmBlockers,
		Summary:     rep.Summary,
		Incomplete:  rep.Incomplete,
	})
	if grade.DfmGate.Incomplete != true || grade.DfmGate.PassedForL3 || grade.HighestLevel != "L2" ||
		findRiskBlocker(grade.Levels.L3.Blockers, riskBlockerDfmSilkUnavailable) == nil {
		t.Fatalf("grade=%+v", grade)
	}
}

func newFixtureReloadID() string { return time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano) }

func TestRiskFreshnessAndPouredGeometry(t *testing.T) {
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	ev := &drcEvidence{Target: riskTarget{ReloadID: now.Add(-time.Minute).Format(time.RFC3339Nano)}, CreatedAt: now.Format(time.RFC3339Nano)}
	if !freshRiskEvidence(ev, now) || freshRiskEvidence(ev, now.Add(11*time.Minute)) || freshRiskEvidence(ev, now.Add(-time.Second)) {
		t.Fatal("freshness window")
	}
	ev.CreatedAt = now.Add(-2 * time.Minute).Format(time.RFC3339Nano)
	if freshRiskEvidence(ev, now) {
		t.Fatal("accepted pre-reload report")
	}
	fill := map[string]any{"id": "1", "source": []any{0, 0, 1, 2}, "lineWidth": 1}
	c := &boardCopperSnapshot{Availability: map[string]string{"poured": "available"}, Poured: []any{map[string]any{"fills": []any{fill}}}}
	digest := func() string {
		d, e := riskPouredDigest(c)
		if e != nil {
			t.Fatal(e)
		}
		return d
	}
	first := digest()
	fill["id"] = "2"
	if digest() != first || fill["id"] != "2" {
		t.Fatal("fill ID changed geometry or digest mutated capture")
	}
	fill["source"] = []any{0, 0, 1, 3}
	if digest() == first {
		t.Fatal("accepted changed copper")
	}
	delete(fill, "source")
	if _, err := riskPouredDigest(c); err == nil {
		t.Fatal("accepted missing geometry")
	}
}

func TestRiskRoutingVeto(t *testing.T) {
	target := riskTestTarget()
	ev := &drcEvidence{Passed: true, Target: target, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	in := riskGradeInput{Evidence: ev, Target: &target, PreSim: riskTestPreSim()}
	for _, k := range []string{"ground", "crossLayer", "critical", "returnPath"} {
		for _, s := range []string{"pass", "fail", "incomplete", "unknown"} {
			raw := mustJSON(t, map[string]any{"schemaVersion": 1, "reportKind": "pcb-routing", "target": target, "checks": []routingCheck{{Kind: k, Status: s, Detail: "fixture"}}})
			e, err := parseRoutingEvidence(raw)
			if s == "unknown" {
				if err == nil {
					t.Fatal("accepted unknown")
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			in.Routing = e
			g := evaluateRiskGrade(in)
			if g.Levels.L2.Status != s || g.Levels.L3.Recommended != (s == "pass") {
				t.Fatalf("%s %s: %+v", k, s, g)
			}
			e.Target.PouredDigest = riskTestDigest('d')
			if evaluateRiskGrade(in).Levels.L3.Recommended {
				t.Fatal("accepted mismatched topology")
			}
		}
	}
	in.Routing = nil
	ev.Target.ReloadID = time.Now().UTC().Format(time.RFC3339Nano)
	if evaluateRiskGrade(in).HighestLevel != "unverified" {
		t.Fatal("accepted different reload")
	}
}

func TestRiskSeverityIndependentOfConfidence(t *testing.T) {
	for _, tc := range []struct{ kind, source, conf, want string }{
		{"return-path-risk", "geometry", "medium", "high"},
		{"power-noise-risk", "declared", "high", "medium"},
		{"critical-net-length", "name-heuristic", "low", "low"},
	} {
		f := presimFinding(tc.kind, "", "", "", "", tc.source, tc.conf, nil)
		if f.Severity != tc.want || f.Confidence != tc.conf {
			t.Fatalf("%+v", f)
		}
	}
}
