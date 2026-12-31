// Package failureguide turns observed failure evidence into a deterministic,
// structured diagnosis: most likely cause, ordered next actions, and the point
// where a person must intervene. It never replaces the raw error and never
// authorizes or performs a retry.
package failureguide

import (
	"errors"
	"fmt"
	"strings"

	"github.com/zhoushoujianwork/easyeda-agent/internal/protocol"
)

// Local failure classes produced by the CLI before or after a daemon response.
// They are used only in process; the wire diagnosis uses the fixed categories.
const (
	LocalDaemonUnavailable = "daemon_unavailable"
	LocalTransportTimeout  = "transport_timeout"
	LocalTransportError    = "transport_error"
	LocalDecodeError       = "decode_error"
	LocalPostcondition     = "postcondition"
	LocalGuard             = "guard"
	LocalInput             = "input"
	LocalTargetMismatch    = "target_mismatch"
	LocalApplyStep         = "apply_step"
)

// Input is the evidence available to the deterministic rule catalog. Fields
// beyond the raw error are filled only when an existing probe/state observed
// them; zero values mean "not observed" and must not be treated as negative proof.
type Input struct {
	Command    string
	Action     string
	Mutates    bool
	Code       string
	Message    string
	Detail     string
	HTTPStatus int
	LocalKind  string

	// Existing read-only probes / daemon state.
	DocTypeWant string
	DocTypeGot  string
	DocUUID     string

	QueueBlocked          bool
	QueueHealthUnverified bool
	QueueBlocker          string
	QueueWait             string
	QueueBlockedFor       string
	QueueBypassOK         bool

	Degraded            bool
	FakeSuccess         bool
	FailureRate         float64
	ConsecutiveFailures int

	WriteStallSuspected string

	// Client-side apply context.
	ApplyStep   string
	JournalPath string
	Inner       *protocol.Diagnosis
}

var validCategories = map[string]bool{
	protocol.DiagnosisCategoryInput:        true,
	protocol.DiagnosisCategoryTarget:       true,
	protocol.DiagnosisCategoryEnvironment:  true,
	protocol.DiagnosisCategoryPermission:   true,
	protocol.DiagnosisCategoryState:        true,
	protocol.DiagnosisCategoryHost:         true,
	protocol.DiagnosisCategoryTool:         true,
	protocol.DiagnosisCategoryVerification: true,
	protocol.DiagnosisCategoryUnknown:      true,
}

var validActionKinds = map[string]bool{
	protocol.DiagnosisActionRead:   true,
	protocol.DiagnosisActionVerify: true,
	protocol.DiagnosisActionWait:   true,
	protocol.DiagnosisActionRetry:  true,
}

var validOwners = map[string]bool{
	protocol.DiagnosisOwnerUser:       true,
	protocol.DiagnosisOwnerMaintainer: true,
}

// Diagnose returns exactly one validated diagnosis. Rule order is priority:
// more specific observed evidence rules precede code mappings and fallbacks.
// If no rule matches, or a rule output is invalid, the result is an explicit
// unknown diagnosis rather than a guessed cause.
func Diagnose(in Input) *protocol.Diagnosis {
	for _, rule := range rules {
		d, ok := rule(in)
		if !ok || d == nil {
			continue
		}
		d.SchemaVersion = protocol.DiagnosisSchemaVersion
		if err := Validate(d); err == nil {
			return d
		}
	}
	d := unknownDiagnosis(in)
	d.SchemaVersion = protocol.DiagnosisSchemaVersion
	return d
}

