# 交付结论：风险分级、置信度与剩余风险清单

本文件是设计任务收尾交付结论的唯一规范来源。`pcb check --json` 的
`riskGrade`（`version:1`）和 `delivery`（`version:1`）是最终终检数值的机器来源；
风险分级口径、终检命令顺序与 L1/L2/L3 判据仍见
[设计流程](design-flow.md#风险分级l1--l2--l3固定流程与完成报告模板)。

## 何时必须输出

- **每次设计任务结束时都必须输出**完整交付结论块：三行 L1/L2/L3 + 置信度 + 剩余风险清单。
  成功交付、失败、阻塞、部分交付、只完成原理图或布局、未进入 PCB 终检时一律不能省略。
- 纯问答、单条只读命令的结果解释、中间过程汇报（未形成设计交付）不需要该交付块；
  一旦给出“已完成/可交付/阻塞/失败”的设计结论，就必须带上。
- 失败或阻塞时不得用“未运行终检”跳过交付块：按实际情况写 `未验证`/`未进入`/`不提供`，
  置信度为 `低`，并把阻塞原因放入剩余风险清单。
- 三层风险等级始终逐行全部出现，禁止合并成“检查通过”“基本通过”等单句。

## 固定输出格式

最终回复中的交付结论文本模板（`snapshot` 取最终 `pcb check --json` 的
`target.snapshotDigest` 前 12 位；未进入终检时写“未运行终检”）：

```text
风险分级（基于最终 save → doc reload 版本，snapshot <前12位>）：
- L1 DRC 通过：通过 / 未通过（N 项 DRC 违规）/ 未验证（原因）
- L2 启发式 / 预仿真风险通过（无高危项）：通过（high=0, medium=2, low=1；阻断限制 0）
  / 未通过（high=N）/ 证据不完整（原因）/ 未运行（--pre-sim=false）/ 未进入（L1 未通过/未验证）
- L3 可打样建议：可打样建议（未做完整 SI/PI/热仿真、未做实物验证）/ 不提供（原因：...）
交付置信度：高 / 中 / 低 — <证据充分度依据，不是产品可靠性概率>
剩余风险清单（N 项）：
- [BLOCKING] PRESIM/blocker PRESIM_HIGH_RISK ×1：<code: message>
- [MEDIUM] ROUTING/coverage_gap ROUTING:not_provided ×1：未验证：未提交布线证据（地铜/跨层/关键路径/回流检查未接入）
- [MEDIUM] DFM/finding DFM:WARN:silk-over-pad ×2：WARN silk-over-pad ×2: <首条消息> [affected: R1, R2]
- [LOW] PRESIM/coverage_gap PRESIM:limitation:001 ×1：<动态 limitation 原文>
- [INFO] BOUNDARY/boundary BOUNDARY:scope ×1：未做完整 SI/PI/热仿真、未做实物验证
```

字段对齐规则：

- 风险分级三行采用 [设计流程](design-flow.md#风险分级l1--l2--l3固定流程与完成报告模板) 的固定措辞；
  L1 未通过/未验证时 L2 必须写“未进入（L1 未通过/未验证）”；L3 出具时免责声明逐字出现。
- `交付置信度` 只允许中文 `高`、`中`、`低` 三档；对应 JSON `delivery.confidence.level`
  为 `high`、`medium`、`low`。它表示**交付结论的证据充分度**，不是产品可靠性概率，
  不能写成“可靠性 90%”“大概率能用”。
- `剩余风险清单` 必须列出 `delivery.residualRisks` 的全部条目（不删除自动项），保留
  `key`、`source/category`、`severity`、`count`、`summary`；分组条目的 `members`（最多 8 条，含
  `summary`/`evidence`/`suggestion`）保存组内各 finding 的差异与量化证据摘要，写报告时不能只看
  首条 `summary` 而省略不同成员；`sourceRefs` 只是来源字段路径，不是量化证据。`suggestion` 可在条目
  下一行说明。阶段补充项只能追加，并标明 `[补充]`，不能顶替或删减自动条目。
- 有 JSON 时，交付块的三层等级、状态、计数与 `riskGrade`/`delivery` 一致；置信度若因
  阶段证据封顶低于 `delivery.confidence.level`（见下节），必须写出封顶原因，其他情况保持一致。

## 置信度（证据充分度）

### 终检判定真值表

`delivery.confidence.level` 由最终 `pcb check --json` 计算，`basis` 固定列出
`L1=<status>`、`L2=<status>`、`L3=<status>`、`routing=<status>`：

| 终检状态 | 置信度上限 | 说明 |
|---|---|---|
| L1 通过 + L2 通过 + L3 `issued` + `routing == pass` | 高（`high`） | 只有同时满足 L3 已出具且布线证据通过，才**可能**为高 |
| L1 通过 + L2 通过 +（L3 `not_issued` 或 `routing == not_provided`） | 中（`medium`） | `routing == not_provided` 时最高只能到中；DFM 错误/覆盖不完整、未提交布线证据都封顶为中 |
| 其余情况（L1 未通过/未评估、L2 失败/不完整/未运行/未评估、`routing` 为 `fail`/`incomplete`/目标不匹配、预仿真高危或禁用规则等） | 低（`low`） | 任何基础证据不成立或缺失均为低 |

- `delivery.confidence.basis` 是等级判定依据；`delivery.confidence.reason` 说明驱动原因。
- 运行并使用了 `--routing-evidence` 时，必须把该布线证据检查结果计入上述 `routing`；
  有地铜、跨层、关键路径或回流检查结论却未通过 `--routing-evidence` 提交，按
  `routing=not_provided` 处理并在清单中保留未验证项，不得口头声称“已检查通过”。
- 禁用预仿真（`--pre-sim=false`）、预仿真高危项、`disabledRules` 非空或几何前提不完整
  都不能给出中或高；`routing` 失败/不完整同样只能为低。

### 阶段证据封顶

终检的 `delivery.confidence` 只描述最终 `pcb check` 能证明的范围。完整设计交付还须核对
本次**声明交付范围**内的阶段证据；最终显示的置信度取“终检等级”和“阶段证据等级”的较低档：

- **高**要求声明范围内必需阶段证据齐全且已核实：终检 `high`；并且原理图检查/回读（如交付原理图）、
  布局两轮自检与整板预览（如交付 PCB 布局）、布线/铺铜与连通证据、最终
  `save → doc reload` 后新鲜回读与导出、以及声明的功能验证证据均无缺失或未验证项。
- **中**：终检 `medium` 且阶段证据完整；或终检 `high` 但某个声明范围内的阶段证据缺失/部分完成
  （不得高于终检）。未声明或明确标注为未覆盖的阶段不虚构证据，按剩余风险列出。
- **低**：终检 `low`；或保存/重载/回读失败或无法证明同一最终版本、关键阶段证据缺失或
  自相矛盾、存在使声明交付范围无法成立的阻塞项。
- 阶段证据把置信度压低时，交付块必须写明“终检 high，但<缺失阶段/原因>，封顶为<中/低>”，
  并保留该原因对应的剩余风险项；不得用阶段证据抬高终检等级。

## 剩余风险清单

清单至少保留以下全部内容，并按 `severity` 从高到低（`blocking > high > medium > low > info`）、
同档按 `key` 升序排序；`BOUNDARY:scope` 固定排最后：

1. **全部 blockers**：`riskGrade.blockers` 去重后按来源与 code 分组，`severity: blocking`；
   每条必须保留 code 与 message，不能只写“有阻塞”。`severity` 为 `high` 的高危预仿真
   finding 由 `PRESIM_HIGH_RISK` 等 blocker 覆盖，不在下面重复生成条目。
2. **布线证据非通过项**：`routing` 为 `fail`/`incomplete`/目标不匹配时保留对应 blocker；
   `routing == not_provided` 时生成未验证项（`ROUTING:not_provided`，`coverage_gap`，
   `severity: medium`），摘要为
   `未验证：未提交布线证据（地铜/跨层/关键路径/回流检查未接入）`。
3. **预仿真 medium/low findings**：按 `type + severity` 聚合，保留总数、受影响网络/位号摘要与
   `members`（最多 8 条，每条 `summary`/`evidence`/`suggestion`）；组内 `confidence` 取成员最低值
   （`high > medium > low`，缺失/未知视为无法给出置信度）；`high` 由 blocker 覆盖，不重复列出，
   且 `PRESIM_HIGH_RISK` 摘要必须带高危 finding 的 type 与受影响对象，携带高危 `members`
   （最多 8 条）、`count` 为高危 finding 数、`sourceRefs` 含 `preSim.findings`。预仿真/DFM finding 的
   `confidence` 都只描述单条判断依据，与 `delivery.confidence` 不是同一概念。
4. **DFM WARN/INFO 与 omitted 计数**：WARN 按 `level + type` 聚合，`severity: medium`；
   INFO 同样聚合，`severity: info`；保留条数、摘要、`members` 与建议（DFM finding 自带
   `confidence` 时同步带入组内最低值，缺失不补造）。DFM ERROR 由 `DFM_ERROR_FINDINGS` blocker
   覆盖，摘要必须保留 `omitted` 计数，不能因未列出而丢失。
   JSON 的 `sourceRefs` 只记录来源字段路径；真正的量化证据摘要在 `members[].evidence`。文本输出
   对多成员分组打印成员摘要，`suggestion` 行只给 blocker/finding，`coverage_gap`/boundary 的
   通用建议保留在 JSON。
5. **动态 limitations**：`preSim.limitations` 与报告 `limitations` 合并去重，保留原文与来源
   （`PRESIM:limitation:NNN` 或 `DFM:limitation:NNN`，`coverage_gap`，`severity: low`）；
   已被任一 blocker 消息直接包含的条目可跳过以免重复；静态 `preSim.scope` 不逐条搬入清单。
6. **强制边界项**：`key` 固定 `BOUNDARY:scope`，`source: BOUNDARY`，`category: boundary`，
   `severity: info`，摘要逐字为 `未做完整 SI/PI/热仿真、未做实物验证`，始终存在且不可删除。

用户接受与豁免规则：

- `accepted-feature` 只是校准结论，**不自动豁免**任何 L1/L2/L3 阻断或剩余风险项。
- 用户明确接受某项风险后，该项仍保留在清单和计数里，只在条目后标注 `[已由用户接受]`
  （JSON 可保留 `status` 不为已关闭，或由阶段报告单独说明接受记录），不得从清单删除，
  也不得据此提高置信度。
- 若最终回复没有 `pcb check --json`（如阻止在布局/原理图阶段或工具失败），按已知事实
  手工列出阻塞原因、未验证范围、用户接受项和强制边界项；L1/L2/L3 写未验证/未进入/不提供，
  置信度写低，禁止编造 `riskGrade`/`delivery` 数值。

## 正确与错误示例

正确（L3 + 布线证据通过、阶段齐全，高）：

```text
风险分级（基于最终 save → doc reload 版本，snapshot 1a2b3c4d5e6f）：
- L1 DRC 通过：通过
- L2 启发式 / 预仿真风险通过（无高危项）：通过（high=0, medium=1, low=0；阻断限制 0；routing=pass）
- L3 可打样建议：可打样建议（未做完整 SI/PI/热仿真、未做实物验证）
交付置信度：高 — L1/L2 通过、L3 已出具且 routing=pass；声明范围内阶段证据齐全
剩余风险清单（3 项）：
- [MEDIUM] PRESIM/finding PRESIM:return-path-risk:medium ×1：return-path-risk: ... [affected: SIG1]
- [MEDIUM] DFM/finding DFM:WARN:silk-over-pad ×1：WARN silk-over-pad: ... [affected: R1]
- [INFO] BOUNDARY/boundary BOUNDARY:scope ×1：未做完整 SI/PI/热仿真、未做实物验证
```

正确（L3 已出具但未提交布线证据，中）：

```text
- L1 DRC 通过：通过
- L2 启发式 / 预仿真风险通过（无高危项）：通过（high=0, medium=0, low=0；阻断限制 0；routing=not_provided）
- L3 可打样建议：可打样建议（未做完整 SI/PI/热仿真、未做实物验证）
交付置信度：中 — L1/L2 通过、L3 已出具，但 routing=not_provided（最高只能为中）
剩余风险清单（2 项）：
- [MEDIUM] ROUTING/coverage_gap ROUTING:not_provided ×1：未验证：未提交布线证据（地铜/跨层/关键路径/回流检查未接入）
- [INFO] BOUNDARY/boundary BOUNDARY:scope ×1：未做完整 SI/PI/热仿真、未做实物验证
```

正确（L1 失败，低；三层仍逐行出现）：

```text
- L1 DRC 通过：未通过（2 项 DRC 违规）
- L2 启发式 / 预仿真风险通过（无高危项）：未进入（L1 未通过/未验证）
- L3 可打样建议：不提供（原因：requires L1 and L2 pass）
交付置信度：低 — L1=fail（L1_FAILED）；L2 未评估
剩余风险清单（3 项）：
- [BLOCKING] L1/blocker L1:blocker:L1_FAILED ×1：L1_FAILED: native pcb drc passed:false (2 violation(s))
- [MEDIUM] ROUTING/coverage_gap ROUTING:not_provided ×1：未验证：未提交布线证据（地铜/跨层/关键路径/回流检查未接入）
- [INFO] BOUNDARY/boundary BOUNDARY:scope ×1：未做完整 SI/PI/热仿真、未做实物验证
```

错误示例与纠正：

- 错误：只写“PCB 检查通过，可以打样”。
  纠正：必须三行分别给出 L1/L2/L3，并保留免责声明和剩余风险清单。
- 错误：`routing=not_provided` 仍写“置信度：高”，或把置信度写成“可靠性 95%”。
  纠正：未提交布线证据最高为中；置信度只表示证据充分度，用高/中/低。
- 错误：失败或阻塞时省略置信度/清单；或因为用户说“接受”就删掉该风险、把 `accepted-feature`
  当成豁免。
  纠正：失败/阻塞同样输出完整交付块；已接受风险保留并标 `[已由用户接受]`，计数不变。
- 错误：省略 `BOUNDARY:scope`，或把 DFM WARN/INFO、medium/low 预仿真提示藏起来。
  纠正：边界项始终在清单最后；WARN/INFO、medium/low 与 omitted 计数都必须保留。
- 错误：文本写“L3 可打样建议”，JSON `riskGrade.levels.L3.status` 却是 `not_issued`；
  或文本置信度高于 `delivery` 且未说明阶段封顶。
  纠正：文本与最终 `pcb check --json` 的 `riskGrade`/`delivery` 对齐；阶段证据只能压低并写明原因。
