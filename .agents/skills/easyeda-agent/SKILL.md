---
name: easyeda-agent
description: "通过本地 easyeda CLI、daemon 和连接器操作嘉立创EDA专业版（EasyEDA Pro）：依据需求与真实器件数据设计原理图、布局布线 PCB，并回读连接、几何、DRC 与保存结果。适用于已有工程操作及参数化电路设计。"
license: MIT
metadata:
  author: zhoushoujianwork
  version: "1.28.0"
  homepage: "https://github.com/zhoushoujianwork/easyeda-agent"
---

# EasyEDA Agent

用本地 `easyeda` CLI、daemon 和连接器调用 EasyEDA Pro 官方 `eda.*` 接口。
依据需求与器件资料独立设计；有合适样例时复用参数结构和已验证方法。
模型可选择器件、功能划分及几何生成方法；执行与验收遵守同一数据契约。

## 宿主与工具发现

- 已提供工程 MCP 时，优先使用宿主当前列出的工具和审批流程。不要同时启动第二套服务。
- 原生插件安装目录有 `../../scripts/runner.mjs`（相对本文件）。没有工程 MCP 时，用 Node 执行这个脚本，先 `status` 看版本和工具，再 `probe` 核对绑定。用 `stage schematic` 等取当前 CLI 配套的阶段索引，按需读正文。调用方式为 `node <脚本> <工具名> '<JSON>'`，例如 `project_context`、`schematic_read`，文档 UUID 取自本次回读。工具参数见 `easyeda plugin catalog`。脚本只读，Hook 回读只证明连接，不代表操作成功。
- EdaDesk 内仅使用已绑定的端口、工程、窗口及工具包。绑定缺失、版本不符或断线时停止，重连后新建终端。写入回到宿主审批，不切换到全局 CLI。普通独立 Skill 安装继续按下文调用 CLI。

## 工作循环

