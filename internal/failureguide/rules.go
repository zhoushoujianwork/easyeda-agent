package failureguide

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/zhoushoujianwork/easyeda-agent/internal/protocol"
)

type rule func(Input) (*protocol.Diagnosis, bool)

// rules are ordered by specificity: observed-state rules first, then stable
// error codes, then CLI-local failure classes, then guarded fallbacks.
var rules = []rule{
	ruleApplyStep,
	ruleFakeSuccess,
	ruleForegroundDocumentMismatch,
	ruleQueueBlocked,
	ruleQueueHealthUnverified,
	ruleHostWritePathStalled,
	ruleNoConnector,
	ruleStaleWindow,
	ruleAmbiguousTarget,
	ruleActionBusy,
	ruleUnknownAction,
	ruleHostAPIUnsupported,
	ruleResponseWindowMismatch,
	ruleDispatchFailed,
	rulePreconditionRefused,
	ruleInvalidRequest,
	ruleSchematicGeometryInvalid,
	ruleStaleRead,
	ruleDaemonUnavailable,
	ruleDecodeError,
	ruleLocalGuard,
	ruleLocalTargetMismatch,
	ruleLocalInput,
	rulePostcondition,
	rulePrimitiveNotFound,
	ruleInvalidState,
}

var foregroundDocRe = regexp.MustCompile(`needs a (pcb|schematic) document, but the foreground document is (pcb|schematic) "([^"]*)"`)

func ruleForegroundDocumentMismatch(in Input) (*protocol.Diagnosis, bool) {
	want, got, uuid := in.DocTypeWant, in.DocTypeGot, in.DocUUID
	source := "document.current"
	if want == "" || got == "" {
		m := foregroundDocRe.FindStringSubmatch(in.Message + " " + in.Detail)
		if len(m) != 4 {
			return nil, false
		}
		want, got, uuid = m[1], m[2], m[3]
		source = "error_message"
	}
	ev := []protocol.DiagnosisEvidence{
		evidence(source, fmt.Sprintf("前台文档类型是 %s（uuid=%s）", got, uuid)),
		evidence("action", fmt.Sprintf("动作 %s 需要 %s 文档", nonEmpty(in.Action, "该动作"), want)),
	}
	next := make([]protocol.NextAction, 0, 3)
	avoid := []string{}
	if in.Mutates {
		next = append(next, action(protocol.DiagnosisActionVerify,
			fmt.Sprintf("先只读回读当前 %s 文档和预期 %s 文档，确认这次失败没有造成误写或部分写入。", got, want)))
	}
	next = append(next,
		readAction("列出当前打开的文档并确认目标 "+want+" 文档及所属工程。", "easyeda doc ls"),
		retryAction(fmt.Sprintf("核对工程和目标文档 uuid 后，用 `--doc <uuid>` 重跑原命令，把它固定到目标 %s 文档。", want),
			fmt.Sprintf("已确认没有误写，且 `easyeda doc ls` 中找到目标 %s 文档后", want)),
	)
	if in.Mutates {
		avoid = append(avoid, "不要在前台文档未确认时重试写入，也不要靠切换前景窗口来赌目标。")
	}
	return &protocol.Diagnosis{
		RuleID:   "target.foreground-document-mismatch",
		Category: protocol.DiagnosisCategoryTarget,
		Cause: protocol.DiagnosisCause{
			Summary:    fmt.Sprintf("动作需要 %s 文档，但当前前台文档是 %s", want, got),
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   ev,
			Limits:     "只证明前台文档类型不符；不能证明目标文档已经在另一个窗口中打开。",
		},
		NextActions: next,
		Avoid:       avoid,
		HumanIntervention: conditionalHuman(
			fmt.Sprintf("`easyeda doc ls` 中没有唯一目标 %s 文档，或无法从任务确认目标工程/页面", want),
			"确认要操作的目标文档和页面；如果目标尚未打开，先在 EasyEDA 中打开并保存当前工作。",
			fmt.Sprintf("用 `--doc <uuid>` 固定确认的目标后重跑原命令，并核对返回的 context 身份。"),
		),
	}, true
}

