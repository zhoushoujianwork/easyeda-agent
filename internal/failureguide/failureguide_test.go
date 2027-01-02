package failureguide

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/easyeda-agent/internal/protocol"
)

func nextKinds(d *protocol.Diagnosis) []string {
	out := make([]string, 0, len(d.NextActions))
	for _, a := range d.NextActions {
		out = append(out, a.Kind)
	}
	return out
}

func indexOfKind(d *protocol.Diagnosis, kind string) int {
	for i, a := range d.NextActions {
		if a.Kind == kind {
			return i
		}
	}
	return -1
}

func requireValid(t *testing.T, d *protocol.Diagnosis) {
	t.Helper()
	if d == nil {
		t.Fatal("diagnosis is nil")
	}
	if err := Validate(d); err != nil {
		t.Fatalf("diagnosis failed validation: %v\n%+v", err, d)
	}
}

func TestRuleTable(t *testing.T) {
	cases := []struct {
		name     string
		in       Input
		ruleID   string
		category string
		conf     string
		need     string
		noRetry  bool
	}{
		{
			name: "foreground document mismatch read",
			in: Input{Action: "pcb.components.list", Code: "PRECONDITION_REFUSED", Message: "wrong doc",
				DocTypeWant: "pcb", DocTypeGot: "schematic", DocUUID: "doc-1"},
			ruleID: "target.foreground-document-mismatch", category: protocol.DiagnosisCategoryTarget,
			conf: protocol.DiagnosisConfidenceConfirmed, need: protocol.DiagnosisInterventionConditional,
		},
		{
			name: "foreground document mismatch legacy message",
			in: Input{Action: "pcb.components.list", Code: "PRECONDITION_REFUSED",
				Message: `pcb.components.list needs a pcb document, but the foreground document is schematic "doc-1". Retry with --doc.`},
			ruleID: "target.foreground-document-mismatch", category: protocol.DiagnosisCategoryTarget,
			conf: protocol.DiagnosisConfidenceConfirmed, need: protocol.DiagnosisInterventionConditional,
		},
		{
			name: "queue blocked read",
			in: Input{Action: "pcb.components.list", Code: "CONNECTOR_QUEUE_BLOCKED",
				QueueBlocked: true, QueueBlocker: "pcb.drc.check", QueueWait: "12.4s", QueueBypassOK: true},
			ruleID: "connector.queue-blocked", category: protocol.DiagnosisCategoryEnvironment,
			conf: protocol.DiagnosisConfidenceConfirmed, need: protocol.DiagnosisInterventionConditional,
		},
		{
			name: "queue blocked mutating",
			in: Input{Action: "schematic.wire.create", Mutates: true, Code: "CONNECTOR_QUEUE_BLOCKED",
				QueueBlocked: true, QueueBlocker: "schematic.power.connect_pin", QueueWait: "12.4s", QueueBypassOK: true},
			ruleID: "connector.queue-blocked", category: protocol.DiagnosisCategoryEnvironment,
			conf: protocol.DiagnosisConfidenceConfirmed, need: protocol.DiagnosisInterventionConditional, noRetry: true,
		},
		{
			name: "queue health unverified",
			in: Input{Action: "pcb.components.list", Code: "CONNECTOR_HEALTH_UNVERIFIED", QueueHealthUnverified: true,
				QueueWait: "2.1s"},
			ruleID: "connector.health-unverified", category: protocol.DiagnosisCategoryEnvironment,
			conf: protocol.DiagnosisConfidenceConfirmed, need: protocol.DiagnosisInterventionConditional, noRetry: true,
		},
		{
			name: "host write path stalled",
			in: Input{Action: "schematic.wire.create", Mutates: true, Code: "DISPATCH_FAILED",
				Message: "connector did not respond", WriteStallSuspected: "host-write-path-stalled"},
			ruleID: "host.write-path-stalled", category: protocol.DiagnosisCategoryHost,
			conf: protocol.DiagnosisConfidenceConfirmed, need: protocol.DiagnosisInterventionRequired, noRetry: true,
		},
		{
			name:   "no connector",
			in:     Input{Action: "pcb.components.list", Code: "NO_CONNECTOR", Message: "no connected window"},
			ruleID: "target.no-connector", category: protocol.DiagnosisCategoryEnvironment,
			conf: protocol.DiagnosisConfidenceConfirmed, need: protocol.DiagnosisInterventionRequired, noRetry: true,
		},
		{
			name:     "stale window",
			in:       Input{Action: "pcb.components.list", Code: "STALE_WINDOW", Message: "window old is not connected"},
			ruleID:   "target.stale-window",
			category: protocol.DiagnosisCategoryTarget, conf: protocol.DiagnosisConfidenceConfirmed,
			need: protocol.DiagnosisInterventionConditional,
		},
		{
			name:     "ambiguous window",
			in:       Input{Code: "AMBIGUOUS_WINDOW", Message: "2 windows connected"},
			ruleID:   "target.ambiguous-window",
			category: protocol.DiagnosisCategoryTarget, conf: protocol.DiagnosisConfidenceConfirmed,
			need: protocol.DiagnosisInterventionConditional,
		},
		{
			name:     "ambiguous project",
			in:       Input{Code: "AMBIGUOUS_PROJECT", Message: "multiple windows match"},
			ruleID:   "target.ambiguous-window",
			category: protocol.DiagnosisCategoryTarget, conf: protocol.DiagnosisConfidenceConfirmed,
			need: protocol.DiagnosisInterventionConditional,
		},
		{
			name:     "action busy",
			in:       Input{Action: "pcb.drc.check", Code: "ACTION_BUSY", Message: "already running"},
			ruleID:   "window.action-busy",
			category: protocol.DiagnosisCategoryState, conf: protocol.DiagnosisConfidenceConfirmed,
			need: protocol.DiagnosisInterventionConditional,
		},
		{
			name:     "unknown action",
			in:       Input{Action: "pcb.future", Code: "UNKNOWN_ACTION", Message: "unknown action"},
			ruleID:   "tool.unknown-action",
			category: protocol.DiagnosisCategoryTool, conf: protocol.DiagnosisConfidenceLikely,
			need: protocol.DiagnosisInterventionRequired, noRetry: true,
		},
		{
			name:     "host api unsupported",
			in:       Input{Action: "schematic.netflag.create", Code: "HOST_API_UNSUPPORTED"},
			ruleID:   "tool.host-api-unsupported",
			category: protocol.DiagnosisCategoryTool, conf: protocol.DiagnosisConfidenceConfirmed,
			need: protocol.DiagnosisInterventionRequired, noRetry: true,
		},
		{
			name:     "response window mismatch mutating",
			in:       Input{Action: "pcb.via.create", Mutates: true, Code: "RESPONSE_WINDOW_MISMATCH"},
			ruleID:   "tool.response-window-mismatch",
			category: protocol.DiagnosisCategoryTool, conf: protocol.DiagnosisConfidenceConfirmed,
			need: protocol.DiagnosisInterventionConditional, noRetry: true,
		},
		{
			name:     "dispatch failed read",
			in:       Input{Action: "pcb.components.list", Code: "DISPATCH_FAILED", Message: "connector did not respond"},
			ruleID:   "connector.dispatch-failed",
			category: protocol.DiagnosisCategoryEnvironment, conf: protocol.DiagnosisConfidenceLikely,
			need: protocol.DiagnosisInterventionConditional,
		},
		{
			name:     "dispatch failed mutating",
			in:       Input{Action: "pcb.via.create", Mutates: true, Code: "DISPATCH_FAILED", Message: "connector disconnected before responding"},
			ruleID:   "connector.dispatch-failed",
			category: protocol.DiagnosisCategoryVerification, conf: protocol.DiagnosisConfidenceLikely,
			need: protocol.DiagnosisInterventionConditional, noRetry: true,
		},
		{
			name:     "precondition refused",
			in:       Input{Action: "pcb.components.modify", Code: "PRECONDITION_REFUSED", Message: "precondition failed", Detail: "target locked"},
			ruleID:   "state.precondition-refused",
			category: protocol.DiagnosisCategoryState, conf: protocol.DiagnosisConfidenceConfirmed,
			need: protocol.DiagnosisInterventionConditional,
		},
		{
			name:     "invalid request",
			in:       Input{Code: "MISSING_PAYLOAD_FIELD", Message: "x is required"},
			ruleID:   "input.invalid-request",
			category: protocol.DiagnosisCategoryInput, conf: protocol.DiagnosisConfidenceConfirmed, need: protocol.DiagnosisInterventionNone,
		},
		{
			name:     "schematic geometry invalid",
			in:       Input{Action: "schematic.wire.create", Code: "SCHEMATIC_GEOMETRY_INVALID", Detail: "pin-exit-direction R3:2"},
			ruleID:   "state.schematic-geometry-invalid",
			category: protocol.DiagnosisCategoryState, conf: protocol.DiagnosisConfidenceConfirmed,
			need: protocol.DiagnosisInterventionConditional,
		},
		{
			name:     "stale read",
			in:       Input{Action: "pcb.components.list", Code: "STALE_READ", Message: "stale"},
			ruleID:   "state.stale-read-refused",
			category: protocol.DiagnosisCategoryState, conf: protocol.DiagnosisConfidenceConfirmed,
			need: protocol.DiagnosisInterventionConditional, noRetry: true,
		},
		{
			name:     "local daemon unavailable",
			in:       Input{Action: "pcb.components.list", LocalKind: LocalDaemonUnavailable, Message: "no easyeda-agent daemon found on 127.0.0.1:60832-60841"},
			ruleID:   "environment.daemon-unavailable",
			category: protocol.DiagnosisCategoryEnvironment, conf: protocol.DiagnosisConfidenceConfirmed,
			need: protocol.DiagnosisInterventionConditional,
		},
		{
			name:     "local transport timeout mutating",
			in:       Input{Action: "pcb.via.create", Mutates: true, LocalKind: LocalTransportTimeout, Message: "context deadline exceeded"},
			ruleID:   "transport.timeout",
			category: protocol.DiagnosisCategoryVerification, conf: protocol.DiagnosisConfidenceLikely,
			need: protocol.DiagnosisInterventionConditional, noRetry: true,
		},
		{
			name:     "local transport error read",
			in:       Input{Action: "pcb.components.list", LocalKind: LocalTransportError, Message: "connection reset"},
			ruleID:   "transport.connection-failed",
			category: protocol.DiagnosisCategoryEnvironment, conf: protocol.DiagnosisConfidenceLikely,
			need: protocol.DiagnosisInterventionConditional,
		},
		{
			name:     "local decode error mutating",
			in:       Input{Action: "pcb.via.create", Mutates: true, LocalKind: LocalDecodeError, Message: "decode response: unexpected EOF"},
			ruleID:   "tool.response-decode-failed",
			category: protocol.DiagnosisCategoryTool, conf: protocol.DiagnosisConfidenceLikely,
			need: protocol.DiagnosisInterventionConditional, noRetry: true,
		},
		{
			name:     "local guard",
			in:       Input{Action: "pcb.autoroute.start", Mutates: true, LocalKind: LocalGuard, Message: "requires --user-requested"},
			ruleID:   "input.local-guard-refused",
			category: protocol.DiagnosisCategoryInput, conf: protocol.DiagnosisConfidenceConfirmed,
			need: protocol.DiagnosisInterventionConditional,
		},
		{
			name: "local target mismatch",
			in: Input{Action: "pcb.line.list", LocalKind: LocalTargetMismatch,
				Message: `pcb.line.list answered for project "other" (p2), not the expected --project-uuid p1`},
			ruleID: "target.response-target-mismatch", category: protocol.DiagnosisCategoryTarget,
			conf: protocol.DiagnosisConfidenceConfirmed, need: protocol.DiagnosisInterventionConditional,
		},
		{
			name:     "local input",
			in:       Input{LocalKind: LocalInput, Message: "unknown command \"wat\""},
			ruleID:   "input.command-invalid",
			category: protocol.DiagnosisCategoryInput, conf: protocol.DiagnosisConfidenceConfirmed,
			need: protocol.DiagnosisInterventionNone,
		},
		{
			name:     "postcondition save",
			in:       Input{Action: "pcb.save", Mutates: true, LocalKind: LocalPostcondition, Message: "pcb.save: save was not confirmed (boolean saved:true required; saved=false, partial=false)"},
			ruleID:   "verification.postcondition-failed",
			category: protocol.DiagnosisCategoryVerification, conf: protocol.DiagnosisConfidenceConfirmed,
			need: protocol.DiagnosisInterventionConditional, noRetry: true,
		},
		{
			name:     "primitive not found",
			in:       Input{Action: "pcb.track.modify", Code: "PRIMITIVE_NOT_FOUND", Message: "track gone"},
			ruleID:   "state.primitive-not-found",
			category: protocol.DiagnosisCategoryState, conf: protocol.DiagnosisConfidenceConfirmed,
			need: protocol.DiagnosisInterventionConditional,
		},
		{
			name:     "invalid state",
			in:       Input{Action: "pcb.via.create", Code: "INVALID_STATE", Message: "invalid state"},
			ruleID:   "state.invalid-state",
			category: protocol.DiagnosisCategoryState, conf: protocol.DiagnosisConfidenceLikely,
			need: protocol.DiagnosisInterventionConditional, noRetry: true,
		},
		{
			name:     "fake success",
			in:       Input{Action: "schematic.primitives.delete", Mutates: true, LocalKind: LocalPostcondition, FakeSuccess: true, Message: "connector degraded fake success", FailureRate: 0.5, ConsecutiveFailures: 2},
			ruleID:   "verification.fake-success",
			category: protocol.DiagnosisCategoryVerification, conf: protocol.DiagnosisConfidenceConfirmed,
			need: protocol.DiagnosisInterventionConditional,
		},
		{
			name:     "unknown fallback",
			in:       Input{Action: "pcb.components.list", Code: "EDA_CALL_FAILED", Message: "Cannot read properties of null"},
			ruleID:   "unknown",
			category: protocol.DiagnosisCategoryUnknown, conf: protocol.DiagnosisConfidenceUnknown,
			need: protocol.DiagnosisInterventionConditional, noRetry: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := Diagnose(tc.in)
			requireValid(t, d)
			if d.RuleID != tc.ruleID {
				t.Fatalf("ruleId = %q, want %q\n%+v", d.RuleID, tc.ruleID, d)
			}
			if d.Category != tc.category {
				t.Errorf("category = %q, want %q", d.Category, tc.category)
			}
			if d.Cause.Confidence != tc.conf {
				t.Errorf("confidence = %q, want %q", d.Cause.Confidence, tc.conf)
			}
			if d.HumanIntervention.Need != tc.need {
				t.Errorf("humanIntervention.need = %q, want %q", d.HumanIntervention.Need, tc.need)
			}
			if tc.noRetry && indexOfKind(d, protocol.DiagnosisActionRetry) >= 0 {
				t.Errorf("unexpected retry action: %v", nextKinds(d))
			}
		})
	}
}

