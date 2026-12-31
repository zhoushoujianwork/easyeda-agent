# 核心概念与对象(拉通认知)

## 多网络协商布线

同一批网络共享栅格，求解器逐轮提高拥塞区域的代价，再尝试局部拆线重布。求解结果要同时核对新增连通、原连通网络损失、几何和铺铜回流。仅有局部几何检查通过，仍可能留下未连接网络。见[离线批量求解](../pkg/pcbrouting/negotiated/README.md)。

## 工程插件（设计中）

[工程插件](agent-plugin.md)把设计 Skill、参考库、按任务提供的工具定义和类型化 CLI 作为一套可校验的能力交给宿主。MCP 是接入方式之一。浏览器连接器仍负责访问编辑器，安装插件不会自动授予工程权限。

## 动作权限契约

**动作权限契约**是 `easyeda actions` 中每个动作的版本化 `access` 声明，独立描述作用范围、实际副作用、确认类别、回读要求和批次限制。它是宿主发现能力的依据，不是用户授权或设计验收结果。历史 `mutates:false` 不证明无界面副作用；文档打开、关闭、重载仍须生命周期流程。字段与兼容规则见 [命令设计](cli-design.md#动作权限契约)。

## 写命令检查点

**检查点**是一条写命令执行前某个原理图页的完整源码，由 CLI 在该进程第一次向该页发送写动作前自动记录。
一条命令对应一个步骤；回退到某个检查点即撤销该命令及其后的全部命令，回退本身先记录当前页，因此可撤销。
回退是否成功按图元身份、几何字段和属性值判定，不按源码逐字相等：宿主重建器件时会重排记录并重新展开库属性。
检查点不是保存或落盘证据，也不覆盖 PCB、图页的增删和超过 2 MiB 的页面；记录失败只警告，不阻止写入。
用法与现场边界见[文档源码探针](../.agents/skills/easyeda-agent/references/document-source.md#写命令检查点与步骤级回退)。

## 按需原理图几何读取

`sch geometry` / `schematic.geometry.read` 是当前页的 part 边界、世界坐标引脚与全部导线证据。
它服务于引脚出口、穿体与导线拓扑检查，不是完整器件快照：不含器件库身份、非 part 标记或编译后的引脚网络。
完整清单用于身份核对、重建和标记修复的场景指纹；普通几何守卫不再为这些无关信息加载库记录。
读取失败保留错误和写入阶段，不转成空清单、几何违规或自动重试写入。

## 工程删除与隔离验收服务

工程删除以精确 UUID、预期名称、团队和当前目录清单预检，不是关闭标签或清空板内对象。
`project delete --dry-run` 只读；实际删除须明确确认且拒绝删除承载调用的参考工程。
官方 SDK 的 `deleteProject` 标为 internal，运行时缺失或属于已记录的宿主 no-op 版本（`4.1.78`、`4.1.128`）时，
预检报告 `supported:false`、`hostStatus:unsupported`、`reason:HOST_DELETE_PROJECT_NOOP` 及工程列表手动删除提示；
其余未知宿主版本保留 `hostStatus:unknown`。实际删除仍只尝试一次，不因版本预检拒绝调用；
若宿主返回非 `true`（如 `officialReturn:false`）或目标仍在，回执报告 `hostStatus:unsupported`、`reason:HOST_DELETE_PROJECT_NOOP`
与工程列表手动删除提示，保留 `deleted:null`、`verified:false`、`partial:true`，不盲目重试，也不走 GUI 或脚本兜底。

`daemon serve-isolated` 是显式临时验收服务：独立端口、新建状态目录、自身 PID、审计与工件，
不探测/替换既有 daemon、不写共享 PID、不自动同步 Skill、不自动保存参考工程；端口占用直接失败。
仅经已授权连接器的隔离配置接入，完成后恢复配置；它不代表正式运行环境升级。

## 应用托管 daemon

应用托管 daemon 使用 `daemon serve-owned --port <端口> --owner-id <UUID>`。
拥有者持有直接子进程的 stdin 管道，正常退出或崩溃导致 EOF 时，服务按正常关闭流程退出。
`health.lifecycle` 的 `mode=stdin`、`ownerId` 与每次随机生成的 `instanceId` 用于关联具体实例，
不构成认证凭据；PID、端口或版本相同都不能单独证明归属。占用端口直接拒绝，不接管外部服务，
不写共享 PID 或同步 Skill。默认保留 3 秒防抖自动保存；退出不是保存成功或编辑器动作结束的证据。
旧实例的显式升级仍须先确认目标与保存状态，不能因新宿主启动就自动转为托管。

## 阶段 Skill 来源

阶段 Skill 来源是实际提供给调用方的 `SKILL.md` 和阶段章节正文、Skill/CLI 版本、
相对路径及 SHA256。`skill read --stage` 从同一个根目录读取，缺章即失败，不拼接其他
安装副本。PCB 分为 `pcb-init`、`pcb-layout`、`pcb-routing`，其余阶段为 `requirements`、
`schematic`、`check`、`enclosure`、`delivery`。正文已提供不等于模型已遵守；规则执行、
真实几何、连通和保存重载仍需独立证据，DRC/DFM 通过不代表全部设计规范已覆盖。

> 本文是 easyeda-agent 布局/布线域的**共享词汇表**——把散在代码注释、memory、
> 对话里的概念统一到项目层,让后续会话、贡献者、Skill 用**同一套心智模型**。
> 新概念先落这里,再在代码/Skill/memory 里引用。相关:[cli-design.md](./cli-design.md) ·
> [e2e-automation-acceptance.md](./e2e-automation-acceptance.md) ·
> `.agents/skills/easyeda-agent/references/design-flow.md`(流程脊柱)。

---

## Agent 协作入口与文档归属

**公开设计 Skill** 指 `.agents/skills/easyeda-agent/`，是可独立安装的 EDA 工作流与知识包。
**仓库协作 Skill** 指 `.agents/skills/easyeda-repo-*/`，通过安装链接定位源码 checkout，
用于跨项目查询和维护；它依赖仓库内容，不属于公开设计包，也不增加 EDA 执行通道。
**兼容入口** 只引用同一规范源：`CLAUDE.md → AGENTS.md`、`.claude → .agents`；
公开设计 Skill 与仓库协作 Skill 都是 `.agents/skills/` 下的真实目录；根目录不再保留第二个
Skill 目录。源码位置不改变发布包内的 `easyeda-agent/` 根目录或用户级安装位置。

**文档归属** 指每类信息有一个维护位置：协作规则、操作知识、架构理由、验证证据分别维护，
入口和索引只路由到该位置。历史报告说明特定版本发生过什么，不覆盖当前规范，也不证明新版
已验证。具体导航与归属表见 [文档索引](README.md)，设计理由见 [Agent 协作设计](agent-collaboration.md)。

## 设计记忆（design memory）

**设计记忆**是一条成功完整设计轨迹的不可变、内容寻址、可检索记录：需求、选型决策理由、
Connectivity IR、布局计划、布线结果与回读 diff，附跨阶段取舍、踩坑修法和复用适配契约。
**复用单元**（module / decision / board）是记录内的检索与适配切片；优先检索模块与决策单元，
整板记录作为溯源和跨模块集成约束。它是轨迹层，不替代 `standard-parts`、`blocks`、`examples`
或运行审计；模块单元引用已有块时不复制第二份拓扑。当前设计为 `planned`，见
[设计记忆设计](design-memory-design.md)。

**轨迹阶段状态**按阶段独立计算：`source-only` / `offline-verified` / `live-verified`，缺文件或
未完成记为 `missing` / `incomplete`。需求可追溯即为 `source-only`；记录级 `live-verified` 要求
需求可追溯、选型有证据且 `connectivity`、`layout-plan`、`routing`、`readback-diff` 四个执行阶段
均为 `live-verified`；其余混合为 `partial-live-verified` 或 `offline-verified`。**证据依据**
由校验派生：`locally-replayable` 表示本地独立证据库中原件存在且哈希一致；`attested` 表示精选记录
带审阅背书但只有历史摘要，不能本机复算。阶段状态和证据依据只描述记录当时，不证明当前板或版本。

**复用级别**（reuseLevel）分 `deterministic` / `guidance` / `not-reusable`：只有现有规划/校验工具
能直接消费或核对的结构化字段（如模块连接子图、布局约束）才是确定性复用并进入按阶段的
`verdicts[stage]` 与请求范围 `overall` 判定；`incompatible` 压过 `unknown`，没有确定性消费者的
策略、顺序和经验只作 `guidance` 提示，不进入 verdict，也不宣称机器复用。确定性资格只允许
`connectivity`、`layout-plan`、`routing`，其余阶段声明确定性是输入错误。

**受控目标事实与类型化谓词**是 P0 冻结的兼容性输入：目标需求被归一化为 `target.*` 规范路径的
`target facts`（未知字段拒绝、缺失字段 unknown），数量值带单位并精确换算成整数基本单位
（µm、mV、mA、mdeg、raw）；复用前提与选型/布局/布线条件只使用封闭谓词语法
（`eq|ne|lte|gte|in|range|exists|allOf|anyOf|not`）和三值求值。没有自由表达式、脚本或未注册字段，
代码与测试在 `internal/designmemory`。

**可信库来源**（library origin）指出记录实际来自内置库、显式配置的可信只读库、本地库、导入还是
未知；它由加载配置决定，不能从记录 JSON 自报。只有内置库或可信只读库来源且审阅记录的记录 ID 与
语义 SHA-256 匹配时才可判 `attested`；本地/导入/未知来源即使自带 `attestation.json` 仍是
`incomplete`。`locally-replayable` 只表示本地证据原件齐全且哈希一致，两者都不证明当前板正确。

**记忆复用计划**（reuse plan）是离线比较复用单元槽位与当前需求/真实数据后的计划输出，给出
`compatible` / `compatible-with-adaptations` / `incompatible` / `unknown` 之一、槽位绑定、适配项
和必须重算的阶段。它只提供参数、约束与策略，不复制旧坐标或旧铜，不自动写入；未知不等同于匹配，
适配后仍须走现有 typed 流程并完成保存、重载与回读验收。

**复用结果台账**是仅追加的本地记录，保存每次复用计划的结果、阶段、失败类别与归因：工具按证据
给出 `suggestedAttribution`，Agent/人确认或修正为 `attribution`，抽查更正以追加事件记录。统计按
`(recordId, unitId, recordVersion)` 聚合，只有确认的 `record-defect` 计入该单元失败并影响排序；
`target-mismatch`、`requirement-gap`、`tool-defect`、`environment`、`unknown` 不计入，未确认失败
只在记忆卡作为警告提示。不改写旧设计记忆；完整复用的新轨迹另封存为记录并标明 `derivedFrom`。

**使用台账**是本地追加的观测事件（`match`、`no-match`、候选采纳/忽略、`guidance-used` 等），只
包含哈希、单元 ID 与枚举，不含工程身份或私有原文；它只用于价值实验和行为分析，不参与排序。

## 原理图组合输入契约

**原理图组合输入契约**由 `sch compose schema` 离线输出：字段名与类型取自组合源和
连接增量的实际 Go 类型，补充版本、连接状态及单位等约束。它描述输入形状，不替代
现场引脚、实例身份、连通性和几何校验，也不提供预制 BOM、库身份或布局答案。

## 连接器诊断日志

**连接器诊断日志**是连接器通过官方 `sys_Log` 记录的连接、心跳和重连原因；
`debug connector-logs` 仅回读 `[easyeda-agent]` 前缀的有界条目，不清空日志、不导出工程日志，
也不代表工程检查通过。它复用 `project.current` 的可选 `includeConnectorLogs:1..100` 读取。

WebSocket 入站回调只负责立即登记动作，不等待其完成；实际动作仍由唯一 FIFO 串行执行。
这样宿主即使逐个等待消息回调，也能在导出/DRC 期间继续递送 pong，不会把长操作误判为断线。
消息回调释放不改变动作顺序、请求预算、放弃后的队列保护或心跳失联阈值。

## 连接器宿主（connector host）

**连接器宿主**指承载连接器窗口的页面环境：`edadesk`（桌面外壳，UA 含 `edadesk/`）、`electron`
（其他 Electron 应用，如桌面版客户端）、`browser`（普通浏览器标签）或 `unknown`（旧连接器未上报）。
连接器在 `register` 帧原样上报 `navigator.userAgent`，由 daemon 的 `protocol.ClassifyHost` 分类，
`health.windows[].host` 输出 `{kind,userAgent}`。宿主只用于区分同一工程的多个窗口和解释路由歧义，
不证明窗口可见、前台或目标文档正确；路由仍以 `windowId` 与实时上下文为准。

## 嘉立创下单前 DFM 体检（`pcb dfm`）

**嘉立创下单前 DFM 体检**（`pkg/jlcdfm` / `easyeda pcb dfm`）基于嘉立创公开 PCB/SMT 工艺档位，对 `pcb dump --include-copper` 离线快照或实时板级回读执行纯确定性毫米级检查：覆盖板材/层数/尺寸/板厚/内外层铜厚、过孔与通孔焊盘钻孔及单边焊环、最小线宽、同层异网最小线距、旋转焊盘到走线间距（区分普通/BGA）、丝印清晰度、可选同网焊盘间距，以及可选的经济型/标准型 SMT 工艺检查（焊接面、层数、板厚、尺寸、最小阻容封装、IC 引脚距、BGA 球距）。
规则参考 Apache-2.0 扩展 `easyeda/eext-jlc-order-dfm-checker` 与嘉立创工艺文档。任何缺测库存（如无板框、无铜快照）输出 `unknown` 且 `verdict:incomplete`，不伪造通过；槽孔、盲埋孔叠层和封装内部非焊盘铜仍须结合原生 DRC 与嘉立创下单预览复核。

## 原理图跨页网络与电源贯通审计（`sch net-audit`）

**原理图跨页网络与电源贯通审计**（`pkg/schnetaudit` / `easyeda sch net-audit`）在布局无关的 Connectivity IR（`sch connectivity --all-pages`）上跨页合并同名网络：
- **短接符号并组**：将 2 引脚短接符（Short-Symbol / NetTie）桥接的端点网络合并为同一电气组，且短接符不计入有效器件数；
- **电源网络识别与贯通传播**：结合网络角色、通配符网络/引脚规则，以及跨 2 引脚电感/磁珠（精确位号前缀 `L`/`FB`，避免误伤 `LED`/`LS`）和低阻采样/零欧电阻（默认 `< 1 Ω`）的不动点链式传播，输出完整传播路径；
- **跨页单连接与悬空电源检测**：检出仅有单端点的疑似拼错电源网（`unreferenced-power-net`，如 `MCU_3V3123`）、跨页单脚信号网（`single-pin-net`）、单器件网络（`single-component-net`）和未标 NC 的孤立引脚（`dangling-pin`）。算法思路参考开源扩展 `easyeda/eext-signal-absence-detection` 与 `easyeda/eext-power-net-highlighter`。

## PCB 图面与铜几何复核

**PCB 交付复核**将网名密度（labelDensity）、文字碰撞（textCollisions）和铜几何
（copperGeometry）分开记录为 `pending|pass|fail`。这是同一回读版本的审查声明，
不是自动检测结果；连通性、原生 DRC 与图面可读性互不替代。缺测或未复核保持 pending。
在 `project drawings` 输入中用以下独立字段记录（全部是调用方声明，非检测结果）：

```json
"pcbReview": {"labelDensity":"pending", "textCollisions":"pending", "copperGeometry":"pending"}
```

该对象放在 `status` 内，输出 manifest 和 README 均保留三项结果。
图册可打包未验收结果，但 `designAccepted=true` 必须有三项明确 pass。旧输入省略复核项时
输出明确 pending，不补签通过；已有图册需补复核声明才能继续声明已验收。

复核依据是同一保存 → 真实重载 → 新回读版本的官方图和含铜 dump：

- 网名密度：在 TOP、BOTTOM 及叠层、整板与局部常用缩放比例，检查短线/转折附近的重复
  网名是否密集叠字，记录层、比例、局部前后图。辅助 SVG 不一定包含宿主原生网名，不能代签。
- 文字碰撞：独立检查网名、位号及其他可见文字的相互遮挡，以及交付截图/视频裁切后的可读性。
- 铜几何：对齐 PID、网络、层、端点与线宽，区分同网冗余线、异层投影和同层铜冲突；
  中心线无交点不覆盖铜宽、焊盘、过孔及铺铜。连通性与原生 DRC 另报，封装遗留问题单列。

铜有问题时修改参数化源并执行受影响 typed 动作，保存、重载后重新检查；仅显示问题时说明
宿主策略与工具可控范围，只有存在可读、可恢复的 typed 显示接口才调整并恢复旧值。
不得只隐藏网名就称布线修复，禁止 GUI 或任意 JS 兜底。接口或现场证据缺失时保持 pending。
交付截图和视频必须依据该已复核版本，重新发布仍需当次授权。该流程不确定 EP01 的叠字根因，
也不代表 EP01 工程已修复。

## 实际回读图与设计图册

**内嵌静态 SVG 图源**：官方原理图导出的 base64 SVG 标志图作为独立、受限的矢量子文档校验，
不改变导出字节或提取其中的回读元数据；单张上限 1 MiB、深度上限 64，不支持主动内容、外链、
样式表、动画与嵌套图片。支持该图源不改变图册、DRC 或设计验收声明的独立性。

**PCB 制造导出快照**是官方 beta Gerber ZIP 或 Pick & Place CSV/XLSX 的原始文件。
前后完整板回读绑定相同身份和 semantic SHA，artifact 校验路径、大小及 SHA-256；
Gerber 清单和坐标字段读取只证明传输与结构，不证明制造层完整、原点/镜像/旋转或设计已验收。
不隐式保存、扩展导出对象、修改文件或下单，最终文件只在校验成功后以新路径生成。

**PCB 三维导出快照**是官方 `pcb_ManufactureData.get3DFile` 返回的 OBJ/STEP 原文件，
可能包含 ZIP 容器。`pcb export-3d` 用前后新鲜完整回读绑定工程、PCB、窗口及语义哈希，
独立校验文件字节、SHA-256、容器与网格。此证据不证明当前工程仍未改变，不证明逐器件
模型已包含或制造检查通过；器件模型绑定清单与导出完整性分别报告。操作见公开 Skill 的
[PCB 三维导出](../.agents/skills/easyeda-agent/references/pcb.md#真实-pcb-三维导出)。

**器件 3D 模型摆放**（3D model transform）是 PCB 器件实例 `otherProperty["3D Model Transform"]`
的 9 个数：尺寸 XYZ、旋转 XYZ、偏移 XYZ（mil/度；偏移 Z 经导出几何验证，其余分量由现场样本推断）。它只描述模型相对
封装怎么放，不改封装、焊盘或电气；实例绑定的模型由 `3D Model` 键与 `getState_Model3D()` 表达，
与器件库的模型关联是两件事。见 [PCB 3D 建模设计](pcb-3d-design.md)。

**参数化外壳**（enclosure spec）是由板子回读推导、可人工修改的外壳参数文件：外形、壁/底/顶厚、
分割高度、止口、螺丝柱，以及统一的 `add`/`cut` 特征（平面形状 + Z 范围）。它离线生成 STL，
不是 EDA 内置外壳对象，也不写回工程。见 [参数化外壳设计](pcb-enclosure-design.md)。

**实际回读图**由保存重载后采集的 PCB 对象直接生成，不应用布局候选变换；坐标、朝向和
丝印位置属于输入事实。它是可缩放的辅助图，不是官方对象级导出或器件三维外形。
底面装配图绕板框中心镜像；官方 bottom layer-focus 仍使用顶面坐标，两者分别标注。

**采集凭据**记录实际目标身份、顺序调用的请求与时间、文件哈希和缺测项；上下文一致不代表
宿主提供了原子快照。语义哈希、文件字节哈希和捕获时间有不同用途。新请求生成相同图片
不等于旧采集，哈希相同只能证明字节相同。

**设计图册**是已有图像、实际回读、状态声明与哈希清单的离线组合。它不修改工程，生成成功
也不证明 DRC、保存重载、布线或制造验收通过。调用方声明的状态与工具观察到的事实分开记录。
操作见公开 Skill 的[清晰设计图交付](../.agents/skills/easyeda-agent/references/design-drawings.md)。

## 原理图架构基准入口

[数据驱动架构基准](../.agents/skills/easyeda-agent/references/schematic-data.md#数据驱动架构基准)
是设计、检查和修复的统一规范正文；本文定义术语，不另立流程。
原始观测保留，源目标表达连接/归属/约束，算法生成，数据检查，失败回源重算，Apply 后回读对账。
新设计使用区内与纸张两层计算，不以旧九宫格、三层 tidy/move 或截图手工修补代替。

### 样例、参数与事实检查

样例是运行时可读的已执行做法：说明来源、开始状态、参数单位、命令、实际回读、错误修法和
验证状态。Agent 先选择相近样例，再替换参数并根据现场结果修正；样例不会冻结坐标，也不会
把一个题目的例外推广成通用规则。没有完成态答案或尚未连编辑器的内容标 `source-only`；
离线计算通过标 `offline-verified`；只有保存、重载并从真实文档回读后才标 `live-verified`。

检查结果分开解释：连接、DRC、几何、规则、评分分别陈述自己观测到的事实。workflow stage、
版本差异、评分和 staleRisk 可帮助定位问题，但不授权或拒绝普通 action。需要权威状态时，
工具批次执行 save → reload → readback；刷新失败就是数据不可用，不能靠阶段签字补足。

**文档就绪观测** 是 `doc ready` 对当前活动文档的有界只读核查：同一工程／文档／类型／tab
上下文中的完整组件记录连续稳定，输出组件清单指纹与观测请求。它不导航，不表示先前超时的
handler 已完成，也不证明保存或重载成功；恢复观测、失败命令与后续正式验收必须分开记录。

**原理图属性移位**只更改已有器件属性的 X/Y。输入绑定工程、图页、属性 ID 与完整原状态；
写前拒绝状态漂移，写后独立回读并逐字段确认文字、可见性、父对象及样式未变。它不移动
器件或导线，也不以坐标写入成功证明图面无重叠；失败保留已尝试 ID 和新读状态，不自动重试。

**采集覆盖与几何覆盖**分别说明“对象库存是否完整读到”和“读到的形状是否能参与当前算法”。
PCB 的 `availability` 区分 `not-requested`、`available` 与 `unavailable`；只有库存 getter
成功返回数组时，空数组才是已知为空。单个焊盘失败仍保留其他焊盘，并保留失败对象与错误。
原始 `shape` / `specialPad`、角度和 native `uniqueId` 是快照事实；解析器不支持的形状是
`unsupported`，getter 缺失或异常是 `unknown`，不能混为“无焊盘”。
“当前算法”按命令区分：`pcb check` 在直边 POLYGON 的精确轮廓上判接触与净距，这类焊盘在其
覆盖中计为已知；`pcb net-path`、布局检查与评分仍报 `unsupported`，含 ARC 边的一律 `unsupported`。
旧宽高快照只能提供显式的近似包络。`coverage.complete:false` 不阻止普通诊断或设计动作，但不能作为完整
几何验收通过的证据，显式评分门槛与严格检查必须报告未验证项。

原理图 native netlist 不可用或器件 `netAmbiguous:true` 时，普通 connectivity 转换拒绝把
缺测或网名归属歧义当成未连接。专用
preserve/reuse-unwired 编译路径可使用其已有的完整零绘图证明：活动页的完整器件/引脚
库存、全部物理引脚 `noConnected:false`、导线/网络标记/端口/总线/短接符号均为零，且无未知
组件类型。仅在该证明成立时，从副本派生 known-unconnected 基线，保留原始缺测快照、
哈希与证明来源。此例外不适用于普通设计检查、连通路径或写后验收。

**保存确认与保存目标**是两个独立事实。成功保存要求真实布尔 `saved:true`；外层调用成功
不证明落盘。响应 `context` 是 handler 结束时的活动页诊断，不直接证明刚才写入的文档。
连接器在 handler 前后采集身份，只有非空 project/doc/type 一致、可选 tab 身份对称一致时
才返回 `mutationContextAvailable:true` 和独立 `mutationContext`。漂移或缺测返回明确 false、
原因和前置观测；不改写 action 成功结果，也不声称已回退。两次采样只证明端点一致，不能
证明期间没有切到其他页再切回（ABA），也不证明落盘。

后台 autosave 仅使用上述认证身份，按文档防抖，并在连接器保存执行前检查期望身份。
`document.source.roundtrip` 与 `document.source.restore` 是已知的文档域写动作，由认证身份的文档类型选择 schematic/PCB save；
dry-run 不触发保存，其他 project/debug/view 泛域动作不据活动页推断保存目标。探针仍须单独
执行 typed save 并保留保存重载证据，后台安全网不能替代这一检查点。
显式保存成功也只能按认证的保存归属取消该文档的旧 timer；新编辑的 timer 继续保留。
旧 connector 缺少身份认证、漂移或身份缺测时不启动 autosave、不取消其他文档 timer，
并将原因保留在响应 warning、`health.autosave` 与审计中；原生 `saved` 结果仍保留。
这些状态不能代替明确检查点的保存、重载与对账。

**开发验证场景**是一项用户可观察能力的可重现验收任务，保存问题、开始状态、参数、独立
验收要求、操作步骤、证据与未完成项。例如“保持已有组内布局，整体移动五个器件，再保存
重载核对”是一项场景；非对称 anchor、漏成员、固定件被动、旧快照等分别成为自动测试用例。
场景可以先于实现建立，此时为 `source-only`；它不是新的执行 DSL，也不替代单元测试或
从原始需求到成品的端到端回归。一项场景可以关联多个测试，同一测试可以服务多项场景。

场景分别记录**实现范围、自动回归、离线复现、现场持久化**，不能用一个 pass 统称完成。
只有前后数据、独立检查与该场景要求的现场证据齐全，才勾选其验收；局部场景通过不代表
整板 Layout 完成。PCB 组合移动的待办与执行顺序见
[开发验证清单](pcb-layout-validation.md)，可迁移步骤随公开 Skill 的样例发布。

## Common Library and device identity

The **Common Library** (常用库) is the editor's configured shortcut catalogue:
categories contain model groups, and each model references a device in a library.
Its **System** tab is distinct from a free-text LCSC/system-library search.
The catalogue's device/symbol/footprint UUIDs are references, not verified assets;
the selected model in the panel is also separate from the catalogue's ordering.
Read the explicit model through the official library APIs before placement.
The read-only `lib common list` adapter enumerates the public System catalogue;
it does not read Personal settings or the panel's current selection. Command,
source compatibility and live verification boundaries are maintained in the
[Common Library reference](../.agents/skills/easyeda-agent/references/part-selection.md#common-library-devices-常用库).

## PCB pour order

**覆铜原生顺序（native order）**是 `.epcb2` 的 `POUR.order`，按层独立排序，0 为最高。
它与 SDK 的 `getState_PourPriority()` 回读不是同一可靠观测：Web 4.1.60 会把合法的
order 0 回显为该层的下一 order；创建参数的正数又是同层插入位置，可能被钳制。
显式 `pcb pour --priority` 因此使用连续 0..N−1 的既有原生顺序作为基线，新增位置
仅允许 0..N，并在创建后显式等待公开 setter 的 `done()`，核对新对象原生 order、
同层既有对象的预期顺移及其他层不变。该顺序证明不证明异网重叠处的实际铜归属，
后者仍需材料化铺铜和 DRC。

## 线条形泪滴维护

**线条形泪滴维护计划** 使用旧计划记录的同网、同层、同宽几何，在新 PCB 回读中识别完整线段或连续碎段。
删除只针对这些匹配对象；修改先在离线副本移除旧线，再按当前焊盘和主走线重算指定入口，输出先删后建的 typed 剧本。
锁定、缺段、重复覆盖和几何漂移均拒绝；这不是原生 `TEARDROP` 对象 API。计划是当前回读的建议，执行前必须保持文档未变，
执行后仍须重铺铜、保存、重载与新回读；多步剧本不具备事务回滚能力。

## PCB reference pictures and manufacturing artwork

An **embedded reference picture** (参考图片) preserves the source artwork through
`pcb_PrimitiveObject` on DOCUMENT layer 13, for photos and mechanical references.
It has a physical size in mil, a top-left anchor and an embedded binary asset;
it is not a net, copper shape, or proof of manufacturing geometry.

**Manufacturing silk artwork** (制造丝印图形) uses `pcb_PrimitiveImage` polygon
contours on top/bottom silk layers 3/4. Converting a bitmap into those contours
is a separate operation; embedding a picture does not complete that conversion.
These object classes have separate inventories and deletion APIs. API availability
and offline tests do not prove Web rendering or save/reload persistence.
Usage and verification: [public PCB Skill](../.agents/skills/easyeda-agent/references/pcb-layout.md).

PNG/JPEG 转制造丝印需要人工调节图稿，本工具不实现这项自动转换，也不将其列为开发目标。
既有 SVG 丝印导入仍按原契约使用；嵌入参考图片不认证制造丝印几何、净距或 DFM。

## 本地设计比较与 Lib 内部计算

### eprj3 文件生成与校验边界

`.eprj3` folder 工程由 JSON 项目索引和 `.esch2` / `.epcb2` 等文本容器组成；官方
`easyeda-eprj3-skill` 可在不运行编辑器的情况下生成这些文件。文件生成、记录 Schema 校验、
电气/几何检查、宿主保存重载回读是不同的验证层，不能互相替代；生成 `POUR` 边界也不等于
已经计算出最终铜皮。格式文档、Schema 与真实文件发生冲突时，应保留对应版本和原始记录。

本项目若增加该输出路径，它应消费已有 canonical 连接与参数化几何，并维护稳定身份映射，
而不是让另一套脚本重新定义网络和布局。该适配器当前为 `planned`，官方脚本的离线测试不
证明本项目已支持它，也不改变现行 Web EDA / typed action 的现场操作约束。
2026-10-13 Web 4.1.71 现场：`.eprj3` 文件夹打包成 ZIP 直接交给 `project import` 不被接受；把其文档
重新封装为 `project2.json` + 单个 `.epru` 后可导入为新工程，原理图与 PCB 记录可回读并运行 DRC。
官方 blink 样例导入后报 Netlist Error，因为源文件里原理图导线无网名、PCB 网络另行写入：
SCH/PCB 一致性必须由生成端保证，导入与 DRC 只负责暴露问题。调研见
[官方 eprj3 Skill](ecosystem-survey.md#12-官方-eprj3-skill离线工程生成路线2026-09-21源码与离线实测)。

Web 文档源码探针先区分两件事：`getDocumentSource` 读取宿主原始文本；同源 roundtrip
只把本次 fresh 读取的完整原文交回 `setDocumentSource`，不接受新的设计内容。默认 `exact`
要求快照、写前和写后逐字相等。Web 4.1.60 的 SCH_PAGE getter 实测会改变 DOCHEAD 中的
client/updateTime/version；显式实验规则 `dochead-volatile-v1` 仅投影这三个值，要求已观测
的窄首行语法及其余全部字节相等。**序列化易变字段**指这三项 getter 输出变化，不代表
设计正文变化；原文相等与声明规则相等必须分开报告，不隐去原始哈希或扩大到未知字段。
后者仅用于验证 Beta 接口的可达性与原样回读；它不证明 eprj3 导入、批量记录生成、语义等价或持久化。
保存重载和对象/网络对账仍单独执行。入口及停止条件见公开 Skill 的
[文档源码探针](../.agents/skills/easyeda-agent/references/document-source.md)。

### PCB 参数化配置

`pcb config` 是当前 PCB 设计规则的参数化入口。它从新鲜官方规则快照计算局部修改，保留
未指定字段，再经 typed action 写入并回读。CLI 输入单位与每条规则的存储单位分别记录，
不得把输入的 mil 数字直接写入 mm 字段。安全间距按对象对、线宽按规则表处理；网络类成员
和网络类的规则绑定是两个独立对象，创建类不代表已经分配线宽规则。
写后回读只证明内存状态；持久化仍需 save → reload → readback。此入口不代表支持 EDA
全部系统偏好（网格、吸附等），也不通过恢复全局默认值来替代设置某一项。
`net-color --role power|gnd` 按与 `pcb net-classes` 相同的网名/电压分类批量着色电源轨或地网，
普通信号网保持默认色；逐网写入回读，任一网未确认即失败。

### 通用局部布局内核与 Lib 适配层

`PlanSchematicLayout` 接收组件稳定 ID、实测几何、逐脚网络/NC/悬空状态、核心 ID 和
绘制策略，不要求 Lib、库 UUID、工程或纸张。输出局部 placements/wires/flags、评分和
候选用量。它是 app 包内可复用的纯计算 API，不执行 EDA 操作。
`sch layout-plan --from input.json --out geometry.json` 为普通器件集合提供离线入口；
`sch lib-layout` 校验 canonical/库身份/模块关系后调用同一内核，再进行整页组合验证。
独立局部结果不是 Apply 队列，不证明页边界、跨集合连接或现场身份已验证。

**MRV 命名候选**（minimum remaining values）指从真实引线构造器生成有限几何候选，
按当前合法候选最少的物理线岛优先赋值，并按已观察冲突度打破平局。已有短搜索作为快路径；
候选采集、成对冲突排序及增量回溯共享原候选额度，保留原物理线树并复验终端、几何和网络。
有限池为空或耗尽仅是有界失败，不构成封闭引线、放置不可行或全局无解证明。

### PCB 布线求解内核与宿主适配

PCB 公共求解由四个可引用的纯 Go 包组成：`pcbmodel` 保存板、层叠、器件、焊盘、铜与刚体
变换；`pcblayout` 生成完整移动组候选并检查机械合法性；`pcbrouting` 求单次路径并共同选择
多网候选；`pcbsolve` 管理路由反馈、共享预算、排序与整体独立复验。四包均不依赖 Cobra、
daemon、Connector、文件系统或 EasyEDA 对象。

**宿主适配层**负责将原始快照和独立需求转换为内核输入，校验端点网络与层，并保存输入
溯源。单端点入口为 `pcb route solve/check`，布局与所有声明网络的入口为
`pcb layout solve/check/render`（另有离线摆放模拟 `pcb layout simulate`，复用 auto-place 规划器，不求解）；不分发第二个 CLI、不通过子进程调用求解器。其他 Go 项目可
直接 import 同一 module。应用结果仍走既有 typed 执行链。

宿主适配层按**对象对规则**取值：原生 Safe Spacing 是按对象类型成对的矩阵，走线、过孔、孔、
槽孔区与板框、铺铜各有独立格值，快照保留全部格值和来源路径，不用一个标量代表所有对象。
官方接口无法观测的类别（如封装内部非焊盘图元）记为 **unsupported** 并附原因，它既不是空，也
不算已核实；离线通过不覆盖这些类别。

单次 `pcbrouting.Solve` 为单层、零过孔、直线/45°路径；`pcbsolve` 的联合闭环固定装配面，
当前支持 2–4 个已声明铜层（四层可含 signal 与 plane 层）与每网最多两个贯穿孔，并要求全部
声明网络共同存在。`found/pass` 只表示已找到并回验满足传入约束的候选，不声明全局最优或
未声明网络已布通。预算耗尽、端点被挡或有限搜索未找到路径均为 `incomplete`，不能称全局无解。
六层及以上（模型可表达但求解器拒绝）、盲埋微孔、平面反焊盘/回流、差分与等长策略仍是后续
能力，不因层叠模型可表达或四层局部通过而变为已支持。

**多层布局布线协调（2–4 层已落地，6 层/回流等仍为 planned）**属于 `pcbsolve` 的长期职责：
联合选择完整组位姿、各需求的可用铜层与合法换层路径，并在层间通道占用和冲突反馈下重新
求解。层叠使用显式物理顺序和 signal/plane 角色，不能按层 ID 大小猜顺序，也不能把 plane
当作空白信号层。器件装配面与线路铜层分别建模；支持更多铜层不自动允许器件翻面。当前
贯穿孔按整个已声明层叠检查物理跨越的全部层；同网平面作为连接目标记录 stitch/termination，
但平面反焊盘、跨岛连通与回流条件仍依赖明确几何和规则，缺测保持未知。社区扩展顺序见
[多层协调任务](pcb-solver-community-design-detail.md#a4多层布局布线协调)。

**布线通道预留**是临时板上共同试布得到的分层路径、线宽、净距和过孔占用，属于规划数据，
不写入板上铜清单。它绑定当前候选投影；模块移动后，所有声明连接重新求解，旧预留立即失效。
飞线方向或端点连线只能用于启发式引导，不能作为导通或通道容量的证据。

本轮先补“初步布局 → 共同试布 → 实际冲突 → 完整组让位 → 重新试布”的局部修复。
让位参数声明步长和相对原始位置的最大移动距离；求解器根据寻路实际碰到的对象动态扩展位置，
再检查板框、固定轴、外围所有权与已有铜。移动引起的机械冲突可继续驱动相邻可动组让位。
搜索耗尽不归因为某个器件阻挡。初始布局阶段的可选拥塞估计（`placementSeed=congestion`）
只用简化通道占用重排**同一有限候选池**的初始尝试顺序；它不读取既有铜/平面障碍，不排除
机械合法候选，不替代精确试布或 `Check`，默认局部修复仍使用冻结的最小移动目标，因此不能
以这里的排序能力宣称已经完成全局拥塞驱动布局。

**A1 统一评价入口** `pcb layout eval` 在固定案例输入与预算下同时记录生产 solve 状态、
生产独立 `pcbsolve.Check` 结论、以及由 `pkg/pcbsolve/evalcheck` 给出的 witness 判定；后者
不调用 `Solve`/`Check`/`CheckJoint`，用独立几何算术核对人工路径。当前 witness 覆盖 2–4 层
贯穿孔路径的跨度、预算、分段连续性、逐层合法性和异网净距；平面/填充 stitch、回流、精确
焊盘形状和差分/等长等仍为 `unsupported`。witness 只证明受限路径集合的可行性，`unsupported`
不等于通过，评价通过也不表示全局最优或现场 EDA 验收。

### PCB 求解的可行性、最优性与确定性

**可行性**指候选在声明的完整需求下通过几何、电气及所有路径共同存在的检查；它不表示
指标最优。**确定性**指相同输入与搜索配置可复现输出；状态去重只消除重复探索，两者都不
证明最优解唯一。**最优性**必须限定目标、可行域和搜索完成证据；有限离散模型的穷举最优
不能推广为连续 PCB 布局的全局最优。多个布局可以具有相同的最优指标。

**宽松估计**在此指用于搜索的简化几何、线长或拥塞估计，不是放宽制造规则；没有证明的
估计值不能称为最优性下界，也不能替代最终精确复验。**独立精确参照**是在极小、明确的
离散模型上独立枚举合法布局及共同路径的测试程序；它不是再次调用生产求解器。参照搜索
未完成时，同样不能给出最优或无解证明。

局部修复与从零布局是不同优化任务；最小移动目标适用于前者，不能直接作为后者的通用
质量标准。开源依据、比较方法与验证计划见
[PCB Layout/Router 调研与验证计划](pcb-layout-solver-research.md)。

### PCB 模块候选

#### 联合布局布线问题

在同一份真实板快照和独立需求下，同时选择模块/器件的允许位姿，
并为每条必须连接的网络寻找可共存的铜路径。位姿、路径与过孔是决策变量；板框、锁定件、
焊盘归属、禁布区、线宽/净距和网络连通是硬约束。长度、转折、过孔数及非必要移动只在
满足硬约束后用于比较候选。有限预算内没找到候选是 `incomplete`，不是全局无解证明。
现有实现把它分解为 Layout 枚举位姿、Router 检查固定几何；这只是问题分解，不表示
当前已有整板联合最优求解器。社区贡献的范围与验收建议见
[PCB 求解社区设计](pcb-solver-community-design.md)。

**联合逃线预留 / 模块联动（offline-verified）**：零器件重叠与单网可达不能证明多网共同可布。
规划输入逐脚声明需连接端点、局部出口和明确 NC；同一候选内的逃线路径必须共同满足真实
焊盘、已有铜、板边及网络规则。出口连接到声明的目标方向，预留几何只存在于规划数据，
不以虚拟铜冒充现场连接。供电、GND 与既有通道也参与约束。局部逃线成功不证明整网布通。

**焊盘可布性检查（offline-verified）**：`pcb routability` 不需要逐脚声明，对 fresh dump 中每个有网络的
贴片焊盘，用最小线宽在本层泛洪，并按现场规则抽样合法过孔位（通孔逐层避开所有焊盘、过孔、板槽及每个
有铜层上的走线、铜皮和禁布区，铜皮描边按半线宽外扩，未填充铜（热焊盘辐条、空心描边）只按实际线段计，不打盘中孔）。逃线半径从焊盘铜边缘起算。泛洪
能到达的同网既有换层须有证据：过孔回读不含孔型与起止层，只有实测两层板上的过孔可证；通孔焊盘须
采到 `metallization=true` 及有效钻孔（`ROUND`/`SLOT`、两向尺寸为正且小于焊盘铜）。证据不足的记为未验证，若是唯一出路则整体为 `incomplete`。三者都没有的焊盘为“被困”，报告列出围住它的焊盘、走线、过孔、铜皮、禁布区或板边。直边多边形焊盘按精确铜形参与净距，泛洪从焊盘自身铜上的网格点起步（多边形不一定包含原点）；含弧边的多边形、specialPad 及形状未知的焊盘仍为 `incomplete`。
它是逐脚的局部必要条件：不分配共享通道，不证明整网布通。器件或焊盘采集不全、板框或铜清单缺失、
所用规则字段并非逐项从板上读到（含部分回退和旧快照）时为 `incomplete`，不当作通过。负片内电层的
自动反焊盘不建模。

**未布通网络诊断（offline-verified）**：`pcb route-diagnose` 以同一状态下 `pcb drc --json` 的
`Connection Error` 行确定未通网络，不自行重建连通性，再对这些网络的贴片焊盘复用 `routability` 的泛洪与阻挡归因。
网络级结论为 `trapped`（有焊盘被困，列出焊盘和阻挡对象并集）、`not-locally-trapped`（各焊盘都有出口，断点在
焊盘之间的通道，不指出哪条通道）、`unknown`（几何不完整或焊盘未验证，整体 `incomplete`，不当作通过）。
DRC 与 dump 是否来自同一次保存重载后的状态由调用方保证，命令无法核对。

**扇出写入（offline-verified，未现场复验）**：`pcb fanout` 把 `status=pass` 且语义哈希与 `--board` 一致的 `escape-plan`
预留写成真实走线和过孔，复用 `plan-apply` 的回读对账，并只锁定新建图元。扇出网络上已有铜时拒绝，
避免替换语义删掉真实布线；写入后须保存、重载并重新回读，之后才交给官方路由器。

让位以显式物理移动组为单位；功能区标签或画面中的“下面一排”不能替代器件/铜所有权。
固定核心可关联独立可动外围组，但逐脚归属保持。联动按目标模块平移、阻挡组递归平移、
其他位置/允许朝向的有限候选回溯推进；所有受影响外部连接重新求解，既有材料化铜由重建
产生。缺少对象归属或重建方法的组保持固定。搜索预算耗尽是 incomplete，不是全局无解。
候选保留需求哈希、移动原因、全部变换和共同通道，回读验收必须对照独立需求重新计算。
晶振模块可先在局部坐标组装完整器件/铜/禁铺/过孔，再以刚体变换放入板内；当前板声明 `tracks-vias`，晶振区禁止铺铜，只允许显式 GND 导线与接地过孔。旧保护对象必须凭对象身份和原始状态逐项替换。

Layout 与 Router 是相邻层：Layout 枚举器件/模块的平移、旋转和移动组，重算连接固定端点的
外部几何；每个候选投影为临时板状态后，由 PCB Router 公共内核验证固定几何下的实际路径。
多条路径必须在同一候选中共同存在，不能把互相占用同一窄缝的单网成功相加。Layout 不复制
通用 Router，也不把 Router 找到一条路解释成布局已验收。当前离线实现已覆盖逐脚出口、共同
冲突、有限预算及晶振局部刚体候选；首个 AT32F415 schema-v3 候选在 fresh module-check 中因
非规范同网铜重叠、逃线终点和对象身份对账失败而被拒绝并完整回退。离线搜索成功不证明这层
集成已完成，现场保存重载和模块联动实板证据必须分别报告。

`existingViasOnly` 是逃线需求的只读 witness 模式：只接受声明 PID、网络、位置和焊盘归属均与
fresh 快照一致的既有过孔，不创建新孔。它适合 U6 EP 等本来已有换层地孔的焊盘。候选的
`maxVias=0` 约束新增孔数量，不抹掉已证明的既有 witness。

PCB 的参数化布局把“关系”和“坐标”分开：Agent 从题目、机械图和原理图明确模块成员、
固定轴、装配面、板边/开口关系及 `member pad → owner pad`；`pcb layout-plan` 读取真实
footprint anchor、bbox、pads 与板框，有限枚举若干完整候选。算法负责刚体变换、逐脚外围、
避让和测量，Agent 根据具体事实选择，不能用同网最近距离重新推断所有权。

候选不是现场试摆，也不是审批状态。它必须包含全部成员的可执行位置、原始输入哈希、
板框中心线距离、component/keepout gap、每个最小间隙对应的对象对、缺测与铜覆盖限制；
不合适就修改源关系或搜索参数
并重算。`offline-verified` 只证明计算；执行后保存、真实重载和官方回读才构成
`live-verified`。现有评分、stage 和总分不决定候选能否执行。

**天线禁铜覆盖证明**把所需净空与已放置区域分开：所需区域来自元件真实 bbox/pads、
器件资料及可重算参数；实际区域来自 fresh region polygon、完整规则与铜层。
覆盖要求区域完整包含所需净空，且每种被禁止的铜与相应层都有证据；任一规则或 bbox
相交不是证明。缺失几何、层、pad 或不支持的轮廓保持不可验证。离散芯片天线的馈线允许
进入是显式规则例外，不把它扩展到模块天线。操作与默认启发式见公开 Skill 的
[天线禁铜区域](../.agents/skills/easyeda-agent/references/pcb.md#天线禁铜区域)。

带铜 schema-v2 候选若会触发 `pour-rebuild`，必须把受影响的既有材料化铺铜写成显式
`affectedBaselinePours`：记录 fresh before 的 boundary/materialized primitiveId、net、layer 与
从器件移动前后、routes、regions、pours、vias 推导的 `impactEnvelope`。这是一条局部差异白名单：
声明对象只允许在包络内重算，editable boundary、可读语义字段及包络外 polygon/孔洞/ARC 保持；
未声明对象全域保持。缺 inventory、fill、boundary 关联、net/layer 或 polygon 时结果是
unknown/error，不用 bbox 或空数组替代事实。

晶振护环中的“接地”是实际铜连通事实：每个声明的 fence/anchor via 都要在 TOP 与 BOTTOM
分别接触 fresh 实际 GND 铜并经实际路径连到 ground-anchor。`tracks-vias` 候选使用显式导线；
只有候选声明铺铜时才使用 materialized 铜岛作为证明。同名 GND、任意一个过孔被铜命中或仅
两条入口连通都不足以通过。OSC 则按电容→晶振→MCU 的 ordered path 证明，并把
fresh pad geometry、TOP/0-via、实际 track 子段/arc 子弧长度、转折和 apply PID journal 一起对账。

### Block Template 与公共 Lib Module

两者互补而不互相替代。Block Template 是由角色器件、固定内部拓扑、可重绑端口和约束组成的
**生成配方**；实例化后只剩普通 part、导线和虚拟组，`block` 不是运行时布局层。公共 Lib
Module 是 GitHub 版本化的数据资产：从 `draft` 功能证据开始，补齐确定拓扑后成为
`topology_ready`，再补齐库身份、完整 pin→net/NC 与官方实测几何后成为 `compose_ready`。
只有最后一级可以直接进入 `sch compose`。同一功能若已有 Block，Lib 记录引用它，不复制维护
第二份拓扑。

`sch design-diff` 按稳定 ID 比较器件/引脚/网络、库身份、位号及几何，并生成内容修订哈希。
比较完整 compose 计划时还包括纸张、导线、标记、框与标题；仅提供 connectivity 回读时，
图形层属于未验证证据。数组存储顺序不等于身份，模块的阅读顺序则属于设计意图。
本地数据一致不证明导出后的 EDA 仍然一致，也不自动决定覆盖方向。

`sch lib-layout` 消费已确定的电气图、官方测得的器件姿态/bbox/全部引脚与模块布局意图，
从指定核心开始，沿真实连接选择外围的几何参考脚，计算短正交导线，再输出 compose 源。
几何参考可以是已放置的外围，支持串联支路；它不增加网络，也不把未知脚补为 NC。
同网多脚可显式指定参考脚，所有物理脚仍按网络策略连接。电源与地允许局部重复标记，
内部信号必须形成实际线树。计算保持实测朝向，搜索有界；无解或证据不全返回具体对象，
不尝试任意旋转、扩纸、修改电气关系或现场试摆。

### 功能框（schematic tile）

块的原理图形态之一：核心芯片独占一框只挂引脚标签，外围按功能各成一框、框内直连，框间靠
同名网络标签，照参考原理图（嘉立创考证 CH32V305 图）的排法。每框是从块数据确定性派生的
子块（`<id>#<框名>`），走与普通块完全相同的落块、接线、对账与归组流程。它解决的是结构性
拥挤：把多脚主控的全部外围挂在自己引脚旁，引脚间距只有 10，调间距参数解决不了。

## 单页模块组合（SCH Compose）

**Lib 局部候选择优**：先安排仅连接电源/地的外围，再安排信号相关外围；分类依据网络策略，
不根据器件型号或位号猜测。沿真实引脚搜索，在首个可行的连接距离层内比较局部实线、
轴线对齐误差及可见包络面积，不再直接接受第一个合法坐标。完整放置后才统一计算命名，
最终评分包含命名与逃逸引线；避免每次试摆都重算整颗核心的密集标记。
局部电源/地优先尝试 80 raw 内的无碰撞直线/L 形合并，再生成 GND、电源、信号标记。
短距离阈值是有界启发式，不证明更远不能直连；仍保留每棵线树必需的命名点。
末端布线或命名失败会触发本区 checkpoint 回退，移动已放外围并重算受影响后缀；
每个 checkpoint 最多尝试 3 个不同 XY，总回退上限 32 次且不重置候选预算。
先定向尝试冲突网成员，再尝试包含异网导线所有者的完整阻挡集合；未知归属禁用剪枝。
这仍不是全局最优或无解证明，失败不能用放宽电气/文字检查来兜底。
紧凑终局短探测失败后，首次完整检查点可试一次中心间距三倍的网格平移候选；只移动器件，
不缩放实测几何、不改归属/网络或纸张，撤销并重建全部线树、指定 attachment 及命名。
短探测、整区姿态与完整重算均扣同一候选预算，路由节点和重布额度不重置；
`search.spacingTrials` 保留倍率、重算额度、实际耗用、节点和结果。命名优先首个合法引线，
避免为一个岛的最短引线耗尽后续岛的额度；最终几何及网络门禁保持不变。

**器件文字占位 `textBboxes`**：与当前器件姿态绑定的外置位号轴对齐矩形数组，
使用与 bbox/pins 相同的 raw 坐标；随模块平移。Lib 搜索和 Compose 将其用于器件、
导线及网络标记碰撞检查和框包络。它是输入的几何证据，不是文字编辑指令；现阶段
不由常规 list 自动采集，必须单独保留 Designator 类型、parent 与测量来源并回读核验。
矩形数组本身没有属性类型，生产者须排除型号/参数等非位号属性；不能让算法猜测矩形用途。
缺失不代表没有位号；旧输入的保守预留不能当成实测验收，导图不能替代缺测。

`sch compose` 消费完整 1.4 连接核心与各 Lib 的明确绘图数据，先计算紧凑标题和框，
再按功能顺序作 Z 字单页组合，每框保持紧凑高度、同行顶齐、整体平移。连接数据不随分页变化；
所有 pin→net、NC 或已知悬空都必须明确。不能从空画布推断被清掉的功能电路。
默认页边距、框内最小边距、模块间距均为 10 raw（0.1 inch/2.54 mm），标题净距为
5 raw，字高20。框内边距会因网格向外取整增大，不为等高行扩框；图签 keepout 必须避让。
生成 Apply 必须携带目标快照；重建非空页显式 `--replace`，写前核对快照，写后完整
核对器件、引脚、连接、NC及呈现层。放不下就返回数据错误，不缩符号或自动分页。

**端子直出声明**（`modules[].terminals`）引用原样位号与引脚编号，沿给定的器件外侧
方向生成一段真实引线和网络端口。长度按引脚、器件、已有导线及标记文字占位计算，
邻脚使用错落长短；它只改变呈现数据，不创建或推断 pin→net。无直线解时返回冲突。
器件位号和其声明顺序属于输入身份，组合、Lib 登记及 Apply 均不得自动改写。

## 一、电气层（1.4 连接核心）

### 原理图几何交叉与实体接点

**几何交叉**只表示线段占用相交坐标；**实体接点**才合并物理线岛。
EasyEDA Pro 3.2.186 的隔离页数据验证（2026-09-15）表明：严格位于两条正交段内部、
无引脚/标记/端点的 X 不合网，同名网 X 也不构成实体直连；T 端点接另一线则合网并切段。
一条 API polyline 的冗余共线中间点会消失，不能当作接点声明；分次创建的真实端点不同。
官方读取的扁平独立线段记录、API 输入的连续 polyline、渲染/对账派生的分割点必须区分。

规划与检查既验证几何占用，也验证物理接触分区；两者都不能由网名代替。
无节点 X 不加连接圆点，不满足专属外围直连；端点/T/重叠的异网接触仍是错误。
允许导线内部 X 不豁免引脚方向、器件本体、引脚 stem、位号或网络标记避碰。
其他宿主与未知形态不能由这次实测推出普遍兼容，必须回读，未知或拓扑变化即失败。

稳定连接模型见 [`schematic-connectivity-model.md`](./schematic-connectivity-model.md)。布局算法只读该模型。

### 已知悬空与未知引脚

`pin.connectionState:"unconnected"` 表示已确认无网络、无 NC 的悬空物理脚，
用于无损重建尚未完成的原理图。官方快照必须明确返回 `net:""` 和
`noConnected:false` 才能自动生成该状态；缺少字段不算证据。
保留实例的 Compose 有一个专用来源：完整当前页库存证明无导线、总线、网络标记、
短接符号或其他绘图对象，所有物理脚可读且 `noConnected:false`，可从原始快照的
副本派生该状态。派生来源记录原始快照哈希和 `complete-active-page-zero-drawing`
判据；原生网表缺测、错误及 `net:null` 保持在原始证据中，不改称网表采集成功。
普通连接模型导出及连接检查点仍拒绝明确的 pin-net 缺测。
它与网络连接、明确 NC 互斥；重建保留空脚并继续报告 `unconnected-pin` 警告，
不会把数据采集完整解释成电气设计合格。未声明状态的无网非 NC 引脚仍属于未知。

### 网(net)
一条把若干**引脚(pad)**连在一起的电气网络。原理图的连接、PCB 的连通性都以网为单位。
一个器件的每个 pad 带一个 `net` 名(如 `USB_DP`、`GND`、`3V3`);同名即同网、电气相连。

### local net vs global net —— `isGlobalNet`
- **global(全局网)**:`GND` / `VCC` / `3V3` / `5V` / `VBUS`… 电源与地,**几乎每颗芯片都连**。
- **local(局部/信号网)**:`USB_DP` / `MCU_RX` / `EN` / `IO0`… 把**特定两三颗器件**绑在一起的信号网。
- **为什么区分**:判断「谁是谁的电气搭档」只能看 **local 网**——global 网谁都连,拿它找搭档
  会选到「几何上近但电气无关」的芯片。工具里 `isGlobalNet()` 就是这条线;net-aware 决策
  一律 **local 优先,无 local 才退回全部网**。

### 电气同网与几何参考脚

多个物理引脚可以属于同一个电气节点，例如 AMS1117 的 pin2 与散热片（库内 pin4）
同属 VOUT。布局 `attach` 只选择画图时靠近哪个引脚，不代表只连接那个引脚。
输入/输出去耦属于模块的局部支路：即使它们连的是全局电源网，也应沿核心 VIN/VOUT
真实导线连续绘制。两只输出电容可共享右侧 pin4 的几何参考，同时保留 pin2 的局部
电源符号。每个物理 pin 的网名在 XY、朝向和导线重新计算前后必须一致。

`sch power-layout` 是该规则的四器件固定 LDO 实现：从实测 bbox/pins 计算竖直电容、
水平电源线与期望 pin 坐标；它输出可重复的计划。它不是机器学习模型，模板字段断言
也不等于图面验收；验收需覆盖多组尺寸/朝向/位置，并在 Apply 后比对真实几何和网表。

### 模块呈现（module frame）

模块的虚线框与标题属于布局呈现数据，不改变 component/pin/net。框的包络包含器件、
引脚、导线、电源符号及标注预留区。标题根据分项占位寻找上方或下方空档，能放入
现有包络就内嵌，空间不足才最小扩边，不固定预留顶部标题带。候选先比较框高度，
再比较面积，平局依次优先左对齐、顶部。1.4 默认框与标题使用粉色
`#AA00AA`，虚线 `lineType=1`，标题字高 **0.2 inch = 20 个 0.01 inch 坐标单位**。
本版不提供独立 Notes 创建和“每模块必须有说明”的检查要求。

器件分区包围判据：器件本体与位号（如 Q1、Q2）须在框内；型号、参数等
非位号属性文字不参与页面碰撞或入框判定，不因这类文字重叠/越框扩框或阻断验收。是否显示属性
是独立的呈现选择，不能通过修改真实料号或参数来伪造简短文本。

转换器接收明确的框坐标与样式，通过官方 API 创建，回读位置、尺寸、颜色、线型和
标题字号逐项比较；布局数据还可携带预测文字包络和障碍物，由实际文字 bbox 验证
是否超出预测范围或发生碰撞。文字尺寸估算与 API 实测值分开记录，不能把估算当作
渲染验收。只存在图元 ID 不构成通过。相同输入重复 Apply 不增加图元。
契约与命令见 [模块呈现转换](./schematic-frame-conversion.md)。POWER 是这条转换链路
的验收样例，样例画成功不能代替代码回归。

### 模块 Z 字行布局

先压缩各模块的框和标题包络，再按功能顺序从纸张左上角向右排模块，宽度不足时进入下一行。
各框保留自己的高度、同行顶齐，下一行按上一行最高框推进；不按原始随机 XY 排序。模块内器件、所有 pin、wire 端点
和电源标记整体平移，连接和方向不变。单页装不下即报错，不自动增加分页。
共享行规划器用于 compose 与 POWER，可组合多组不同高度模块。有实测 `sheetBorder` 时，
虚线实际笔画到图纸内边框最少留10 raw并内取网格；缺失边界的兼容回退会在计划中明确标识。

### net-class(网络角色分档)—— `netRole` / 规范线宽 / 电源铺铜
`isGlobalNet` 只把网二分成「电源地 vs 信号」;**net-class** 在电源侧再细分成**载流角色**,
驱动两件事:走线该多宽、该不该走铺铜。分类器 `netRole()`(`internal/app/pcb_netclass.go`)
按**网名/电压**启发式给角色(块声明的 per-net 宽度可覆盖):

| role | 判据(net 名) | 规范宽(§7.8,seed 自 live 规则) | 铺铜倾向 |
|---|---|---|---|
| `gnd` | 含 `gnd` | (走线 20mil,但**优先 pour**) | 全板 pour / 内电层 |
| `high-current` | `VBUS`/`VIN`/`VBAT`/`VSYS` 或 ≥9V | ~20mil | pour / fill |
| `power-trunk` | 5–9V(如 `+5V`) | ~15mil | pour |
| `power-branch` | <5V 或无电压名(`3V3`/`1V8`/`VCC`/`VDD`) | ~10mil | pour(局部) |
| `signal` | 其余(非 global) | live 默认(细间距可收窄到最小合规宽) | 走线 |

- **消费点**:`route-short` 按角色查 `netClassWidthTable()` 给宽(不再是 20/10 二分桶);
  `pcb net-classes` 打印当前表;`pcb check` 的 **width-under-spec**(电源线 < 规范宽)+
  **power-not-poured**(电源网未铺铜)把关;2 层电源铺铜 `pcb power-pour`、4 层 `power-planes`。
- **铁律**:width 维度与「该不该 pour」维度**共用同一个 `netRole` 定义**——否则「电源该多宽」
  与「电源该 pour」两套判据漂移。规范线宽是**设计惯例非制造规则**(live DRC 规则只给单一默认宽),
  故内联 Go 为真值 + `fab-rules-jlcpcb.json` 文档镜像;精确值由块 `signals.track_width_mil` 声明覆盖
  (`improvements-sink-to-blocks`,消费待 block-apply)。

### 仿真前启发式检查层（`pcb check` 默认开启高/中置信度子集）

本层给出走线、回流、电源和热风险提示。它不改变 DFM 判定，也不能替代原生 DRC、信号完整性、电源完整性或热仿真。

- **默认策略**：`pcb check` 默认运行本层，但只输出 **high / medium** 置信度的声明约束与几何检查：
  已声明差分对/等长组、配置 `netDeclarations` 声明的 clock/high-speed/analog/high_current 网络、
  真实铺铜几何覆盖检查。低置信度的名称启发式（时钟/高速名称、模拟电源、热提示）**默认不输出**，
  通过 `--pre-sim-all` 或配置 `includeNameHeuristics:true` 开启；`--pre-sim=false` 可完全关闭本层。
- **隔离与噪声**：输出独立 `report.preSim`（JSON，含 `includeNameHeuristics`、静态 `scope`、动态
  `limitations`）与独立文本段；全部 INFO，不进入 DFM summary、不改变 `passed`、不阻塞 `--strict`。
  文本无 finding 时只输出一行摘要（有动态限制时附加数量提示，详情在 JSON `limitations`）；静态边界只在 JSON `scope` 保留。
  文本有 finding 时按规则+置信度分组（high 在前）：high 或单条组展开完整 evidence/suggestion，重复的
  medium/low 组以紧凑单行列出并在组尾提示完整 evidence/suggestion 见 JSON `preSim.findings`；JSON 始终保留
  全部完整 finding，不删减也不重排。
- **按需请求**：`pcb.report` 仅在已声明约束/需要长度或 skew 的 `netDeclarations` 或名称启发式需要长度/skew 时调用；
  `pcb.poured.list` 仅当存在 GND 铺铜边界时调用；内部 `gatherPcbCheckReport`（workflow gate/refine）
  保持 DFM-only，不运行 preSim。`pcb.report` 与 constraints 同时不可用时合并为一条 limitation。
- **设计声明自动接入**：`--spec` 中带 `block` 的模块会读取块库 `signals`，将支持的类型
  （`analog_sensitive`/`high_current`/`clock`/`single_high_speed`/`diff_pair`）及 `track_width_mil`/
  `max_via` 映射为同一份声明；板上有对应网络的才生效，未匹配网络/冲突/未知块写入 `limitations`；
  显式 `--pre-sim-config netDeclarations` 覆盖块声明；网络名经 pads/tracks/vias 校验，不存在的声明
  忽略并写入 `limitations`。
- **复用现有数据/规则**：网络长度、差分对长度/skew、等长组 spread 来自 `pcb.report`；信号过孔到
  最近 GND 过孔距离仍由 `return-via-far` 负责（已补 `category/source/confidence/suggestion/evidence`）；
  全局电源轨去耦仍由 `decap-too-far`、未铺铜由 `power-not-poured`、宽度由 `width-under-spec` 负责。
- **声明优先，名称猜测降级**：finding 带 `source`（`declared`/`geometry`/`name-heuristic`）、
  `confidence`（`high`/`medium`/`low`）与量化 `evidence`；`netDeclarations` 支持
  `type`（`analog_sensitive|high_current|clock|single_high_speed|diff_pair`）及可选
  `currentA`/`trackWidthMil`/`maxLengthMil`/`maxVias`/`pairWith`，声明项进入默认子集并覆盖相应预算。
  `maxVias:0` 是明确的零换层预算（省略才用全局 `maxLayerTransitions`）；`diff_pair` 配 `pairWith`
  可显式声明配对（否则仍来自 `pcb.constraint.list`/`pcb.report`）。`high_current` 未声明
  `trackWidthMil` 时用 `currentA` 按 IPC-2221 推导所需线宽（采用配置的 `currentCopperThicknessOz`，
  默认 1oz，与 `currentMaxTempRiseC`，默认 10°C；区分外层/内层；可用
  `currentOuterCopperThicknessOz`/`currentInnerCopperThicknessOz` 分别覆盖，0/省略继承
  `currentCopperThicknessOz`）；显式 `trackWidthMil` 优先；`analog_sensitive` 的 `currentA` 仍仅作证据记录。
- **未知不当通过，盲 PLANE 按层降级**：参考层连续性与热“无铺铜”判断要求已回读的铜层叠顺序、
  铺铜/内电层清点；盲 PLANE（重载后 PLANE 网络不可见 #110）不再整项跳过，而是只跳过自身在盲层
  或相邻层含盲 PLANE 的回流路径（证据记 `blindPlaneSkippedPaths`/`blindPlaneSkippedLayers`），
  其余已知参考层继续精确求交；层叠顺序未证明或铺铜读取失败仍整体跳过并写入
  `preSim.limitations`，不猜测。

#### 风险分级输出（`riskGrade`，`version:1`）

`pcb check --json` 始终输出 `riskGrade`（CLI 层；内部 `gatherPcbCheckReport` 不附加），文本始终在头部行之后、
所有 DFM/预仿真 finding 明细之前输出固定三行分级块。三层累积且必须绑定同一最终 `save → doc reload` 板版本：

| 等级 | 固定文案 | 通过条件 | 状态 |
|---|---|---|---|
| L1 | DRC 通过 | 新鲜 `pcb drc --json` 证据结构自洽、`target` 与当前板一致且 `passed:true` | `pass` / `fail` / `not_evaluated` |
| L2 | 启发式 / 预仿真风险通过（无高危项） | L1 通过；预仿真实际运行；`severity=="high"` finding 为 0；`disabledRules` 为空；无阻断性 limitation 且预仿真几何前提完整 | `pass` / `fail` / `incomplete` / `not_run` / `not_evaluated` |
| L3 | 可打样建议（未做完整 SI/PI/热仿真、未做实物验证） | L1、L2 通过；`dfmGate.errors==0 && !dfmGate.incomplete` | `issued` / `not_issued` |

- `highestLevel` 为 `unverified | none | L1 | L2 | L3`。L1 非 `pass` 时 L2 状态固定 `not_evaluated`，但保留
  `L2.preSim` 诊断计数、`disabledRules` 与 blockers。L3 出具时 `levels.L3.disclaimer` 逐字为
  `未做完整 SI/PI/热仿真、未做实物验证`；该常量为 Go 单一来源，同时用于 JSON、文本与 Skill 模板。
- **目标绑定**：`pcb drc --json` 与 `pcb check --json` 输出统一 `target`（`windowId`、`context` 四身份字段、
  `snapshotDigest`）；另以 `reloadId` 区分守护进程观察到的同一窗口、工程和 PCB 的保存、关闭与重开，以 `pouredDigest` 绑定实际填充几何。原摘要复用 `fetchBoardSnapshot` 完整快照与 `boardSnapshotSemanticSHA256`（0.001mil 取整、
  无序集合规范化、排除重放填充几何与采集时间等噪声）。`pcb drc --json` 在原生 DRC 前后取完整快照，失败输出
  `targetError`（无 `target`）且非零退出；`pcb check` 在 `--json`/`--drc-evidence` 时前后取完整快照并校验
  本次采集的 `pcbCaptureEvidence` 身份边界，任一步身份未验证、快照不完整或摘要/身份漂移记
  `CHECK_TARGET_UNSTABLE`。固定顺序为 `save → doc reload → pcb drc --json > drc.json → pcb check --json --drc-evidence drc.json`，
  两步之间不得写入；`pcb drc --json` 非零退出仍写出 `drc.json`，不要用 `&&` 短路后续检查。
- **证据校验**：`--drc-evidence` 硬拒绝不可读/非法/超限/尾随 JSON、错误或缺失的
  `reportKind:"pcb-drc"`/`schemaVersion:1`、`targetError`、非布尔 `passed`、非数组 `violations`、
  空 `rule`、`total != len(violations)`、重算不一致的 `counts`/`netCounts`、与顶层不一致的
  `nativeResult.passed`、`passed:true` 却存在违规、残缺/非法 `target`、非 RFC3339 `createdAt`、
  与 `target` 不一致的顶层 `windowId`/`context`；带 UTF-8/UTF-16 BOM 的文件（如 Windows PowerShell 5 `>` 重定向）可读取，
  `evidenceSha256` 仍按原始文件字节计算。合法证据但目标不匹配时 L1=`not_evaluated`、blocker
  `L1_EVIDENCE_TARGET_MISMATCH`、`highestLevel:"unverified"`，不进入 L2/L3。校验只证明字段自洽与目标匹配，
  不提供密码学来源证明；核心防误用靠固定顺序与 `snapshotDigest`。
- **重载时效**：`reloadId` 是守护进程观察到同一 PCB 保存、关闭后重新打开的请求时间。要求重开时间 ≤ DRC 时间 ≤ 当前时间，重开至分级不超过 10 分钟。再次保存、关闭、切换打开文档、改铜、重铺或重启守护进程都会使凭据失效。未观察到的宿主手工操作仍须按流程重新采集。`pouredDigest` 单独比较填充路径、线宽和填充标志，忽略填充 ID 和集合顺序，保留路径点顺序。
- **风险与置信度**：`severity` 决定阻断，`confidence` 只描述判断依据。按名称推断的提示为低危。回流缺口、已声明关键网超限、大电流窄线和模拟电源显式长度或线宽超限为高危。其余模拟电源噪声提示为中危。未知等级按缺测处理。外部检查按[布线证据](cli/pcb.md#pcb-终检的布线证据)单独阻断，不能覆盖其他失败。
- **L1 blockers**：`L1_RELOAD_UNVERIFIED`（重载缺失、过期或时序错误）、`L1_NOT_EVALUATED`（未提供证据）、`L1_EVIDENCE_TARGET_MISMATCH`、`L1_FAILED`
  （匹配且 `passed:false`；零 flat violation 时文案标 `native pcb drc passed:false (0 flattened violations; inspect nativeResult/counts)`）、
  `CHECK_TARGET_UNSTABLE`。
- **L2 预仿真 blockers**：`preSim.limitations` 原字符串保持不变，另以结构化 `preSim.blockers` / `L2.blockers`
  `{code,message}` 输出。阻断项 code：`PRESIM_PCB_REPORT_UNAVAILABLE`、`PRESIM_PCB_REPORT_PARTIAL`、
  `PRESIM_DECLARED_CONSTRAINTS_UNAVAILABLE`、`PRESIM_STACKUP_UNVERIFIED`、
  `PRESIM_POUR_PLANE_INVENTORY_UNAVAILABLE`、`PRESIM_MATERIALIZED_GND_UNAVAILABLE`、`PRESIM_BLIND_PLANE_UNJUDGED`、
  `PRESIM_SPEC_DECLARATIONS_UNAVAILABLE`、`PRESIM_RULES_DISABLED`、`PRESIM_HIGH_RISK`、`PRESIM_DISABLED`（仅运行开关）、
  `PRESIM_PAD_INVENTORY_INCOMPLETE`、`PRESIM_PAD_CAPTURE_INCOMPLETE`、`PRESIM_ARCS_UNAVAILABLE`。仅影响铜形精度
  的 `unsupported`/`unknown` 焊盘形状退化不阻断 L2（仍由 `DFM_GEOMETRY_COVERAGE_INCOMPLETE` 阻断 L3）；
  配置声明网络不存在、无匹配 `netReferenceDomains`、block 声明冲突或网络不在板等仅写入 limitations，不阻断；
  静态 `preSim.scope` 永不进入 blockers。所有 L2 blockers 在 L1 非 `pass` 时仍保留用于诊断。
- **DFM 门（`dfmGate`）**：`errors` = `summary.errors`（已含被列表上限省略的 ERROR 计数 `omitted`）、`warnings`、
  `omitted`、`incomplete = len(blockers)>0 || pcb_check.incomplete`、`passedForL3 = errors==0 && !incomplete`。
  覆盖证明补洞：所有原有仅 warning 跳过的分支均产出结构化 `DFM_*` blocker（`DFM_GEOMETRY_COVERAGE_INCOMPLETE`、
  `DFM_ARCS_UNAVAILABLE`、`DFM_SILK_UNAVAILABLE`、`DFM_CONSTRAINTS_UNAVAILABLE`、`DFM_SLOT_DATA_UNAVAILABLE`、
  `DFM_OUTLINE_UNAVAILABLE`、`DFM_HOLE_CLEARANCE_INCOMPLETE`、`DFM_ZONE_CHECK_UNAVAILABLE`、
  `DFM_CONNECTOR_CHECK_UNAVAILABLE`、`DFM_ANTENNA_KEEPOUT_INCOMPLETE`、`DFM_POUR_PLANE_INVENTORY_UNAVAILABLE`、
  `DFM_STACKUP_UNAVAILABLE`），但**不回写**既有 `pcb_check.incomplete`、`passed`、`--strict` 语义；因此
  `dfmGate.incomplete` 可与 `pcb check.incomplete` 不同。DFM `WARN`/`INFO` 与预仿真 medium/low 不阻断 L2/L3，
  只展示残余计数；`accepted-feature` 不自动豁免。L3 不出具时 `levels.L3.blockers` 继承 L1/L2 原因并附
  `DFM_ERROR_FINDINGS`、`DFM_INCOMPLETE` 与具体 `DFM_*`；顶层 `riskGrade.blockers` 为各级 blockers 去重排序汇总。
- **兼容与信任边界**：既有 `passed`、`summary`、`findings`、`preSim`、`limitations`、`incomplete` 字段保持原意，
  `riskGrade` 是输出层，不新增隐式门禁，不改变 `--strict` 退出码。`snapshotDigest` 与身份校验沿现有
  `pcbCaptureEvidence` 逐响应边界口径，不宣称检测单次 handler 内 A→B→A 瞬切。版本演进：新增可选字段/新 blocker
  code 不升版；状态枚举、字段语义或判定条件变化才升 `version`。

规则：
- `critical-net-length`（`si`）：已声明差分对 `|lenP−lenN|` > `maxDiffSkewMil`、差分对成员长度/换层超预算、
  已声明等长组 spread 超预算（`declared`）；配置声明的 `clock`/`single_high_speed`/`diff_pair` 网络长度/
  换层超预算（`declared`，有声明 `maxLengthMil` 时 high，否则 medium）；名称启发式识别的时钟/高速网络
  长度或换层超预算（`name-heuristic`，低置信度；收窄 token，不含宽泛 DP/DM/TX/RX/SCL，仅启用名称启发式时）。
- `return-path-risk`（`return-path`）：用真实 materialized GND 填充多边形（`pcb.poured.list`）做
  **精确区间求交**（直走线按线段、弧线按 connector 展平的弧折线；取中心线、±width/4、±width/2 共
  5 条偏移线，segment 复用一次局部坐标变换与按偏移复用的 scratch 列表，避免每段重复分配；仅当中心线与 ≥3/5 偏移线均覆盖该区间才算覆盖，避免
  贴边微小越界误报同时不把窄条上的走线判为覆盖）；大填充（≥2048 边）构建 64×64 边网格索引，按
  查询框取候选边并以 winding 数确定起线内/外，避免对每段扫描全部边。未覆盖区间按 net+layer 建几何
  连通图：端点 0.05mil 容差吸附、端点落在线段内部形成 T 接分割、分支按最长简单路径合并（树取直径，
  小环用有界遍历），避免分段走线低估连续缺口。参考模式由 `referenceModel` 配置：
  `adjacent`（默认，仅紧邻上下铜层）、`adjacent-coplanar`（紧邻层 + 同层 GND 铺铜在
  `coplanarMaxGapMil` 默认 20mil 内，按 ±(half+gap/2)、±(half+gap) 探针判定）、`nearest-plane`
  （所有其他 GND 参考层穿透空洞 + 同层共面；间距/优化语义见 `scope`）；可选
  `referenceNets` 按精确网名（大小写不敏感）过滤允许的 GND-like 参考网。
  预仿真沿用含 `gnd` 的地网规则，额外精确匹配 `VSS`、`AVSS`、`DVSS`、`VSSA`、`VSSD`。新增别名仅用于预仿真，铺铜和布线规则保持原样。
  `netReferenceDomains` 可按信号网或 `*` 通配模式覆盖参考域（如
  `{"EL_CH*":["AGND"],"SIG":["GND"]}`；大小写不敏感，精确网名优先于通配，多个通配命中时取
  字面部分最长者再按字典序；键/模式不匹配板网写入 limitation 并忽略）。证据新增
  `gndFillNets`/`gndPlaneNets`/`referenceModel`/`referenceNetScope`（配置过滤或按网域时附
  `referenceNets`，按网域时附命中的 `referenceDomainKey`），回退证据附 `gndReferenceNets`。已知 GND PLANE 层视为连续参考（**负片内电层
  空洞未由 API 暴露、不采样**，写入 `scope`）；盲 PLANE 所在层或相邻层含盲 PLANE 的路径跳过并
  记录 `blindPlaneSkippedPaths`/`blindPlaneSkippedLayers` 与 limitation，其他已知参考层仍求交
  （`nearest-plane` 会从候选参考层剔除盲层，仍跳过自身/紧邻盲层的路径）；只有连续
  未覆盖长度达到 `minReferenceGapMil`（默认 100mil）或完全无相邻 GND 且跨层时报告（真实跨分割/缺口
  `geometry`，有填充覆盖层可测时 high，否则 medium）。填充几何不可用时降级为层叠顺序+层存在性判断，
  并在 `limitations` 明示未检测内部缺口。证据带 `coverageModel=exact-interval-intersection`；
  `widthOffsets` 说明 5 偏移判定；离线/回退长度汇总包含展平弧长（`track+arc-sum`）。`coverageStepMil`
  仅为旧配置兼容键保留，解析后完全忽略（无默认值、不做正值校验）。`return-via-far` 继续单独负责
  过孔到地孔距离；`pcb.via.list` 不含层跨度，换层过孔缝合不在本层判定。
- `power-noise-risk`（`power-noise`）：配置/块声明的 `analog_sensitive` 网络默认输出（`declared`，
  有 `trackWidthMil`/`maxLengthMil` 声明时 high 否则 medium）；名称启发式非 global 模拟电源轨仅在启用
  名称启发式时输出（`name-heuristic/low`）。检查去耦电容距同轨模拟 IC 引脚超过 `pcbDecapMaxMil`
  预算、缺 C*/GND 去耦、走线过长/细于宽度预算、缺铺铜；声明 `currentA` 仅记入 evidence；global 模拟轨
  去耦交回 `decap-too-far`，不重复输出。
- `thermal-risk`（`thermal`）：配置/块声明的 `high_current` 网络默认输出（`declared`，声明
  `trackWidthMil` 时 high 且即使有铺铜也检查该线宽；仅声明 `type` 时 medium；仅声明 `currentA` 时用
  IPC-2221 推导线宽、medium，并记录 `assumedCurrentDeclared`/`currentA`/外层与内层所需宽度/
  `currentCopperThicknessOz`/`outerCopperThicknessOz`/`innerCopperThicknessOz`/温升与公式）；名称启发式显式输入电源轨（VBUS/VIN/VBAT/VSYS/≥9V）仅在启用名称启发式时
  输出（`name-heuristic/low`），要求无同网铺铜/内电层可见。线宽预算优先级：声明 `trackWidthMil` >
  `currentA` IPC-2221（仅无显式宽度）> `highCurrentWidthScale × high-current 规范`；无铺铜清单时跳过。
- **离线校准**使用[四块板的七组基线](../internal/app/testdata/presim-calibration/README.md)，
  覆盖默认模式 87 条和其他参考配置 57 条。人工结论来自 #551 的贡献者，自动回放只核对几何和预期提示。
  `pcb.line.list` 在精确读取前保留原始弧线扫角，端点与线宽仍用精确值。
- **暂不判断**：过孔密度簇；过孔/换层缝合（`pcb.via.list` 无层跨度，`return-via-far` 仅覆盖过孔到地孔
  距离）；负片内电层空洞（API 未暴露负片 void）；默认 `adjacent` 不计同层共面 GND 参考（仅在 `adjacent-coplanar`/`nearest-plane` opt-in 模式计入，默认保持以维持四块默认夹具 87 条已签字基线）；功率器件周围
  铜面积/散热过孔是否足够（缺可信电流/热模型，推迟）。

配置：`--pre-sim-config <json>` 可覆盖阈值、`disabledRules`（上述四个规则名）、`includeNameHeuristics`
（默认 false）、`netDeclarations`（`type` + 可选 `currentA`/`trackWidthMil`/`maxLengthMil`/`maxVias`/
`pairWith`）、`currentCopperThicknessOz`、`currentOuterCopperThicknessOz`、
`currentInnerCopperThicknessOz`、`currentMaxTempRiseC`、`minReferenceGapMil`、`referenceModel`
（`adjacent`/`adjacent-coplanar`/`nearest-plane`）、`coplanarMaxGapMil`（正值）、`referenceNets`
（地网或上述五个精确别名）、`netReferenceDomains`（信号网或 `*` 通配模式→非空 GND-like 参考网列表；精确网名优先，通配取最具体）；板网络校验清单含 pads/tracks/arcs/vias；`coverageStepMil` 仅为旧配置兼容键保留，解析后完全忽略（无默认值、
不做正值校验）。未知字段/未知规则名/未知声明类型（`rf` 等不支持类型拒绝）/非正值（分侧铜厚可
省略或 0 继承基础铜厚，负值拒绝）、`pairWith` 非 `diff_pair` 或自配、负值 `maxVias`、无效
`referenceModel`/`coplanarMaxGapMil`/`referenceNets` 直接报错（`netReferenceDomains` 键为空/参考网列表为空或非 GND-like 亦拒绝）。典型字段：
`maxClockLengthMil`、`maxHighSpeedLengthMil`、`maxDiffLengthMil`、`maxDiffSkewMil`、
`maxEqualLengthSpreadMil`、`maxLayerTransitions`、`decapMaxMil`、`analogRailMaxLengthMil`、
`highCurrentWidthScale`、`thermalMinNarrowLengthMil`、`currentCopperThicknessOz`、
`currentOuterCopperThicknessOz`、`currentInnerCopperThicknessOz`、`currentMaxTempRiseC`。

#### 交付结论（`delivery`，`version:1`）

`pcb check --json` 在顶层 `riskGrade` 旁始终输出 `delivery`（与 `riskGrade` 一样由 CLI 层附加；不新增独立命令，不改变 `passed`/`incomplete`/`--strict` 或 `riskGrade` 语义）。文本输出在固定三行 `Risk grade` 之后、limitations/DFM/预仿真明细之前追加 `Delivery confidence:` 与 `Residual risks (N):`。

- `confidence`：`{level, basis, reason}`。`level` 取 `high | medium | low`（文本为大写 `HIGH|MEDIUM|LOW`，交付报告展示中文高/中/低），只表示交付结论的证据充分度，不是产品可靠性概率。真值表：
  - `high`：L1 `pass` + L2 `pass` + L3 `issued` + `routing=="pass"`；
  - `medium`：L1 `pass` + L2 `pass`，但 L3 `not_issued` 或 `routing=="not_provided"`（因此 `routing==not_provided` 最高只能 `medium`）；
  - `low`：其余情况（L1 非 `pass`、L2 为 `fail`/`incomplete`/`not_run`/`not_evaluated`、`routing` 为 `fail`/`incomplete`/目标不匹配、预仿真高危或禁用规则等）。

  `basis` 固定列出 `L1=..`、`L2=..`、`L3=..`、`routing=..`，`reason` 说明驱动原因。`delivery.confidence` 不是 `preSim.findings[].confidence`（后者是单条启发式判断依据的置信度）。
- `residualRisks`：始终为数组（非 `null`），按 `key` 去重，按 `severity` 排序（`blocking > high > medium > low > info`，同档按 `key` 升序），强制边界项 `BOUNDARY:scope` 固定最后。条目字段：`key`、`source`（`L1|L2|L3|PRESIM|DFM|ROUTING|BOUNDARY`）、`category`（`blocker|finding|coverage_gap|boundary`）、`severity`、可选 `confidence`、`count`、`summary`、`sourceRefs`（来源字段路径，不是量化证据）、可选 `members`、可选 `suggestion`、`status`（当前 `open`）。分组 finding 条目带最多 8 个 `members`：`{summary, evidence, suggestion}`，`members[].evidence` 是该条 finding 量化证据的截断摘要，`count` 仍是整组总数；分组条目的 `confidence` 与成员 finding 的 `confidence` 一样只描述单条判断依据，不是整次交付置信度。生成规则：
  - 全部 `riskGrade.blockers` 去重后按 `source:blocker:<code>` 分组聚合（`severity:"blocking"`，保留 code 与 message）；`PRESIM_HIGH_RISK` 的摘要补充高危 finding 的 type 与受影响对象，并携带最多 8 条高危 `members`、`count` 记为高危 finding 数、`sourceRefs` 追加 `preSim.findings`；手工程造 Grade 缺少该 blocker 时按 `preSim` 补造，避免高危 finding 丢失；
  - `routing=="not_provided"` 生成 `ROUTING:not_provided`（`coverage_gap`/`medium`），摘要为 `未验证：未提交布线证据（地铜/跨层/关键路径/回流检查未接入）`；`routing` 非 `pass` 的其他阻断由 `ROUTING_*` blocker 保留；
  - `preSim.findings` 的 `medium`/`low` 按 `PRESIM:<type>:<severity>` 聚合（保留条数、受影响网络/位号摘要与最多 8 条 `members` 差异，组内 `confidence` 取成员最低有效值；`high` 已由 `PRESIM_HIGH_RISK` 覆盖，不重复）；
  - DFM `WARN` 按 `DFM:WARN:<type>` 聚合（`severity:"medium"`），`INFO` 按 `DFM:INFO:<type>` 聚合（`severity:"info"`），同样保留 `members`；DFM `ERROR` 由 `DFM_ERROR_FINDINGS` 覆盖，其摘要保留 `omitted` 计数；
  - `preSim.limitations` 与报告 `limitations` 跨来源去重为 `PRESIM:limitation:<NNN>` / `DFM:limitation:<NNN>`（`coverage_gap`/`low`，保留原文）；已被任一 blocker 消息包含的条目跳过以避免重复，静态 `preSim.scope` 不逐条搬入；
  - 文本输出对多成员分组打印 `members` 摘要；`suggestion` 行仅用于 blocker/finding，`coverage_gap`/boundary 的通用建议只保留在 JSON；
  - 强制边界项 `BOUNDARY:scope`（`boundary`/`info`）摘要逐字为 `未做完整 SI/PI/热仿真、未做实物验证`，始终存在。
- `accepted-feature` 不自动豁免；用户接受的风险仍保留在清单与计数中，交付报告标注 `[已由用户接受]`。Skill 最终展示还受阶段证据封顶（取终检与阶段证据较低档；高要求声明范围内阶段证据齐全），规则与固定模板见 [交付结论](../.agents/skills/easyeda-agent/references/delivery-report.md)。

### 网感知(net-aware) vs 几何(geometric)—— 本项目的核心决策二分
| | 依据 | 例子(连接器分组选边) |
|---|---|---|
| **几何** | 只看 X/Y 坐标 | 「这些连接器质心离哪条板边最近 → 就贴那条边」——不问它们连到谁 |
| **网感知** | 看电气连接(net) | 「这些连接器主要连到哪颗芯片(local 网)→ 贴那颗芯片所在的边」 |

**判据一句话:让「谁挨着谁」由电路连接决定,而不是由当前谁离谁近决定。**
几何决策会把 USB 拉到离它搭档 CH340 很远的边 → 差分对横穿全板 → 交叉暴涨;网感知把 USB
放到 CH340 同侧 → 短、少交叉。实测(ceshi 同种子 A/B):几何 61 交叉 → 网感知 28 交叉。

---

## 二、布局对象与分档(placement tiers)

`pcb place-constrained` 按**固定的四档序**布局,高档先锁死、低档只能在其空隙里填:

| 档 | 对象 | 处理 |
|---|---|---|
| **T1 孔** | M3 安装孔 / 挖槽(layer-12 fill) | 障碍,永不移动;其他件避让 +60mil 垫圈净空 |
| **T2 边缘件** | 连接器 / 模组 / 天线(`board_edge=true`) | 贴板边 + 锁定;**user-facing 分组、any 就近**(见下)|
| **T3 主芯片** | ≥8 脚芯片 / 晶振 / `anchor=true` | 保持种子位、冻结(**工具不做主芯片 floorplan——种子由 agent 给**)|
| **T4 卫星** | 去耦/上下拉/LED/按键 | 螺旋合法化,**net-aware 吸到搭档芯片**;不冲突的保持原位(不扰手调)|

### edge role —— 边缘件的**三种**边语义
块 `placement.<ref>.edge` 与 S0 spec 的 `interfaces[].facing` 声明边缘件的**边角色**,
工具据此分流(`edgeRoleOf`):
- **`user-facing`**:USB / SD / 螺钉端子 / 排针——用户插拔的外部 I/O,外壳要开孔。**≥2 件时
  分组到同一条共享边、沿边居中紧凑排布**;共享边由 **net-aware** 选(搭档芯片所在边),
  外部 I/O 聚一处又不拉长网。diag 标 `:grouped`。
- **`any`**:RF 天线 / 无线模组——必须在**某条**边(缩短天线走线),但哪条都行 → 保持各自最近边。
- **`internal`**(#168 新增):只在**箱内**连线的连接器——备份电池座 / 板间排针 / 内部排线口。
  它**不需要**外壳开孔,因此**不该占板外沿**:外沿是稀缺资源,应该留给真要出线的对外口;
  内部件占了外沿会挤掉对外口的可达边,而且电芯辫线还得从边上绕回箱内。
  证据来自 box-v2 rev-a(4 层车载盒子,166 器件):`J1 = PH2.0-3P` 是接**箱内**电芯的备份
  锂电池座(`J1.1=VBATT / J1.2=GND / J1.3=TS_NTC`),却和车辆端子、Type-C 一起挤在底边外沿。
  判据落成 `pcb check` 的 `internal-on-edge` 规则,并作为 `pcb layout-score` 的 `edge-io` 维输入。

**语义来源与置信度**(三层,冲突时越具体越优先):

| 来源 | 表达 | 冲突时 | finding 档 |
|---|---|---|---|
| **S0 spec**(板级决定) | `interfaces[].facing` / `internal: true` + `ref` 钉位号 | **最高**——这块板的具体决定 | WARN |
| **块库**(类别通用知识) | `placement.<ROLE>.edge` | 次之——器件类别的一般经验 | WARN |
| **启发式**(兜底推定) | 网络不含对外语义网 + wire-to-board 类封装 → 推定 internal | 最低 | **INFO** |

启发式命中只报 INFO 是刻意的:推定错了不该像显式标注那样理直气壮地拦人。

匹配:优先读块 hint(独特 designator 前缀 JP/SW/LED/ANT),通用前缀 J*/U* 走 device-name
regex 兜底(regex 是块数据的镜像)。**注意 `PlacementIndex.ByRefPrefix` 明确跳过 <2 字母
前缀**,所以 `J1` 这类通用位号**永远拿不到块数据**——而 internal 判定的主要目标恰恰是它们,
这就是为什么 `internal` 必须能从 S0 spec 进来。**仍不解析自由文本 `orientation`**——那要
`blocks show` 摊给用户。

### 插头护套包络(plug envelope)
连接器**插头**(而非 PCB 上的母座)的外壳宽度。母座 footprint 不重叠 ≠ 插头插得进去:
Type-C 粗线插头的护套明显宽于母座本体(母座 ~9mm,护套 ~12-13mm),两个口挨太近时插头
物理打架、手指也捏不进去。这是 `layout-lint` 的 overlap 与 `pcb check` 既有规则都抓不到
的——它们只看 footprint/courtyard,不看插头三维包络。

几何里**根本不存在**这个量(PCB 只有铜箔和渲染 bbox,3D 模型也不给尺寸),只能查表:
`internal/blocks/data/_plug_envelope.json`(按 device-name 子串匹配,与 `openings` 同范式)。
查不到时回落到 bbox 宽 + 余量并在 finding 里标 `plug-width=fallback`——**估算值必须自曝**,
否则用户会把一个瞎猜的宽度当实测。判据落成 `connector-plug-clearance` 规则。

### 装配包络间距(tidy envelope gap)
`pcb tidy` 的判据：器件**完整渲染包络**(含丝印外框与位号，非 IPC courtyard)在同装配面上
至少相隔 gap(默认 20mil = 0.5mm，assembly profile 的 min-gap 更大时取大)。它与 `layout-lint`
的焊盘级 overlap/tight 是两把尺：后者证明可制造，前者是观感与焊接余量。tidy 只修这把尺上的
冲突(最小推开 + 沿同网邻居收紧)，结果再用 lint 纯核复算，不得新增 blocking；lint 判为
有意堆叠(altFit)或连接器壳下垫件的成对关系豁免。

### 布局质量的可计算维度(layout dimensions)—— #167

「好布局」不是玄学。审一块外包交付的 box-v2 布局(166 器件 / 4 层 / 4G+GNSS 双 RF)时,
它肉眼「赏心悦目」的地方拆开看**全是能从几何 + 网表算出来的属性**。`pcb layout-score`
把它们拆成九个各自 0-100 的维度:

| 维度 id | 测什么 | 数据来源 |
|---|---|---|
| `partition` | 功能分区不串:模块 bbox 互不交错、内部紧凑 | spec modules[] 或信号网连通度聚类 |
| `flow-order` | 信号流向单调(电源→数字→RF→天线) | spec `flow` + 模块质心沿轴的 Kendall-tau |
| `edge-io` | 对外口聚一条边、开口朝外;内部件不占外沿 | 板框 + `facing` + 插头护套表 |
| `protection` | 保护件贴端子(fuse/TVS/ESD)、去耦贴 IC | 同网 pad 最近距离 |
| `tidy` | 齐整:落格 / 朝向一致 / 位号同侧 / 字号统一 | 器件 rotation + anchor + 丝印(#153)|
| `compact` | 紧凑不真撞:板面利用率 | bbox 面积 / 板框面积 |
| `rf` | RF 馈线短 + keepout 全层 | 天线同网 pad 距离 |
| `routable` | 可布性:ratsnest 交叉**密度** | 复用 `layout-lint` 的 MST 交叉 |
| `clearance` | 装配间距:tight pair + 手焊通道 | 复用 `layout-lint` 的间距/#99 |

三条设计约定(违反了这套度量就不可信):

1. **「没测」≠「测了满分」。** 数据或意图缺失的维标 `skipped`,**不参与加权**且必须给出
   原因。默认给满分会让第 5 点的校准判据失效——一块什么都没测的板会拿满分。
2. **硬错不抹平分数。** 跨网短路 / 器件重叠 / 出板框进独立的 `blocking` 列表一票否决,
   不进加权。旧 `layout-lint` 一处重叠就把分数打成 0,其余维度的差异全被抹平,
   看不出布局到底好在哪差在哪——这正是要拆多维的直接动机。
3. **计数与判定同源。** `verdict` 只从 `blocking` 数和 `overall` 推,单一产出点。
   聚合类命令在这里踩过「0 个阻塞项却 FAIL」的判读陷阱。

**归因是一等产出**:每维要给出「是哪几个器件拉低了它」及各自扣分,这是打分驱动精修环的
梯度来源。只给分数不给归因的维等于没做——你知道 62 分,但不知道该动谁。

**校准闭环(第 5 点)**:拿一块公认的好板跑分,它就该得高分;**某维在好板上得低分 → 是度量
错了,回去改度量,不是改板**。好板 dump(`pcb dump`)进 fixture 做回归:度量改了 / 规则加了,
好板一跑分数不该掉。权重表(`defaultDimensionWeights`)是**待校准初值**,不是真理。

落地在 `internal/app/testdata/boards/`(约定与「怎么加一块真板」见该目录 README),
`make layout-calibrate` 跑,全离线。两条补充判据:

- **参考板必须配一块负对照。** 只断言「好板得高分」时,一个退化成恒返 100 的度量照样全绿。
  负对照 = 同一块板逐维注入一个缺陷,断言九维**全部**掉到 100 以下——它守的是「度量还
  醒着」,正对照守的是「度量不吵」,缺一不可。
- **断言是阈值型不是精确值。** 度量本来就是要被校准的;冻结精确分数会让权重一动就得重刷
  全部 golden,于是没人再敢动权重,恰好把这个闭环锁死。
- **合成板只能验自洽性,校准必须用真板。** 照着判据手工摆出来的板拿满分是同义反复,
  它证明不了拐点定在 0.20 还是 0.15。当前 fixture 全是合成板,这是范围声明不是成绩。

### partner chip(搭档芯片)
一个连接器/卫星**电气驱动的那颗固定主芯片**(经共享 local 网)。net-aware 布局的目标点:
卫星吸到它、连接器组贴它所在的边。工具里用 `mainNetPads`(net→主芯片焊盘)+ `nearestPad` 找。

### 原理图侧的刚体:虚拟组(L1)与功能电路(L2)—— 用户定义,2026-08-15

<a id="原理图侧的刚体虚拟组-l1-与功能电路-l2--用户定义2026-08-15"></a>

以下是旧图维护的历史概念，不是当前生成许可。代码中的 clusters、持久 group 与导线
连通分量并不必然相同；现行功能所有权以显式 zone 核心/成员为准。
旧图存在“芯片与外围靠标签分离”可作为原始观测保存，不能把它当成新目标布局的合格基准。
新求解须遵守真实直连和外围跟随约束；物理连通分量不足以替代功能所有权或完整区内求解。

**L1 虚拟组 = 导线连通分量。** 被**真实导线**连在一起的一切算一个组:器件本体 + 桩线 +
marker(netflag/netport)+ 它们的文字带。**只靠网络标签同名相连的不算连在一起** ——
那是两个独立的 L1 组(去耦电容与它的芯片、跨页同名网,都是分开的)。

**L2 功能电路 = 若干 L1 组按功能聚合**(芯片 + 它靠网络标签联系的外围)。块实例天然是一个
L2。对更上层(区/页)它同样是一个刚体。

**两层同一条铁律:组的体积 = 它所有元素的并集;同层的组之间不许重叠。**

用户原话:「虚拟组是左右连线在一起的算一个虚拟组,只要分开没有链接都是一个独立的虚拟组;
芯片+外围没链接的电路(网络标签分开的也算)构成功能电路,也算一个大的虚拟组概念。」

为什么这个定义是对的:**导线连通分量是唯一"挪一个必须一起挪"的单位** —— 拆开它就要删线
重连(会踩「相邻共线导线自动合并 → 串网」),而 L2 之间只有标签关系,整体平移不动电气。
所以 L1 是刚体的**物理**边界,L2 是刚体的**语义**边界。

与代码现状的错位(修之前的实情):`sch group` 的持久虚拟组是**按块实例**分的(一个块 = 一个组),
既不是 L1 也不完全是 L2;而块内布局判占地只算**器件本体**,marker 完全不在占地里。于是
`layout-lint` 默认排除全部非 part 图元,一直报 0 overlap —— 判据本身看不见这一整类问题。
实测(ceshi,单块 ch340c):按 L1 口径 6 个组、**2 对整块重叠**(U3 的 marker 域把贴在它
电源脚上的 C7、C8 整个罩住),且 J1+D1 那个组左沿到 x=−26,**已经探出图纸**。

---

## 三、块(block)—— 本项目定义的一等功能概念

### 块是什么
**块 = 一段已在真板上端到端验证过的「外围功能子电路」,作为可复用单元。**(CH340 USB 转串口、
ESP32 双三极管自动下载、SY8089 buck、RS-485、GNSS 前端、microSD…)。不是零散的器件、也不是
一整块板,而是**功能粒度**的电路积木——「点灯」「USB 烧录」「5V→3V3」各是一个块。

**当前定位**:blocks 是拓扑配方(`parts/internal_nets/ports`)加设计知识，已有 `sch block-apply`
实例化能力；不等于普通 zone 必须先注册块。复用看 verification/就绪证据，不能把
“JSON 中有字段”理解成“工具已执行该约束”，更不能把单个块成功当整页布局或现场验收通过。

### 三层库(器件 → 块 → 流程)
- **器件层** `standard-parts.json`:role → LCSC/UUID,选型单一源。
- **块层** `internal/blocks/data/*.json`:把器件按功能组成子电路 + 携带多维放置/信号/丝印知识。
- **流程层** design-flow(S0–S6/P0–P10):把块编排进整板流程。
块 `parts.<role>` 指回器件层、`block` 引用被流程层的 S0 方案书 module 引用——三层串起来。

### `verification` 证据(块的分项可信判据)

`schema_version: 2` 起将验证拆成 `schematic`、`component_selection`、`pcb_drc`、`bringup`
四个独立阶段,每阶段记录 `status` + evidence/issues。只有四项均为 `passed` 且显式
`production_ready: true` 才显示 `ready`;原理图拓扑通过但尚未投产就绪时显示 `verified`,不能把
"拓扑可复用"误读为"选型和实板均可靠"。

迁移期间保留 legacy `validated` 字符串兼容旧块;一旦 block 存在结构化 `verification`,它就优先决定
状态。新贡献不得只依赖非空字符串声明 ready。拓扑证据允许免去重复推导,但跨块边界仍需核实;
器件选型、PCB 和 bring-up 是否可信必须分别读取对应 stage。

机器约束由 `internal/blocks/data/_block.schema.json` 和 `go test ./internal/blocks/` 共同执行:前者约束
稳定字段类型/必填项/枚举,后者检查 standard-parts 外键及 role/port/internal_nets 引用闭合。

### 消费与贡献
- **消费**:`easyeda blocks ls/show/search`(go:embed 进二进制,**离线、无需 daemon/窗口**);手工接任何
  已知外围**前先查块**(铁律 8)。
- **贡献**:手接并端到端验证过的新外围可回流入库,但优先保持核心 manifest 简洁；只有已有或即将实现的
  消费器需要某项约束时才新增结构字段,解释、经验和项目复盘留作文档内容。
  朝向/贴边/间距等改进若已有确定性消费者,沉淀成声明式数据；否则先作为手册说明,不为未来猜测提前扩 schema。

### 块数据模型(多维 map)

`internal/blocks/data/*.json` 是块拓扑的声明式来源,同时暂存部分设计说明。下表必须区分“工具已消费”与
“仅供 Agent/人工阅读”;未消费字段不是机械保证:

| 字段 | 内容 | 谁消费 |
|---|---|---|
| `parts.<role>` | role → `standard-parts.json` 的 LCSC/UUID | Agent/人工选型入口；仍按 verification、供应状态和项目适用性判断 |
| `internal_nets` / `ports` | 块内网表 + 边界端口(功能名) | 原理图实例化(`verification.schematic=passed` 时复用已证拓扑,仍验跨块重绑)|
| `schematic_layout` | role → `{dx,dy,rotation}` 原理图相对坐标模板(y-UP，`+dy` 向上，5 格对齐，须覆盖全部 role) | `sch block-apply`(模板优先于网格;原点避碰 + 落后 overlap 回读)|
| `placement.<ref>` | `board_edge` / `edge` / `side` / `orientation` / `severity` / `reason` | T2 边缘件(edge 已消费;side/orientation 待补)|
| `openings` | `[{match, local}]` 连接器开口本地方向 | T2 朝向(旋到开口朝板外)|
| `pcb_layout` | `*-adjacency`(去耦/晶振贴脚)/ `rf-keepout` / `ep-*` | T4 贴脚(待消费)/ P4 禁布 / P8 热焊盘 |
| `signals` | 差分对 / 阻抗 / 等长 | P7.0 关键网先行 |
| `silk` | 逐脚标注 | P9 丝印 |

**source-of-truth 分层**:选型 = standard-parts;拓扑 = internal_nets;外部电气事实 = datasheet/官方参考;
板级工艺参数 = 当前项目 stackup/fab profile。blocks 对外部手册多为摘要和引用,不是这些事实的最终来源。

**投资门槛**:在继续扩 schema 或全量迁移前,先用一个简单块完成最小 `sch block-apply` 闭环
(放置→连内部网→绑定 ports→check→实例 manifest)。只有该闭环能稳定减少操作和返工,才继续投入稳定
net ID、全量 verification、provenance 和复杂 PCB constraints；否则保持“简洁 manifest + 手册”。

---

## 器件身份、位号与功能角色

`component.id` 是连接图中的稳定、不透明实例 ID；`component.ref` 是图上显示的
器件位号；`component.role` 是功能角色。三者不能相互推算：不能截取 ID 生成位号，
也不能将 `RF_MCU`、`AUDIO_MODULE` 等功能名称写入位号。旧 ID 即使含有旧位号，
修正显示位号时仍保持该 ID 不变。

正常位号使用器件库默认前缀加数字。前缀取官方 device 的 `property.designator`，
不能凭器件用途猜测端子一定是 `J`；实际库可能使用 `U?`、`CN?` 等前缀。
已有合法数字位号保留原拼写、前导零和声明顺序。只为非标准名称或未编号占位符分配
未占用数字，功能名称保留在 role。原生 `uniqueId` 保持不变，避免影响 PCB 关联。

多单元器件（传统多单元符号）在图上每个单元是独立实例，共享同一位号和 `uniqueId`，
以 `<器件>.<单元>` 形式的 `subPartName` 区分，PCB 上只有一个封装。位号唯一性按器件实例判定：
同一位号的多个实例只有在 `uniqueId` 相同且非空、`subPartName` 互不相同且同属一个器件、
Agent 组件绑定一致、已解析的器件 UUID 不冲突时，才视为同一器件；任一身份缺失或冲突都按重复位号拒绝。
连通性导出把这些单元合成一个 component：`subParts` 记录各单元名称、`primitiveId`、页面和摆放，
`pins[].subPart` 记录引脚归属，component 自身不再有单一 `placement`。各单元引脚号必须互不重复。
跨页单元同样合并。含 `subParts` 的 component 不能经 compose、materialize 或位号计划重新放置或改号，
应保留原实例。

## 四、可信判据(reliable oracles)——判对错只信这些

| 判什么 | ✅ 唯一可信 | ❌ 不可信 |
|---|---|---|
| 网络连通 | `pcb drc` 的 **Connection Error 数**(0=通) | `pcb track-list` 计数(#103:已布线板读 0)|
| 原理图覆盖/布局 | 目标所有权/直连对账 + 实测本体/位号/线/标记/框逐页检查；覆盖不足列未验证 | 单独 layout-lint、同网/同框、高分、截图 |
| PCB 器件覆盖/间距 | `pcb layout-lint` | 截图(stale/blank)|
| 手焊可达 | `layout-lint` 的逐件侧向净空数据（手焊样例通常检查 ≥1 侧 ≥60mil）| 仅看电气 clearance |
| **布局好不好** | `pcb layout-score` 的**逐维分 + 归因**(#167)| 单一总分(掩盖是哪维差)、`skipped` 维当满分 |
| **度量本身对不对** | 好板 fixture 回归:好板必须高分 | 在差板上调参调到"看着顺眼" |
| 批次完成状态 | 参数输入 + 当前对象回读 + 检查结果 + save/reload/readback | 旧 workflow stage、对话中的“已完成” |
| 布线间距 | `pcb drc` 的 **Clearance Error 数** | — |
| 读 mutation 后的状态 | 即时读用于诊断并关注 `staleRisk`；最终证据为 save → `doc reload` → readback | 把 mutation 后第一次读当最终状态 |

---

## 五、已消化 vs 待补(工具消费块数据的进度)

- ✅ **T2 edge 语义**:user-facing 分组 + net-aware 选边(commit 1dbc065 / e94275d)。
- ⬜ **T2 `side`** → 器件贴装层(top/bottom);**`orientation` 自由文本**仍要人读。
- ⬜ **T4 `pcb_layout` adjacency** → 卫星贴脚距离硬约束。
- ⬜ **T3 主芯片信号流 floorplan**:块**不编码**主芯片相对位置 → 板子大小主要由 agent 的种子决定,
  这是「偏散板」的更大根因(见 [e2e-automation-acceptance.md](./e2e-automation-acceptance.md) §5)。
- ⬜ **末端 headless 干净布线**:route-short 稀疏板启发式,非平凡板需 tier② 原生自动布线。

### 4 层叠层规格(客户确认 2026-07-13)= GND 主导
- **L1 顶层**:信号 + **GND 铺铜**(首层) · **L2 Inner1**:**GND 内电层 PLANE** · **L3 Inner2**:信号层**主走电源**(3V3+5V 埋这层) · **L4 底层**:信号 + **GND 铺铜**(尾层)。
- GND 在 顶/内层1/底 三层,电源(3V3+5V)埋内层2。**必须一次 `power-planes` 在干净板上做对**——**别反复 pour/翻层**:实测反复操作会累积 netless 死铜(挡顶层铺铜填充)+ 把 PLANE 绑定 pour-rebuild 降级成 netless@L1(L15 绑不上),把板子搞脏。CLI **无 via-create**:电源缝合过孔靠 `power-planes`(plane 网)或 `route-short --route-power`(信号层电源,会打缝合过孔,但顺带画冗余走线)。

### Type-C 端子突出板框(P3 一次做对)
受体连接器(USB-C / DC jack)mating 面**突出板框 ~0.5–1mm**(焊盘留板内,板框在端子正下方内缩让位)——P3 定板框时做,别等布线后再改(返工)。见 `pcb-layout-conventions.md §2.2`。

### 布线排序铁律(2026-07-13 实测踩过)
- **布线顺序由板级约束决定**(P7.0):使用整板自动布线、且次级电源轨分散时，应先布好并锁定
  电源骨干，避免信号占满通道。关键网需要严格 TOP/0 via、并采用逐模块参数化布线时，可先
  预留电源通道，依次完成关键信号、相邻短线和普通信号，再落电源主干与支路；每批都要检查
  后续电源和 GND 回流仍有连续空间。两种顺序都不能把电源空间推迟到最后才考虑。
- **散布电源轨走信号层铺铜,不穿细线**:8 个散布 5V 焊盘无法用细线干净连;焊盘在顶层就**顶层铺一片 net-bound pour** 直连(`pour-fit --net 5V --layer 1`)。**同层多网 pour 靠优先级**:顶层 GND pour 优先级高会把 5V 挤没 → **删掉/降低竞争的 GND 顶层 pour** 让 5V 独占该层(「2 层接地」由 GND 内电层 + 底层 GND pour 兜)。
- **tier② 原生自动布线** 布信号:route-short 84 clearance 的板,原生路由器 Track-to-Track 降到个位数(推挤/撕绕/规则原生一致);前提=P7.0 关键网/电源先布并 `track-lock`,对话框选「保留 + 只顶底层 + 忽略已在平面的电源网」。
- **孤立铜清理**:被 `track-lock --all` 锁住的残留短轨桩 rip 不掉 → 先 `track-lock --net X --unlock` 再 `rip-up --net X`。
- **锁定只改锁位**:`pcb.track.lock` 先用 `toAsync()+reset()` 取精确几何,再把精确字段与 `primitiveLock` 一起传给 `pcb_Primitive*.modify`,不用 `setState+done()` 全量回写,也不只传锁位;现场确认宿主会把未指定几何按 0.1 mil 写回(`24.0199/12.01 → 24/12`,#403)。无精确预读时拒绝写锁。精确读用 `toAsync()+reset()`;`pcb via-list` 默认精确,`--fast` 才是显示值;`pcb dump --include-copper` 也请求精确几何;已取整的孔用 `pcb via-modify` 修复。
## 芯片功能 Zone（原理图计算层）

功能 zone 是一个已确认功能核心（芯片、接口或晶振等）与其专属外围的布局所有权边界，不是 Lib 库资产，
也不是 PCB zone。每个独立核心对应一个 zone，器件只属于一个 zone；共享外围必须明确归属
或作为独立功能区的核心，不能通过共同 GND/VCC 自动并区。计算输入显式列出成员，
保留完整引脚、网络和 NC；区内求解，区间由 compose 排版并生成独立框。
引脚对齐指外围接线端点到宿主引脚出线轴的垂距，不等于器件中心对齐。

**Zone 归属复核提示**是基于源引脚网络和显式 attachment 的启发式诊断，不是新的
ownership 权威。`sch zone-review` 提示多个多引脚器件、排除声明的电源/地后不与核心
相连的子图，以及仅靠声明电源/地建立的 attachment。AI 根据器件功能与设计证据决定
保留或修改源 JSON，再重算。提示不自动拆区、不改变网络，也不证明真实导线已连接。
未命中规则不等于功能归属正确；位号、坐标和网名拼写不参与这些规则。

### 两层布局与统一间距

局部层只处理一个 zone 的局部坐标、连接和可见占位；核心固定，失败时允许回退和移动
本区已放外围，重算线路，不能修改其他 zone 的内部数据。外层只处理完整 zone 矩形的位置：
内部尺寸不变可复用旧位置，尺寸变化才需要重排矩形；重排不改变其他区的内部几何。
跨 zone 信号通过已声明的命名端口连接；若要求跨区实体连线，则还需要跨区路由与通道占位，
不能假定矩形不碰撞就意味着跨区线路也合法。

统一间距 `spacing` 是框呈现约束，不是引脚 pitch 或电气净距。启用时同源派生 zone 内边距、
zone 间净距和页边净距；相邻框只加一次间距，笔画半宽另计。zone 框必须包含器件、引脚、
线路、标记、位号、自由文字和标题的必检包络，排除非位号器件属性文字。
原生测量与估计占位分别保留来源；缺失必检文字或图纸内框
不能写成实测完整。A4 可放置区域是内框内缩后的区域减去图签等禁放区，不只是宽高或面积。

局部回退是有限候选搜索，不是最优性证明。失败或预算耗尽不给完整效果；输出同一份
经过连接/几何校验的目标数据，固定渲染器只转译，不重新摆件或补线。

### 无边界通道布局

`layoutMode:"unbounded"`（CLI `layout-plan --unbounded`）选择展开式局部布局：保留实测
姿态与功能归属，器件分列，每网分配独立通道，以较大图幅换取少量位置尝试。它不限制
区域或纸张宽高；框按完整结果生成，直接 `layout-render` 可查看无纸张预览。仍有有限
计算预算，不承诺任意输入必定可解、紧凑或美观；无法通过电气与几何校验时不输出布局。
默认省略该设置仍使用原局部搜索；无边界模式不同时进行旋转优化。
`layout-plan --lib` 将既有 Lib canonical 数据适配到相同的局部求解层，保留各模块的
连接策略和归属，输出多区结果；纸张组合仍是独立步骤，不伪造更大的实测纸张。

**无图框 Compose** 指目标页实际不存在 sheet 图元时的写入方式。源数据显式声明
`paperless:true`，组合器按完整模块内容生成一个虚拟校验包络，默认沿功能顺序排成一行；
可用 `paperlessRowBreaks` 指定换行索引，将完整模块按顺序排成多行；
它不在宿主创建纸张，也不把虚拟包络称为实测纸张。写前回读要求目标页确实为 0 个
sheet，写后仍逐项核对器件身份、线树和 NC。完全未接线的已绑定器件可直接保留实例
并接线；已有图面使用同一个受保护的显式 drawing-only 删除及剩余 inventory 核对，不能借
未接线条件清除已有导线。无图框时严格纸张边界检查不适用，其余电气
与几何检查照常执行。

**保留实例的连接修改** 由 `compose --preserve-instances --connectivity-edits` 单独表达。
逐脚审计文件绑定完整原始回读与 Compose 源的字节哈希，只授权精确列出的网络/NC 差分；
它不豁免同页、完整器件集合、库身份、原生实例属性、pinName 与引脚身份守卫。漏列、冗余或
错误旧值拒绝编译；旧 NC 的解除与新 NC 的设置后先回读，再创建导线。普通保全模式仍只改布局。

原理图允许导线内部的 X 形相交，不产生连接点；不同网的端点接触、T 接触、共线重叠
仍拒绝。符号本体、位号、引脚出口也仍需避让。直连指真实导线路径，可有转折与交叉，
不表示必须一条直线。此规则适用于两种布局模式，不是 PCB 走线净距规则。

### 网络标签布局

用户明确不要求器件间实体直连时，可选择 `layoutMode:"net-labels"` / `--net-labels`。
该模式保留同一电气网表、器件与引脚、核心/外围归属和实测姿态；各器件独立标注同名
网络，标签通过真实短引线连接引脚，器件按完整可见包络排成行列，不设纸张尺寸上限。
它明确替代本次绘图的 direct/attachment 实体连线路径要求，原始源数据不改写，结果和
报告记录此模式；不能称为“原实体线树保留”。attachment 的引脚引用与同网条件仍校验。
默认模式不变；不得在普通搜索失败时擅自切换到标签布局。标签/符号/位号/引脚出口
碰撞、NC 和异网接触继续检查，密集引脚的命名仍有有限预算，不保证任意符号可解。

### 功能子电路拆区与排版关联

拥挤区可显式拆出完整子电路：核心与专属外围一起迁入新 zone，保留唯一组件归属、
引脚、网络和 NC；不是仅按器件数量分组，也不要求子电路能够脱离主控独立工作。
跨区信号须明确改用 module_port 绘图策略，区内仍优先直接连接。此次接口不自动识别或拆分功能。
拆分后比较包含新标题、端口和内边距的总框面积、线长及最终页数，不能只报告母区缩小。

`zones[].placement:{samePageAs,preferAdjacent}` 表达原理图页层的排版关联：
samePageAs 引用另一现有 zone，是可传递的硬同页约束，不是器件所有权或嵌套父区；
preferAdjacent 为可选软偏好，只针对所引用的区，在合法位置中优先缩小两框距离。
引用缺失、自引用或只有偏好却没有同页目标应拒绝。放不下时不得静默拆散同页集合；
有界搜索失败不能冒充几何无解。同页关联与下述阅读流正交，不能为相邻偏好打乱阅读流。
关联只影响完整矩形的页号与位置，不改变区内几何，也不把原理图间距转换为 PCB 间距。
晶振等敏感子电路的 PCB 物理贴近约束仍须独立遵循器件设计指南。

### Zone 的 Z 型阅读流

纸张层的 `sheet.flow:"z"` 表示行式矩形排版：从左上开始，同行从左到右且顶部对齐；
放不下时回到左侧，按该行最高框加固定净距推进下一行。短框保持自己的高度，
不在短框下方回填后续 Zone，也不回填已结束页面。Z 型不是蛇形（第二行不会反向）。
Zone 数组是功能阅读顺序，不按面积偷偷排序。同页连通集合按最早成员的位置聚拢，
集合内保持输入顺序并整体换页；软相邻不能越过硬同页、纸边、图签、净距及阅读流约束。
这是 `layout-sheet-plan` 的默认流；`sheet.flow:"compact"` 显式使用旧自由装箱进行比较。
改变阅读流属于页层约束变化，即使旧坐标不碰撞，也必须重新验证/排版；区内几何不变。
Z 型优先可读顺序，不承诺最少页数；纸张和框内留白不能为迁就页数而被缩小。

### Zone 的有限形态候选

形态候选是同一 Zone、同一器件与引脚连接的另一份完整合法局部几何，不是新 Zone 或新电路。
显式 `optimization` 启用有限优化；`components[].allowedRotations` 声明允许的绝对正交存储角度，
省略时保留实测姿态，核心锁定，不自动镜像。旋转须同步引脚、包围盒与文字占位并重新布线。
原来同一物理导线岛内的引脚不得拆为多个同名标签岛；网络名相同不等于保留了直接连线。
最多保留 4 个候选（含原合法方案），用稳定 ID 标识；宽、高、面积、线长均由完整可见几何计算。
优化失败或额度用尽保留已验证候选；首次布局未成功仍失败，不伪造保底布局。
纸张层校验候选的组件/引脚/网络/NC 及刚体尺寸一致，只在候选之间选择并平移；
仍遵守 Z 阅读流和同页集合，不缩放符号、不现场拼接不同候选的导线。候选搜索有界，不保证最优页数。

### 已选页的固定 Apply 转换

已选页是纸张规划器输出的一整份几何权威数据，不是再次排版的请求。
`compose --layout-page` 将它与同页 canonical 身份/连接、局部模块几何及新鲜现场证据绑定，
验证一致后只作局部到纸张的刚体平移；spacing、框、标题和 sheetPosition 原样保留。
坐标、引脚、线路及文字占位一起转换，不能混用候选或退回默认间距重新排版。
固定转换不等于现场已同步：仍执行原受保护队列、接线前实测和最终回读；
纸张估计保持估计来源，也不提供跨页迁移事务。

端口的**占位长度**是符号本体加外置网名的轴向长度，不是引线长度。错长预算按该占位
归一化，不以最短引线作为分母强行平衡长短。包络按朝向取本体与文字的并集，不镜像扩边。
**命名点瘦身**是在同一真实线树上更换端口接出引脚/方向，不拆网、不改元件姿态；
共享端点或 T 接合法，命名引线重复覆盖已有导线则应改接出点。
内容包络变小不保证含标题的框面积同比变小，更不等于 A4 已放得下；最终仍由实测纸张的
compose 排版验证。固定预览需显示端口占位和真实接点，不能把绘图简化误当成布局压缩。

## V4 宿主与新数据模型

EasyEDA Pro 产品版本、扩展 API 引擎版本和 easyeda-agent 发布版本是三个独立概念。
项目主线宿主从 2026-09-21 起为 EasyEDA Pro V4；`extension.json` 的 `engines.eda: ~3.2.0`
仍是官方扩展 API 引擎约束，不应随产品版本机械改成 4.x。`easyeda health` 分别报告宿主兼容性
和 CLI/daemon/Connector 一致性，两者都不代替对象级回读。

V4 的多符号、多器件、多封装是“一个逻辑库记录关联多个可选实现”的变体模型，不等同于
传统多单元符号的 `subPartName`。canonical schema 没有显式 variant ID、选择规则与映射时，
必须在写入前拒绝，不能取数组第一项。引脚 `otherProperty`、逐层 pad stack、槽孔形状和 3D body
属于对象保真字段；读不到时标为不完整，不能以基础坐标/网络相同代替。

V4 自定义位号是项目级格式策略，不再等同于固定的“字母前缀+数字”。canonical Document 可用
`designatorPolicy:{mode:"custom",pattern:"^...$"}` 声明一个锚定 RE2 格式；工具只验证和原样保留，
不猜编辑器内部的递增规则。省略策略仍使用 classic 规则，历史功能名必须先迁入 role 再分配编号。

### 晶振相对定位的有限搜索

`crystal-guard` 的横移原点来自 owner 与晶振信号焊盘对的中点；离开 owner 的距离从实测
成员包络与指定 gap 起算。`search.crystalOffsets` 把有界网格、障碍边界与焊盘对齐事件组合
成有限候选。边界包围框只产生搜索种子，最终铜仍需精确几何检查；某个有限搜索集零候选不构成
全局不可行证明。完整 bundle（外部信号、护环、禁铺、过孔）必须在每个位置重新生成，器件位置
合法不能代替铜合法。字段与失败处理由公开 Skill 的 PCB 布线 reference 维护。

### 晶振保护的三种边界

敏感禁铺轮廓覆盖成员和完整 OSC 信号 stroke；GND 护环围绕晶振与电容，保留真实信号
入口；外围孔围栏是闭合的 via-center 轮廓，按周长核验节距。三者不能统一替换为包含
MCU 端点的大矩形。外部信号伸出局部围栏不等于漏掉信号禁铺保护。障碍感知搜索允许
轮廓曲折，但不能进入成员敏感包络、自交或静默删除不合法孔。几何轮廓不证明接地，
完整候选及实际回读仍分别检查每段护环、局部地焊盘与地锚点的真实铜连通。

## 原生复用块库（CBB）

官方 `lib_Cbb` 的复用块资产包含板、原理图及可选块符号；它与工具的参数化电路块
（`sch block-apply`）分属不同模型。`lib cbb search/get` 仅通过官方 beta 接口读取资产身份
和变体，不打开库工程或放置。块实例的引脚不一定出现在普通器件网表中，未解析不能解释为 NC。

### 受控 CBB 样件

测试资产用 `EA_AGENT__` 命名空间及创建回包三元组标识，创建只写一次、未知状态不自动重试。
工程级 CBB 打开会替换当前工程，必须显式声明切换、保存所有文档并核对切换前后身份。
原生模块符号必须由官方 CBB 接口与 `cbbUuid` 证明，不能以普通自建符号模拟后声称现场通过。