func ruleQueueBlocked(in Input) (*protocol.Diagnosis, bool) {
	if in.Code != "CONNECTOR_QUEUE_BLOCKED" && !in.QueueBlocked {
		return nil, false
	}
	ev := []protocol.DiagnosisEvidence{}
	if in.QueueBypassOK {
		ev = append(ev, evidence("queue_probe", "旁路读 document.current 近期成功"))
	}
	if in.QueueWait != "" {
		text := "入队轻读 project.current 已 " + in.QueueWait + " 未返回"
		if in.QueueBlocker != "" {
			text += "；队首是 " + in.QueueBlocker
		}
		ev = append(ev, evidence("queue_probe", text))
	} else if in.QueueBlocker != "" {
		ev = append(ev, evidence("queue_probe", "队首是 "+in.QueueBlocker))
	}
	ev = append(ev, rawEvidence(in))
	next := []protocol.NextAction{
		action(protocol.DiagnosisActionWait, "等待 daemon 探测到队列恢复；期间不要发送会进入连接器队列的动作。"),
	}
	avoid := []string{}
	if in.Mutates {
		next = append(next, action(protocol.DiagnosisActionVerify,
			"队列恢复后先只读回读目标对象和文档状态，确认哪些写入已经落地，再决定是否补写。"))
		avoid = append(avoid, "不要重发写动作：队首 handler 仍可能稍后落地。")
	} else {
		next = append(next, retryAction("队列恢复后重新运行原只读命令。", "daemon 解除队列阻塞后"))
	}
	return &protocol.Diagnosis{
		RuleID:   "connector.queue-blocked",
		Category: protocol.DiagnosisCategoryEnvironment,
		Cause: protocol.DiagnosisCause{
			Summary:    "连接器单窗口 FIFO 被前一条动作堵住；本次动作没有发送",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   ev,
			Limits:     "只能证明队列被堵；不能证明队首动作最终是否落地。",
		},
		NextActions: next,
		Avoid:       avoid,
		HumanIntervention: conditionalHuman(
			"队列一直未恢复，或回读仍无法确认写入是否落地",
			"将 EasyEDA 窗口置于前台；仍未恢复时按正常流程重启 EasyEDA。",
			"重新运行只读回读核对实际状态，再按正常流程继续。",
		),
	}, true
}

func ruleQueueHealthUnverified(in Input) (*protocol.Diagnosis, bool) {
	if in.Code != "CONNECTOR_HEALTH_UNVERIFIED" && !in.QueueHealthUnverified {
		return nil, false
	}
	ev := []protocol.DiagnosisEvidence{rawEvidence(in)}
	if in.QueueWait != "" {
		ev = append(ev, evidence("queue_probe", "入队轻读已 "+in.QueueWait+" 未返回，且没有近期成功的旁路读"))
	}
	next := []protocol.NextAction{
		readAction("只读检查 daemon、连接器和窗口状态；在恢复前不要发送会入队的动作。", "easyeda health"),
	}
	avoid := []string{"不要重发写动作；当前连接器是否可用尚未确认。"}
	return &protocol.Diagnosis{
		RuleID:   "connector.health-unverified",
		Category: protocol.DiagnosisCategoryEnvironment,
		Cause: protocol.DiagnosisCause{
			Summary:    "连接器长时间没有回应，且没有近期成功的旁路读取，无法区分队列堵塞和编辑器无响应",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   ev,
			Limits:     "当前证据不足以判断是 FIFO 堵塞、编辑器无响应还是连接已失效。",
		},
		NextActions: next,
		Avoid:       avoid,
		HumanIntervention: conditionalHuman(
			"`easyeda health` 仍不能确认连接器可用，或旁路读取也没有响应",
			"将 EasyEDA 窗口置于前台，确认窗口未卡在弹窗；仍未恢复时按正常流程重启 EasyEDA，不要先重发写入。",
			"恢复后先只读回读目标状态，再按正常流程继续。",
		),
	}, true
}

func ruleHostWritePathStalled(in Input) (*protocol.Diagnosis, bool) {
	if in.WriteStallSuspected != "host-write-path-stalled" {
		return nil, false
	}
	ev := []protocol.DiagnosisEvidence{
		evidence("write_health", "连续多次写入超时，同时只读请求仍能返回；证据指向 EasyEDA 宿主写通道卡住"),
		rawEvidence(in),
	}
	return &protocol.Diagnosis{
		RuleID:   "host.write-path-stalled",
		Category: protocol.DiagnosisCategoryHost,
		Cause: protocol.DiagnosisCause{
			Summary:    "EasyEDA 宿主写通道在连续写入后卡住；仅重连连接器或重启 daemon 通常不能恢复",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   ev,
			Limits:     "无法从现有证据知道每次超时写入最终是否落地，必须先回读再补写。",
		},
		NextActions: []protocol.NextAction{
			action(protocol.DiagnosisActionWait, "停止后续写入和批量步骤，避免继续向宿主写通道加压。"),
		},
		Avoid: []string{
			"不要继续重发写入，也不要只靠重启 daemon 或重连连接器来恢复；这些动作不会清除宿主写通道阻塞。",
		},
		HumanIntervention: requiredHuman(
			protocol.DiagnosisOwnerUser,
			"尝试保存仍可保留的文档内容，按正常流程重启 EasyEDA Pro，再运行 `easyeda health` 确认宿主和连接器恢复。",
			"重新运行 `easyeda health` 和只读回读，确认实际状态；只补写已确认缺失的部分，不要重放整批步骤。",
		),
	}, true
}