func TestWriteUncertainKeepsRetryBehindVerification(t *testing.T) {
	inputs := []Input{
		{Action: "schematic.wire.create", Mutates: true, Code: "DISPATCH_FAILED", Message: "connector did not respond"},
		{Action: "schematic.wire.create", Mutates: true, LocalKind: LocalTransportTimeout, Message: "context deadline exceeded"},
		{Action: "schematic.wire.create", Mutates: true, LocalKind: LocalTransportError, Message: "connection reset"},
		{Action: "schematic.wire.create", Mutates: true, Code: "CONNECTOR_QUEUE_BLOCKED", QueueBlocked: true},
		{Action: "pcb.via.create", Mutates: true, Code: "RESPONSE_WINDOW_MISMATCH"},
		{Action: "pcb.save", Mutates: true, LocalKind: LocalPostcondition, Message: "save was not confirmed"},
	}
	for _, in := range inputs {
		d := Diagnose(in)
		requireValid(t, d)
		if idx := indexOfKind(d, protocol.DiagnosisActionVerify); idx < 0 {
			t.Fatalf("%s/%s: write-uncertain diagnosis lacks verify action: %v", in.Code, in.LocalKind, nextKinds(d))
		}
		if indexOfKind(d, protocol.DiagnosisActionRetry) >= 0 {
			t.Fatalf("%s/%s: write-uncertain diagnosis must not retry: %v", in.Code, in.LocalKind, nextKinds(d))
		}
		if len(d.Avoid) == 0 {
			t.Fatalf("%s/%s: write-uncertain diagnosis lacks an avoid rule", in.Code, in.LocalKind)
		}
	}
}

