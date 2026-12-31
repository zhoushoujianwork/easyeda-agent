# PCB 功能支持全景(CLI 视角)

`easyeda pcb` 域(含兼容用 `workflow` 记录)的**当前能力清单 + 待支持路线**。定位:AI agent
从原理图同步到制造导出,全程 typed CLI 操作,每步可观测、可校验。

> 动作目录真值:`easyeda actions`;流程编排(P0–P10 何时用哪条)见
> [`design-flow.md`](../../.agents/skills/easyeda-agent/references/design-flow.md);
> 设计规范手册(线宽/间距/过孔/铺铜,DRC 报错的 `[规范 §N]` 指向)见
> [`pcb-design-rules.md`](../../.agents/skills/easyeda-agent/references/pcb-design-rules.md)。

## 一、已支持(按功能域)

### 1. 板与同步

| 能力 | 命令 | 说明 |
|---|---|---|
| 新建板并绑定 | `pcb new-board` | 从原理图建板+空 PCB 页并绑定(CLI 版「原理图转 PCB」);`--force` 对已绑板是破坏性操作 |
| 网表同步 | `pcb import-changes` | 原理图 → PCB 增量同步(平台对 API 新增器件是 no-op,首次同步前放完整电路) |
| 单件补挂 | `pcb add-component` | 往已有 PCB 加单个器件并连接焊盘网络(绕过失效的增量同步) |
| 文档/视图 | `doc reload` / `pcb snapshot` / `pcb view-mode` 相关 | 写后读取会标注 stale 风险；权威批次以 save → reload → readback 收尾 |
| 只读快照 | `pcb dump` | 器件、焊盘、板框、丝印、规则一次落盘；`--include-copper` 再加走线、过孔、铺铜、区域，并从官方封装源读取封装内画成 Multi/Hole 层圆形填充的 NPTH 孔（`footprintHoles`）：只有封装源焊盘经实例位姿换算后与回读焊盘逐个吻合，才给出板上坐标，否则为 unknown；其他封装内图元仍不可见(`unsupported.footprintNonPadPrimitives`)；封装源先按 `elibz2` 请求，系统库只给 V2 或读取失败时回退当前工程的同名原生 FOOTPRINT 文档，V2/空源/相关行损坏分别给出原因码，无关记录不再中断解析（#448） |

### 2. 布局

