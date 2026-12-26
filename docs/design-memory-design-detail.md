# 设计记忆：字段、检索与命令（详细稿）

本页承接[主设计](design-memory-design.md)，给出目录、复用单元、字段、规范化、低摩擦采集、状态与
证据依据、兼容性、检索、价值验证、CLI 签名、包边界与验收用例。

状态：**v0.1 方案冻结（2026-12-26）**。P0 核心接口已落在纯离线 Go 包
`internal/designmemory`（用 `go test ./internal/designmemory/` 验证）；第 2 步离线 PoC 的
`easyeda memory schema|validate|search|match|show|reuse-plan` 已实现并有合成 fixture 与自动测试；
第 3 步平台闭环的离线部分 `capture init/add`（关键摘要解析、`--role-map` 映射）、`seal`、
`outcome record/audit`、`usage record` 与自动使用事件已实现；内置精选库只读加载/信任边界已实现
（`data/` 目前为空，只含说明），公开 Skill 已接入离线 PoC 参考。真实轨迹现场复用、价值对照实验
待现场执行（见[现场 Pilot 运行手册](design-memory-pilot.md)）；持久索引、导出导入等仍属 P2，
标为 planned/P2 的命令不是当前可用命令。

## P0 接口定稿（v0.1 冻结）

与后续草案冲突时，以本节规则和 `internal/designmemory` 的代码/测试为准：

| P0 问题 | 代码入口（`internal/designmemory`） | 冻结结论 |
|---|---|---|
| 受控 `target facts` | `types.go`、`facts.go`：`ParseFactsJSON`、`FactVocabulary`、`LookupFactField`、`ParseFactValue`、`ParseQuantity` | 目标事实只能用注册的 `target.*` 路径，未知字段报错，缺失字段保持 unknown |
| 类型化谓词 | `predicate.go`：`ParsePredicates`、`CompilePredicate`、`EvaluatePredicates` | 封闭语法（`eq|ne|lte|gte|in|range|exists|allOf|anyOf|not`）；`rhs` 类型化，quantity 用 `{value,unit}`；无脚本/表达式；三值逻辑 fail-closed |
| 按阶段 verdict | `verdict.go`：`AssessUnit`、`StageVerdict` | 输出按阶段的 `verdicts` 与 `overall`；只有确定性阶段参与；`guidance` 绝不进入 verdict |
| `attested` 信任边界 | `types.go`、`evidence.go`：`LibraryOrigin`、`ParseAttestationJSON`、`Attestation.Validate`、`DeriveEvidenceBasis` | 只有 `builtin` 或显式 `trusted-library` 来源能凭审阅记录获得 `attested`；本地/导入/未知来源一律不行 |
| 规范化与内容 ID | `canonical.go`：`CanonicalJSON`、`SemanticHash`、`ContentID`、`ValidRecordID` | 禁止浮点；整数基本单位；确定 JSON 编码；ID 为 `dm_` + 16 位小写十六进制；审阅与易变字段不参与 |

### 受控 target facts

事实文档是 `{"schemaVersion":1,"facts":{...}}`，键必须是注册表中的规范路径（统一 `target.` 前缀），
**未知字段拒绝**而不是忽略；缺失字段在求值时是 unknown，绝不默认成 false/true：

```json
{
  "schemaVersion": 1,
  "facts": {
    "target.board.copperLayers": 2,
    "target.board.outline.mode": "fixed",
    "target.board.sizeMm.width": {"value": 40, "unit": "mm"},
    "target.board.thicknessMm": {"value": "1.6", "unit": "mm"},
    "target.supply.3v3": true,
    "target.supply.3v3.currentMaxMa": {"value": 0.5, "unit": "A"},
    "target.supply.vin.maxVoltage": {"value": 5, "unit": "V"},
    "target.requirements.lowNoiseLdo": false
  }
}
```

首期词汇（以 `FactVocabulary()` 为准，按路径排序；变更需改代码和测试）：

| 分组 | 字段（规范单位/取值） |
|---|---|
| 板与机械 | `target.board.copperLayers`（整数 1..64）、`target.board.outline.mode`（`fixed|adjustable`）、`target.board.sizeMm.width` / `.height`（`um`，输入 `mm/um`）、`target.board.thicknessMm`（`um`，输入 `mm/um`）、`target.board.bgaPresent`（布尔） |
| 器件与电源 | `target.parts.hasBga`（布尔）、`target.supply.3v3` / `target.supply.5v0`（布尔）、`target.supply.3v3.currentMaxMa` / `target.supply.5v0.currentMaxMa`（`mA`，输入 `A/mA`）、`target.supply.vin.maxVoltage`（`mV`，输入 `V/mV`） |
| 需求、接口与制造 | `target.requirements.lowNoiseLdo`、`target.requirements.controlledImpedance`、`target.interfaces.usb` / `.can` / `.ethernet`、`target.manufacturing.handSolder`、`target.manufacturing.jlcBasicOnly`（均为布尔） |

- 数量值必须是 `{ "value": <数字或十进制字符串>, "unit": "<单位>" }`，不接受裸数字或无单位值；
  换算用精确有理数得到整数基本单位（`um`、`mV`、`mA`、`mdeg`、`raw`），非整数结果、溢出、不支持
  的单位、错误类型、未知键和事实取值范围越界都报错。
- 事实文档校验字段范围（例如板宽 1 mm..2000 mm）；谓词阈值用 `ParseQuantity` 只做单位换算，不受
  事实范围限制（例如可写 `lte 0.5mm` 作为更严格门槛）。单位换算不经过浮点。
- 已知的 P0 词汇冗余（`target.board.bgaPresent` 与 `target.parts.hasBga`）保留为兼容别名，新记录
  优先使用 `target.parts.hasBga`；删除或改路径必须升级 schema，不能在记录里自造同义字段。

### 类型化谓词

`Predicate` 的 JSON 形态：`id`（可选）、`kind`、`lhs`、`rhs`、`min`、`max`、`predicates`（复合
子项）、`predicate`（`not` 子项）、`required`（省略时默认 `true`）。`kind` 封闭为
`eq|ne|lte|gte|in|range|exists|allOf|anyOf|not`：

```json
[
  {"id": "rail-3v3", "kind": "eq", "lhs": "target.supply.3v3", "rhs": true},
  {"id": "current-le-500", "kind": "lte", "lhs": "target.supply.3v3.currentMaxMa",
   "rhs": {"value": 500, "unit": "mA"}},
  {"id": "width-30-50", "kind": "range", "lhs": "target.board.sizeMm.width",
   "min": {"value": 30, "unit": "mm"}, "max": {"value": 50, "unit": "mm"}},
  {"id": "outline", "kind": "in", "lhs": "target.board.outline.mode", "rhs": ["fixed", "adjustable"]},
  {"id": "all", "kind": "allOf", "predicates": [
    {"kind": "eq", "lhs": "target.board.copperLayers", "rhs": 2}
  ]}
]
```

- 叶子 `eq/ne/in/lte/gte/range` 的字面量按字段类型解析：布尔/整数/枚举直接用对应 JSON 类型，
  quantity 必须用带单位的 `{value,unit}`；`lte/gte/range` 只支持整数/quantity；`in` 是非空数组；
  `range` 用 `min/max`（至少一个，闭区间，min≤max）；`exists` 只接受 `lhs`。
- 组合：`allOf/anyOf` 只接受非空 `predicates`，`not` 只接受一个 `predicate`；叶子不能带子项，
  组合不能带叶子载荷；嵌套深度上限 32、节点上限 256。未知字段/未知 `kind`/未注册 `lhs`/类型或
  单位不匹配在编译时报错，不是运行时忽略。
- 求值三值逻辑：事实缺失 → `unknown`（含 `exists` 对缺失字段也为 `unknown`）；`allOf` 有一个
  `false` 即 `false`，否则有 `unknown` 即 `unknown`；`anyOf` 有一个 `true` 即 `true`，否则有
  `unknown` 即 `unknown`；`not` 保持 `unknown`。必需谓词中任一 `false` 汇总为 `false`，否则任一
  `unknown` 汇总为 `unknown`；`required:false` 的谓词只报告结果、不影响汇总。
- `requirements[].assert` 复用同一词表和取值规则：`field` 必须是注册的 `target.*` 路径、`op` 属于
  封闭集合；quantity 的 `value/unit` 按上述精确换算，写入 `assert` 的数值只作来源记录，实际比较
  一律经 `CompiledPredicate`。

### 按阶段 verdict

`AssessUnit(UnitAssessmentInput)` 的输入包含单元 ID/kind、各阶段 `StageState`（`level`、`status`、
`available`、`consumerSupported`、`adaptations`）、可选 `requestedStages`、各阶段 `bindings`、
`predicates`、`facts` 和单独的 `guidance`。冻结语义：

- `StageState.level=deterministic` 只允许用于 `connectivity`、`layout-plan`、`routing`；其余阶段
  （`requirements`、`selection`、`readback-diff`）声明确定性是输入错误，而不是悄悄忽略。
- 只有 `requestedStages` 范围内（省略时为单元中所有确定性阶段）的阶段产生 `verdicts[stage]` 与
  `reasons[stage]`；`guidance` 阶段只进独立 `guidance` 清单和 `overallReasons` 的
  `stage-not-deterministic:<stage>`，永不进入 `verdicts`。确定性阶段的最低要求是
  `available:true`、`consumerSupported:true`、`status:"live-verified"`；缺失/不可用、缺少消费者、
  状态不足或绑定冲突是 `incompatible`；绑定未定/歧义和必需谓词 unknown 是 `unknown`；
  `incompatible` 在同一阶段内压过 `unknown`。
- 单元级必需谓词适用于请求范围内每个确定性阶段；非必需谓词不阻断。阶段有 `adaptations` 且无
  硬错/未知时为 `compatible-with-adaptations`；请求确定性阶段但单元未提供（或请求的 scope 没有
  任何确定性阶段）时走 `stage-unavailable`/`no-deterministic-stage`，`overall` 为 `unknown`（显式
  请求但已声明确定性能力而缺失时为 `incompatible`）；`overall` 汇总规则为
  `incompatible > unknown > compatible-with-adaptations > compatible`。
- 因此同一个单元可以 `connectivity` 为 `compatible`、`layout-plan` 为 `incompatible`，整体
  `incompatible`，但用 `requestedStages:["connectivity"]` 仍可得到 `overall:"compatible"`。

### 证据依据与信任边界

- `LibraryOrigin` 是调用方根据实际加载位置决定的枚举：`builtin`（CLI 内置 `go:embed`）、
  `trusted-library`（用户显式配置的可信只读库）、`local`、`imported`、`unknown`。**来源绝不从
  记录 JSON 解析**，也不能由记录自报。
- `DeriveEvidenceBasis` 顺序：本地证据库原件齐全且逐字节哈希一致 → `locally-replayable`；否则
  `origin.CanAttest()` 为真（仅 `builtin`/`trusted-library`）且 `attestation.json` 结构有效、
  `sourceRecordId` 匹配、`reviewedSha256` 匹配按记录 ID 同一 canonical 语义对象重算的完整 64 位
  SHA-256 → `attested`；否则 `incomplete` 并返回稳定原因码（缺失证据、无审阅、不可信来源、
  schema/字段/记录 ID/哈希不匹配等）。