func TestForegroundDocumentMismatchMutatingVerifiesFirst(t *testing.T) {
	d := Diagnose(Input{Action: "pcb.via.create", Mutates: true, Code: "EDA_CALL_FAILED",
		Message: `pcb.via.create needs a pcb document, but the foreground document is schematic "doc-1". Retry with --doc.`})
	requireValid(t, d)
	if d.RuleID != "target.foreground-document-mismatch" {
		t.Fatalf("ruleId = %q", d.RuleID)
	}
	if d.NextActions[0].Kind != protocol.DiagnosisActionVerify {
		t.Fatalf("mutating mismatch must verify first, got %v", nextKinds(d))
	}
	for i, a := range d.NextActions {
		if a.Kind == protocol.DiagnosisActionRetry && i == 0 {
			t.Fatal("retry must not be first")
		}
	}
}

func TestApplyStepWrapsInnerDiagnosis(t *testing.T) {
	inner := Diagnose(Input{Action: "schematic.wire.create", Mutates: true, Code: "CONNECTOR_QUEUE_BLOCKED",
		QueueBlocked: true, QueueBypassOK: true, QueueWait: "3s"})
	d := Diagnose(Input{LocalKind: LocalApplyStep, ApplyStep: "s7", JournalPath: "/tmp/apply.jsonl",
		Message: inner.Cause.Summary, Inner: inner})
	requireValid(t, d)
	if d.RuleID != "apply.step-failed" {
		t.Fatalf("ruleId = %q", d.RuleID)
	}
	if !strings.Contains(d.Cause.Summary, "s7") || !strings.Contains(d.Cause.Summary, inner.Cause.Summary) {
		t.Fatalf("summary lost step/inner cause: %q", d.Cause.Summary)
	}
	if d.NextActions[0].Kind != protocol.DiagnosisActionRead || !strings.Contains(d.NextActions[0].Instruction, "journal") {
		t.Fatalf("first action must inspect the journal: %+v", d.NextActions[0])
	}
	if !strings.Contains(d.NextActions[0].Instruction, "/tmp/apply.jsonl") {
		t.Fatalf("journal path missing: %+v", d.NextActions[0])
	}
	verifyIdx := indexOfKind(d, protocol.DiagnosisActionVerify)
	retryIdx := indexOfKind(d, protocol.DiagnosisActionRetry)
	if verifyIdx < 0 || retryIdx < 0 || verifyIdx > retryIdx {
		t.Fatalf("apply must verify before retry: %v", nextKinds(d))
	}
	retry := d.NextActions[retryIdx]
	if !strings.Contains(retry.Instruction, "--resume") {
		t.Fatalf("apply retry must resume, not replay from start: %q", retry.Instruction)
	}
}

