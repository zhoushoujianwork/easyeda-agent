package app

import (
	"errors"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/zhoushoujianwork/easyeda-agent/internal/failureguide"
	"github.com/zhoushoujianwork/easyeda-agent/internal/protocol"
)

// diagnosedError attaches a structured diagnosis while keeping the original
// error text and unwrap chain intact. Existing callers that match error text or
// inspect typed causes continue to work.
type diagnosedError struct {
	err       error
	diagnosis *protocol.Diagnosis
}

func (e *diagnosedError) Error() string                         { return e.err.Error() }
func (e *diagnosedError) Unwrap() error                         { return e.err }
func (e *diagnosedError) FailureDiagnosis() *protocol.Diagnosis { return e.diagnosis }

func withDiagnosis(err error, d *protocol.Diagnosis) error {
	if err == nil || d == nil || failureguide.Validate(d) != nil {
		return err
	}
	return &diagnosedError{err: err, diagnosis: d}
}

func diagnosisFromError(err error) (*protocol.Diagnosis, bool) {
	if err == nil {
		return nil, false
	}
	var carrier interface{ FailureDiagnosis() *protocol.Diagnosis }
	if errors.As(err, &carrier) {
		if d := carrier.FailureDiagnosis(); d != nil {
			return d, true
		}
	}
	return nil, false
}

// validatedSuppliedDiagnosis accepts a daemon-supplied diagnosis only when it
// is a supported schema version and satisfies the safety invariants. Invalid or
// future versions fall back to the local rule catalog instead of being rendered.
func validatedSuppliedDiagnosis(d *protocol.Diagnosis) *protocol.Diagnosis {
	if d == nil || failureguide.Validate(d) != nil {
		return nil
	}
	return d
}

func actionDiagnosis(cfg *appConfig, action, code, message, detail string, supplied *protocol.Diagnosis) *protocol.Diagnosis {
	if d := validatedSuppliedDiagnosis(supplied); d != nil {
		return d
	}
	command := ""
	if cfg != nil {
		command = cfg.command
	}
	return failureguide.Diagnose(failureguide.Input{
		Command: command,
		Action:  action,
		Mutates: actionMutates(action),
		Code:    code,
		Message: message,
		Detail:  detail,
	})
}

// localActionDiagnosis classifies an error returned before an action response
// exists (daemon unreachable, transport failure, local guard/input refusal)
// while retaining the action's write/read semantics so write-uncertain failures
// never fall back to a read-only retry hint.
func localActionDiagnosis(cfg *appConfig, action string, err error) *protocol.Diagnosis {
	if err == nil {
		return nil
	}
	if d, ok := diagnosisFromError(err); ok {
		return d
	}
	kind := failureguide.LocalKindOf(err)
	if kind == "" {
		kind = classifyLocalErrorText(err)
	}
	command := ""
	if cfg != nil {
		command = cfg.command
	}
	return failureguide.Diagnose(failureguide.Input{
		Command:   command,
		Action:    action,
		Mutates:   actionMutates(action),
		LocalKind: kind,
		Message:   err.Error(),
	})
}

func withLocalActionDiagnosis(cfg *appConfig, action string, err error) error {
	if err == nil {
		return nil
	}
	if _, ok := diagnosisFromError(err); ok {
		return err
	}
	return withDiagnosis(err, localActionDiagnosis(cfg, action, err))
}

func postconditionDiagnosis(cfg *appConfig, action string, supplied *protocol.Diagnosis, err error) *protocol.Diagnosis {
	if d := validatedSuppliedDiagnosis(supplied); d != nil {
		return d
	}
	command := ""
	if cfg != nil {
		command = cfg.command
	}
	return failureguide.Diagnose(failureguide.Input{
		Command:   command,
		Action:    action,
		Mutates:   actionMutates(action),
		LocalKind: failureguide.LocalPostcondition,
		Message:   err.Error(),
	})
}

func withPostconditionDiagnosis(cfg *appConfig, action string, supplied *protocol.Diagnosis, err error) error {
	if err == nil {
		return nil
	}
	return withDiagnosis(err, postconditionDiagnosis(cfg, action, supplied, err))
}

func decodeDiagnosis(cfg *appConfig, action string, err error) *protocol.Diagnosis {
	command := ""
	if cfg != nil {
		command = cfg.command
	}
	return failureguide.Diagnose(failureguide.Input{
		Command:   command,
		Action:    action,
		Mutates:   actionMutates(action),
		LocalKind: failureguide.LocalDecodeError,
		Message:   err.Error(),
	})
}

func failureCode(err error) string {
	var ae *actionError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}

func commandFromArgs(root *cobra.Command, args []string) string {
	if root != nil {
		if cmd, _, err := root.Find(args); err == nil && cmd != nil && cmd != root {
			return cmd.CommandPath()
		}
	}
	skipNext := false
	for _, a := range args {
		if skipNext {
			skipNext = false
			continue
		}
		if strings.HasPrefix(a, "-") {
			name, _, hasValue := strings.Cut(a, "=")
			switch name {
			case "--host", "--ports", "--project", "--doc", "--force-stale-read":
				skipNext = !hasValue
			}
			continue
		}
		return "easyeda " + a
	}
	return "easyeda"
}

// diagnoseCommandError builds a diagnosis for an error that did not arrive with
// one from a daemon/action response. Apply failures wrap the failed step's own
// diagnosis so step/journal context is preserved instead of replaced.
func diagnoseCommandError(command string, err error) *protocol.Diagnosis {
	if err == nil {
		return nil
	}
	var applyErr *applyStepError
	if errors.As(err, &applyErr) {
		inner, _ := diagnosisFromError(applyErr.cause)
		return failureguide.Diagnose(failureguide.Input{
			Command:     command,
			LocalKind:   failureguide.LocalApplyStep,
			Mutates:     true,
			Message:     applyErr.cause.Error(),
			ApplyStep:   applyErr.step,
			JournalPath: applyErr.journal,
			Inner:       inner,
		})
	}
	if d, ok := diagnosisFromError(err); ok {
		return d
	}
	kind := failureguide.LocalKindOf(err)
	if kind == "" {
		kind = classifyLocalErrorText(err)
	}
	return failureguide.Diagnose(failureguide.Input{
		Command:   command,
		LocalKind: kind,
		Mutates:   strings.Contains(kind, "postcondition"),
		Message:   err.Error(),
	})
}

func classifyLocalErrorText(err error) string {
	if err == nil {
		return ""
	}
	text := strings.ToLower(err.Error())
	switch {
	case strings.Contains(text, "no easyeda-agent daemon found"):
		return failureguide.LocalDaemonUnavailable
	case strings.Contains(text, "unknown command"),
		strings.Contains(text, "unknown flag"),
		strings.Contains(text, "unknown shorthand"),
		strings.Contains(text, "invalid argument"),
		strings.Contains(text, "flag needs an argument"),
		strings.Contains(text, "invalid port"),
		strings.Contains(text, "requires at least"),
		strings.Contains(text, "requires exactly"),
		strings.Contains(text, "accepts "),
		strings.Contains(text, "no such file"):
		return failureguide.LocalInput
	default:
		return ""
	}
}

func renderFailureReport(stderr io.Writer, command string, err error, d *protocol.Diagnosis) {
	if stderr == nil || d == nil {
		return
	}
	raw := ""
	if err != nil {
		raw = err.Error()
	}
	_ = failureguide.RenderText(stderr, d, failureguide.RenderOptions{
		Command:  command,
		Code:     failureCode(err),
		RawError: raw,
	})
}