- `local`/`imported`/`unknown`/空来源即使带完美格式的 `attestation.json` 也只能得到
  `incomplete`（`untrusted-attestation-origin:*`）；`attestation` 本身不进入内容 ID。
  `ParseAttestationJSON` 严格拒绝未知字段、尾随值和非法类型；`Validate` 检查必填字段、schema、
  记录 ID 与 SHA，`reviewedSha256` 不是 mtime/文件字节哈希而是语义对象哈希。

### 规范化与内容 ID

`CanonicalJSON` 拒绝 `float32/float64`、非整数 `json.Number` 和含小数的 `json.RawMessage`，用无
HTML 转义的确定 JSON 编码；`SemanticHash` 返回完整 SHA-256；`ContentID` 返回 `dm_` 加前 16 位
小写十六进制；`ValidRecordID` 校验形状。记录组装方须只把语义字段放入哈希信封（不包含
`id`、`recordStatus`、`evidenceBasis`、`attestation`、`provenance` 时间/捕获 ID、`sanitized`
和原始证据字节），具体信封在后续 seal 步骤实现并由测试锁定。

## 第 2 步离线 PoC 实现（已完成）

已实现范围（全部离线，不接 daemon/连接器/EDA，不注册 typed action）：

| 命令 | 实现要点 |
|---|---|
| `easyeda memory schema [section]` | 总览或单个段（`target-facts`、`predicates`、`manifest`、`requirements`、`selection`、`connectivity`、`layout-plan`、`routing`、`readback-diff`、`units`、`reuse`、`decisions`、`pitfalls`、`evidence`、`attestation`）；facts/predicates 词表与 `internal/designmemory` 同源 |
| `easyeda memory validate <dir\|id>` | 校验 manifest、文件 SHA-256、canonical content ID、派生 recordStatus、units/reuse schema、证据引用与 live 证据门槛、`locally-replayable`/`attested` 证据依据；有效退出 0，无效/证据依据不完整退出 3 |
| `easyeda memory search` | 校验通过的本地/`--library`/`--trusted-library` 记录/单元文本、标签、阶段、状态过滤；信息性结果不产生兼容性 verdict |
| `easyeda memory match` | 读结构化需求 + 可选 `--facts`/requirements `targetFacts` + 可选目标连接哈希；对单元调用 `AssessUnit` 生成按阶段 verdict 记忆卡（matched/gaps/unknowns/adaptations/guidance/warnings/reasons），`--exit-code` 无 compatible/compatible-with-adaptations 时退出 2 |
| `easyeda memory show` | 输出整条记录（默认隐藏 `layout-plan.pcb.instance`）、指定 section 或指定 unit |
| `easyeda memory reuse-plan` | 解析记录/单元、可选 bindings/目标连接哈希/`--stage`，写复用计划 JSON：按阶段 scope/verdicts/overall、bindings、adaptations、stageInputs、guidance、requiredChecks、ignoredInstancePaths；不读实例坐标、不写工程 |

手工合成 fixture 位于 `internal/app/testdata/design-memory/`（README 明确标注 **synthetic，不是真实
EDA 证据**）：

- 两条完整记录 `dm_a227e638de118b36`（两层 3.3V LDO `ldo-3v3`）与
  `dm_10857f6ca3b98e24`（四层低噪声 LDO `ldo-3v3-lownoise`），含 17 个合成证据 blob 与完整六段文档；
- 正/负标注用例 `cases.json`、`queries/`（requirements、facts、bindings、目标连接草稿）：两层正例命中
  A 为 `compatible-with-adaptations`，低噪声正例命中 B 为 `compatible`，无关 5V 任务为
  `incompatible`/noMatch，缺少事实为 `unknown`/noMatch；
- 测试覆盖：schema、validate（fixture/篡改/路径穿越/缺证据/可信库审阅边界）、search/show、
  match 正负用例与 scope/`--facts`/`--require-replayable`/`--exit-code`、reuse-plan（正常、scope、
  缺 bindings unknown、不兼容、无实例坐标泄漏）、`--library` 离线加载。

**PoC 边界**：仍不实现采集自动化（`capture/seal`）、台账（`outcome/usage`）、目标连接 IR 实例化与
`sch design-diff` 对比（`--connectivity` 当前只计算目标哈希）、真实现场记录与精选库。fixture 仅验证
接口与离线行为，不能作为现场或价值验收证据。

## 第 3 步平台闭环（离线部分已实现）

已实现 `easyeda memory` 采集/封存/结果台账的离线闭环（仍不接 daemon/连接器/EDA）：

| 命令 | 实现要点 |
|---|---|
| `easyeda memory capture init --out <dir> [--title]` | 拒绝非空目标目录；生成 `capture.json`、`raw/`、`machine/` 与 `notes/` 模板（六阶段 + units/decisions/pitfalls/reuse） |
| `easyeda memory capture add --capture <dir> --kind <kind> --file <file> [--id] [--result] [--tool-version k=v] [--role-map <file>]` | 校验 kind/result；复制原件到 `raw/`；按字节 SHA-256 生成 proof；更新 `capture.json.sources`；自动 ID `ev:<kind>-NNN`；解析关键字段生成 `machine/<id>.json` 摘要（`save`/`reload` 非 `saved:true`/`completed:true` 强制 `incomplete`，`diff`/`drc`/`layout-check`/`visual-check` 失败强制 `fail`，`lib-readback` 提取 part/库身份/引脚数等）；`connectivity-readback` 必须提供封闭 schema 的 `--role-map`，按器件/网络映射为角色/槽位视图并写回 `machine/<id>.json.normalized`，未映射 ID fail-closed；`--role-map` 用于其他 kind 时只校验可读 JSON 并记录哈希 |
| `easyeda memory seal --from <capture-dir> [--out <record-dir>] [--allow-partial] [--json]` | 加载 notes 并校验顶层 schema；将证据原件复制进本地 `evidence/<sha256>`；按证据推导六阶段状态与 recordStatus（不从自报状态升级）；计算 content ID；临时目录写入后自校验 `validate` 再原子改名；默认写入本地库 `records/<id>`；同内容重复封存幂等，冲突目标拒绝；缺少阶段时无 `--allow-partial` 报错 |
| `easyeda memory outcome record --reuse <reuse.json> --result success\|failed\|aborted --stage <stage> [--attribution] [--failure-class] [--note] [--evidence]` | 读复用计划生成 `suggestedAttribution`（如 incompatible→target-mismatch、compatible 后执行失败→record-defect 候选）；显式 attribution 记为 `confirmed/overridden`，省略时对明确建议 auto-confirmed，否则 unknown；追加 `ledger/outcomes.jsonl`；证据文件只记 `sha256:` 哈希 |
| `easyeda memory outcome audit --outcome <id> --attribution <attr>` | 定位原 outcome 行并追加 `kind:"correction"` 更正行，不改写旧行；未知 outcome 报错 |
| `easyeda memory usage record --event ignored\|guidance-used --memory <id> --unit <unit-id> [--reuse <plan>] [--note]` | 追加 `ledger/usage.jsonl`，只含哈希/ID/枚举/notes，不参与排序 |

自动测试 `TestMemoryCaptureSealClosedLoop` 已用合成 fixture 走通：`capture init → capture add（17 个
证据）→ seal → validate → match → reuse-plan`；另有非空目录拒绝、重复 proof ID、`--allow-partial`
封存不完整记录、outcome 自动/显式归因、audit 追加更正、usage 事件等测试。fixture 仍明确是 synthetic，
不是现场验收。

**自动使用观测**：`match` 自动追加 `match`（含 `querySha256`、`noMatch`、候选 `memoryId#unitId`），
`reuse-plan` 为每个写出单元追加 `candidate-adopted`（含 `reusePlanSha256`、`verdict`），`show --unit`
追加 `candidate-shown`，`outcome record` 追加 `outcome-recorded`；这些事件 best-effort 写入本地
`ledger/usage.jsonl`，不保存需求原文/路径/工程身份，不参与排序，且自动测试默认复制 fixture 到临时
home，避免污染仓库 testdata。

**精选库与 Skill 接入（本轮部分完成）**：`internal/designmemory/builtin.go` 通过 `go:embed data`
提供只读内置精选库加载；`internal/designmemory/data/` 目前只有说明文件（**空精选库**，合成 fixture
永不进入）；内置来源只有带有效 `attestation.json` 且无本地 blob 的记录才可按 `attested` 加载，
`memoryLoadBuiltinRecordsFromFS` 已用 `fstest.MapFS` 测试加载/拒绝逻辑。公开 Skill 新增
`.agents/skills/easyeda-agent/references/design-memory.md` 并在 `SKILL.md` 工作循环与任务表路由，
明确它是离线 PoC、`no-match`/`incompatible` 回归正常流程、`guidance` 不替代回读验收。

**仍待现场执行**：真实 EDA 轨迹、ESP32-S3 标准工作流对照实验需已连接的 Web EDA/daemon 与真实工程，
当前环境 `easyeda health` 无可用 daemon 窗口，未伪造现场结果；操作顺序见
[设计记忆现场 Pilot 运行手册](design-memory-pilot.md)。

## 存储与目录

```text
~/.easyeda-agent/design-memory/          # 本地库；EASYEDA_MEMORY_DIR 可覆盖
  captures/<capture-id>/                 # 捕获工作区（可变）
      capture.json
      raw/                               # 既有命令输出原件
      machine/                           # capture add 解析出的机器摘要
      notes/                             # Agent 补写的理由/前提/单元/适配
  evidence/<sha256>                      # 独立本地证据库，内容寻址；不随记录导出
  records/dm_<id>/                       # 封存后的不可变记录（不含原始 blob）
  ledger/outcomes.jsonl                  # 复用结果与归因更正，仅追加
  ledger/usage.jsonl                     # 检索/采纳/忽略/guidance 使用事件，仅追加（本地，无工程身份）
  ledger/lifecycle.jsonl                 # 弃用/取代事件，仅追加（P2 写入）
```

封存记录目录：

```text
dm_<id>/
  manifest.json
  requirements.json         # 需求
  selection.json            # 选型决策与理由
  connectivity.json         # 规范化 Connectivity IR（角色视图）
  layout-plan.json          # 布局计划：参数 / 实例分离
  routing.json              # 布线规则、策略与结果摘要
  readback-diff.json        # 保存/重载/新回读与独立 diff
  units.json                # 模块 / 决策 / 整板复用单元
  decisions.json            # 跨阶段取舍
  pitfalls.json             # 现象→原因→修法→适用条件
  reuse.json                # 槽位、声明式谓词、适配、复用级别与禁止项
  evidence.json             # 证据引用、工具版本与哈希（不含本机路径/可用性）
  attestation.json          # 仅精选/公开记录：审阅与来源背书
```

- 原始证据只放在 `evidence/<sha256>`（本地）或 `raw/`（捕获中）；记录里的 `evidence.json` 只记录
  哈希、摘要与工具版本，**不记录本机存储路径或可用性**，记录目录没有 `blobs/`。原件是否可本地复核
  由 `validate` 查询证据库后派生为 `evidenceBasis`。本地证据库不进入 `export`、不随精选库提交、
  不自动上传。
- 内置精选库位于 `internal/designmemory/data/<id>/`，与记录目录同构，用 `go:embed` 随 CLI 发布，
  只读；每条都带 `attestation.json`，证据引用只含哈希与摘要，原件不随库发布。