func ruleNoConnector(in Input) (*protocol.Diagnosis, bool) {
	if in.Code != "NO_CONNECTOR" {
		return nil, false
	}
	ev := []protocol.DiagnosisEvidence{rawEvidence(in)}
	return &protocol.Diagnosis{
		RuleID:   "target.no-connector",
		Category: protocol.DiagnosisCategoryEnvironment,
		Cause: protocol.DiagnosisCause{
			Summary:    "当前没有可用的 EasyEDA 连接器窗口（或没有窗口匹配目标工程）",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   ev,
			Limits:     "不能判断是 EasyEDA 未打开、工程未打开、连接器未启用，还是 daemon 尚未连接上窗口。",
		},
		NextActions: []protocol.NextAction{
			readAction("只读检查 daemon、连接器和当前已连接窗口。", "easyeda health"),
		},
		Avoid: []string{"不要在连接器未连接时重试动作；本次请求没有发送到 EasyEDA。"},
		HumanIntervention: requiredHuman(
			protocol.DiagnosisOwnerUser,
			"打开目标 EasyEDA 工程并确认连接器扩展已连接；若 daemon 尚未启动，按正常流程启动 daemon。",
			"`easyeda health` 显示目标窗口后，重新运行原命令并核对返回的 windowId/context 身份。",
		),
	}, true
}

func ruleStaleWindow(in Input) (*protocol.Diagnosis, bool) {
	if in.Code != "STALE_WINDOW" {
		return nil, false
	}
	return &protocol.Diagnosis{
		RuleID:   "target.stale-window",
		Category: protocol.DiagnosisCategoryTarget,
		Cause: protocol.DiagnosisCause{
			Summary:    "请求使用的 windowId 已失效（窗口重连后 ID 会变化）；当前另有连接器窗口在线",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   []protocol.DiagnosisEvidence{rawEvidence(in)},
			Limits:     "回包列出的在线窗口不一定是目标任务；不能仅凭窗口数量自动选择目标。",
		},
		NextActions: []protocol.NextAction{
			readAction("核对当前在线窗口、工程和前台文档，确定目标窗口的新 ID。", "easyeda health"),
			retryAction("使用核对后的 `--project`（仅当唯一匹配时）或新的 `--window` 重跑原命令。",
				"`easyeda health` 确认目标工程和当前窗口后"),
		},
		Avoid: []string{"不要把旧 windowId 原样重试，也不要让 daemon 按工程名自动把动作转移到其他窗口。"},
		HumanIntervention: conditionalHuman(
			"无法从 `easyeda health` 唯一确定目标工程/窗口，或目标工程已不再打开",
			"确认要操作的具体工程和窗口；同名工程需要明确区分，必要时重新打开目标工程。",
			"传入明确的 `--project` 或 `--window` 后重新运行，并核对返回的窗口与文档身份。",
		),
	}, true
}

func ruleAmbiguousTarget(in Input) (*protocol.Diagnosis, bool) {
	if in.Code != "AMBIGUOUS_WINDOW" && in.Code != "AMBIGUOUS_PROJECT" {
		return nil, false
	}
	return &protocol.Diagnosis{
		RuleID:   "target.ambiguous-window",
		Category: protocol.DiagnosisCategoryTarget,
		Cause: protocol.DiagnosisCause{
			Summary:    "有多个连接器窗口匹配请求，daemon 不会猜测要操作哪一个，因此拒绝路由",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   []protocol.DiagnosisEvidence{rawEvidence(in)},
			Limits:     "连接器版本和连接先后顺序不能证明目标归属。",
		},
		NextActions: []protocol.NextAction{
			readAction("列出已连接窗口及其工程/文档上下文，确定唯一目标。", "easyeda health"),
			retryAction("用明确的 `--project`（仅当唯一匹配时）或 `--window` 重跑原命令。",
				"已根据 `easyeda health` 明确唯一目标窗口后"),
		},
		Avoid: []string{"不要靠重试或同时向多个窗口发送来消除歧义。"},
		HumanIntervention: conditionalHuman(
			"无法从当前任务或窗口列表确定应操作哪个工程/窗口",
			"确认目标工程和窗口；同名工程或同一工程多窗口时必须明确指定。",
			"传入明确的 `--project` 或 `--window` 后重新运行，并核对返回身份。",
		),
	}, true
}

func ruleActionBusy(in Input) (*protocol.Diagnosis, bool) {
	if in.Code != "ACTION_BUSY" {
		return nil, false
	}
	return &protocol.Diagnosis{
		RuleID:   "window.action-busy",
		Category: protocol.DiagnosisCategoryState,
		Cause: protocol.DiagnosisCause{
			Summary:    "同一窗口已有写入/文档切换正在校验，或同一长动作仍在执行；daemon 拒绝并发或重入",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   []protocol.DiagnosisEvidence{rawEvidence(in)},
			Limits:     "不能证明前一个动作最终会成功或何时结束。",
		},
		NextActions: []protocol.NextAction{
			action(protocol.DiagnosisActionWait, "等待正在进行的动作结束；期间不要并发重发或切换文档。"),
			retryAction("确认前一个动作已经结束并完成回读后，再重新运行原命令。",
				"前一个动作已结束，且 `easyeda health`/回读确认窗口空闲后"),
		},
		Avoid: []string{"不要并发写入、切换文档或用重试堆叠第二个长动作。"},
		HumanIntervention: conditionalHuman(
			"等待后窗口仍长期被占用，或动作在后台窗口一直不结束",
			"将 EasyEDA 窗口置于前台并等待前一个动作结束；仍不结束时按正常流程重启 EasyEDA，先回读实际状态。",
			"确认窗口空闲且实际状态已回读后，再重新运行原命令。",
		),
	}, true
}