func TestApplyStepHonorsRequiredHumanIntervention(t *testing.T) {
	inner := Diagnose(Input{Action: "schematic.wire.create", Mutates: true, Code: "DISPATCH_FAILED",
		Message: "connector did not respond", WriteStallSuspected: "host-write-path-stalled"})
	d := Diagnose(Input{LocalKind: LocalApplyStep, ApplyStep: "s8", JournalPath: "j.jsonl", Inner: inner})
	requireValid(t, d)
	if d.HumanIntervention.Need != protocol.DiagnosisInterventionRequired {
		t.Fatalf("need = %q", d.HumanIntervention.Need)
	}
	if indexOfKind(d, protocol.DiagnosisActionRetry) >= 0 {
		t.Fatalf("required intervention must not include retry: %v", nextKinds(d))
	}
}

func TestApplyStepWithoutInnerDoesNotBlindRetry(t *testing.T) {
	d := Diagnose(Input{LocalKind: LocalApplyStep, ApplyStep: "s3", JournalPath: "j.jsonl", Message: "foreign failure"})
	requireValid(t, d)
	if indexOfKind(d, protocol.DiagnosisActionRetry) >= 0 {
		t.Fatalf("unknown apply failure must not retry: %v", nextKinds(d))
	}
	if indexOfKind(d, protocol.DiagnosisActionVerify) < 0 {
		t.Fatalf("unknown apply failure must verify first: %v", nextKinds(d))
	}
}

