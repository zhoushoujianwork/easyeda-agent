package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/internal/failureguide"
	"github.com/zhoushoujianwork/easyeda-agent/internal/protocol"
)

func runWithDaemon(t *testing.T, body string, args ...string) (int, string, string) {
	t.Helper()
	cfg, cleanup := errorDaemon(t, body)
	defer cleanup()
	var stdout, stderr bytes.Buffer
	full := append([]string{"--host", cfg.host, "--ports", cfg.ports}, args...)
	code := Run(full, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestDaemonFailureWithoutDiagnosisGetsCLIFallbackBlock(t *testing.T) {
	body := `{"ok":false,"error":{"code":"STALE_WINDOW","message":"window \"old\" is not connected, but 1 connector window(s) ARE","detail":"Connected now: live"}}`
	code, stdout, stderr := runWithDaemon(t, body, "call", "schematic.components.list")
	if code == 0 {
		t.Fatalf("expected failure exit, stdout=%s stderr=%s", stdout, stderr)
	}
	if strings.Contains(stdout, `"diagnosis"`) {
		t.Fatalf("old daemon response must remain unchanged on stdout: %s", stdout)
	}
	for _, want := range []string{
		"最可能原因（已证实）",
		"建议下一步",
		"人工介入点：条件触发",
		"STALE_WINDOW",
		"easyeda health",
		"--window",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr)
		}
	}
}

func TestDaemonDiagnosisIsPreferredAndRendered(t *testing.T) {
	d := failureguide.Diagnose(failureguide.Input{
		Action:  "pcb.components.list",
		Code:    "NO_CONNECTOR",
		Message: "no connected window",
	})
	bodyBytes, err := json.Marshal(map[string]any{
		"ok":        false,
		"error":     map[string]any{"code": "NO_CONNECTOR", "message": "no connected window"},
		"diagnosis": d,
	})
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	code, stdout, stderr := runWithDaemon(t, string(bodyBytes), "call", "pcb.components.list")
	if code == 0 {
		t.Fatalf("expected failure exit")
	}
	if !strings.Contains(stdout, `"diagnosis"`) || !strings.Contains(stdout, `"ruleId":"target.no-connector"`) {
		t.Fatalf("daemon diagnosis missing from JSON stdout: %s", stdout)
	}
	if !strings.Contains(stderr, d.Cause.Summary) {
		t.Fatalf("stderr did not render daemon diagnosis %q:\n%s", d.Cause.Summary, stderr)
	}
	if strings.Contains(stderr, "现有证据不足以判断最可能原因") {
		t.Fatalf("CLI replaced a supplied daemon diagnosis with its fallback:\n%s", stderr)
	}
}

func TestInvalidDaemonDiagnosisFallsBackToLocalRules(t *testing.T) {
	bad := map[string]any{
		"schemaVersion": 99,
		"ruleId":        "future.invalid",
		"category":      "environment",
		"cause": map[string]any{
			"summary":    "UNSUPPORTED FUTURE DIAGNOSIS",
			"confidence": "confirmed",
			"evidence":   []any{map[string]any{"source": "future", "text": "should not render"}},
		},
		"nextActions":       []any{map[string]any{"kind": "wait", "instruction": "wait"}},
		"humanIntervention": map[string]any{"need": "none"},
	}
	bodyBytes, err := json.Marshal(map[string]any{
		"ok":        false,
		"error":     map[string]any{"code": "STALE_WINDOW", "message": `window "old" is not connected, but 1 connector window(s) ARE`},
		"diagnosis": bad,
	})
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	code, stdout, stderr := runWithDaemon(t, string(bodyBytes), "call", "schematic.components.list")
	if code == 0 {
		t.Fatalf("expected failure exit")
	}
	if !strings.Contains(stdout, "UNSUPPORTED FUTURE DIAGNOSIS") {
		t.Fatalf("raw response should remain untouched on stdout: %s", stdout)
	}
	if strings.Contains(stderr, "UNSUPPORTED FUTURE DIAGNOSIS") {
		t.Fatalf("invalid daemon diagnosis must not be rendered:\n%s", stderr)
	}
	for _, want := range []string{"最可能原因（已证实）", "windowId 已失效", "建议下一步", "人工介入点：条件触发"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("fallback stderr missing %q:\n%s", want, stderr)
		}
	}

	t.Run("unsafe v1 diagnosis rejected", func(t *testing.T) {
		invalid := &protocol.Diagnosis{
			SchemaVersion: protocol.DiagnosisSchemaVersion,
			RuleID:        "bad.required-retry",
			Category:      protocol.DiagnosisCategoryEnvironment,
			Cause: protocol.DiagnosisCause{
				Summary: "unsafe", Confidence: protocol.DiagnosisConfidenceConfirmed,
				Evidence: []protocol.DiagnosisEvidence{{Source: "test", Text: "test"}},
			},
			NextActions:       []protocol.NextAction{{Kind: protocol.DiagnosisActionRetry, Instruction: "retry", When: "now"}},
			HumanIntervention: protocol.HumanIntervention{Need: protocol.DiagnosisInterventionRequired, Owner: protocol.DiagnosisOwnerUser, Action: "do", Resume: "resume"},
		}
		d := actionDiagnosis(nil, "pcb.components.list", "STALE_WINDOW", "window old is not connected", "", invalid)
		if d == nil || d.RuleID != "target.stale-window" {
			t.Fatalf("invalid supplied diagnosis was not replaced by local fallback: %+v", d)
		}
		if err := failureguide.Validate(d); err != nil {
			t.Fatalf("fallback diagnosis invalid: %v", err)
		}
	})
}