// Validate rejects a diagnosis that would violate its own safety contract:
// missing evidence, fake certainty, an unsafe retry before human intervention,
// or incomplete human-intervention instructions.
func Validate(d *protocol.Diagnosis) error {
	if d == nil {
		return errors.New("diagnosis is nil")
	}
	if d.SchemaVersion != protocol.DiagnosisSchemaVersion {
		return fmt.Errorf("unsupported diagnosis schemaVersion %d", d.SchemaVersion)
	}
	if strings.TrimSpace(d.RuleID) == "" {
		return errors.New("diagnosis ruleId is required")
	}
	if !validCategories[d.Category] {
		return fmt.Errorf("diagnosis category %q is not recognized", d.Category)
	}
	if strings.TrimSpace(d.Cause.Summary) == "" {
		return errors.New("diagnosis cause.summary is required")
	}
	switch d.Cause.Confidence {
	case protocol.DiagnosisConfidenceConfirmed, protocol.DiagnosisConfidenceLikely, protocol.DiagnosisConfidenceUnknown:
	default:
		return fmt.Errorf("diagnosis cause.confidence %q is not recognized", d.Cause.Confidence)
	}
	if len(d.Cause.Evidence) == 0 {
		return errors.New("diagnosis requires at least one evidence item")
	}
	for i, ev := range d.Cause.Evidence {
		if strings.TrimSpace(ev.Source) == "" || strings.TrimSpace(ev.Text) == "" {
			return fmt.Errorf("diagnosis cause.evidence[%d] requires source and text", i)
		}
	}
	if len(d.NextActions) == 0 {
		return errors.New("diagnosis requires at least one next action")
	}
	for i, a := range d.NextActions {
		if !validActionKinds[a.Kind] {
			return fmt.Errorf("diagnosis nextActions[%d].kind %q is not recognized", i, a.Kind)
		}
		if strings.TrimSpace(a.Instruction) == "" {
			return fmt.Errorf("diagnosis nextActions[%d].instruction is required", i)
		}
		if a.Kind == protocol.DiagnosisActionRetry && strings.TrimSpace(a.When) == "" {
			return fmt.Errorf("diagnosis nextActions[%d] is a retry without a precondition (when)", i)
		}
	}
	for i, item := range d.Avoid {
		if strings.TrimSpace(item) == "" {
			return fmt.Errorf("diagnosis avoid[%d] must not be empty", i)
		}
	}
	switch d.HumanIntervention.Need {
	case protocol.DiagnosisInterventionNone:
		if d.HumanIntervention.Trigger != "" || d.HumanIntervention.Owner != "" ||
			d.HumanIntervention.Action != "" || d.HumanIntervention.Resume != "" {
			return errors.New("humanIntervention with need=none must not carry trigger/owner/action/resume")
		}
	case protocol.DiagnosisInterventionConditional, protocol.DiagnosisInterventionRequired:
		if !validOwners[d.HumanIntervention.Owner] {
			return fmt.Errorf("humanIntervention.owner %q is not recognized", d.HumanIntervention.Owner)
		}
		if strings.TrimSpace(d.HumanIntervention.Action) == "" || strings.TrimSpace(d.HumanIntervention.Resume) == "" {
			return errors.New("humanIntervention requires action and resume when intervention is needed")
		}
		if d.HumanIntervention.Need == protocol.DiagnosisInterventionConditional && strings.TrimSpace(d.HumanIntervention.Trigger) == "" {
			return errors.New("conditional humanIntervention requires a trigger")
		}
		if d.HumanIntervention.Need == protocol.DiagnosisInterventionRequired && d.HumanIntervention.Trigger != "" {
			return errors.New("required humanIntervention must not carry a trigger")
		}
		if d.HumanIntervention.Need == protocol.DiagnosisInterventionRequired {
			for i, a := range d.NextActions {
				if a.Kind == protocol.DiagnosisActionRetry {
					return fmt.Errorf("required humanIntervention must not include nextActions[%d] kind=retry", i)
				}
			}
		}
	default:
		return fmt.Errorf("humanIntervention.need %q is not recognized", d.HumanIntervention.Need)
	}
	return nil
}

// WrapLocal tags an error with a CLI-local failure class. The wrapped error's
// text and unwrap chain are preserved.
func WrapLocal(kind string, err error) error {
	if err == nil || kind == "" {
		return err
	}
	return &localError{kind: kind, err: err}
}

type localError struct {
	kind string
	err  error
}

func (e *localError) Error() string { return e.err.Error() }
func (e *localError) Unwrap() error { return e.err }

// LocalKindOf returns the nearest CLI-local failure class, if any.
func LocalKindOf(err error) string {
	if err == nil {
		return ""
	}
	var local *localError
	if errors.As(err, &local) {
		return local.kind
	}
	return ""
}

