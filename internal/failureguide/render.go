package failureguide

import (
	"fmt"
	"io"
	"strings"

	"github.com/zhoushoujianwork/easyeda-agent/internal/protocol"
)

// RenderOptions carries the raw failure line that remains unchanged by the
// diagnosis. It is shown once above the three structured sections.
type RenderOptions struct {
	Command  string
	Code     string
	RawError string
}

// RenderText prints the fixed three-section terminal block used on stderr:
// most likely cause, suggested next actions, and the human intervention point.
// stdout and the raw error fields are never modified by this renderer.
func RenderText(w io.Writer, d *protocol.Diagnosis, opts RenderOptions) error {
	if w == nil || d == nil {
		return nil
	}
	var b strings.Builder
	header := "✗ 失败"
	if cmd := strings.TrimSpace(opts.Command); cmd != "" {
		header += "：" + cmd
	}
	if code := strings.TrimSpace(opts.Code); code != "" {
		header += "  [" + code + "]"
	}
	b.WriteString(header + "\n")
	if raw := strings.TrimSpace(opts.RawError); raw != "" {
		raw = strings.ReplaceAll(raw, "\r\n", "\n")
		b.WriteString("原始错误：" + raw + "\n")
	}
	b.WriteString("\n")

	b.WriteString(fmt.Sprintf("最可能原因（%s）：%s\n", confidenceLabel(d.Cause.Confidence), d.Cause.Summary))
	if len(d.Cause.Evidence) > 0 {
		b.WriteString("  依据：\n")
		for _, ev := range d.Cause.Evidence {
			b.WriteString(fmt.Sprintf("    - [%s] %s\n", ev.Source, ev.Text))
		}
	}
	if strings.TrimSpace(d.Cause.Limits) != "" {
		b.WriteString("  不能据此断定：" + d.Cause.Limits + "\n")
	}
	b.WriteString("\n")

	b.WriteString("建议下一步：\n")
	for i, a := range d.NextActions {
		b.WriteString(fmt.Sprintf("  %d. [%s] %s\n", i+1, actionKindLabel(a.Kind), a.Instruction))
		if strings.TrimSpace(a.Command) != "" {
			b.WriteString("     命令：" + a.Command + "\n")
		}
		if strings.TrimSpace(a.When) != "" {
			b.WriteString("     条件：" + a.When + "\n")
		}
	}
	if len(d.Avoid) > 0 {
		b.WriteString("  不要：\n")
		for _, item := range d.Avoid {
			b.WriteString("    - " + item + "\n")
		}
	}
	b.WriteString("\n")

	b.WriteString("人工介入点：" + interventionNeedLabel(d.HumanIntervention.Need) + "\n")
	if d.HumanIntervention.Need != protocol.DiagnosisInterventionNone {
		if strings.TrimSpace(d.HumanIntervention.Trigger) != "" {
			b.WriteString("  触发条件：" + d.HumanIntervention.Trigger + "\n")
		}
		b.WriteString("  由谁处理：" + interventionOwnerLabel(d.HumanIntervention.Owner) + "\n")
		b.WriteString("  做什么：" + d.HumanIntervention.Action + "\n")
		b.WriteString("  完成后如何继续：" + d.HumanIntervention.Resume + "\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func confidenceLabel(v string) string {
	switch v {
	case protocol.DiagnosisConfidenceConfirmed:
		return "已证实"
	case protocol.DiagnosisConfidenceLikely:
		return "较可能"
	default:
		return "无法判断"
	}
}

func actionKindLabel(kind string) string {
	switch kind {
	case protocol.DiagnosisActionRead:
		return "只读"
	case protocol.DiagnosisActionVerify:
		return "回读"
	case protocol.DiagnosisActionWait:
		return "等待"
	case protocol.DiagnosisActionRetry:
		return "重试"
	default:
		return kind
	}
}

func interventionNeedLabel(need string) string {
	switch need {
	case protocol.DiagnosisInterventionNone:
		return "不需要"
	case protocol.DiagnosisInterventionConditional:
		return "条件触发"
	case protocol.DiagnosisInterventionRequired:
		return "现在需要"
	default:
		return need
	}
}

func interventionOwnerLabel(owner string) string {
	switch owner {
	case protocol.DiagnosisOwnerUser:
		return "用户"
	case protocol.DiagnosisOwnerMaintainer:
		return "维护者"
	default:
		return owner
	}
}
