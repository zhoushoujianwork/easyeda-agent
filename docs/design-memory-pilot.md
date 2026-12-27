# 设计记忆现场 Pilot 运行手册

本手册用于在授权的真实 EasyEDA 环境执行设计记忆验证，以及 ESP32-S3 最小点灯板的对照实验。

贡献者在 EasyEDA Pro 4.1.97 和 connector 1.27.0 上用官方示例副本核对了保存、重载、回读和离线封存链路。示例含既有 DRC 错误，选型、布局及布线没有重做，结果记录为 `partial-live-verified`。完整设计对照实验及精选库入库仍待执行。见 [PR #541](https://github.com/zhoushoujianwork/easyeda-agent/pull/541)。

## 前置条件

- `easyeda health` 精确匹配目标 Web EDA 窗口/工程/文档；宿主要求 V4，不切换桌面版。
- 使用 `ceshi` 或已获准复用的专用工程；只清理本轮对象；初始化与写入遵循
  [ESP32-S3 最小点灯板原始需求](test-case-esp32-blink.md)第一节与公开 Skill 的数据契约/写入授权。
- 基线组与实验组使用同一需求、同一 CLI/连接器/宿主版本、同一授权范围；记录所有版本与成本
  （`easyeda audit cost --record`）。任务顺序伪随机，独立验收者只看原需求、保存重载回读与 DRC。

## A. 从一条真实完整成功轨迹沉淀第一条记录

1. 按标准工作流完成 ESP32-S3 最小点灯板（需求 → 选型理由 → Connectivity IR → 布局计划 → 布线 →
   保存/重载/新回读 diff），保留每步原始工具输出。
2. 初始化捕获并登记原件：
   ```sh
   easyeda memory capture init --out ./capture-esp32-blink --title "ESP32-S3 blink ..."
   easyeda memory capture add --capture ./capture-esp32-blink --kind brief --file brief.json --id ev:brief-001
   easyeda memory capture add --capture ./capture-esp32-blink --kind lib-readback --file raw/lib.json --id ev:lib-readback-001
   easyeda memory capture add --capture ./capture-esp32-blink --kind connectivity-readback --file raw/conn.json --role-map roles.json --id ev:conn-readback-001
   easyeda memory capture add --capture ./capture-esp32-blink --kind layout-check --file raw/layout-check.json --id ev:layout-check-001
   easyeda memory capture add --capture ./capture-esp32-blink --kind route-readback --file raw/route-reconcile.json --id ev:route-readback-001
   easyeda memory capture add --capture ./capture-esp32-blink --kind save --file raw/save.json --id ev:save-001
   easyeda memory capture add --capture ./capture-esp32-blink --kind reload --file raw/reload.json --id ev:reload-001
   easyeda memory capture add --capture ./capture-esp32-blink --kind readback --file raw/readback.json --id ev:readback-fresh-001
   easyeda memory capture add --capture ./capture-esp32-blink --kind diff --file raw/diff.json --id ev:diff-001
   easyeda memory capture add --capture ./capture-esp32-blink --kind drc --file raw/drc.json --id ev:drc-001
   ```
   `save`/`reload`/`diff`/`drc` 的原始 JSON 应保留真实字段；`capture add` 会生成 `machine/` 摘要并对
   缺失/非布尔 `saved:true` 等保持 fail-closed。
3. 在 `capture-esp32-blink/notes/` 填写六阶段文档（`requirements`、`selection`、`connectivity`、
   `layout-plan`、`routing`、`readback-diff`）、`units`（模块/决策单元）、`decisions`、`pitfalls`、
   `reuse`（槽位、类型化谓词、适配、禁止实例路径）。模板由 `capture init` 生成，字段见
   `easyeda memory schema <section>`；不编造理由或验证状态。
4. 封存并校验：
   ```sh
   easyeda memory seal --from ./capture-esp32-blink --json   # 记录到 ~/.easyeda-agent/design-memory/records/<id>
   easyeda memory validate <id> --json                        # 期望 locally-replayable；未过则修捕获后重封
   ```
   未形成完整现场证据的阶段不要强行标为 `live-verified`；`--allow-partial` 只用于保存明确的
   `incomplete` 草稿。

## B. 新板对照实验

1. 为新目标板（改变板框/位号/网络名/一个引脚兼容的封装）准备结构化需求与目标事实，运行：
   ```sh
   easyeda memory match --requirements target-req.json --top 3 --json
   easyeda memory reuse-plan --memory <id> --unit <unit-id> --requirements target-req.json --bindings target-bindings.json --out reuse.json --json
   ```
2. 只有 `compatible` / `compatible-with-adaptations` 的确定性阶段才进入复用输入；`guidance` 只作
   提示；`incompatible`/`unknown` 回到标准流程。按复用计划走现有 typed 流程重新布局、布线、写入、
   保存、重载、新回读与独立 diff，不复制旧坐标/旧铜，不跳过任何检查。
3. 记录结果（成功/失败都记录；失败写清归因，独立复核可后续 `outcome audit` 更正）：
   ```sh
   easyeda memory outcome record --reuse reuse.json --result success --stage readback-diff --json
   # 或 --result failed --stage routing --failure-class routing-failed [--attribution ...]
   easyeda memory usage record --event guidance-used --memory <id> --unit <unit-id> --reuse reuse.json --json
   easyeda audit cost --since ... --label "memory-arm-..." --tokens <自报> --record
   ```
4. 基线组在同一目标板上按现有标准工作流（使用 `blocks`、`examples`、`standard-parts` 与当前
   求解器/检查器，不加载设计记忆）执行并记录成本；报告首次完整验收通过率、回读/DRC 不一致数、
   墙钟/CLI 调用/token、人工介入、采集耗时、命中率、错误 `compatible` 数及失败归因。
5. 门槛（实验前约定，初始建议）：命中任务中位耗时/调用/token 下降 ≥25%，首次验收通过率不低于
   基线，记忆导致的错误设计/漏检回读不一致为 0，采集成本计入总成本；未达门槛先收窄场景或停止，
   不进公开精选库。

## C. 晋升精选库前的门槛

- 至少两次不同目标板的独立现场复用成功（或独立复核确认同等证据）+ 人工审阅 + 脱敏检查；
- 记录附 `attestation.json`（`sourceRecordId`、`reviewedSha256` 与记录一致），原始证据 blob 不进
  公开包；只放入 `internal/designmemory/data/dm_<id>/` 并提交 PR 审阅；合成 fixture 永不得晋升；
- 结果与原始日志留在忽略的 `artifacts/`/本地台账，结论只按发布/证据规范入库，不新建日志归档。
