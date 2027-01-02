# 失败诊断设计

失败诊断让每次执行类失败都能直接回答三件事：**最可能原因、建议下一步动作、人工介入点**。它是原始错误的附加解释，不是写入授权，也不替换设计检查报告。

## 目标与边界

覆盖：

- daemon 路由、窗口/文档/工程身份、连接器队列与健康、超时/断连、宿主/工具能力、写入后置校验等执行类失败；
- CLI 本地失败：daemon 不可达、传输超时/断连、响应解码失败、本地前置守卫拒绝、参数/命令错误；
- `easyeda apply` 的步骤失败：保留失败步骤与 journal 上下文；
- daemon 返回 `ok:true` 但连接器自身回读证明只部分落地的“假成功”。

不覆盖：

- `pcb drc`、`pcb check`、`pcb layout solve/route` 等命令正常结束但报告检查未通过的情况；它们继续使用已有的 `findings`、`blockers` 和求解诊断。
- `pcb stage`、`workflow advance` 等流程/设计门禁和人工签字失败；它们已打印具体的门禁事实和修复路径，不以通用失败诊断替代。
- 外部脚本（如 `bom-enrich`）自己输出到 stderr 的失败；工具无法从退出码可靠判断原因。
- 自动修复、自动重试、放宽检查或绕过授权。失败诊断只描述证据与建议，是否执行仍由调用方按授权和流程决定。

## 数据模型

动作响应顶层增加可选字段 `diagnosis`，协议类型位于 `internal/protocol/diagnosis.go`：

```json
{
  "ok": false,
  "error": { "code": "CONNECTOR_QUEUE_BLOCKED", "message": "...", "detail": "..." },
  "diagnosis": {
    "schemaVersion": 1,
    "ruleId": "connector.queue-blocked",
    "category": "environment",
    "cause": {
      "summary": "连接器单窗口 FIFO 被前一条动作堵住；本次动作没有发送",
      "confidence": "confirmed",
      "evidence": [
        { "source": "queue_probe", "text": "旁路读 document.current 近期成功" }
      ],
      "limits": "只能证明队列被堵；不能证明队首动作最终是否落地。"
    },
    "nextActions": [
      { "kind": "wait", "instruction": "等待 daemon 探测到队列恢复；期间不要发送会入队的动作。" },
      { "kind": "verify", "instruction": "队列恢复后先只读回读目标状态，再决定是否补写。" }
    ],
    "avoid": ["不要重发写动作：队首 handler 仍可能稍后落地。"],
    "humanIntervention": {
      "need": "conditional",
      "trigger": "队列一直未恢复，或回读仍无法确认写入是否落地",
      "owner": "user",
      "action": "将 EasyEDA 窗口置于前台；仍未恢复时按正常流程重启 EasyEDA。",
      "resume": "重新运行只读回读核对实际状态，再按正常流程继续。"
    }
  }
}
```

字段约束：

| 字段 | 含义 |
| --- | --- |
| `ruleId` | 稳定规则 ID，用于回归与后续统计 |
| `category` | `input` / `target` / `environment` / `permission` / `state` / `host` / `tool` / `verification` / `unknown` |
| `cause.confidence` | `confirmed`（直接证据证实）、`likely`（现有证据下最可能）、`unknown`（证据不足，不猜测） |
| `cause.evidence[]` | 实际观测：错误码/响应字段、已有只读探针、健康状态、本地校验结果等；最多保留必要文本 |
| `cause.limits` | 当前证据不能推出的结论，尤其是写入是否落地 |
| `nextActions[].kind` | `read`（只读检查）、`verify`（只读回读）、`wait`、`retry`（可能写入） |
| `nextActions[].when` | `retry` 必填，说明执行前置条件 |
| `avoid[]` | 硬性禁止项，尤其是“写结果未知时不要重发” |
| `humanIntervention.need` | `none` / `conditional`（出现 `trigger` 时停下）/ `required`（立即停止自动写入/重试） |
| `humanIntervention.owner` | `user` / `maintainer`（非 `none` 时必填） |

`Diagnosis` 的校验规则位于 `internal/failureguide.Validate`：至少一条证据、至少一个下一步、`retry` 必须有 `when`、`conditional` 必须有 `trigger`、`required` 不得带 `retry`、`none` 不得携带人工字段等。`Diagnose` 只输出通过校验的单条诊断；规则输出无效时退回 `unknown`。

## 生成与职责

规则目录在 `internal/failureguide`，采用确定性 Go 规则，不调用模型、不访问网络。规则按优先级匹配：具体状态证据规则 > 稳定错误码映射 > CLI 本地失败类 > 兜底；只取第一条有效规则。

- **daemon**：在 `writeActionResponse` 统一附加诊断（已有诊断不覆盖）。现有探针和状态成为规则证据：
  - `explainDocTypeMismatch` 的 `document.current` 探测结果；
  - 队列堵塞/健康未知规则的旁路与入队探针结果；
  - `writeHealth` 的假成功与连续写超时证据；
  - 路由（无连接器/旧窗口/歧义）、未知动作、宿主接口不支持、响应窗口不一致等状态。
- **CLI**：先用 `Validate` 校验 daemon 提供的 `diagnosis`；只有 `schemaVersion` 支持且满足安全约束时才渲染，否则丢弃并从 `error.code/message/detail` 本地分类，不渲染非法或未来版本的建议。旧版 daemon 无 `diagnosis` 时同样本地兜底；同时处理 daemon 不可达、HTTP 传输错误、解码错误、本地前置守卫、目标身份不符、后置校验失败和 `apply` 步骤失败。CLI 已收到合法 `diagnosis` 时优先使用，不覆盖。
- **连接器**：继续只返回原始错误与上下文，不生成处置建议。

