# CLI Design — Cobra Subcommand Constraint

## 核心规则

所有明确的功能模块**必须以 Cobra 子命令方式暴露**，禁止把功能藏进全局 flag 或隐式行为里。

## 子命令层级

```
easyeda <domain> <action> [flags]
```

| 顶级子命令 | 职责 |
|---|---|
| `easyeda sch` | 原理图操作（connectivity / plan / apply / place / wire / drc / save / export …） |
| `easyeda pcb` | PCB 操作（layout / line / via / import / align …） |
| `easyeda pcb layout eval` | 离线求解案例统一评价：同一输入/预算下输出 solve 状态、独立 `pcbsolve.Check` 结果、不调用生产 `Solve` 的 witness 判定、质量向量和代价；不连接 EDA，不替代现场验收 |
| `easyeda pcb config` | 当前 PCB 配置：get / clearance / track / via / bind；局部参数修改、单位换算、dry-run 和真实回读 |
| `easyeda selection` | 只读读取用户在当前原理图/PCB 画布上的选区（`selection.get`）；选区只用于定位，写入命令仍须显式传 id |
| `easyeda bom` | BOM 导出与补全 |
| `easyeda lib` | 器件库搜索、符号/封装/Device 资产创建与选型；`cbb search/get` 只读检索原生复用块身份与变体，`cbb export-source` 导出原生归档 |
| `easyeda daemon` | 守护进程管理（start / stop / restart / health；restart 与 start 同为前台阻塞） |
| `easyeda daemon serve-isolated --port <端口> --state-dir <新绝对目录>` | 临时验收服务；不替换既有实例，不写共享 PID/审计，不自动保存或同步 Skill；端口占用直接失败 |
| `easyeda daemon serve-owned --port <端口> --owner-id <UUID>` | 应用直接子进程；固定 loopback 端口、stdin EOF/error 优雅退出，健康回包含归属与随机实例 ID；不复用/替换占用端口、不写共享 PID、不同步 Skill |
| `easyeda project delete --project-uuid <UUID> --expected-name <名称>` | 先 `--dry-run` 预检（输出 `hostVersion`/`hostStatus` 及已知 no-op 版本的 `HOST_DELETE_PROJECT_NOOP`），实际删除加 `--expected-team <预检团队> --yes`；拒绝参考工程，未知结果或 `officialReturn=false` 时报错并提示在工程列表手动删除，不重试 |
| `easyeda web` | Web 编辑器页面生命周期；`reload` 与 `doc reload` 区分，保存后等待新连接和同一文档可读 |
| `easyeda audit` | 操作日志查看 |
| `easyeda debug connector-logs --limit 30` | 只读回读当前窗口连接器自己的心跳/重连日志，不运行脚本或清空宿主日志 |
| `easyeda sch compose schema` | 离线输出由真实 Go 输入类型生成的组合/连接增量 JSON Schema 及语义边界，不含器件或坐标答案 |
| `easyeda update` | 自更新（别名 `upgrade`）：CLI 二进制 + skill 目录 → latest；连接器只报不改 |
| `easyeda skill` | Skill 管理（status / sync）与离线阶段正文读取（read）；`update` 已含同步能力 |
| `easyeda skill read --stage <阶段>` | 从同一个实际 Skill 根目录读取入口和该阶段必需章节全文，返回 CLI/Skill 版本、路径和逐章/整体 SHA256；章节缺失、越根或不可读即失败，无 EDA 调用；`--index` 只返回入口全文与各章标题目录，`--section <章>#<序号或标题>` 按需返回小节（二级标题含其三级子节） |
| `easyeda debug` | 逃生舱（exec-js 等开发/调试命令） |

## daemon 生命周期身份核对

`daemon stop` 可附加 `--expected-pid`、`--expected-version`、`--expected-instance-id`；
版本和实例字段要求正数预期 PID，同次 live health 核对不符即拒绝停止。
这是旧式 OS 信号停止前的额外检查，不能保证 legacy daemon 在检查与信号间的原子身份绑定。
托管宿主正常退出应关闭已持有的直接子进程 stdin；外部实例仍保留显式升级与保存确认。