func ruleUnknownAction(in Input) (*protocol.Diagnosis, bool) {
	if in.Code != "UNKNOWN_ACTION" {
		return nil, false
	}
	return &protocol.Diagnosis{
		RuleID:   "tool.unknown-action",
		Category: protocol.DiagnosisCategoryTool,
		Cause: protocol.DiagnosisCause{
			Summary:    "当前 daemon/连接器不支持这个动作：CLI 与 daemon 版本可能不一致，或动作名不在其支持目录中",
			Confidence: protocol.DiagnosisConfidenceLikely,
			Evidence:   []protocol.DiagnosisEvidence{rawEvidence(in)},
			Limits:     "仅凭该错误不能区分 daemon 过旧、CLI 过新还是动作拼写/调用方式错误。",
		},
		NextActions: []protocol.NextAction{
			readAction("核对 CLI、daemon 和连接器版本。", "easyeda health"),
			readAction("核对当前 CLI 实际注册的动作清单。", "easyeda actions"),
		},
		Avoid: []string{"不要在版本未对齐时循环重试同一动作。"},
		HumanIntervention: requiredHuman(
			protocol.DiagnosisOwnerUser,
			"按正常流程让 CLI 与 daemon 使用同一版本；若版本一致仍报不支持，保留命令、动作名和版本信息并报告维护者。",
			"版本修复后先运行 `easyeda health` 确认，再重新运行原命令。",
		),
	}, true
}

func ruleHostAPIUnsupported(in Input) (*protocol.Diagnosis, bool) {
	if in.Code != "HOST_API_UNSUPPORTED" {
		return nil, false
	}
	return &protocol.Diagnosis{
		RuleID:   "tool.host-api-unsupported",
		Category: protocol.DiagnosisCategoryTool,
		Cause: protocol.DiagnosisCause{
			Summary:    "当前 EasyEDA 宿主不支持该动作所需的接口或参数",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   []protocol.DiagnosisEvidence{fullErrorEvidence(in)},
			Limits:     "错误信息不证明其他宿主版本或其他动作也不可用。",
		},
		NextActions: []protocol.NextAction{
			readAction("查看当前 EasyEDA 宿主与连接器版本。", "easyeda health"),
		},
		Avoid: []string{"不要用 `debug.exec_js`、手工改画布或其他绕过方式替代缺失的 typed 接口。"},
		HumanIntervention: requiredHuman(
			protocol.DiagnosisOwnerUser,
			"按正常流程升级 EasyEDA/连接器，或改用当前宿主支持的替代流程；无法替代时停止该写入。",
			"确认 `easyeda health` 中宿主版本满足要求后，再重跑原命令或走已确认的替代流程。",
		),
	}, true
}

func ruleResponseWindowMismatch(in Input) (*protocol.Diagnosis, bool) {
	if in.Code != "RESPONSE_WINDOW_MISMATCH" {
		return nil, false
	}
	next := []protocol.NextAction{
		readAction("核对当前连接器窗口与目标窗口身份。", "easyeda health"),
	}
	if in.Mutates {
		next = append(next, action(protocol.DiagnosisActionVerify,
			"回读目标窗口和工程，确认刚才的动作是否已落到某个窗口；在身份查清前不要重试写入。"))
	}
	avoid := []string{"不要采信这次响应里看似成功的结果或工件。"}
	if in.Mutates {
		avoid = append(avoid, "不要重发写动作，直到确认动作没有落在其他窗口。")
	}
	return &protocol.Diagnosis{
		RuleID:   "tool.response-window-mismatch",
		Category: protocol.DiagnosisCategoryTool,
		Cause: protocol.DiagnosisCause{
			Summary:    "连接器回包携带的窗口身份与 daemon 路由的窗口不一致，本次响应不可信",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   []protocol.DiagnosisEvidence{fullErrorEvidence(in)},
			Limits:     "不能证明动作实际落在哪个窗口，也不能证明没有落地。",
		},
		NextActions: next,
		Avoid:       avoid,
		HumanIntervention: conditionalHuman(
			"`easyeda health` 不能解释窗口不一致，或同一问题再次出现",
			"保留原始响应、windowId 和版本信息，联系维护者排查 daemon/连接器路由与回包身份问题。",
			"身份核对完成并确认实际状态后，再按正常流程继续。",
		),
	}, true
}

