# 失败诊断

命令失败时，CLI 会在 `stderr` 输出固定三段式块：**最可能原因 / 建议下一步 / 人工介入点**。动作响应的 JSON 顶层可能同时带有 `diagnosis`（旧版 daemon 没有时，CLI 用相同规则从 `error` 本地生成并只渲染到 `stderr`）。原始 `error.code/message/detail`、`ok`、退出码和保存/回读字段保持原样。

## 怎么读

- **最可能原因**：看 `diagnosis.cause.summary`、`confidence`、`evidence` 和 `limits`。`confirmed` 是已有证据证实，`likely` 是现有证据下最可能解释，`unknown` 表示证据不足，不能当事实推断。
- **建议下一步**：严格按 `nextActions` 顺序执行。`read`/`wait`/`verify` 是只读或等待；只有 `retry` 可能再次写入，且带有 `when` 前置条件，条件未满足前不得执行。`command` 只是可直接运行的建议命令，不能绕过当前授权。
- **不要**：`avoid` 中的动作是硬性禁止项。写超时、断连、队列阻塞、部分写入或保存未确认时，不要盲重试写入，先只读回读实际状态。
- **人工介入点**：`humanIntervention.need` 为 `none` 时可自动按下一步处理；`conditional` 时先执行安全步骤，出现 `trigger` 就必须停下；`required` 时立即停止自动写入/重试，只做人工处理前的只读检查。`resume` 说明人工处理完如何重新进入（通常先回读，再继续）。

## 边界

- 失败诊断是**只读的处置建议**，不是写入授权、放行或设计验收结果；人工确认也不替代既有授权门禁。
- 诊断不会自动重试或修改工程。Agent 仍须遵守写入授权、先回读再补写、`save → doc reload → fresh readback` 等规则。
- `pcb drc`、`pcb check`、布局/布线求解等命令正常结束但报告 `passed:false` 时，使用各自的 `findings`/`blockers`，不套用本失败诊断。
- 人工步骤只涉及环境恢复、授权/确认、设计取舍或报告工具问题；不要用 GUI 改画布、`debug.exec_js` 或手工编辑工程文件来绕过 typed 流程。
- 诊断字段为 `schemaVersion:1`；CLI 会拒绝不合法或未知版本的 daemon 诊断并回退到本地规则/原始错误。Agent 遇到缺失、未知版本、缺少证据或与原始错误矛盾的内容时，同样以原始 `error` 和本文件的安全原则为准，不猜测原因。
- 已知规则只把错误码和首个事实分句放进 `evidence`；旧消息里的“下一步”文字不会复制进来。需要完整上下文时看原始错误行或 JSON `error`。