func TestUnknownDiagnosisDoesNotInventCause(t *testing.T) {
	d := Diagnose(Input{Action: "pcb.components.list", Code: "EDA_CALL_FAILED", Message: "strange platform error"})
	requireValid(t, d)
	if d.RuleID != "unknown" || d.Cause.Confidence != protocol.DiagnosisConfidenceUnknown {
		t.Fatalf("unexpected diagnosis: %+v", d)
	}
	if strings.Contains(strings.ToLower(d.Cause.Summary), "document") {
		t.Fatalf("unknown must not guess: %q", d.Cause.Summary)
	}
}

func evidenceText(d *protocol.Diagnosis) string {
	var parts []string
	for _, ev := range d.Cause.Evidence {
		parts = append(parts, ev.Text)
	}
	return strings.Join(parts, " | ")
}

func TestKnownRulesKeepEvidenceConciseAndUnchangedForUnknown(t *testing.T) {
	t.Run("queue blocked drops legacy next-step detail", func(t *testing.T) {
		d := Diagnose(Input{Action: "schematic.wire.create", Mutates: true, Code: "CONNECTOR_QUEUE_BLOCKED",
			Message: "queue blocked", Detail: "Next step: wait and retry", QueueBlocked: true, QueueBypassOK: true})
		if got := strings.ToLower(evidenceText(d)); strings.Contains(got, "next step") {
			t.Fatalf("legacy advice leaked into diagnosis evidence: %s", got)
		}
	})
	t.Run("postcondition evidence cuts at first factual clause", func(t *testing.T) {
		d := Diagnose(Input{Action: "pcb.save", Mutates: true, LocalKind: LocalPostcondition,
			Message: "pcb.save: save was not confirmed (boolean saved:true required; saved=false, partial=false); preserve this response before retrying"})
		got := evidenceText(d)
		if !strings.Contains(got, "saved:true") || strings.Contains(got, "preserve") {
			t.Fatalf("unexpected postcondition evidence: %s", got)
		}
	})
	t.Run("detail-dependent geometry rule keeps detail", func(t *testing.T) {
		d := Diagnose(Input{Action: "schematic.wire.create", Code: "SCHEMATIC_GEOMETRY_INVALID",
			Message: "schematic geometry guard failed (preflight)", Detail: "pin-exit-direction (R3:2): pin 2 outward rotation 0 requires its first wire segment to leave outward"})
		got := evidenceText(d)
		if !strings.Contains(got, "pin-exit-direction") || !strings.Contains(got, "leave outward") {
			t.Fatalf("geometry detail missing from evidence: %s", got)
		}
	})
	t.Run("unknown keeps full detail as its only basis", func(t *testing.T) {
		d := Diagnose(Input{Action: "pcb.components.list", Code: "EDA_CALL_FAILED",
			Message: "Failed to read components", Detail: "Cannot read properties of null (reading 'map')"})
		got := evidenceText(d)
		if !strings.Contains(got, "EDA_CALL_FAILED") || !strings.Contains(got, "reading 'map'") {
			t.Fatalf("unknown fallback dropped raw detail: %s", got)
		}
	})
}

