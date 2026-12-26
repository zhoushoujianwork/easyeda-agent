# 设计记忆：完整轨迹的沉淀与复用（设计）

目标：把一次成功完成的设计轨迹——需求、选型决策理由、Connectivity IR、布局计划、布线结果、
回读 diff——沉淀为不可变、可校验、可检索、可参数化复用的**设计记忆**。Agent 在新任务中先检索
相近的**模块/决策复用单元**，复用其中的连接拓扑、约束、方法与经验，再按当前真实数据重新生成并验证，
而不是每次从零开始。

本页定义问题、方案与边界；字段、规范化、检索算法、命令签名与测试见
[详细稿](design-memory-design-detail.md)。状态：**v0.1 方案冻结（2026-12-26）**。P0 核心接口已
由纯离线 Go 包 `internal/designmemory` 的类型、校验函数与单测定稿（受控 target facts、类型化谓词、
按阶段 verdict、`attested` 信任边界、规范化内容 ID，见详细稿“P0 接口定稿”）；第 2 步离线 PoC 的
`easyeda memory schema|validate|search|match|show|reuse-plan` 已实现并有合成 fixture；第 3 步离线
闭环 `capture init/add`（关键摘要解析、`--role-map` 映射）、`seal`、`outcome record/audit`、
`usage record` 与自动使用观测已实现；内置精选库仅预留空目录和只读加载/信任测试（暂无真实精选记录），
公开 Skill 已接入离线 PoC 参考。2026-12-26 已在 D 盘验证环境对真实 EasyEDA Pro 项目副本完成主机
数据链路验证：真实读取/保存/重载/回读经 capture/seal 得到 `partial-live-verified` 且
`locally-replayable` 的验证记录，validate/search/match/reuse-plan/ledger 闭环通过（详见
[现场 Pilot 运行手册](design-memory-pilot.md)）；该验证夹具不进精选库，ESP32-S3 完整设计对照实验
与真实精选记录入库仍待执行；持久索引与导出导入仍属 P2。

## 现状与缺口

| 现有能力 | 已经有的 | 缺口 |
|---|---|---|
| 选型 | `standard-parts.json`、`lib search`、常用库读取当前库身份与引脚 | 没记录某次设计为何在候选中选它，以及这个理由依赖哪些前提 |
| 功能拓扑 | `internal/blocks`、`sch block-apply`、Lib 模块 | 可复用单个功能子电路，不包含整板编排、布局布线轨迹与整板证据 |
| 布局与布线 | `sch layout-plan`、`pcb layout-plan/solve`、`pcb route`、官方自动布线、`plan-apply` | 单阶段产物散在文件、日志和对话里，未连成一条可检索的链 |
| 校验与回读 | `sch design-diff`、`plan-apply` 对账、保存重载回读、DRC | 能给出对象级事实，但未绑定到需求、选型理由和计划 |
| 样例 | `references/examples/`、`example-catalog.json` | 是教学索引与局部步骤，不是完整轨迹；多数仍是 `partial-live-verified` |
| 运行记录 | `audit` 日志、`workflow/stage` | 只有操作次数/耗时或旧阶段门，不含设计语义、理由和复用绑定，也不构成验收证据 |

缺的不是再写一份手工复盘，也不是把对话日志交给模型：需要的是一组**结构化、证据绑定、可迁移、
可检索**的复用单元，以及使用它们时显式的兼容性检查和适配契约。

## 方案总览

```text
现有 typed 设计流程（不新增写入通道）
需求 → 选型决策 → Connectivity IR → 布局计划 → 布线结果 → 保存/重载/回读 diff
  │       │             │              │            │             │
  └───────┴───── 机器采集字段 + Agent 补写理由/前提/踩坑 ───────────┘
                           ↓ memory seal（离线校验、规范化、哈希链）
             整板轨迹记录（不可变，溯源） + 复用单元（模块 / 决策 / 整板）
                           ↓ memory match（MVP 直接扫描单位化单元）
   检索/可解释匹配 → 复用计划（显式槽位绑定、复用级别与兼容性）→ 现有流程重新生成/执行
                           ↓
             新一轮保存/重载/回读验证 → 复用结果台账（按归因统计）→ 排序与版本
```