不新增写探针，诊断阶段不重试动作。复用的探针必须保留原有超时与只读边界；探测失败只降低置信度，不改变原动作结果。

## 输出与呈现

- **JSON**：动作响应的顶层 `diagnosis`（可选、增量字段）。旧客户端忽略，旧 daemon 不返回时由新 CLI 本地兜底；daemon 返回非法、缺证据或未知 `schemaVersion` 的诊断时，CLI 不渲染它，改用本地规则或原始错误。
- **终端/Agent**：`runCommand` 在 `stderr` 统一渲染一次三段式块（原始错误行 + 最可能原因 + 建议下一步 + 人工介入点），`stdout` 的 JSON/报告保持不变。`errActionFailed`/`errQuiet` 携带诊断时也会渲染，不会因响应已打印到 stdout 而丢失。
- **证据收敛**：已知规则只保留错误码和消息的首个事实分句；旧消息分号/换行后的“下一步”文案不复制进证据。依赖 `detail` 的规则（几何守卫、前置条件、宿主接口、响应窗口不一致、未知兜底）才保留完整 `message/detail`，仍限长 600 字。
- **多步 apply**：外层 `apply.step-failed` 包住失败步骤的内层诊断，补充步骤号和 journal 路径；只渲染一次，不从头重放，续跑建议显式使用 `--resume`。
- 诊断代码位于 `internal/app/failure_report.go`；渲染位于 `internal/failureguide/render.go`。

## 当前规则覆盖

| 规则 ID | 典型场景 | 人工介入 |
| --- | --- | --- |
| `target.foreground-document-mismatch` | 前台文档类型与动作不符（含旧 message 兼容解析） | 条件触发 |
| `connector.queue-blocked` | 连接器 FIFO 被队首占用 | 条件触发 |
| `connector.health-unverified` | 队列探针悬空且旁路健康未知 | 条件触发 |
| `host.write-path-stalled` | 连续写超时且读正常，宿主写通道卡住 | 现在需要 |
| `target.no-connector` | 无可用连接器窗口/目标工程未打开 | 现在需要 |
| `target.stale-window` / `target.ambiguous-window` | 窗口过期、窗口或工程歧义 | 条件触发 |
| `window.action-busy` | 写入/文档切换校验中或长动作重入 | 条件触发 |
| `tool.unknown-action` / `tool.host-api-unsupported` | 版本或宿主能力不匹配 | 现在需要 |
| `tool.response-window-mismatch` | 回包窗口身份与路由窗口不一致 | 条件触发 |
| `connector.dispatch-failed` / `transport.timeout` / `transport.connection-failed` | 超时/断连；写入类先回读 | 条件触发 |
| `state.precondition-refused` / `state.schematic-geometry-invalid` | 写入前拒绝、几何守卫拒绝 | 条件触发 |
| `state.stale-read-refused` | 旧版 daemon 的 `STALE_READ` 拒绝 | 条件触发 |
| `state.primitive-not-found` / `state.invalid-state` | 目标对象不存在、状态不满足 | 条件触发 |
| `target.response-target-mismatch` | 动作回包工程/文档身份与预期目标不符（含 plan-apply 目标校验） | 条件触发 |
| `input.invalid-request` / `input.local-guard-refused` / `input.command-invalid` | 参数、命令或本地守卫拒绝 | `none` / 条件触发 |
| `environment.daemon-unavailable` | daemon 未发现 | 条件触发 |
| `tool.response-decode-failed` | 响应无法解析 | 条件触发 |
| `verification.postcondition-failed` / `verification.fake-success` | 保存/写入未确认、部分生效、假成功 | 条件触发 |
| `apply.step-failed` | Apply 步骤失败，包装内层诊断与 journal | 继承内层或条件触发 |
| `unknown` | 无规则匹配，明确不猜测 | 条件触发 |

## 安全不变量

1. 增加 `diagnosis` 不改变 `ok`、`error.code/message/detail`、退出码、HTTP 状态、`saved/partial/verified` 或写入结果。
2. 写入结果未知（写超时/断连、队列阻塞、响应窗口不一致、后置校验失败等）时，不给出无条件的写入重试；先只读回读。
3. 没有匹配规则时输出 `unknown`，不编造原因。
4. `required` 人工介入时不得包含 `retry` 下一步；人工介入不是写入授权，现有确认/审批门禁不变。
5. 诊断中不回显请求载荷、源码、凭据；证据与命令建议只来自必要字段和静态模板。
6. 人工步骤仅限环境恢复、授权/确认、设计取舍或报告工具问题，不引导 GUI 改画布或绕过 typed 流程。

## 验证

- `internal/failureguide` 表驱动测试覆盖每条规则的规则 ID、分类、置信度、人工介入级别、校验与通用不变量；`RenderText` 的 JSON/终端输出测试验证固定三段顺序和安全提示。
- `internal/daemon` 测试验证动作失败响应附加诊断且原始字段不变、成功响应不附加诊断、文档类型探测与队列拒绝携带对应诊断。
- `internal/app` 测试验证旧版 daemon 无诊断时的 CLI 兜底、非法/未来版本 daemon 诊断被拒绝并回退、daemon 诊断优先且不被覆盖、保存后置校验失败诊断、plan-apply 目标不符、图元删除未确认/残留、`api show` 输入错误、未知命令的三段式块、apply 步骤诊断包装与 `--resume`。
- 尚未进行真实 EasyEDA 现场失败场景的定向复验；离线测试通过不代表现场宿主弹窗、连接器版本差异等场景都已复现。