func ruleDispatchFailed(in Input) (*protocol.Diagnosis, bool) {
	if in.Code != "DISPATCH_FAILED" && in.LocalKind != LocalTransportTimeout && in.LocalKind != LocalTransportError {
		return nil, false
	}
	if in.LocalKind == LocalTransportTimeout {
		return transportDiagnosis(in, "transport.timeout",
			"请求未在预算内收到 daemon 回执；如果请求已经送达，写入结果未知",
			"不能判断请求是否已送达，或宿主是否已经完成/稍后完成写入。"), true
	}
	if in.LocalKind == LocalTransportError {
		return transportDiagnosis(in, "transport.connection-failed",
			"与 daemon 的传输中断或响应读取失败；如果请求已经送达，写入结果未知",
			"不能判断请求是否在连接中断前已送达，或宿主是否已经完成写入。"), true
	}
	return transportDiagnosis(in, "connector.dispatch-failed",
		"连接器未在预算内返回回执（超时或断连）；如果请求已经送达，写入结果未知",
		"仅凭超时/断连不能判断请求是否已送达、宿主是否已完成或稍后落地。"), true
}

func transportDiagnosis(in Input, ruleID, causeSummary, limits string) *protocol.Diagnosis {
	ev := []protocol.DiagnosisEvidence{fullErrorEvidence(in)}
	if in.LocalKind == "" && in.HTTPStatus != 0 {
		ev = append(ev, evidence("http_status", fmt.Sprintf("daemon 返回 HTTP %d", in.HTTPStatus)))
	}
	if in.Mutates {
		return &protocol.Diagnosis{
			RuleID:   ruleID,
			Category: protocol.DiagnosisCategoryVerification,
			Cause: protocol.DiagnosisCause{
				Summary:    causeSummary,
				Confidence: protocol.DiagnosisConfidenceLikely,
				Evidence:   ev,
				Limits:     limits,
			},
			NextActions: []protocol.NextAction{
				readAction("先只读确认 daemon、连接器和窗口已恢复。", "easyeda health"),
				action(protocol.DiagnosisActionVerify,
					"连接恢复后只读回读目标对象和文档状态，确认写入是否已落地或部分落地；在回读前不要重发写入。"),
			},
			Avoid: []string{"不要重发写动作：超时或断连不会取消已经发出的调用，写入可能稍后落地。"},
			HumanIntervention: conditionalHuman(
				"连接器未恢复，或回读仍无法确认写入结果",
				"检查 EasyEDA 窗口和连接器状态；必要时将窗口置于前台，并按正常流程重启 EasyEDA。",
				"重新运行 `easyeda health`，再只读回读实际状态；确认缺少什么后只补写缺失部分。",
			),
		}
	}
	return &protocol.Diagnosis{
		RuleID:   ruleID,
		Category: protocol.DiagnosisCategoryEnvironment,
		Cause: protocol.DiagnosisCause{
			Summary:    causeSummary,
			Confidence: protocol.DiagnosisConfidenceLikely,
			Evidence:   ev,
			Limits:     limits,
		},
		NextActions: []protocol.NextAction{
			readAction("只读检查 daemon、连接器和窗口状态。", "easyeda health"),
			retryAction("连接器恢复后重新运行原只读命令。", "`easyeda health` 显示连接器恢复后"),
		},
		Avoid: []string{"不要在连接器尚未恢复时循环重试。"},
		HumanIntervention: conditionalHuman(
			"连接器未恢复，或同一只读动作持续超时",
			"将 EasyEDA 窗口置于前台并恢复连接器；必要时按正常流程重启 EasyEDA。",
			"`easyeda health` 确认恢复后重新运行该只读命令。",
		),
	}
}

func rulePreconditionRefused(in Input) (*protocol.Diagnosis, bool) {
	if in.Code != "PRECONDITION_REFUSED" {
		return nil, false
	}
	return &protocol.Diagnosis{
		RuleID:   "state.precondition-refused",
		Category: protocol.DiagnosisCategoryState,
		Cause: protocol.DiagnosisCause{
			Summary:    "请求在写入前被前置条件检查拒绝；本次动作没有执行",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   []protocol.DiagnosisEvidence{fullErrorEvidence(in)},
			Limits:     "具体是哪条前置条件不满足，需要以 `error.detail` 或新鲜回读为准。",
		},
		NextActions: []protocol.NextAction{
			retryAction("按 `error.detail` 修正请求参数或目标状态后，重新运行原命令。", "已按错误详情修正参数或目标状态后"),
		},
		Avoid: []string{"不要用完全相同的参数重复提交。"},
		HumanIntervention: conditionalHuman(
			"无法根据 `error.detail` 自行修正，或需要改变设计/授权范围",
			"确认期望操作、目标对象和可接受的处理方式。",
			"修正后重新运行原命令，并核对新鲜回读。",
		),
	}, true
}

func ruleInvalidRequest(in Input) (*protocol.Diagnosis, bool) {
	switch in.Code {
	case "BAD_REQUEST", "ACTION_REQUIRED", "MISSING_PAYLOAD_FIELD":
	default:
		return nil, false
	}
	return &protocol.Diagnosis{
		RuleID:   "input.invalid-request",
		Category: protocol.DiagnosisCategoryInput,
		Cause: protocol.DiagnosisCause{
			Summary:    "请求缺少必填字段、格式不合法或字段类型不符合要求；动作没有执行",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   []protocol.DiagnosisEvidence{fullErrorEvidence(in)},
			Limits:     "错误信息未列出的其他字段仍可能不合法。",
		},
		NextActions: []protocol.NextAction{
			retryAction("按错误信息修正请求字段或命令参数后重新运行。", "已修正错误信息指出的字段或参数后"),
		},
		Avoid:             []string{"不要用相同请求内容重复提交。"},
		HumanIntervention: noHuman(),
	}, true
}

