package failureguide

import (
	"fmt"
	"strings"

	"github.com/zhoushoujianwork/easyeda-agent/internal/protocol"
)

func ruleApplyStep(in Input) (*protocol.Diagnosis, bool) {
	if in.LocalKind != LocalApplyStep {
		return nil, false
	}
	step := nonEmpty(strings.TrimSpace(in.ApplyStep), "未知步骤")
	journalText := "journal 路径未记录"
	if in.JournalPath != "" {
		journalText = "journal=" + in.JournalPath
	}
	applyEvidence := evidence("apply", fmt.Sprintf("失败步骤=%s；%s", step, journalText))

	if in.Inner == nil {
		return &protocol.Diagnosis{
			RuleID:   "apply.step-failed",
			Category: protocol.DiagnosisCategoryState,
			Cause: protocol.DiagnosisCause{
				Summary:    fmt.Sprintf("Apply 在第 %s 步失败；该步骤未确认成功，原因未归类", step),
				Confidence: protocol.DiagnosisConfidenceConfirmed,
				Evidence:   []protocol.DiagnosisEvidence{applyEvidence, rawEvidence(in)},
				Limits:     "未匹配到更具体的失败原因；不能推断该步骤是否部分生效。",
			},
			NextActions: []protocol.NextAction{
				action(protocol.DiagnosisActionRead,
					"查看 journal 和失败步骤回执，确认已成功步骤、失败步骤及实际状态；不要从头重放整个 apply。"),
				action(protocol.DiagnosisActionVerify,
					"只读回读目标对象/文档状态，确认失败步骤是否部分生效；在确认前不要重放写入。"),
			},
			Avoid: []string{
				"不要从头重放整个 apply；已成功的步骤不会因重跑而回滚。",
				"不要用 `--resume` 跳过尚未确认实际状态的变更步骤。",
			},
			HumanIntervention: conditionalHuman(
				"无法从 journal、回执和回读判断失败原因、已完成范围或如何安全续跑",
				"确认已完成步骤和实际状态，决定补齐缺失内容或重新生成计划。",
				"修正或确认状态后，从回读结果和 journal 重新生成续跑范围，再执行并核对回执。",
			),
		}, true
	}

	inner := in.Inner
	cause := inner.Cause
	cause.Summary = fmt.Sprintf("Apply 在第 %s 步失败：%s", step, cause.Summary)
	ev := make([]protocol.DiagnosisEvidence, 0, len(inner.Cause.Evidence)+1)
	ev = append(ev, applyEvidence)
	ev = append(ev, inner.Cause.Evidence...)
	cause.Evidence = ev

	next := []protocol.NextAction{
		action(protocol.DiagnosisActionRead,
			fmt.Sprintf("查看 journal（%s）和失败步骤回执，确认已成功步骤和失败步骤；不要从头重放整个 apply。", journalText)),
	}
	for _, a := range inner.NextActions {
		if a.Kind == protocol.DiagnosisActionRetry {
			continue // replaced below with apply's explicit resume path
		}
		next = append(next, a)
	}
	if inner.HumanIntervention.Need != protocol.DiagnosisInterventionRequired {
		if !containsAction(next, protocol.DiagnosisActionVerify) {
			next = append(next, action(protocol.DiagnosisActionVerify,
				"只读回读目标对象/文档状态，确认失败步骤是否部分生效；确认前不要续跑写入。"))
		}
		next = append(next, retryAction(
			"失败原因处理完且实际状态已回读确认后，使用原 apply 命令加 `--resume` 从失败步骤继续；不要从头重放。",
			"已按失败原因处理、确认已完成步骤，并回读确认实际状态后"))
	}

	avoid := make([]string, 0, len(inner.Avoid)+2)
	avoid = append(avoid, "不要从头重放整个 apply；已成功的步骤不会因重跑而回滚。")
	for _, item := range inner.Avoid {
		if item != "" && !containsString(avoid, item) {
			avoid = append(avoid, item)
		}
	}
	if containsAction(next, protocol.DiagnosisActionRetry) {
		avoid = append(avoid, "不要在未处理失败原因或未回读实际状态时直接续跑。")
	}

	return &protocol.Diagnosis{
		RuleID:            "apply.step-failed",
		Category:          inner.Category,
		Cause:             cause,
		NextActions:       next,
		Avoid:             avoid,
		HumanIntervention: inner.HumanIntervention,
	}, true
}