1. 明确供电、接口、机械与装配约束；已有授权内自主完成常规取舍，只澄清影响目标的缺失信息。
2. 现场读写前用 `easyeda health` 确认用户已打开的内置浏览器 Web EDA、工程和文档。
   daemon 不可达、`windows` 为空或窗口与目标不符时，按[冷启动与目标窗口](references/environment-setup.md#冷启动与目标窗口)
   请用户打开目标工程和文档并有界回读；不由 Agent 拉起或切换桌面版，不用 GUI 兜底。
   宿主要求 V4；连接或版本异常按[环境配置](references/environment-setup.md)处理。
3. 保留原始快照，核实真实库身份、完整引脚、网络、NC、几何与规则；未知不能当作空或 NC。
4. 在源副本中明确连接、核心外围归属、单位与约束，生成候选并检查和预览。
   求解器、样例或模型生成的数据均须满足[数据契约](references/schematic-data.md#数据驱动架构基准)；不强制某个求解器。
   有新任务时可先按[设计记忆](references/design-memory.md)离线检索模块/决策单元；没有匹配（`no-match`）或
   `incompatible` 时照常生成，`guidance` 只是参考，不能替代真实连接、几何、保存重载与回读证据。
5. 宿主提供 project_context、component_search、component_resolve（名称可带宿主前缀）时直接按工具参数读取工程、一次批量查候选、按 uuid 与 libraryUuid 核实。只重试失败项，缺失引脚保持未知。原理图用 schematic_read 按需读器件和网络，用 schematic_check 检查，传活动页 documentUuid。续页用 nextOffset 和 nextSnapshot，网表未知时不能推断悬空或通过。PCB 丝印优先用 pcb_silk_read 读可见位号，再用 pcb_silk_plan 按 1–20 项批量预检。调整需原 ID、原层和原文，新增不传 ID。宿主获准提交后核对逐项回读，再查焊盘和外框间距，失败先重读，不重放。已有精确库身份、位号和坐标时可用 schematic_plan 预检当前页放置，获准执行后用 design_verify 核实。计划本身不授权写入。已覆盖的读取不用查帮助。有 command_guide 时把本步需要的命令路径一次传入 commands（最多 8 条），先读 flags 和 subcommands，不逐条查帮助。schematic_check 的 electrical 只覆盖电气，交付还须核实宿主 delivery 或执行 sch check --json 按 findings 处理图面问题。未覆盖的接口用当前 `--help` / `easyeda actions` 核对接口，从新鲜快照生成计划，支持 dry-run 时先检查。
   仅经 Cobra 子命令、typed action 或 `easyeda apply` 写入；同一窗口的调用串行执行。
   手写 playbook 的字段、`$.` 断言/捕获路径与判定式写法见 `easyeda sch apply --help`，先 `--dry-run` 校验。
6. 操作后检查宿主弹窗/进度阻塞，按[恢复流程](references/environment-setup.md#宿主弹窗与进度阻塞)处理；CLI 成功不等于界面无阻塞。
   回读身份、逐脚连接和实际几何，与目标对账。部分成功、超时或 stale ID 时先回读，再修源并重算。
7. 稳定检查点显式保存；最终完成 `save → doc reload → fresh readback/render`。
   必须返回布尔 `saved:true`；`saved:false`、缺失或其他类型均为失败，外层 `ok:true` 和 autosave 不替代保存证据。
8. 交付具体结果、证据与未覆盖项；检查、评分、版本或旧 `workflow/stage` 状态不作为普通动作许可。

## 设计与执行边界

- 工程编辑、保存、重载和验证使用 typed 接口，不用 GUI 或 `debug.exec_js` 绕过缺失设计接口；
  已有授权操作引起的宿主确认/取消弹窗可按恢复流程处理，不能扩展为画布或属性面板编辑。
  接口缺失或宿主持续加载、对象不可读时停止依赖写入，保留输入与错误，标 `unsupported/incomplete`，先修工具验证。
- 原始观测不可改写；改源数据后重新生成受保护队列，不手改队列、SVG 或回读来掩盖差异。
- 库中的相近型号须核对引脚和封装后复用；多变体未支持选择时拒绝，不默认取第一项。
- 原理图用 raw、y 向上、5 raw 网格；PCB 命令通常用 mil。明确原点、anchor 与 bbox 语义。
- 保留全部物理脚与明确 NC。`netAmbiguous:true` 表示歧义，不能转成未连接；标记通过非零导线接脚。
  同名网络、同框或高分不能代替要求的外围实际直连；功能归属与网名分别核验（`sch check` 按已登记模块报 `peripheral-not-direct`，严格门禁失败）。
- 位号参与碰撞与入框检查；其余属性保留原值，最终导图仍须检查全部可见文字，不能由零碰撞推断无叠字。
- PCB 按真实机械、回流与器件要求安排布局；采集缺测不等于空，检查须说明几何与铜的覆盖范围。
  自检前先 `pcb tidy` 审方案后 `--apply`，把包络重叠和不足 0.5mm 焊接间距的器件推开并收紧松散小件。
  完成前按[布局规则](references/pcb-layout.md)通过连续两轮自检，第二轮包含保存重载和新回读；修复后重来。
  完成后展示最新回读版本的布局复核包，再按下条写入授权进入整板布线。
- 布线顺序是硬性的：先声明差分对，细间距主控先 fanout 留出线通道，再布通全部电源干线（不贴 QFN 外围绕圈）并铺 GND（GND 只为电源芯片回流和晶振包地走线，其余靠铺铜+缝合孔），DRC 里不再有电源网未连通后，再布差分对并量 skew，最后补普通信号；
  差分对换两种方法仍不通就标“待处理”继续补信号，一处不通不结束任务
  （见[电源与差分先行](references/pcb-routing.md#电源与差分先行硬性顺序)）。
- 布线是增量的：每轮先 save → reload → DRC 落盘，只补 `Connection Error` 里的网络，只拆点名挡路的网；
  不把整板拆光重来当常规手段（见[增量补线](references/pcb-routing.md#增量补线保留已布好的铜只补剩下的)）。
- 默认由 AI 走线：`pcb route solve`、`route-critical`、`fanout`、逐段走线、过孔与铺铜；**不调用嘉立创官方自动布线**
  （`pcb autoroute`、`import-autoroute`），除非用户在本次需求里明确要求用它（见[AI 走线为默认](references/pcb-routing.md#ai-走线为默认官方自动布线需用户明确要求)）。
  CLI 默认拒绝这两个命令，只有带 `--user-requested "<用户原话>"` 才放行；不要自己编原话。
- 写入授权：用户已给出范围或判定规则（如“完成布线”“删孤立过孔”）时，按新鲜回读筛选目标对象，
  直接提出写入批次，把目标、dry-run 计数和影响写进执行计划与审批理由，不再停下来口头确认。
  宿主提供审批卡或 Auto 模式时，由宿主按原有权限判定该批次；没有宿主审批能力时，整板布线和破坏性操作
  （`pcb clear`、`--include-locked`、批量删除）仍须用户已显式授权该范围，未授权时展示计划并请求授权。
  只有回读无法确定目标对象、需求冲突或须用户取舍时才提问。授权不豁免新鲜回读和写后 `save → reload → readback`。
- 临时隐藏属性只能使用可恢复的 typed 视图接口，保存旧值、恢复并回读；不改属性内容来隐藏问题。
- DRC、连接检查、几何和图面分别说明覆盖事实；原生 `pcb drc` 的 `passed:false` 是失败，SCH 的 INFO 不等于错误。
  离线通过、导出成功或截图不能代替现场持久化、制造或硬件验证。
- 交付终检按同一最终 `save → doc reload` 板版本报告三级风险分级（L1 DRC 通过 / L2 启发式与预仿真风险通过 / L3 可打样建议）。
  固定顺序为 `easyeda pcb drc --json > drc.json`（有违规时非零退出但仍写出文件，先记录退出码，不要用 `&&` 短路）
  `→ easyeda pcb check --json --drc-evidence drc.json`，两步之间不得写入。重开后 10 分钟内完成，有布线检查结果时追加 `--routing-evidence routing.json`；已知断网、地铜切断或相关证据缺失时禁止建议打样。三层必须始终逐行出现；L1 未通过或未验证时
  L2 写“未进入（L1 未通过/未验证）”；出具 L3 时逐字附带“未做完整 SI/PI/热仿真、未做实物验证”。风险分级不改变
  `pcb check` 的 `passed`/`--strict` 语义，详见[写后读取与完成证据](references/design-flow.md#写后读取与完成证据)。
- **每次设计收尾（含失败、阻塞、部分交付）都必须输出完整交付结论块**：三行 L1/L2/L3 +
  `交付置信度`（中文高/中/低）+ `剩余风险清单`。置信度只表示交付结论的证据充分度，不是产品可靠性概率；
  JSON 为顶层 `delivery`（`version:1`，`confidence` + `residualRisks`）。`routing == not_provided` 最高只能为中，
  只有 L3 已出具且 `routing == pass` 才可能为高；阶段证据缺失可再压低并写明原因。清单保留全部 blockers、
  布线非通过项、预仿真 medium/low、DFM WARN/INFO 与 omitted 计数、动态 limitations 及固定边界项
  “未做完整 SI/PI/热仿真、未做实物验证”；分组条目用 `members` 保留成员差异与证据摘要；`accepted-feature`
  不自动豁免，用户接受的风险保留并标注。
  固定模板、真值表与示例见[交付结论](references/delivery-report.md)。

## 阶段入口与收尾

每个阶段先做“进入动作”，结束前做“收尾动作”；缺了就回到本阶段补，不带着欠账进下一阶段。
按用户范围完成设计。原理图以当前电气和图面检查结果为准，不需要整页重排或豁免。
详细命令与判据见[阶段入口与收尾](references/design-flow.md#阶段入口与收尾)。

| 阶段 | 进入先做 | 收尾必做 |
|---|---|---|
| 开工（工程配置） | `health` 核对工程与文档；读规则与叠层 | 规则/叠层按需求设好并回读；网络颜色也属工程配置，PCB 有网络后第一时间做 |
| 原理图 | 活动页快照、真实引脚、网络和图面几何 | 用 schematic_check 的 delivery 和 findings 定位问题，缺完整结果时运行 `sch check --json`。优先局部修正标记重叠、离网引脚、分区框和图签。仅在用户明确要求重排时才规划布局变化 | 改后保存重载，核对引脚网络、图面和原生 DRC。检查未通过时说明剩余问题，禁止凭执行过某个动作判定完成 |
| PCB 布局 | 导入后先电源网着色（`pcb config net-color --role power`，信号保持默认色），再按顺序：板框+圆角 → 螺丝孔 → 原点 → 器件布局 | `pcb layout-lint` 无重叠/出框/短路（有 `pcb tidy` 时先整理），两轮自检，展示复核包 |
| PCB 布线 | 新 dump 作基线；重新确认无器件重叠 | 按优先级：fanout → 电源干线+GND 铺铜 → 差分 → 普通信号；GND 只走电源芯片回流与晶振包地；DRC 落盘无连接错误 |
| 丝印与收尾 | 布线 DRC 已收敛 | 丝印方向/位号/极性（`pcb silk-plan`），重铺铜，`save → reload → DRC/check` 终检，输出 L1/L2/L3 风险分级、交付置信度与剩余风险清单 |

## 按任务读取

只加载当前任务需要的参考；命令参数以当前 CLI help 为准。

应用集成可用 `easyeda skill read --stage requirements|schematic|pcb-init|pcb-layout|pcb-routing|check|enclosure|delivery`
离线取得本入口与对应阶段章节的实际全文、版本和 SHA256。读取缺章即失败，不以摘要替代。
长会话可加 `--index` 只取本入口全文和各章标题目录（序号、层级、字符数），再用
`--section references/<章>.md#<序号>`（可重复；只写章路径即整章）读取本次工作需要的小节；没读到的规则不能当作已遵守。
这只证明正文已提供，不能证明规则已执行；每阶段仍须按正文形成输入、约束、计划、执行、
回读和验收证据，不能把链路冒烟或 DRC/DFM 零项称为完整设计规范通过。

| 任务 | 参考 |
|---|---|
| 需求、选型与设计取舍 | [设计流程](references/design-flow.md)、[决策参考](references/design-decisions.md)、[器件选型](references/part-selection.md) |
| 原理图数据、布局与 Apply | [数据契约](references/schematic-data.md)、[执行步骤](references/auto-layout-sop.md) |
| 原理图检查或局部修复 | [原理图](references/schematic.md)、[放置](references/schematic-placement.md)、[连接](references/schematic-wiring.md) |
| 按考试评分细则出板（规则→布局→布线→泪滴→丝印） | [考试推荐流程](references/exam-pcb-workflow.md) |
| PCB 布局与机械 | [PCB](references/pcb.md)、[布局](references/pcb-layout.md) |
| PCB 布线、铺铜与禁布区 | [布线](references/pcb-routing.md) |
| 规则与网络类 | [配置](references/pcb-config.md) |
| 库器件或自建库 | [选型](references/part-selection.md)、[建库](references/library-authoring.md)、[候选表](references/standard-parts.json) |
| 新建、打开、导出或迁移工程 | [工程操作](references/project-import.md) |
| 交付原理图、PCB 正反面与图册 | [清晰设计图交付](references/design-drawings.md) |
| 最终交付结论、置信度与剩余风险清单 | [交付结论](references/delivery-report.md) |
| 由已有 PCB 生成 3D 打印外壳（上下壳/推盖、开孔、螺丝柱、卡扣） | [参数化外壳](references/pcb.md#参数化外壳离线生成-stl) |
| 用户说“选中的/这几个/这里” | 先 `easyeda selection --project <名>` 读选区取得 id；选区只用于定位，写入仍显式传 id（[Action 边界](references/actions.md)） |
| 连接、升级或保存异常 | [环境配置](references/environment-setup.md)、[Action 边界](references/actions.md) |
| 原始文档源码探针 | [源码读取与同源回写](references/document-source.md)；不接受任意新源码替代设计接口 |
| 复用案例与历史限制 | [样例索引](references/examples/index.md)；旧案例仅适用于其记录的范围 |
| 复用/沉淀模块与设计经验（离线 PoC） | [设计记忆](references/design-memory.md)；先 `easyeda memory match`，`no-match` 或 `incompatible` 时照常从零设计，guidance 不替代回读验收 |

## 验证与维护

状态用 `source-only`、`offline-verified`、`live-verified`；后者要求真实写入并完成保存重载回读。
候选可标 `candidate-unverified` / `candidate-rejected`；未实现能力用 `planned` / `unsupported`。
新增可复用样例记录来源、开始状态、参数/单位、命令、实际结果、修法和验证范围。
历史发布验证不覆盖新任务。修改工具同步相应参考；修改 Skill 后运行
`python3 scripts/pack-skill.py --check`，包结构检查不代表现场通过。