- **沉淀环**：设计过程中用 `memory capture` 离线采集既有命令的原始输出与证据；Agent 只补写角色/
  槽位、选型理由、前提、被拒选项、踩坑修法和适配声明，其余哈希、工具版本、证据清单和可解析摘要
  由工具生成。全部验证完成后封存为一条记录，不依赖 daemon 或连接器。
- **复用环**：生成方案前先按**复用单元**检索。命中后不是复制记录，而是生成一份**复用计划**，把单元
  里的角色、端口、约束和方法绑定到当前真实器件、引脚、网络与规则，再由现有命令重新生成几何、
  写入和验证。

## 核心决策

1. **检索和复用的主单元是模块/决策，不是整块板。** 整板六段记录保存完整轨迹与证据，作为溯源和
   整板组装/集成约束的 `board` 单元；真正的检索优先返回 `module`（功能模块）和 `decision`（取舍
   规则/前提）单元。只按整板匹配命中率太低。
2. **记录是证据绑定的轨迹，不是聊天日志或模型思维链。** 只保留结构化阶段产物、结论性取舍理由、
   被拒选项和前提，以及证据哈希与摘要；不保存对话、隐藏推理或原始思维链。理由是 Agent 明确写出的
   交付字段，缺失记为 `unrecorded`，不能从 diff 事后编造。
3. **原始证据与记录分离，可信依据显式区分。** 原始回读、保存/重载响应的原件等含工程 UUID、绝对
   路径、命令流水的材料放在独立本地证据库，记录目录只含规范化数据和证据哈希引用，不内嵌 `blobs/`。
   校验结果明确区分 `locally-replayable`（本地证据原件存在且逐字节核对）与 `attested`（精选记录
   只有审阅过的历史声明和摘要，不可在本机复算）；`validate` 通过不等于当前板已验证。
4. **复用是参数化再生，不是复制坐标或直接写入。** 记录提供角色、拓扑、约束、布局策略、布线顺序与
   规则、适用前提和踩坑修法；几何由当前求解器/规划器按真实封装、焊盘、板框和规则重新计算。记忆不
   自动执行、不自动写入、不绕过授权；所有写入仍走现有 typed 动作或 `easyeda apply`。
5. **每个复用阶段必须有明确消费者，区分确定性复用与提示；结论按阶段给出。** 只有现有规划/校验
   工具能直接消费或核对的结构化字段（如 Connectivity IR 子图、规划器支持的布局约束）才标
   `deterministic` 并进入 `verdicts[stage]`；没有消费者的经验、顺序建议和注意事项只标 `guidance`，
   只出现在记忆卡/计划提示里，不参与兼容性结论。`reuse-plan` 输出按阶段 verdict 与请求范围内的
   `overall`，某阶段不兼容不会抹掉另一个兼容阶段，范围外的阶段不参与结论。
6. **按阶段独立验证、按阶段复用。** 六段轨迹分别有自己的状态；完整记录可只复用已充分验证的部分，
   其余阶段按常规方法重新生成，不把缺失或未验证的阶段补成事实。
7. **低摩擦采集，先用 MVP 证明价值。** 首期只做模块/决策单元、离线采集/封存/检索/复用计划/结果
   台账；持久索引缓存、向量重排、公开库导出导入和生命周期管理在价值验证通过后再做。采集以
   “机器自动生成 + Agent 只写非派生字段”为原则。
8. **不替代现有资产，而是轨迹层。** `standard-parts` 与 `blocks` 继续维护器件与功能电路事实；模块
   单元若引用已有块，只保存记忆特有的理由、前提、约束/策略和踩坑，不复制第二份已验证拓扑；记录
   解决的是“哪些决定、拓扑、约束和做法在一起被验证过，以及在什么前提下可以迁移”。
9. **兼容性只建立在受控 `target facts` 与类型化谓词上。** 需求断言、前提和复用谓词引用同一份
   版本化事实词表（`target.*` 规范路径，未知字段拒绝、缺失字段为 unknown），数量值必须带单位并
   精确换算为整数基本单位；谓词是封闭语法，没有自由表达式或脚本。P0 词表、单位和三值语义以
   `internal/designmemory` 代码与测试为唯一来源。