func ruleSchematicGeometryInvalid(in Input) (*protocol.Diagnosis, bool) {
	if in.Code != "SCHEMATIC_GEOMETRY_INVALID" {
		return nil, false
	}
	return &protocol.Diagnosis{
		RuleID:   "state.schematic-geometry-invalid",
		Category: protocol.DiagnosisCategoryState,
		Cause: protocol.DiagnosisCause{
			Summary:    "候选几何没有通过原理图几何守卫，写入在发送前被拒绝（具体规则和对象在 `error.detail` 中）",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   []protocol.DiagnosisEvidence{fullErrorEvidence(in)},
			Limits:     "该回执只说明候选几何违反已启用的守卫规则，不证明目标布局在几何上无解。",
		},
		NextActions: []protocol.NextAction{
			retryAction("按 `error.detail` 指出的规则、对象和坐标修正候选几何或连线，重新生成后运行原命令。",
				"已按 `error.detail` 修正候选几何，并重新生成候选后"),
		},
		Avoid: []string{"不要放宽或绕过几何守卫来让同一候选通过。"},
		HumanIntervention: conditionalHuman(
			"`error.detail` 指出的冲突无法通过修正候选解决，或需要改变布局/连接意图",
			"确认该几何约束与设计意图是否冲突，决定修改候选还是调整设计约束。",
			"修正后重新生成候选并运行原命令，核对回执和新鲜回读。",
		),
	}, true
}

func ruleStaleRead(in Input) (*protocol.Diagnosis, bool) {
	if in.Code != "STALE_READ" {
		return nil, false
	}
	return &protocol.Diagnosis{
		RuleID:   "state.stale-read-refused",
		Category: protocol.DiagnosisCategoryState,
		Cause: protocol.DiagnosisCause{
			Summary:    "旧版 daemon 以 STALE_READ 拒绝了基于旧状态的读取；当前版本通常返回带 staleRisk 的读取结果",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   []protocol.DiagnosisEvidence{rawEvidence(in)},
			Limits:     "不能把旧状态缓存当成刷新后的最终状态。",
		},
		NextActions: []protocol.NextAction{
			action(protocol.DiagnosisActionRead,
				"先保存当前文档，再运行 `easyeda doc reload` 并重新读取；未保存前不要直接重载，也可按正常流程升级 daemon。"),
		},
		Avoid: []string{"不要在未保存时直接重载，也不要把重载前的缓存当作结果。"},
		HumanIntervention: conditionalHuman(
			"保存或重载失败，或需要决定是否升级旧版 daemon",
			"确认未保存的修改已保留，并在需要时按正常流程升级 daemon。",
			"保存、重载并重新读取成功后，再继续原操作。",
		),
	}, true
}

func ruleDaemonUnavailable(in Input) (*protocol.Diagnosis, bool) {
	if in.LocalKind != LocalDaemonUnavailable && !strings.Contains(strings.ToLower(in.Message), "no easyeda-agent daemon found") {
		return nil, false
	}
	return &protocol.Diagnosis{
		RuleID:   "environment.daemon-unavailable",
		Category: protocol.DiagnosisCategoryEnvironment,
		Cause: protocol.DiagnosisCause{
			Summary:    "当前主机和端口范围内没有发现可用的 easyeda-agent daemon；请求没有发送",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   []protocol.DiagnosisEvidence{rawEvidence(in)},
			Limits:     "不能区分 daemon 尚未启动、已退出、host/ports 配置不符，还是启动阶段失败。",
		},
		NextActions: []protocol.NextAction{
			readAction("只读检查当前 host/ports 上是否有可用 daemon。", "easyeda health"),
			retryAction("daemon 可用后重新运行原命令。", "`easyeda health` 找到可用 daemon 后"),
		},
		Avoid: []string{"不要在 daemon 不可达时绕过 typed 链路直接操作编辑器或工程文件。"},
		HumanIntervention: conditionalHuman(
			"无法启动 daemon，或 `easyeda health` 仍找不到预期实例（例如 host/ports 配置不符）",
			"确认使用的 `--host`/`--ports` 与目标 daemon 一致；按正常流程启动 daemon，必要时查看 daemon 日志。",
			"`easyeda health` 成功后重新运行原命令，并核对返回身份。",
		),
	}, true
}

