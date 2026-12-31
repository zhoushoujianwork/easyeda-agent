# 设计流程：从需求到原理图与 PCB

本文件说明整板顺序。有合适案例时从[样例索引](examples/index.md)复用参数结构和观察方法；
新设计可依据需求与手册独立生成方案，无需先找到相近电路。原理图数据模型见
[schematic-data.md](schematic-data.md)，PCB 命令见 [pcb-layout.md](pcb-layout.md) 和
[pcb-routing.md](pcb-routing.md)。样例不是黄金答案；数据手册、机械图和实际回读优先。

## 每一步的工作循环

1. 记录来源、开始状态、可调参数、单位和预期关系。
2. 读取当前器件、引脚、网络、几何和规则，保留原始快照。
3. 在源数据副本中改参数并离线计算；可 dry-run 的命令先看计划。
4. 用 typed action、Cobra 子命令或 `easyeda apply` 执行，不另造执行语言。
5. 回读实际对象与差异。部分成功、超时或 ID 失效时，先按实况修源数据再重算。
6. 稳定检查点显式保存并核对 `result.saved:true`；外层 `ok:true` 不等于保存成功，后台保存也不能代替检查点。需要持久化证据时执行 `save → doc reload → readback`。
7. 写下实际错误、修法、未覆盖项和验证状态，再把这一步提升为可复用样例。

`check`、DRC、连接、几何和评分分别报告各自观测到的事实，不负责许可下一步。旧
`workflow/stage`、`layout-lint --gate` 和 force 参数仅为脚本兼容保留，新流程不依赖其状态。

## 阶段入口与收尾

每个阶段开始先做“进入动作”，结束前做“收尾动作”，两者都要留下回读证据。收尾没做完不进下一阶段；
后续阶段改动了前面的事实（例如收紧板框），回到对应阶段重做它的收尾。

### 开工：工程配置

工程配置在设计内容之前完成，后面的布局、布线和导图都依赖它：

1. `easyeda health` 核对工程、文档和窗口；读当前叠层与 DRC 规则（`pcb config get`、`pcb layers`）。
2. 按需求或题目设叠层、间距、线宽、过孔和网络类（[配置](pcb-config.md)），回读确认。
3. **网络颜色**：PCB 一有网络（导入后立即）就给电源网着色，让电源线和信号线在画布与导图上一眼可分：
   `easyeda pcb config net-color --role power --color '#FF8000' --dry-run` 先看会改哪些网，再去掉 `--dry-run` 执行。
   `--role power` 用与 `pcb net-classes` 相同的网名/电压分类（power-branch / power-trunk / high-current）。
   普通信号网保持编辑器默认色，不逐网配色；GND 通常铺铜，默认不改（需要时 `--role gnd` 另给一色）。
   分类按网名判断，`VCC_SENSOR` 这类不带电压的网也算电源；看 dry-run 清单，漏掉或误判的网用 `--net` 单独补或改回。

### 各阶段动作

| 阶段 | 进入先做 | 收尾必做 | 代码保证 |
|---|---|---|---|
| 需求 | 列供电、接口、机械约束与未决项 | 选型有真实库身份、引脚表与手册依据 | — |
| 原理图 | 活动页快照、真实引脚、网络和图面几何 | 用 schematic_check 的 delivery 和 findings 定位问题，缺完整结果时运行 `sch check --json`。优先局部修正标记重叠、离网引脚、分区框和图签。仅在用户明确要求重排时才规划布局变化 | 改后保存重载，核对引脚网络、图面和原生 DRC。检查未通过时说明剩余问题，禁止凭执行过某个动作判定完成 |
| PCB 布局 | 导入并回读焊盘网络 → 电源网着色 → 板框+圆角 → 螺丝孔 → 原点 → 器件布局（下表 P2–P6） | `pcb layout-lint` 无重叠/出板框/短路（`pcb tidy` 可用时先审方案再 `--apply`）→ 两轮自检 → 复核包 | 桌面 Auto 下加铜写入前自动跑 layout-lint，有重叠即拒绝（edadesk PR 157，待合入） |
| PCB 布线 | 新 `pcb dump` 作基线；规则已保存重载 | 按优先级布完（见下）；`save → reload → DRC` 无 `Connection Error` | `pcb tidy --apply` 在已有走线的板上拒绝执行，避免布线后再大挪器件 |
| 丝印 | 布线 DRC 已收敛 | 位号可读、方向统一、不压焊盘/过孔，接口逐脚与极性标清（`pcb silk-plan`） | — |
| 收尾 | 无未处理写入 | 重铺铜 → `save → doc reload → DRC/check` 终检 → 整板导图 → 交付清单 | `pcb save` 必须回读 `saved:true` |