## 沉淀内容：六段轨迹与复用单元

| 阶段 | 记录的内容 | 可复用的部分 | 证据与状态门槛 |
|---|---|---|---|
| 需求 | 规范化约束（电气、接口、机械、制造）、显式/澄清/假设来源、未决项、原始 brief 哈希与标签 | 需求拆分方式与约束模板；复用前按当前 brief 重新核对 | 来源与哈希可追溯；不要求也不允许 `live-verified`，正常为 `source-only` 或 `offline-verified` |
| 选型决策 | 每个功能的角色、当选器件（库身份、封装、引脚事实）、被拒候选及原因、取舍理由、适用前提与证据引用 | 选型理由、候选比较维度、前提清单（`guidance`）；当前库身份与库存必须重查 | 官方库/候选表回读证据；未实际核对供应状态时保持待验证项；理由缺失只标 `unrecorded` |
| Connectivity IR | 规范化连接核心：器件角色、引脚角色、网络角色与作用域、明确 NC/已知悬空、模块归属与对外端口 | 模块子图与端口边界（`deterministic`：实例化后做 `sch design-diff`） | 真实读取或经现场对账；保存重载后的新回读一致才算 `live-verified` |
| 布局计划 | 原理图模块分区、核心/外围所有权与布局策略；PCB 板框/层叠/机械约束、模块成员与相对关系、放置参数和求解器输入版本 | 参数（不直接复用绝对坐标）：现有 planner 输入 schema 接受的字段是 `deterministic` 输入，其余策略/说明是 `guidance` | 计划输入/版本/哈希与检查摘要；两轮布局自检和保存重载新回读/渲染决定 `live-verified` |
| 布线结果 | 层叠与规则快照、网络类、关键网策略、布线顺序、线宽/层/过孔/包地约束、每网结果与未通项、写入对账摘要 | 规则/线宽/层等可核对字段为确定性策略输入（仍先读当前板真实规则），布线顺序、包地/过孔策略等目前只是 `guidance`；铜几何不复用 | 实际写入后的按网回读、DRC 与对账；原始铜快照留本地证据库，不跨板复制 |
| 回读 diff | 目标数据与保存重载后新回读的对象级差异、覆盖范围、连通/DRC/几何结果、未解决项 | 不复用结论；用于判断本次轨迹的完成度与证据边界 | 必须含 `saved:true`、真实重载、新回读与独立 diff；缺任一项不得标 `live-verified` |