func ruleDecodeError(in Input) (*protocol.Diagnosis, bool) {
	if in.LocalKind != LocalDecodeError {
		return nil, false
	}
	next := []protocol.NextAction{
		readAction("先核对 CLI、daemon 和连接器版本。", "easyeda health"),
	}
	if in.Mutates {
		next = append(next, action(protocol.DiagnosisActionVerify,
			"只读回读目标对象和文档状态，确认动作是否已经落地；不要直接重发写入。"))
	} else {
		next = append(next, retryAction("版本和响应恢复正常后重新运行原只读命令。",
			"已确认 CLI 与 daemon 版本匹配且 `easyeda health` 正常后"))
	}
	avoid := []string{"不要忽略无法解析的响应并假定动作成功或失败。"}
	if in.Mutates {
		avoid = append(avoid, "不要重发写动作，直到回读确认实际状态。")
	}
	return &protocol.Diagnosis{
		RuleID:   "tool.response-decode-failed",
		Category: protocol.DiagnosisCategoryTool,
		Cause: protocol.DiagnosisCause{
			Summary:    "daemon 返回了无法解析的响应（可能是版本不匹配、响应不完整或超出大小限制）",
			Confidence: protocol.DiagnosisConfidenceLikely,
			Evidence:   []protocol.DiagnosisEvidence{rawEvidence(in)},
			Limits:     "无法从坏响应判断动作在 daemon/连接器侧是否已经执行。",
		},
		NextActions: next,
		Avoid:       avoid,
		HumanIntervention: conditionalHuman(
			"`easyeda health` 显示版本异常，或无法解析的响应重复出现",
			"保留命令、CLI/daemon/连接器版本和原始响应片段，必要时升级到匹配版本或报告维护者。",
			"版本或解析问题修复后，先只读回读实际状态，再重新运行原命令。",
		),
	}, true
}

func ruleLocalGuard(in Input) (*protocol.Diagnosis, bool) {
	if in.LocalKind != LocalGuard {
		return nil, false
	}
	return &protocol.Diagnosis{
		RuleID:   "input.local-guard-refused",
		Category: protocol.DiagnosisCategoryInput,
		Cause: protocol.DiagnosisCause{
			Summary:    "本地前置守卫在发送前拒绝了动作；本次没有发出请求",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   []protocol.DiagnosisEvidence{rawEvidence(in)},
			Limits:     "守卫可能检查参数、文档固定条件、dry-run 或授权条件；具体原因以错误文本为准。",
		},
		NextActions: []protocol.NextAction{
			retryAction("按错误信息修正参数、文档固定条件或所需确认后，重新运行原命令。",
				"已按错误信息完成修正，或已通过正常确认流程获得授权后"),
		},
		Avoid: []string{"不要绕过守卫、伪造强制参数或把本诊断当作写入授权。"},
		HumanIntervention: conditionalHuman(
			"错误信息要求用户授权、确认设计/布局变更，或无法自行满足守卫条件",
			"按正常确认流程决定是否授权该动作及其范围；是否授权不由本诊断决定。",
			"获得正常授权或完成修正后重试，并核对回执与回读。",
		),
	}, true
}

func ruleLocalTargetMismatch(in Input) (*protocol.Diagnosis, bool) {
	if in.LocalKind != LocalTargetMismatch {
		return nil, false
	}
	return &protocol.Diagnosis{
		RuleID:   "target.response-target-mismatch",
		Category: protocol.DiagnosisCategoryTarget,
		Cause: protocol.DiagnosisCause{
			Summary:    "动作回包中的工程或文档身份与预期目标不一致；窗口可能已切换，或目标参数与当前窗口不符",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   []protocol.DiagnosisEvidence{rawEvidence(in)},
			Limits:     "回包身份不符说明不能继续沿用该结果做写入，但不能证明窗口切换的原因。",
		},
		NextActions: []protocol.NextAction{
			readAction("核对当前窗口的工程、前台文档和窗口 ID，确认哪个窗口才是目标。", "easyeda health"),
			retryAction("用核对后的目标参数重新运行原命令；不要沿用旧窗口或旧计划继续写入。",
				"已根据 `easyeda health` 确认目标工程/窗口与回包身份一致后"),
		},
		Avoid: []string{"不要在工程或文档身份不一致时继续写入，也不要只换一个窗口 ID 重放旧计划。"},
		HumanIntervention: conditionalHuman(
			"无法确认哪个窗口属于目标工程，或窗口已经切换且目标文档不再打开",
			"确认目标工程和窗口；必要时重新打开目标 PCB/页面，并固定新的窗口或项目目标。",
			"重新运行 `easyeda health` 和原命令，核对回包身份后再继续。",
		),
	}, true
}

func ruleLocalInput(in Input) (*protocol.Diagnosis, bool) {
	if in.LocalKind != LocalInput {
		return nil, false
	}
	return &protocol.Diagnosis{
		RuleID:   "input.command-invalid",
		Category: protocol.DiagnosisCategoryInput,
		Cause: protocol.DiagnosisCause{
			Summary:    "命令、参数或输入在本地校验阶段未通过；没有执行目标操作",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   []protocol.DiagnosisEvidence{rawEvidence(in)},
			Limits:     "仅凭错误文本不能保证修正这一处后其余参数都合法。",
		},
		NextActions: []protocol.NextAction{
			retryAction("按错误信息修正命令或参数后重新运行；需要时先查看对应命令的 `--help`。",
				"已修正错误信息指出的命令或参数后"),
		},
		Avoid:             []string{"不要用完全相同的命令/参数重试。"},
		HumanIntervention: noHuman(),
	}, true
}