布线优先级（硬性，详见[电源与差分先行](pcb-routing.md#电源与差分先行硬性顺序)）：声明差分对 →
细间距主控 fanout → 电源干线与支路 + GND 铺铜/扇孔 → 差分对并量 skew → 普通信号。
GND 只在电源芯片回流和晶振包地两处主动走线，其余 GND 焊盘只打回流过孔、靠铺铜和缝合孔连通，
路由器一律 `--ignore-net GND`（见[GND 只在两处走线](pcb-routing.md#gnd-只在两处走线其余交给铺铜和缝合孔)）。

## 原理图 S0–S6

### S0：需求与来源

记录供电、接口、电气要求、机械限制和未决项。按核心器件划分功能模块，把专属去耦、
上下拉、滤波、时钟和驱动归入同一模块。选型必须保存官方库身份、真实引脚表、封装和
数据手册依据；已有合法位号保留，功能名称写入 `role`。已有授权内由 Agent 完成常规取舍，
说明关键理由；只澄清现有信息无法决定、且会影响目标的需求，不把决策目录变成逐项审批表。

**读 brief 的四分类解读表**（方法论沉淀自 260919 考试指导的执行纠偏，表述完全泛化、
不含考试专属内容）：

| 分类 | 定义 | 处理方式 |
|---|---|---|
| brief 明确要求 | 数值、坐标、禁止项等可直接核对的具体约束 | 原样保留，不能通过改写 brief 本身取得"通过" |
| brief 定性要求 | 靠近、短直、整齐等没有给量化阈值的措辞 | 用具体对象和真实路径解释，不能自定量化阈值当作满足条件 |
| 推荐设计策略 | 本 Skill 或经验给出的默认做法 | 可按实际情况调整，调整时需记录理由 |
| 工具能力状态 | 当前命令/typed action 是否已支持某操作 | 决定下一步该开发什么，不代表电气或机械事实 |

四类混在一起会导致"工具做不到"被误当成"设计不需要"，或"没写具体数字"被误当成"没有要求"——
S1 采集数据、S5 核对事实时，先把 brief 拆进这四类，再分别处理。

### S1：原始快照与纸张

导出 `sch connectivity`，逐页读取完整器件、引脚、bbox、位号和导线，并读取
`sch sheet-geometry`。保留实例 ID、引脚编号、网络和明确 NC。纸张或必检几何缺失时可继续
离线整理，但现场落图前必须补齐必需测量；明确无纸张的设计按 `paperless` 契约核验，
不要求虚构纸张边框。空字段不能解释为无引脚或 NC。

### S2：目标连接数据

在本地副本中展开位号、逐引脚网络和 NC，明确核心/外围所有权、模块边界和跨模块接口。
必要时用 `sch designators allocate/plan/verify` 分配非标准或缺失位号。稳定 ID 是查找键，
不能从 ID 截取位号，也不能用角色名拼位号。

### S3：参数化几何

先计算每个模块内部：核心、外围、引脚方向、短导线、标签和模块框；再把完整模块放进纸张。
普通模块可用 `layout-plan --zones → layout-sheet-plan → layout-render`，已确定的页面几何交给
`compose --layout-page`；模型或其他算法生成的完整 Lib 几何可通过 `compose --from` 检查与转换。
各入口都须满足相同的连接、归属、测量和几何契约。空间不足时调整源参数、分组或分页，
不靠现场试摆掩盖数据问题。位号参与碰撞和入框；其他属性保留，但不扩大当前自动布局包络。
最终官方导图仍须检查全部可见文字；未覆盖的属性文字重叠应修复或如实保留，不称视觉通过。

### S4：计划与 Apply

用新鲜页面快照编译执行队列，先 `sch apply <file> --dry-run`。只有用户目标明确包含重建页面
时才使用 `--replace`。执行后保存 journal；超时先回读，区分未执行、已落地和部分执行，
不能不看实况重复创建。连接守卫与完整执行要求不能用分段 resume 跳过。

### S5：事实核对

- 用 `sch design-diff` 或等价数据比较器件身份、pin→net、NC、导线、框和标题。
- 逐页运行需要的 `layout-lint`、`sch check`、`bridge-check` 和 SDK DRC，分别保留 findings。
- 核对核心/外围所有权及真实直连；同网、同框、零碰撞和高 proximity 分都不能单独证明正确。
- `blocked`、缺测或浅数据表示检查未完成；将其列为 `incomplete`，不拼成“通过”结论。

`sch gate` 可作为旧版聚合报告入口，但不授权写入，也不替代目标连接表和逐页完整几何回读。

### S6：修复与保存

依据实际 finding 局部处理。标记重叠先用 `sch destagger` 预演，确认影响范围后再按授权调整。保留无关器件和导线，避免改变电气连接。显式 `sch save`，重载后核对 `sch connectivity`、`sch check` 和原生 DRC。
需要证明落盘时重开后重新读取连接与几何。导图只辅助检查可读性和采集遗漏，不能替代数据对账。

## PCB P0–P10

| 步骤 | 操作和应留下的结果 |
|---|---|
| P0 选择工程 | 核实 Board 与原理图关联、目标文档和当前层叠；缺工程时用 `project create`，不改变 `project open` 的含义。 |
| P1 导入与工程配置 | `pcb import-changes` 或精确逐件导入；回读实例身份、位号、焊盘网络；设置真实叠层/间距/线宽/过孔/网络类，让规则参与后续布局；随即给电源网着色（`pcb config net-color --role power`），普通信号保持默认色。 |
| P2 板框与圆角 | 器件布局之前先建板框：有尺寸按尺寸，没有就按器件总面积估一个偏宽松的尺寸；直接用 `pcb outline-round` 画圆角，`pcb outline-get` 回读。布局后如需收紧，改板框后回到 P3–P3.5 重核螺丝孔与原点。 |
| P3 固定与机械 | 若需螺丝孔，按[螺丝孔选型](pcb-layout.md#螺丝孔与安装孔先选现有库器件)先查现有实例和常用库候选；再放安装孔、锁定件、单轴固定件和自由板边接口，记录型号、center/anchor、旋转、层和锁定状态。要做外壳时，安装孔就是外壳螺丝柱的位置（孔径 ≥ 2.1 mm 且焊盘无信号网络才会被识别）。 |
| P3.5 原点 | 板框和螺丝孔定好后 `pcb origin set` 设到板框左下角（或题目要求点），`pcb origin get` 回读；它只改显示偏移，不移动图元。 |
| P4 使用空间 | 落实屏幕、插拔、天线、开槽、禁元件和禁铜区域；不同 region 类型不能互相替代。 |
| P5 关键布局 | 结合 USB、CAN、时钟、调试口和电源回路安排核心位置与方向，再放对应外围。 |
| P6 规则、预布检查与 Layout 确认 | 复核实际间距、线宽、过孔和原生 net class 关联，运行布局、机械和几何检查；按关键通道试算结果调整自由布局。LDO/DCDC 的输入/输出电容、局部 GND 回流及必要 EP/地过孔可作为参数化模块先布。生成整板集成图并连续通过两轮 Agent 自检：第1轮查空间/模块关系/视觉异常，第2轮严格 `save → reload → fresh dump → fresh render`；任一修正都清零重来。两轮均无待修明显问题且无修正后才称 Layout 完成并向用户展示复核包；收到用户对最新回读版本的明确确认前停在 Layout。 |
| P7 按优先级布线 | 重新 dump 已确认布局作为布线基线；按硬性顺序：声明差分对 → 细间距主控 fanout → 晶振等不能换层的关键路径 → 跨模块电源主干与支路 + GND → 差分对。 |
| P8 普通信号与铜 | 完成其余信号、换层、GND 铜、缝合孔和热路径；修改铜后重建铺铜。 |
| P9 丝印与工艺 | 核对功能、接口逐脚、极性、字体、方向（`pcb silk-plan`）；原生泪滴对象 `unsupported`，题目允许时用 `pcb teardrop-plan` 画线条形泪滴并如实说明。 |
| P10 终检 | 回读全部网络、机械干涉、DRC 和检查 findings，显式保存并重开，再次读取关键对象。 |
| P11 外壳（按需） | 用户要外壳时，用 P10 保存重载后的新回读做 `pcb dump` + `pcb 3d models`，再 `pcb enclosure plan → build`（[参数化外壳](pcb.md#参数化外壳离线生成-stl)）。补齐 warnings 里的未知高度，确认 checks 全过、无细结构警告，看过 `preview.png` 后交付 STL（按需 STEP）与 manifest；外壳是离线文件，不写回工程，不改 PCB。 |

### 板框、固定件与布局顺序

顺序固定为**板框+圆角 → 螺丝孔 → 原点 → 器件布局**。先用 `pcb outline-round` 建中心线尺寸和真圆弧，再用
`pcb outline-get` 核对宽、高、半径、线宽和锁定状态。显示原点用 `pcb origin get/set`，它不应
移动几何。旋转会改变 anchor 到 bbox center 的偏移，因此固定器件先旋转、重新读取 bbox，
再按 center 移动和锁定。无固定尺寸时先按估算面积建偏宽松的圆角板框，模块和布线通道明确后再收紧；
收紧会移动板边，之后重新核对螺丝孔到板边距离并把原点重设到新左下角。

放置遵循机械件与接口 → 关键路径相关核心 → 电源与每脚去耦 → 普通外围。锁定对象由当前题目或
机械要求决定，不从旧 tier 记录推断。`layout-score` 可提示弱项，具体器件、焊盘、间距、出板框和
阻塞 finding 才是修正依据。

### Layout 集成预览与连续自检

完成参数化放置后，用 typed `pcb stage-snapshot` 或等价 export 生成包含全部器件和板框的整板图；
局部候选 SVG 不能代替整板集成图。图片只负责暴露空间、模块关系和视觉异常，器件身份、坐标、
禁区、铜和规则仍以 fresh dump/list/lint/DRC 为事实来源。typed 渲染缺失、空白或上下文错误时标
`unsupported/incomplete`，禁止用 GUI 截图补做。

若属性文字妨碍观察，可先 typed 读取并保存旧可见性，仅改变视图状态，无论观察图成功或失败都恢复并回读
对账。不得删除/改写属性内容，也不得把临时显隐写成布局参数；当前宿主没有这种可回读、可恢复
的 typed 能力时，保留原视图并标 `unsupported`，不走属性面板。

连续两轮按以下状态机执行：

1. 第 1 轮检查整板空间、板边使用、模块关系、禁区和明显视觉异常。发现问题后修参数、重算、
   typed apply 并重新生成整板图，连续通过数重置为 0，再从本轮开始。
2. 第 1 轮无修正后执行第 2 轮：`pcb save` → `doc reload` → fresh `pcb dump` → fresh render，用新数据
   和新整板图复核持久化状态。任何 finding 一旦导致修复，连续通过数同样清零，回到第 1 轮。
3. 只有紧邻的两轮都没有待修的明显布局/视觉 finding，也没有执行修复，才记录 Layout 完成；随后展示第 2 轮图、事实摘要和
   两轮 manifest，作为布线批次的复核包，按[写入授权](../SKILL.md#设计与执行边界)进入布线。用户或 Agent 再改布局时，这两轮结果失效并重新计数。

详细 artifact、属性恢复和布线授权边界见 [pcb-layout.md](pcb-layout.md)。两轮自检是完成证据，
不恢复旧 `workflow/stage`、评分或版本许可门禁。

### 规则、布线和铺铜

- 读取真实叠层和 DRC 规则；用 `pcb drc-rules-set --from` 写完整规则，用
  `pcb net-class create/list` 建立并回读原生网络类别。推导型 `pcb net-classes` 线宽表不能冒充
  编辑器里已持久化的 class 关联。
- 关键网络按手册和题目决定同层、换层、长度、阻抗与拓扑。USB/CAN 的差分外观不自动表示等长
  要求；CAN 终端电阻保持跨接拓扑，近端 ESD 仍须靠近接口。
- 从焊盘端部出线，窄焊盘按允许最小宽度缩颈，使用直线或 45°转折。电源按电流区分主干和支路；
  去耦必须对应真实电源脚，且保留短而清楚的回流路径。
- 默认由 Agent 走线（`route solve`、`route-critical`、`fanout`、逐段走线）；官方路由器 `pcb autoroute`
  （`autoRouting`）只在用户本次明确要求时调用（见[布线](pcb-routing.md#ai-走线为默认官方自动布线需用户明确要求)）。先布关键网并 `pcb track-lock`，
  再用 `--ignore-net` 排除它们和待铺铜的 GND；完成后按网络回读并运行连接、间距与制造检查，
  不以“命令成功”或路由器 `success:true` 代替布通。
- 两层板按设计建立上下层 GND 铜和缝合；多层板依据已确认层叠处理内电层。via、plane 或铜面
  改动后运行 `pcb pour-rebuild`，再以实际 DRC 判断 anti-pad、热连接与连通。
- `pcb beautify` 只处理走线形状，不能冒充泪滴。线条形泪滴用 `pcb teardrop-plan`（普通网络铜，交付时如实写明）；之后重铺铜并复查。

**布线顺序（ESP32-S3R8 两层板现场定型，2026-10-17）**：先规则后布线，任何一步失败修源数据再重来。按考试评分出板时，完整命令与扣分项见 [考试推荐流程](exam-pcb-workflow.md)。

1. **规则先行**：题目有规则就照题设（考试：线距 6、信号默认/最小 10、`PWR` 20/10 绑 `PWR_Class`、
   过孔 24/12，见 [配置](pcb-config.md)）；保存重载回读后再布线，路由器才按默认线宽出线。
2. **关键网手布并锁定**：RF、晶振按参数数据逐段写入，`pcb track-lock`。
3. **晶振包地净空**（考试「避免底层走线，顶层做包地净空」）：晶振+负载电容外围一圈顶层 GND
   包地线（芯片侧留 XTAL 进线缺口，缺口两端收进负载电容 GND 焊盘，不留断头），包地线上打一圈
   GND 过孔（`pcb via-fence` 预检；挤不下的边只走线），环内顶层 `no-pours`、晶振下方底层
   `no-wires`（底层 GND 铺铜保持完整），全部锁定。负载电容/晶振的 GND 焊盘短桩接包地线。
4. **GND 扇孔先于信号**：每个需要的 GND 焊盘打 dog-bone 过孔（焊盘外、0/45/90° 短桩）并锁定；
   先布信号会把去耦 GND 焊盘围死（现场 C6/C10 无处打孔，只能拆线重来）。
5. **官方路由器分组按序**：`--ignore-net GND,<关键网>`；稠密扇出网（0.4 mm QFN↔SOP 的 SPI）先布近列、
   再布远列，失败网拆掉同组后先布它；仍不通就参数化手布（换层 ≤ 2 孔）。路由器 `success:true`
   不代表每个连接都布了——以 `pcb net-path` 和 DRC 为准（现场 3V3「1/1」仍漏两个去耦直连）。
6. **铺铜与终检**：双面 `pour-fit` → `pour-rebuild` → save/reload → DRC `passed:true` + `pcb check`
   0 ERROR；考试扣分项（断头、锐角/直角、过孔压焊盘、线宽大于焊盘）逐条清零。

### 写后读取与完成证据

PCB mutation 后即时读取可能带 `staleRisk`。它提示宿主缓存风险，但不拒绝读取；即时结果可用于
诊断。最终可信结果使用 `pcb save → doc reload → readback`，铜连接变化时在 reload/DRC 前后按需
运行 `pcb pour-rebuild`。若保存、重载或读取失败，报告数据不可用或 `incomplete`，不沿用旧回执。

完成报告分别列出：目标需求、实际连接、几何与机械、规则、DRC、整板集成图、两轮自检、保存重开结果、
`planned` / `unsupported` 能力和未覆盖项。最终交付结论块（L1/L2/L3、交付置信度、剩余风险清单）
按[交付结论](delivery-report.md)的固定模板输出；失败、阻塞或部分交付时同样不能省略。
现场验证、离线测试和文档推导分别标记，不互相替代。

### 风险分级（L1 / L2 / L3）固定流程与完成报告模板

使用同一守护进程，重载后 10 分钟内完成 DRC 和证据核对。核对 `reloadId` 和实际铺铜 `pouredDigest`。有地铜、跨层、关键连通或回流检查结论时，必须将同目标结果通过 `--routing-evidence` 提交，缺测不得声称检查通过。

终检必须使用同一最终 `save → doc reload` 板版本，固定顺序且两步之间不得写入：

```text
easyeda pcb save → easyeda doc reload
easyeda pcb drc --json > drc.json        # 有违规时非零退出但仍写出 drc.json；先记录退出码，禁止 && 短路
easyeda pcb check --json --drc-evidence drc.json
```

- **L1 DRC 通过**：提供新鲜 `drc.json`，`reportKind:"pcb-drc"` / `schemaVersion:1` / 字段自洽，且证据 `target`
  （`windowId`、`context`、`snapshotDigest`）与当前板一致、`passed:true`。缺失/不合法/目标不一致时 L1 为
  `not_evaluated`，`highestLevel:"unverified"`；证据匹配但 `passed:false` 为 `fail`，`highestLevel:"none"`。
- **L2 启发式 / 预仿真风险通过（无高危项）**：L1 通过、预仿真实际运行、`severity=="high"` 的 finding 为 0、
  `disabledRules` 为空、无阻断性预仿真 limitation，且焊盘清单/捕获位置与弧线等预仿真几何前提完整；`--pre-sim=false`
  为 `not_run`。L1 非通过时 L2 状态固定 `not_evaluated`，但保留 `L2.preSim` 计数与 blockers 供诊断。
- **L3 可打样建议**：L1、L2 通过且 `riskGrade.dfmGate.errors == 0`、`dfmGate.incomplete == false`；否则不提供，
  写明 DFM 错误/覆盖阻塞原因。`dfmGate.incomplete` 包含所有被跳过检查的结构化 `DFM_*` blocker，合法旧版
  `pcb check.passed`、`incomplete` 与 `--strict` 语义不变。
- `riskGrade.highestLevel` 取值 `unverified | none | L1 | L2 | L3`。高危入 L2 阻断，medium/low 预仿真提示、
  DFM WARN/INFO 与 `accepted-feature` 不自动豁免，只展示残余计数。

最终回复必须按[交付结论](delivery-report.md)输出固定交付结论块：三行 L1/L2/L3 风险分级 +
`交付置信度`（中文高/中/低，只表示交付结论的证据充分度）+ `剩余风险清单`（基于最终
`snapshot <前 12 位>`，逐条保留 blockers、布线未验证项、预仿真 medium/low、DFM WARN/INFO 与
omitted 计数、动态 limitations 和固定边界项）。三层始终全部出现，禁止合并成“检查通过”；
L1 未通过或未验证时 L2 必须写“未进入（L1 未通过/未验证）”；L3 出具时免责声明逐字出现，
不得改写或移到脚注；L2 通过但 L3 不提供时必须说明 `dfmGate.errors`/`dfmGate.incomplete` 与
阻塞 code，并保留 medium/low 与 DFM WARN 计数。`routing == not_provided` 时置信度最高只能为中，
只有 L3 已出具且 `routing == pass` 才可能为高；固定边界项
“未做完整 SI/PI/热仿真、未做实物验证”始终在剩余风险清单最后。原生 DRC、DFM、预仿真分别表述，互不替代。

## 260919 AT32F415 Demo 顺序

该考试 Demo 的入口是 [260919 索引](examples/260919-at32f415/index.md)。先完成并验证
[LDO 例子](examples/260919-at32f415/ldo-placement.md) 与
[固定机械例子](examples/260919-at32f415/fixed-mechanics.md)，再扩展到 15 个功能模块、关键网络与整板。
资料只有题目，没有完成态 PCB；未现场复现的步骤保持 `source-only` 或 `offline-verified`。

独立验证者只接收原题要求和实际回读，逐项报告差异。仓库执行完整设计 E2E 时按 `AGENTS.md` 使用
`docs/test-case-esp32-blink.md` 第一节：板外稳压 3.3V 的 ESP32-S3 模组最小点灯板、单页原理图和两层 PCB。
按需求执行 S0–S6/P0–P10，不把不适用的 USB/降压/四层内电层变成小板必测项；
四层开发板 `esp32MiniRequire.md` 和考试整板仅按任务或受影响能力补测。小板结果不外推复杂板。
小版本（patch，`vX.Y.Z` 的 `Z > 0`）发布不跑全量设计 E2E，按受影响能力做定向验证，
保留必要的保存重载、fresh 回读及发布资产检查；未执行的完整 E2E 保持既有状态。