- `records/` 默认可被搜索；`--library <目录>`（可重复）或 `EASYEDA_MEMORY_LIBRARIES`（路径分隔符
  分隔）追加只读目录。MVP 不建持久索引：`search`/`match` 直接扫描记录与 `units.json`，在数百条
  记录以内足够；持久索引缓存与可选向量侧车留作 P2，按规模与评测结果决定。
- 本地库只由本机用户写入；不提供网络同步、上传或服务进程。`usage.jsonl` 和 `outcomes.jsonl` 只记
  哈希/ID/枚举/notes，不记工程 UUID 或私有原文；MVP 固定 top-k 上限与紧凑记忆卡字段，显式字节
  预算与裁剪参数留作 P2。证据库清理、配额与 `purge` 命令也是 P2；MVP 要求证据目录仅本机用户可读，
  删除只能人工处理且不改写已封存记录。

## 复用单元与阶段消费者

`units.json` 把整板轨迹切成可检索、可适配的单元；`match` 返回 `(memoryId, unitId)` 记忆卡，
`reuse-plan` 以单元为单位生成绑定：

```json
{
  "schemaVersion": 1,
  "units": [
    {
      "id": "ldo-3v3",
      "kind": "module",
      "title": "3.3V LDO 外围与局部回流",
      "blockRef": null,
      "requirementRefs": ["REQ-PWR-01"],
      "stageRefs": {
        "selection": ["ldo", "cin", "cout"],
        "connectivity": {"components": ["ldo", "cin", "cout"],
                         "nets": ["pwr:3v3", "pwr:gnd", "sig:vin"],
                         "modules": ["ldo-module"]},
        "layout-plan": {"module": "ldo-module", "constraints": ["con-ldo-adjacent"],
                        "strategy": ["输入/输出电容贴对应引脚，GND 回流短直"]},
        "routing": {"netPlans": ["pwr:3v3", "pwr:gnd"], "pitfalls": ["PIT-002"]}
      },
      "reuseLevels": {
        "selection": "guidance",
        "connectivity": "deterministic",
        "layout-plan": "deterministic",
        "routing": "guidance"
      },
      "preconditions": ["3.3V 输出电流需求 ≤ 500mA", "无低噪声/低压差指标要求"]
    },
    {
      "id": "dec-stackup-2layer",
      "kind": "decision",
      "title": "选择两层板的条件",
      "decisionRefs": ["DEC-STACKUP-01"],
      "appliesWhen": [{"kind": "eq", "lhs": "target.board.copperLayers", "rhs": 2}],
      "reuseLevels": {"decisions": "guidance"}
    },
    {
      "id": "board-esp32-blink",
      "kind": "board",
      "title": "ESP32-S3 最小点灯板整板",
      "moduleUnits": ["ldo-3v3", "mcu-min"],
      "integrationConstraintRefs": ["con-edge-usb", "con-antenna-keepout"],
      "reuseLevels": {"layout-plan": "guidance", "routing": "guidance"}
    }
  ]
}
```

- `kind` 只取 `module` / `decision` / `board`。`module` 是首选检索与复用单元；`board` 用于整板
  溯源、模块组合与跨模块集成约束，不因整板相似度低而挡住模块复用。
- `blockRef` 指向已有块时，拓扑事实以块为准，单元只保存该次设计特有的理由、前提、约束/策略和
  踩坑，不复制第二份已验证拓扑；新拓扑不在块库重复登记，只留轨迹证据。
- 单元通过 `stageRefs` 引用阶段文档里的角色/约束/策略/决定 ID，不复制连接、规则或坐标；同一记录
  内各引用必须闭合。
- 复用级别按单元内各阶段声明，取值与消费者：

| 阶段/内容 | 可声明的最高复用级别 | 首个消费者或校验 | 说明 |
|---|---|---|---|
| `selection` 候选、理由、前提 | `guidance` | 当前 `lib search/get`、`standard-parts.json` 重查 | 不自动选型，不作兼容性证明 |
| `connectivity` 模块角色子图与端口 | `deterministic` | 按槽位实例化为目标 IR，再走 `sch design-diff` 与连接校验 | 唯一首期完整确定性拓扑消费者 |
| `layout-plan` 约束/模块关系 | `deterministic`（仅现有 `sch layout-plan` / `pcb layout-plan` 输入 schema 接受的字段） | 当前 planner 输入校验与重算 | 未落入现有输入 schema 的策略、顺序与说明只能 `guidance`；绝对坐标永不读取 |
| `routing` 规则、线宽/层/过孔约束 | `deterministic` 仅限现有配置/检查 schema 可核对字段 | 与当前板真实规则回读核对，再交现有规则/布线流程 | 不是自动写规则；前置条件是当前板真实规则已读取 |
| `routing` 顺序、包地/扇出/过孔策略、踩坑 | `guidance` | 无确定性消费者，只进入记忆卡/复用计划提示 | 不得计入 `compatible` 判定 |
| `decisions` / `pitfalls` | `guidance` | Agent 阅读；前提可由声明式谓词判定后列出 | 不自动执行 |
| `readback-diff` | `not-reusable` | 只用于记录状态与证据判断 | 旧证据永远不是本次验收 |

- `seal` 必须检查 `reuseLevels`：对每个 `deterministic` 声明，该阶段必须有证据支持的状态且字段
  属于上表可消费集合；否则报 `unsupported-reuse-level`，要求降为 `guidance`。`reuse-plan` 只为
  `deterministic` 部分产生绑定与兼容性结论，`guidance` 另列清单。

## 记录 ID、规范化与哈希

**记录 ID**：`dm_` 加 16 位小写十六进制，取自语义内容的规范化 JSON 的 SHA-256：

```text
id = "dm_" + sha256(canonical({
  schemaVersion, kind, title,
  stages:    {name: sha256(canonical(stageDoc))},
  auxiliary: {name: sha256(canonical(auxDoc))},   # units/reuse/decisions/pitfalls/evidence；不含 attestation
  compatibility, links
}))[:16]
```

- 不进入 ID：`id`、`recordStatus`、`evidenceBasis`（派生）、`attestation`（审阅元数据，见下文
  `reviewedSha256`）、`provenance` 的封存时间/捕获 ID、`sanitized` 标志、原始证据字节（只以
  `evidence.json` 的哈希引用参与）。
- **canonical JSON**：UTF-8、无 BOM、LF、键按字典序、无多余空白；**不使用浮点数**。物理量在规范化
  文档中用整数基本单位表示：PCB 长度 `µm`、角度 `0.001°`、电压 `mV`、电流 `mA`、原理图坐标
  `raw`（0.01 inch）、器件/线宽等按 schema 声明的基本单位；其他单位只在输入/展示层换算，换算用
  精确整数运算，禁止 `-0`。文中的易读 `mm`/`V` 示例是说明，落盘规范化值以声明的整数单位为准。
- 集合按稳定键（`id`/`role`/`slot`/`name`）排序，不得依赖 Go map、文件遍历或数据库返回顺序；
  只有语义是序列的字段（模块阅读顺序、布线顺序等）保留顺序。
- **去除易变与非语义字段**：工程/文档/窗口/标签 UUID、运行时 `primitiveId` 和对象 ID、绝对路径、
  时间、会话与审计 ID、连接器日志、界面状态。原值只留在本地证据库或摘要中。
- **角色/槽位作为复用键**：规范化视图的器件用角色 ID（如 `mcu`、`ldo.u1`、`ldo.cin`），网络用语义
  槽位（如 `pwr:3v3`、`sig:xtal_in`），不保存某块板的位号和网名作为匹配键；原实例映射只留在证据
  与本地来源。改位号、改网名后仍按角色匹配。
- **文件哈希与语义 ID 分开**：阶段文件原始字节的哈希写入 `manifest` 供完整性检查；ID 覆盖规范化
  语义，内容相同而空白/键顺序不同得到同一 ID。同 ID 不同字节报 `id-conflict`，不覆盖。

## 低摩擦采集（capture）

捕获目录由 `capture.json` 组织，`raw/` 是命令原件，`machine/` 由工具生成，`notes/` 只放 Agent
必须写的非派生内容：

```text
capture/
  capture.json
  raw/{lib-readback.json, connectivity.json, layout-check.json, save.json, reload.json,
       readback.json, diff.json, drc.json, route-reconcile.json, visual-check.json, ...}
  machine/...                 # capture add 解析结果（证据条目、摘要、版本）
  notes/
    roles.json                # 角色/槽位声明（连通性规范化必需）
    requirements.json  selection.json  decisions.json  pitfalls.json
    reuse.json  units.json
```

```json
{
  "schemaVersion": 1,
  "title": "ESP32-S3 最小点灯板：3.3V LDO，单页 + 两层 PCB",
  "notes": {
    "requirements": "notes/requirements.json", "selection": "notes/selection.json",
    "decisions": "notes/decisions.json", "pitfalls": "notes/pitfalls.json",
    "reuse": "notes/reuse.json", "units": "notes/units.json", "roles": "notes/roles.json"
  },
  "sources": [
    {"kind": "lib-readback", "file": "raw/lib-readback.json"},
    {"kind": "connectivity", "file": "raw/connectivity.json", "roleMap": "notes/roles.json"},
    {"kind": "layout-check", "file": "raw/layout-check.json"},
    {"kind": "save", "file": "raw/save.json"},
    {"kind": "reload", "file": "raw/reload.json"},
    {"kind": "readback", "file": "raw/readback.json"},
    {"kind": "diff", "file": "raw/diff.json"},
    {"kind": "drc", "file": "raw/drc.json"}
  ]
}
```

- `easyeda memory schema <section>` 离线输出该段 JSON Schema、字段说明和空模板（类似
  `sch compose schema`），不访问 EDA。`easyeda memory capture init --out <dir> [--title …]` 生成
  捕获目录、`capture.json` 与 `notes/` 模板。
- `easyeda memory capture add --capture <dir> --kind <kind> --file <path> [--role-map <file>]
  [--tool-version k=v...]`：计算并保存文件原件与 SHA-256、记录工具/宿主版本、追加 `evidence`
  条目，并用现有规范化/解析逻辑提取可派生摘要：
  - `save` 只认布尔 `saved:true`；非布尔、缺失或 `saved:false` 写入 `incomplete`。
  - `reload` 记录是否完成及身份；`readback`、`diff` 记录哈希、覆盖范围与不匹配项。
  - `connectivity` 结合 `notes/roles.json` 做角色/槽位规范化；缺少角色映射或解析不支持时保留
    原件、标缺测并提示，不猜测角色或连接。
  - 布局/布线检查、按网回读、对账、DRC、渲染检查只把工具已有结构化字段转为摘要；不重新设计
    检查算法。解析失败时 `capture add` 非零退出/警告，原件仍可保存为证据但不能自动升级状态。
- **派生与手写的边界**：哈希、版本、证据条目、可解析摘要、阶段状态由工具生成；角色/槽位、单元
  划分、选型理由、被拒选项、前提、跨阶段取舍、踩坑修法和复用适配必须由 Agent/人写入 `notes/`。
  `seal` 不补写、不推断理由；理由缺失保留 `rationaleStatus:"unrecorded"` 与 `completeness.gaps`，
  在记忆卡中提示。

## 各阶段文档

所有文档都有 `schemaVersion: 1`；未知主版本按迁移规则处理，当前 schema 下的未知字段在校验时拒绝。
示例里的 `…` 是占位符，物理量展示为易读单位，落盘按规范化整数基本单位。