func rulePostcondition(in Input) (*protocol.Diagnosis, bool) {
	if in.LocalKind != LocalPostcondition {
		return nil, false
	}
	lower := strings.ToLower(in.Message + " " + in.Detail)
	saveUnconfirmed := strings.HasSuffix(in.Action, ".save") || strings.Contains(lower, "save was not confirmed")
	summary := "命令收到了回执，但写入/回读后置条件未满足（结果未确认、部分生效或未通过校验）"
	limits := "回执未确认不等于数据一定没有保存或写入。"
	verifyInstruction := "先只读回读目标对象和文档状态，确认实际已生效范围；不要直接重发写入或重载工程。"
	if saveUnconfirmed {
		summary = "保存回执没有确认 `saved:true`，保存结果未被确认或只部分完成"
		limits = "没有确认保存不等于内容一定没有写入磁盘。"
		verifyInstruction = "保留当前文档状态，不要直接重载；先通过只读回读确认当前文档和对象状态，再决定是否重新保存。"
	}
	return &protocol.Diagnosis{
		RuleID:   "verification.postcondition-failed",
		Category: protocol.DiagnosisCategoryVerification,
		Cause: protocol.DiagnosisCause{
			Summary:    summary,
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   []protocol.DiagnosisEvidence{rawEvidence(in)},
			Limits:     limits,
		},
		NextActions: []protocol.NextAction{
			action(protocol.DiagnosisActionVerify, verifyInstruction),
		},
		Avoid: []string{"不要直接重放写入或重载工程；可能丢失未保存修改或产生重复对象。"},
		HumanIntervention: conditionalHuman(
			"回读无法确认实际已生效范围，或需要决定补写、恢复或重载",
			"确认当前文档与目标状态，决定保留、补写或恢复方式；涉及重载前先保留可保存的内容。",
			"人工确认后按正常流程回读并继续。",
		),
	}, true
}

func rulePrimitiveNotFound(in Input) (*protocol.Diagnosis, bool) {
	if in.Code != "PRIMITIVE_NOT_FOUND" {
		return nil, false
	}
	return &protocol.Diagnosis{
		RuleID:   "state.primitive-not-found",
		Category: protocol.DiagnosisCategoryState,
		Cause: protocol.DiagnosisCause{
			Summary:    "目标图元在当前文档中不存在（可能已被删除、重建，或引用的 ID 已过期）",
			Confidence: protocol.DiagnosisConfidenceConfirmed,
			Evidence:   []protocol.DiagnosisEvidence{rawEvidence(in)},
			Limits:     "不能仅凭旧快照判断当前页面是否还有其他等价对象。",
		},
		NextActions: []protocol.NextAction{
			retryAction("重新只读读取当前页面/对象清单，从新鲜回读确认目标身份后再执行或重新生成计划。",
				"已从新鲜回读确认目标对象或新的身份后"),
		},
		Avoid: []string{"不要继续使用旧快照或旧 ID 重放写入。"},
		HumanIntervention: conditionalHuman(
			"新鲜回读中找不到预期对象，或无法判断对象是否被有意删除",
			"确认目标对象是否应存在，以及是否需要调整设计/重建对象。",
			"从新鲜回读重新确认目标后，再重新生成计划并继续。",
		),
	}, true
}

func ruleInvalidState(in Input) (*protocol.Diagnosis, bool) {
	if in.Code != "INVALID_STATE" {
		return nil, false
	}
	return &protocol.Diagnosis{
		RuleID:   "state.invalid-state",
		Category: protocol.DiagnosisCategoryState,
		Cause: protocol.DiagnosisCause{
			Summary:    "EasyEDA 当前状态不满足该动作的前置条件（页面、交互状态或对象状态可能已变化）",
			Confidence: protocol.DiagnosisConfidenceLikely,
			Evidence:   []protocol.DiagnosisEvidence{rawEvidence(in)},
			Limits:     "`INVALID_STATE` 不区分请求错误和编辑器状态异常，需要回读确认。",
		},
		NextActions: []protocol.NextAction{
			readAction("只读检查 daemon、连接器、窗口和当前文档状态。", "easyeda health"),
			action(protocol.DiagnosisActionVerify, "回读当前文档和目标对象，确认实际状态后再决定下一步。"),
		},
		Avoid: []string{"不要在未回读的情况下重放动作。"},
		HumanIntervention: conditionalHuman(
			"回读后仍无法解释状态不匹配，或窗口停在不明确的交互状态",
			"检查 EasyEDA 是否有未处理弹窗或未完成交互；确认当前目标页面/对象。",
			"状态确认后按正常流程重新运行，并核对回执与回读。",
		),
	}, true
}

func nonEmpty(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
