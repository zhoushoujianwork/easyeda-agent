# 原理图布局与模块标题

设计和修复均遵守 [数据驱动架构基准](schematic-data.md#数据驱动架构基准)，按 [auto-layout-sop.md](auto-layout-sop.md)
生成并验证 Apply。本文件说明布局计算和仍可用于存量图的工具，不要求每张图都跑自动布局。

## 计算依据

- 同一页的多单元器件执行 `sch zone-arrange` 时，核对方案的 `unitKeys`（图元 ID 到规划键，例如 `U1_UNIT2`）。
  这些键只用于当前计划及分组，不修改真实位号。只有同位号各子件共享非空 uniqueId、图元 ID 独立且引脚号不重复时才分别摆放。
  身份或引脚归属不明时保留原布局，按 `applyRefusal` 核实；应用后按图元核对位置与各引脚网络。

- 使用 `sch sheet-geometry --json --doc <page>` 回读外纸张及来源标记；精确内框和图签按
  [采集流程](auto-layout-sop.md#1-准备电路与测量数据)导出官方全页 SVG，再运行 `sheet-geometry --from-svg`。
  默认比例估算的 `keepouts[]` 不等于精确实测。
  当前图签比例仅标定 A4 横版；`fallback-ratio` 是近似，不能当作精确边界。
  缺少图纸或器件几何时先补测，不扩展坐标到纸外。
- 原理图坐标 y-UP，1 raw = 0.01 inch；器件 anchor 使用 5 raw 网格。
  矩形左上点为 `(minX,maxY)`，高度向下展开。不要混用 PCB 的 mil 单位。
- 从真实 bbox、引脚号和坐标确定朝向。引脚号不等于左右位置，库符号不能共用猜测的旋转表。
  `rotation/mirror` 是设计输入；改变它们时同步计算全部引脚位置。
- 电气连接来自 canonical 图；已有导线只在保留布局或建立执行基线时使用，不能反过来决定目标网络。

## Lib 内部与单页组合

先放核心器件，再按连接引脚所在侧安排电容、电阻和接口。VIN → 核心 → VOUT 的功能流尽量
从左向右，去耦靠近电源脚。外围的连线方向与引脚方向一致；电源通常上引、地通常下引，
若库符号或通道要求其他方向，应以真实引脚/符号几何与避碰数据为准，导图仅辅助审阅。

`sch lib-layout` 从连接图、实测引脚和明确网络策略计算核心与外围；输入契约见
[schematic-data.md](schematic-data.md)。它沿真实连接放件，包括串联外围，保持实测姿态。
参考图用于提取相对位置、局部直连和留白约束，不作为固定坐标答案。涉及非公开练习资料时，
公开回归只使用独立构造的合成几何，不收录题图、题文或完整参考电路。
候选检查还须覆盖网络标记本体/文字与器件位号的占位冲突；同网也不能豁免必检文字碰撞。
放置外围时，还须为每个已有非空网络引脚保留至少一个 5 raw 网格的外向出线段，
不得让新器件本体或必检文字堵住尚未接线的核心引脚。该段仅是几何约束，不凭空加入
电气导线或给 NC 接线；实际接线仍须生成与回读。仅保护引脚向本体内侧的 stem 不足以
保证后续可接线。
`textBboxes` 仅填位号占位，型号/参数等非位号属性排除；原始属性及类型另存。
旧输入的保守估计不是官方实测，不能据此宣称位号已验收，也不能靠看图替代缺测。

**`sch compose` 只组合已设计好的模块几何。** 它整体平移模块中的器件、引脚、导线
和标记，不会从任意网表自动推导核心与外围的位置，也不会自动旋转符号或分页。

自编局部计算应保存脚本与参数，从保留的测量源生成目标 JSON，再运行 `compose` 验证；
不要只留下手填坐标的结果。平移需同步 anchor、bbox、全部 pin 及相连线端/标记，
并独立核对稳定 ID、ref、库身份和 pin→net/NC。输出注明哪些是实测、哪些由计算推导。
修改约束后重跑同一转换，避免每次重新编写一次性改图代码。

组合规则：

1. 先将每个模块压成紧凑包络，再按输入功能顺序从纸张左上向右排，行满后回到左侧下一行，
   形成 Z 字阅读顺序。
2. 每框按内部内容紧凑包围，同行仅顶对齐；下一行按上一行最高框推进，不拉高短框。
   有 `sheetBorder` 时虚线笔画距实测图纸内边框至少 10 raw，输出 `usableBounds` 和边界来源；
   缺少时兼容使用纸张 bbox，不能当成红框净距已验证。模块间距固定为 10 raw；
   框内至少 10 raw、标题净距 5 raw，图签 keepout 不占用。
3. 同模块外围用短正交线，减少折点和绕行；GND/VCC 允许多处就近符号。
   `terminals` 可引用已有实测引脚，沿指定方向生成最短合法直桩并用不同长度避让标签。
   找不到直线路径时调整输入位置或朝向，不自动绕长线。
4. 计算和校验同时考虑器件、引脚、导线段、标记本体及必检文字；同网导线也不能穿过必检文字。
   实测位号框按闭合障碍处理，压边、沿边和角点接触均不是合法绕行。
   本体 bbox 不含所有外置位号，须单独采集；非位号属性不进入碰撞与框包络。
5. 装不下时先依据包络诊断调整模块几何；再按功能拆页。多页转换各自提供完整单页子集，
   不得复制后把同位号的原器件留在源页。

字段、完整命令和重建守卫集中在 [schematic-data.md](schematic-data.md)。

## 紧凑方框与标题

### 容量不足处理

先区分局部重叠、布局搜索预算耗尽与实际容量不足：一张空白很多但标签互压的图应先修
模块内部连接和几何，不能据此宣称 A4 装不下。保留失败输入和具体边界冲突。

- 优先把同模块外围用短线直接连接，减少重复标记，重新计算完整可见包络。
- 确认当前纸张仍容纳不下时，说明冲突模块、实测可用范围，并提出按功能分页或放大纸张。
  已有用户选择继续有效；尚未选择时询问用户，保留当前图面等待决定。
- 选择分页：Agent 可以创建页面并执行迁移。先备份完整连接/NC、身份与几何，生成各页完整
  compose 计划后再处理源页。区内约束未变时复用完整合法候选，仅由纸张层平移；
  区内约束或测量变化才重新求解该区，再计算各页与紧凑模块框；
  不把整页所有电路并成一个虚拟组来消除分区冲突。全工程位号唯一且逐 pin/NC 对账。
- 选择放大纸张：用 `easyeda sch sheet resize --size A3 --doc <页UUID>`（先加 `--dry-run` 看计划）。
  它通过一次整页源码写入修改图框自己的 Width/Height，并把图框符号定位的属性随图签右移，写前记录
  检查点、写后回读核对；只能放大，图框没有自己的宽高、被旋转或图签不在右下角时拒绝，此时仍请用户
  在编辑器里改。A4→A3 已在真实页面上写入并保存重载回读（与编辑器手动切 A3 的结果逐行一致）；A2 及
  以上的尺寸是按同样倍数推算的，尚未在真实页面上写过。官方接口仍没有改纸张的调用，不能通过
  titleblock 的 Width/Height/Size 字段或改离线 sheet bbox 假装改纸。
  换纸后执行 `doc reload`，再运行 sheet-geometry 读取实际边界、内边框与图签；非 A4 的 fallback-ratio
  图签只是近似，需实测或确认后重新规划，不能套用 A4 图签比例宣称通过。

分页或换纸均不免除局部文字避让。strict 门禁失败不得取消 strict 后继续作为修复完成；
必须修目标几何并回读验证。缺失身份/引脚证据时不从旧失败输入补齐或清页，先恢复完整取证。

1.4 只生成模块方框和标题，不生成独立 Notes 或预留 Notes 带。当前样式是粉色
`#AA00AA`、虚线 `lineType:1`、0.2 inch 标题 `fontSize:20`。

标题在上、下空档中搜索；先最小化框高度，再比较面积，平局优先左对齐、顶部。
能嵌入现有空白就不扩高，放不下才最小扩边。`titleMetrics` 可提供官方实测宽高；
无实测时使用保守估算，输出的 `titleLayout` 保存包络、障碍和净距，用于落地核验。

```bash
easyeda sch frame apply --from frames.json --project <project> --doc <page>
easyeda sch frame check --from frames.json --project <project> --doc <page>
```

`frames.json` 需含 `schemaVersion:1`、`documentId` 和 `frames`；也可用 `--data` 内嵌
到 Apply。矩形与标题锚点都按 y-UP 解释，标题使用 `LEFT_TOP`。只替换该页该 frame ID
登记的图元，匹配时不重复写；用户图形和 zone-draw 的旧框独立保留。结果不明会停止并
保留恢复记录。`check` 按实际文本 bbox 验证净距/边界，估算通过不等于实际标题已通过。

## AMS1117 的四器件验证入口

`sch power-layout` 是一个固定范围的离线规划器：一颗固定输出 AMS1117、一个输入电容、
两个输出电容。它不是通用电源选型或 DC-DC 布局器。
该固定入口的电容右侧预留仅按位号和网络标记计算；Value 仍保留在输出但不控制 XY/框。
通用输入同样保留原属性并单独提供位号测量，不能为缩小包络清空真实 Value。

```bash
easyeda sch power-layout --from geometry.json --doc <page-uuid> \
  --core U1 --input-cap C2 --output-caps C1,C3 \
  --out power-plan.json --playbook power-apply.json
```

输入必须是带真实 bbox/pins/rotation/mirror、连接图元清单和权威 pin→net 的 list 快照。
核心需测得 VIN 在左、pin 4 在右、GND 在 pin 2/VIN 下侧；电容依据真实引脚枚举朝向。
局部 VIN/VOUT 直接连接电容，GND 就近下引，重复输出脚按其实际位置连接。

完整 Apply 还要求旧导线 ID；普通 `list --include-wires` 只有线段几何，不能假造 ID
或将缺失清单当成空页。该入口在移除旧线/标记后移动器件，核验全部实测引脚再接线。
`--at x,y` 可指定核心 anchor；默认模块放在左上。`--frames-only --playbook` 用于
电路已匹配时只补框标题，保留器件/导线位置。精确输入和限制以 `sch power-layout --help` 为准。

## 存量布局工具：按需使用

这些命令仍存在，但不是数据驱动主流程的前置步骤或避碰失败后的兜底。
小范围维护须先记录源目标与变更，再同步回读、源数据与生成证据；未完成同步只能报告未闭环。
先确定保留还是重新生成图面，不交替调用多个规划器覆盖同一份目标坐标。

| 场景 | 命令与边界 |
|---|---|
| 整簇刚移 | `sch group-move --group <id> --dx … --dy …`；多个相关子组用 `--groups` 一次移动，携带局部线和标记 |
| 组/区/页整理 | `sch group tidy`、`sch zone tidy/relayout/move`、`sch sheet tidy`；tidy/relayout 默认规划，`--apply` 执行 |
| 已有功能区重新排布 | `sch zone-arrange --json`，A4 范围；`--pins` 固定指定区的位置；`--apply` 会清扫并重建连接，须审阅计划；`--apply --plan <json>` 只落地审阅过的那一份（页面版本或重算结果不一致即拒绝）。`--decouple-wires`：引脚同在一个区的无标记直连保留为导线并按新位置重画（画不通的改端口，见方案 `wireFallbacks`），跨区的改网络端口；无标记直连全部改端口用 `--decouple-all-wires` |
| 按旧 spec 摆放未连线器件 | `sch autolayout --spec layout.json --dry-run`；只移动已存在器件，不创建设计缺件 |
| 未连线散件填空 | `sch autoplace-free --dry-run`；`--designators` 限定器件，`--all` 重排整页，仅移动器件 |
| 局部对齐 | `sch align/distribute` 只动器件；部分覆盖虚拟组会拒绝，不能借此拆散已接线 Lib |
| 清理标记拥挤 | `sch destagger` 默认预览，`--apply` 携带桩线处理，不能只挪 flag |

**原理图阶段末的紧凑整理**不另设一键写入命令：先用 `sch layout-lint`/`sch layout-score`
找重叠、松散和留白过大的功能区，再回到源数据重算紧凑候选（`sch zone-arrange --auto-group --decouple-wires
--out zone-plan.json` 审阅方案后，同参数加 `--apply --plan zone-plan.json` 只落地审阅过的那份），重载后回读对账。
先检查 `applyRefusal`。几何通过（`verdict: pass`）仍可能禁止写入。例如，同区两个器件的引脚通过同一棵带网络标记的导线树直接相连时，重建端子会拆散实体连线，两个解耦选项都不能安全重建。分离的同名端子不算实体直连。保留原始快照，按[设计流程](design-flow.md)处理拒绝原因。
不带 `--auto-group` 时页面必须已有虚拟组或 zone 认领，Agent 直接画的页通常没有，会被拒绝。PCB 侧对应命令是 `pcb tidy`。

`group` 是按页面持久化的虚拟组，不是平台原生分组。成员以位号登记，位号迁移通过
`sch designators plan` 同步。`group list`/`zones status` 可查名称、成员和失效引用。

存量 move 内核会快照、清线、移动、重连并对账；它会尝试恢复失败状态，但不具备事务原子性。
检查 `moveReport.partial/stillBroken/FreeConnected`：已连接脚恢复了不代表原几何完全恢复。
当前已观察到 destagger 把相邻电源/地桩合并且恢复失败；涉及共享线树的页面不要反复运行
destagger。先从完整快照计算局部模块几何，经 compose 守卫重建。发生失败后立即停止后续
写入，回读 bridge 与 pin→net/NC；不能依据返回中的 overlapsAfter:0 或自动恢复提示判成功。
`zone-arrange` 的 `blocked` 应区分无落点与搜索预算耗尽，后者并未证明装不下。

`autolayout --engine template --apply` 在规划和写入前都要求活动页 wire/bus/marker 为零、
完整 bbox/pins，并检查快照未变；拒绝 `--all-pages`，`--rewire` 也不能绕过此门。
官方引擎是整页重排的备用能力，需要前台、耗时较长；有连线时必须 `--rewire`，总线拒绝，
重建连接仍可能失败，没有事务回滚。不要把它当作已完成 Lib 的美化按钮。

旧 `zone-plan`/`zone-draw` 使用活体分区，不消费 1.4 frame JSON。需要维护旧框时先
`sch zone-plan --json`，所有验证项通过后 `sch zone-draw`；清旧框用 `--clear`。
`--mode zones` 已失效。旧框的 22 字号/标题带规则不用于新的紧凑 frame。

完成布局后逐页跑 `sch gate --strict`、目标 pin→net/NC 对账与 `sch export-image`。
数据检查重点是核心/外围所有权、真实直连、朝向、必检文字遮挡及框包络。
导图仅辅助发现采集/规则遗漏；发现后补数据检查并重算，不以肉眼兜底判通过。


## 只移动属性文字

必填图签 Name、Description、Drawed 的值必须可见；`hidden-titleblock` 是严格检查失败。
不得把 `showValue` 改为 false 规避越界。回读完整原生属性后按下述接口仅修复位置。

`easyeda sch attribute-move --from attribute-move.json --project <project> --doc <page-uuid>`
默认只修改已有板上器件 `Name` 或 `Designator` 属性的 X/Y，单位 raw，Y 向上。
修复图签文字位置时显式指定 `ownerType:"sheet"`，仅支持纸张的 `Name`、`Description`、
`Drawed`。连接器必须核对真实父对象类型；不接受结构键、`@` 派生项或引脚属性。
参数文件含 `projectUuid`、`documentUuid`、`primitiveId`、可选 `ownerType`、有限数值 `x/y` 和完整 `expected` 原状态；
`expected` 直接来自新鲜 `schematic.components.list(includePagePrimitives:true)` 的单条原生属性记录，
包括 `primitiveId` 和所有大写状态字段。整页属性常有上千条（含器件隐藏字段），不要整页读或逐个下标试；
用 `easyeda sch list --attribute-id <id>[,<id>…]` 只取这几条完整记录（`result.pagePrimitives.attributes[]`，
原样粘进 `expected`），或 `--attribute-parent <器件或纸张 primitiveId>` 取某个器件/图签的全部属性。
找不到的 id 列在 `missing` 并以非零退出。`sch attribute-inspect` 只诊断可见性，不给完整记录。公式值保留原文，不能用 SVG 渲染后的文字替换 `Value`。
目标坐标取自 `easyeda sch sheet-geometry --exact --json --doc <page-uuid>` 的
`titleBlock.cells[]`：每格给出 raw Y 向上的 `bbox`、格内文字 `text` 和左邻格文字 `leftText`，
例如「审阅」值格是 `leftText:"审阅"` 的那一格；不要从字段锚点推算行列。属性锚点与文字 bbox
的相对偏移以 `schematic.visible_text.bboxes` 回读为准，移动后用 `sch check` 确认无
`titleblock-text-on-line`。单元格只来自官方导出的表格结构；导出不含该结构时命令失败，不给估算值。

写前核对上下文、父器件和完整原状态；官方 `sch_PrimitiveAttribute.modify(id,{x,y})` 只接收坐标。
写后再 `get(id)`，核对目标坐标及其余所有状态未变。缺读、漂移、部分写入或 SDK 异常均失败并
保留 `attempted/before/after/errors`；CLI 与 Apply 不自动重试。该动作不支持新建／删除属性、
修改文本、隐藏文字、样式调整或移动 pin/netflag 属性。实际可读性仍须官方导图复核，最终显式
保存、真实重载、新回读后再确认。接口处于离线验证阶段时不得写成已现场通过。

“其余状态未变”只覆盖该接口实际采集字段；不能扩大为原生源码所有字段。重载可能重建
宿主派生属性 ID；严格 ID 对账失败应保留，只有明确区分持久属性与派生属性后，才可单独按
唯一 `(ParentPrimitiveId, Key)` 比较已采集内容。重名、歧义、持久 ID 变化不能套用该映射。
若原生导出显示 `zIndex` 或缺失字段被物化为默认值，逐项记录，不静默忽略或声称全字段仅 XY。


## 创建自由说明文字

`easyeda sch text create --content "模块说明" --x 0 --y 20 [--font-size 10] [--rotation 0]`
对应 `schematic.text.create`，为普通受保护文档写入；目标、源版本和审批沿用宿主与 daemon 保护。
`--content`、`--x`、`--y` 必须显式提供，零坐标有效。坐标和字号使用原理图 raw 单位
（0.01 inch，Y 向上）。内容保留中文和多行 LF，不得为空或全空白、含 NUL，最多 16000 个
Unicode 字符；显式字号须为正有限数，旋转仅 0/90/180/270，默认 0。不提供其他样式控制。

连接器核对真实原理图文档域，冻结当前工程、页面与标签身份；只创建一次，并用新鲜
`getAll` 按唯一新 ID 核对内容、坐标、旋转及显式字号。漂移、创建异常、无 ID 或回读不匹配
均保留 `partial/knownID/errors`，命令非零退出。即使 SDK 抛错或未返回对象，写入仍可能已经发生；
禁止自动重试创建或删除不确定结果。先对准确目标页运行 `sch text-list`，人工对账已知 ID 与新对象。

本接口尚未发布、未现场验证，内存回读不证明持久化。定向现场验证仅在获准测试页创建可辨识说明，
记录本轮新 ID；执行 `sch save` → `doc reload` → `sch text-list`，按 ID 与参数核对新回读。
清理时仅通过 `sch prim-delete --ids <本轮确认的新ID>` 删除本轮对象，再保存、重载、回读确认消失。
结果不确定时先对账，不能盲删。已有 `text-list` 与 `schematic.text.move` 契约不变。