### manifest.json

```json
{
  "schemaVersion": 1,
  "kind": "design-memory",
  "id": "dm_3f9c2a71b4e08d56",
  "title": "ESP32-S3 最小点灯板：3.3V LDO，单页原理图 + 两层 PCB",
  "recordStatus": "live-verified",
  "stages": {
    "requirements":   {"file": "requirements.json", "sha256": "…", "status": "source-only"},
    "selection":      {"file": "selection.json", "sha256": "…", "status": "offline-verified"},
    "connectivity":   {"file": "connectivity.json", "sha256": "…", "status": "live-verified"},
    "layout-plan":    {"file": "layout-plan.json", "sha256": "…", "status": "live-verified"},
    "routing":        {"file": "routing.json", "sha256": "…", "status": "live-verified"},
    "readback-diff":  {"file": "readback-diff.json", "sha256": "…", "status": "live-verified"}
  },
  "auxiliary": {
    "units": {"file": "units.json", "sha256": "…"},
    "decisions": {"file": "decisions.json", "sha256": "…"},
    "pitfalls": {"file": "pitfalls.json", "sha256": "…"},
    "reuse": {"file": "reuse.json", "sha256": "…"},
    "evidence": {"file": "evidence.json", "sha256": "…"}
  },
  "compatibility": {
    "recordSchema": 1,
    "tools": {"easyedaCli": "1.22.0", "connector": "0.9.x", "edaHost": "EasyEDA Pro Web 4.1.x"}
  },
  "links": {
    "parts": [{"role": "mcu", "lcsc": "C2913202", "deviceUuid": "…"}],
    "blocks": [],
    "derivedFrom": [],
    "supersedes": []
  },
  "completeness": {"gaps": []},
  "provenance": {"capturedAt": "…", "sealedAt": "…", "captureId": "…", "sanitized": true}
}
```

阶段名固定为 `requirements`、`selection`、`connectivity`、`layout-plan`、`routing`、
`readback-diff`；缺失时记 `"status":"missing"` 并省略 `file`/`sha256`，不能空文件冒充。精选记录
的 `auxiliary` 另有 `attestation` 指向 `attestation.json`。

### requirements.json / selection.json / connectivity.json

需求、选型、连接的记录内容与主设计一致，保持结构化、带来源和角色/槽位：

```json
{
  "schemaVersion": 1,
  "source": {"kind": "brief", "sha256": "…", "origin": "用户原始需求"},
  "constraints": [
    {"id": "REQ-PWR-01", "kind": "electrical", "hard": true, "origin": "explicit",
     "text": "3.3V 输出能驱动 ESP32-S3 模组与 LED",
     "assert": {"field": "target.supply.3v3.currentMaxMa", "op": "gte", "value": 500, "unit": "mA"},
     "sourceRef": "brief#power"}
  ],
  "interfaces": [{"id": "IF-USB", "kind": "usb", "role": "供电与下载", "hard": true, "origin": "explicit"}],
  "mechanical": [{"id": "REQ-MECH-01", "kind": "outline", "hard": false, "origin": "assumed",
                  "text": "无固定板框，按布局收紧", "assert": {"field": "target.board.outline.mode", "op": "exists"}}],
  "manufacturing": [{"id": "REQ-MFG-01", "kind": "assembly", "hard": true, "origin": "explicit",
                     "text": "手焊优先，避免 0402 与细间距"}],
  "openItems": ["LED 颜色未指定，实现取常见绿色"],
  "tags": ["esp32", "blink", "ldo", "single-sheet", "2-layer"]
}
```

- `origin` 只取 `explicit` / `clarified` / `assumed`；`assumed` 在复用时必须重新推断或列未知，
  不能当硬约束直接通过。`assert` 是固定字段与操作符（`eq|ne|in|gte|lte|range|exists`），不是表达式。
- requirements 不要求也不允许 `live-verified`：来源可追溯为 `source-only`，经交叉核对为
  `offline-verified`。

`selection.json`：

```json
{
  "schemaVersion": 1,
  "components": [
    {
      "role": "mcu", "function": "主控与无线", "requirementRefs": ["REQ-PWR-01", "IF-USB"],
      "selected": {"part": "ESP32-S3-WROOM-1-N8R8", "libraryUuid": "…", "deviceUuid": "…",
                   "lcsc": "C2913202", "package": "SMD,18x25.5mm",
                   "symbol": "…", "footprint": "…", "pinEvidenceRef": "ev:lib-readback-001"},
      "rationale": ["模组集成天线与 Flash，减少 RF 匹配与高速存储布线"],
      "rationaleStatus": "recorded",
      "preconditions": ["3.3V 电源余量 ≥ 500mA", "天线区按手册净空"],
      "alternatives": [{"part": "ESP32-S3 裸片", "reasonRejected": "需要外部 Flash、晶振与 RF 匹配"}],
      "evidenceRefs": ["ev:lib-readback-001"]
    }
  ]
}
```

- `rationaleStatus` 取 `recorded|partial|unrecorded`；缺失只如实标记并进入 `completeness.gaps`，不得
  从 diff 反推。库身份、封装、引脚绑定真实库回读证据；库存/价格前提带查询时间且复用时不冒充有效。
- 状态：有完整官方库回读引用且与需求映射可核对为 `offline-verified`；最终保存重载回读确认器件实际
  存在且匹配为 `live-verified`；只有文字理由为 `source-only`。