func ruleFakeSuccess(in Input) (*protocol.Diagnosis, bool) {
	if !in.FakeSuccess {
		return nil, false
	}
	ev := []protocol.DiagnosisEvidence{rawEvidence(in)}
	if in.FailureRate > 0 || in.ConsecutiveFailures > 0 {
		ev = append(ev, evidence("write_health",
			fmt.Sprintf("近期写失败率 %.0f%%，连续失败 %d 次", in.FailureRate*100, in.ConsecutiveFailures)))
	}
	return &protocol.Diagnosis{
		RuleID:   "verification.fake-success",
		Category: protocol.DiagnosisCategoryVerification,
		Cause: protocol.DiagnosisCause{
			Summary:    "连接器返回了成功回执，但它自己的回读证明写入只部分落地（假成功）",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   ev,
			Limits:     "回读证明的是连接器观察到的对象差异；不能自动推出所有受影响对象。",
		},
		NextActions: []protocol.NextAction{
			action(protocol.DiagnosisActionVerify,
				"以新鲜只读回读确认哪些对象已落地、哪些仍然缺失，并保留原始回执。"),
			retryAction("只针对回读确认缺失的部分，按正常流程重新生成/校验最小补写动作。",
				"已回读确认缺失范围，并重新校验补写动作后"),
		},
		Avoid: []string{
			"不要因为 `ok:true` 就当作完整成功。",
			"不要整批重放；已经落地的对象可能被重复创建或覆盖。",
		},
		HumanIntervention: conditionalHuman(
			"回读无法明确哪些部分未落地，或补写会影响已落地对象",
			"审阅回读差异，确认需要补写的范围。",
			"只补写确认缺失的部分，并重新保存、回读验收。",
		),
	}, true
}

func unknownDiagnosis(in Input) *protocol.Diagnosis {
	ev := hasEvidence(in)
	next := []protocol.NextAction{}
	if strings.TrimSpace(in.Action) != "" {
		next = append(next, readAction("只读检查 daemon、连接器和窗口状态。", "easyeda health"))
	}
	if in.Mutates {
		next = append(next, action(protocol.DiagnosisActionVerify,
			"先只读回读目标对象和文档状态，确认这次失败是否部分生效；确认前不要重发写入。"))
	} else {
		next = append(next, action(protocol.DiagnosisActionRead,
			"保留完整错误，先做只读检查或回读目标状态；确认原因后再决定是否重试。"))
	}
	avoid := []string{"不要循环重试同一失败。"}
	if in.Mutates {
		avoid = append(avoid, "写入结果可能未知，不要重发写动作。")
	}
	return &protocol.Diagnosis{
		RuleID:   "unknown",
		Category: protocol.DiagnosisCategoryUnknown,
		Cause: protocol.DiagnosisCause{
			Summary:    "现有证据不足以判断最可能原因",
			Confidence: protocol.DiagnosisConfidenceUnknown,
			Evidence:   []protocol.DiagnosisEvidence{ev},
			Limits:     "没有匹配到可验证规则；不推断未观察到的原因。",
		},
		NextActions: next,
		Avoid:       avoid,
		HumanIntervention: conditionalHuman(
			"执行安全诊断后仍失败，或同一错误重复出现",
			"保留完整错误、命令和最近一次回执，检查 EasyEDA/连接器/命令行状态；怀疑工具缺陷时报告维护者。",
			"确认环境或修复后，先只读回读实际状态，再按正常流程继续。",
		),
	}
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func containsAction(actions []protocol.NextAction, kind string) bool {
	for _, a := range actions {
		if a.Kind == kind {
			return true
		}
	}
	return false
}