| 能力 | 命令 | 说明 |
|---|---|---|
| 板框与原点 | `pcb outline` / `outline-fit` / `outline-round` / `origin get/set` | `outline-round` 生成含原生 ARC 的闭合锁定板框；`outline-get` 回读中心线尺寸、半径、线宽、锁定与弧数；origin 只改显示坐标，不移动几何 |
| 角色感知自动摆放 | `pcb auto-place` / `place-constrained` | 卫星贴其所连芯片侧(代价制选槽:多排回退、跨边共享占位、非移动件作障碍;退耦电容容值小者更近、电感避开禁布区/晶振;超出距离上限给出阻挡者诊断;天线为不动的机械锚点,按拓扑发现的 RF 匹配链先于其他件、沿芯片 RF 脚到天线馈点的直线摆放,偏线超 40mil 给出诊断)、2 脚件自动转向、间距规则感知;规划后按 blocking 复算合法化(重叠/短路/出框就地重定位) |
| 分区规划 | `pcb floorplan` / `pcb zones` | S0 spec 驱动的有序带切分(只读)+ 分区认领 |
| 分档记录 | `pcb stage confirm-tier 1-4` / `set-assembly` | 兼容保留孔→边缘件→主芯片+RF→卫星的历史记录；不决定后续动作能否执行 |
| 布局检查 | `pcb layout-lint` | 报告重叠/紧间距/可布性(飞线 MST+交叉)/手焊可达性(no-access)的具体事实 |
| 多协同求解 | `pcb layout solve/check/render` | 纯离线：从完整 board dump 与参数请求生成/独立复验/渲染布局+共同路由候选；solve 输出基线、失败尝试、候选的整板与自动聚焦局部 SVG；固定装配面，支持 2–4 个已声明铜层、signal 内层、贯穿孔与同网平面连接目标；可用 `--apply-project/--apply-doc` 输出绑定目标工程/文档的 layout-only playbook，执行前仍须 fresh dump 核对候选来源哈希；本命令本身不写 EDA |
| 求解案例统一评价(A1) | `pcb layout eval --cases <案例目录> --out <报告.json> [--case <名称>]` | 纯离线逐例比较：读取 `board.json`/`request.json`/`expect.json` 与可选 `witness.json`，报告 solve 状态、候选指标、生产独立 `Check` 结论和独立 witness 判定；witness 校验不调用 `Solve`/`Check`/`CheckJoint`，独立覆盖 2–4 层贯穿孔路径的跨度、预算、分段连续性、逐层合法性与异网净距；平面/填充 stitch、回流、精确焊盘形状等未覆盖规则逐项标 `unsupported`；`make pcb-solver-eval` 跑仓库案例。通过不表示全局最优或现场验收 |
| 摆放模拟(离线) | `pcb layout simulate --board dump.json [--poses poses.json] [--owners owners.json] [--keep-unmoved] [--anchor U5] [--exclude-main U1] --out sim.json` | 手动摆好主芯片/连接器/天线(poses)后,按 `pcb auto-place` 同一规划器(v2 + RF 链)重排卫星,输出每个件的最终位姿、ratsnest、交叉数、拥挤峰值与问题清单;纯本地,不连接 EasyEDA;见下节 |
| 布局质量分 | `pcb layout-score` | 九维 0-100+逐器件归因(partition/flow-order/edge-io/protection/tidy/compact/rf/routable/clearance),blocking 一票否决;`--part` 器件聚焦视角;金标准五真板校准(`make layout-calibrate`) |
| 一键整理布局 | `pcb tidy` | 按完整包络推开重叠、留 0.5mm 焊接间距、收紧小件；默认只出方案，`--apply` 写入后回读复核，变坏回滚 |
| 打分驱动精修 | `pcb refine` | 读归因对最弱维做确定性变换,每步复核可回滚;锁定件不动，历史签字档仅作提示 |
| 编组式移动 | `pcb components move` 类 | 无状态刚体移动(持久编组见路线 §1) |

#### 摆放模拟 `pcb layout simulate`(契约 `easyeda.pcb.layout-sim/v1`)

纯离线:`--board` 必须是带非空 `semanticSha256` 的新 `pcb dump --include-copper`(否则报错并要求重新 dump);单位 mil,y 向上,旋转为逆时针度数,与 `pcb dump` 同一坐标系。

