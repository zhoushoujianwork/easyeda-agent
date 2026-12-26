# 设计记忆：优先复用既有模块与经验（离线 PoC）

设计记忆把成功轨迹中的模块/决策单元做成可检索、可适配的离线记录。**当前是离线 PoC 能力，
尚未完成现场价值对照验证**；使用它作为生成前的参考，不替代 fresh 快照、数据契约、写入授权或
保存重载回读验收。命令帮助以当前 `--help` 为准；没有匹配时按原流程从零设计。

## 什么时候用

- 新任务进入需求/选型或模块规划前：先用结构化需求匹配模块单元，命中后只把记录的约束、拓扑、
  布局参数和提示作为参考，并按当前真实器件、封装、规则与回读重新生成。
- 已有完整成功轨迹（需求 → 选型理由 → Connectivity IR → 布局计划 → 布线结果 → 保存重载回读 diff）
  后：用 `capture init/add` 收原件和证据，`seal` 封存到本地记忆库，再按 `outcome` 记录复用结果。

## 生成前检索（离线，只读）

```sh
easyeda memory schema requirements          # 结构化需求模板
easyeda memory schema target-facts          # 受控目标事实词表
easyeda memory match --requirements req.json --top 3 --json
easyeda memory show <id> --unit <unit-id> --json
easyeda memory reuse-plan --memory <id> --unit <unit-id> --requirements req.json --bindings bindings.json --out reuse.json --json
```

- 需求里的 `targetFacts` 或 `--facts` 使用受控 `target.*` 字段；数量值必须 `{value,unit}`。
  缺失字段求值为 `unknown`，不等于匹配；`incompatible` 或 `no-match` 时不要硬套记忆，回到正常设计流程。
- `match` 返回按阶段 `verdicts`（`connectivity`/`layout-plan`/`routing`）与 `overall`：
  `compatible` / `compatible-with-adaptations` / `incompatible` / `unknown`。只有 `deterministic`
  阶段参与兼容性结论；`guidance` 只是提示，不是证明。
- 记录里的旧布局实例坐标（`layout-plan.pcb.instance`）和旧铜几何不得进入新设计；`reuse-plan` 的
  `stageInputs` 仅提供约束/策略引用，仍需现有命令的输入校验与重新计算。
- 证据依据 `locally-replayable` / `attested` 只描述记录当时的证据程度，不证明当前板或当前宿主。

## 复用后记录结果

```sh
easyeda memory outcome record --reuse reuse.json --result success --stage readback-diff --json
easyeda memory outcome record --reuse reuse.json --result failed --stage routing --failure-class routing-failed --note "..." --json
easyeda memory usage record --event ignored --memory <id> --unit <unit-id> --note "..." --json
easyeda memory usage record --event guidance-used --memory <id> --unit <unit-id> --reuse reuse.json --json
```

- `outcome record` 会生成 `suggestedAttribution`；显式 `--attribution` 是确认或覆盖。只有确认的
  `record-defect` 计入单元失败，其他归因按 `target-mismatch`/`requirement-gap`/`tool-defect` 等区分。
- `match`/`reuse-plan`/`show --unit`/`outcome record` 自动追加本地使用事件（best-effort，不保存
  私有原文/路径）；需要人工忽略或说明 `guidance` 使用时用 `usage record`。
- 复用验证失败后不得用记忆结论要求放宽 DRC/回读/保存重载检查；需要修复时按 fresh 数据重算。

## 沉淀一次完整成功轨迹

```sh
easyeda memory capture init --out ./capture-<name> --title "<记录标题>"
easyeda memory capture add --capture ./capture-<name> --kind lib-readback --file raw/lib.json --id ev:lib-readback-001
# 将 Agent 编写的阶段文档与理由/前提/单元/适配填入 capture/notes/*.json
easyeda memory seal --from ./capture-<name> --json
easyeda memory validate <dm_id> --json
```

- 阶段文档：`requirements`、`selection`、`connectivity`、`layout-plan`、`routing`、`readback-diff`；
  辅助文档：`units`、`decisions`、`pitfalls`、`reuse`。字段见 `easyeda memory schema <section>`。
- `capture add` 的 kind 使用证据种类（如 `brief`、`lib-readback`、`connectivity-readback`、`layout-check`、
  `save`、`reload`、`readback`、`diff`、`drc`、`route-readback`）；`save`/`reload`/`diff`/`drc` 等会
  自动生成摘要并对关键门做 fail-closed 覆盖。`connectivity-readback` 需要 `--role-map`，未映射的
  器件/网络会拒绝而不是猜测。
- `seal` 只从证据推导阶段状态，不采信自报的 `live-verified`；没有真实保存/重载/新回读/独立 diff 的
  阶段不会得到 `live-verified`。缺阶段必须显式 `--allow-partial`，记录保持 `incomplete`。
- 本地证据原件存储于 `~/.easyeda-agent/design-memory/evidence/<sha256>`（`EASYEDA_MEMORY_DIR` 覆盖根）；
  记录目录不含原始 blob。公开精选库目前为空，只有经过真实验证、两次独立成功/复核与脱敏审阅的记录
  才能进入；合成 fixture 永不进入。