`connectivity.json`：规范化 Connectivity IR 的连接子集，字段与
[连接数据模型](schematic-connectivity-model.md#connectivity-ir) 一致，使用角色/槽位 ID 并去除
图面几何、坐标和运行时 ID：

```json
{
  "schemaVersion": 1,
  "source": {"tool": "sch connectivity", "rawSha256": "…", "evidenceRef": "ev:conn-readback-001"},
  "components": [{"id": "mcu", "role": "mcu", "libraryUuid": "…", "deviceUuid": "…"}],
  "pins": [
    {"componentId": "mcu", "number": "3", "name": "VDD3P3", "direction": "power", "netId": "pwr:3v3"},
    {"componentId": "mcu", "number": "42", "name": "NC", "connectionState": "nc"}
  ],
  "nets": [
    {"id": "pwr:3v3", "name": "3V3", "scope": "global", "role": "power"},
    {"id": "sig:led", "name": "LED", "scope": "local", "role": "signal"}
  ],
  "pinNet": [{"componentId": "mcu", "pinNumber": "3", "netId": "pwr:3v3", "connectionKind": "power"}],
  "modules": [
    {"id": "mcu-core", "core": "mcu", "members": ["mcu", "c-dec1", "c-dec2"],
     "ports": [{"netId": "sig:led", "direction": "out"}, {"netId": "pwr:3v3", "direction": "in"}]}
  ]
}
```

- 明确 NC 与已知悬空保持原义（`noConnected:true`、`connectionState:"nc"|"unconnected"`）；缺失
  证据不写为无连接。
- 模块的核心/外围归属、端口与内部直连是模块单元的核心；单位、稳定 ID 与角色约束沿用
  [数据驱动基准](../.agents/skills/easyeda-agent/references/schematic-data.md#数据驱动架构基准)。
- 状态：未经保存重载回读核对为 `source-only`/`offline-verified`；保存重载后新回读一致为
  `live-verified`。

### layout-plan.json

参数（可复用）与实例（仅溯源）分开；约束/模块字段标注是否被现有 planner 接受：

```json
{
  "schemaVersion": 1,
  "schematic": {
    "parameters": {
      "paper": {"kind": "A4", "strategy": "single-sheet"},
      "modules": [{"id": "mcu-core", "core": "mcu", "members": ["mcu", "c-dec1", "c-dec2"],
                   "ownership": "explicit", "layout": {"readingOrder": 0, "placement": "core-center"}}],
      "strategy": ["按核心/外围归属分区", "框内直连优先，跨模块用同名网络标签"]
    },
    "solver": {"commands": ["sch layout-plan", "sch layout-sheet-plan"], "version": "1.22.0", "inputSha256": "…"},
    "checks": {"ownership": "pass", "overlap": "pass", "evidenceRefs": ["ev:sch-layout-check-001"]}
  },
  "pcb": {
    "parameters": {
      "board": {"sizeMm": {"width": 40, "height": 30, "mode": "adjustable"}, "copperLayers": 2},
      "constraints": [
        {"id": "con-crystal-adjacent", "kind": "adjacent", "a": "crystal", "b": "mcu", "maxMm": 8, "hard": true,
         "consumer": "pcb.layout-plan"},
        {"id": "con-ldo-adjacent", "kind": "adjacent", "a": "ldo", "b": "cin", "maxMm": 3, "hard": true,
         "consumer": "pcb.layout-plan"},
        {"id": "con-antenna-keepout", "kind": "keepout", "role": "antenna", "allLayers": true, "hard": true,
         "consumer": "guidance"}
      ],
      "modules": [{"id": "mcu-core", "members": ["mcu", "c-dec1", "c-dec2"], "fixedAxis": [], "allowRotate": true}],
      "strategy": ["机械件与接口先定位", "去耦贴对应电源脚", "布局收紧后再算通道"]
    },
    "solver": {"commands": ["pcb layout-plan", "pcb layout solve"], "version": "1.22.0", "inputSha256": "…"},
    "checks": {
      "round1": {"status": "pass", "evidenceRef": "ev:layout-round1"},
      "round2": {"status": "pass", "save": true, "reload": true, "freshReadback": true,
                 "freshRender": true, "evidenceRef": "ev:layout-round2"}
    },
    "instance": {
      "note": "仅溯源；reuse-plan 与任何复用路径不得读取",
      "placements": [{"role": "mcu", "xMm": 18.5, "yMm": 12.0, "rotationDeg": 0, "side": "top"}]
    }
  }
}
```

- 只有 `consumer` 为现有 planner 输入 schema 接受的约束/模块字段可声明 `deterministic`；其余约束、
  `strategy`、实例均不得进入兼容性结论。`seal` 对未知 `consumer` 或与真实 schema 不符的声明拒绝
  升级。
- `parameters.board.sizeMm.mode` 取 `fixed` 或 `adjustable`；把固定板框记录复用到不同尺寸任务产生
  适配或 `incompatible`，不能静默缩放。
- 布局 `live-verified` 要求两轮自检与保存重载新回读/渲染证据；只有离线候选时最高 `offline-verified`。

### routing.json

```json
{
  "schemaVersion": 1,
  "rules": {
    "source": "live readback",
    "stackup": {"copperLayers": 2, "thicknessMm": 1.6, "material": "FR-4"},
    "clearance": {"signalMil": 6},
    "trackWidths": {"signalMil": 10, "powerMil": 20},
    "via": {"diameterMil": 24, "drillMil": 12},
    "netClasses": [{"name": "PWR", "nets": ["pwr:3v3"], "minWidthMil": 20}],
    "evidenceRefs": ["ev:rules-readback-001"]
  },
  "strategy": {
    "order": ["critical:clock", "gnd-fanout", "signals", "pour"],
    "netPlans": [
      {"slot": "sig:xtal_in", "layers": [1], "widthMil": 8, "maxVias": 0,
       "guard": {"kind": "gnd-fence", "clearanceMil": 12, "forbidPour": true},
       "lockAfterWrite": true, "consumers": {"layers": "guidance", "widthMil": "guidance",
       "guard": "guidance", "order": "guidance"}},
      {"slot": "pwr:3v3", "layers": [1, 2], "widthMil": 20, "maxVias": 2}
    ],
    "pour": {"gndLayers": [1, 2], "fit": "pour-fit", "rebuildAfterCopperChange": true}
  },
  "result": {
    "router": {"name": "official autoroute", "version": "…"},
    "perNet": [
      {"slot": "pwr:3v3", "connected": true, "tracks": 6, "vias": 2, "layers": [1, 2]},
      {"slot": "sig:led", "connected": true, "tracks": 1, "vias": 0, "layers": [1]}
    ],
    "unrouted": [],
    "reconcile": {"tool": "pcb plan-apply", "matched": true, "evidenceRef": "ev:route-reconcile-001"},
    "drc": {"status": "pass", "findings": 0, "evidenceRef": "ev:pcb-drc-001"}
  }
}
```

- 规则/宽度/层约束只有落在现有配置或检查 schema 可核对的字段上才可由 `reuse.json` 声明为
  `deterministic`（先读取当前板真实规则再比较）；布线顺序、包地、扇出/过孔策略和 `strategy` 文本
  首期均为 `guidance`。`result` 与原始铜几何只用于证据和复盘，不复用。
- 状态：实际写入后按网回读 + 对账 + DRC 通过为 `live-verified`；离线计划/模拟最高 `offline-verified`。

### readback-diff.json

```json
{
  "schemaVersion": 1,
  "targetSha256": "…",
  "checkpoint": {
    "save": {"saved": true, "evidenceRef": "ev:save-001"},
    "reload": {"completed": true, "evidenceRef": "ev:reload-001"},
    "freshReadback": {"sha256": "…", "scope": "full", "evidenceRef": "ev:readback-fresh-001"}
  },
  "diff": {
    "tool": "sch design-diff", "matched": true,
    "coverage": {"identity": true, "pinNet": true, "nc": true, "geometry": true},
    "mismatches": [], "evidenceRef": "ev:diff-001"
  },
  "checks": {
    "connectivity": {"status": "pass", "evidenceRef": "ev:conn-check-001"},
    "drc": {"status": "pass", "findings": 0, "evidenceRef": "ev:drc-final-001"},
    "geometry": {"status": "pass", "evidenceRef": "ev:geom-final-001"},
    "visual": {"status": "pass", "evidenceRef": "ev:visual-final-001"},
    "unresolved": []
  }
}
```

- `save.saved` 必须是布尔 `true`；`reload.completed`、新回读哈希与独立 diff 缺一不可。外层
  `ok:true`、自动保存、评分、`workflow/stage` 或旧截图不能替代。
- `diff.matched:false`、DRC 失败、部分 Apply、超时或未确认保存不允许 `live-verified`；未做的检查
  保持缺省/`incomplete`，不得填 `pass`。`coverage` 标出实际比较过的层面，未覆盖不计为相等。

### decisions.json / pitfalls.json / reuse.json

```json
{
  "schemaVersion": 1,
  "decisions": [
    {"id": "DEC-STACKUP-01", "stage": "layout-plan", "topic": "层数", "question": "两层还是四层",
     "chosen": "2-layer", "rationale": ["两电源域与较低信号密度可在两层完成", "成本与工艺更简单"],
     "preconditions": ["无受控阻抗要求", "无高密 BGA"],
     "rejected": [{"option": "4-layer", "reasonRejected": "当前密度不需要额外参考面"}],
     "evidenceRefs": ["ev:spec-001"]}
  ]
}
```

```json
{
  "schemaVersion": 1,
  "pitfalls": [
    {"id": "PIT-001", "stage": "routing", "symptom": "官方路由器报告成功但仍有 3V3 去耦网络未连",
     "cause": "success:true 不等于逐连接布通", "fix": "按网回读并用 net-path/DRC 核对；拆组重布或参数化手布",
     "appliesWhen": [{"kind": "eq", "lhs": "target.board.copperLayers", "rhs": 2}],
     "evidenceRefs": ["ev:route-reconcile-001"], "verified": true}
  ]
}
```

- `decisions` 只记跨阶段取舍；`selection.json` 记选型理由。`pitfalls` 只收录真实发生并已确认修法的
  条目；`verified:false` 仅作提示。复用前显式绑定 `pitfalls` 到单元或记录。

```json
{
  "schemaVersion": 1,
  "slots": {
    "components": [{"id": "ldo", "required": true, "partClass": "ldo-sot223",
                    "pinRoles": {"1": ["pwr:gnd"], "2": ["pwr:3v3"], "3": ["sig:vin"]}}],
    "nets": [{"id": "pwr:3v3", "role": "power", "scope": "global"},
             {"id": "pwr:gnd", "role": "ground", "scope": "global"}]
  },
  "stageReuse": {
    "selection": "guidance",
    "connectivity": "deterministic",
    "layout-plan": "deterministic",
    "routing": "guidance",
    "readback-diff": "not-reusable"
  },
  "predicates": [
    {"id": "rail-3v3", "kind": "eq", "lhs": "target.supply.3v3", "rhs": true, "required": true},
    {"id": "current-le-500", "kind": "lte", "lhs": "target.supply.3v3.currentMaxMa", "rhs": {"value": 500, "unit": "mA"}, "required": true},
    {"id": "no-low-noise", "kind": "eq", "lhs": "target.requirements.lowNoiseLdo", "rhs": false, "required": true}
  ],
  "adaptations": [
    {"id": "board-size", "kind": "parameter-change", "slot": "pcb.board.sizeMm",
     "effect": "重新运行布局规划与两轮自检，不缩放旧坐标"},
    {"id": "net-alias", "kind": "net-alias", "slot": "pwr:3v3", "effect": "绑定到目标同角色电源网络"}
  ],
  "forbidden": ["layout-plan.pcb.instance", "rawCopper", "readback-diff-as-proof"]
}
```

- `predicates` 使用上面 P0 定稿的封闭声明式语法：`kind`、`lhs`、类型化 `rhs`/`min`/`max` 与
  三值语义以 `predicate.go` 为准；`lhs` 只能引用受控 `target facts` 注册字段，无算术表达式、函数、
  脚本或命令。缺字段一律 `unknown`，不可配置为通过。
- `adaptations.kind` 是封闭枚举（`parameter-change|net-alias|ref-rename|part-variant|recompute-stage`），
  每项声明影响阶段与是否需重算；不含可执行代码。`forbidden` 列出不得进入复用的实例路径。

### evidence.json 与 attestation.json

```json
{
  "schemaVersion": 1,
  "proofs": [
    {"id": "ev:save-001", "kind": "save", "result": "pass", "capturedAt": "…",
     "toolVersions": {"easyedaCli": "1.22.0", "daemon": "…", "connector": "…", "edaHost": "…"},
     "artifact": {"sha256": "…", "bytes": 1234, "mediaType": "application/json"}}
  ]
}
```

- `kind` 封闭枚举：`brief|lib-readback|connectivity-readback|plan|layout-check|save|reload|readback|diff|drc|connectivity-check|route-readback|write-reconcile|visual-check|command-journal|selection-check`。
- `evidence.json` 只声明证据事实（哈希、字节数、类型、工具版本、时间）；不包含本机路径或存储标记，
  因此本地记录导出时无需改写该文件、不改变内容 ID。原件是否存在于本地 `evidence/<sha256>` 由校验
  时查询；本地封存的 `live-verified` 阶段要求支撑证据原件存在且逐字节一致。
- `attestation.json`（精选记录必需；不参与内容 ID）：

```json
{
  "schemaVersion": 1,
  "curator": "…",
  "reviewRef": "PR 或提交链接",
  "reviewedAt": "…",
  "sourceRecordId": "dm_…",
  "sourceVersion": "1.22.0",
  "reviewedSha256": "…",
  "notes": "两次独立目标板复用成功；已脱敏"
}
```

`reviewedSha256` 是按“记录 ID”同一 canonical 语义对象（不含 `attestation`）计算的完整 64 位
SHA-256；`validate` 重算并核对。它表示“审阅者按当时证据确认过历史声明”，不表示当前环境能复算或
当前板已验证。

## 状态模型与封存校验

### 阶段状态

| 阶段 | `source-only` | `offline-verified` | `live-verified` 的最低证据 |
|---|---|---|---|
| `requirements` | 来源可追溯、约束已结构化（正常完成态） | 经交叉核对/测试映射 | 不适用 |
| `selection` | 只有文字选择与理由 | 库身份/封装/引脚来自官方回读并哈希 | 最终保存重载回读确认器件实际存在且匹配 |
| `connectivity` | 草稿 IR | 离线校验/与工具输出核对 | 保存重载后的新回读与规范化 IR 一致 |
| `layout-plan` | 仅文字策略 | 离线候选/检查通过 | 两轮布局自检 + 保存/重载/新回读/渲染 |
| `routing` | 仅策略草案 | 离线计划或模拟 | 实际写入后按网回读 + 对账 + DRC |
| `readback-diff` | 未执行 | 仅离线 diff 样本 | `saved:true` + 真实重载 + 新回读 + 独立 diff |

`incomplete` 和 `missing` 表示证据或文件缺失，高于任何自称状态，不能靠修改声明升级。

### 记录状态与证据依据（派生）

按顺序判定，命中即止：

1. 任一阶段 `missing` / `incomplete`，或证据引用缺失/哈希不符 → `recordStatus: "incomplete"`。
2. `requirements` 可追溯，`selection` 至少 `offline-verified`/`live-verified`，且 `connectivity`、
   `layout-plan`、`routing`、`readback-diff` 均为 `live-verified` → `recordStatus: "live-verified"`。
3. 至少一个阶段 `live-verified` → `partial-live-verified`；否则 `offline-verified`。

`validate` 另算 `evidenceBasis`：

- `locally-replayable`：记录声明的证据原件都在本地 `evidence/<sha256>` 找到且字节哈希一致；所有
  `live-verified` 阶段的必需证据种类（如 `save`/`reload`/`readback`/`diff`/`drc` 等）齐全。
- `attested`：记录带合法 `attestation.json` 且 `attestation.reviewedSha256` 匹配重算的完整语义
  哈希；结构、文件哈希、状态推导合法，但本机证据库缺少所需原件，不能复算历史声明。
- `incomplete`：其余情况；`validate` 报具体缺失/不一致并以非零退出（见退出码）。

记录状态与证据依据都只描述这一条记录在当时的证据程度，不是当前板、当前版本或复用成功的证明。

### seal 流程

1. 读取捕获目录的 `capture.json`；拒绝未知主版本、绝对路径、`..`、符号链接逃逸、超过上限的单
   文件（默认 16 MiB）或记录（64 MiB）。
2. 执行/读取 `capture add` 已生成的机器摘要与 `notes/`；`seal` 不重新设计检查算法、不推断角色或
   理由。若缺少机器解析器不支持而无法派生的必需字段，标 `missing`/`incomplete`，不填默认值。
3. 规范化各阶段文档（整数基本单位、角色/槽位、集合排序、去除易变字段），检查规范化文档中不含
   工程/窗口 UUID、绝对路径、凭据模式；命中即拒绝封存。
4. 计算阶段状态与记录状态；请求声明高于证据支持时报 `status-unsupported`；默认拒绝，`--allow-partial`
   允许封存但写计算出的较低状态并记录 `statusConflict`/`completeness.gaps`。
5. 校验 `units.json`、`reuse.json` 的引用闭合、`reuseLevels` 与消费者支持；不支持的确定性声明报
   `unsupported-reuse-level`。
6. 把原始证据放入本地证据库（已存在同哈希文件则复用，不重复写入），在临时目录生成记录（不含原始
   blob）并原子改名到目标路径；ID 已存在则比较内容哈希：一致幂等成功，不一致报 `id-conflict`。

`memory validate` 重新执行 schema、路径、哈希、引用、状态、证据依据与旧 schema 迁移检查，并重算
内容 ID；不一致、伪造 `live-verified`、本地原件缺失且无有效审阅、越界路径或脚本式适配器均判无效
（退出码 3）。

## 版本漂移与迁移策略

旧记录不重写；是否需要迁移/降级按阶段和消费契约判定，不按工具版本号“一刀切”：

| 变化 | 记录与迁移处理 | 确定性复用资格 |
|---|---|---|
| 记录 schema 变化，存在语义等价的迁移规则 | 生成内存派生视图；原记录、原始文件哈希、内容 ID 与 `reviewedSha256` 都不变；`validate` 报迁移路径 | 迁移经校验确认语义等价时可保留；否则只能在派生视图上作 `guidance` |
| 工具/求解器版本变化，阶段消费 schema 未变 | 不迁移记录；`reuse-plan` 与记忆卡带 `toolVersionDrift` / `hostVersionDrift` 标记 | 可继续作为确定性输入，但必须重算并完成全部现有验证；不因版本相同而减免 |
| 布局 planner / 配置 / 校验等消费 schema 不兼容 | 原字段仍可读的保留为 `guidance`；字段语义无法确认的标 `unknown` | 该阶段降级为 `guidance`，不进入确定性 verdict；完全不可读则不可用 |
| 记录主 schema 不兼容且无迁移规则 | 标 `stale`，保留只读浏览与文本检索 | 只可 `guidance`，不得进入确定性复用 |
| 宿主 EDA 版本变化 | 不迁移；在证据与记忆卡中显示当时宿主版本与警告 | 不单独否决定性资格，因为当前写入与回读必须重新验证；历史证据仍只属于旧宿主 |
| 无法判断兼容性 | 标 `stale`/`unknown` 并列入缺口 | 不进入确定性 verdict |

- 版本兼容判定基于记录声明的消费 schema/字段契约，而不是简单比较 `easyedaCli` 字符串；版本只影响
  新鲜度排序、警告和迁移选择。`reuse-plan` 输出 `versionPolicy`、`warnings` 与仍需要的检查，
  不因 `toolVersionDrift` 放宽任何权限或验证。
- 迁移实现为纯 Go 的只读派生函数（`migrate.go`），不写回记录目录；无法迁移的字段保留原样并列
  为缺测，不能以默认值补齐后算等价。

## 检索与排序

### 检索对象与处理

- `match` 按记录内的 `units` 生成候选；结果以 `(memoryId, unitId)` 标识。`search` 按记录/单元文本与
  标签返回信息性结果。没有结构化需求时不给执行 verdict。
- MVP 直接扫描记录并做确定性规范化全文匹配（ASCII 小写单词 + CJK 二元组），不维护持久索引、不依赖
  向量模型；记录数增长后可以把同一检索接口换成派生索引缓存。
- 硬过滤先于打分：单元种类、请求阶段存在且状态达标、确定性复用要求该阶段有合法消费者、显式硬
  约束、schema/版本兼容、未弃用；校验失败的记录永不进入结果。

### 排序（可校准初值）

```text
score = 0.30 * unitRequirementMatch   # 目标需求中可评估并通过的权重占比
      + 0.25 * unitTopologySim        # 模块角色图 token 的 Dice 相似度；无 IR 时用功能/接口 token
      + 0.15 * preconditionFit        # 前提中可判定为真的比例；未知记为未满足并列出
      + 0.15 * unitOutcomePrior       # (unitSuccess+1)/(unitSuccess+unitRecordDefect+2)，最近 180 天衰减
      + 0.10 * freshness              # schema/消费契约兼容、版本漂移与记录时间衰减
      + 0.05 * evidenceCompleteness   # 请求阶段中已验证覆盖与证据依据的比例
```

- `unitOutcomePrior` 按 `(recordId, unitId, recordVersion)` 聚合，不按整条记录：只有确认归因为
  `success` 与 `record-defect` 的历史进入该单元的成功/失败分子分母；`failed` 中归因为
  `target-mismatch`、`requirement-gap`、`tool-defect`、`environment`、`unknown` 的记录不计入该
  单元失败（单独统计/提示）。历史按时间加权，旧失败影响衰减；持续成功可恢复排序。整板某次失败不会
  自动拖累同一记录中无关的好单元。
- 候选另带 `warnings`：从该单元近期台账/失败记录派生（阶段、次数、归因类别、是否待确认），有界
  输出且不含私有目标信息；未确认或 `unknown` 的失败只提示不扣分。
- 弃用/被取代、主 schema 不兼容或消费契约不兼容、`record-defect` 高发、校验失败的记录降权或
  排除；权重是待校准初值，不声称最优。每个候选返回 `scoreBreakdown`、`matched`、`gaps`、
  `unknowns`、`adaptations`、`reuseLevels`、`evidenceBasis`、`warnings` 和阶段摘要，禁止只给总分。
- 无候选满足硬条件时返回 `no-match` 并给出最多三条最近候选的阻塞原因（缺阶段、缺字段/未知、
  硬约束不符、确定性消费者缺失等）。

记忆卡示例（`match --json` 单条）：

```json
{
  "memoryId": "dm_3f9c2a71b4e08d56",
  "unitId": "ldo-3v3",
  "unitKind": "module",
  "title": "3.3V LDO 外围与局部回流",
  "recordStatus": "live-verified",
  "evidenceBasis": "locally-replayable",
  "verdict": "compatible-with-adaptations",
  "score": 0.82,
  "scoreBreakdown": {"unitRequirementMatch": 0.9, "unitTopologySim": 0.78, "preconditionFit": 1.0,
                     "unitOutcomePrior": 0.67, "freshness": 0.8, "evidenceCompleteness": 1.0},
  "matched": ["3.3V rail", "output current ≤ 500mA", "SOT-223 LDO role"],
  "reuseLevels": {"selection": "guidance", "connectivity": "deterministic",
                  "layout-plan": "deterministic", "routing": "guidance"},
  "adaptations": ["目标板框不同：布局约束保留但需重算坐标"],
  "guidance": ["输入/输出电容贴对应引脚，GND 回流短直"],
  "warnings": [{"stage": "routing", "count": 1, "attribution": "unknown",
                "text": "上一次复用在后端布线阶段失败，归因待确认；仅提示不扣分"}],
  "gaps": ["目标 LDO 的具体型号封装待确认"],
  "unknowns": ["target.supply.3v3.currentMaxMa"],
  "stages": {"requirements": "source-only", "selection": "offline-verified",
             "connectivity": "live-verified", "layout-plan": "live-verified",
             "routing": "live-verified", "readback-diff": "live-verified"}
}
```

### 检索质量评测

- 维护一组**标注设计对**（合成夹具 + 真实脱敏需求）：`(目标需求/草稿 IR, 期望命中的 memoryId+unitId
  或 no-match)`，覆盖同族改名/改板框、跨族无关、缺字段未知、旧版本、负向失败记录。
- 记录 `precision@3`、负对照 `no-match` 率、`unknown` 比例、阻塞原因可理解性和每个候选的解释完整
  性；初值目标在首次真实库评测前约定。评测不达标先改硬过滤、槽位/需求 schema 或单元划分，不先
  引入向量重排。
- 可选的向量侧车（MVP 后）只接受离线生成、与记录 ID 绑定的文件，只改顺序、不改硬过滤/verdict，
  缺失或过期自动退回基线；不随记录发布。

## 复用计划与兼容性

`memory reuse-plan` 只读记录、单元、需求与可选目标 IR/绑定，输出计划文件；不写工程、不生成可执行
命令。`--unit` 可重复用于同一记录中相互独立的模块单元；每个单元分别绑定与检查，混合组合仍需目标
级 diff 与验证。

### verdict 判定顺序

1. 记录校验失败 → 错误退出（不是 verdict）。
2. 单元/所需确定性阶段不可用、状态低于要求、无消费者却声明确定性，或单元前提不适用于目标 →
   `incompatible`（原因如 `stage-unavailable`、`unsupported-reuse-level`）。
3. 槽位绑定：`components` 按显式 bindings、角色/类别与引脚角色匹配；`nets` 按角色/作用域与端口
   连接匹配。多个同等候选或必需槽位缺失 → `unknown`，列出候选或缺失字段；不能任选一个。
4. 逐条判定 `required:true` 的谓词：任一 `false` → `incompatible`；否则任一 `unknown` → `unknown`；
   全部 `true` 继续。非必需谓词只列差异，不阻断。
5. 器件变体替换必须通过引脚角色映射核对；缺引脚证据 → `unknown`，引脚角色冲突 → `incompatible`。
6. 提供目标草稿 IR 时，对确定性连接阶段做实例化并与 `sch design-diff` 同口径比较；槽位映射之外的
   差异 → `incompatible`（或归入显式声明且可重算的阶段，绝不悄悄忽略）。
7. 所有必需确定性条件为真且无需改变参数/绑定 → `compatible`；需要已声明 `adaptations` 或重算
   布局/布线 → `compatible-with-adaptations`。`guidance` 条目、未知项和 `unknown` 永远不构成
   确定性复用通过。

### 复用计划内容

```json
{
  "schemaVersion": 1,
  "memoryId": "dm_3f9c2a71b4e08d56",
  "memoryContentSha256": "…",
  "recordStatus": "live-verified",
  "evidenceBasis": "locally-replayable",
  "targetContextSha256": "…",
  "units": [
    {
      "unitId": "ldo-3v3",
      "scope": ["connectivity", "layout-plan"],
      "verdicts": {"connectivity": "compatible-with-adaptations",
                   "layout-plan": "compatible-with-adaptations"},
      "overall": "compatible-with-adaptations",
      "bindings": {"components": {"ldo": "u-ldo", "cin": "c-in", "cout": "c-out"},
                   "nets": {"pwr:3v3": "3V3", "pwr:gnd": "GND", "sig:vin": "VIN_5V"}},
      "reuseLevels": {"selection": "guidance", "connectivity": "deterministic",
                      "layout-plan": "deterministic", "routing": "guidance"},
      "adaptations": [
        {"id": "board-size", "kind": "parameter-change", "slot": "pcb.board.sizeMm",
         "from": [40, 30], "to": [35, 25], "recompute": ["layout-plan", "routing", "readback-diff"]}
      ],
      "stageInputs": {
        "connectivity": {"mode": "instantiate-then-diff", "connectivitySha256": "…", "unitRef": "ldo-3v3"},
        "layout-plan": {"mode": "constraints-only", "constraintIds": ["con-ldo-adjacent"],
                        "parametersSha256": "…"},
        "routing": {"mode": "guidance-only", "note": "规则需先读取当前板真实配置"},
        "readback-diff": {"mode": "not-reused"}
      },
      "guidance": [
        {"kind": "selection", "text": "优先选 SOT-223 封装、输出电流余量 ≥ 2 倍", "ref": "selection.ldo"},
        {"kind": "routing", "text": "输入/输出电容贴对应引脚，GND 回流短直", "ref": "routing.strategy"}
      ],
      "requiredChecks": ["sch design-diff", "layout two-round self-check", "pcb save/reload/readback",
                         "pcb DRC", "pcb check", "connectivity readback"],
      "ignoredInstancePaths": ["layout-plan.pcb.instance", "routing.result.copper"],
      "verdictReasons": ["3.3V rail and ≤500mA preconditions true", "board outline must be re-solved"]
    }
  ]
}
```

- `stageInputs` 只引用已规范化的确定性单元字段，下游工具消费前仍须经过各自现有输入校验；没有确定性
  消费者的内容只进 `guidance`，不改变 verdict。`readback-diff` 只做记录质量证据，`not-reused`。
- `requiredChecks` 只是提醒清单，不是门禁或签字；执行许可仍由现有写入授权、fresh 快照和真实回读
  决定。计划 JSON 不得包含旧实例坐标或旧铜几何。

## 复用结果台账与使用观测

`memory outcome record` 向 `ledger/outcomes.jsonl` 追加一行（每条有唯一 `id`）：

```json
{
  "schemaVersion": 1,
  "kind": "outcome",
  "id": "out_01j…",
  "recordedAt": "…",
  "recordId": "dm_3f9c2a71b4e08d56",
  "unitIds": ["ldo-3v3"],
  "recordManifestSha256": "…",
  "reusePlanSha256": "…",
  "targetContextSha256": "…",
  "result": "failed",
  "stage": "routing",
  "suggestedAttribution": "record-defect",
  "attribution": "record-defect",
  "attributionSource": "confirmed",
  "failureClass": "routing-failed",
  "note": "布线约束在目标封装上不可行，检查前置条件不完整",
  "evidenceRefs": ["sha256:…"],
  "cliVersion": "1.22.0"
}
```

- `result` 只取 `success|failed|aborted`；归因只取
  `record-defect|tool-defect|target-mismatch|requirement-gap|environment|unknown`。
  `suggestedAttribution` 由工具按失败阶段、证据和兼容性判定推导（例如：绑定前缺少必需事实 →
  `requirement-gap`；硬谓词为假 → `target-mismatch`；兼容检查通过但布局/布线/回读失败 →
  `record-defect` 候选；读写环境错误 → `environment`/`tool-defect`；依据不足 → `unknown`）。
  `--attribution` 是 Agent/人的确认或修正，写入 `attribution`，`attributionSource` 取
  `auto-confirmed|confirmed|overridden|unknown`。`failed` 时若省略 `--attribution`，沿用
  `suggestedAttribution`；没有明确建议时保持 `unknown`，不进入记录失败统计。`success`/`aborted`
  可省略确认归因。`failureClass` 封闭枚举：`compatibility|binding|pin-mismatch|layout-conflict|
  routing-failed|readback-mismatch|tool-defect|requirement-gap|other`。
- **单元级统计**：`unitOutcomePrior` 只用 `unitIds` 中每个单元、对应记录版本、最新有效归因的
  `success` 与 `record-defect` 计数；其他归因分别计入单独诊断统计。整条记录或其它单元的失败不会
  计入该单元分母。失败影响按 180 天衰减；记录修复后产生新版本，新版本不继承旧版本 `record-defect`。
  `unknown`/未确认失败进入记忆卡 `warnings` 但不扣分。
- **抽查更正**：人工/独立复核用 `memory outcome audit --outcome <id> --attribution <归因>` 追加一条
  `"kind":"correction"`、`"corrects":"out_…"` 的事件，不改写原行；统计以最新有效更正为准，并记录
  抽查样本与更正率。审计抽样不读取私有原文，只看既定台账与证据摘要。
- 台账不保存工程 UUID、绝对路径或私有原文；证据只存哈希。读取时忽略空行，遇到损坏行停止并报告
  行号，不静默丢弃已有行。`aborted` 不计入成功/失败；失败尝试可提炼为 `pitfalls`/新记录版本，独立
  失败轨迹记录留作 P2，不得冒充成功或 `live-verified`。

`ledger/usage.jsonl` 记录使用观测（只追加，不参与排序）：

```json
{"schemaVersion":1,"kind":"usage","id":"use_01j…","at":"…","event":"match","querySha256":"…",
 "candidates":["dm_3f9c2a71b4e08d56#ldo-3v3"],"noMatch":false,"cliVersion":"1.22.0"}
{"schemaVersion":1,"kind":"usage","id":"use_01j…","at":"…","event":"candidate-ignored",
 "memoryId":"dm_3f9c2a71b4e08d56","unitId":"ldo-3v3","note":"目标存在低噪声要求，未采用"}
```

- `match`/`show`/`reuse-plan`/`outcome record` 自动追加 `match`、`no-match`、`candidate-shown`、
  `candidate-adopted`、`outcome-recorded` 事件；`ignored`、`guidance-used`、`override` 用
  `memory usage record` 显式记录。事件不保存工程 UUID、路径或需求原文，只存查询/上下文哈希和
  `(memoryId, unitId)`。
- 实验读取这些事件统计检索调用率、候选采纳/忽略、`guidance` 使用和人工覆盖；使用台账损坏时只影响
  统计，不影响排序与记录校验。

## P2：延后项

以下项目不进入 MVP，避免在价值未验证前扩大实现面：

- 持久索引缓存、向量侧车（仅在记录规模和标注评测证明有收益后）；脱敏 `export/import`、外部可信
  库扩展、`deprecate` 生命周期与证据库 `purge`/GC/配额。MVP 只需本地证据目录权限仅本机用户可读
  并支持人工清理；清理不得改写已封存记录或已发布精选库。
- 独立失败轨迹记录；MVP 仅以 `outcomes.jsonl` 的失败/归因、记忆卡 `warnings` 与提炼后的
  `pitfalls` 表达负向经验。
- `blockRef` 的确定性消费：角色/端口到块角色/引脚的映射契约完成前只作引用/`guidance`。
- 记忆卡显式字节预算与裁剪参数：MVP 默认固定 top-k（默认 3）与紧凑字段，不提供自定义预算；P2
  再支持 `--max-bytes` 等确定性裁剪（保留 warnings/unknowns 优先）。
- 通用命令输出解析层：MVP `capture add` 只解析 `save/reload/readback/diff/DRC/对账` 等关键证据
  字段并复用现有 typed 规范化；其它输出只保留原件与哈希并标摘要缺测，不为每种输出维护解析器。

## 价值验证实验设计

在扩展精选库、索引或更多阶段前，按[主设计](design-memory-design.md#价值验证与实验门槛)的对照实验
验证净收益；详细执行约定：

- **公平基线与任务**：两个高频设计族各选/新造若干目标需求（改变板框、位号/网名、部分器件封装或
  规则）。**基线是现有标准工作流**：使用 `blocks`、`examples`、`standard-parts` 与当前规划/布线/
  校验工具；实验组是同一标准工作流 + 设计记忆。不得用禁用现有资产的“手工从零”作为基线。
  同一需求、同一 CLI/连接器/宿主版本、同一授权范围，执行顺序伪随机并记录版本/环境；独立验收者
  只看原需求和实际保存/重载/回读与 DRC 结果，不看分组。
- **对抗性负例集**：每题同时准备必须得到 `incompatible` 或 `unknown` 的近似需求/草稿 IR 变体：
  电源电压或电流超范围、层数不符、固定板框冲突、封装/引脚不兼容、缺少必需事实等；单独统计错误
  `compatible` 率、未知率、`no-match` 合理率和阻塞原因。负例失败不得用放宽确定性条件来“修复”。
- **使用观测**：从 `ledger/usage.jsonl` 统计 `match` 调用、`no-match`、候选采纳/忽略、
  `guidance-used`、人工覆盖；与 `outcomes.jsonl` 按 `(memoryId, unitId)` 关联。用于区分“记忆没用”
  和“Agent 没检索/忽略候选”，并检查 `guidance` 是否真正被参考（仅作自报观测，不进入评分）。
- **成本采集**：每场用 `audit cost --record` 或等价台账记录墙钟、daemon 时间、CLI 调用、失败次数和
  自报 token；额外记录采集耗时、命中单元、复用计划 verdict、适配项数、`guidance` 使用与否、未知项
  和人工介入。未记录项不估算冒充实测。原有 `audit cost --record` 台账之外，实验助手仅读上述本地
  台账与成本记录生成汇总表，不引入新的执行通道。
- **判定**：按预先约定的门槛判定（初始建议：命中任务中位耗时/调用/token 下降 ≥ 25%，首次完整
  验收通过率不低于基线，因记忆导致的错误设计/漏检回读不一致为 0，错误 `compatible` 为 0，
  采集成本计入总成本）。建议值不是既定真理；实验前固定指标、样本和停止规则并写入本地计划，结果
  连原始数据留在忽略产物中，结论才进文档。小样本结论只适用于所测设计族，不外推为通用收益。
- **归因复核**：抽查一部分 `outcomes.jsonl` 的确认归因，重点检查被标成 `tool-defect`/`unknown`
  的失败是否其实属于 `record-defect`；用 `memory outcome audit` 追加更正并记录更正率。
- **晋级与停止**：本地记录至少两次不同目标板独立成功（或独立复核确认同等证据）+ 审阅才进入内置
  精选库；未达门槛先收窄场景、改单元/字段/兼容性规则或停止，不用“以后会命中的正例”替代对照。

## CLI 接口

MVP 全部为离线 Cobra 子命令，挂在新的顶级 `memory` 下；不注册 typed action，不触碰 daemon/连接器。
支持 `--json` 的输出保持稳定字段与 UTF-8；错误加 `--json` 也输出 `{ok:false,code,error}`。
**当前实现状态**：`schema`、`validate`、`search`、`match`、`show`、`reuse-plan` 已作为第 2 步离线 PoC
实现（`internal/app/cmd_memory*.go`，另有 `--facts`、`--trusted-library`、`reuse-plan --stage`、
`match --exit-code`、`show --unit` 等参数，见上文“第 2 步离线 PoC 实现”）；本表其余命令仍为 planned。

| 命令（MVP） | 主要输入 | 输出 / 副作用 |
|---|---|---|
| `easyeda memory schema [section]` | `target-facts`、`predicates` 或各阶段/辅助段名（可省略为总览） | 输出该段 JSON Schema、字段说明与空模板；`target-facts`/`predicates` 与 `internal/designmemory` 的 P0 词表和封闭语法一致；只读 |
| `easyeda memory capture init --out <capture-dir> [--title <标题>]` | 输出目录 | 生成捕获目录、`capture.json` 与 `notes/` 模板；拒绝非空已有目录 |
| `easyeda memory capture add --capture <capture-dir> --kind <kind> --file <输出路径> [--role-map <文件>] [--tool-version k=v...]` | 捕获目录、既有命令输出 | 复制原件到 `raw/`、更新 `machine/` 摘要与证据条目；不访问 EDA |
| `easyeda memory seal --from <capture-dir> [--out <record-dir>] [--allow-partial]` | 捕获目录 | 校验/规范化/状态计算，原件进本地证据库，写不可变记录（不含 blob）；默认放本地库 `records/<id>` |
| `easyeda memory validate <record-dir\|id> [--json]` | 记录目录或 ID | 只读校验；返回内容 ID、派生状态、`evidenceBasis` 与问题/缺口列表 |
| `easyeda memory search [--text <词>] [--tag <标签>...] [--stage <阶段>] [--status <状态>] [--library <dir>...] [--json]` | 文本/过滤 | 记录/单元信息性匹配；不判定执行兼容性 |
| `easyeda memory match --requirements <req.json> [--connectivity <ir.json>] [--unit-kind module\|decision\|board] [--top 3] [--stage <阶段>] [--library <dir>...] [--require-replayable] [--exit-code] [--json]` | 结构化需求、可选 IR | 单元级记忆卡与可解释排序；只读 |
| `easyeda memory show <id> [--unit <unit-id>] [--section <名称>] [--json]` | ID、可选单元/段落 | 输出整条或指定段落；默认省略实例几何 |
| `easyeda memory reuse-plan --memory <id> [--unit <unit-id>]... --requirements <req.json> [--connectivity <ir.json>] [--bindings <bindings.json>] --out <reuse.json>` | 记录、单元、目标输入、可选绑定 | 写复用计划文件；只读记录，不写工程 |
| `easyeda memory outcome record --reuse <reuse.json> --result success\|failed\|aborted --stage <阶段> [--attribution <归因>] [--failure-class <类>] [--note <说明>] [--evidence <文件>...]` | 复用计划、结果 | 追加结果行；工具生成 `suggestedAttribution`，`--attribution` 给出确认/修正；`evidence` 按内容哈希引用 |
| `easyeda memory outcome audit --outcome <outcome-id> --attribution <归因> [--note <说明>]` | 既有结果 ID、复核归因 | 追加 `correction` 行，不改写原行；用于抽查更正统计 |
| `easyeda memory usage record --event ignored\|guidance-used --memory <id> --unit <unit-id> [--reuse <reuse.json>] [--note <说明>]` | 单元 ID、事件 | 追加本地使用观测事件；不参与排序、不保存工程身份 |

P2（价值验证通过且出现共享/规模需求再做）：`easyeda memory index`（持久索引缓存，同一检索接口）、
`easyeda memory export <id> --out <新目录>`（脱敏、只含规范化记录与摘要，不含原始证据）、
`easyeda memory import <bundle-dir>`（校验后安装，外部记录默认非 attested）、
`easyeda memory deprecate <id> --reason <说明> [--superseded-by <id>]`（追加生命周期事件）、
`easyeda memory purge ...`（本地证据库清理/配额与墓碑删除）。记忆卡显式字节预算、通用输出解析层、
`blockRef` 确定性消费与独立失败轨迹记录同样属 P2，见上文“P2：延后项”。

`--stage`：`requirements|selection|connectivity|layout-plan|routing|readback-diff`。`--status`：
`live-verified|partial-live-verified|offline-verified|incomplete`。`--section`：
`manifest|requirements|selection|connectivity|layout-plan|routing|readback-diff|units|decisions|pitfalls|reuse|evidence|attestation`。

退出码：

- `0`：操作完成（`search`/`match` 无候选默认仍为 0，JSON 有 `no-match` 或空列表）。
- `2`：启用 `--exit-code` 时，`match` 没有 verdict 为 `compatible` 或 `compatible-with-adaptations`
  的单元候选。`search` 不使用 2。
- `3`：记录/包无效：schema、哈希、证据依据、路径安全、内容 ID 或格式错误；写记录被拒也不产生
  半成品。
- `1`：用法、IO 或内部错误。

## Go 包与依赖边界

```text
internal/designmemory/          # 纯 Go，无 Cobra/daemon/EDA/网络
  types.go                      # 记录、阶段、单元、证据、复用计划结构与封闭枚举
  canonical.go                  # canonical JSON、整数基本单位、哈希、内容 ID
  capture.go / evidence.go      # capture 目录、机器摘要合并、证据库、状态推导
  seal.go / validate.go         # 封存、校验、evidenceBasis、旧 schema 迁移
  units.go / compat.go          # 单元引用闭合、复用级别、槽位绑定、谓词求值、verdict
  search.go                     # 单元级扫描检索、排序、记忆卡、标注评测辅助
  migrate.go                    # 旧 schema 只读派生视图与版本漂移判定
  store.go / ledger.go          # 本地目录、原子写、结果/使用台账、建议与确认归因、抽查更正、生命周期
  data/                         # go:embed 精选记录（实现时再加）
  testdata/                     # 合成夹具与标注设计对
internal/app/cmd_memory*.go     # 仅 Cobra 参数解析、JSON/文本展示与既有解析器适配
```

- 机器摘要解析可复用 `internal/connectivity` 的规范类型/比较口径和既有 CLI 输出解析函数；纯逻辑
  放 `internal/designmemory`，需要读取 app 现有输出时在 `internal/app` 适配后传入摘要；核心包不
  import `internal/app`。
- 不新增第三方依赖，不引入向量数据库、数据库引擎、脚本求值器或持久索引服务；`go:embed` 方式与
  `internal/blocks` 相同。daemon、连接器、`protocol` 动作表均无改动。
- 本地写入：封存用“临时目录 + 原子改名”；证据库同哈希内容复用；台账单次追加并在读取时处理截断/
  损坏；并发封存同 ID 以内容哈希一致为准，冲突拒绝。

## 测试与验收

离线自动测试（夹具在 `internal/designmemory/testdata/` 与 `internal/app/testdata/design-memory/`）：

- **确定性与规范化**：相同语义换键顺序、换行、路径分隔符，ID 不变；整数基本单位换算精确、无浮点、
  无 `-0`；集合排序与序列保序正确；不同内容不同 ID。
- **单元与复用级别**：模块/决策/整板单元引用闭合；`blockRef` 指向块时不复制拓扑且 MVP 只作引用/
  `guidance`（不参与确定性 verdict）；`reuseLevels` 与消费者表一致，声明无消费者的
  `deterministic` 被拒绝；`match` 返回 `(memoryId, unitId)`，`reuse-plan --unit` 多单元绑定与
  单单元计划稳定。
- **采集与封存**：`capture init/add` 从样例工具输出生成证据、版本与摘要；`save` 非布尔/缺失/`false`
  不升级；角色缺失的 connectivity 保留原件并标缺测；Agent 只写 `notes/` 后封存成功；缺理由时留下
  `unrecorded` 缺口，不自动补写；`--allow-partial` 不伪造状态。
- **证据与状态**：`locally-replayable`（本地证据库原件存在且哈希一致）与 `attested`（带有效审阅、
  本机无原件）区分；记录目录无原始 blob；篡改一字节、删原件、伪造 `live-verified`、
  缺 save/reload/readback/diff、原件缺失且无有效审阅均被拒或降级；`validate` 只证明结构与证据
  状态，不宣称当前板正确。
- **安全与隐私**：规范化文档中的工程/文档/窗口 UUID、绝对路径、凭据模式被拒（库/器件/符号/封装
  UUID 作为设计身份保留）；捕获/导入的路径穿越、符号链接、超大文件、非 JSON、未知 schema/枚举、
  脚本式适配器被拒；导入记录不执行任何命令或网络访问；`export`（MVP 后）脱敏扫描、不含原始证据
  （对应测试先列入设计，实现导出时启用）。
- **兼容性与计划**：`compatible`、`compatible-with-adaptations`、`incompatible`、`unknown` 真值表；
  缺字段/缺引脚证据不通过；网络改名/位号改号仍按槽位匹配；固定板框改尺寸触发重算适配；`guidance`
  不进入 verdict；计划 JSON 不出现旧坐标/旧铜几何；布局约束不在现有 planner schema 内时降级拒绝。
- **检索与评测**：固定夹具 + 标注设计对的排序快照；正对照相近需求命中预期单元，负对照无关任务
  `no-match`；改名/改板框仍命中；旧版本标 `stale` 仍可作 `guidance`；索引非必需（直接扫描）。
- **版本漂移**：版本漂移策略表逐行用例——语义等价迁移保持 ID/`reviewedSha256` 与确定性资格；
  消费 schema 未变时 `toolVersionDrift` 仍可确定性但要求全部检查；消费 schema 不兼容/主 schema
  无迁移时降级 `guidance`/`stale`；宿主版本变化只警告不单独否决；迁移视图不写回旧记录。
- **归因与台账**：工具生成 `suggestedAttribution`，确认/修正写入 `attribution` 与来源；只有单元级
  确认 `record-defect` 降低该单元 `unitOutcomePrior`，同一记录其他单元或整板失败不影响好单元；
  `target-mismatch`/`requirement-gap`/`tool-defect`/`environment`/`unknown` 不计入单元失败；未确认
  失败只出现在记忆卡 `warnings`；`outcome audit` 追加更正行且统计以最新为准；失败按时间衰减、
  新版本重置；`success`/`failed`/`aborted` 统计正确；损坏行有界报告；`deprecate/supersede`（P2）
  不改旧文件哈希。
- **使用观测与实验支撑**：`match`/`no-match`/采纳自动事件与 `usage record` 的忽略/`guidance-used`
  事件正确追加，不含私有身份；统计能区分未检索与已检索未采纳；对抗性负例夹具期望
  `incompatible`/`unknown`；成本/结果/使用记录字段可汇总为实验表，自报 token 缺测有明确空值、
  不估算。

现场与价值验收（未完成前保持 `planned`，离线通过不签现场或价值通过）：

> 2026-12-26 D 盘验证环境实测（真实主机 project2 示例副本）：`pcb save`（`saved:true`）→
> `doc reload`（`passed`）→ 前后 `pcb dump --include-copper` 语义哈希一致；`sch connectivity`
> 33 器件/16 网络/79 连接经 `--role-map` 归一化；`pcb drc` 既有 1 条 Netlist Error 如实记录为失败；
> `capture add` 8 个真实输出 → `seal` 得 `dm_729f3e81845b42ee`（`partial-live-verified`,
> `locally-replayable`；selection/layout/routing 未重做故未全 live）→ `validate/search/match/
> reuse-plan/show/outcome/audit/usage` 闭环通过。详见[现场 Pilot 运行手册](design-memory-pilot.md#d-盘验证环境实测2026-12-26partial-live-verified)。
> 该记录是验证夹具，**不进精选库**；ESP32-S3 完整设计对照实验仍待执行。

1. 按 ESP32-S3 最小点灯板原始需求完成一轮现场端到端，用 `capture init/add` + `notes/` + `seal`
   封存为第一条 `locally-replayable` 的 `live-verified` 记录并审阅脱敏；现有局部样例不追认为完整
   记录。
2. 在同类新任务上改变板框尺寸、位号/网络名和一个引脚兼容的封装，先 `memory match` 确认按模块单元
   命中并给出缺口，再 `reuse-plan --unit` 适配，走现有流程重新布局、布线、写入、保存、重载与独立
   回读；`guidance` 只作提示、不得替代任何检查。
3. 按“价值验证实验设计”完成至少一组“标准工作流 vs 标准工作流 + 设计记忆”对照（含对抗性负例与
   使用观测）并达到约定门槛；记录成功与至少一次真实失败（含建议/确认归因与抽查更正），核对单元级
   排序与解释；只有达到门槛并积累两次不同目标板独立成功后才考虑内置精选库与 P2 命令。

完成标准：MVP 离线全链路可用并通过上述自动测试；至少一条可本地复核的完整记录；实验达到约定净收益
且首次验收通过率不降；Skill 在验证有效后才加入“生成前先检索单元、按复用级别适配”的步骤且不新增
执行门禁。未达到时继续标 `planned`。