## 设计图交付接口

- `pcb export-gerber --window <id> --out <新文件.zip> [--unit mm|inch] [--digital-format 4:5] [--color-silkscreen]`：官方 beta Gerber ZIP 原字节导出，默认 mm、4:5（inch 默认 3:6），返回各文件名称、大小、哈希和可识别类型。
- `pcb export-placement --window <id> --out <新文件.csv|xlsx> [--format csv|xlsx] [--unit mm|mil]`：官方 beta 坐标文件原字节导出，默认 csv/mm，读取位号、中心 X/Y、层和旋转。
  两者前后采集完整 PCB 回读，要求身份及 semantic SHA 相同；校验文件 SHA/大小和内容后才落盘，已有文件拒绝覆盖，不隐式保存或重载。结果不是制造放行声明。
- `pcb export-3d --format obj|step --window <id> --out <新目录>`：官方整板模型，
  前后完整 `pcb dump --include-copper` 等价回读核对身份与版本，保留模型原文件、回读与
  manifest。显式窗口必需；只读，不隐式保存重载，默认不生成缺模型占位。模型绑定不证明导出覆盖。
- `pcb 3d models|transform|bind|export-shell`：器件 3D 模型清单、摆放修正、实例换绑与外壳导出，
  分阶段实施，见 [PCB 3D 建模设计](pcb-3d-design.md)。

- `pcb layout render --actual --board <dump.json> --side top|bottom|both --out <图.svg>`：实际回读辅助图；与候选输入互斥，不执行 EDA 动作。
- `project drawings --from <drawings.json> --out <新目录>`：纯离线组合一页原理图与一块 PCB 的图册，核对文件/回读绑定并保留状态声明。`status.pcbReview` 分开声明网名密度、文字碰撞与铜几何（`pending|pass|fail`，缺省 pending）；声明设计已验收须三项明确 pass，打包不自动检查重叠。
- `doc reload --json`、`pcb dump`、`pcb stage-snapshot` 保留各自职责；重载凭据、采集完整性和设计验收不是同一返回状态。

输入、图源与朝向见[清晰设计图交付](../.agents/skills/easyeda-agent/references/design-drawings.md)。

## 设计记忆接口（部分实现：离线 PoC）

离线顶层 `easyeda memory` 负责成功设计轨迹的采集、封存、校验、单元级检索与复用计划，不注册
typed action、不调用 daemon/连接器、不写工程；`reuse-plan` 只产出计划数据，写入仍走现有授权与
typed 流程。**已实现离线子集**：`schema`、`validate`、`search`、`match`、`show`、
`reuse-plan`（另有 `--facts`、`--trusted-library`、`reuse-plan --stage`、`match --exit-code` 等
PoC 参数），`capture init/add`（摘要与 `--role-map`）、`seal`、`outcome record/audit`、`usage record`
离线平台闭环，以及 match/reuse-plan/show/outcome 自动使用事件；公开 Skill 已接入离线参考，内置
精选库当前为空。D 盘真实主机 project2 示例副本的数据链路已验证（`partial-live-verified`,
`locally-replayable` 记录 `dm_729f3e81845b42ee`，不进精选库）；ESP32-S3 设计对照实验与 P2 命令
仍为 planned。目标命令范围：

```text
easyeda memory schema [target-facts|predicates|requirements|selection|connectivity|layout-plan|routing|readback-diff|units|reuse|decisions|pitfalls]
easyeda memory capture init --out <capture-dir> [--title <标题>]
easyeda memory capture add --capture <capture-dir> --kind <类型> --file <输出路径> [--role-map <文件>] [--tool-version k=v...]
easyeda memory seal --from <capture-dir> [--out <record-dir>] [--allow-partial]
easyeda memory validate <record-dir|id> [--json]
easyeda memory search (--text <词> | --tag <标签>...) [--stage <阶段>] [--status <状态>] [--library <dir>...] [--json]
easyeda memory match --requirements <req.json> [--connectivity <ir.json>] [--unit-kind module|decision|board] [--top 3] [--require-replayable] [--exit-code] [--json]
easyeda memory show <id> [--unit <unit-id>] [--section <名称>] [--json]
easyeda memory reuse-plan --memory <id> [--unit <unit-id>]... --requirements <req.json> [--connectivity <ir.json>] [--bindings <bindings.json>] --out <reuse.json>
easyeda memory outcome record --reuse <reuse.json> --result success|failed|aborted --stage <阶段> [--attribution <归因>] [--failure-class <类>] [--note <说明>] [--evidence <文件>...]
easyeda memory outcome audit --outcome <outcome-id> --attribution <归因> [--note <说明>]
easyeda memory usage record --event ignored|guidance-used --memory <id> --unit <unit-id> [--reuse <reuse.json>] [--note <说明>]
```