**复用单元**（`units.json`）是记录里的检索与适配切片：`module`（功能模块：角色子图、选型理由、
布局/布线约束与策略、坑，可引用 `blocks`）、`decision`（带前提的取舍规则）、`board`（整板组成、
跨模块集成约束与完整溯源）。单元引用阶段文档中的角色/约束/策略段落，不复制第二份事实；每个阶段
在单元和 `reuse.json` 中声明 `reuseLevel`：`deterministic` / `guidance` / `not-reusable`。
字段与各阶段消费者见[详细稿](design-memory-design-detail.md#复用单元与阶段消费者)。

跨阶段的补充文件：`selection` 记录选型理由，`decisions` 记录其余架构/布局/布线取舍（备选、理由与
前提），`pitfalls`（现象→原因→修法→适用条件）、`reuse`（槽位、声明式谓词、适配与复用级别）、
`units`（模块/决策/整板单元）、`evidence`（证据引用、工具版本与哈希）。封装字段见
[详细稿](design-memory-design-detail.md#各阶段文档)。

## 采集与封存

1. **初始化与模板**：`easyeda memory schema <段>` 离线输出该段的 JSON Schema 与空模板（自描述，
   类似 `sch compose schema`）；`easyeda memory capture init` 建立捕获目录和 `notes/` 模板。
2. **机器采集**：设计过程中用 `easyeda memory capture add --capture <目录> --kind <类型> --file <输出>`
   离线登记现有命令输出（库回读、connectivity、布局/布线检查、save/reload/readback、diff、DRC、
   对账、渲染检查等）。工具自动计算字节哈希、记录工具/宿主版本、复制原始文件到本地证据库，并用
   现有规范化/解析逻辑提取可派生摘要（如 `saved:true`、diff 覆盖、DRC 计数、按网结果）；解析器不
   支持或缺少角色映射时保留原始证据并标缺测，不猜测字段。
3. **Agent 只写非派生字段**：角色/槽位与 `units` 划分、选型理由与被拒选项、前提、跨阶段取舍、踩坑
   修法和复用适配规则。`seal` 合并机器摘要与 `notes/`，绝不自动编造理由或把缺失写成已记录；
   理由缺失只留下 `unrecorded` 缺口并在记忆卡中显示。
4. **封存与状态**：`easyeda memory seal --from <捕获目录>` 离线校验 schema、路径安全、证据链、角色
   引用与状态；缺少 `saved:true`、真实重载、新回读或独立 diff 的阶段不能标 `live-verified`。
   状态由证据计算，自报更高状态默认拒绝；`--allow-partial` 可封存部分记录但保留缺口与较低状态。
   封存不访问 daemon、连接器或 EDA 文档，也不把原始证据拷进记录目录。
5. **不可变**：相同规范化内容的重复封存得到同一 ID；修正或新板复现生成新记录并通过
   `derivedFrom`/`supersedes` 关联；弃用通过追加式生命周期事件标记（MVP 后），不改写旧文件。

## 复用流程：Agent 先查再做

1. **生成前检索**：把当前需求写成结构化输入（用 `memory schema requirements` 模板），必要时附草稿
   Connectivity IR 或模块标签，运行
   `easyeda memory match --requirements <req.json> [--connectivity <ir.json>] [--unit-kind module|decision] --top 3 --json`。
   没有适用记录时正常从零设计，并留下 `no-match` 及阻塞原因；检索不是写入或继续执行的门禁。
2. **读记忆卡，不读整份记录**：默认只返回单元级记忆卡（记录与单元 ID、状态与 `evidenceBasis`、可用
   阶段与复用级别、匹配项、缺口/未知项、关键前提与踩坑）。需要细节时再按单元/段读取
   `memory show <id> --unit <unit-id> --section <阶段>`，避免把整条轨迹塞进上下文。
3. **选择复用单元与范围**：优先使用单个 `module`/`decision` 单元；可组合多个独立模块单元，但每个
   模块分别绑定与检查，整板集成约束另行核对；默认只用状态满足要求且通过兼容检查的
   `deterministic` 阶段，`guidance` 仅作为提示，不计入兼容性证明。
4. **生成复用计划**：`easyeda memory reuse-plan --memory <id> --unit <unit-id> --requirements <req.json>
   [--connectivity <ir.json>] [--bindings <bindings.json>] --out reuse.json`。它把单元中的角色/槽位
   绑定到当前真实数据，输出 `compatible` / `compatible-with-adaptations` / `incompatible` /
   `unknown`、适配项、各阶段输入、`guidance` 清单和必须重算项。规则是固定声明式谓词，不执行记录
   里的脚本或命令；任何必需字段缺失即 `unknown`，按不可复用处理；没有确定性消费者的阶段字段只进
   `guidance`。
5. **走现有流程重新生成和执行**：适配后的 Connectivity IR 先与目标做 `sch design-diff`；布局约束
   先通过当前 planner 输入校验，再按真实几何重算；布线规则/策略在当前板重新读取真实规则后使用；
   写入仍按现有授权与 typed 流程。
6. **完整验证不减免**：对目标执行保存→真实重载→新回读与独立 diff，DRC、连通、几何和图面分别报告。
   记忆中的旧证据只说明当时那块的记录，不证明当前板正确。
7. **反馈**：`memory outcome record` 记录本次结果并写入 `suggestedAttribution`（工具根据失败阶段
   与证据推导）；Agent 确认或修正后作为 `confirmedAttribution`（可用 `--attribution` 直接指定）。
   统计按 `(recordId, unitId, recordVersion)` 聚合：只有确认归因为 `record-defect` 才计入该单元
   失败；`target-mismatch`、`requirement-gap`、`tool-defect`、`environment`、`unknown` 分别反馈到
   适配规则、需求模板、工具修复或诊断，不计入单元失败。未归因或无法判断的失败不会自动算作记录
   缺陷，但会在记忆卡中作为警告提示。人工抽查通过追加更正记录修正归因；完整成功的新轨迹可再封存
   为新记录并标明 `derivedFrom`，旧记录保持不变。

| 可以优先复用 | 必须按当前数据重新读取或生成 | 明确禁止 |
|---|---|---|
| 模块拓扑/端口边界（实例化后 diff）、需求拆分与约束模板 | 当前器件库身份、引脚、封装、库存/价格与生命周期 | 把旧坐标、旧铜几何当新板目标直接写入 |
| 布局参数中现有 planner 接受的结构化字段、规则策略 | 当前板框、层叠、规则、机械与禁布区 | 用记忆或旧回读代替 fresh 快照与保存重载 |
| 选型理由、适用前提与已验证的踩坑修法（`guidance`） | Connectivity IR 实例化后的真实连接与几何 | 自动执行记录里的命令、脚本或自动写板 |
| 布线顺序、线宽/层/过孔策略（当前按 `guidance`） | 本次写入结果、DRC、连通与几何复核 | 把旧 `live-verified` 或 `attested` 当成本次设计验收 |

## 检索与排序

- **检索对象是复用单元，不是整条记录**：`match` 和记忆卡以 `(memoryId, unitId)` 为单位；整板记录
  可提供 `board` 单元与模块单元。`search` 仍可按标签/文本检索记录。
- **输入**：结构化需求（硬/软约束、接口、层数、机械条件、标签）加可选草稿 IR（角色与端口签名）。
  没有结构化需求时只返回信息性结果，不给执行 verdict。
- **硬过滤**：单元种类/请求阶段是否可用、复用级别是否满足调用要求（确定性复用要求相应阶段
  `live-verified` 且有确定性消费者）、显式硬约束、schema/工具版本兼容、弃用状态；校验失败的记录
  永不进入结果。
- **软排序**：单元需求覆盖度、按角色计算的单元拓扑相似度、前提匹配、**单元级**复用结果、新鲜度
  与证据完整度；权重是可校准初值。`unitOutcomePrior` 按单元记录版本聚合，只有确认归因为
  `record-defect` 的失败降低该单元排序，其他归因不计入单元失败；失败影响按时间衰减，持续成功
  可恢复。整板失败不会自动拖累无关的好模块单元。
- **可解释输出**：每个单元候选给出分项、命中、缺口、未知项、复用级别、需要的适配，以及来自台账
  的近期失败警告（阶段、次数、归因类别）；没有满足硬条件的单元时返回 `no-match` 并说明最近候选
  卡在哪里。排序只是建议，不决定执行许可。
- **评测优先于花哨检索**：MVP 用确定性结构化过滤 + 规范化全文扫描，不建持久索引、不依赖向量
  重排；先用一组“应该匹配/不应该匹配”的标注设计对验证 precision@3、负对照 `no-match` 和未知率。
  向量侧车与索引缓存只在有真实库规模和评测收益后按需加入，且不能替代硬过滤和证据判断。

## 证据、状态与可信边界

- 阶段状态沿用 `source-only` / `offline-verified` / `live-verified`，另用 `incomplete`/`missing`
  表示未完成或缺段。需求正常为 `source-only`/`offline-verified`；选型至少要有官方库回读证据；
  记录级 `live-verified` 要求 `connectivity`、`layout-plan`、`routing`、`readback-diff` 四个执行
  阶段均为 `live-verified` 且证据完整；任一阶段缺失/不完整为 `incomplete`，其余混合为
  `partial-live-verified` 或 `offline-verified`。
- `validate` 额外计算**证据依据**：`locally-replayable`（本地证据库中所需原件存在且哈希一致，
  可本地复核）、`attested` 或 `incomplete`。`attested` 只有在记录来自**内置库**或用户显式配置的
  **可信只读库**、且 `attestation.json` 的记录 ID 与完整语义哈希匹配时才成立；`local`、`imported`
  或来源不明的记录即使自带审阅文件也不能获得 `attested`。搜索卡片、`show` 和复用计划都显示该
  字段；两种状态都不能证明当前板正确。
- 状态与工具/宿主/记录版本绑定，只描述当时那一轮；历史发布验证不覆盖新任务，也不保证当前宿主或
  算法仍产生相同结果。**版本漂移按阶段判定**：旧 schema 只生成内存迁移/派生视图，不改旧记录与
  原 ID，`reviewedSha256` 仍按原始内容计算；迁移语义等价且校验通过才可保留确定性资格。消费 schema
  未变时，工具/求解器版本漂移仍可作确定性输入，但复用计划标 `toolVersionDrift` 并要求完整重验；
  消费 schema 不兼容或无法判断时降级为 `guidance` / `unknown`。无法迁移的记录标 `stale`，仍可作
  `guidance` 检索，不因升级整库丢弃。
- `memory validate` 重新校验 schema、规范化、文件哈希、路径包含关系、角色引用和证据门槛；被篡改、
  缺证据却自称 `live-verified` 或含越界路径的记录判无效，不进入检索。
- `workflow/stage`、布局评分、版本号、旧截图和历史验收结论都不作为记录状态或本次复用的证明。

## 存储、隐私与安全

- **本地库**：默认 `~/.easyeda-agent/design-memory/`（`EASYEDA_MEMORY_DIR` 可覆盖），包含不可变
  记录、**独立本地证据库** `evidence/<sha256>`、追加式结果/生命周期台账与捕获工作区。记录目录不
  含原始 blob；原始证据库不随记录导出或提交，也不自动上传。
- **精选库**：经审阅、脱敏的公开记录随 CLI 内置发布（`go:embed`，只读）；只有**在至少两块不同的
  目标板上独立现场复用成功（或经独立复核确认同等证据）并通过人工审阅**的记录才提升入库，一条成功
  轨迹不直接进公开库。公开记录附审阅信息 `attestation.json`，证据引用只保留哈希与摘要，原件不随库发布。
- **脱敏与导出**：`export`（MVP 后）只导出规范化记录与摘要，不包含原始证据库，并扫描/拒绝工程、
  文档、窗口 UUID、绝对路径、连接器日志、凭据、个人路径和未知私有字段；库/器件/符号/封装 UUID
  属于设计身份予以保留。本地封存的规范化文档也必须通过同样的路径/UUID 模式检查，原始材料只能
  留在证据库。
- **导入视为不可信数据**：只接受声明式 JSON，限制路径在记录目录内、拒绝符号链接与超大文件、未知
  schema/字段/适配器类型拒绝；适配器是封闭枚举的映射与谓词，不是可执行表达式。导入记录不自动
  应用；没有 `attestation.json` 的外部记录不能标 `attested`。
- 记录不可变；生命周期与复用结果只追加。删除本地记录只移除本机副本并保留墓碑事件，不能改写已
  发布的精选记录。

## 价值验证与实验门槛

在扩建精选库、索引和更多阶段之前，先证明记忆确实有净收益：

- **公平对照**：选两个高频设计族（如最小 MCU 系统与电源外围），各准备若干**新**目标板（改变
  板框、位号/网名、部分器件与规则但需求族相近）。**基线是现有标准工作流**（使用 `blocks`、
  `examples`、`standard-parts` 和当前规划/布线/校验工具），实验组是同一标准工作流加设计记忆，
  不是拿“禁用现有资产的手工从零”冒充基线；同一原始需求与工具/宿主版本，执行顺序随机化，独立
  验收者只看原需求和实际回读/DRC，不看分组。
- **对抗性负例**：除相近正例外，加入必须判 `incompatible` / `unknown` 的近似任务（电压/层数/
  板框/封装引脚不兼容、必需事实缺失等），专门测错误 `compatible` 率与未知率，不允许为了命中率
  放宽确定性条件。
- **使用观测**：本地 `ledger/usage.jsonl` 自动记录 `match` 的候选与 `no-match`、`reuse-plan` 的
  采纳单元，以及显式 `ignored`/`guidance-used` 事件，用来区分“记忆没用”和“Agent 没有检索或
  忽略候选”，并统计检索调用率、采纳率、`guidance` 使用情况；不记录工程身份或私有原文。
- **指标**：首次完整验收通过率、保存重载后回读/diff 失败数、DRC/连通/几何问题数、墙钟耗时、CLI
  调用次数、token（自报）、人工介入次数、采集耗时、检索命中率、`no-match` 合理率、错误
  `compatible` 率、`unknown` 率、候选采纳率、失败归因分布及抽查更正率。
- **门槛（初始建议，实验前约定）**：复用组在命中的任务上中位耗时/调用/ token 至少下降 25%，
  首次验收通过率不得低于基线，且不得出现因记忆导致的错误设计或未发现回读不一致；采集成本算入
  总成本。未达到就收窄场景、修设计或停止扩展，不扩大为“知识平台”。
- **提升**：先在本地记录并积累至少两次不同目标板的独立成功 + 一次失败归因复盘，再按上述门槛
  审阅进入内置精选库；失败尝试记入台账并提炼为 `pitfalls`（负向经验），不包装成成功记录。

## 命令接口（MVP 与后续）

全部离线，不调用 daemon、连接器或 EDA 动作；`reuse-plan` 只产出计划数据，不写工程。
当前已实现第 2 步 PoC 子集：`schema`、`validate`、`search`、`match`、`show`、`reuse-plan`（含
`--facts`、`--trusted-library`、`--stage`、`--exit-code` 等 PoC 参数），以及第 3 步离线平台闭环：
`capture init/add`（摘要解析与 `--role-map`）、`seal`、`outcome record/audit`、`usage record` 与
自动使用事件。内置精选库当前为空（只含说明文件，接入只读加载/信任测试），真实 EDA 轨迹与价值
对照实验待现场执行（见[现场 Pilot 运行手册](design-memory-pilot.md)）；P2 命令仍未实施。

```sh
# MVP：模板与采集 → 封存 → 校验 → 检索/记忆卡 → 复用计划 → 结果台账
easyeda memory schema [target-facts|predicates|requirements|selection|connectivity|layout-plan|routing|readback-diff|units|reuse|decisions|pitfalls]
easyeda memory capture init --out <capture-dir> [--title <标题>]
easyeda memory capture add --capture <capture-dir> --kind <类型> --file <输出路径> [--role-map <文件>] [--tool-version k=v...]
easyeda memory seal --from <capture-dir> [--out <record-dir>] [--allow-partial]
easyeda memory validate <record-dir|id> [--json]
easyeda memory search (--text <词> | --tag <标签>...) [--stage <阶段>] [--status <状态>] [--library <dir>...] [--json]
easyeda memory match --requirements <req.json> [--connectivity <ir.json>] [--unit-kind module|decision|board] [--top 3] [--stage <阶段>] [--library <dir>...] [--require-replayable] [--exit-code] [--json]
easyeda memory show <id> [--unit <unit-id>] [--section <名称>] [--json]
easyeda memory reuse-plan --memory <id> [--unit <unit-id>]... --requirements <req.json> [--connectivity <ir.json>] [--bindings <bindings.json>] --out <reuse.json>
easyeda memory outcome record --reuse <reuse.json> --result success|failed|aborted --stage <阶段> [--attribution <归因>] [--failure-class <类>] [--note <说明>] [--evidence <文件>...]
easyeda memory outcome audit --outcome <outcome-id> --attribution <归因> [--note <说明>]
easyeda memory usage record --event ignored|guidance-used --memory <id> --unit <unit-id> [--reuse <reuse.json>] [--note <说明>]

# P2（MVP 后，价值验证通过且出现共享/规模需求再做）
easyeda memory index ...                         # 持久索引缓存；MVP 直接扫描
easyeda memory export <id> --out <新目录>         # 脱敏导出，不含原始证据库
easyeda memory import <bundle-dir>                # 校验后导入，外部记录默认非 attested
easyeda memory deprecate <id> --reason <说明> [--superseded-by <id>]
easyeda memory purge ...                          # 证据库清理/配额与墓碑删除
```

命令语义、退出码与 JSON 字段见[详细稿](design-memory-design-detail.md#cli-接口)。

### P2：延后项（不阻塞 MVP）

- 持久索引缓存、向量侧车（只在记录规模和评测证明有收益后加入）；脱敏 `export/import`、外部可信
  库扩展、`deprecate` 生命周期与证据库 `purge`/GC/配额（MVP 先明确本地证据目录仅本机用户可读，
  删除需人工清理且不自动改写精选记录）。
- 独立失败轨迹记录（MVP 先用 outcome 台账 + 已确认 `pitfalls` 沉淀负向经验）。
- `blockRef` 的确定性消费：角色/端口到块角色的映射契约完成前，`blockRef` 只作引用与 `guidance`。
- 记忆卡显式字节预算/裁剪参数（MVP 固定 top-k 上限并只输出紧凑字段，避免上下文膨胀）。
- 通用命令输出解析器：MVP `capture add` 只解析 `save/reload/readback/diff/DRC/对账` 等关键证据
  字段并复用现有 typed 规范化；其他输出保留原件与哈希并标摘要缺测，不维护通用解析层。

## 落地顺序与验收

1. **P0 接口定稿（已完成，v0.1 冻结）**：`internal/designmemory` 实现受控 target facts、类型化
   谓词与三值求值、按阶段 verdict、`locally-replayable`/`attested` 信任边界、规范化与内容 ID；
   不接 daemon/连接器、不改 `protocol`，单测见 `go test ./internal/designmemory/`。
2. **手工 fixture 离线 PoC（已完成）**：实现并验证 `memory schema`、`validate`、`search`、`match`、
   `show`、`reuse-plan`；合成 fixture 位于 `internal/app/testdata/design-memory/`（两条模块记录、
   正/负标注 `cases.json` 与查询/bindings），自动测试见 `cmd_memory_test.go`；仍不建采集平台。
3. **平台闭环离线部分（已完成）**：实现 `capture init/add`（关键输出摘要、`--role-map` 归一化）、
   `seal`、独立证据库写入、自校验记录、`outcome record/audit`、`usage record` 与 match/reuse-plan/
   show/outcome 自动使用事件，并以合成 fixture 走通 capture → seal → validate → match → reuse-plan
   → outcome/usage 离线链路。内置精选库加载与信任边界已实现但目录为空（合成 fixture 永不进入），
   公开 Skill 已接入离线 PoC 参考。下一步是现场执行：按
   [现场 Pilot 运行手册](design-memory-pilot.md)用 ESP32-S3 最小点灯板跑通 2–3 条完整 `live-verified`
   轨迹并做标准工作流对照，未达门槛先修设计/场景，不进公开库；精选记录需两次独立成功（或独立
   复核）且脱敏审阅；P2 项按真实需要再启动。

验收分两层：

- **离线**：封存—校验区分 `locally-replayable` / `attested`；记录目录无原始 blob；改一字节、
  伪造 `live-verified`、未知字段/版本、路径穿越、超大文件和脚本式适配器被拒；单元级匹配（改位号/
  网名仍按角色命中、负对照无关任务 `no-match`）；复用计划不读实例坐标/旧铜且 `guidance` 不进入
  兼容性结论；单元级归因统计只惩罚确认后的 `record-defect`，建议归因与抽查更正可追溯；版本漂移
  策略表通过（等价迁移保留资格、schema 不兼容降级、`toolVersionDrift` 要求重验）；使用台账记录
  命中/忽略/`guidance` 事件；旧 schema 迁移标 `stale` 仍可作 `guidance`。
- **现场与价值**：对一条已完整验收的真实记录，在新板（改变板框/位号/网络名/部分器件）上完成
  检索、单元选择、适配、重新生成、typed 执行、保存重载与独立验收，并按实验门槛记录成本与收益；
  完成前相关能力保持 `planned`，离线通过不签现场或价值通过。

不做：独立向量数据库或网络服务；自动写板/自动发布；替代 `standard-parts`、`blocks`、`examples` 或
`audit`；保存模型隐藏推理；在不读取当前真实器件、规则与回读的情况下承诺复用成功；把只有经验的
文本字段包装成可执行复用。