- 输入 `--poses`(可选):`{"boardSemanticSha256":"<须等于 board 的 semanticSha256>","poses":[{"primitiveId","x","y","rotation"}]}`。只能给非卫星件定位姿(主芯片、连接器、天线、其他未锁定件);卫星(规划器会移动的件,含 RF 匹配链成员)、锁定件、未知 id、重复 id、非有限数、非 90° 整数倍的旋转均报错并点名。位姿 = 绕锚点旋转 bbox 与焊盘(焊盘宽高随奇数个 90° 互换),再把锚点平移到 (x,y)。不给 `--poses` 则按现状模拟(卫星围着当前芯片位置重排)。
- 规划:`defaultApOptions()` 的固定间距(gap 40 / pitch 30 mil;`pcb auto-place` 在线时按 DRC 规则推导,离线不读),不做主芯片间距重排(芯片只随显式位姿移动);禁布区取自 dump 的 `copper.regions`,板界取自 `outline`,缺失时不使用并在 `issues` 里 P3 说明;PCB 虚拟组固定在离线下不可用,只有锁定件固定。
- 输出 `--out`(缩进 2 空格,原子写入,同输入逐字节相同;stdout 打印路径;`--out` 不得覆盖 `--board`/`--poses`):`outline`、`keepouts`、`components`(每个件的最终位姿、`role`=main|satellite|connector|antenna|fixed|other、`owner`、bbox、pads、`moved`)、`moves`(位姿与规划结果和 dump 不同的件,`via` 为 `pose` 或规划器的 via,按位号排序)、`ratsnest`(每网焊盘中心的最小生成树,含全局网)、`metrics`(`ratsnestMil`、`crossings` 不同网线段真交叉对数、`congestionPeak` 50 mil 网格内焊盘中心数加触及线段数的最大值、`unplaced`)、`issues`(规划诊断:P1 未放置/无空位/无网络路径;P2 超距离上限或偏离射频馈线;P3 说明)。
- 主芯片:≥8 个不同引脚(连接器除外),或位号前缀为 U/IC/VR/REG/PS 且 ≥3 个不同引脚(LDO、DC-DC 等小芯片,`pcb auto-place` 同此规则);R/C/L/D/LED/FB/Y/X/F/TP/Q 不按前缀提升。同一电源轨上每颗主芯片至少保留一个该轨电容(从持有 ≥2 个的芯片调最近的一个,固定归属的不动)。
- `--owners owners.json`(可选):`{"boardSemanticSha256","owners":{"C5":"U2"}}`,把卫星固定归给某主芯片,不再按最近焊盘重算;目标不是主芯片或位号未知时 P3 提示并忽略该项。初始归属取结果的 `components[].owner`。
- `--keep-unmoved`(可选):只重排被位姿影响的卫星——被定位芯片(及其 RF 链)的卫星重排,其余卫星留在 dump 位置并作障碍;与被定位件或新放卫星重叠的,改为在**自己的**主芯片旁重排,`components[].displacedBy` 记录让位原因(最多 8 轮,未收敛 P2)。归属按未定位的板子固定。不加时保持全量重排。
- `--spread`(可选,常与 `--keep-unmoved`、`--owners` 一起用):为可移动的主芯片(规划器的主芯片,不含锁定、锁定布线、无 bbox、非 90° 倍数角度的件)搜索新位置和 90° 旋转，再照常排卫星。连接器、天线、固定/锁定件和禁布区不动并作障碍(连接器、天线的位姿照用);主芯片的旧位姿被替换。每个候选都跑一遍真实模拟打分：飞线 + 150×交叉 + 20×拥塞 + 400×P2 + 5000×P1 + 20000×未放下 + 3×射频链长(芯片 RF 焊盘到天线馈点),主芯片互相重叠按 P1 计。起点为分行打包、当前位置、按连接关系的弹簧布局(射频芯片拉向天线),合法化后做模拟退火(轻推、旋转、交换),评估次数 70000/器件数^1.5(20～400),固定种子，同输入同输出。主芯片避开板边、障碍、禁布区和天线净空区;射频模组(WROOM/WROVER/MINI 等)不带焊盘的天线端必须贴板边。不会比原来差：找不到更低分就不动并给 P3(芯片本就重叠且无合法位置时给 P1)。结果带 `spread:{improved,evaluations,before,after}`(含 score、ratsnestMil、crossings、rfIssues)。主芯片的 `moves[].via` 为 `spread`;保留这些位姿、不加 `--spread` 再跑(同 owners、`--keep-unmoved`)得到同一结果。
- 射频检查(每次模拟都做，规则参考 MIT 许可的 donghuixin/low-power-iot-hardware-design 布局规划器):P1——器件进入天线净空区(3 mm,朝向芯片一侧开口，匹配件除外)、电感距天线/射频模组小于 8 mm、射频模组天线端不在板边;P2——电感距晶振小于 4 mm、晶振距天线/射频模组/开关稳压器小于 4 mm、天线距连接器/电池小于 5 mm。
- `--anchor` / `--exclude-main`(可选,CSV 位号):与 `pcb auto-place` 相同的角色覆盖。被排除的小芯片(低于 8 脚)成为卫星、跟随最近主芯片;被排除的多脚件留在原位。被降级件的旧位姿会被拒绝(卫星不能定位)。
- `routing`(与位姿无关):`availability`(available|unknown,unknown 表示 dump 没读到布线,不等于没有布线)、`tracks`、`vias`,以及有布线的网 `nets[]{net,tracks,vias,locked,parts}`。锁定走线端点或锁定过孔落在某件同网焊盘上时,该件 `role=fixed`、`reason=locked-routing`,不能定位姿、不被重排。
- `ripup`:本次 `moves` 要清除的布线，供应用前用 `pcb.route.delete` 逐 id 删除。`availability`(同 `routing`,unknown 时列表为空)、`tracks`/`arcs`/`vias`(排序去重的 primitive id)、`nets[]{net,tracks,arcs,vias}`、`pourNets`(被清网络里有铺铜的，需重新铺铜)。规则：按网络，从被移动件的焊盘出发，清掉悬空的走线/过孔，直到铜仍连着未移动件的焊盘或分叉处为止；锁定铜、封装内嵌铜、其他网和无网铜从不列出；与被移动件不连通的铜不动。
- 只读计算,不证明布局可用:结果仍须经 `pcb auto-place`/typed 写入、保存、重载、回读与 DRC。

