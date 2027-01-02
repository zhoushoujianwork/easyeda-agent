package daemon

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/zhoushoujianwork/easyeda-agent/internal/failureguide"
	"github.com/zhoushoujianwork/easyeda-agent/internal/protocol"
)

func TestActionFailuresCarryDiagnosisWithoutChangingRawFields(t *testing.T) {
	t.Run("no connector", func(t *testing.T) {
		s := New(Options{})
		_, resp := postActionTo(t, s, `{"action":"pcb.components.list","command":"easyeda pcb components list"}`)
		if resp.OK || resp.Error == nil || resp.Error.Code != "NO_CONNECTOR" {
			t.Fatalf("raw error changed: %+v", resp)
		}
		if resp.Diagnosis == nil {
			t.Fatal("diagnosis missing on NO_CONNECTOR")
		}
		if err := failureguide.Validate(resp.Diagnosis); err != nil {
			t.Fatalf("invalid diagnosis: %v", err)
		}
		if resp.Diagnosis.RuleID != "target.no-connector" ||
			resp.Diagnosis.HumanIntervention.Need != protocol.DiagnosisInterventionRequired {
			t.Fatalf("unexpected diagnosis: %+v", resp.Diagnosis)
		}
	})
	t.Run("stale window", func(t *testing.T) {
		s := New(Options{})
		s.hub.add(connWithDoc("live", "p", "ceshi", "doc-1", "schematic"))
		_, resp := postActionTo(t, s, `{"action":"schematic.components.list","windowId":"dead-id"}`)
		if resp.Diagnosis == nil || resp.Diagnosis.RuleID != "target.stale-window" {
			t.Fatalf("diagnosis = %+v", resp.Diagnosis)
		}
		if err := failureguide.Validate(resp.Diagnosis); err != nil {
			t.Fatalf("invalid diagnosis: %v", err)
		}
	})
	t.Run("unknown action", func(t *testing.T) {
		s := New(Options{})
		_, resp := postActionTo(t, s, `{"action":"pcb.not.a.real.action"}`)
		if resp.Diagnosis == nil || resp.Diagnosis.RuleID != "tool.unknown-action" {
			t.Fatalf("diagnosis = %+v", resp.Diagnosis)
		}
	})
	t.Run("invalid request", func(t *testing.T) {
		s := New(Options{})
		_, resp := postActionTo(t, s, `{"action":""}`)
		if resp.Diagnosis == nil || resp.Diagnosis.RuleID != "input.invalid-request" {
			t.Fatalf("diagnosis = %+v", resp.Diagnosis)
		}
		if len(resp.Diagnosis.NextActions) == 0 || resp.Diagnosis.NextActions[0].Kind != protocol.DiagnosisActionRetry {
			t.Fatalf("next actions = %+v", resp.Diagnosis.NextActions)
		}
	})
}

func TestSuccessfulResponseHasNoDiagnosis(t *testing.T) {
	s := New(Options{})
	_, resp := postActionTo(t, s, `{"action":"system.health"}`)
	if !resp.OK {
		t.Fatalf("health failed: %+v", resp)
	}
	if resp.Diagnosis != nil {
		t.Fatalf("success must not carry failure diagnosis: %+v", resp.Diagnosis)
	}
}

func TestDocTypeHintAlsoCarriesDiagnosis(t *testing.T) {
	calls := 0
	resp := failed("EDA_CALL_FAILED", "Failed to list PCB components.")
	req := &protocol.Request{Action: "pcb.components.list", Command: "easyeda pcb components list"}
	explainDocTypeMismatch(context.Background(), req, resp, foregroundDispatch("schematic", &calls))
	if resp.Diagnosis == nil {
		t.Fatal("doc mismatch diagnosis missing")
	}
	if err := failureguide.Validate(resp.Diagnosis); err != nil {
		t.Fatalf("invalid diagnosis: %v", err)
	}
	if resp.Diagnosis.RuleID != "target.foreground-document-mismatch" {
		t.Fatalf("rule = %q", resp.Diagnosis.RuleID)
	}
	if !strings.Contains(resp.Diagnosis.Cause.Summary, "schematic") {
		t.Fatalf("summary = %q", resp.Diagnosis.Cause.Summary)
	}
}

func TestQueueBlockedResponseCarriesDiagnosis(t *testing.T) {
	s := New(Options{})
	s.hub.add(connWithDoc("w1", "p1", "ceshi", "doc-1", "schematic"))
	now := s.queueBlocks.now()
	p, ok := s.queueBlocks.beginProbe("w1", "schematic.power.connect_pin", "req-1", now.Add(-3*time.Second))
	if !ok {
		t.Fatal("beginProbe failed")
	}
	p.startedAt = now.Add(-3 * time.Second)
	s.queueBlocks.recordBypass("w1", p, true)

	_, resp := postActionTo(t, s, `{"action":"schematic.wire.create","windowId":"w1","command":"easyeda sch wire create"}`)
	if resp.OK || resp.Error == nil || resp.Error.Code != "CONNECTOR_QUEUE_BLOCKED" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.Diagnosis == nil || resp.Diagnosis.RuleID != "connector.queue-blocked" {
		t.Fatalf("diagnosis = %+v", resp.Diagnosis)
	}
	if err := failureguide.Validate(resp.Diagnosis); err != nil {
		t.Fatalf("invalid diagnosis: %v", err)
	}
	for _, a := range resp.Diagnosis.NextActions {
		if a.Kind == protocol.DiagnosisActionRetry {
			t.Fatalf("mutating queue-blocked diagnosis must not retry: %+v", resp.Diagnosis.NextActions)
		}
	}
}