P2 后再评估 `index`、`export/import`（脱敏便携记录）、`deprecate`、`purge`，以及记忆卡字节预算、
通用输出解析层、`blockRef` 确定性消费和独立失败轨迹记录。P0 核心接口（受控 `target facts`、类型化
谓词、按阶段 verdict、`attested` 信任边界、规范化内容 ID）已由 `internal/designmemory` 的 Go 类型与
单测定稿（v0.1 冻结）；`easyeda memory` 命令本身尚未实现，不列入可用命令。记录/复用单元模型、阶段
状态、`locally-replayable`/`attested` 证据依据、复用级别、版本漂移、建议/确认归因、使用台账、
兼容性 verdict、退出码与验收见[设计记忆设计](design-memory-design.md)和
[详细稿](design-memory-design-detail.md)。

## 验收分层：基础动作先行

`sch`、`pcb` 等 Cobra 域同时包含基础动作和高级业务能力，不能按顶级命令名判断测试层级。

| 层级 | 验证的问题 | 例子 |
|---|---|---|
| 基础 CLI | 命令解析、版本/连接、工程和页面路由、单个 typed 对象的增删改查、导出、保存重载及错误页拒绝是否可靠 | `project/doc`、`lib search`、`sch place/list/modify/wire/save`、`pcb list/track/via/save` |
| 高级 CLI | 从需求和参数推导方案、跨对象规划/求解/Apply、设计正确性与整板质量是否达标 | `sch layout-plan/compose/apply/gate`、`pcb layout solve/route`、DRC、完整 S0–S6/P0–P10 |