func TestPostconditionFailureGetsVerificationDiagnosis(t *testing.T) {
	cfg, cleanup := errorDaemon(t, `{"ok":true,"result":{"saved":false,"partial":false}}`)
	defer cleanup()
	var stdout, stderr bytes.Buffer
	err := dispatchTimed(cfg, "pcb.save", "", nil, 2*time.Second, &stdout, &stderr)
	if err == nil {
		t.Fatal("expected save postcondition failure")
	}
	if !strings.Contains(stdout.String(), `"saved":false`) {
		t.Fatalf("raw response not preserved on stdout: %s", stdout.String())
	}
	d, ok := diagnosisFromError(err)
	if !ok || d == nil {
		t.Fatalf("error did not carry diagnosis: %v", err)
	}
	if d.RuleID != "verification.postcondition-failed" {
		t.Fatalf("rule = %q, want verification.postcondition-failed", d.RuleID)
	}
	if err := failureguide.Validate(d); err != nil {
		t.Fatalf("invalid diagnosis: %v", err)
	}
	for _, a := range d.NextActions {
		if a.Kind == protocol.DiagnosisActionRetry {
			t.Fatalf("save failure must not include retry: %+v", d.NextActions)
		}
	}
	if len(d.Cause.Evidence) == 0 || !strings.Contains(d.Cause.Evidence[0].Text, "saved:true") {
		t.Fatalf("expected save criterion evidence, got %+v", d.Cause.Evidence)
	}
}

func TestPlanApplyTargetMismatchCarriesDiagnosis(t *testing.T) {
	b := &planApplyLive{cfg: &appConfig{command: "easyeda pcb plan-apply"}, projectUUID: "project-a"}
	env := &planApplyEnvelope{}
	env.Context.ProjectUUID = "project-b"
	env.Context.ProjectName = "other"
	env.Context.DocumentType = "pcb"
	err := b.checkTarget(env, "pcb.line.list")
	if err == nil {
		t.Fatal("expected target mismatch error")
	}
	d, ok := diagnosisFromError(err)
	if !ok || d == nil {
		t.Fatalf("checkTarget error lacks diagnosis: %v", err)
	}
	if d.RuleID != "target.response-target-mismatch" {
		t.Fatalf("rule = %q, want target.response-target-mismatch", d.RuleID)
	}
	if err := failureguide.Validate(d); err != nil {
		t.Fatalf("invalid diagnosis: %v", err)
	}
}

func TestPrimDeleteFailureCarriesVerificationDiagnosis(t *testing.T) {
	cases := []struct {
		name   string
		result map[string]any
	}{
		{"unverified", map[string]any{"verified": false, "partial": true}},
		{"survivors", map[string]any{"verified": true, "partial": true, "survivedTotal": float64(2)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := &actionResult{Result: tc.result}
			var stderr bytes.Buffer
			err := failOnSurvivingPrimitives(res, &stderr)
			if err == nil {
				t.Fatal("expected failure")
			}
			if !errors.Is(err, errActionFailed) {
				t.Fatalf("lost errActionFailed sentinel: %v", err)
			}
			d, ok := diagnosisFromError(err)
			if !ok || d == nil {
				t.Fatalf("error lacks diagnosis: %v", err)
			}
			if d.RuleID != "verification.postcondition-failed" {
				t.Fatalf("rule = %q, want verification.postcondition-failed", d.RuleID)
			}
			if err := failureguide.Validate(d); err != nil {
				t.Fatalf("invalid diagnosis: %v", err)
			}
			for _, a := range d.NextActions {
				if a.Kind == protocol.DiagnosisActionRetry {
					t.Fatalf("partial/unverified delete must not retry: %+v", d.NextActions)
				}
			}
		})
	}
}