### 3. 布线

| 能力 | 命令 | 说明 |
|---|---|---|
| 短线启发式 | `pcb route-short` | 每网 MST、规则感知线宽(按网络角色给宽)、障碍感知 L 朝向、默认跳电源/地(该铺铜) |
| 离线局部寻路 | `pcb route solve/check --board board.json --from request.json --out report.json` | 公共 Go 包 `pkg/pcbrouting`；TOP/BOTTOM 单层零过孔、直线/45°有界寻路。默认同时输出同名 SVG，显示整板障碍、搜索范围、路径线宽/净距和失败原因；`check` 另传 `--plan plan.json`，按独立需求重验；只读取求解层上的铺铜，异网未填充铺铜（如热焊盘辐条）按带线宽的直线段避让，求解层上的曲线辐条报 `incomplete`；不连接编辑器、不是整板自动布线 |
| 布局/多网反馈闭环 | `pcb layout solve --board board.json --from request.json --out report.json` | `pkg/pcbsolve` 在每个完整布局投影上共同求解所有需求；先有界回溯路径/排网次序，实际阻挡再驱动完整组平移/声明旋转，总预算耗尽为 incomplete。`check` 从 move 重建候选；`render --from request.json` 核对板/请求来源并显示相同机械禁放区，无 `--from` 的旧调用仍兼容 |
| 关键网先行 | `pcb route-critical` | P7.0 一条命令:电源按层数走 planes/pour → 差分对双源识别成对布线+skew 实测 → 自动 `track-lock` |
| 逐焊盘铜路径核查 | `pcb net-path --from REF.PAD [--through REF.PAD] --to REF.PAD [--layer 1]` | 只读按支持的原始 pad shape + track/arc/via 构图；`--layer` 在受限图求路并排除物理过孔，回报 requestedLayer/连续路径/层/线宽/过孔数；未知焊盘几何、缺失 arc 回读或 ordered proof 的重叠铜返回 unknown/error，同网名不等于连通，铺铜/PLANE 明确排除 |
| 外部自动布线 | `pcb export-dsn` / `import-autoroute` / `pcb autoroute` | Specctra DSN 往返(带禁布区注入),Freerouting 兜底;稠密板默认交编辑器原生自动布线 |
| 拆线 | `pcb rip-up` | 按网/按范围拆 |
| 锁定 | `pcb track-lock` | 手布关键线锁死,防被自动布线/pour-rebuild 冲掉；只改锁定位，不改尺寸 |

`pcb track-lock` 先用 `toAsync()` + `reset()` 取精确几何，再把精确字段与 `primitiveLock` 一起传给
官方 `pcb_Primitive*.modify`；只传锁位会被宿主按 0.1 mil 写回，无精确预读时拒绝写锁。写后新鲜回读
锁状态，并对比 `holeDiameter`/`diameter`、线宽与端点；`geometryChanged` 或 `failures` 非空时退出非零，
`unverified` 表示宿主无法提供精确回读。`pcb via-list` 默认逐孔精确回读（`--fast` 才接受 SDK 的
0.1 mil 显示取整），`pcb dump --include-copper` 也请求精确回读；无法精确时 dump 的 `notes` 会明确标注。
已被旧锁定写坏的孔用 `pcb via-modify --id <pid> --hole <精确值> --diameter <精确值>` 修复。
不要把 24/12 当作 24.0199/12.01 的真实落盘尺寸。