同一基础命令可以在高级流程中复用，但基础验收只核对该动作的输入、回包、对象差分与持久化，
不以求解结果、DRC 警告或整板完成度判其成败。必须先让[基础 CLI 真实链路测试](cli-live-test.md)
全部通过，才进入[高级 CLI 业务验收](cli-advanced-test.md)；高级测试结果不能补签基础门禁。
用户明确接受的限定范围可以另行决定本次准入，记录方式见[基础验收放行条件](cli-live-test.md#放行条件)；
未解决问题继续如实列出，不能把“允许继续”写成对应基础动作已经通过。

## 线条形泪滴维护接口

线条形泪滴维护使用独立的离线子命令：`pcb teardrop-delete-plan --board <新回读> --from <旧计划> --out <删除计划>`、
`pcb teardrop-modify-plan --board <新回读> --from <旧计划> --length-scale <比例> --base-scale <比例> --out <新计划>`。
修改比例相对于当前焊盘/主走线推导的默认几何，保持线宽；只重建旧计划中指定的入口。
两者复用 typed 删除/创建剧本，计划匹配不完整、锁定或存在歧义时拒绝输出执行剧本；旧 `teardrop-plan --remove-from` 保留兼容。

## 设计约束

1. **接口优先**：新增功能先设计子命令签名（命令名 + flags + `--help` 示例），再写实现逻辑。
2. **`--help` 自描述**：`--help` 输出必须包含参数说明和调用示例，AI 读 `--help` 即可调用，无需看源码。
3. **Skill 同步**：子命令签名稳定后，对应 Skill 里的工具描述和示例必须同步更新。
4. **禁止隐式行为**：每一个明确的操作都是一条显式子命令；不允许通过全局 flag 或位置参数区分语义。

## 开发闭环

新功能按以下三步推进，不要求一次到位：

```
① debug.exec_js        →   ② typed action         →   ③ Cobra 子命令
  (探索/验证 API 行为)        (固化到 protocol/)          (--help 自描述)
```

- **① → ②**：确认 API 行为正确后，在 `internal/protocol/actions.go` 注册 typed action。
- **② → ③**：功能稳定后，包装成对应的 Cobra 子命令；Skill 描述同步更新。
- 允许功能停留在 ② 阶段通过 `easyeda call <action>` 裸调，但 ③ 是最终形态。

## 1.4 当前接口

原理图以 `sch connectivity/design-diff/designators/lib-layout/compose/frame/apply` 组织数据、规划与执行，
PCB 保持在 `pcb` 域。CLI → daemon → connector 是唯一运行链路，不设 Broker 层。
`easyeda actions` 与各子命令 `--help` 提供当前完整清单，不在文档重复登记数量。

数据转换和受保护队列的边界见
[原理图数据与 SCH Apply](../.agents/skills/easyeda-agent/references/schematic-data.md)。
新版本的 Skill、命令示例与实际参数必须一起核对；发布准备见
[1.4 发布准备](releases/release-1.4.md)。

## 受控 CBB 样件入口

`lib cbb create/delete/open/symbol-open/symbol-build/symbol-rectangle-delete` 管理本轮个人库 `EA_AGENT__` 样件；`open` 要求
保存全部文档、显式 `--from-project` 与 `--allow-project-switch`，核对工程切换。
`sch cbb-place` 必须指定库、CBB、精确块符号、项目、页面和坐标，单次官方创建后核对
`block_symbol` 身份、几何与旧器件几何保全。所有 partial/缺失 verified/传输失败均非零退出，
原始返回与已知 ID 保留，不自动重试或清理未知写入。现场状态与完整网络验收另行记录。

当前 Web 宿主的专用 `createCbbSymbol` 可能只导入资产而未放置实例。已经导入的模块用
`sch cbb-project-place --project-uuid ... --page ... --schematic ... --expected-name EA_AGENT__...
--x ... --y ... --dry-run` 核对当前工程目录与原理图关联；执行必须明确传回读的本地 `--symbol`。
默认通过官方通用 SYMBOL 入口创建 type 17 资产，并要求新回读为 `block_symbol` 与精确本地绑定。
原库投影 UUID 不等于本地 UUID；专用接口仅在显式 `--via-symbol-api=false` 时用于诊断。

## 动作权限契约

`easyeda actions` 保持 JSON 数组输出，每条注册增加 `access`（`schemaVersion:1`）；原有字段保持兼容。

| 字段 | 值与用途 |
|---|---|
| `scope` | `document` / `project` / `library` / `workspace` / `editor` / `artifact` / `system`，声明受影响对象 |
| `effect` | `read` / `write` / `view` / `lifecycle` / `export` / `script`，不得从历史 `mutates` 猜测 |
| `confirmation` | `none` / `design` / `layout` / `dedicated`；layout 包含设计确认并要求当前布局确认 |
| `verification` | `none` / `save-reload` / `dedicated`；回读要求不等于已通过 |
| `batch` | `allowed` / `isolated`；身份变化、生命周期等动作需独立批次 |
| `adapter` | 可选特殊宿主适配器，目前仅 `board-copy`，未知值拒绝 |

普通工程/文档/库读取可以按明确的读取类别自动发现；普通文档写入接入具体目标确认、源版本检查、保存重载与新回读。库资产写入、跨工程与文档生命周期、导出及脚本不能混入文档写入流程。`board.copy` 保留已有专用守卫，通过 `board-copy` 适配器接入。

新增动作必须在 `internal/protocol/actions.go` 的同一条注册中声明 `Access`；目录覆盖测试会拒绝零值、未知类别及与 `mutates` 冲突的读写声明。消费者遇到未知版本、字段或矛盾声明应拒绝；旧 CLI 完全没有权限元数据时，可使用宿主冻结的旧白名单，但不得凭名称通配符开放新动作。权限声明改变后，已展示的确认必须作废并重新确认。

CLI 目录只描述本二进制能力，不证明运行 daemon/连接器同版本、不代表普通人工门禁已批准，也不替代现场动作与保存重载证据。
