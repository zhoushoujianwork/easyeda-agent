package app

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Supplemental solver diagnostics can veto a recommendation, never override
// native DRC, missing coverage, or pre-simulation findings.
type routingEvidence struct {
	Target riskTarget
	Checks []routingCheck
}
type routingCheck struct {
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

func parseRoutingEvidence(raw []byte) (*routingEvidence, error) {
	var report struct {
		Schema int            `json:"schemaVersion"`
		Kind   string         `json:"reportKind"`
		Checks []routingCheck `json:"checks"`
	}
	obj, err := parseJSONObject(raw, "pcb-routing")
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(raw, &report); err != nil {
		return nil, err
	}
	if report.Schema != 1 || report.Kind != "pcb-routing" || len(report.Checks) == 0 || obj["targetError"] != nil {
		return nil, fmt.Errorf("expected pcb-routing v1 with checks and no targetError")
	}
	target, err := parseRiskTarget(obj, "pcb-routing")
	if err != nil {
		return nil, err
	}
	for i, c := range report.Checks {
		switch c.Kind {
		case "ground", "crossLayer", "critical", "returnPath":
		default:
			return nil, fmt.Errorf("checks[%d]: unsupported kind", i)
		}
		if (c.Status != "pass" && c.Status != "fail" && c.Status != "incomplete") || strings.TrimSpace(c.Detail) == "" {
			return nil, fmt.Errorf("checks[%d]: require pass/fail/incomplete and nonempty detail", i)
		}
	}
	return &routingEvidence{Target: target, Checks: report.Checks}, nil
}

func (e *routingEvidence) assess(target *riskTarget) (string, []riskBlocker) {
	if e == nil {
		return "not_provided", nil
	}
	if target == nil || len(riskTargetMismatchFields(e.Target, *target)) != 0 {
		return "incomplete", []riskBlocker{{Code: "ROUTING_TARGET_MISMATCH", Message: "routing evidence does not match current board and reload"}}
	}
	status := "pass"
	var problems []riskBlocker
	for _, c := range e.Checks {
		if c.Status == "pass" {
			continue
		}
		if status != "fail" {
			status = c.Status
		}
		problems = append(problems, riskBlocker{Code: "ROUTING_" + strings.ToUpper(c.Status), Message: c.Kind + ": " + c.Detail})
	}
	return status, problems
}