func TestApiUnknownNamespaceCarriesInputDiagnosis(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"api", "show", "eda.definitely_not_a_namespace"}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("expected failure")
	}
	text := stderr.String()
	for _, want := range []string{"no namespace", "最可能原因（已证实）", "人工介入点：不需要"} {
		if !strings.Contains(text, want) {
			t.Errorf("stderr missing %q:\n%s", want, text)
		}
	}
}

func TestHealthWithoutDaemonCarriesDaemonUnavailableDiagnosis(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	ports := fmt.Sprintf("%d-%d", port, port)

	var stdout, stderr bytes.Buffer
	code := Run([]string{"--host", "127.0.0.1", "--ports", ports, "health"}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("expected health failure without daemon; stdout=%s stderr=%s", stdout.String(), stderr.String())
	}
	text := stderr.String()
	for _, want := range []string{
		"没有发现可用的 easyeda-agent daemon",
		"最可能原因（已证实）",
		"建议下一步：",
		"人工介入点：条件触发",
		"easyeda health",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("stderr missing %q:\n%s", want, text)
		}
	}
}

func TestUnknownCommandPrintsStructuredBlockAndKeepsRawText(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code, _ := runCommand([]string{"wat"}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("expected unknown command to fail")
	}
	text := stderr.String()
	for _, want := range []string{"unknown command", "最可能原因（已证实）", "建议下一步：", "人工介入点：不需要"} {
		if !strings.Contains(text, want) {
			t.Errorf("stderr missing %q:\n%s", want, text)
		}
	}
}

func TestLocalActionDiagnosisKeepsWriteUncertain(t *testing.T) {
	cfg := &appConfig{command: "easyeda call pcb.via.create"}
	err := failureguide.WrapLocal(failureguide.LocalTransportTimeout, errString("context deadline exceeded"))
	d := localActionDiagnosis(cfg, "pcb.via.create", err)
	if d == nil {
		t.Fatal("nil diagnosis")
	}
	if err := failureguide.Validate(d); err != nil {
		t.Fatalf("invalid diagnosis: %v", err)
	}
	if d.RuleID != "transport.timeout" {
		t.Fatalf("rule = %q, want transport.timeout", d.RuleID)
	}
	for _, a := range d.NextActions {
		if a.Kind == protocol.DiagnosisActionRetry {
			t.Fatalf("write-uncertain local failure must not retry: %+v", d.NextActions)
		}
	}
	foundVerify := false
	for _, a := range d.NextActions {
		if a.Kind == protocol.DiagnosisActionVerify {
			foundVerify = true
		}
	}
	if !foundVerify {
		t.Fatalf("write-uncertain local failure must verify first: %+v", d.NextActions)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestApplyStepDiagnosisWrapsInnerWithoutBlindReplay(t *testing.T) {
	inner := failureguide.Diagnose(failureguide.Input{
		Action: "schematic.wire.create", Mutates: true, Code: "DISPATCH_FAILED",
		Message: "connector did not respond",
	})
	cause := withDiagnosis(&actionError{Action: "schematic.wire.create", Code: "DISPATCH_FAILED", Message: "connector did not respond"}, inner)
	err := &applyStepError{step: "s7", okCount: 6, skipCount: 0, journal: "/tmp/j.jsonl", cause: cause}
	d := diagnoseCommandError("easyeda sch apply", err)
	if d == nil {
		t.Fatal("nil diagnosis")
	}
	if err := failureguide.Validate(d); err != nil {
		t.Fatalf("invalid diagnosis: %v", err)
	}
	if d.RuleID != "apply.step-failed" || !strings.Contains(d.Cause.Summary, "s7") {
		t.Fatalf("diagnosis did not wrap apply context: %+v", d)
	}
	verifyIdx, retryIdx := -1, -1
	for i, a := range d.NextActions {
		switch a.Kind {
		case protocol.DiagnosisActionVerify:
			verifyIdx = i
		case protocol.DiagnosisActionRetry:
			retryIdx = i
		}
	}
	if verifyIdx < 0 || retryIdx < 0 || verifyIdx > retryIdx {
		t.Fatalf("apply fault must verify before retry: %+v", d.NextActions)
	}
	if !strings.Contains(d.NextActions[retryIdx].Instruction, "--resume") {
		t.Fatalf("apply retry must resume from journal: %+v", d.NextActions[retryIdx])
	}
}