func TestValidateRejectsUnsafeDiagnoses(t *testing.T) {
	base := Diagnose(Input{Code: "NO_CONNECTOR", Message: "none"})
	if err := Validate(base); err != nil {
		t.Fatalf("base diagnosis invalid: %v", err)
	}
	t.Run("missing evidence", func(t *testing.T) {
		d := *base
		d.Cause.Evidence = nil
		if err := Validate(&d); err == nil {
			t.Fatal("expected missing evidence to fail validation")
		}
	})
	t.Run("required retry", func(t *testing.T) {
		d := *base
		d.NextActions = []protocol.NextAction{retryAction("retry", "ok")}
		if err := Validate(&d); err == nil {
			t.Fatal("expected required intervention with retry to fail validation")
		}
	})
	t.Run("retry without precondition", func(t *testing.T) {
		d := Diagnose(Input{Code: "MISSING_PAYLOAD_FIELD", Message: "missing"})
		d.NextActions[0].When = ""
		if err := Validate(d); err == nil {
			t.Fatal("expected retry without when to fail validation")
		}
	})
	t.Run("conditional without trigger", func(t *testing.T) {
		cond := Diagnose(Input{Code: "STALE_WINDOW", Message: "old window"})
		cond.HumanIntervention.Trigger = ""
		if err := Validate(cond); err == nil {
			t.Fatal("expected conditional human intervention without trigger to fail")
		}
	})
	t.Run("none with human fields", func(t *testing.T) {
		d := Diagnose(Input{Code: "MISSING_PAYLOAD_FIELD", Message: "missing"})
		d.HumanIntervention.Owner = protocol.DiagnosisOwnerUser
		if err := Validate(d); err == nil {
			t.Fatal("expected need=none with human fields to fail")
		}
	})
}