func evidence(source, text string) protocol.DiagnosisEvidence {
	clean := strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	return protocol.DiagnosisEvidence{Source: strings.TrimSpace(source), Text: clip(clean, 600)}
}

func action(kind, instruction string) protocol.NextAction {
	return protocol.NextAction{Kind: kind, Instruction: instruction}
}

func actionWithWhen(kind, instruction, when string) protocol.NextAction {
	return protocol.NextAction{Kind: kind, Instruction: instruction, When: when}
}

func readAction(instruction, command string) protocol.NextAction {
	return protocol.NextAction{Kind: protocol.DiagnosisActionRead, Instruction: instruction, Command: command}
}

func retryAction(instruction, when string) protocol.NextAction {
	return protocol.NextAction{Kind: protocol.DiagnosisActionRetry, Instruction: instruction, When: when}
}

func noHuman() protocol.HumanIntervention {
	return protocol.HumanIntervention{Need: protocol.DiagnosisInterventionNone}
}

func conditionalHuman(trigger, actionText, resume string) protocol.HumanIntervention {
	return protocol.HumanIntervention{
		Need:    protocol.DiagnosisInterventionConditional,
		Trigger: trigger,
		Owner:   protocol.DiagnosisOwnerUser,
		Action:  actionText,
		Resume:  resume,
	}
}

func requiredHuman(owner, actionText, resume string) protocol.HumanIntervention {
	return protocol.HumanIntervention{
		Need:   protocol.DiagnosisInterventionRequired,
		Owner:  owner,
		Action: actionText,
		Resume: resume,
	}
}

// rawEvidence is the compact basis shown for a known rule: code plus the first
// factual clause of the message. Legacy messages often embed "next step" prose
// after a semicolon/newline; that belongs to nextActions, not duplicated here.
// Full raw error text still reaches the JSON error and the stderr raw line.
func rawEvidence(in Input) protocol.DiagnosisEvidence {
	code := strings.TrimSpace(in.Code)
	msg := conciseErrorText(in.Message)
	if msg == "" {
		msg = conciseErrorText(in.Detail)
	}
	parts := make([]string, 0, 2)
	if code != "" {
		parts = append(parts, code)
	}
	if msg != "" {
		parts = append(parts, msg)
	}
	text := strings.Join(parts, ": ")
	if text == "" {
		text = "未提供原始错误文本"
	}
	return evidence(errorSource(in), text)
}

// fullErrorEvidence keeps code, message and detail for rules that rely on the
// detail (geometry rule/object, precondition reason, unknown fallback, etc.).
func fullErrorEvidence(in Input) protocol.DiagnosisEvidence {
	var parts []string
	if strings.TrimSpace(in.Code) != "" {
		parts = append(parts, in.Code)
	}
	if strings.TrimSpace(in.Message) != "" {
		parts = append(parts, strings.TrimSpace(in.Message))
	}
	if strings.TrimSpace(in.Detail) != "" && !strings.Contains(strings.Join(parts, " "), strings.TrimSpace(in.Detail)) {
		parts = append(parts, strings.TrimSpace(in.Detail))
	}
	text := strings.Join(parts, ": ")
	if text == "" {
		text = "未提供原始错误文本"
	}
	return evidence(errorSource(in), text)
}

func errorSource(in Input) string {
	if in.LocalKind != "" {
		return "cli_error"
	}
	return "error"
}

// conciseErrorText keeps the first factual line/clause of a message, bounded
// so a host stack trace or multi-line help text cannot bloat evidence.
func conciseErrorText(text string) string {
	s := strings.TrimSpace(text)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	s = strings.Join(strings.Fields(s), " ")
	if i := strings.IndexAny(s, ";；"); i > 0 {
		s = s[:i]
	}
	return clip(strings.TrimSpace(s), 240)
}

func hasEvidence(in Input) protocol.DiagnosisEvidence {
	d := fullErrorEvidence(in)
	if strings.TrimSpace(in.Code) == "" && strings.TrimSpace(in.Message) == "" && strings.TrimSpace(in.Detail) == "" {
		d.Text = "没有可用的错误码或错误文本"
	}
	return d
}

func clip(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