请求可在 `layout.groups[]` 中添加 `translationSearch: {"step":10,"maxDistance":80}`（mil）；
这会按实际冲突动态搜索让位位置，旧 `offsets` 继续兼容。自动移动组的全部外部网络必须由
`routing.demands` 连成完整连接图；缺失时拒绝输入。输出含 `attempts[].conflicts`、失败时的
`partialRoutes`、合法候选的 `reservations` 与独立 `Check` 结果。它们是通道规划，layout Apply
只写器件位置；已有外部铜的断连、未声明变换及被篡改的预留由 `check` 拒绝。可选
`"placementSeed":"congestion"` 会把同一批有限初始候选按简化通道估计重排（默认/`movement`
保持冻结的最小移动排序；估计只引导顺序，报告记录 `placementSeed` 与 `placementEstimates`，
不排除合法候选或替代精确检查）。

### 4. 铺铜与平面

| 能力 | 命令 | 说明 |
|---|---|---|
| 铺铜 | `pcb pour` / `pour-fit` / `pour-rebuild` | 规则感知内缩；显式 priority 是原生每层插入顺序，0 最高、只接受 0..已有数量，验证同层顺移；SDK getter 仅诊断。`pour-fit --replace` 默认清跨层同网 pour(顶/底要显式关) |
| 4 层电源树 | `pcb power-planes` | GND+电源各占专用内平面+每焊盘过孔缝合;GND 内层翻成真 PLANE 的验证配方 |
| 缝合/填充 | `pcb via-stitch` / `pcb fill` | 接地缝合过孔阵 / 静态填充。双层板可用 `via-stitch --avoid-copper --dry-run` 按实测板框、铜、规则区和间距筛选；fill 创建核对 fresh ID、网、层、模式、锁定和请求几何，未验证结果保留 ID 并停止 Apply |
| 禁布区 | `pcb region` / `pcb antenna-keepout` / `lib footprint region` | 板级禁铺/禁走线区；天线创建要求完整规则/层/polygon回读，失败非零并保留实际PID；[证明与例外](../../.agents/skills/easyeda-agent/references/pcb.md#天线禁铜区域)；封装副本可写 region 并保存回读，实例绑定仍须现场核对 |
| 挖槽 | `pcb slot` | 板内挖空(MULTI 层) |

### 5. 丝印与标注

| 能力 | 命令 | 说明 |
|---|---|---|
| 位号避让重排 | `pcb silk-align` | 位置感知:4 方向打分避开焊盘/器件体/禁区/板框/其它标签;挤死的如实报告 |
| 删除自由丝印 | `pcb silk-delete --id` | 只删一条层 3/4 自由字符串；位号/值属性、其他层、锁定、缺失 ID 拒绝；新 `getAll()` 证明消失，未验证非零退出 |
| 自由丝印 | `pcb silk-add` / `silk-set` | 板注/极性标记,层/字号/线宽/旋转/`--font-family` 可配并回读实际字体；`--align --ref` 对齐参考 |
| 非电气参考图片 | `pcb image create/list/modify/delete` | PNG/JPEG/SVG 嵌入 DOCUMENT 13；mil、左上角 anchor，创建须给宽或高；不是制造丝印 |
| 矢量图形 | `pcb silk-import-svg` | SVG(logo/品牌)转填充丝印图元,dry-run 预览 |

PNG/JPEG 转制造丝印需要人工调节图稿，不提供自动转换命令；已有 SVG 丝印导入按原契约使用。

### 6. 叠层、规则与制造

| 能力 | 命令 | 说明 |
|---|---|---|
| 叠层 | `pcb stackup` | 2–32 铜层 + 内层类型(信号↔内电层) |
| 规则 | `pcb drc-rules` / `drc-rules-set --from` / `net-class list/create` / `net-classes` | 完整规则与真实 EasyEDA 网络类可写入、回读和失败回滚；复数 `net-classes` 是路由器的启发式线宽表，不能冒充持久化网络类 |
| 检查 | `pcb drc` / `pcb check` / `pcb dfm` / `pcb net-path` | 官方 DRC + 重建的逐项检查（`pcb check` 默认附独立 advisory 仿真前启发式层：默认仅高/中置信度声明约束+配置/块信号 `netDeclarations`+真实铺铜填充宽度感知覆盖几何；`--pre-sim-all` 加低置信度名称启发式；含 source/confidence/evidence/suggestion，不影响 `passed`/`--strict`） + 嘉立创下单前 PCB/SMT 工艺 DFM 体检（支持 `--from` 离线快照或实时板级回读，`--material`/`--smt`/`--same-net-pad-spacing`，缺测报 `unknown`/`incomplete`） + 指定焊盘间的只读铜路径证据；dangling pad anchor 按 shape/rotation，legacy 尺寸只用保守几何并在 `limitations` 说明(报错带 `[规范 §N]` 指向手册章节)；终检按同一最终 `save → doc reload` 版本报告 `riskGrade`（L1 DRC 通过 / L2 启发式与预仿真风险通过 / L3 可打样建议）与顶层 `delivery`（`version:1`：`confidence` 证据充分度 + `residualRisks` 去重清单；`routing == not_provided` 时置信度最高 `medium`，只有 L3 已出具且 `routing == pass` 才可能 `high`；固定边界项 `BOUNDARY:scope` 始终最后），固定顺序为 `pcb drc --json > drc.json`（有违规时非零退出仍写出文件，勿用 `&&` 短路）`→ pcb check --json --drc-evidence drc.json`，`--drc-evidence` 严格校验证据格式/目标且不改变既有 `passed`/`--strict` 语义；三层判据见 [design-flow.md](../../.agents/skills/easyeda-agent/references/design-flow.md#风险分级l1--l2--l3固定流程与完成报告模板)，交付模板与置信度真值表见 [交付结论](../../.agents/skills/easyeda-agent/references/delivery-report.md) |
| 历史流程记录 | `workflow status/advance` | 兼容读取/记录 `outline_confirmed`、`pre_route_passed`、`post_route_checked`；typed action 不再据此拒绝执行 |

## 二、待支持 / 路线

1. **持久化编组**(#173,用户点名):平台无编组 API(UI 组对扩展不可见)→ virtual group 按 documentUuid 持久化,`pcb group list/create/add/remove/ungroup/move`;布局动作默认把组当不可拆刚体。与原理图侧同方案同期实现。
2. **接插件逐脚丝印 `pcb silk-pins`**(P9):端子/排针按脚自动标网络简称,辅助接线;8 条设计标准即校验门(几何+语义双查)。见 [FEATURES.md](../FEATURES.md) roadmap。
3. **tidy-lint / tidy**(#153):布局/丝印一致性审计与一键 cleanup。
4. **2D/3D 渲染切换 `pcb view-mode`**(#169):snapshot 前确定性选视图。
5. **受控阻抗**:平台墙(叠层 Er/介质厚读不到);网长可读,等长/skew 报告可做。
6. **泪滴**:无 typed API,文档源注入路径未验证。
7. **六层/平面回流联合求解**：2–4 层有序 signal/plane、内层 signal 直达、贯穿孔跨层和同网平面连接目标已离线支持；旧 dump 只有层数时不推断内层角色。六层及以上、平面反焊盘/跨岛连通、回流、盲埋孔和阻抗/差分等留待后续任务。

---

*本文只记最终功能形态;实现历史与状态细节见 [`docs/FEATURES.md`](../FEATURES.md)。
改动 PCB 命令后请同步本文。*

### PCB 终检的布线证据

在同一窗口、同一守护进程中执行 `pcb save`、`doc reload`、`pcb drc --json > drc.json`。
记录 DRC 退出码，再执行 `pcb check --json --drc-evidence drc.json`。从重开到完成分级最多 10 分钟。
如果期间写入、重铺、再次保存或重开，重新走完整流程。没有重载记录仍可读取原生 DRC，不能据此获得 L1。

有独立布线检查结果时，在最后一步附加 `--routing-evidence routing.json`。检查器须核对自己的输入与
`drc.json` 的 `target` 完全一致，写出 UTF-8 JSON，包含以下字段。

| 字段 | 内容 |
|---|---|
| `schemaVersion`、`reportKind` | `1`、`"pcb-routing"` |
| `target` | 带窗口、文档上下文、`reloadId`、`snapshotDigest` 和 `pouredDigest` 的完整目标 |
| `checks` | 非空数组，每项含 `kind`、`status` 和非空 `detail`，记录受影响网络、位置或判据 |
| `kind` | `ground` 逐层地铜、`crossLayer` 跨层、`critical` 关键网络、`returnPath` 回流 |
| `status` | `pass`、`fail` 或 `incomplete`，任一失败优先于缺测，两者均阻断 L2 和 L3 |

例如，检查器确认地铜切断时可输出一项
`{"kind":"ground","status":"fail","detail":"GND bottom plane cut between U1.2 and C1.1"}`。
不得把未解释的端子对直接换算成断网数，也不得给旧实验结果补贴当前目标。目标漂移阻断升级。
`levels.L2.routing` 只汇总已提交的检查，`not_provided` 表示未接入，不保证整板拓扑通过；
此时 `delivery.confidence.level` 最高为 `medium`，并在 `delivery.residualRisks` 留下未验证项。
当前接口不启动实验求解器，不代替原有逐层检查，也不改变 `passed` 和 `--strict`。

### PCB 终检的交付结论（`delivery`）

`pcb check --json` 在 `riskGrade` 旁始终输出顶层 `delivery`（`version:1`），不新增命令，也不改变
`passed`、`incomplete`、`--strict` 与 `riskGrade` 语义：

- `confidence`：`{level, basis, reason}`。`level` 为 `high | medium | low`（文本为 `HIGH | MEDIUM | LOW`，
  交付报告写中文高/中/低），只表示交付结论的证据充分度，不是产品可靠性概率。`high` 仅在 L3 已出具且
  `routing == pass` 时成立；L1/L2 通过但 L3 未出具或 `routing == not_provided` 封顶为 `medium`；
  其余为 `low`。`basis` 固定列出 `L1=..`、`L2=..`、`L3=..`、`routing=..`。不要与
  `preSim.findings[].confidence`（单条启发式判断依据）混淆。
- `residualRisks`：始终为数组（非 `null`），按 `key` 去重，按严重度
  `blocking > high > medium > low > info` 再按 `key` 排序，`BOUNDARY:scope` 固定最后。条目含 `key`、
  `source`、`category`、`severity`、`count`、`summary`、`sourceRefs`（来源字段路径，不是量化证据）、`status`，
  以及可选 `confidence`/`suggestion`；分组 finding 条目另含最多 8 个 `members`（`summary`/`evidence`/
  `suggestion`，`members[].evidence` 是 finding 量化证据的截断摘要，`count` 仍是整组总数）。分组项的
  `confidence` 是组内成员 finding 判断依据的最低值（DFM 与 preSim 同义），不是 `delivery.confidence`。
  逐项保留全部 blocker（`PRESIM_HIGH_RISK` 摘要补充高危 finding 的 type/受影响对象，并带高危
  `members`、高危 `count` 与 `preSim.findings` 来源）、`routing` 非通过项
  （`not_provided` 生成未验证 `coverage_gap`）、`preSim` 的 medium/low findings、DFM WARN/INFO 与 `omitted`
  计数、动态 `preSim.limitations`/报告 limitations，以及摘要逐字为
  “未做完整 SI/PI/热仿真、未做实物验证”的强制边界项。`accepted-feature` 不自动豁免；用户接受项保留并标注。
- 文本输出在头部行与三行 `Risk grade` 之后、limitations/DFM/预仿真明细之前输出
  `Delivery confidence: ...` 与 `Residual risks (N): ...`；多成员分组打印成员摘要，`suggestion` 行仅用于
  blocker/finding（`coverage_gap`/boundary 的通用建议只保留在 JSON）。完整固定模板、阶段证据封顶规则与示例见
  [交付结论](../../.agents/skills/easyeda-agent/references/delivery-report.md)；字段定义与排序见
  [概念：交付结论](../concepts.md#交付结论deliveryversion1)。