func TestLocalWrapPreservesError(t *testing.T) {
	err := WrapLocal(LocalTransportTimeout, &testErr{text: "context deadline exceeded"})
	if LocalKindOf(err) != LocalTransportTimeout {
		t.Fatalf("kind = %q", LocalKindOf(err))
	}
	if err.Error() != "context deadline exceeded" {
		t.Fatalf("text changed: %q", err.Error())
	}
}

type testErr struct{ text string }

func (e *testErr) Error() string { return e.text }

func TestDiagnosisJSONAndRenderText(t *testing.T) {
	d := Diagnose(Input{Action: "schematic.wire.create", Mutates: true, Code: "CONNECTOR_QUEUE_BLOCKED",
		QueueBlocked: true, QueueBlocker: "schematic.power.connect_pin", QueueWait: "12.4s", QueueBypassOK: true})
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{`"schemaVersion":1`, `"ruleId":"connector.queue-blocked"`, `"cause"`, `"nextActions"`, `"humanIntervention"`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("JSON missing %s: %s", key, raw)
		}
	}
	var buf bytes.Buffer
	if err := RenderText(&buf, d, RenderOptions{Command: "easyeda sch wire create", Code: "CONNECTOR_QUEUE_BLOCKED", RawError: "connector queue blocked"}); err != nil {
		t.Fatalf("render: %v", err)
	}
	text := buf.String()
	for _, want := range []string{
		"✗ 失败：easyeda sch wire create  [CONNECTOR_QUEUE_BLOCKED]",
		"原始错误：connector queue blocked",
		"最可能原因（已证实）：",
		"依据：",
		"不能据此断定：",
		"建议下一步：",
		"[等待]",
		"[回读]",
		"不要：",
		"人工介入点：条件触发",
		"触发条件：",
		"由谁处理：用户",
		"做什么：",
		"完成后如何继续：",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("rendered text missing %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "依据：") > strings.Index(text, "建议下一步：") {
		t.Errorf("section order wrong:\n%s", text)
	}
}
