# 焊盘几何逃逸与分层车道路由设计

状态：**EscapePort 生成已实现并单测通过；全局 lane 分配仍未通过（paw 1/7）**。本文定义下一版
“焊盘几何逃逸”的数据模型、算法与验收，不代表当前默认能力。现有 `pcbsolve` 仍是两点 A* +
联合搜索，默认路径不受影响。

## 1. 目标与范围

解决窄通道/细间距器件的**通道分配**问题：每个网络先获得合法的焊盘逃逸端口，再在分层车道图上
分配互斥车道，最后在车道内精确细布。首个验证板为 `paw3395`（7 网），通过后再做
`pmw3610`（9 网）、`ORBIT`（29 网），最后 `Kobold`（35 网）。

非目标：差分/等长、阻抗、盲埋孔、平面分割/回流、热焊盘形状；这些仍按现有边界明确不建模。

## 2. 输入与数据模型

每个焊盘已有：中心、宽/高、旋转、形状、层（含 `LayerMulti` 贯穿孔）、钻孔、所属网络。

新增概念 **逃逸端口（EscapePort）**：

```text
EscapePort {
  pad          // 焊盘标识
  layer        // signal 层
  direction    // 8 个全局方向之一（0/45/…/315）
  end          // 端口终点（细网格坐标）
  run          // pad.center -> end 的 0/45/90 段序列
  corridor     // 端口占用的车道格集合（用于预留）
  length       // 逃逸长度
}
```

约束：

- `run` 的每一段必须是轴向或 45°（与 `Check` 的路径规则一致）；
- `run` 对**其他网络**焊盘、keepout、板边满足精确净距；同网焊盘可穿过；
- 端口终点必须在车道图节点附近（≤1 个 lane pitch），并能以 ≤45° 转向接入；
- 每个焊盘最多保留 K 个端口（建议 K=2：一个主方向、一个备用）。

## 3. 逃逸端口生成

对每个焊盘：

1. **候选方向**：8 个全局方向。优先级：
   - 焊盘长轴（`Height >= Width` 时为 `Rotation` 方向，否则 `Rotation+90°`）最近的两个方向；
   - 其余方向按与长轴的夹角升序；
   - 贯穿孔焊盘不区分长轴。
2. **逃逸长度**：从焊盘中心沿方向逐 `pitch/2` 前进，直到“越过邻焊盘净距带”：
   - 检查 `pad.center → 当前点` 的整段净距（其他网络焊盘、keepout、板边）；
   - 首个整段清晰且长度 ≥ `minEscape = max(pad extent/2 + clearance + pitch/2, pitch)` 的点作为
     端口终点；上限 `maxEscape = 4*pitch`；
   - 若端口终点仍落在邻焊盘禁区，则该方向作废。
3. **端口走廊**：把 `run` 覆盖的车道格 + 端口终点周围 1 格标记为该网络预留；其他网络的
   车道 A* 对这些格加高代价或视为不可用（按实验决定 soft/hard）。
4. **转向约束**：端口方向与接入车道的首段方向、以及车道末段与出口方向，夹角必须 ≤45°；
   不满足则换下一个方向/车道节点。
5. **去重与上限**：端口终点相近（< pitch/2）的方向合并；最多 K 个。

关键点：方向优先由**焊盘长轴/邻距**决定，而不是全方向盲采样；QFN/连接器的出口通常是长轴
朝外，端口必须越过相邻焊盘的净距带。

## 4. 分层车道图

- lane pitch = `ceil((track width + clearance)/step)*step`；lane 节点按层、按板框建立。
- 节点阻塞：其他网络焊盘、keepout、板边；端点附近按端口走廊放行。
- 边：8 方向层内边（长度 pitch / pitch·√2）+ 同格跨层 via 边（via 代价）。
- 容量：每层每节点 1 条；via 节点单独计容量。
- 方向状态：A* 状态包含上一层方向，禁止 >45° 转向（与 `Check` 一致）。

## 5. 分配与细布

1. **端口预留**：先为所有 demand 生成端口，标记走廊；同一焊盘阵列的端口可能重叠，需按网络
   去重/加罚。
2. **分层分配**：在 3D lane 图上按顺序/迭代分配（容量惩罚 + 硬净距）；起点/终点为端口接入
   节点，必须使用该网络的端口。
3. **细布**：lane 路径本身就是候选（轴向/45° 段 + via），不需要再跑自由空间 A*；每条候选
   逐条通过 `pcbrouting.CheckJoint` 与 `pcbsolve.Check`。
4. **失败回退**：端口不可达或分配失败时，记录具体原因（无端口/端口被占/车道容量/转向），
   不静默跳过；必要时对冲突网络做邻域拆线重布。

## 6. 验收标准

- `paw3395`：7/7 通过 `pcbsolve.Check`，KiCad DRC 无新违规；
- `pmw3610`：9/9；`ORBIT`：29/29 或给出有界失败原因；
- `Kobold`：35/35 或明确的有界/不支持结论；
- 默认路径不回归：四层 3/5、两层 16/19、选择哈希不变；
- 所有失败必须区分“端口不存在 / 车道容量不足 / 转向不合法 / 预算耗尽”，不得写成整板不可布。

## 7. 分阶段实现

1. **端口生成 + 单测**：构造 QFN 0.5 mm、连接器 2.54 mm、270° 旋转焊盘的合成板，验证端口
   方向、长度、净距和 45° 约束。
2. **paw 单板**：端口 + lane 图 + 顺序分配，目标 7/7 + `Check`；不接默认路径。
3. **DRC**：把结果接入语料导出，验证 KiCad DRC；再扩到 pmw/ORBIT。
4. **协商/拆线**：若顺序分配有冲突，再加入容量迭代或邻域拆线。
5. **Kobold**：最后评估；保留有界失败记录。

## 8. 风险与开放问题

- 旋转焊盘的长轴不一定是 8 方向之一；端口只能用 8 方向，可能需要在焊盘外做一次 45° 折线，
  这会占用额外走廊。
- 细间距 QFN 的邻焊盘间距可能小于“线宽+净距”，此时焊盘阵列内部无法走线，必须从阵列外侧
  逃逸；端口生成要识别“阵列边界”。
- 端口预留过强会互相排斥；需要 soft/hard 两档并做实验。
- 贯穿孔/热焊盘/大铜皮的逃逸与 via-in-pad 仍未建模；先按现有规则拒绝。
- 4 层板的平面层（In1/In2）不参与 lane 图；via 跨层仍按现有贯穿孔规则。

## 9. 与现有原型的关系

已试并记录（均未保留代码）：

- 自由空间粗路径 + 走廊偏置：paw 5/7；
- 容量图 + 流分配（2D）：细布 0 候选；
- 分层 3D 容量图：粗分配 7/7、细布 0/7；
- pitch-grid 车道：1/7；
- 8 方向盲采样 + `Direct45` 端口：0/7（端口链接为 0）。

本设计针对上述最后一版的根因：**端口必须由焊盘几何与邻距决定**，并与 lane 分配共同预留。
数据与结论见 `artifacts/rl/fourlayer-kobold-analysis/README.md`。

## 10. 实现状态（2026-12-13）

- `EscapePorts` / `escapePortsWith` 已实现（`pkg/pcbsolve/escape.go`），合成单测通过：
  - QFN 0.5 mm 焊盘行：逃逸沿焊盘长轴，水平方向被邻焊盘拒绝；
  - 连接器大焊盘：多个方向可选；
  - 270° 旋转焊盘：逃逸跟随旋转后的长轴；
  - 邻焊盘阻塞的方向不产生端口。
- paw 上的“端口 + lane”原型：`net-4` 成功发射并通过 checker；`net-5` 在 lane 图 **no lane
  path**，最终 **1/7**。原型未接默认路径并已移除。
- **端口走廊预留 + 全局 lane 分配**原型也已试：静态预计算所有端口/链接，按 lane cell 软预留
  （非本网 +200 代价），多顺序尝试。`net-4` 通过，`net-5` 仍 **no lane path**，未达 7/7；
  原型已移除。
- **硬预留 + 全局可行性**诊断（paw）：所有 7 网在“其他网络端口走廊硬阻塞”下仍可达；按顺序在
  lane 图上做硬预留 + 容量 1 的 A*，**7/7 都分配成功**（lane 级，尚未发射为 45°/via 路径；用的是
  近似障碍模型，精确规则区检查下不成立，见下）。软预留下 net-5 失败、硬预留下 7/7。
- 但加入**方向状态**（禁止 >45° 转向）后再跑，`net-4` 在硬预留下 **no lane path**：lane 级
  7/7 忽略了转向约束，真实 45° 路径在预留走廊里可能需要 90° 拐角（或更细的 lane 图）。
- **90° 拐角 45° 倒角**原型：节点级 A*（只禁止 135°/180° 转向），发射时把 90° 拐角替换为
  45° 倒角（长度 `pitch/2, /4, /8, 0` 依次重试），并补上 via 净距检查。`net-4` 成功发射并通过
  checker；`net-5` 在硬预留 + 对已选路线的精确净距下仍 **no path**，未达 7/7；原型已移除。
- **lane 级迭代拆线**原型：失败时拆端口附近的已选路线并重布；实测 `net-5`/`net-10` 的
  **blockers=0**——失败源于其他网络的**静态端口走廊硬预留**，拆已选路线不会释放预留。
- **动态走廊 + 迭代协商**诊断：走廊改为软代价，按当前占用 + 历史代价逐轮重布（PathFinder 式）。
  第一版把 via 后的整条路线都记在起始层，导致虚假的 30-cell 停滞；改正为**逐层采样、只计所选
  端口、via 站点精确检查**后，粗网格（只按 cell 中心判定障碍）能收敛到 **0 冲突、7/7**
  （无转向约束第 7 轮；加 ≤90° 转向约束第 97 轮）。但把它放进精确 checker 发射时，`net-4` 的
  第 3 段穿过规则区 `edge-cutout-1`（端点分别在区域外、线段跨过切槽），说明粗网格 7/7
  **不是合法几何**。
- 把**规则区/板边精确检查**加入 lane 边后，协商**不再收敛**：200 轮内最好仍有 **28–30 个
  over-capacity cell**（maxUse 2–6，50–70 个冲突 cell，约 2/3 在焊盘 3 lane 范围内）。扩大端口
  可选节点（每端口 3×3 全部合法节点）后仍为 28，未改变瓶颈。
- 结论：端口生成可用；**lane 级 7/7 只在近似障碍模型下成立，不能作为通过证据**。在 20 mil lane
  网格 + 容量 1 + 精确规则区/焊盘净距下，paw 的 7 网多商品流分配未收敛，瓶颈是**焊盘扇出密度与
  障碍边界的分辨率**，不是协商机制本身。下一步需要几何感知的冲突（真实线段距离）或更细的扇出
  lane，而不是继续增加协商轮数。

## 11. 阶段 A：层感知端口与扇出容量（2026-12-13）

根因定位到两个可修正的具体问题，而不是继续调协商参数：

- **层感知端口**：此前的 lane 原型把 `fromLayer`/`toLayer` 固定在 `layers[0]`，而 paw 的 6 个网络
  都从 U2 的**通孔**右列焊盘出发；基线 `padLayersIn` 允许通孔焊盘从所有允许层起布，原型没有用。
  现在 `EscapePortsForDemand`（`pkg/pcbsolve/escape.go`）按 `padLayersIn` 在焊盘存在的每个允许层
  生成端口：通孔焊盘得到两层端口，SMD 焊盘只得到本层端口；`escape_test.go` 增加合成单测。
- **扇出容量诊断**：`FanoutLanes` / `FanoutCapacity`（`pkg/pcbsolve/fanout.go`）沿指定 cut 按 lane
  pitch 采样，用路由器同一套精确净距模型返回可用 lane，用来区分“扇出容量 < 需求”和“调度失败”。
  合成单测覆盖空走廊、`no-wires` keepout 和焊盘行。

paw 实测（20 mil lane）：

- U2 右列焊盘外侧 chimney（y=300，x=6020.3..6063）：**L1=3、L2=3** 条可用 lane；
- 焊盘行上方 y=820：**L1=1、L2=6**；R3 行 y=900：L1=1–4、L2=6；
- 现有全局网格相位（原点在板框左下）只给 chimney 2 条/层（x=6027.5、6047.5；6067.5 越界）；
  阶段 A 重跑在 phase 0 最好 over-capacity 33；平移 13 mil 后 chimney 为 3 条/层、最好 27，
  仍未收敛；
- 层感知端口已让 6 个 U2 网络在层 1/2 都有起点（此前全部被压在层 1）。

结论：层感知端口是必要修复，且层 2 确实是 U2 右列的主要逃逸空间；剩余瓶颈是**窄通道容量与全局
网格相位**，以及 A* 协商在“容量刚好等于需求”时找不到完美 packing。下一步在 union 图上做
min-cut/max-flow 可行性证书，再决定是否需要 dogbone/更细扇出，而不是继续增加协商轮数。

### 11.1 union 图最大流/最小割证书（`pkg/pcbsolve/flow.go`）

`LaneMaxFlow` 在每层 signal 层建 union lane 图（每 cell 容量 1，8 方向 + via），按网分组连到
超级源/汇，返回最大流、binding cut 和每条流的路径/配对状态。paw 实测：

- 网格相位 0：全部 7 网 **5/7**，最小割 **4 个 cell**，位于 (6027.5,580)/(6047.5,580) 的两层；
  U2 右列 6 网 **4/6**——这是 lane 级不可行的硬证据，不是协商失败。
- 相位平移 13/15 mil：全部 7 网 **7/7**、cut=0；U2 6 网 **6/6**——容量足够。
- 但单商品流会把不同网的起点/终点错配：相位 13 时只有 **3/7** 路径落在本网目标上。因此下一步
  不是扩容，而是**带配对的分配**。
- **相位搜索 + 配对分配**（`LaneAssign`）：在 0..pitch 内按 pitch/8 采样相位，对每个相位按网
  顺序做单网 max-flow，并封锁已用 cell。paw 实测：相位 **15.00 mil** 时全部 **7/7**、U2 6 网
  **6/6**，**0 个共享 cell**；net-5/10/12 从层 2 起步落到层 1，其余在层 1。这是 lane 级的显式
  互斥 assignment。
- **发射与精确检查**（`LaneEmit`）：按 cell 路径选端口、连 45° 链接、90° 倒角、层变化放 via，
  逐网过精确 checker；失败时用 `pcbrouting` 在已选路线障碍下重布该层段，并尝试声明/逆序/旋转
  发射顺序。paw 实测：7/7 assignment 发射后 **5/7** 通过；失败集中在 net-5/10/12 的 J2 接近段
  （与 net-4 的精确净距）和 net-12 的 via (6042.5,620)。cell 级互斥不等于精确净距，剩余 2 条
  需要精确净距感知的分配/反馈，而不是继续换端口或倒角。

结论：lane 级失败首先是**网格相位造成的容量不足（4 < 6）**，不是网络不可布；相位对齐后
cell 级容量足够，顺序配对分配得到 7/7、0 共享 cell。精确发射目前 **5/7**，缺口是 cell 互斥与
真实线段净距的差异。下一步是精确净距感知的分配/反馈（或布局调整），默认路径不变。

### 11.2 正交-only 与 via keepout 试验（2026-12-13）

- **正交-only**（`LaneFlowRequest.OrthogonalOnly`，去掉斜向边）：paw 仍 **7/7** assignment
  （相位 15.00），发射仍 **5/7**；失败为 net-8/10 的 via 与 net-4/5 的 90° 拐角/倒角。
- **via 冲突实测**：net-10 的 via `(6002.5,620)` 距 net-12 已选走线 **21.50 mil**，要求
  **28.54 mil**（via 半径 15.75 + 线半宽 4.92 + clearance 7.87）。20 mil 相邻 lane 放 via
  必然不足。
- **`BlockedVia` 只封锁已选 via 邻域时无效**：冲突对象是**已选走线**，不是 via。via keepout
  需要扩到已选走线（2 格 halo），或在发射时移动 via 站点。
- **90° 拐角的 45° 倒角**会把与相邻平行 lane 的距离从 20 mil 降到约 10–17.5 mil，低于
  17.72 mil；需要在分配时预留拐角邻格，或把拐角放在 2 格宽的通道里。

结论：正交-only 不能单独解决；剩余两个具体机制是 **via-走线净距** 与 **拐角倒角净距**。
下一步是在分配/发射中同时预留这两类空间，再重跑精确 `Check`。

### 11.3 精确净距预留与容量边界（2026-12-13）

已实现 `LaneAssignOptions.ReserveCorners` 与 `ReserveViaTracks`（默认关闭，保留 7/7 cell
上界）：

- `ReserveCorners`：封锁每个 90° 拐角的两侧 cell，给 45° 倒角留空间；
- `ReserveViaTracks`：对每条已选走线的 2 格邻域封锁 via 边，模型化 via-走线 28.54 mil 净距。

paw 三种模式实测：

| 模式 | cell 分配 | 精确发射 |
|---|---|---|
| 默认（仅 via-via halo） | 7/7 | 5/7 |
| + `ReserveCorners` | 6/7（net-4 未分配） | 4/7 |
| + `ReserveCorners` + `ReserveViaTracks` | 5/7（net-10/12 未分配） | **5/5 通过** |

关键结论：在 **20 mil lane / 2 层**下，**保守 cell 预留的精确可行结果是 5 网**；7/7 只是乐观
cell 上界，不能直接发射。5 是**下界而非不可行证明**：halo（via 40 vs 28.54、拐角 20 vs
17.71）比最小净距保守，连续亚 lane 几何可能达到 6–7，需要 detail router 验证。默认路径不变。

### 11.4 精确 detail router 原型（2026-12-13）

以 lane 路径为引导，在 `req.Step`（paw 为 5 mil）细网格上用 `pcbrouting.SolveCost` 逐段重布：

- 每段以 lane cell 中心线做软引导代价，允许按精确净距局部绕行；
- via 站点在 lane 层变点附近用 `viaSites` 重选，并额外检查 via-走线净距；
- 逐网对已选集过 checker，保留单层可达的路径（不强行换层）。

paw 实测（7/7 cell assignment）：**5/7**。net-4/5/6/7/8 通过，且多数收敛为单层、无 via；
net-10/12 在已选 5 网下 `no-path-within-bounds`（10k–42k states），无法在固定其余 5 条时找到
精确路线。结论：**单网顺序 detail routing 确认 5/7 的精确边界**；最后 2 条需要 joint/rip-up
重排或不同的全局分配，而不是更强的单网 A*。

### 11.5 joint/rip-up detail routing（2026-12-14）

`LaneDetailEmit`（`pkg/pcbsolve/lane_detail.go`）在精确 detail router 上加入有界
rip-up/reorder：

- 按声明/逆序/旋转顺序逐网重布；
- 失败时找出失败网 lane 路径 4 个 pitch 内最近的 1–2 条已选网，拆掉并把失败网排到最前，最多
  3 轮；
- 返回搜索中已配对且通过精确 checker 的最多路线。

paw 实测：**仍 5/7**（约 37 s），net-10/12 在 7 个顺序 × 3 轮内都失败。再用
`routeCandidates` 做精确 fallback：net-10 `state-budget`、net-12 `no route ... via budget`，
仍未补上。结论：在固定 5 条已选网的全局排列下，**5/7 是精确可行边界**；7/7 需要布局调整、
更多层或真正的 joint 多商品/ILP 重排，而不是继续单网/局部 rip-up。

### 11.6 order-aware / layer-split 试验（2026-12-14）

根因是 U2→J2 的端子排列互换（SCLK 与 MOSI 在 J2 行上顺序相反）以及 J2 南带容量（x=5800：
层 1 一条、层 2 三条）。按这个事实做了分层试验：

- 4 条 J2 网络按 J2 pad 顺序（SCLK、MOSI、nCS、MOTION）分配，SCLK 强制层 1，其余层 2
  （3/1），并禁止 via（`LaneFlowRequest.AvoidVias`）；
- 其余 3 条网络单独分配，封锁 J2 组的 cell；
- 组合后 **7/7 cell**（J2 组 4/4、其他组 3/3）；
- `LaneDetailEmit` 精确发射仅 **2/7**（比默认 5/7 更差）：层 1 的 SCLK 路径与 net-7/8/6 的
  层 1 目标互相占用，cell 级分层仍不满足精确净距。

结论：仅按“顺序 + 层数”做 cell 分组不够；需要真正的连续通道路由（左右边界顺序、轨道分配、
via 位置联合优化）。默认 5/7 仍是当前最好的精确结果。

### 11.7 连续 channel router 原型（2026-12-14）

按 J2 南带的精确轨道做单调分配：

- 窄带 x=5800 的精确轨道：层 1 一条（y=990）、层 2 三条（y=950/970/990）；
- 按“南→北 = 西→东出口”分配：SCLK(5624) 最南、MOSI(5724)、nCS(5924)、MOTION(6024) 最北；
- 分层：SCLK/MOSI/nCS 层 2，MOTION 层 1，用 `AvoidVias` 固定；
- 其余 3 条（net-7/8/6）单独分配并封锁 J2 cell。

结果：

- J2 组 4/4、其他组 3/3，组合 **7/7 cell**；
- `LaneDetailEmit` 最好 **4/7**（other-first 顺序），J2-first 仅 1/7，仍低于默认 5/7；
- 失败集中在 net-4/5/12：cell 引导无法表达连续 45° 轨道，强制分层/无 via 让 J2 组在精确
  净距下互相阻塞。

结论：cell 引导 + 强制轨道的原型不能改善 paw；真正的连续 channel router 需要直接生成
45° 几何和 via 位置，而不是 cell 引导，成本更高。默认 5/7 仍是当前最好的精确结果。

### 11.8 方案 A 集成原型与带容量复核（2026-12-14）

按“U2→带入口子路径（障碍感知）+ 带内单调轨道 + 精确 detail”做集成原型，并复核带内 lane
采样：

- 以**网格对齐**的 y=940/960/980/1000 采样，J2 南带 **层 2 有 4 条 lane**（层 1 2 条）；
- 此前 950/970/990 的“层 2 三条、层 1 一条”是**切面相位伪影**：切面从 950 起步，没有对齐
  20 mil 网格；`FanoutLanes` 的采样相位会改变计数；
- 分组 `LaneAssign`（4 条全部层 2、禁 via）仍为 3/4（MOTION 未分配），但 **MOTION 单独
  `LaneMaxFlow` 为 1/1**；
- 说明组 flow 的瓶颈不是带内容量，而是 **J2 东端的入口/轨道顺序未约束**：单网可布，合在一起
  时被先选路径占住入口。

结论：**“5 网精确容量”不是最终结论**；带内容量 4 足以容纳 4 条 J2 网。下一步应绕开组 flow，
按 4 条轨道逐网直接路由（U2→入口子路径、单调带内、J2 出口），再拼接 `Check`，而不是继续
用组 flow 或分层近似。

### 11.9 cut-aware 实施的切面复核（2026-12-14）

按推荐做 cut-aware 层分配时，复核了 chimney 与 R2/R3 行的 per-layer 容量（网格对齐）：

- chimney 焊盘行（y=300/500/580）：**L1=3、L2=3**（x=6020/6040/6060）；y=700 时 L1/L2=6；
- R2/R3 行（y=750/815/894）：**L2=9**；**L1 只有 1–2**（y=750/815 仅 x=6060，y=894 为
  6040/6060）；
- J2 南带：L2=4；L1 1–2。

因此：

- 4 条 J2 全 L2 → chimney 只有 3 条 L2，超 1（集成原型 3/4 的直接原因）；
- 改成 1+3 → L1 要同时承载 **net-7/net-8 和 1 条 J2 网**，而 L1 在 R2/R3 行只有 1–2 条 lane；
  这是精确发射仍失败的结构原因；
- **5/7 可能确实是“chimney 3+3 + L1 R2/R3 1–2”共同造成的边界**，而不是简单协商失败。

下一步（真正的容量释放）：

1. net-7/8 在 L2 走到 R2/R3 附近，再用 via/dogbone 落到 L1 的 SMD 焊盘，释放 L1 的 R2/R3 行；
2. 或把 1 条 J2 网在 L1 的入口放在 R2/R3 之外的宽区；
3. 或布局加宽 L1 的 R2/R3 行 / 增加层。

在释放 L1 的 R2/R3 行之前，继续逐网 channel 或调轨道顺序都不会超过 5/7。

### 11.10 via/dogbone 释放 L1 的复核（2026-12-14）

假设 3 条 J2 网走 L2 的 x=6020/6040/6060，检查 y=650/700/730 的可用 via 站点：

- via-track 28.54、via-via 39.37；
- 原始可用点 50 个，按 via-via 间距筛选后只有 **2 个**（x=5967，y=650/700）；
- 但 R2.2 (6013.8,750) / R3.2 (6007.9,893.7) 距 L2 的 x=6020 轨道只有 **6–12 mil**，
  via-in-pad 或 L2 接近都会低于 28.54/17.72；
- 所以 net-7/8 无法在 2 层上“L2 过 R2/R3、再 via 回 L1”而不与 6020 轨道冲突。

结论：L1 的 R2/R3 行无法在 2 层内释放；**5/7 很可能是该叠层/布局下的物理边界**。要 7/7
需要：移动/旋转 R2/R3/C9（加宽 L1 行）、增加层，或接受 5/7。默认路径不变。

### 11.11 局部布局调整试验（2026-12-14）

移动/旋转 R2/R3、移动 C9，验证 7/7 是否可达（每个变体跑默认 `LaneAssign`+`LaneDetailEmit`，
以及 SCLK 层 1 的 cut-aware 分组）：

| 变体 | 布局检查 | 默认精确 | cut-aware 精确 |
|---|---|---|---|
| 原始 | 合法 | **5/7** | 2–3/7 |
| R2/R3 西移 20 mil | 合法（最近异网焊盘 17.4） | **5/7** | 2–3/7 |
| R2/R3 旋转 90° | 合法 | **5/7** | 2–3/7 |
| C9 y−40 mil | 合法 | 4/7 | 2/3 组 |
| C9 y+40 mil | 合法 | 5/7 | J2 0/4 |

结论：这些局部移动/旋转**不改变 5/7 边界**，C9 移动还会变差。要 7/7 需要更大的布局改动
（重排 J2 行或多个元件）或增加层，而不是 R2/R3/C9 的微调。默认路径不变。

进一步复核根因（为什么移不动）：

- via-track 28.54 mil 要求 R2 ≤ 5991.5（西移 ≥22.3）、R3 ≤ 5979.4（西移 ≥28.5）；
- 但 R2 西侧紧邻 C8 GND（x=5952.8），西移 20 时边缘净距仅约 3.7 mil；西移 22.3 时更小；
- R3.1 紧邻 C10 GND（x=5887.8），西移 20 时边缘净距约 1.65 mil，西移 30 已重叠；
- 旋转 90° 不改变焊盘中心到 6020 轨道的距离；C9 移动改变的是 band 西侧容量，反而更差；
- 所以 **R2/R3 被 C8/C10 夹住，单独移动无法同时满足 via 净距和邻焊盘净距**；必须先移动
  C8/C10 的整组，或做全局重排/加层。即使移开，chimney 3+3 与 SCLK/MOSI 的顺序问题仍在。

### 11.12 四层叠层验证（2026-12-14）

在 paw 上增加两层 signal（TOP/IN1/IN2/BOTTOM，层 ID 1/15/16/2），demands 允许
`[1,15,16,2]`；通孔焊盘/过孔贯穿，SMD 仍在表层。lane 管线实测：

- `LaneAssign` **7/7**（phase 0，约 2 s）；
- `LaneDetailEmit` 首次 **6/7**（net-12 失败），用 `Rounds=6`、`RipUp=3`、
  `MaxDetour=900` 重试后 **7/7**；
- 独立 `Check` 通过（`<nil>`，约 14 s）。

结论：**四层叠层下 paw 曾达到 7/7 + Check**；原 2 层板仍 5/7。这是叠层/设计变更，不是 2 层
路由修复。

**确定性复核（2026-12-14）**：把 snapped starts/goals 排序、并加入 `Seed` 后，seed 0..10 的
稳定结果是 **5–6/7**（seed 0=5；seed 1–6/9/10=6；seed 7/8=5）。此前的 7/7 只出现在一次随机
map 顺序中，**不能作为可复现证据**；默认四层可复现结果是 **6/7**。后续 §11.15 通过
`Seed 3 + ExactFallback` 复现了 7/7 + `Check`。

### 11.13 4 层候选 DRC 与回归（2026-12-14）

- **DRC 不可用**：本机没有 `kicad-cli`（PATH 与标准安装位置均未找到）；4 层候选是合成 stackup，
  原始 paw `.kicad_pcb` 只有 2 层，`ExportRoutedBoard` 读取原板铜层，无法导出 4 层路线。
  因此 4 层候选的 DRC 状态是 **unavailable，不是通过**；需要装有 KiCad 且生成 4 层源板后再跑。
- **回归**：两层 19 例 **16/19**（与 corpus-v22 一致）；四层 5 例 **3/5**（与
  fourlayer-budget4m 一致）。默认路径无回归。
- 注：带 `-multi-pad` 的 7/18 是另一 demand 模型，不是基线回归。

当前结论：4 层默认（无 fallback）为 5–6/7；`Seed 3 + ExactFallback` 可复现 **7/7 + Check**
（§11.15）；KiCad DRC 当时待外部环境（已在 §11.17 补测 `passed`）；2 层仍 5/7。默认路径不变。

### 11.14 4 层 KiCad 源板与导出（2026-12-14）

- **源板**：在 paw 源板上加入 `In1.Cu`/`In2.Cu`（KiCad 层 ID 4/6）和 4 层 stackup，生成
  `artifacts/pcb-corpus/boards/badjeff__paw3395-pcb__paw3395-4layer/unrouted.kicad_pcb`；
  `board.kicad_pro` / `SOURCE.json` 一并复制。
- **导出**：4 层 lane 候选（demands `[1,15,16,2]`）经 `training/corpus.ExportRoutedBoard`
  导出到 `artifacts/rl/paw-4layer-export/routed.kicad_pcb`：F.Cu 167、In1.Cu 184、In2.Cu 170、
  B.Cu 340 段；无 via。注意：该文件来自一次非确定性的 7/7 运行，已被 §11.15 的 seed3 导出
  取代。
- **DRC**（当时）：`unavailable`，原因 `kicad-cli not found in PATH (set KICAD_CLI to override)`。
  有 KiCad 的机器可设置 `KICAD_CLI` 或把 `kicad-cli` 放入 PATH 后重跑；导出器会以 JSON 基线
  区分新/已有违规。本机安装 KiCad 10.0.9 后对 seed0 板补测结果见 §11.17。
- **确定性**：排序 starts/goals 后默认 **5/7**；`Seed` 0..10 稳定为 **5–6/7**（seed 0=5，
  1–6/9/10=6，7/8=5）。7/7 需要 `ExactFallback` + 固定 seed（见 §11.15）。
- **回归**：两层 16/19、四层 3/5，与基线一致。

### 11.15 可复现 7/7 recipe（2026-12-15）

- 扩大 seed 11–25（无 fallback）：全部 5–6/7（多数失败 net-12，少数 net-8/net-10），没有直接 7/7；
- 新增 `LaneDetailOptions.ExactFallback`：lane detail 失败后，对已选路线用 4 层
  `routeCandidates` 做精确 fallback；
- **seed 0..25 + `ExactFallback` 扫描**：**10/26 个 seed 达到 7/7**（0, 3, 5, 7, 8, 12, 17,
  19, 21, 22）；其余 6/7（失败 net-12）；
- **默认排序（Seed 0，无需非零 seed）+ `ExactFallback: true` → 两次运行均 7/7 +
  `Check <nil>`**（约 32 s/次）；失败网 net-8 由 fallback 补齐；
- 导出到 `artifacts/rl/paw-4layer-export-seed0/routed.kicad_pcb`：F.Cu 73、In1.Cu 368、
  In2.Cu 142、B.Cu 3，共 586 段，无 via；KiCad 10.0.9 DRC 复核为 `passed`（0 error 违规，
  见 §11.17）；
- 此前 seed3 导出（767 段）保留作对照；
- 回归仍为两层 16/19、四层 3/5。

结论：**四层 7/7 已可复现且不需要固定非零 seed**（默认分配 + 精确 fallback），导出板
KiCad DRC 0 error 违规（§11.17）。

### 11.16 显式 4 层分配（2026-12-15）

根因对比显示：失败 seed 都把 net-4（MOSI）与 net-12（nCS）分到同一层，精确发射先布 net-4
后封死 net-12。按通过 seed 的层规律固定 4 层 plan，并给 `LaneFlowNet` 增加 `NoVias`（固定层
网络在顺序分配时禁止 via）：

| 网络 | 层 |
|---|---|
| net-4, net-5 | IN1 (15) |
| net-10, net-12 | IN2 (16) |
| net-6, net-7 | TOP (1) |
| net-8 | TOP (1) + IN1 (15) via |

实测（默认 Seed 0 + `ExactFallback: true`）：两次运行均 **7/7 + `Check <nil>`**（约 30 s/次），
不再依赖 seed 搜索；net-4/net-12 分处 IN1/IN2，同层冲突消失。2 层仍 5/7；回归 16/19、3/5。
seed0 导出板与这个层 plan 一致。

### 11.17 4 层导出板 KiCad DRC（2026-12-15）

- 本机安装 KiCad 10.0.9，持久设置用户环境变量
  `KICAD_CLI=C:\Users\85124\AppData\Local\Programs\KiCad\10.0.9\bin\kicad-cli.exe`；
- 用 `training/corpus.ExportRoutedBoard` 对 `artifacts/rl/paw-4layer-export-seed0/routed.kicad_pcb`
  重跑导出与 `kicad-cli pcb drc --format json --severity-error`：
  - **DRC status = `passed`**，`violations = 0`、`unconnected_items = 0`、`baseline = 0`、`new = 0`；
  - `routed-drc.json` / `baseline/baseline-drc.json` 的 `kicad_version = 10.0.9`；
  - 导出板 586 段、0 via（F.Cu 73、In1.Cu 368、In2.Cu 142、B.Cu 3）；
  - 源板基线同样 0 error 违规；
- 按既有导出约定，`routed.kicad_pro` 放宽 `unconnected_items`/`track_dangling`/`via_dangling`，
  且 DRC 只跑 error severity；因此“DRC 0 违规”不替代 `pcbsolve.Check` 的连通验收。
- 2 层仍 5/7；回归两层 16/19、四层 3/5。

### 11.18 扩展 lane 文件测试数据（2026-12-15）

除 paw 的 7 条 demand 和原 `testdata/` 的 12 个默认求解器案例外，新增
`pkg/pcbsolve/testdata/lane/` 下 11 个 `TestLaneFileCases` 案例，共 57 条 demand：

- 2 层：8 网并行走廊、SMD 顶层走廊、交叉 SMD 的 via 换层、2 lane 缺口容量（3 条 demand
  仅 2 条通过，部分解不 Check）；
- 4 层：8 网 TOP/BOTTOM 全高墙体、10 网横竖交叉、SMD 顶层限制、L 形转向 6 网、拐角与
  via-走线预留 4 网、每层 1 lane 缺口的 4 lane 容量（6 条 demand 仅 4 条通过，部分解不
  Check）；
- 9 个完整案例（48 条 demand）均通过 `LaneDetailEmit` 并由独立 `Check` 复验；参数单位为 mil，
  规则与 paw 同量级（clearance/trackTrack/copperToEdge 7.87、最小线宽 9.84、via 31.5/15.75）；
- 这些是合成单元数据，不是公开 corpus 板，也不构成 KiCad DRC 或现场证据。

### 11.19 固定布局诊断、通用 opt-in 层计划与并行 detail（2026-12-16）

按“先做用户可用最小场景，再把 4 层能力通用化，再补真实语料/DRC，最后优化性能”的顺序落地：

- **用户入口**：新增只读离线 `easyeda pcb layout diagnose --board --from --out [--lane-plan]`，
  底层是 `pcbsolve.DiagnoseFixedLayout`：要求 `layout.groups` 为空，逐 demand 报告
  `routed/unrouted/partial`、冲突计数、blockers、机械发现、plane 统计、states/budget 和
  limitations；`fail/incomplete` 明确标为有界结果，不是全局不可行证明；
- **通用 opt-in 4 层计划**：新增 `LanePlanConfig`、`BuildLaneFlowNets`、`RouteLanePlan`，
  支持 per-demand `layers`、`noVias`（单层自动固定层）、`seed`、`avoidVias`、拐角/via 预留、
  `exactFallback`；全部 demand 发射后调用独立 `Check`，`complete=true` 只在 Check 通过时出现；
  显式 4 层分片测试（8 网分到 IN1/IN2）0.6 s 完成 8/8 + Check；
- **性能**：`LaneDetailEmit` 将独立 order/rip-up 轨迹并行执行，并按原 order 选最早完整成功或
  最高部分结果，保持确定性；新增双跑 `reflect.DeepEqual` 测试；
- **真实语料/DRC**：`training/corpus` 新增 `-allow-reference-drc`（仍要求 `ref_open=0` 与参考
  连通），四层扩集 `artifacts/rl/fourlayer-extended` 实测 **6 选中 / 4 verified**（基线 5/3）：
  新增 `m1geo__Pi5_PCIe__Pi5_M2_Hat` 13/13、937,722 states、DRC `preexisting`（55 条均有源板
  基线，`drcNew=0`）；Pi5_PCIe 9/9 `passed`；trellis_core 19/19 `passed`；valletw 19/19
  `preexisting`（8 条）；Kobold 4M `state-budget`、waterloo 4M `candidate-search-limited`；
  新增 `drc_integration_test.go`，在 `KICAD_CLI` 存在时验证干净导出板 baseline/routed DRC JSON
  均 0 违规、越界走线被分类为 `failed` + 新违规；缺 KiCad 时明确 `t.Skip`，不补签通过。
- **未完成研究**：连续 45° channel router / via 站点联合优化仍是 planned，不声称已实现；2 层
  paw 精确 **5/7** 边界不变。

### 11.20 下一轮优先级落地（2026-12-16）

按“4 层快照适配 → 诊断增强 → 自动层分配/re-layer → 语料导入 → 性能剖析”实施：

- **4 层 snapshot adapter**：`pcb.layers.list` 响应现捕获 `boardSnapshot.Stackup`
  （TOP + 启用的内层 + BOTTOM，保留 SIGNAL/PLANE 和可选 net）；`boardSnapshotToModel` 接受
  2..4 层，4 层必须带有序栈，PLANE 层需显式或同层唯一铜网，歧义/缺失 fail-closed。CLI 测试
  覆盖 4 层 THT 快照 + `diagnose --lane-plan` 把两网络分别锁到 IN1/IN2 后 `complete=true`；
- **诊断增强**：`DiagnoseFixedLayout` 增加 `conflictSummary`（按 demand/category/kind/layer/
  object 聚合）、`causes`（动作建议）和 `capacity`（`LaneMaxFlow` 8 相位 cell 级容量、
  maxFlow 与 binding cut；仅在 ≤64 demand 且网格 ≤60k cells 时运行，否则在 limitations 说明
  跳过）；
- **自动层分配/冲突驱动 re-layer**：新增 `AutoRouteLanePlan`：从当前显式或全允许层计划开始，
  对首个失败 demand 按当前层使用量升序尝试单层 re-layer，只接受评分严格提升的候选，默认最多
  8 次（硬上限 32），确定性输出 attempts/relayered/advice；同时修复 `ExactFallback` 忽略
  计划层约束的问题（`LaneDetailOptions.Restrictions` 强制 fallback 在计划层内且遵守 NoVias）；
  CLI `--lane-auto` 接入，4 层交叉回归案例先故意同层失败，再自动 re-layer 到 2/2 + Check；
- **真实语料**：导入器支持保守 `custom` pad 轴对齐包围矩形（锚点 + 支持 primitive，旋转/
  未支持 primitive fail-closed）和重复 footprint 位号 `#N` 重命名并写 note；
  `-allow-reference-drc` 四层筛选从 5 选中提升到 **10 选中**；10 板 4M/90s 实测
  `artifacts/rl/fourlayer-expanded` **6 verified / 10 选中**（新增 Doorman_slot 14/14
  `preexisting` 6、audio_header 8/8 `passed`；sc14cvmdect 44 demand 4M joint-state-budget；
  Fluxpad 90s timeout；Kobold 90s timeout、240s 档为 4M state-budget），详表见
  `training/corpus/README.md`；
- **性能**：新增 `BenchmarkRouteLanePlanFourLayerCrossTen` 与分阶段 benchmark。初始
  `four-layer-cross-ten` 实测（3 次）总 `RouteLanePlan` ~2.54 s，其中 `LaneAssign` ~2.05 s
  （约 80%）、`LaneDetailEmit` ~0.43 s、`BuildLaneFlowNets` ~0.002 s；pprof 显示约 52% 在
  viaClear、39% 在 `segmentClearObserved`。没有继续盲目加并发（并行 phase 实测退化到
  ~4.5 s 已回退），改为两级缓存：
  1. `viaClear` 与层无关，每格只检查一次（4 层从 6 次/格降为 1 次/格）→ assign ~0.98 s；
  2. `buildLaneBaseGrid` 缓存某 phase 的 passable/边/via 基础图，`LaneAssign` 在同一 phase 的
     full 与逐网 max-flow 间复用（仅按 Blocked/BlockedVia/Nets 过滤）→ assign ~0.18 s。
  缓存后 benchmark（5 次）：总 `RouteLanePlan` ~0.31 s，assign ~0.20 s，detail ~0.11 s，
  build ~0.002 s（缓存前 assign ~2.05 s，整体约 2.54 s）。
- **对角边交叉修正**：lane 图在每层为每个单位方格增加一个共享容量 1 的**中心节点**，
  两条对角边（以及经由中心的转向）都必须经过该节点，无法再以“无共享 cell 的对角边”相互
  穿越；`LaneMaxFlow.PathCenters` 记录每条路径消耗的中心资源，`LaneFlowRequest.BlockedCenters`
  让 `LaneAssign` 在顺序分配时封锁已用中心。新增合成测试：限制为 4 个可通行 cell 时，
  对角穿行 flow=1 且记录中心 `(30,30)`/layer 1；再次调用并 BlockedCenters 后 flow=0。
  全部 lane 文件案例（含交叉 10 网与 SMD via 交叉）继续通过。
- **配对容量与端口吸附修正（2026-12-16）**：`LaneMaxFlow` union 流允许端点互换，可能高估
  配对容量（如单层交叉案例 union=2 但配对顺序 flow=1）。容量诊断现同时运行 union 与
  `laneAssignPhase` 配对顺序流，报告 `unionMaxFlow`、`pairedFlow`、`maxFlow`（取 paired），
  并在 union 足够但 paired 不足时给出配对/顺序/端口/交叉冲突建议；`LaneFlowResult` 的
  `Paired` 与配对下界分开理解。端口 snap 改为只接受最近 lane cell：该 cell 被障碍或前序
  路线占用即端口不可用，不再在 ±3 邻域静默换点；不同 start/goal 端口吸附到同一 cell 时
  移除重叠（除非原始端口点完全重合），避免零长度伪连接。新增内部回归：4 cell 小板上
  union max-flow=2、配对 flow=1，端口被占后第二网不可用；既有 lane 案例全部通过。
- **容量 cut 与自动层计划**：`LaneFlowResult.CutCells` 和 `LaneCapacityDiagnosis.Cut` 现保留每个
  cut cell 的 `layer`/`point`（`LaneCutCell`），容量建议直接列出层；`AutoRouteLanePlan` 用
  binding cut 层降权后按层使用量排序候选层，并输出 `CutLayers`；全部 demand 都 NoVias 时容量
  探测自动关闭跨层 via 边，混合 NoVias 时保持全局近似并记录建议。
- **CLI 退出码与预算**：`pcb layout diagnose` 增加 `effectiveStatus`（`pass` / `lane-pass`），
  默认诊断未通过但 lane 方案 complete 且独立 Check 通过时返回 0 并在 stderr 说明；新增
  `--timeout` 与 `--lane-auto-attempts`（1..32，默认 8）。默认路径、确定性不变。


### 11.21 超时控制、端口走廊候选与配对容量自动换层（2026-12-17）

- **context 传播**：新增 `LaneMaxFlowContext` / `LaneAssignContext` 及内部 context 版本；在相位、
  order、net、grid 构建和 max-flow 增广循环检查取消，`LaneDetailEmit` 的 order/fallback 也检查
  ctx。`LaneMaxFlow` / `LaneAssign` 旧签名保留（内部 background）。取消时返回最佳部分结果并标记
  `LaneAssignment.Interrupted` / `LanePlanResult.Incomplete` / `LaneCapacityDiagnosis.Incomplete`；
  `RouteLanePlan` 未完成独立 Check 不会写 `complete=true`，CLI `--timeout` 在 lane 阶段也写出
  `effectiveStatus=incomplete` 的有界 JSON。
- **nearest-cell snap 复验与端口走廊候选**：严格只取最近 cell 实测导致 paw 4 层显式 4 层计划
  assignment 7→5/7；改为端口优先最近 cell（半格边界含并列候选），最近格被障碍/已用 cell 占用
  时从 `EscapePort.Run` 走廊生成距走廊 ≤1 pitch 且几何可通行的候选 lane cell，不再做 ±3 任意
  邻域搜索；仍不可用记录在 `LaneFlowResult.PortIssues`（`occupied`/`no-clear-lane-cell` 等）。
  paw 4 层显式计划 assignment 恢复 7/7（同条件模拟旧 ±3 为 6/7，严格 nearest-only 为 5/7）。
  `fourlayer-expanded` 10 板默认 lane assignment（每例 20s 上限）实测 5 板完整：audio_header
  8/8、M2_Hat 13/13、Pi5_PCIe 9/9、trellis_core 19/19、valletw 19/19；其余为有界部分或超时
  （Doorman_slot 7/14、waterloo 29/32、sc14 8/44、Fluxpad 2/33、Kobold 18/35，后三者为 20s
  截断，不代表容量结论）。这些是诊断输出，不是整板通过或 DRC 证据。
- **精确 detail 边界修正**：上述 paw 4 层显式计划在当前 `LaneDetailOptions.Restrictions` 下
  assigned 7/7 但 detail/ExactFallback 仅 6/7（net-12 被限制在 IN2 且与 net-10 精确共存失败）；
  §11.15/§11.16 的 7/7+Check 结论依赖此前 fallback 扩层，不能作为当前固定计划证据。
  `AutoRouteLanePlan` 在该显式计划上 1 次 trial 将 net-12 换到 BOTTOM 即 **7/7 + 独立 Check 通过**
  （约 13s，`pairing-order` 容量指引），说明自动 re-layer 能补足该固定计划边界。
- **配对容量探测与自动 re-layer 增强**：新增共享 `probeLanePlanCapacity`（union+paired 顺序流，
  记录 `conflict`/`unassigned`/`incomplete`，支持 cell/phase/order 上限与 ctx）；诊断 8 相位/
  全 orders，`AutoRouteLanePlan` 每配置缓存探测并最多采样 4 orders 限流，仅 `cell-capacity`
  冲突的 `CutCells` 作为 cut 层指引，`pairing-order` 单独报告。自动候选从单网贪心扩展为：
  失败 demand 轮转分配 trial 预算，支持单层 `relayer` 与受限两网 `swap`（双方允许对方层），
  attempt 记录 `Kind`/`Peers`/`PeerLayer`/`Failure`/`RemainingBudget`；仍确定性且只接受严格
  评分提升。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）与 `internal/app` 相关测试通过；新增取消回归、端口走廊
  回退/`PortIssues`、swap action 与预算轮转回归；默认回归基线两层 16/19、四层 3/5、paw 两层
  精确 5/7 保持不变。

### 11.22 对角 lane 净距建模与 paw 显式 7/7 精确复验（2026-12-17）

- **问题与模型**：cell 互斥只能保证共享 cell 不重叠；两条平行对角 lane 或相邻对角-正交 lane
  的最小中心距是 `pitch/sqrt(2)`。paw 的 pitch=20、线宽 9.84、`TrackTrack`=7.87 时要求间距
  17.71，而 `20/sqrt(2)=14.14 < 17.71`，原 lane 图会生成精确净距不合法的路径（实测 net-4/5、
  net-7/8、net-10/12 均出现 14.142 间距违规）。现由 `laneTrackSpacing` 计算
  `width + trackSpacing(Rules)`，仅当 `pitch/sqrt(2) >= spacing` 时生成对角边；否则省略对角边、
  仅保留 cell 互斥的正交边（最小间距 `pitch`），并用 `LaneFlowResult.DiagonalEdgesDisabled`
  标记、在容量诊断 `limitations` 说明。`pitch < spacing` 本身不足时也记录保守性提示。
  对角交叉中心节点资源继续保留，在间距足够的网格上测试；新增“不安全对角边被省略”和“两条
  相邻平行对角 lane 由 flow=2 降为 flow=1、窄线宽恢复 flow=2”的回归。
- **lane 文件案例回归**：11 个 lane 文件案例（含 10 网交叉、L 形转向、预留、容量缺口）在
  20 mil/9.84 mil 规则下改用正交 lane 图后，assign 与 exact 期望全部保持；新增对角缺口测试
  验证 `DiagonalEdgesDisabled`。benchmark `four-layer-cross-ten` 总耗时约 0.26 s（原约 0.31 s）。
- **paw 显式计划精确复验**：
  - 原显式计划把 net-4/5 放 IN1、net-10/12 放 IN2、net-6/7 放 TOP、net-8 放 TOP+IN1；
    在 20 mil 正交 lane 模型与 `LaneDetailOptions.Restrictions` 下，lane assignment 为 7/7，
    但精确 detail 仍为 **6/7**，失败网 net-12 在 IN2 与 net-10 的精确共存失败（Seed 0 及
    0..10 扫描都为 6/7 或更差，net-12 始终失败；这不是 diagonal lane 违规，而是该固定双层
    分配在当前 45° 精确路由器/有界 detour 下的边界）。§11.16 的 7/7+Check 旧结论继续按
    §11.21 视为 fallback 扩层时代的陈旧结果，不作当前证据。
  - 把 net-12 改到 BOTTOM（net-4/5 IN1、net-10 IN2、net-6/7 TOP、net-8 TOP+IN1）后，
    **两次 `RouteLanePlan` 均 assigned=7/7、routed=7/7、complete=true、checked=true、
    CheckError 为空**（约 2.2–2.7 s/次，默认 Seed 0 + `ExactFallback`），这是当前对角净距
    模型下可复验的显式 7/7 计划。AutoRouteLanePlan 的 1 次 trial 换层结果与此一致。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）与 `internal/app` 相关测试通过；`go build`、`go vet`、`gofmt`、
  UTF-8/LF 检查通过。默认路径与两层 16/19、四层 3/5、paw 两层精确 5/7 基线未改。

### 11.23 精确 detail 失败诊断、45° chamfer guide 与 blocker 拆线搜索（2026-12-17）

- **45° chamfer guide**：`LaneDetailOptions.GuideChamfer` 默认 `pitch/2`（负值禁用）；新增
  `laneGuideVariants` 先尝试把 cell guide 的 90° 转角转成 45° 切角（`chamferLane`），失败再回退
  原始 cell polyline。`laneGuideCost` 保持原 point-distance 语义，新增回归验证切角为 (10,10) /
  45° 且禁用时只返回 raw guide；原有 lane 文件案例 exact 回归保持。
- **blocker 拆线搜索**：`laneDetailOrderRounds` 改为有界 FIFO 拆线轨迹（`Rounds` 上限、order key
  去重），失败网/blocker 来自同层精确 blocker 诊断；生成“失败网+全部 blocker”“blocker 先于失败网”
  以及逐 blocker 单拆分支，避免旧实现只在两个顺序间循环。`laneDetailRipUpOrders` 有单元回归；
  `laneBlockerDetails` 按同层 route 计算到失败 lane path 的最小 centerline distance，并按距离排序。
- **结构化失败诊断**：`LaneDetailFailure`（`DemandID`/`Reason`/`Layer`/`Detail`/`Blockers`）贯穿
  `laneDetailRouteDetailed` → `laneDetailOrderDetailed` → `LaneEmitResult.FailureDetails` →
  `LanePlanResult.FailureDetails`（JSON `lane.failureDetails`）；`Failed` 写含 blocker 的摘要。
  原因区分 `exact-same-layer-conflict`、`no-path-within-bounds`、`state-budget`、`grid-limit`、
  `via-sites-unavailable`、`via-clearance-conflict`、`empty-lane-path`、`too-many-layer-changes`、
  `unknown-pad`、`not-selected`，ExactFallback 无候选/被 checker 拒绝时在 `Detail` 追加说明。
  新增内部测试覆盖 chamfer guide、同层 blocker 归因与拆线顺序、空路径失败详情；`RouteLanePlan`
  外部回归校验 `failureDetails` 与 failed demands 对齐。
- **paw 原显式计划复验**：原 net-10/net-12 同在 IN2 的固定计划仍为 assignment 7/7、detail/fallback
  6/7，但失败原因已明确为 `exact-same-layer-conflict`：`net-12` 在 L16 被已选 `net-10` (net SCLK)
  blocker 阻挡，最小 centerline distance 约 6.57 mil；detail 的单腿返回 `no-path-within-bounds`
  （2333 states），ExactFallback 返回无候选。`Rounds=6/RipUp=3/MaxDetour=900` 与
  `Rounds=8/RipUp=4/MaxDetour=900/MaxStates=600000` 仍保持该有界 6/7 结果。修正后的显式计划
  （net-12 改 BOTTOM）继续 `assigned=7/7, routed=7/7, complete=true, checked=true, CheckError=空`
  （约 2.7 s）；`four-layer-cross-ten` benchmark 约 0.25 s。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）与 `internal/app` 相关测试通过；`go build`/`go vet`/`gofmt`/
  UTF-8/LF 检查通过。默认路径及两层 16/19、四层 3/5、paw 两层精确 5/7 基线不变。

### 11.24 Blocker 替代路线搜索与 Auto blocker 目标（2026-12-17）

- **blocker 替代路线**：`laneDetailOrderRounds` 的失败分支在原有顺序拆线之外，对每个 blocker 增加
  替代路线尝试：以失败网 `assignment.Paths[f]` 为 lane corridor 生成 `laneDetailAvoid`，在
  `laneDetailRouteDetailedWithAvoid` 中叠加 `laneAvoidCost`（距离 corridor 一个 pitch 内线性惩罚，
  权重 2.0；仅软代价，硬净距 checker 不变），并启用 `laneGuideVariantsFor(..., alternate=true)`
  增加 `chamfer/2`、`chamfer/4` 45° guide 变体。失败网/blocker 两种先后顺序都会尝试，attempt key
  包含顺序、避让目标与权重、alternate/guide 信息并去重，仍受 `Rounds` 有界；失败详情追加
  `rip-up/alternative attempts=<n>`。`laneAvoidCost` 与 guide 变体单元测试覆盖。
- **Auto 利用 blocker 诊断**：`laneAutoTargets` 先列失败 demand，再把 `FailureDetails` 中
  `exact-same-layer-conflict` 或带 `Blockers` 的失败所指向的 blocker demand 加入目标队列（去重、
  保持请求顺序）；当失败网只允许单层而 blocker 可移动时仍能尝试移动 blocker。`guidance` 追加
  `detail failure <failed> blocked by <blocker>: <reason>`，`LanePlanAttempt.Failure` 细分为
  `detail-failed:<reason>`。`TestLaneAutoTargetsIncludeSameLayerBlockers` 覆盖目标扩展与摘要。
- **paw 显式计划复验**：原 net-10/net-12 同在 IN2 的计划仍为 assignment 7/7、detail 6/7；失败详情
  仍为 `exact-same-layer-conflict`（blocker net-10/SCLK@L16，距离 6.57 mil），并显示该轨迹执行了
  `rip-up/alternative attempts=3`，未找到替代精确路线（约 14.5 s）。修正计划 net-12 改 BOTTOM
  继续验证为 **assigned=7/7, routed=7/7, complete=true, checked=true, CheckError=空**
  （约 2.8 s）；`AutoRouteLanePlan(maxAttempts=4)` 在旧计划上首 trial `relayer net-12 layer=2`
  即 complete/checked 通过（约 19.7 s，含首次失败计划的替代搜索）。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）与 `internal/app` 相关测试通过；新增 `laneGuideVariantsFor`/
  `laneAvoidCost`/Auto blocker 目标回归；`four-layer-cross-ten` benchmark 约 0.27 s（与 0.25–0.26 s
  同量级）。默认路径及两层 16/19、四层 3/5、paw 两层精确 5/7 基线不变。

### 11.25 多候选 blocker 替代路线、已选精确路线避让与 Auto blocker 优先（2026-12-17）

- **多候选 blocker route**：`laneDetailRouteCandidatesWithAvoid` 支持候选模式表：
  主 guide + 主避让权重、零/低权重自身 guide（允许偏离 lane guide 以绕开失败网走廊）、
  1/4 与 2 倍避让权重、交替 45° chamfer 切角与原始 guide；每腿最多收集 3 个去重候选，
  `no-path-within-bounds` 立即终止（路径可达性与额外代价无关），每腿 solve 次数有界（候选数+3）。
  `laneDetailOrderDetailedWithAvoid` 对含 blocker 避让的 demand 递归尝试候选，选择使后续
  demand 完整通过的分支，否则保留路由数最多的部分分支；不再把 blocker 替代路线限制为单一路径。
- **已选精确路线避让**：除失败网 lane corridor 外，`avoidSelected` 会把已选候选的精确 route
  polyline 按 `opts.Pitch` 重采样（最多 32 点，`resampleLaneRoute`）加入 `avoidGroups`，
  `combinedAvoidCost` 聚合多个避让走廊的软代价；不改变任何 exact clear/checker 约束。
- **专用端到端 fixture**：新增 `testdata/lane/blocker-detour-two/{board,request}.json` 与
  `TestLaneDetailBlockerAlternativeRouteFixture`：上下两个单轨缺口，初始单 order 失败报告
  `dB` `exact-same-layer-conflict` blocker `dA`；`Rounds=2` 替代路线让 `dB` 走上缺口、`dA` 绕下缺口，
  两条路径独立 `Check` 通过。测试同时断言多候选返回 ≥2 条不同路线（缺口上/下）以及
  selected-route 重采样避让代价非零。
- **Auto blocker 优先动作**：`laneAutoTargets` 调整顺序为 `FailureDetails` 指向的 blocker 先于
  失败 demand（失败详情无 blocker 时保持仅失败 demand）；round-robin 预算仍覆盖全部目标。
  `TestLaneAutoTargetsIncludeSameLayerBlockers` 更新期望 blocker 优先 `[blocker, failed]`。
- **paw 复验**：原计划（net-10/net-12 同 IN2）仍为 assignment 7/7、detail 6/7，失败详情
  `net-12 exact-same-layer-conflict blocked by net-10@L16`（distance 6.57 mil，`gw=0.2 aw=0`，
  `rip-up/alternative attempts=3`，约 11.6 s，较上一轮 14.5 s 下降）；修正计划 net-12 改 BOTTOM
  继续 `assigned=7/7, routed=7/7, complete=true, checked=true`（约 2.75 s）。`AutoRouteLanePlan`
  在旧计划上因 blocker 优先改为首 trial `relayer net-10 layer=2` 即 complete/checked 通过
  （约 16.9 s，relayered=[net-10]），此前为移动 net-12。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）与 `internal/app` 相关测试通过（`pkg/pcbsolve` 约 12.6 s，含新
  fixture）；`go build`/`go vet`/`gofmt`/UTF-8/LF 检查通过；`four-layer-cross-ten` benchmark 约
  0.264 s。默认路径及两层 16/19、四层 3/5、paw 两层精确 5/7 基线不变。

### 11.26 多候选多样性、3 网递归候选 fixture 与 Auto blocker 优先 fixture（2026-12-17）

- **候选多样性**：`laneDetailRouteCandidatesWithAvoid` 在找到一个去重候选后，会把该腿 route
  重采样 polyline 加入 `diversify` 软避让组（`laneDetailDiversityWeight=8`），使后续模式优先
  寻找不同拓扑路线；结合主/零/低权重 guide、多档 avoid 权重与 alternate chamfer，每腿最多 3 个
  去重候选、`maxSolves=maxCandidates+3`，`no-path-within-bounds` 立即停止。`laneDetailOrderDetailedWithAvoid`
  对 blocker 候选递归尝试并选择能完整通过的候选分支。
- **3 网递归 fixture**：新增 `testdata/lane/blocker-cascade-three/{board,request}.json` 与
  `TestLaneDetailThreeNetworkCascadeFixture`：墙 x=600..640 在上/中/下 y=920/520/120 留三个单轨
  缺口；初始 order `[dA,dB,dC]` 中 `dA` 经上缺口阻断 `dB`（detail `exact-same-layer-conflict`，
  blocker `dA`）；`dB` 选中后 `dA` 候选包含中缺口（`dC` 无路）与下缺口（`dC` 可布）。回归断言
  首候选阻断 `dC`、后续候选放行 `dC`，且 `Rounds=2` 递归分支发射 3/3 并通过独立 `Check`。
- **Auto blocker 优先 fixture**：新增 `testdata/lane/blocker-layer-auto/{board,request}.json` 与
  `TestAutoRouteLanePlanPrioritizesBlockerLayerFixture`：两层板 L 形通道宽 80 mil，需求线宽
  13 mil 使精确间距 20.87 > lane pitch 20；初始 `dA/dB` 同 L1 时 lane assignment 2/2 但精确
  detail `dB` 报告 `exact-same-layer-conflict blocked by dA@L1`（distance 7.07 mil）。`dA` 允许
  L1/L2、`dB` 仅 L1；`AutoRouteLanePlan` 首 trial 即 `relayer dA -> L2` 并 `complete=true,
  checked=true, relayered=[dA]`，显式验证 blocker 优先动作（约 5.2 s）。
- **既有 fixture 与回归**：`blocker-detour-two` 继续通过（初始失败 detail + `Rounds=2` 替代路线
  2/2 + Check、多候选 ≥2、selected-route 避让代价）；`TestAutoRouteLanePlanPrioritizesBlockerLayerFixture`
  与 `TestLaneDetailThreeNetworkCascadeFixture` 分别约 5.2 s / 5.6 s 通过。paw 原计划复验仍
  assignment 7/7、detail 6/7（`net-12 exact-same-layer-conflict blocked by net-10@L16`，6.57 mil，
  rip-up attempts=3，约 13.3 s）；Auto 在旧计划上仍首 trial 移动 blocker `net-10 -> L2` 得到
  7/7 + Check（约 19.0 s）。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）与 `internal/app` 相关测试通过；`go build`、`go vet`、`gofmt`、
  UTF-8/LF 检查通过；`four-layer-cross-ten` benchmark 约 0.26 s 量级。默认路径及两层 16/19、四层
  3/5、paw 两层精确 5/7 基线不变。

### 11.27 有界分支评分、失败尝试记录与失败网/后续 demand 候选分支（2026-12-17）

- **分支评分**：`laneDetailBranchScore` 采用 `len(selected)*1000 - len(Blockers)*10`，并按
  失败原因扣分（`state-budget`/`grid-limit` −5，via 类 −3，`exact-same-layer-conflict` −2，
  `no-path-within-bounds` −1）；递归在多个候选分支中保留最高分部分解，同分保留较早候选。
- **失败尝试记录**：新增 `LaneDetailBranchAttempt`（`demandId`/`candidate`/`layer`/`routed`/
  `failedDemandId`/`failureReason`/`score`/`selected`）与 `LaneDetailFailure.Branches`；递归按
  深度优先顺序记录父候选尝试及其嵌套子尝试，最佳分支标记 `selected=true`。失败摘要/JSON
  （`lane.failureDetails[].branches`）可直接看到每个候选为何失败、路由数及分数。
- **失败网/后续 demand 有界分支**：递归规则由仅有 blocker 多候选改为：blocker 候选上限
  `laneDetailBranchCandidates=3`；替代尝试中失败网及后续 demand 候选上限
  `laneDetailSecondaryCandidates=2`（初始普通尝试仍单候选，保持默认路径与性能）；仍受每腿
  `maxSolves=maxCandidates+3` 与 `no-path-within-bounds` 早停约束。
- **回归断言**：`TestLaneDetailThreeNetworkCascadeFixture` 增加：
  - 非 avoid demand 在 alternate 模式可返回 ≥2 个有界候选；
  - 将 `dC` path 置空强制其持续失败时，`dA` 候选分支被记录且含多个候选/分数，恰有最佳分支
    `selected`；`dA` 候选索引≥1 且 score 非零；
  - `TestLaneDetailEmptyPathFailureDetail` 断言 `Branches` 记录被选中且 routed=0。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）通过（`pkg/pcbsolve` 约 28.3 s，含三个专用 fixture；单测
  cascade 约 9.3 s、Auto blocker fixture 约 6.9 s、blocker-detour-two 约 4.9 s）；`internal/app`
  相关测试通过；`go build`/`go vet`/`gofmt`/UTF-8/LF 检查通过；`four-layer-cross-ten` benchmark
  约 0.28 s。默认路径及两层 16/19、四层 3/5、paw 两层精确 5/7 基线不变。

### 11.28 递归全局 branch budget、Branches 上限与候选路由缓存（2026-12-18）

- **全局 branch budget**：`LaneDetailOptions.MaxBranchStates`（默认 128，`LanePlanConfig` 同名
  JSON 可配）在每条 order/rip-up 轨迹内共享一个 `laneDetailBudget`，每次候选分支求值（含多候选
  与单候选）先 `take()`；耗尽后停止展开，失败置 `BranchBudgetExhausted=true`、reason
  `branch-budget`（保留已有最佳部分分支并附加已耗尽 detail），`LaneEmitResult.BranchStates` 与
  `LanePlanResult.branchStates` 报告本轨迹用量。
- **Branches 记录上限**：`LaneDetailOptions.MaxBranchRecords`（默认 32）限制每个
  `LaneDetailFailure.Branches`；超过后不再追加记录并置 `BranchesTruncated=true`；预算耗尽同样
  置 `BranchesTruncated=true`。递归保留确定性深度优先记录、`selected` 最佳分支与评分。
- **候选路由缓存**：`laneDetailRouteCandidatesWithAvoid` 按
  `(board semanticHash, step, demand id/net/from/to/width/layers/maxVias, lane path, selected exact
  routes/vias, avoids, pitch/guideWeight/guideChamfer/detour/states, alternateGuides, avoidSelected,
  avoidWeight, maxCandidates)` 的 FNV-128 key 缓存成功与失败结果并返回克隆；direct helper 调用未设
  cache 时保持无缓存。后续 §11.29 将缓存放进每条 order/rip-up 轨迹并预计算 key。
- **回归断言**：`TestLaneDetailThreeNetworkCascadeFixture` 断言成功路径
  `0 < BranchStates <= 32` 且不外溢、1 状态预算触发 `branch-budget` + `BranchBudgetExhausted` +
  `BranchesTruncated`、`MaxBranchRecords=1` 时记录 ≤1 并置 truncated；Auto blocker fixture 断言
  initial/final `BranchStates` 在 1..128、失败 `Branches` 不超过 32 且 `BranchesTruncated=false`；
  新增 `TestLaneDetailRouteCacheReusesCandidates`（相同参数二次调用命中缓存、结果 DeepEqual）。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）通过（`pkg/pcbsolve` 约 32.2 s）；`internal/app` 相关测试、
  `go build`/`go vet`/`gofmt`/UTF-8/LF/`git diff --check` 通过；`four-layer-cross-ten` benchmark
  约 0.279 s。默认路径及两层 16/19、四层 3/5、paw 两层精确 5/7 基线不变。

### 11.29 真实 solve/state 预算、预计算缓存 key 与最佳优先剪枝（2026-12-18）

- **solve/state 预算**：`LaneDetailOptions.MaxRouteSolves`（默认 128）限制每条 order/rip-up 轨迹的
  `SolveCost` 调用次数，`MaxSolveStates`（默认 8,000,000）累计每次 `result.States`；每次 SolveCost
  前 `takeSolve()`，并把请求 `MaxStates` 裁剪到剩余 state 预算，结束后 `chargeStates`，达限即锁存
  `solveExhausted`/`stateExhausted` 并停止后续候选/模式；`LanePlanConfig` 暴露 `maxRouteSolves`/
  `maxSolveStates`。失败原因新增 `solve-budget`（优先级 5）与 `state-budget`，`LaneDetailFailure` 增加
  `SolveBudgetExhausted`/`StateBudgetExhausted`，`LaneEmitResult`/`LanePlanResult` 增加
  `RouteSolves`/`SolveStates`/`SolveBudgetExhausted`/`StateBudgetExhausted`（JSON `routeSolves`/
  `solveStates`/`solveBudgetExhausted`/`stateBudgetExhausted`）；预算耗尽同样置 `BranchesTruncated`。
- **预计算缓存 key 与增量 selected hash**：`LaneDetailEmit` 建 `laneDetailKeyState` 预计算
  board/step 前缀与各 demand+path key；递归用 `xorLaneHash(selectedHash, laneCandidateHash(cand))`
  以 O(1) 维护已选候选集合 hash；`laneDetailOrderDetailedWithBudget` 为当前轨迹预计算
  `avoidKeyTags`；`laneDetailRouteCacheKey` 的 fast path 仅拼装预计算 key + 选项 hash + selectedHash
  与 mode，选项仍每次按当前 Pitch/GuideWeight/GuideChamfer/MaxDetour/MaxStates 计算（避免陈旧）。
  缓存改为 per-order/rip-up 轨迹（`laneDetailOrderRounds` 创建，复用预置 cache）以保持并行 order
  的预算确定性；`cloneLaneCandidates` 深克隆 Routes/Points/Vias，缓存返回/写入不共享切片。
- **最佳优先剪枝**：多候选分支由 `laneDetailCandidateOrder`/`laneDetailCandidatePriority` 按
  “相对 lane guide 的超额绕行长度 + via 数×pitch + 避让点邻近度（4×pitch 内线性惩罚）”升序探索，
  同分保持原 candidate 索引稳定（不修改候选数组）；无额外 SolveCost。`rec` 用 visited
  `(pos, selectedHash)` 集合剪枝重复状态（原因 `duplicate-state`），预算跳过/重复分支在
  `LaneDetailBranchAttempt` 标 `Pruned=true`、`PruneReason`（`branch-budget`/`duplicate-state`）；
  `Branches` 记录仍受 `MaxBranchRecords` 截断。说明：成功分支立即返回，因此评分上界不能安全剪枝
  仍可能成功的候选，剪枝仅做结构/预算层面的 sound 跳过。
- **回归断言**：`TestLaneDetailThreeNetworkCascadeFixture` 新增：
  - `MaxRouteSolves=1`：`SolveBudgetExhausted=true`、`StateBudgetExhausted=false`、
    `RouteSolves<=1`、`BranchesTruncated=true`、失败 `dB` 为 `solve-budget` + `SolveBudgetExhausted`；
  - `MaxSolveStates=1000`：`StateBudgetExhausted=true`、`SolveBudgetExhausted=false`、
    `SolveStates<=1000`、存在 `state-budget` + `StateBudgetExhausted` 失败详情；
  - `MaxBranchStates=1` 失败分支含 `Pruned=true, PruneReason="branch-budget"` 记录；
  - 既有记录上限/成功路径分支预算断言保留。
  新增 `TestLaneDetailRouteCachePrecomputedKey`（fast-path key 命中、深克隆防别名、avoidWeight/
  maxCandidates/alternateGuides/guideChamfer/selectedHash 任一变化 key 不同）与
  `TestLaneDetailCandidateBestFirstOrder`（返回候选索引排列且 priority 非降）。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）通过（`pkg/pcbsolve` 约 35.4 s；cascade fixture 约 12.2 s，
  Auto blocker fixture 约 6.6 s，新增 cache/best-first 单测约 0.5 s 各）；`internal/app` 相关测试、
  `go build`、`go vet`、`gofmt`、UTF-8/LF、`git diff --check` 通过；`four-layer-cross-ten` benchmark
  约 0.265 s（前值 0.279 s）。默认路径及两层 16/19、四层 3/5、paw 两层精确 5/7 基线不变。

### 11.30 纯几何 memo、SolveCost 模式去重/早停与递归 choice path（2026-12-18）

- **纯几何 memo 下沉**：新增 per-order/rip-up 轨迹 `laneDetailGeometryMemo`（`LaneDetailOptions.geom`，
  `laneDetailOrderRounds` 初始化；直接调用 `laneDetailOrderDetailedWithBudget` 或 route helper 无 geom 时
  使用调用期 local memo）。缓存全部为纯几何结果，不参与分支/solve/state 预算且不改变调度确定性：
  - `guideVariants`：key `(demandTag, layer, lo, hi, chamfer, alternate)`，复用
    `laneGuideVariantsFor`；缺省 variants 固化为 `[][]Point{nil}`；
  - `segmentClear`：key `(demandTag, layer, selectedHash)`，复用 `segmentClear` 闭包，避免每个
    combo/leg 重新扫描 board pads/vias/regions；
  - `selectedAvoidGroups`：key `(selectedHash, pitch, maxPoints=32)`，已选路线 `resampleLaneRoute`
    避让组按层缓存并复制引用到各 route 调用；
  - `viaLegalSites`：key `(demandTag, transition, req.Step, pitch, selectedHash)`，复用 viaSites 与
    `laneViaTrackClear` 过滤后的合法 site（最多 4 个）；
  - `blockerDetails`：key `(pathTag, failure.Layer, pitch, selectedHash)`，按
    `laneDetailSelectedEntry` 计算并返回拷贝；`annotateLaneFailureWithMemo` 在递归中使用。
  memo 内仅测试用 hits/misses 计数；`laneBlockerDetails` 保留 map 包装供测试/旧调用。
- **求解模式去重与早停**：抽出 `laneDetailRouteMode`/`laneDetailRouteModeKeyFor`，按有效
  extra-cost 去重：空 avoid groups 忽略 avoidWeight、guide 为空或 guideWeight=0 忽略 guideIndex/
  guideWeight、diversify 点数纳入 key；重复模式跳过且不占 `maxSolves` / `solveAttempts` / solve 预算，
  计入 `memo.modeDedup`。`laneDetailRouteReasonStopsLeg` 对 `no-path-within-bounds`、`state-budget`、
  `grid-limit` 或 `solveBudget.anyExhausted()` 立即停止该 leg 后续模式；
  `laneDetailRouteErrorStopsLeg` 对 context cancel/deadline 或预算耗尽停止；计入 `memo.earlyStops`。
- **递归 linked choice path 与候选元数据**：递归不再每候选 `cloneLaneSelected` map，而用
  `laneDetailChoice{demand, cand, prev}` 不可变链保存选择，成功/失败返回链头；递归每次构造有序
  `[]JointCandidate`（按 demand 索引排序，保持旧 `laneSelectedRoutes` 顺序）和失败 blocker entries；
  顶部 `laneDetailChoiceMap` 仅转换一次。多候选节点用 `laneDetailCandidateMetas` 一次计算
  `laneCandidateHash` 与 priority 并复用，迭代顺序按预计算 meta 排序；`laneDetailBranchScoreCount`
  供递归直接按 routed 数打分。删除不再使用的 `cloneLaneSelected`。
- **回归断言**：新增 `TestLaneDetailGeometryMemoReuseAndIsolation`（guide/clear/avoid/blocker/via
  命中与按参数/层/selectedHash 隔离，blocker 返回拷贝）、`TestLaneDetailGeometryMemoInRouteCandidates`
  （真实 route helper 两次调用结果一致且 guide/clear/avoid 命中；耗尽 solve 预算记 earlyStops+1）、
  `TestLaneDetailRouteModeDedupAndStopReasons`（有效 key 折叠与全部早停/取消原因）、
  `TestLaneDetailChoicePathSnapshot`（choice 链按 demand 排序、map 不别名）。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）通过（`pkg/pcbsolve` 约 37.2 s，含新增 2.8 s memo 集成测试）；
  定向 cascade 约 12.9 s、Auto blocker fixture 约 7.4 s、blocker-detour-two 约 5.4 s；`internal/app`
  相关测试、`go build`、`go vet`、`gofmt`、UTF-8/LF、`git diff --check` 通过；
  `four-layer-cross-ten` benchmark 3× 约 0.271 s，10× 多次运行 0.269–0.321 s（环境波动，未见明显
  回归，精准收益需后续 pprof 验证）。默认路径及两层 16/19、四层 3/5、paw 两层精确 5/7 基线不变。

### 11.31 静态障碍快照、selected 动态拆分、空间索引与缓存上限（2026-12-18）

- **静态/动态拆分**：`geometry.go` 新增 `segmentClearBase`（board/demand/layer 静态快照）与
  `segmentClearReservation`（selected 动态部分）：
  - 静态快照按 `(demandTag, layer)` 构建一次，包含 pads（预计算 prefilterRadius、padLimit、
    holeEnabled/holePointLimit、bbox）、flattened track 段（threshold/bbox）、vias
    （prefilterRadius/copperLimit/holeLimit/bbox）、blocked regions（margin、contour bbox、
    boxed）；所有精确阈值与原闭包公式逐项一致。
  - reservation 按 `(demandTag, layer, selectedHash)` 只保存 selected 中异网同层 route 线段
    （trackBase+width/2 阈值与 bbox）及异网 via（copper/hole 阈值与 bbox），不再复制板级障碍。
  - `clearFast(reservation)` 只检查静态障碍 + reservation；`clearLinearObserved` 在
    `observe!=nil` 时保留原顺序：outline → pads → tracks → vias → regions → selected
    candidate→route→via，保证诊断冲突归因不变。
- **空间索引/bbox 预过滤**：静态障碍项 >= `segmentClearIndexMinItems=24` 时构建
  `segmentClearIndex` 均匀网格（目标格数约 sqrt(items)，上限 64；跨越 >64 格或未装箱 region
  进入 `always`），查询按线段 AABB（±1e-6）遍历格子、用 stamp 去重并做条目 bbox 重叠检查；
  未建立索引/线性扫描时 track 段、reservation 线段、reservation via 均做 bbox 预过滤，pads/vias
  保留中心半径预过滤，region 保留 `bboxNearSegment`。`segmentClearObserved` 包装每次构建 base，
  lane detail memo 复用 base/reservation。内部记录 `queries`/`candidates` 供测试验证过滤比例。
- **缓存上限**：新增内部泛型 `laneBoundedMap[K,V]`（确定性 FIFO，淘汰最旧 key，保留 eviction
  计数；键更新不重复入队）。`laneDetailRouteCache` 默认
  `laneDetailDefaultRouteCacheEntries=512`（可 `newLaneDetailRouteCacheLimit` 测试）；几何 memo
  的 clears/bases/reservations/guides/selectedAvoid/vias/blockers 每张表默认
  `laneDetailDefaultGeometryEntries=256`（`newLaneDetailGeometryMemoLimit`）。memo 的 clear
  闭包现在只引用共享 base 与轻量 reservation；新增 base/reservation 命中计数。
- **回归断言**：新增 `TestSegmentClearSnapshotIndexMatchesLinear`（约 40 pad + tracks/vias/
  boxed regions + selected routes/vias，网格采样 48×38 段比较 indexed 与 linear 逐点一致；
  校验索引 queried/candidates < queries×items；同一 base 空 selected 与带 selected 的差异；
  未装箱 region 进入 always 且不被跳过）；新增 `TestLaneDetailCacheBoundsAndBaseSplit`（limit=2
  几何/route cache FIFO 淘汰、最旧 key 淘汰、base 跨 selectedHash 复用、reservation 同
  selectedHash 复用、composed clear 命中统计）。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）通过（`pkg/pcbsolve` 约 26.8 s，较上轮约 37.2 s 下降）；
  定向 fixture 约：cascade 6.8 s、Auto blocker 3.6 s、blocker-detour-two 2.9 s（上轮约 12.9/
  7.4/5.4 s）；`four-layer-cross-ten` benchmark 5× 运行约 0.150 s/op（上轮约 0.27 s，约降
  45%）；`internal/app` 相关测试、`go build`、`go vet`、`gofmt`、UTF-8/LF、`git diff --check`
  通过。默认路径及两层 16/19、四层 3/5、paw 两层精确 5/7 基线不变。

### 11.32 reservation 空间索引、跨轨迹/Auto 静态 base 共享与候选元数据缓存（2026-12-18）

- **reservation 空间索引**：抽出不可变 `segmentClearGrid`/`segmentClearBox` 通用均匀网格，
  static base（`segmentClearIndex`，>=24 项）与 selected reservation
  （`segmentClearReservationIndex`，>=8 项，segments+vias 混合 item）共用；查询状态改放在
  `segmentClearGridQuery`（`seen`/stamp/`scratch`/`queries`/`candidates`）中，由
  `segmentClearBase.newRuntime(reservation)` 为每个 `clearFast` 闭包创建 `segmentClearRuntime`
  （`baseQuery`/`resQuery`）。静态 grid/base 变为只读，可安全跨并行 order 共享；同 selectedHash
  的 reservation 由 memo 复用，索引构建只发生一次。`clearLinearObserved` 与 observe 路径保持原顺序。
- **跨轨迹/Auto 共享静态 base**：新增 `laneDetailSharedBases`（mutex + FIFO 默认
  `laneDetailDefaultSharedBaseEntries=64`），key 为
  `(board.SemanticHash, laneDemandGeometryKey(d), layer)`（包含 demand id/net/from/to/width/layers/
  maxVias，不含 path）；`getOrBuild` 锁外构建、锁内二次检查后写入，命中/未命中/容量/淘汰可统计。
  `LaneDetailEmit` 在未提供时创建；`LaneDetailGeometryMemo.sharedBases` 的 `clearBase` 先用本地
  bounded bases 表热路径（避免同轨迹重复抢锁），miss 时转查共享缓存。`LanePlanConfig` 增加内部
  `sharedBases`，`RouteLanePlan` 传入 `LaneDetailOptions`；`AutoRouteLanePlan` 在未提供时创建并于
  initial/trial 的全部 `RouteLanePlan` 调用间复用；`finish` 输出前清空 `out.Config.sharedBases`
  避免内部指针进入可比较/序列化结果。
- **候选元数据缓存**：`laneDetailCandidateMeta` 精简为 `{index, layer, hash, priority}`（不持有
  candidate/路线切片，避免缓存别名）；`laneDetailRouteCacheEntry` 增加 `metas`，
  `laneDetailRouteCache.getWithMeta`/`putMeta` 克隆候选与 failure 并拷贝 meta 切片。新增
  `laneDetailRouteCandidatesWithAvoidMeta`：miss 时生成一次 metas，命中直接复用，递归多候选路径
  使用返回的 metas（长度不匹配时防御性重算）；原 `laneDetailRouteCandidatesWithAvoid` 保留为包装。
- **回归断言**：新增 `TestSegmentClearReservationIndexMatchesLinear`（25 点折线 selected + vias
  reservation 索引 >=8 项，58×38 网格采样 indexed 与 linear 逐点一致，校验
  `candidates < queries×items`）；`TestSegmentClearSnapshotIndexMatchesLinear` 调整 query 计数改读
  runtime；新增 `TestLaneDetailSharedBasesAcrossTrajectories`（两 memo 跨轨迹共享 base、demand 几何
  /layer 隔离、limit=2 FIFO 淘汰并在新轨迹重建）；Auto fixture 断言共享 base hits/misses/size >0；
  新增 `TestLaneDetailCandidateMetaCacheReuse`（cache 命中返回一致且排序的 meta、hash/layer 与候选
  匹配、meta slice 修改不污染缓存）。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）通过（`pkg/pcbsolve` 约 22.1 s，上轮约 26.8 s）；
  `go test -race ./pkg/pcbsolve` 定向 cascade/Auto/cache/meta 测试通过（约 43.2 s）；
  `four-layer-cross-ten` benchmark 5× 两次约 0.133–0.148 s/op（上轮约 0.150 s）；
  `internal/app` 相关测试、`go build`、`go vet`、`gofmt`、UTF-8/LF、`git diff --check` 通过。
  定向 fixture 约：cascade 6.9 s、Auto blocker 3.5–3.9 s、blocker-detour-two 2.9–3.2 s（波动
  内）。默认路径及两层 16/19、四层 3/5、paw 两层精确 5/7 基线不变。

### 11.33 共享 reservation/索引、extra 与 guide/avoid 成本缓存及 SolveCost pprof（2026-12-18）

- **共享 reservation 与索引**：`laneDetailSharedBases` 增加 `reservations` bounded FIFO（默认
  `laneDetailDefaultSharedReservationEntries=256`），key
  `(board.SemanticHash, laneDemandGeometryKey(d), layer, selectedHash)`；
  `getOrBuildReservation` 锁外构建/reservation 索引、锁内二次检查，返回不可变
  `segmentClearReservation`。`laneDetailGeometryMemo.selectedReservation` 本地 misses 后转入共享
  缓存，本地表仍作为热路径；`segmentClearRuntime` 仍为每个 clear 闭包创建独立 base/reservation
  query state。新增 `reservationStats()`。
- **SolveCost extra 缓存**：`pcbrouting.solveWithCost` 在 extra != nil 时创建
  `map[[2]int]float64`，按 grid 坐标 `(k.x,k.y)` 缓存 `extra(t)`，同一 grid 点被不同 heading/父
  状态重复到达时只计算一次；header/语义不变（extra 仍只依赖点）。
- **lane detail guide/avoid 成本缓存**：新增 `laneDetailPointCostMemo`（按 Point 缓存 base 值及
  calls/hits 计数）、`laneDetailGuideCostCache`（按 guide 索引缓存 weight=1 点距离成本并按模式
  权重相乘）与 `laneDetailAvoidCostCache`（按 group 缓存 weight=1 `max(0,pitch-dist)` 基点成本，
  支持 diversify 逐渐增长 sync，按 active 非空 group 原顺序求和后乘权重）。数值与原
  `laneGuideCost`/`combinedAvoidCost` 保持同序同表达式；nil/空 guide/空 group/weight<=0 语义保持。
- **pprof 验证**：`go test ./pkg/pcbsolve -run '^$' -bench BenchmarkRouteLanePlanFourLayerCrossTen
  -benchtime=10x -cpuprofile <tmp>` 得到约 0.125 s/op；profile（总样本 3.64 s）主要项：
  - `solveWithCost` cum 43.68%（flat 1.10%）
  - `segmentClearRuntime.clear` cum 37.09%
  - `segmentInsideOutline` cum 24.73%
  - `pointSegmentDistance` cum 17.31%，`Outline.Contains` cum 15.11%
  - `segmentDistance` cum 13.19%，`math.archHypot` flat 11.26%
  - `segmentClearPad.hit` cum 10.99%
  - `laneMaxFlowWithBaseContext` cum 7.69%
  说明 extra/guide/avoid 成本缓存后，下一次热路径应优先优化 outline 判定（bbox/直边快速路径）与
  `math.Hypot`/距离计算，而不是继续扩大成本窗口缓存。
- **回归断言**：`TestSolveCostEvaluatesExtraOncePerGridPoint`（extra 每个 grid 点仅一次）；
  `TestLaneDetailGuideAndAvoidCostCaches`（guide/avoid cached 与直接 closure 逐点精确一致、
  跨权重 base 命中、nil/空组语义、diversify 增长 sync 后一致）；Auto fixture 增加共享 reservation
  stats hits/misses/size>0；新增 `TestLaneDetailSharedReservationAcrossTrajectories`（跨轨迹
  reservation 指针共享、selectedHash 隔离、limit=2 FIFO 淘汰）。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）通过（`pkg/pcbsolve` 约 11.3 s，上轮约 22.1 s）；
  `go test -race ./pkg/pcbsolve ./pkg/pcbrouting` 定向 cascade/Auto/cost/shared-reservation/extra
  测试通过（约 18.7 s / 1.3 s）；定向 fixture 约：cascade 2.1 s、Auto blocker 1.5 s、
  blocker-detour-two 1.0 s（上轮约 6.9/3.5–3.9/2.9–3.2 s）；`internal/app` 相关测试、
  `go build`、`go vet`、`gofmt`、UTF-8/LF、`git diff --check` 通过。默认路径及两层 16/19、四层
  3/5、paw 两层精确 5/7 基线不变。

### 11.34 编译式板几何快照、Auto escape/base-grid 缓存与 SolveCost 端点/边级缓存（2026-12-18）

- **编译式板几何快照**：新增 `board_geometry.go`：
  - `compiledOutline` 预编译 outline bbox、精确/非精确标记、边列表与边 bbox；轴对齐矩形
    （polygon 4 角或 bbox 4 角且 bounds 匹配）走 O(1) `containsPoint`、`segmentInside`
    （端点 bounds + 四边 min/max 距离）和 `distanceToBoundary`；bbox-only（无 Points）保留旧
    “端点/采样在 bbox 内且无边循环”语义；一般多边形保留 `raw.Contains` 采样与按边 bbox
    预过滤后的精确 `segmentDistance`。
  - `compiledBoardGeometry` 存入 `laneDetailSharedBases.boards`（FIFO 16，mutex 双检查），
    `getOrBuild` 构建 `segmentClearBaseWithOutline` 复用同一 outline；`segmentClearRuntime.clear`/
    `clearLinearObserved` 改用 `base.outline.segmentInside`；`EscapePorts`/`EscapePortsForDemand`
    走 compiled `containsPoint`/`distanceToBoundary`，cached escape 复用共享 compiled outline。
- **Auto 跨 trial escape / base-grid 缓存**：
  - `laneDetailSharedBases.escapes`（FIFO 64，key `(board hash, laneDemandGeometryKey(d),
    pitch, limit)`）：`escapePortsForDemandCached` 锁外构建、锁内二次检查，存取和返回均克隆
    `EscapePort.Run`，`expandLanePlan` 使用该缓存；`escapeStats()` 暴露内部统计。
  - `laneDetailSharedBases.baseGrids`（FIFO 64，key `(board hash, pitch, 有效 width, shiftX/Y,
    OrthogonalOnly, AvoidVias)`）：`LaneFlowRequest` 增加内部 `shared` 字段，`RouteLanePlan` 与
    `probeLanePlanCapacity` 传入同一 `sharedBases`；`buildLaneBaseGridContext` 命中共享只读
    `laneBaseGrid`，未命中走 `buildLaneBaseGridUncached`（其合成 lane-flow demand 的 clear 也经
    共享 `segmentClearBase.clearFast(nil)` 构建）；`baseGridStats()` 暴露统计。laneBaseGrid 存储
    为只读值，流图只读访问以支持并行与跨 trial 安全复用。
- **SolveCost 端点/边级缓存**：`pcbrouting.solveWithCost` 在参数校验后用无向规范化
  `[4]float64` (min(a,b),max(a,b)) 的 `segmentCache map` 包装 `clear`；该包装覆盖 start/end
  endpoint 检查、不同 heading/父节点重复边、尾部检查、最终 `Check` 以及 `Bevel45`/`Optimize45`。
  纯几何 segment 判定可逆，因此规范化交换端点不改变结果；缓存只消耗本 solve 生命周期内内存。
- **回归断言**：
  - `TestCompiledOutlineMatchesOriginal`：rect polygon、bbox-only、bbox+4 角、凹多边形、单点
    bbox 五类 outline 在点包含、边界距离、7 组线段 × margin{-1,0,2,5,10} 下与旧
    `containsPoint`/`distanceToOutline`/`segmentInsideOutline` 完全一致，并确认矩形路径已启用。
  - `TestLaneDetailSharedEscapeAndBaseGridCaches`：escape 两次命中 + cloning 防别名，base-grid 两次
    DeepEqual 且命中，compiledBoard 统计；Auto fixture 增加 escape/base-grid/compiledBoard 的
    hits/misses/size 断言。
  - `TestSolveCachesClearPerUndirectedSegment`：每条无向段只调用底层 clear 一次。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）通过（`pkg/pcbsolve` 约 7.8 s，上轮约 11.3 s）；
  `four-layer-cross-ten` benchmark 5× 两次约 **0.105 s/op**（上轮约 0.125 s/op）；
  `go test -race ./pkg/pcbsolve ./pkg/pcbrouting` 定向 cascade/Auto/compiled-outline/shared
  escape+grid/clear+extra 测试通过（约 8.4 s / 1.3 s）；定向 fixture 约 cascade 1.2 s、
  Auto blocker 0.9 s、blocker-detour-two 0.6 s；`internal/app` 相关测试、`go build`、`go vet`、
  `gofmt`、UTF-8/LF、`git diff --check` 通过。默认路径及两层 16/19、四层 3/5、paw 两层精确 5/7
  基线不变。

### 11.35 平方距离 clearance、编译 pad 几何与 flowGraph/SolveCost 扁平/稠密化（2026-12-18）

- **平方距离判定**：新增 `pointSegmentDistanceSquared`、`pointSegmentDistanceBelow`、
  `segmentDistanceBelow`（`segmentsIntersect` 命中直接 true，否则四次平方点段距离 `< limit²`）与
  `segmentRectDistanceBelow`；track/reservation seg、reservation via、via、pad hit、generic outline
  边和 `polylineHitsRegion` 的 clearance 判定全部走平方比较；`pointSegmentDistance` 改为直接
  `sqrt`（`pointDistance` 同样），`segmentRectDistance` 用栈上 4 边数组，`segmentsIntersect` 去除
  `math.Min/Max` 内联比较，保持原 1e-12/1e-7 容差。blocker/排序/诊断距离仍返回精确开方值。
- **编译 pad 几何**：新增 `compiledPadGeometry`（shapeKind rect/circle/oval/roundrect、center、
  rotation cos/sin、halfW/halfH、roundRadius、roundrect inner rect 或 rect bounds），
  `compilePadGeometry` 在 `segmentClearBase` 构建时预计算；`segmentClearPad.hit` 用
  `pointSegmentDistanceSquared` 预过滤、`geom.segmentBelow` 与 hole 平方判定；`padSegmentDistance`/
  `padPointDistance` 保留精确距离语义但内部复用 compiled 几何（shape 不再 `ToLower` 每次调用、
  rotation 0 走单位变换）。测试 `TestCompiledPadGeometryMatchesDistance` 覆盖 5 种 shape × 4 个
  rotation × 网格点对 × 4 个 limit，与 `padSegmentDistance < limit` 判定完全一致；
  `TestSquaredDistanceBelowMatchesDistance` 校验点/段平方判定与开方比较一致。
- **SolveCost dense/手写堆**：`solveWithCost` 当 `gridCells*9 <= denseSolveStateLimit(400000)` 使用
  `distDense/seenDense/parentDense` 数组（否则预分配 `distMap/parentMap`）；`extra` 同条件使用
  `extraValues/extraSeen` dense 表（否则 map）；移除 `container/heap`，改手写
  `solveNodeLess/solveHeapPush/solveHeapPop` 二叉堆，保持 `(estimate asc, cost desc, sequence asc)`
  tie-break、state 计数和 `epsilon` 松弛语义；路径重建支持 dense parent 索引解码。
- **flowGraph 扁平邻接**：`flowGraph` 从 `adj [][]flowEdge` 改为 `head/tail/edges []flowEdge`
  （边含 `next`），`newFlowGraph(nodes, capHint)` 用 `edgeHint=2*(passable+centerUsed+grid.edges+
  8*nets)` 预留容量；`addEdge` 一次 append 正反两条边并按 head/tail 链接，保持原 append 顺序；
  BFS 复用 `queue` 字段与头指针，DFS 用边索引与每轮 `copy(iter, head)`，maxFlow 外循环复用 level/iter；
  残量路径与 `flowEdgeUsed` 改链表遍历。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）通过（`pkg/pcbsolve` 约 5.1 s，上轮约 7.8 s）；
  `four-layer-cross-ten` benchmark 5× 两次约 **0.071–0.079 s/op**（上轮约 0.095–0.105 s/op）；
  定向 fixture 约 cascade 0.6 s、Auto blocker 0.4 s、blocker-detour-two 0.45 s；
  `go test -race ./pkg/pcbsolve ./pkg/pcbrouting` 定向 cascade/Auto/pad/squared/outline/clear 测试
  通过（约 5.0 s / 1.3 s）；`internal/app` 相关测试、`go build`、`go vet`、`gofmt`、UTF-8/LF、
  `git diff --check` 通过。默认路径及两层 16/19、四层 3/5、paw 两层精确 5/7 基线不变。

### 11.36 dense workspace 池化/generation 复用与紧凑 edge clear 缓存（2026-12-19）

- **dense workspace 池化**：`pcbrouting.search.go` 新增 `solveDenseWorkspace` 与
  `solveDenseWorkspacePool`（`sync.Pool`）：
  - `dist []float64`、`parent []int32`、`seen []uint32` 在 capacity 足够时复用，不再每次 solve
    `make`/清零；
  - `beginStates(n)` 递增 `gen`（回绕 0 时 `clear(seen)` 并重置 1），`seenState/markState` 用
    `seen[idx]==gen` 判定；
  - `extraValues []float64`、`extraSeen []uint32` 同样用独立 `extraGen` 复用，`beginExtra/extraSeenAt/
    markExtra` 替代每 solve 的 dense extra 数组清零；
  - `solveWithCost` 在 `gridCells*9<=400000` 或 `gridCells<=400000&&extra!=nil` 时从池取
    workspace 并 `defer Put`，map fallback 路径不变；执行期间通过 `stateIndex` 编码 parent。
- **紧凑 edge clear 缓存**：移除每 solve 的 `map[[4]float64]bool`，新增 pooled `solveClearCache`：
  - 开放寻址线性探测表，`solveClearEntry[key [4]float64,value bool]` + `gens []uint32` generation
    stamp；`reset()` 仅递增 gen/count，不再清零表；
  - key 由 `canonicalClearKey` 规范化无向端点（交换为字典序小端，-0 归一为 +0），
    `solveClearHash` 混合 Float64bits；
  - load factor >=0.6 时 `grow()` 双倍表并只重插当前 generation 条目；`reserve/fill` 将 miss 的
    底层 `baseClear` 结果写入 slot；pool `solveClearCachePool` 跨 solve 复用表容量；
  - 原先覆盖 endpoint、跨 heading 重复边、tail/Check/Bevel/Optimize 的缓存语义保持不变。
- **回归断言**：新增 `pkg/pcbrouting/search_internal_test.go`：
  - `TestSolveDenseWorkspaceGenerationReuse`：states/extra 跨 solve 的 generation 隔离、mark 后
    可见、`gen` 回绕清零并重置为 1；
  - `TestSolveClearCacheGrowAndGenerationReset`：无向 canonical key、-0 归一、500 条目触发扩容、
    扩容后反向查询一致、reset 后旧 key 不可见、gen 回绕后清空旧 stamp。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）通过（`pkg/pcbsolve` 约 4.2 s，上轮约 5.1 s）；
  `four-layer-cross-ten` benchmark 5× 两次约 **0.045–0.048 s/op**（上轮约 0.071–0.079 s/op）；
  定向 fixture 约 cascade 0.47 s、Auto blocker 0.35 s、blocker-detour-two 0.35 s；
  `go test -race ./pkg/pcbsolve ./pkg/pcbrouting` 定向 cascade/Auto/clear/workspace/cache 测试
  通过（约 4.9 s / 1.3 s）；`internal/app` 相关测试、`go build`、`go vet`、`gofmt`、UTF-8/LF、
  `git diff --check` 通过。默认路径及两层 16/19、四层 3/5、paw 两层精确 5/7 基线不变。

### 11.37 flowGraph 池化/generation 重置与 viaClear/pad 点距快速路径（2026-12-19）

- **flowGraph workspace 池化 + generation 重置**：`flowGraphPool`（`sync.Pool`）复用
  `head/tail/edges/queue/level/iter` 数组：
  - `acquireFlowGraph(nodes, capHint)` 复用结构，`reset` 只扩容、清 edges 长度并递增 `gen`，
    不清空 head/tail/nodeGen；
  - `headOf(node)` 用 `nodeGen[node]==gen` 判断节点是否有边；`linkEdge` 首次触达节点时懒初始化；
  - `bfs` 用 `levelGen/levelStamp` 生成标记替代全 level 清零，queue 复用；
  - `beginIter/initIter` 用 `iterGen/iterStamp` 按需从 headOf 初始化，DFS 使用 generation 判层；
  - `maxFlowContext` 不再每轮分配 level/iter，cut 判定用 `levelOf`；
  - `laneMaxFlowWithBaseContext` `acquire/defer release`，残量路径与 `flowEdgeUsed` 走 `headOf` 链表。
- **pad 点距专用路径**：`compiledPadGeometry` 新增 `pointDistance`/`pointBelow`：
  - circle 用直接平方半径；
  - oval 用点到中心线段的 `pointSegmentDistanceBelow`；
  - rect/roundrect 用 `pointRectBelow`（局部坐标点到轴对齐矩形平方距离）；
  - `padPointDistance` 改走 `pointDistance`，不再通用 `segmentDistance`；扩展
    `TestCompiledPadGeometryMatchesDistance` 对点距与 `pointBelow` 的逐点/阈值一致断言。
- **viaClear 专用编译检查器**：新增 `viaClearChecker`/`newViaClearChecker(board,d)`：
  - 预编译 `compiledOutline` 并复用 compiledPadGeometry + 平方阈值；
  - 一次性过滤异网 tracks 成 `viaTrackObstacle`（bbox+copper/hole 平方阈值），过滤 vias 为
    `viaObstacle`（copper/hole/hole-to-hole 平方阈值，同网仅 hole-to-hole），过滤 blocked regions
    为 bbox 预过滤 + margin/copper-edge/hole 判定（无 contour 的 blocked region 使用无限 bbox 保持
    “任意点阻挡”语义）；
  - `buildLaneBaseGridUncached` 的 `cellViaClear` 改为调用 `viaChecker.clear(pointOf(x,y))`，
    每 grid 点一次；`viaClear` 原公共包装保留供其他调用；
  - 新增 `TestViaClearCheckerMatchesViaClear`（多 shape/rotation/drill pads、同/异网 tracks/vias、
    copper/rule regions、铜边规则；网格点逐点对照 `viaClear`；无 contour blocked region 变体校验）。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）通过（`pkg/pcbsolve` 约 3.6 s，上轮约 4.2 s）；
  `four-layer-cross-ten` benchmark 5× 两次约 **0.0277–0.0292 s/op**（上轮约 0.045–0.048 s/op）；
  定向 fixture 约 cascade 0.49 s、Auto blocker 0.33 s、blocker-detour-two 0.32 s；
  `go test -race ./pkg/pcbsolve ./pkg/pcbrouting` 定向 cascade/Auto/flow/via/pad/clear/workspace 测试
  通过（约 5.8 s / 1.3 s）；`internal/app` 相关测试、`go build`、`go vet`、`gofmt`、UTF-8/LF、
  `git diff --check` 通过。默认路径及两层 16/19、四层 3/5、paw 两层精确 5/7 基线不变。

### 11.38 flowGraph CSR/静态模板图复用与 segmentRectDistanceBelow 快速路径（2026-12-19）

- **flowGraph CSR**：`flowGraph` 改为 `pairs []flowPair` 收集 + `offsets/cursor/edges`：
  - `addEdge(from,to,cap)` 只追加 pair；
  - `finalize()` 第一遍统计每节点入/出邻接度并做 offsets 前缀和，第二遍用 cursor 写
    `flowEdge{to,rev,cap,orig}` 与反向边，保持原 addEdge 顺序；`maxFlowContext` 自动 finalize；
  - BFS/DFS 直接用 `offsets[v]..offsets[v+1]` 连续区间遍历，移除链表 `next` 跳转；
  - 流量分解与 `flowEdgeUsed` 改 offsets 遍历；workspace 池化保留，level/iter 继续 generation
    stamp 懒初始化，queue 复用。
- **静态模板图复用**：`laneBaseGrid` 新增 `templatePairs []flowPair` 与 `templateMeta []flowTemplateMeta`
  （baseA/baseB/via）：
  - `buildLaneFlowTemplate(grid)` 在 grid 构建时一次性生成：passable/center capacity 边 +
    lane edge（含 via 标记），顺序与原构造循环一致；center capacity meta.baseA=-1 保持旧行为不查
    blockedNode；
  - `laneMaxFlowWithBaseContext` 在 `!hasBlocked && !req.AvoidVias` 时直接
    `graph.pairs = append(..., templatePairs...)` bulk copy；否则按 `baseA/baseB/via` 与
    blockedNode/blockedVia/AvoidVias 过滤后 addEdge，省去每 net 重新扫描 grid.passable/centerUsed/
    edges 与 in/out 节点换算；模板随 laneBaseGrid 缓存跨 phase/Auto 复用。
- **segmentRectDistanceBelow 专用路径**：新增 `clipRectSlab`/`segmentIntersectsRect`（Liang-Barsky
  轴对齐矩形裁剪）；`segmentRectDistanceBelow` 改为：
  - 端点在内或线段与矩形 slab 相交 → true；
  - segment AABB 与 rect±limit 快速拒绝；
  - `pointRectDistanceSquared` 两端点 + 四角 `pointSegmentDistanceSquared` 判定
    `< limit²`；不再对四条边调用通用 `segmentDistanceBelow`（减少 4×段相交+16×点段距离）。
- **回归断言**：新增 `TestSegmentRectDistanceBelowMatchesGeneric`（3 个矩形 × 8 条线段 × 4 个
  limit 与原四边 generic 判定逐项一致）；全量 `TestLaneMaxFlow*`/`TestLaneAssign*` 通过，验证 CSR/
  模板复用保持路径与 cut 确定性。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）通过（`pkg/pcbsolve` 约 3.4 s，上轮约 3.6 s）；
  `four-layer-cross-ten` benchmark 5× 两次约 **0.0214–0.0249 s/op**（上轮约 0.0277–0.0292 s/op）；
  定向 fixture 约 cascade 0.49 s、Auto blocker 0.34 s、blocker-detour-two 0.37 s；
  `go test -race ./pkg/pcbsolve ./pkg/pcbrouting` 定向 cascade/Auto/flow/via/rect/workspace 测试
  通过（约 6.0 s / 1.3 s）；`internal/app` 相关测试、`go build`、`go vet`、`gofmt`、UTF-8/LF、
  `git diff --check` 通过。默认路径及两层 16/19、四层 3/5、paw 两层精确 5/7 基线不变。

### 11.39 -memprofile 驱动分配优化、pad/segment 快速路径与 grid-edge dense cache（2026-12-19）

- **-memprofile 驱动分配优化**：10× benchmark 的 alloc_space 从 873.7 MB 降到 319.5 MB：
  - `sync.Pool`（会被 GC 清空）替换为有界 GC-stable channel pool：
    - pcbrouting `solvePool[T]`（workspace / clear cache，max=32）；
    - pcbsolve `flowGraphChanPool`（max=32）；
  - `solveDenseWorkspace` 增加 `heap []node`，`solveWithCost` 从 `workspace.heap[:0]` 复用并通过
    defer 回写（避免 solveHeapPush 每次扩容 49MB）；
  - `segmentClearGrid` 从 `cells [][]int` 改为 CSR `cellOffsets []int` + `cellItems []int`
    （两遍统计/填充），消除 252k 小 cell 切片分配；`segmentClearReservation` 预计数 segments/vias
    后按精确容量 make；
  - heap/clear cache/flowGraph 池化对象跨 GC 保留，减少 `memclrNoHeapPointers` / mspan 初始化。
- **grid-edge clear dense cache**：`solveDenseWorkspace` 增加 `gridEdgeStamp/gridEdgeVal/gridEdgeSeen`：
  - `beginGridEdges(gridCells*8)` 以 generation stamp 懒重置；
  - 主搜索循环对 canonical 无向 edge 以 `cell*8+dir`（cell 线性序小端，反向用 `(heading+4)&7`）
    缓存 clear 布尔值（1 clear/2 blocked）；命中直接复用，miss 调 `baseClear` 后写回，不再走
    float canonical key + open-addressing map；
  - 端点、tail、最终 Check/Bevel/Optimize 仍走 pooled `solveClearCache`（compact open-addressing
    table，generation reset + 0.6 grow）；两者语义一致。
- **pad/segment 距离进一步快速路径**：
  - `segmentRectDistanceBelow` 角点检查增加 segment bbox ± limit 过滤，仅对邻近角点调用
    `pointSegmentDistanceSquared`；
  - `segmentDistanceBelow` 先做两 segment AABB 间隙平方下界（`> limSq+1e-12` 立即 false），再
    `segmentsIntersect`/四点距离；
  - 既有 `segmentRectDistanceBelow` Liang-Barsky slab 相交 + 端点 rect 距离保留；
  - `TestSegmentRectDistanceBelowMatchesGeneric`、`TestCompiledPadGeometryMatchesDistance` 继续
    校验与 generic/直接距离逐点一致。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）通过（`pkg/pcbsolve` 约 3.4 s）；`four-layer-cross-ten` benchmark
  5× 约 0.021–0.022 s/op（`-memprofile` 10× 运行约 0.0187 s/op）；memprofile alloc_space
  873.7 MB → 319.5 MB（约 -63%）；定向 fixture 约 cascade 0.45 s、Auto blocker 0.31 s、
  blocker-detour-two 0.38 s；`go test -race ./pkg/pcbsolve ./pkg/pcbrouting` 定向 cascade/Auto/
  flow/clear/dense workspace 测试通过（约 5.8 s / 1.3 s）；`internal/app` 相关测试、`go build`、
  `go vet`、`gofmt`、UTF-8/LF、`git diff --check` 通过。默认路径及两层 16/19、四层 3/5、paw 两层
  精确 5/7 基线不变。

### 11.40 静态 CSR template、grid-template 一次构建与 pad/segment 细粒度快速路径（2026-12-19）

- **静态 CSR template**：`flowStaticTemplate` 保存 grid 静态实体图：
  - `nodes`（entity node 数）
  - `offsets []int` / `edges []flowStaticEdge{to,rev,orig}`
  - `origCaps []int32`（forward=1/reverse=0）
  - `pairForward []int` 与 `pairMeta`
  - `flowGraph` 改为静态 template + `caps []int32` + 小动态 pairs/CSR（source/net/port）：
    - reset 从 template.origCaps copy 到 caps；
    - `maskStatic` 对 blocked/via 不匹配 pair 将 forward/reverse cap 置 **-1**（原置 0 会被
      “orig-cap>0” 误判为已用流并污染残量路径分解，已由测试捕获）；
    - `finalizeDynamic` 只构建动态小 CSR，静态 edges/revs 不重写；
    - BFS/DFS/残量分解/`flowEdgeUsed` 依次遍历静态 CSR 后动态 CSR，保持原 append 顺序与确定性；
    - template 指针随 `laneBaseGrid`（shared cache）跨 phase/Auto/多次 flow 复用。
- **grid-template 一次构建**：`buildLaneBaseGridUncached` 在 passable 循环直接收集
  `passPairs/passMeta`、edge 循环通过 `appendEdge` 同时收集 `edgePairs/edgeMeta`、最后扫描
  centerUsed 收集 `centerPairs/centerMeta`；`buildFlowStaticTemplateGroups` 按
  passable→center→edge 顺序一次写入 CSR（同时生成 origCaps/pairForward/pairMeta），不再调用
  `buildLaneFlowTemplate` 二次扫描 grid（该函数仅留 fallback）。`flowGraph.reset` 接收
  staticTemplate + dynHint；每 flow 仅 copy 静态 caps + 建动态小图。
- **pad/segment 细粒度快速路径**：
  - `segmentClearPad.hit` 复用预过滤的 centerSq：
    - circle pad 直接比较 `centerSq < (padLimit+halfW)²`，不再二次 `pointSegmentDistance`；
    - hole 检查对全部 shape 复用 centerSq 比较 `holePointLimit²`；
  - `segmentClearVia.hit` / reserved via：
    - 一次 `pointSegmentDistanceSquared` 后同时比较 copper/hole 阈值平方；
    - 不再 prefilter + copper + hole 重复投影；
  - `segmentDistanceBelow` 在 4 端点投影前增加对端线段 bbox ± limit 的过滤（bounded slack
    `limit+1e-7`），远端点跳过 `pointSegmentDistanceSquared`；
  - `segmentRectDistanceBelow` 角点 bbox 过滤与 AABB slab 路径沿用。
- **验证**：`go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus`
  （带 `KICAD_CLI` 真实 DRC 集成）通过（`pkg/pcbsolve` 约 3.2 s）；
  `four-layer-cross-ten` benchmark 5× 两次约 **0.0211–0.0213 s/op**；定向 fixture 约 cascade 0.44 s、
  Auto blocker 0.30 s、blocker-detour-two 0.36 s；`go test -race ./pkg/pcbsolve ./pkg/pcbrouting`
  定向 flow/assign/cascade/Auto/rect/pad 测试通过（约 5.6 s / 1.3 s）；`internal/app` 相关测试、
  `go build`、`go vet`、`gofmt`、UTF-8/LF、`git diff --check` 通过。默认路径及两层 16/19、四层 3/5、
  paw 两层精确 5/7 基线不变。

### 11.41 预计算 detour/尾部平方边界、indexed decrease-key 堆与静态 CSR caps 脏恢复（2026-12-20）

- **`solveWithCost` 边界与步长预计算**：solve 开始前计算端点包围盒
  `detourMinX/MaxX/MinY/MaxY`、`detourLimit=(MaxDetour+epsilon)` 及其平方；邻居循环调用可内联的
  `withinDetourBox`（平方比较替代 `within` + `math.Hypot`），尾部终点接入改为
  `toDX²+toDY² <= (Step*2)²`；`dirCosts` 预计算 8 向 `Step`/`Step*√2`，启发式直接
  `math.Sqrt(gx²+gy²)`，`distance` 改为 sqrt；`Check` 的 `within` 保持原 `math.Hypot` 独立语义。
  新增 `TestWithinDetourBoxMatchesWithin` 对结构化边界（含反转端点、`MaxDetour=0`、epsilon 边界）
  与 4500+ 随机点逐点对账；`go build -gcflags='-m'` 确认 `withinDetourBox` 内联。
- **indexed decrease-key heap**：`solveDenseWorkspace` 增加 `heapPos []int32`、`heapSeen []uint32`
  与 `heapStamp` generation 索引；`beginHeap(gridCells*9)` 每次 solve 换 stamp，
  `heapPush/heapUpdate/heapPop` 维护每个 grid state 唯一堆位置，已在堆中的 state 以 decrease-key
  原地替换并上滤，不再重复 push stale duplicate；被弹出 state 的 `heapPos=-1` 可重新 push，
  generation wrap 清零 `heapSeen`。`solveNodeLess` 与 `(estimate asc, cost desc, sequence asc)`
  平局顺序、`result.States` 新状态计数保持不变；`TestSolveIndexedHeapMatchesReference` 以 600 步
  随机 push/decrease-key/pop/重插/代际回绕对账参考堆和堆内位置。
- **静态 CSR caps 脏恢复**：`flowGraph` 记录 `capsTemplate`、`capsTouched []int32`、
  `capsTouchGen []uint32`、`capsTouchStamp`；`maskStatic` 写 `-1` 与 `dfs` 修改静态残量前调用
  `touchCap` 去重登记（dynamic caps 仍由 `finalizeDynamic` 重写/截断）。`reset` 在同 template 时
  只把 `capsTouched` 对应项从不可变 `template.origCaps` 恢复（避免整表 copy），首次或切换
  template 才全量 `copy(origCaps)`；nil template 清空 caps。新增
  `TestFlowGraphStaticCapsDirtyRestore` 覆盖 clean/no-op mask、blockedNode/blockedVia/avoidVias
  的 `-1` 屏蔽、重复 mask 去重、真实 maxFlow 残量恢复、动态边扩展 caps 后 reset 截断/重写、
  mask+dynamic 组合恢复、跨模板/nil 切换。
- **验证（离线，无现场 EDA 修改）**：
  `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`
  （带 `KICAD_CLI` 真实 DRC 集成）通过（`pkg/pcbsolve` 约 3.1 s、`pkg/pcbrouting` 约 0.4 s）；
  定向 fixture：cascade 0.37 s、blocker-detour-two 0.29 s、Auto blocker 0.25 s；
  `go test -race ./pkg/pcbsolve ./pkg/pcbrouting` 定向 heap/detour/caps/cascade/Auto/blocker 测试
  通过（约 8.7 s / 1.3 s）；`internal/app` 相关 CLI/lane 测试通过。
  `BenchmarkRouteLanePlanFourLayerCrossTen` 5×/count=3 约 **0.0196–0.0234 s/op**
  （count=2 预热后 0.0191–0.0214 s/op；2 s profile 0.0194 s/op），`29.3–29.5 MB/op`、
  约 57k–58k allocs/op；相比上轮 0.0211–0.0213 s/op 在并行噪声下有改善。CPU/memprofile 观察：
  `pointSegmentDistanceSquared`/`segmentClearPad.hit` 为后续主要热点，`flowGraph.bfs/dfs/maskStatic`、
  heap 与 `compiledOutline.segmentInside` 次之；alloc_space 主要来自
  `buildLaneBaseGridUncached`、`buildFlowStaticTemplateGroups`、点成本 memo 与 base/reservation
  构建（共享缓存）。`go vet`、`gofmt`、UTF-8/LF、`git diff --check` 通过；默认路径及既有
  16/19、3/5、paw 精确 5/7 基线保持（未改默认行为，完整回归/既有测试通过）。

### 11.42 clearance 平方快路径、compact flow/索引 mask、24B dense node、候选 hash/点成本去分配与预容量构建（2026-12-20）

- **clearance 热路径**：
  - `segmentClearPad`/`segmentClearVia`/`segmentClearReservedVia` 在投影前增加 `segmentIntersectsBox`
    AABB 快速拒绝；`segmentIntersectsBox`/`bboxNearSegment` 改手工 min/max 比较，移除热路径
    `math.Max/Min` 调用（profile 中该 helper 曾占 16.3% flat，改后约 10.8%）。
  - 构建期预计算平方阈值 `prefilterRadiusSq`/`circleLimitSq`/`holePointLimitSq`/`copperLimitSq`/
    `holeLimitSq`；`pointSegmentDistanceSquared` 对水平/垂直段和 45° 段走无除法快路径，其余保持原投影。
  - guide/avoid 点成本 memo 改为先比较平方距离、循环后统一一次 `sqrt`，去掉每 guide 段/点的重复 sqrt。
  - 新增 `TestPointSegmentDistanceSquaredFastPathsMatchGeneric` 对轴对齐/45°/一般段及 limit 边界与
    通用距离对账。
- **flow 图与 maskStatic**：
  - `flowStaticEdge` 压缩为 `to, rev int32` + `orig uint8`（24→12 字节）；`laneBaseGrid.edges` 按
    passable 数与逐层 via 上界预估容量一次预分配。
  - 模板预建 `basePairOffsets/basePairPairs`、`viaBasePairOffsets/viaBasePairPairs`、`viaPairs`；
    `maskStatic` 只遍历 blocked 实体关联 pair / via pair，不再全量扫描 `pairMeta`；同 template reset
    继续只按 `capsTouched` generation 恢复脏静态 caps，maskStatic 写入/DFS 残量更新登记 touched。
  - 新增 `buildLaneFlowStaticTemplate` 直接从 `laneBaseGrid` 一次构建 CSR/索引，删除 passable/center/
    edge 临时 pairs/meta 与 flat pairMeta 保留；`TestLaneFlowStaticTemplateMatchesGroupBuilder` 对
    2 层/4 层、斜边/禁 via 场景逐字段对比通用 group builder（nodes/offsets/edges/origCaps/pairForward/
    base/via 索引与 viaPairs 全等）。
  - `flowGraph.bfs` 发现 sink 即早停，只保留到 sink level 的最短层图；BFS/DFS 保持原静态+动态遍历顺序。
- **dense heap**：`solveDenseWorkspace.heap` 改用 24 字节 `denseNode{cost,estimate float64;
  sequence,id int32}`，弹出时用 `stateFromIndex` 还原 state、父指针复用弹出 state 索引；保持
  `(estimate asc, cost desc, sequence asc)` tie-break 与 `result.States` 计数。
  `TestSolveIndexedHeapMatchesReference` 同步覆盖索引/decrease-key/重插/代际回绕。
- **候选 hash 与点成本 memo 去分配**：
  - `laneHash` 热路径新增零分配 FNV-1a 128 二进制流式 `laneHasher`（`math/bits.Mul64` 128-bit 乘法），
    `laneCandidateHash` 按字段长度/位模式直接写入；`laneHashHex` 改用 `hex.EncodeToString`；候选去重
    改用 `map[laneHash]int` + `sameLaneCandidate` 精确复核/碰撞后备，`visitedStates` 改为
    `{pos, laneHash}` 结构 key，删除字符串拼接与 `laneCandidateKey`；新增
    `TestLaneHasherDeterministicAndFieldSensitive`。
  - `laneDetailPointCostMemo` 改为 NaN 空槽哨兵开放寻址表（32 槽起步、2/3 负载增长、used 索引清空），
    由有界 GC-stable channel pool（上限 64）跨 leg 复用，leg 模式循环结束释放；guide/avoid 缓存暴露
    `release`。新增 `TestLanePointCostMemoTableGrowAndPoolReuse` 覆盖扩容、-0/0、统计、释放与池复用。
- **clearance base 预容量**：`buildSegmentClearBaseWithOutline` 先按 net/layer 规则计数再预分配
  pads/trackSegs/vias/regions，避免大结构体切片扩容复制（reservation/index 维持既有计数预分配）。
- **验证（离线，无现场 EDA 修改）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`
    （带 `KICAD_CLI` 真实 DRC 集成）通过（`pkg/pcbsolve` 约 2.8 s、`pkg/pcbrouting` 约 0.5 s）；
    定向 fixture：cascade 0.28 s、blocker-detour-two 0.29 s、Auto blocker 0.18 s；`internal/app`
    相关 CLI/lane 测试约 0.8 s 通过。
  - `go test -race ./pkg/pcbsolve ./pkg/pcbrouting` 定向 heap/detour/template/clearance/memo/cascade/
    Auto/blocker 测试通过（约 6.5–7.7 s / 1.3–1.4 s）。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 5×/count=3：**0.0121–0.0134 s/op**，
    **10.5–11.1 MB/op**、**23.8–24.8k allocs/op**；2 s CPU profile 6 轮均值 `0.0129 s/op`。对比 §11.41
    `0.0196–0.0234 s/op`、`29.3–29.5 MB/op`、`57–58k allocs/op`，耗时约降 35–40%、分配字节约降 63%、
    分配对象约降 58%。完整单测、`go vet`、`gofmt`、`go build`、UTF-8/LF、`git diff --check` 通过，
    默认路径行为与既有基线断言保持（完整回归通过）。
  - 最新 CPU profile 剩余热点：`segmentIntersectsBox` 约 10.8%、`solveWithCost` 约 9.5%、`pad.hit` 约 7.0%、
    `flowGraph.bfs` 约 5.6%、`segmentClearGridQuery.query` 约 5.0%、guide cost 约 3.8%、`dfs` 约 3.5%；
    alloc_space 剩余主要为 `buildLaneFlowStaticTemplate`（紧凑 CSR 与 mask 索引）、reservation/index、
    `buildLaneBaseGridUncached.edges`、clearance base 与 dense workspace 首次分配。

### 11.43 查询 bbox 复用、8B flow edge、端口 scratch 池、reservation metadata 与 guide 网格桶（2026-12-20）

- **clearance 查询层**：
  - 新增 `segmentClearSegment` 预计算每次查询的线段 bbox，`segmentClearRuntime.clear`/linear 路径与
    `segmentClearGridQuery.query` 复用；各对象 hit 改用 `intersectsBox` 4 次比较，不再重复求 min/max。
  - `segmentClearPad` 构建期按 `compiledPadGeometry` 旋转后的外接矩形、`padLimit` 与
    `holePointLimit` 计算紧致 AABB（替代圆半径 prefilter 方框）；非 circle 且无孔 pad 跳过 `centerSq`
    预过滤直接走紧致 AABB + `segmentBelow`。
  - query 用 `int32` `cellOffsets/cellItems/always`、`uint32` `seen/stamp`、`int32` `scratch` 与
    `segmentClearIndexItem.index int32`/`segmentClearReservationIndexItem.index int32`，手写 min/max
    替代 `math.Min/Max`。
- **flow 存储压缩**：
  - `flowStaticEdge` 去掉冗余 `orig`（方向由 `origCaps` 表示），仅保留 `to, rev int32`，从 12B 降到 8B；
    残量分解/`flowEdgeUsed` 改用 `tpl.origCaps[ei]`。
  - template `offsets []int32`、`pairForward []int32`；`laneBaseEdge` 改为 `from,to int32 + via bool`
    （24→12B），构建容量与边填充同步转换；`TestLaneFlowStaticTemplateMatchesGroupBuilder` 保持全等。
- **laneMaxFlow 端口小对象**：
  - `nearestTiedCells` 返回固定 `([2]int, n)`，消除每调用 slice 分配。
  - 新增有界 GC-stable `flowPortScratch` channel pool（64），复用 positions/available/seen 缓冲；`filterPort`
    用线性 `seenBases` 去重替代每端口 `map[int]bool`（不再分配 `nodeCount` 级 seen 数组）。
- **reservation 紧凑化**：
  - 新增 `segmentClearReservationMeta{id,net,demandID}` 共享 metadata 表；`segmentClearReservedSeg` /
    `segmentClearReservedVia` 仅存 `meta int32` 索引，命中时再取 metadata；段/过孔结构分别由 ~120B/~112B
    降至 ~80B/~72B。index/grid 数组沿用上述 int32/uint32 紧凑表示（共享缓存对象仍由不可变数据持有，
    未对可能被在途 closure 引用的缓存对象做不安全回收池）。
- **solveWithCost 邻域预计算**：
  - `solveDenseWorkspace` 增加 `coordX/coordY` 复用坐标表；邻居循环提升 `keyCell` 与 8 向
    `dirCellOffsets`，`cellIdx`、`kIdx`（`cellIdx*9+heading`）、grid-edge cache 槽和 dense extra 索引共用
    一次整数计算；修复 `denseExtra` 在非 denseStates（gridCells 位于 40万/9..40万之间）仍须计算 cellIdx
    的分支（`useDenseCells := denseStates || denseExtra`，由 blocker fixture 捕获）。
- **guide 最近邻网格桶**：
  - `laneGuidePointIndex` 在 guide >=9 点时按 pitch 建 CSR 网格桶（cell 上限 256×256），查询从 p 所在
    cell（越界 clamp）按环扩展，并用已访问矩形外 4 块分区的最小距离平方下界剪枝；小 guide 保持直接扫描。
  - 新增 `TestLaneGuidePointIndexMatchesDirect` 对多种 cellSize、边界/外部随机点及 >8 点缓存成本与
    `laneGuideCost` 精确逐位一致；同时新增 `TestNearestTiedCellsFixedReturn`。
- **验证（离线，无现场 EDA 修改）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`
    （带 `KICAD_CLI` 真实 DRC）通过（`pkg/pcbsolve` 约 2.6 s、`pkg/pcbrouting` 约 0.5 s）；`internal/app`
    相关 CLI/lane 测试约 0.8 s 通过；定向 fixture：cascade 0.27 s、blocker-detour-two 0.30 s、Auto blocker
    0.19 s。
  - `go test -race ./pkg/pcbsolve ./pkg/pcbrouting` 定向测试通过（约 8.4 s / 1.3 s）；`go vet`、`go build`、
    `gofmt`、UTF-8/LF、`git diff --check` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 5×/count=3：**0.0116–0.0136 s/op**、
    **7.9–8.5 MB/op**、**18.2–19.0k allocs/op**（2 s profile 约 0.0112 s/op）。对比 §11.42
    （0.0121–0.0134 s/op、10.5–11.1 MB/op、23.8–24.8k allocs/op）：分配字节约降 23–25%、对象约降 23%，
    耗时在当前并行噪声下持平/略优。最新 CPU profile 剩余热点：`solveWithCost` 约 11.1%、`segmentClearRuntime.clear`
    约 6.7%、`flowGraph.bfs` 约 6.5%、`segmentClearPad.hit` 约 6.4%、`segmentClearGridQuery.query` 约 5.6%、
    `flowGraph.dfs` 约 4.3%；alloc_space 主要为 `buildLaneFlowStaticTemplate`、reservation/index、
    `buildSegmentClearBaseWithOutline`、`buildLaneBaseGridUncached.edges` 与 dense workspace 首次分配。

### 11.44 invCellSize/payload clear、heading 表与单槽 heap、blocked flow、二进制缓存 key（2026-12-20）

- **clearance 查询层**：
  - `segmentClearGrid` 预计算 `invCellSize=1/cellSize`，query/range 的 `gridCellCoord` 改乘法+clamp，避免每
    查询 4 次除法；`segmentClearBox` 利用对齐 padding 增加 `payload uint32`（仍 40B），编码
    `kind<<30|index`；删除 base/reservation 索引的 `items` 表，query scratch 直接返回 payload，`clear`
    解码 kind/index，去掉一次 items 间接读取。
  - `compiledPadGeometry.segmentBelow` 对 cos=1/sin=0 的 circle/oval/roundrect/rect 走世界坐标 fast path
    （无 local 变换；circle 补 `pointSegmentDistanceBelow` 分支修复测试漏检）。
  - `compiledOutline.segmentInsideSegment` 复用 `segmentClearSegment` bbox：矩形 outline 用 min/max 比较，
    多边形 outline 对边 bbox 直接用 segment bbox 过滤，去掉逐边 `bboxNearSegment` 重复交换 min/max；
    `segmentClearRuntime.clear`/linear 路径复用同一 seg。
- **solveWithCost**：
  - 预计算 `solveNextHeadings[9][8]`/count，保持旧 heading 升序遍历顺序；邻居循环不再计算 turn 差值/环绕。
  - grid-edge/clear blocked 检查提前到 `extra(t)` 前，blocked 边不再调用 extra 或写 memo。
  - heap 位置与 generation 合并为单 `[]uint64`（高 32 stamp/低 32 pos，0xffffffff 表示 cleared），
    `heapPosOf/setHeapPos/clearHeapPos` 单次槽访问；generation wrap 清空数组。
- **flow**：
  - 去掉常驻 via base CSR 与 lazy 索引双份存储：template 用紧凑 `viaPairs []flowViaPair{pair,baseA,baseB}`，
    `maskStatic` 对 blockedVia/avoidVias 线性匹配 viaPairs；blockedVia 常用场景内存低于 viaPairs+CSR 索引。
  - flowGraph `blockedNodes` 引用（reset 置 nil），BFS 跳过 blocked 实体邻接扫描、DFS 直接返回 0；
    `level`/`levelGen`/`levelStamp` 合并为 `levels []uint64`（高 stamp/低 level），BFS/DFS/levelOf 单次
    读取完成 generation+level 判定，wrap 清理。
- **缓存 key/小对象**：
  - `laneDemandGeometryKey` 返回 `laneHash`（laneHasher 写 ID/Net/From/To/Width/Layers/MaxVias），shared
    base/reservation/escape key 直接使用 laneHash；`laneDetailAttemptKey` 返回 laneHash（order/flags/weight/
    sorted avoids+guides 二进制编码），去除 fmt/fnv/Builder 分配。
  - `escapePortsWith` 去重 map 改 uint8 位掩码、ports 按 limit 预分配；`chamferLane` 输出按 len+4 预分配。
- **点成本 memo**：`lanePointCostTable.probe` 单次探测；hit 一次探测返回，miss 直接写空槽 `setAt`，
  仅 2/3 负载阈值时 fn→grow→insert，去掉 lookup+insert 双探测。
- **验证（离线，无现场 EDA 修改）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`
    （带 `KICAD_CLI` 真实 DRC）通过（`pkg/pcbsolve` 约 2.7 s、`pkg/pcbrouting` 约 0.5 s）；`internal/app`
    相关测试约 0.9 s 通过。
  - `go test -race ./pkg/pcbsolve ./pkg/pcbrouting` 定向 heap/flow/clearance/memo/cascade/Auto/blocker
    测试通过（约 10.3 s / 1.4 s）；`go vet`、`go build`、`gofmt`、UTF-8/LF、`git diff --check` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 5×/count=3：**0.0114–0.0118 s/op**、
    **8.8 MB/op**、**14.5–14.7k allocs/op**。对比 §11.43（0.0116–0.0136 s/op、7.9–8.5 MB/op、
    18.2–19.0k allocs/op）：分配对象约降 21%、耗时约降 5–10%，分配字节因 guide 网格桶/预分配略增约
    0.3–0.8MB/op。最新 2 s CPU profile（约 0.0108 s/op）：`solveWithCost` 13.8% flat、`pad.hit` 8.0%、
    `flowGraph.bfs` 6.7%、`gridQuery.query` 5.1%、`clearRuntime.clear` 5.1%、`heapPop` 4.4%、`dfs` 4.4%、
    `segmentIntersectsBox` 2.9%、`lanePointCostTable.probe` 2.7%；alloc_space 主要来自 template
    CSR/viaPairs、reservation/meta/index、base 与 `buildLaneBaseGridUncached.edges`。

### 11.45 guide/escape/key 热路径收敛、detour 轴表与 linear clearance bbox 内联（2026-12-20）

- **solve/clearance**：
  - `solveWithCost` 在 dense/阈值内网格预先按 x/y 轴计算 `detourX/detourY` 平方偏差表（复用 workspace slice），
    邻居检查由逐点 `withinDetourBox` 转为两次表读取 + 加法比较，并在通过裁剪后才构造 `Point`；非 dense 仍保留
    `withinDetourBox`，两者边界语义逐位一致。
  - `segmentClearRuntime.clear` 的 linear fallback（小对象 base 未建 grid）把 pad/trackSeg/via 的 AABB 拒绝内联到
    循环，命中后才调用 `hitIndexed`，去掉每项 `hit` 调用与重复 bbox；保留对象内 bbox 字段供 linear 快速拒绝。
  - 矩形 outline 边界检查合并外边与 margin 为单次 4 比较；`gridCellCoord` 用比较 + `int` 截断替代 `math.Floor`；
    query buckets 改 `[]int32` 直接存对象 index；`shapeBelow` 内联进 `hitIndexed`。
- **flow**：
  - `flowGraph.bfs` 缓存 `levels/caps/offsets/edgeTo/dynOffsets/dynEdges/staticLen` 与 blocked 长度，减少热循环字段加载；
  - `caps/origCaps` 压为 `int8`，模板 `viaPairs` 首遍计数后预分配；blocked 节点仍由 BFS/DFS 跳过。
- **guide/memo/cache/escape**：
  - `laneGuidePointIndex.nearestSq` 去除闭包改 `scanCellBest`；候选列表按 `maxCandidates` 预分配，guide 成本 memo
    不再复制 guide 点集，`laneGuide` 按范围预分配。
  - `laneDetailRouteOptionsKey` 改用 `laneHasher` 二进制字段；route cache key 复用 `optionsKey` 与 `strconv` mode
    片段；`laneHasher.addString` 按 8 字节块混合，`laneHashHex` 用栈缓冲查表，消除 `hex.EncodeToString` 临时分配。
    单 `strings.Builder` 预增长版本经 A/B 为负收益（约 +0.3 MB/op、+0.5k allocs/op）已回退为编译器 `+` 拼接。
  - 点成本 memo 首次建表直接按 hash 写槽，miss 路径合并探测/插入；nil guide 索引直接扫描原 guide；
    `escapePortsWith` 用扁平 `runs` arena 替代每端口独立 `Run` 切片；`chamferLane` 预分配。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbrouting ./pkg/pcbsolve -run 'TestSearch|TestWithinDetourBox|TestSolve|TestFlowGraph|TestLaneMaxFlow|TestLaneAssign|TestSegmentClear|TestLaneDetailRoute'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00932–0.00950 s/op、6.46–6.59 MB/op、11.32–11.47k allocs/op**；
    较 §11.44 约 0.0114–0.0118 s/op、8.8 MB/op、14.5–14.7k allocs/op 继续下降（耗时受并行波动，字节/对象稳定下降）。

### 11.46 RouteLanePlan 共享 base 复用、escape 零分配方向序与旋转三角复用（2026-12-20）

- **共享静态 base 复用**：
  - `expandLanePlan` 在 `LanePlanConfig.sharedBases == nil` 时创建一次有界 `laneDetailSharedBases` 并写回 `out.config`，
    使同一 `RouteLanePlan` / `BuildLaneFlowNets` 内的 escape、LaneAssign 与 LaneDetail 复用 compiled board/outline、
    `segmentClearBase`、base grid 与 escape 缓存；缓存仍为该调用私有，结果不暴露该字段。
  - `escapePortsWith` 在 selected 为空且 shared 存在时通过 `shared.getOrBuild(board, d, layer)` 复用静态 base 并
    `clearFast(nil)`，避免每个 pad/layer 重建 base 和重复编译 pad 几何；带 selected 的 escape 调用仍走独立
    reservation 路径，语义不变。
- **escape 零分配方向序与旋转三角复用**：
  - `escapeDirOrder` 改为返回固定 `[8]int`，直接按 index 排列 8 个互异方向，去掉临时切片和去重 map。
  - `padSupportAxes` 在 pad 层循环外只计算一次旋转 cos/sin，方向循环内复用，保持与 `padSupport` 相同浮点结果。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    定向 `go test -race ./pkg/pcbsolve -run 'TestEscape|TestLanePlan|TestRouteLanePlan|TestAutoRouteLanePlan|TestLaneDetailShared|TestLaneDetailRoute'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00908–0.00930 s/op、6.12–6.14 MB/op、9.98–10.05k allocs/op**；
    较 §11.45 约 0.00932–0.00950 s/op、6.46–6.59 MB/op、11.32–11.47k allocs/op，对象数下降约 12%。

### 11.47 via pad bbox 预过滤、aligned pointBelow、compact box payload 与 template cursor int32（2026-12-20）

- **viaClearChecker pad bbox 预过滤**：
  - `viaPadObstacle` 增加由 compiled pad 外接尺寸、铜/孔 padLimit 与 holeToHole 半径计算出的扩展 AABB（另加 1e-6 余量）；
    `viaClearChecker.clear` 在进入 `pointBelow` 和孔距检查前先用四次比较拒绝远处 pad，保持原有精确距离判定不变。
  - pad bbox 的旋转膨胀沿用 `buildSegmentClearBaseWithOutline` 的 `absCos*halfW+absSin*halfH` 保守外接矩形。
- **aligned `pointBelow` 内联 local 变换**：
  - `compiledPadGeometry.pointBelow` 在 `cos==1 && sin==0` 时直接做 `p-center` 减法，避免调用 `local`；
    计算顺序与原实现一致，circle/oval/roundrect/rect 的平方阈值与边界语义保持逐位等价。
- **compact boxes 与 cursor**：
  - `segmentClearBox` 移除独立 `hasBox bool`，将 hasBox 标志打包进 `payload` 第 29 位，剩余 29 位存 index、高 2 位存 kind；
    struct 从 48B 缩至 40B，网格构建与 query 解码同步更新。
  - `buildLaneFlowStaticTemplate` 的临时 `cursor` 从 `[]int` 改为 `[]int32` 并直接 `copy` offsets，临时分配字节减半。
  - linear clearance 的紧凑 bounds 副本 A/B 显示分配对象增加且耗时无净收益，已撤回，保留原 pad/track/via 结构体 bbox 内联检查。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve -run 'TestSegmentClear|TestCompiled|TestVia|TestFlowGraph|TestLaneMaxFlow|TestLaneAssign|TestLanePlan|TestRouteLanePlan|TestEscape'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00847–0.00864 s/op、6.05–6.17 MB/op、9.94–10.08k allocs/op**；
    较 §11.46 约 0.00908–0.00930 s/op，耗时下降约 6–7%，分配对象数与字节数保持低位。

### 11.48 segmentClearPad 去内嵌 Pad 副本与 reservation 段/过孔去冗余 bbox（2026-12-20）

- **`segmentClearPad` 去内嵌 `pcbmodel.Pad` 副本**：
  - `segmentClearPad` 不再保存完整 `pcbmodel.Pad`，改为保存 `net string` 并使用 `geom.center`；`hitIndexed` 仅需的
    center/net 字段此前已由 `compiledPadGeometry` 与 net 提供。
  - 结构体体积与 base pads 数组分配/缓存占用同步下降，buildSegmentClearBaseWithOutline 的 pad 追加不再复制完整 Pad。
- **reservation 段/过孔不再常驻 bbox**：
  - `segmentClearReservedSeg` 删除 minX/minY/maxX/maxY，从 80B 缩至 48B；`segmentClearReservedVia` 同样删除
    bbox 字段（保留 `at`/limits/expand），从 80B 缩至 48B。
  - 索引构建时按 `threshold+1e-6` 或 `expand` 现算 box；linear fallback 的 `hit` 在需要时现算 bbox 预过滤，
    `hitIndexed` 精确距离判定不变。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve -run 'TestSegmentClear|TestCompiled|TestVia|TestFlowGraph|TestLaneMaxFlow|TestLaneAssign|TestLanePlan|TestRouteLanePlan|TestEscape|TestLaneDetailShared'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00842–0.00864 s/op、5.54–5.59 MB/op、9.98–10.05k allocs/op**；
    较 §11.47 约 6.05–6.17 MB/op，分配字节下降约 8–10%，耗时与对象数保持低位。

### 11.49 laneBaseEdge 8B、单次 guide 直接成本与 blocker 平方距离（2026-12-20）

- **`laneBaseEdge` 12B→8B**：
  - 把 `via bool` 打包进 `from int32` 的符号位，保存 `from/to int32` 两个字段并用 `fromCell()/viaEdge()` 解码；
    `buildLaneBaseGridUncached` 的 edges 分配减少约 1/3，模板构建与测试 helper 同步使用解码方法。
- **单次使用 guide 跳过点成本 memo**：
  - 抽取 `laneGuidePointCost` 公共最近距离计算；新增 `laneDetailGuideCostCache.costDirect`，不建立点成本开放寻址表，
    直接按 guide 点集或 `laneGuidePointIndex` 求成本。
  - 在 `maxCandidates <= 1` 或 `guideIndex != 0` 的模式中，每个 guideIndex 在本 leg 只求解一次且 `SolveCost` 已按 cell
    缓存 `extra(p)`，因此无需二次 memo；仅 `maxCandidates > 1 && guideIndex == 0` 保留跨权重复用 memo。
- **blocker/避免 cost 计算去掉逐次 sqrt**：
  - `laneBlockerDetailsEntries`、`laneRipUpBlockers` 与 `laneAvoidCost` 在循环内只比较
    `pointSegmentDistanceSquared`，循环外求一次 `math.Sqrt`；最小值与阈值判断保持等价，减少高频 sqrt。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve -run 'TestSegmentClear|TestCompiled|TestVia|TestFlowGraph|TestLaneMaxFlow|TestLaneAssign|TestLanePlan|TestRouteLanePlan|TestEscape|TestLaneDetail|TestAutoRouteLanePlan'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00839–0.00846 s/op、5.28–5.31 MB/op、9.37–9.42k allocs/op**；
    较 §11.48 约 5.54–5.59 MB/op、9.98–10.05k allocs/op，分配字节下降约 4%，对象数下降约 6%。

### 11.50 静态 flow 模板移除 blocked entity→pair 反向索引（2026-12-20）

- **`maskStatic` 不再为 blockedNode 建立/扫描 entity→pair 反向索引**：
  - `flowStaticTemplate` 删除 `basePairOffsets/basePairPairs`，`buildLaneFlowStaticTemplate` 与通用
    `buildFlowStaticTemplateGroups` 同步移除 `buildFlowPairIndex`、`pairMeta` 及 baseCursor/baseOffsets 构建；
    模板分配减少 `basePairOffsets`、`basePairPairs` 与临时 baseCursor。
  - BFS 弹出 blocked 实体时跳过扩展、DFS 入口对 blocked 实体直接返回 0，因此 blocked 实体的入射边无需再把
    cap 置 -1；via mask（blockedVia/avoidVias）仍保留 viaPairs 屏蔽。reachable cut 的 center 循环同步跳过
    blockedNode，保持 cut 结果一致。
  - 内部回归更新：`TestFlowGraphStaticCapsDirtyRestore` 仅断言 blockedVia 对应 via pair 被 mask，模板 parity
    测试改为比较剩余 CSR/pairForward/viaPairs 字段。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve -run 'TestFlowGraph|TestLaneMaxFlow|TestLaneAssign|TestLanePlan|TestAutoRouteLanePlan|TestRouteLanePlan|TestFlowTemplate'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00816–0.00831 s/op、4.85–4.90 MB/op、9.55–9.65k allocs/op**；
    较 §11.49 约 5.28–5.31 MB/op，分配字节下降约 8%，耗时继续下降约 3%。

### 11.51 maskStatic 用 template 邻接偏移直接遮罩 blocked 节点边（2026-12-20）

- **不恢复 entity→pair 反向索引，直接沿 blocked 节点邻接遮罩**：
  - §11.50 去掉 `basePairOffsets/basePairPairs` 后，blocked 节点入射边未被置 -1，BFS 会把 blocked 节点写入 level
    并入队后再跳过；现改为 `maskStatic` 直接遍历 blockedNode 对应 entity 的 in/out 节点在 `tpl.offsets` 中的邻接边，
    将每条边的 `fi` 及其 `edgeRev` 都置 -1 并调用 `touchCap`。
  - 每个 pair 的正/反向边分别在两端节点邻接表中出现，因此遍历 blocked entity 的两个节点即可覆盖全部入射 pair；
    重复边由 `caps == -1` 与 capsTouchGen 幂等去重，无需额外反向索引或构建期分配。
  - BFS/DFS 的 blocked 检查继续保留；cut center 跳过 blockedNode 保持结果一致；内部 caps 回归测试按邻接边
    期望（blockedNode0 遮罩 pair0/pair1，blockedVia3 遮罩 via pair3）更新。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve -run 'TestFlowGraph|TestFlowTemplate|TestLaneMaxFlow|TestLaneAssign|TestLanePlan|TestAutoRouteLanePlan|TestRouteLanePlan'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00806–0.00809 s/op、4.73–4.80 MB/op、9.38–9.50k allocs/op**；
    较 §11.50 约 0.00816–0.00831 s/op、4.85–4.90 MB/op、9.55–9.65k allocs/op，耗时、字节和对象数均继续下降。

### 11.52 静态 flow 模板移除 pairForward（2026-12-20）

- **`flowViaPair` 直接记录 forward edge 索引**：
  - §11.51 之后 blocked 节点遮罩已不再依赖 pair 编号，`pairForward` 只剩 via mask 的 pair→forward edge 映射用途；
    现将 `flowViaPair` 的 `pair` 字段改为 `edge int32`（直接保存 forward edge 索引），`maskStaticPair` 直接接收 forward edge。
  - `buildLaneFlowStaticTemplate` 与通用 `buildFlowStaticTemplateGroups` 同步删除 `pairForward` 分配/填充及
    pairIndex 计数，模板每操作再省一个 totalPairs 长度的 int32 数组。
  - 内部回归更新：`flow_internal_test` 改为遍历 `edgeTo/origCaps` 检查 mask 结果（避免依赖已删除的 pairForward），
    模板 parity 只比较剩余字段。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve -run 'TestFlowGraph|TestFlowTemplate|TestLaneMaxFlow|TestLaneAssign|TestLanePlan|TestAutoRouteLanePlan|TestRouteLanePlan'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00805–0.00815 s/op、4.52–4.62 MB/op、9.34–9.50k allocs/op**；
    较 §11.51 约 4.73–4.80 MB/op，分配字节下降约 4–5%，耗时与对象数保持低位。

### 11.53 solve 状态解码单除法、query 粗范围拒绝与 linear 切片提升（2026-12-21）

- **solveWithCost 状态解码**：
  - `stateFromIndex` 将 `idx%9`/`cell%gridH` 的两次取模除法改为一次除法加减法：
    `cell:=idx/9; heading:=idx-cell*9; x:=cell/gridH; y:=cell-x*gridH`，减少每次弹出状态的整数除法。
- **query 粗范围拒绝**：
  - `segmentClearGridQuery.query` 在坐标换算前先比较 segment bbox 与 grid 全局 min/max，完全不相交时清空 buckets 后
    直接返回，跳过 `gridCellCoord` 与 cell 循环。
- **linear clearance 切片提升**：
  - `segmentClearRuntime.clear` 的 linear fallback 将 `pads/tracks/vias` 保存为局部切片变量供 range 与循环体共用，
    避免循环内重复加载 slice header。
- **负收益 A/B（均已回退）**：
  - 将 rect outline 四边 margin 检查内联进 clear 后比调用 `compiledOutline.segmentInsideSegment` 慢，已恢复方法调用；
  - `segmentClearIndexMinItems` 24→16 增加 base query/seen 分配并变慢；
  - 线性 pad 的 uint64 位图网格增加每 base 分配且未降低耗时；
  - guide index `invCellSize` 乘法与 nearestSq 内部边界快路径使 nearestSq/scanCellBest 占比显著上升，已恢复 `Floor`
    除法与原 strips lower bound；
  - 手写内联 dense heapPop 未观察到收益。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve ./pkg/pcbrouting -run 'TestSearch|TestSolve|TestSegmentClear|TestCompiledOutline|TestLaneDetailBlocker|TestLaneAssign|TestFlowGraph|TestLanePlan'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3（无并行测试干扰）：**0.00776–0.00794 s/op、4.48–4.60 MB/op、9.24–9.45k allocs/op**；
    较 §11.52 约 0.00805–0.00815 s/op、4.52–4.62 MB/op、9.34–9.50k allocs/op 继续下降。

### 11.54 DFS 延迟加载 edgeRev 与索引阈值提前返回（2026-12-21）

- **DFS 延迟 rev 加载、复用 cap 读取**：
  - `flowGraph.dfs` 静态边只在递归成功（`d > 0`）后才读取 `tpl.edgeRev[pos]`，失败边不再每步加载反向边表；
  - `capPos := g.caps[pos]` 同时用于 `>0` 判断与 pass 计算，避免重复读取；
  - 动态边路径在递归前只加载 `to`，成功后才读取 `e.rev`。
- **小 base / reservation 索引提前返回**：
  - `buildSegmentClearIndex` 在 `total < segmentClearIndexMinItems` 时先返回 nil，不再构造 `segmentClearIndex` 与
    boxes 切片后才被 `buildSegmentClearGrid` 拒绝；
  - `buildSegmentClearReservationIndex` 对 `total < segmentClearReservationIndexMinItems` 同理提前返回 nil。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve ./pkg/pcbrouting -run 'TestFlowGraph|TestLaneMaxFlow|TestLaneAssign|TestLanePlan|TestSegmentClear|TestGeometry|TestLaneDetailBlocker'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3（无并行测试干扰）：**0.00766–0.00777 s/op、4.48–4.50 MB/op、9.19–9.23k allocs/op**；
    较 §11.53 约 0.00776–0.00794 s/op、4.48–4.60 MB/op、9.24–9.45k allocs/op 继续下降。

### 11.55 laneBaseEdge/模板 cursor 缓冲池与 linear clear bbox 提升（2026-12-21）

- **laneBaseEdge 缓冲池**：
  - `buildLaneBaseGridUncachedMode` 的生产路径从有界 channel pool 获取 `[]laneBaseEdge`，模板构建完成后将
    `grid.edges` 置 nil 并归还缓冲；构建期之外不再保留边数组。
  - 测试 parity 检查通过 `buildLaneBaseGridUncachedKeepEdges` 保留独立 edges 数组，不影响生产路径。
- **flowStaticTemplate cursor 缓冲池**：
  - 特化与通用模板构建都从有界 channel pool 获取 `[]int32` cursor 并 `copy` offsets，`defer` 归还；
    避免每次模板构建分配并清零节点数长度的临时数组。
- **linear clear bbox 局部化**：
  - `segmentClearRuntime.clear` linear fallback 将 `seg.minX/maxX/minY/maxY` 提前存入局部变量，pads/tracks/vias
    循环的 box 比较不再每轮从 `seg` 读取。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve -run 'TestFlowGraph|TestFlowTemplate|TestLaneMaxFlow|TestLaneAssign|TestLanePlan|TestRouteLanePlan|TestSegmentClear|TestLaneDetailBlocker'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00781–0.00802 s/op、4.05–4.13 MB/op、9.22–9.36k allocs/op**；
    较 §11.54 约 4.48–4.50 MB/op，分配字节下降约 9%，耗时在测量波动范围内保持稳定。

### 11.56 移除 BFS/DFS blocked 分支与 clear 冗余条件（2026-12-21）

- **flow BFS/DFS blocked 分支移除**：
  - `maskStatic` 已把所有 blocked 实体的入射静态边双向 cap 置 -1，动态 port 也在 `filterPort` 排除 blockedNode，
    因此 `flowGraph` 不再保存 `blockedNodes` 字段，BFS 每节点与 DFS 每次递归入口都不再检查 blocked 实体；
    blocked 节点不会被 BFS 发现或进入 DFS。
- **clear / outline 小路径**：
  - `segmentClearRuntime.clear` 的 base/reservation 分支改为只判断 `rt.baseQuery != nil` / `rt.resQuery != nil`
    （`newRuntime` 已保证 query 与 index grid 同生），去掉每次 clear 的重复 `index != nil` 检查。
  - `compiledOutline.segmentInsideSegment` 将 `c.rect` 分支放在 `!c.hasPoints` bbox-only 分支之前，矩形板少一次分支判断。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve -run 'TestFlowGraph|TestFlowTemplate|TestLaneMaxFlow|TestLaneAssign|TestLanePlan|TestRouteLanePlan|TestSegmentClear|TestCompiledOutline|TestLaneDetailBlocker'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00785–0.00790 s/op、4.00–4.11 MB/op、9.13–9.32k allocs/op**；
    较 §11.55 约 4.05–4.13 MB/op、9.22–9.36k allocs/op，耗时/字节/对象数保持稳定并小幅下降。

### 11.57 solveWithCost 绑定 dense workspace 局部切片（2026-12-21）

- **workspace 字段局部化**：
  - `solveWithCost` 在 `beginStates/beginExtra/beginGridEdges` 之后把 `seen`/`generation`、`dist`、`parent`、
    `extraSeen/extraValues/extraGeneration`、`gridEdgeSeen/gridEdgeVal/gridEdgeStamp` 绑定到局部变量；
    循环内不再经 `workspace.*` 与内联 helper 反复读取字段，也避免 heapPop/Push/Update 指针调用后重新加载 workspace 字段。
  - 直接展开 `seenState/markState`、`extraSeenAt/markExtra`、`gridEdgeState/setGridEdge` 的等价格式，`reconstruct`
    使用绑定的 `parent` 切片。
- **负收益 A/B（已回退）**：
  - `laneGuideIndexMinPoints` 由 9 提高到 32 后线性扫描 guide 成本占比明显上升（约 7.6% CPU 对比索引路径约 4%），已恢复为 9。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbrouting ./pkg/pcbsolve -run 'TestSearch|TestSolve|TestLaneGuidePointIndex|TestLanePlan|TestAutoRouteLanePlan|TestRouteLanePlan'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00775–0.00785 s/op、3.99–4.02 MB/op、9.15–9.19k allocs/op**；
    较 §11.56 约 0.00785–0.00790 s/op、4.00–4.11 MB/op 继续小幅下降。

### 11.58 heap stamp bits 预计算与多项负收益 A/B（2026-12-21）

- **heap generation 编码预计算**：
  - `solveDenseWorkspace` 新增 `heapStampBits` 与 `heapClearBits`，在 `beginHeap` 中一次性计算
    `stamp<<32` 与 `stamp<<32|0xffffffff`；
  - `setHeapPos` / `clearHeapPos` 直接使用预计算值，避免每次堆上移/下移写 `heapSlots` 时重复左移拼接。
- **负收益 A/B（均已回退）**：
  - BFS 改为不发现 sink 即早停、完整构建层图后 benchmark 约 9.1 ms/op（原早停约 7.8 ms/op），保留早停；
  - `laneGuideIndexMinPoints` 9→32 让线性 guide 扫描成为热点（约 7.6% CPU），恢复为 9；
  - viaPairs 仅存 edge、maskStatic 时由 edgeTo/edgeRev 现算 baseA/baseB 使 maskStatic CPU 升至约 3.25%，恢复为紧凑结构直存 baseA/baseB/edge；
  - nearestSq 的 scanned-rectangle 内边界 lower bound 快路径（含 grid 边界侧剔除）A/B 为中性，恢复原 strips lower bound。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbrouting ./pkg/pcbsolve -run 'TestSearch|TestSolve|TestLaneGuidePointIndex|TestLanePlan|TestFlowGraph|TestLaneMaxFlow|TestLaneAssign|TestRouteLanePlan'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00778–0.00788 s/op、4.00–4.06 MB/op、9.14–9.24k allocs/op**。

### 11.59 laneHasher.addUint64 本地状态循环（2026-12-21）

- **一次处理 8 字节**：
  - `laneHasher.addUint64` 将 `h.lo/h.hi` 绑定为局部变量，循环 8 次按低到高字节执行
    `lo^=v&0xff; mulHi,mulLo:=bits.Mul64(lo,primeLo); hi=...; lo=mulLo; v>>=8`，结束后写回；
  - 消除原实现逐字节调用 `addByte` 及每次调用反复读写 `h.lo/h.hi`，字节输入顺序与 FNV-1a 128 结果逐位一致。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve -run 'TestLaneHasher|TestLaneDetail|TestLaneGuide|TestLanePlan|TestRouteLanePlan|TestAutoRouteLanePlan'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00774–0.00787 s/op、4.00–4.12 MB/op、9.14–9.33k allocs/op**；
    CPU profile 中 `addUint64` 平坦占比由约 1.8% 降至约 1.3%，耗时保持低位。

### 11.60 addString 尾字节本地 FNV 与 heapPop root 直接清除（2026-12-21）

- **`laneHasher.addString` 尾字节不再逐次调用 `addByte`**：
  - 8 字节块循环后，若仍有不足 8 字节的尾部，绑定 `lo, hi := h.lo, h.hi` 在本地完成逐字节 FNV-1a 128 更新，
    结束后写回；输入字节序列与 hash 结果保持逐位一致。
- **`heapPop` root 直接写 `heapClearBits`**：
  - 堆中任意节点均由 `heapPush/heapUpdate` 使用当前 stamp 写入 `heapSlots`，root 取出后无需再次判断 stamp 匹配；
    `heapPop` 直接写 `heapClearBits`，删除仅此处使用的 `clearHeapPos` 方法。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbrouting ./pkg/pcbsolve -run 'TestSearch|TestSolve|TestLaneHasher|TestLaneDetail|TestLanePlan|TestRouteLanePlan|TestAutoRouteLanePlan'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00778–0.00794 s/op、3.99–4.06 MB/op、9.13–9.24k allocs/op**；
    耗时/字节/对象数保持低位，微优化净收益主要体现为 hash 尾部与堆弹出少调用/少分支。

### 11.61 reservation 按层相关性缓存与 board 级 compiled pad 几何共享（2026-12-21）

- **base 共享 compiled pad 几何与身份信息**：
  - `compiledBoardGeometry` 新增 `pads []compiledBoardPad`，在 `newCompiledBoardGeometry` 中一次性编译每个 pad 的
    `compiledPadGeometry`、`net`、`ref`（`component+"."+number`）、`component`、`layer`、`drill`；
    `laneDetailSharedBases.compiledBoard` 缓存该 board 快照，所有 demand/layer 的 base 共享同一份。
  - `segmentClearPad` 不再内嵌 `compiledPadGeometry`/`net`/`ref`/`component`，只保留 bbox、padLimit、hole/circle 平方阈值、
    `hitKind` 和指向 `compiledBoardPad` 的指针；`hitIndexed` 通过该指针读取几何与身份字段。
    `buildSegmentClearBaseParts` 使用共享 pad 列表，消除每个 base 的 pad 几何复制与 `ref` 字符串重复拼接；
    独立 `buildSegmentClearBase`/`buildSegmentClearBaseWithOutline` 路径仍构建等价的 compiled pad 快照。
- **reservation key 仅包含当前 base layer/net 相关内容**：
  - 新增 `laneReservationLayerHash(selected, net, layer)`：按 selected 顺序只哈希 `route.Net != net && route.Layer == layer
    && len(Points) >= 2` 的 route（ID/Net/Width/各点），以及所有 `via.Net != net` 的 via（ID/Net/From/To/At/Diameter/Drill）
    和贡献候选的 DemandID；与 reservation 无关的候选层/网络变更被跳过。
  - `selectedReservation` 用该 hash 作为本地 memo 与 `sharedBases.getOrBuildReservation` 的 key；clear/route/attempt/visited
    等其它缓存仍使用完整 selectedHash，语义不变。
  - 采用精确 layer-relevant key 复用而非增量前缀修改：共享 reservation 被多个 clear 闭包 long-lived 引用，不能安全原地追加
    segments/index；该 key 已让非相关 selected 变化直接命中同一不可变 reservation。
  - 新增 `TestLaneDetailReservationLayerRelevantCache`：无关层新增 route 复用同一 reservation（hits/misses 验证）；
    新增 other-net via 则触发重建。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve -run 'TestSegmentClear|TestCompiled|TestLaneDetail|TestLanePlan|TestAutoRouteLanePlan|TestRouteLanePlan'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00778–0.00793 s/op、3.23–3.27 MB/op、8.09–8.17k allocs/op**；
    较 §11.60 约 3.99–4.06 MB/op、9.13–9.24k allocs/op，分配字节下降约 19%，对象数下降约 11%，耗时保持稳定。

### 11.62 Check 复用段长度距离计算（2026-12-21）

- **每段只计算一次 `distance(a,p)`**：
  - `Check` 循环内将 `segLen := distance(a,p)` 保存为局部变量，用于退化判断、`totalLength` 累加以及转角向量
    `vx/vy` 的归一化；
  - 将上一段 `segLen` 保存为 `prevLen`，替代转角处重复调用的 `distance(b,a)`。
  - 同一参数/反向参数的平方距离完全相同，因此错误判定、转向阈值和长度累计结果逐位一致；路径合法性硬约束语义不变。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbrouting ./pkg/pcbsolve -run 'TestCheck|TestSolve|TestSegmentClear|TestLanePlan|TestRouteLanePlan|TestAutoRouteLanePlan'` 通过；
    `go vet`、`gofmt` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00767–0.00776 s/op、3.20–3.25 MB/op、7.97–8.12k allocs/op**；
    较 §11.61 约 0.00778–0.00793 s/op、3.23–3.27 MB/op、8.09–8.17k allocs/op 继续小幅下降。

### 11.63 laneDetailChoiceRoutes 栈上插入排序去 entries 分配（2026-12-21）

- **链路选择路径恢复避免临时 entries 堆分配**：
  - `laneDetailChoiceRoutes` 不再调用 `laneDetailChoiceEntries`（后者按链表长度 `make([]laneDetailSelectedEntry, 0, count)` 并 `sort.Slice`），
    改为复用调用栈上的 `[16]laneDetailSelectedEntry`；超过 16 个 demand 时才按 count 分配切片。
  - 选择链本身只有个位数/十位数长度，按 `index` 做手写插入排序即可保持与原排序一致的按 demand 升序结果；
    输出 `[]JointCandidate` 仍按 count 一次性分配并返回，不改变调用方持有或修改切片的所有权语义。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve -run 'TestLaneDetail|TestLanePlan|TestRouteLanePlan|TestAutoRouteLanePlan'` 通过；
    `go vet`、`gofmt`、`git diff --check` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00769–0.00787 s/op、3.22–3.24 MB/op、7.81–7.84k allocs/op**；
    较 §11.62 约 7.97–8.12k allocs/op，分配对象数下降约 2%，耗时与分配字节基本持平。

### 11.64 lane key/guide index/clear query 分配削减与 flow 边界局部化（2026-12-21）

- **lane detail cache key 全面改用二进制 `laneHasher`**：
  - `laneDemandPathKey` 由 `fnv.New128a` + 多条 `fmt.Fprintf` 改为 `newLaneHasher()` 逐字段 `addString`/`addFloat64`/`addInt`，
    并对 path cell 写入 layer/point；`laneAvoidListKey`、`newLaneDetailKeyState` 的 board/step prefix，以及无 keyState 时
    `laneDetailRouteCacheKey` 的完整动态 key 同步改用二进制流式 hash。
  - 新增 `laneHasher.addHash(laneHash)` 以无分配方式把候选 128-bit hash 组合进动态 key；`lane_detail.go` 移除 `hash/fnv` 导入。
  - 这些 key 仍是确定性 32 位 hex 的内部缓存命名空间，不改变任何路由/几何语义；避免每条 demand/path/avoid 的反射格式化与
    `strings.Split` 级临时分配。
- **`Board.Pad` 无分配解析端点**：
  - `pkg/pcbmodel/model.go` 的 `Board.Pad` 用 `strings.Cut(ref, ".")` 取代 `strings.SplitN(ref, ".", 2)`；
    仍只在首个 `.` 切分，无 `.` 或组件/pad 不存在/重复 pad 的失败语义不变。
- **segmentClear 查询状态合并与按需 seen**：
  - `segmentClearRuntime` 内嵌 `baseQuery/resQuery segmentClearGridQuery` 值（`grid == nil` 表示无索引），由 runtime 单次分配承载
    两个 query 状态；移除独立 `newSegmentClearGridQuery` 分配与构造函数，测试改查 `.grid`。
  - `segmentClearGridQuery.seen` 改为延迟分配：仅在跨两格去重分支或通用多格/always 分支首次需要时才分配 `make([]uint32, len(grid.boxes))`；
    单格路径、越界返回和无索引运行时不分配 seen。
- **guide 点索引减少分配**：
  - `newLaneGuidePointIndex` 将 `offsets` 与 `items` 合并到同一 `[]int32` backing array，仅保留一次切片分配；
    构建用 cursor 在 `cellCount <= 64` 时走 `[64]int32` 栈数组，更大网格才堆分配。
- **flow BFS/DFS 边界与切片局部化**：
  - BFS 每个节点缓存静态 CSR 的 `start/end` 与动态 CSR 的 `startDy/endDy`，避免每边重复读取 `offsets[v+1]`；
  - DFS 缓存 `levels/caps/iter/tplEdgeTo/tplEdgeRev/staticEnd` 局部 slice/边界，递归更新仍写回同一底层 caps 数组；
    访问顺序、早停和增广语义不变。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel -run 'TestLaneDetail|TestLanePlan|TestRouteLanePlan|TestAutoRouteLanePlan|TestSegmentClear|TestCompiled|TestGeometry|TestFlow|TestLaneMaxFlow|TestLaneAssign|TestBoard|TestPad'`
    通过；`go vet`、`gofmt`、`git diff --check` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00754–0.00767 s/op、3.12–3.19 MB/op、6.37–6.48k allocs/op**；
    较 §11.63 约 0.00769–0.00787 s/op、3.22–3.24 MB/op、7.81–7.84k allocs/op，分配对象数下降约 18%，耗时与分配字节继续下降。

### 11.65 cost cache 池化、escape 只读复用及分配削减（2026-12-21）

- **guide/avoid leg 成本缓存池化与值化 memo**：
  - `laneDetailGuideCostCache`/`laneDetailAvoidCostCache` 改用有界 GC-stable channel pool（guide 64、avoid 128），
    leg 结束 `release` 时释放内部 memo 表/guide index 并清空字段，池外对象丢弃不阻塞。
  - `memos` 由 `[]*laneDetailPointCostMemo` 改为值切片 `[]laneDetailPointCostMemo`，`fn == nil` 表示未初始化；
    `laneDetailPointCostMemo.release` 统一归还 table、清空 fn 和调用计数，避免闭包/guide 引用被池化对象长期持有。
  - guide cache 增加 `indices []*laneGuidePointIndex` 并按 `(leg, guide index)` 缓存；avoid/diversify cache 在无 groups
    或首条路径产生前不再构建，避免空成本对象。
- **guide 点索引池化与 backing 复用**：
  - `laneGuidePointIndex` 增加 `storage []int32` 与有界 channel pool（64）；`newLaneGuidePointIndex` 复用索引对象和足够容量的
    `storage`（清空后重建 offsets/items），`releaseLaneGuidePointIndex` 清空 points/offsets/items 后归还；由 guide cache
    release 统一回收，不跨 cache 共享可变索引。
- **route candidate 栈上小对象与去重**：
  - changes/viaOptions/layers/ranges/avoidSets/starts/ends/legOptions 改为有界栈数组（超过容量时由 append 自然回退堆分配）；
    `avoidSets` 用小型 `(layer, groups)` 列表替代 map，并利用 avoid cache 自身复制去掉 avoids 点的重复复制。
  - leg 内 mode 去重由 map 改为小型栈切片线性比较；candidate 去重对 `maxCandidates <= 16` 用栈上 hash/index 数组线性匹配，
    更大值回退 map；`candidate.Routes` 精确预分配、`Vias` 按多段预分配。
  - 尝试将 `legPaths`/path combination 存到栈数组时因逃逸使分配字节明显上升（例如 `legPathStore` 每 op 约 65 KB），已回退；
    仅保留不逃逸的栈 scratch 与精确预分配。
  - `laneDetailRipUpOrders` 用 `[128]bool` 栈 seen + 越界 map 回退替代每次 build 的 `map[int]bool`，front 用 `[8]int`
    栈缓冲（超出自然增长），输出外层按 `2+2*len(blockers)` 预分配，顺序与去重语义不变。
  - `cloneLaneCandidates` 将多层候选的 Routes/Points/Vias 分别放入连续 backing store 再切片（保持独立 len/cap 防越界写串扰），
    减少多候选场景的零散分配。
- **escape 只读缓存与 expand 复用**：
  - 新增内部 `escapePortsForDemandCachedRaw`：缓存 miss 时直接保存构建结果，hit/miss 均返回只读缓存切片；
    `escapePortsForDemandCached` 作为兼容 wrapper 仍返回深克隆，避免调用方修改污染缓存。
  - `expandLanePlan` 改用 raw 只读接口并把 `LaneCell.Run` 直接引用只读 `port.Run`（所有内部消费均只读，返回 nets 不暴露内部
    `sharedBases`）；同时预分配 `out.nets/out.plans` 及每个 net 的 `Starts/Goals`，`copyDemand.Layers` 直接引用只读 layers 去冗余复制。
- **grid 构建 cursor**：
  - `buildSegmentClearGrid` 的 cursor 在 `cellCount <= 512` 时走 `[512]int32` 栈数组，超过才堆分配。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve -run 'TestLaneDetail|TestLanePlan|TestRouteLanePlan|TestAutoRouteLanePlan|TestEscape|TestSegmentClear|TestFlow|TestLaneMaxFlow|TestLaneAssign'`
    通过；`go vet`、`gofmt`、`git diff --check` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00751–0.00770 s/op、2.99–3.00 MB/op、4.58–4.61k allocs/op**；
    较 §11.64 约 0.00754–0.00767 s/op、3.12–3.19 MB/op、6.37–6.48k allocs/op，分配对象数下降约 28%，
    分配字节下降约 5–6%，耗时保持同档。

### 11.66 跨轨迹只读缓存、单层候选直出与路径工具分配削减（2026-12-21）

- **pad ref 字符串按需物化**：
  - `compiledBoardPad` 不再保存 `ref string`，改存 `component` 与 `number` 原字符串；`segmentClearPad` 命中时返回
    `object: component, ref: number` 的紧凑 hit，`rejectHit` 仅在 `observe != nil` 时拼接 `component+"."+number` 并还原
    `Object/Ref`，未观察的 fast 路径与冲突判断不再为每个 pad 预先分配拼接字符串。
- **跨轨迹共享 guide variants 与零权重 guide 跳过**：
  - `laneDetailSharedBases` 增加有界 `guides` 缓存（FIFO 256），`laneDetailGeometryMemo.guideVariants` 本地 miss 后读取/回填共享表，
    仍保留本地 memo 命中计数；不同 order 轨迹复用同一 path/layer/range/chamfer/alternate 的 guide variants。
  - `laneDetailGuideCostCache.cost`/`costDirect` 在 `weight == 0` 时直接返回包级 `laneZeroPointCost`，避免为只做 avoid/无 cost
    模式的 SolveCost 计算 guide 最近距离和建 memo/index，同时保持 `extra != nil` 的零成本闭包含义不变。
  - 曾尝试为 shared board/base/reservation/guide 引入 per-key pending channel 合并并发构建；现场合并率低且 pending map/channel
    分配明显，已回退，仅保留共享缓存双检读取。
- **单层 route candidate 直出与结构化 route cache key**：
  - `laneDetailRouteCandidatesWithAvoidUncached` 对 `len(layers) == 1` 直接遍历 `legOptions[0]` 构造单路由候选并内联复用
    hash 去重/碰撞处理，跳过 `pathCombos` 的中间 `[]LayerRoute` 切片；`legPaths` 使用 `[8][]Point` 栈 buffer，超过容量由 append
    自然回退；任意多层路径继续走原 pathCombos 流程。
  - route cache key 由内部拼接 string 改为 `laneHash` 值 key：fast path 用 `laneHasher` 流式组合 prefix/options/demand/selected/
    avoid/weight/bool/maxCandidates（预计算字段仍来自 keyState），无 keyState 回退原动态 hash；`laneDetailRouteCacheKey` 兼容函数
    保留原字符串格式供测试校验，内部 map 不再生成中间 key 字符串。
  - `cloneLaneCandidates` 仍保留深克隆隔离（回归测试验证调用方修改 hit 结果不会污染缓存）；曾尝试去掉缓存拷贝，因
    `TestLaneDetailRouteCachePrecomputedKey` 明确要求不别名而回退。
- **grid、路径工具与其他热点分配/CPU**：
  - `buildSegmentClearGrid` 将 `cellOffsets` 与 `cellItems` 合并到同一 `[]int32` backing store；单元格计数在 `cellCount <= 512`
    时用 `[513]int32` 栈缓冲，减少一次 grid 分配。
  - `pcbrouting.Direct45` straight/diagonal 分支直接按需分配 2/4 槽，straight 路径按 epsilon 去重不再调用 `Compress`；
    `Compress` 按输入长度预分配并保持空输入返回 nil；`Metrics` 用 `[64]Point` 栈压缩流直接计算长度/转折数，避免为每路径复制切片。
  - `validateExternalCoverage` 在无 translation-search groups 时直接返回 nil，跳过纯校验路径上的 pad ref 拼接与 map 构建。
  - `laneAvoidGuides` 用栈层计数/插入排序替代 map，按层精确预分配 points；`laneBlockerDetailsEntries` 预提取 path 唯一 layer
    列表替代每 route 扫描整条 path。
  - `compiledOutline.segmentInsideSegment` 拆出矩形快速判定，clear runtime 与 observe 路径内联 rect limit 比较，非矩形走
    polygon 分支；`segmentClearBase` 预计算 `outlineLimit`。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve ./pkg/pcbrouting -run 'TestLaneDetail|TestLanePlan|TestRouteLanePlan|TestAutoRouteLanePlan|TestEscape|TestSegmentClear|TestFlow|TestLaneMaxFlow|TestLaneAssign|TestCheck|TestSolve|TestMetrics|TestDirect|TestCompress|TestBevel|TestOptimize'`
    通过；`go vet`、`gofmt`、`git diff --check` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00762–0.00782 s/op、2.88–2.90 MB/op、3.36–3.37k allocs/op**；
    较 §11.65 约 0.00751–0.00770 s/op、2.99–3.00 MB/op、4.58–4.61k allocs/op，分配对象数下降约 26%，
    分配字节下降约 3–4%，耗时处于同档波动范围。

### 11.67 bounded map 小 hint 预分配与 A/B 取舍（2026-12-21）

- **有界缓存表构造 hint**：
  - 新增 `newLaneBoundedMapHint(max, hint)`，按小容量 hint 预分配 `entries` 与容量不超过 4 的 `order`，
    原有 `newLaneBoundedMap` 继续等价于 hint=0 路径。
  - 热表默认 hint=8，`clears`/本地 `reservations`/共享 `reservations` 使用 hint=16；`vias` 与 `baseGrids` 保持 lazy
    默认。构造时同时避免过大的 `order` 容量，减少 map bucket/order 增长分配并控制保留字节。
  - A/B：初版 32/16 hint 将对象数降到约 3.18–3.21k，但分配字节升到约 2.96–2.98 MB；统一降到 8 后字节回到约
    2.85–2.87 MB、对象数约 3.25–3.29k；再单独提高 `guides`/`selectedAvoid` 到 16 会同时恶化对象数与字节，已回退。
  - 尝试为 `laneDetailChoiceMap` 与 `visitedStates` map 按元素数预分配，A/B 后对象数与字节均上升，已回退，保留默认
    小 map 增长策略。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve ./pkg/pcbrouting -run 'TestLaneDetail|TestLanePlan|TestRouteLanePlan|TestAutoRouteLanePlan|TestEscape|TestSegmentClear|TestFlow|TestLaneMaxFlow|TestLaneAssign|TestCheck|TestSolve|TestMetrics|TestDirect|TestCompress|TestBevel|TestOptimize'`
    通过；`go vet`、`gofmt`、`git diff --check` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00764–0.00778 s/op、2.87–2.91 MB/op、3.27–3.31k allocs/op**；
    较 §11.66 约 0.00762–0.00782 s/op、2.88–2.90 MB/op、3.36–3.37k allocs/op，分配对象数继续下降约 2–3%，
    分配字节保持同档，耗时处于波动范围。

### 11.68 choice 节点 chunk arena 与 rip-up 轨迹复用（2026-12-21）

- **lane detail 递归 choice 节点按 chunk 分配**：
  - `laneDetailOrderDetailedWithBudget` 内不再为每个候选分支单独 `&laneDetailChoice{}`，改为按 8 节点
    `laneDetailChoiceChunk` 链式 arena 切分；多候选分支与单候选分支均使用同一 arena，chunk 通过 `next` 保持旧节点存活。
  - 候选链路与 `bestHead`/返回链在本次递归期间保持稳定，节点在递归结束后整体由 GC 回收；A/B 中 16 节点 chunk 对象数/字节
    未优于 8 节点，保留 8 节点以限制单次分配体积。
- **order/rip-up 轨迹结果复用**：
  - `laneDetailOrderRounds` 的 `best.Failed`/`best.FailureDetails` 在 best 更新时 `clear` 后复用已有 map bucket；
    `best.Routes` 按容量复用/重新预分配；排序用 `[16]int` 栈缓冲，超过容量才扩容。
  - 单个 blocker 时 alternative-route attempts 直接复用已构建的 `avoid` map，不再为每个 blocker 建单键 map；队列初始
    容量预分配为 4，减少局部 append 扩容。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve ./pkg/pcbrouting -run 'TestLaneDetail|TestLanePlan|TestRouteLanePlan|TestAutoRouteLanePlan|TestEscape|TestSegmentClear|TestFlow|TestLaneMaxFlow|TestLaneAssign|TestCheck|TestSolve|TestMetrics|TestDirect|TestCompress|TestBevel|TestOptimize'`
    通过；`go vet`、`gofmt`、`git diff --check` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00765–0.00781 s/op、2.85–2.88 MB/op、3.09–3.15k allocs/op**；
    较 §11.67 约 0.00764–0.00778 s/op、2.87–2.91 MB/op、3.27–3.31k allocs/op，分配对象数下降约 5%，
    分配字节小幅下降，耗时同档。

### 11.69 clear runtime chunk arena、flow path scratch 与 rip-up 去重（2026-12-21）

- **lane detail clear runtime 使用 memo 内 chunk arena**：
  - `laneDetailGeometryMemo` 增加 8 槽 `laneDetailClearRuntimeChunk` 链；`segmentClear` 不再每次调用
    `base.newRuntime(reservation)` 独立堆分配 runtime，而是从当前 memo 的 chunk 切分并初始化
    `base/reservation/baseQuery.grid/resQuery.grid`。runtime 地址在 memo 生命周期内稳定，每个 clear closure
    仍持有独立 query state，memo 释放时整块回收；`memo == nil` 保留原 `clearFast` 路径。
  - A/B 对比中 `legPathsBuf [8][]Point` 因逃逸实际按 192B/次分配，已回退为普通 `var legPaths [][]Point`，
    减少分配字节；`laneDetailChoiceMap`/`visitedStates` 的 map 预分配仍表现为负收益，保持默认小 map 增长；
    lazy 初始化 best 失败 map 对象数无改善，也已回退。
- **flow result path/center 复用 scratch 精确复制**：
  - `flowPortScratch` 增加 `pathBuf`/`centerBuf`，在 `laneMaxFlowWithBaseContext` 内按 net 复用临时
    path/center 积累缓冲；输出到 `result.Paths/PathCenters` 时按最终长度精确复制，保留空结果的非 nil 空切片语义，
    去掉每次 net 的 cap16/4 预分配及 append 扩容。
- **rip-up 单 blocker 重复顺序跳过**：
  - `laneDetailRipUpOrders` 在 `len(blockers) == 1` 时，前两条 `[failed, blocker]`/`[blocker, failed]` 已覆盖后
    两组 per-blocker 循环产生的完全相同结果，直接返回前两条，减少重复 order 切片和 build 分配；调用方仍按
    `seen` 去重，顺序集合不变。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve ./pkg/pcbrouting -run 'TestLaneDetail|TestLanePlan|TestRouteLanePlan|TestAutoRouteLanePlan|TestEscape|TestSegmentClear|TestFlow|TestLaneMaxFlow|TestLaneAssign|TestCheck|TestSolve|TestMetrics|TestDirect|TestCompress|TestBevel|TestOptimize'`
    通过；`go vet`、`gofmt`、`git diff --check` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00763–0.00772 s/op、2.80–2.85 MB/op、2.92–2.99k allocs/op**；
    较 §11.68 约 0.00765–0.00781 s/op、2.85–2.88 MB/op、3.09–3.15k allocs/op，分配对象数下降约 5%，
    分配字节下降约 2%，耗时同档/略降。

### 11.70 route/candidate 直出、escape 合并缓冲与 memo/route cache 池化（2026-12-21）

- **单层 route candidate 在 mode 成功时直接写入 allCandidates**：
  - `len(layers) == 1` 时不再把每次 SolveCost 成功路径收集到 `legPaths`/`legOptions` 中间切片，而是在 mode 成功块内用
    `samePointSlice` 对已有 `allCandidates[i].Routes[0].Points` 去重后直接构造 candidate 追加；达到 `maxCandidates` 时
    仅设置 `stopLeg` 并走统一缓存释放，不再需要 post-combo 单层分支和 candidate hash 去重；多层路径保持原 pathCombos 流程。
- **solveWithCost tail 路径使用栈缓冲**：
  - `pcbrouting.Direct45` 拆出 `direct45Into(dst, from, to)`；`solveWithCost` 的 tail 检查使用 `[4]Point` 栈缓冲，只有
    最终 `reconstruct` 才把 tail 点复制进结果 path，去掉每次接近目标状态的临时 Direct45 堆分配；公开 `Direct45` 仍按原
    直/折路径容量返回独立切片。
- **escape ports 合并 per-pad 预分配**：
  - `escapePortsForDemandWithOutline` 对 From/To 各自按 `len(padLayers)*limit` 一次预分配 ports、按 2 倍长度预分配
    `runs` 点缓冲；`appendEscapePorts` 把各 layer 端口直接追加到目标切片并共用 runs backing，端口 `Run` 仍使用
    3-index 子切片保持 cap=len 的独立性；`escapePortsWith` 公开 wrapper 仍返回独立结果。
  - 保留每层 `limit` 计数（`startPorts` 基准）、空/非法 pitch/limit 不预分配及缓存原始只读语义。
- **laneDetailGeometryMemo 与 routeCache 池化复用**：
  - `laneBoundedMap` 增加 `reset()`（clear entries/order 并保留 bucket/order capacity）；`laneDetailGeometryMemo` 增加
    reset/acquire/release 与 64 容量 GC-stable channel pool，重置 clear runtime chunk、sharedBases、七张 map、全部计数。
  - `laneDetailOrderRounds`、`laneDetailOrderDetailedWithBudget` 与 `laneDetailRouteCandidatesWithAvoidUncached` 仅在自建
    memo 时 defer release；外部传入 memo 不回收。`laneDetailRouteCache` 同样增加 mutex 保护的 reset 与 64 容量 pool，
    `laneDetailOrderRounds` 仅回收自建 cache；返回 candidate/failure/metas 均在释放前完成拷贝或归属隔离。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve ./pkg/pcbrouting -run 'TestLaneDetail|TestLanePlan|TestRouteLanePlan|TestAutoRouteLanePlan|TestEscape|TestSegmentClear|TestFlow|TestLaneMaxFlow|TestLaneAssign|TestCheck|TestSolve|TestMetrics|TestDirect|TestCompress|TestBevel|TestOptimize'`
    通过；`go vet`、`gofmt`、`git diff --check` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00754–0.00768 s/op、2.62–2.66 MB/op、2.08–2.11k allocs/op**；
    较 §11.69 约 0.00763–0.00772 s/op、2.80–2.85 MB/op、2.92–2.99k allocs/op，分配对象数下降约 29%，
    分配字节下降约 6%，耗时小幅下降。

### 11.71 clear runtime chunk/query buffer 跨 memo 复用（2026-12-21）

- **memo 释放时保留 runtime chunk 供下一次复用**：
  - `laneDetailGeometryMemo` 增加 `clearRuntimeFree` 链；`reset()` 不再丢弃 `clearRuntimeChunk`，而是遍历每个 chunk 调用
    `releaseForReuse()` 后把 chunk 链入 free list；`segmentClear` 需要新 runtime 时优先从 free list 取回 chunk 并重新
    激活，只有不足时才新分配 chunk。
  - `segmentClearRuntime` 初始化改由 `begin(base, reservation)` 完成，不再 `*rt = segmentClearRuntime{}` 覆盖整个 query
    状态：`releaseForReuse` 仅清空 base/reservation/grid 引用并重置 stamp/queries/candidates，保留 query 的 `seen` 容量与
    4 个 bucket slice 容量；`begin` 重新绑定 grid 并保留这些容量。
- **grid query seen/bucket 容量复用**：
  - `segmentClearGridQuery.reset()` 清空 grid/stamp/counters、把 `seen` 与各 bucket 设为 len=0（保留 backing）；
    `query` 中 `seen` 仅在 `len(seen) != len(grid.boxes)` 时重设：容量足够则复切并 `clear`，否则才新分配，避免每个
    runtime 重建 `[]uint32`。
  - 查询首行仍将各 bucket 截为 len=0；append 复用旧 bucket backing，降低每轮 grid query 的 slice 增长分配与字节。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve ./pkg/pcbrouting -run 'TestLaneDetail|TestLanePlan|TestRouteLanePlan|TestAutoRouteLanePlan|TestEscape|TestSegmentClear|TestFlow|TestLaneMaxFlow|TestLaneAssign|TestCheck|TestSolve|TestMetrics|TestDirect|TestCompress|TestBevel|TestOptimize'`
    通过；`go vet`、`gofmt`、`git diff --check` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00764–0.00778 s/op、2.59–2.61 MB/op、2.03–2.05k allocs/op**；
    较 §11.70 约 0.00754–0.00768 s/op、2.62–2.66 MB/op、2.08–2.11k allocs/op，分配对象数/字节均继续小幅下降，
    耗时处于同档波动范围。

### 11.72 routeChecker 复用 base/reservation 与 clearSelected 提取（2026-12-21）

- **routeChecker 的静态 base/selected reservation 在 checker 生命周期内缓存**：
  - `routeChecker` 创建时建立局部 `laneDetailSharedBases`；每条 route 检查使用
    `sharedBases.getOrBuild(board,d,route.Layer)` 复用静态 `segmentClearBase`，并按
    `laneReservationLayerHash(clearSelected,d.Net,route.Layer)` 复用 selected reservation，再通过
    `base.clearFast(reservation)` 提供给独立 `pcbrouting.Check`。
  - 缓存只保存由 board/demand/layer/selected 唯一决定的不可变几何快照，不信任候选状态；同一 Check/solver
    的多个 candidate 检查可复用 compiled board pads/base/reservation，且仍保留独立校验语义。
- **clearSelected 提前到 route 循环外**：
  - `appendSelected(selected,candidate)` 后再 `withoutDemand(withSelf,d.ID)` 等价于 `withoutDemand(selected,d.ID)`；
    将结果在 `for i, route := range candidate.Routes` 外计算一次，避免每次 route 复制 selected 和过滤。
- **验证与性能（仅离线，不改变默认语义）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`（带 `KICAD_CLI`）通过；
    `go test -race ./pkg/pcbsolve ./pkg/pcbrouting -run 'TestLaneDetail|TestLanePlan|TestRouteLanePlan|TestAutoRouteLanePlan|TestEscape|TestSegmentClear|TestFlow|TestLaneMaxFlow|TestLaneAssign|TestCheck|TestSolve|TestMetrics|TestDirect|TestCompress|TestBevel|TestOptimize'`
    通过；`go vet`、`gofmt`、`git diff --check` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**0.00759–0.00778 s/op、2.55–2.60 MB/op、1.98–2.01k allocs/op**；
    较 §11.71 约 0.00764–0.00778 s/op、2.59–2.61 MB/op、2.03–2.05k allocs/op，分配对象数/字节小幅下降，
    耗时同档。

### 11.73 flow 静态模板/几何清除/lane 候选分配池化与懒缓存（2026-12-21）

- **flow 静态模板压缩与 grid 对称检查**：
  - lane `flowStaticTemplate` 用 `edgeRev` 符号位编码 forward unit capacity，不再分配 `origCaps []int8`；
    generic 模板仍保留 `origCaps` 与显式 `viaBaseBs`。`flowViaPair` 去掉 `baseB`，由 via 边 target node `2*baseB` 恢复。
  - `laneBaseGrid` 构建对对称 clearance 只计算每个无向邻边一次，结果写入按 node 的 `neighborClear` bitmask，
    主建边循环仍按原 cell/dir 顺序遍历，保持 grid 边顺序、flow 与 tie-break 确定性。
- **有界 slice/object 池化与 sharedBases 生命周期**：
  - 新增 `laneSlicePool[T]`（bounded GC-stable channel，`get` 扫描排队 buffer 找足够容量并归还其余，
    cap 上限拒绝超大 buffer，pointer 元素支持 put 时 clear）。池化 flow template offsets/edgeTo/edgeRev/viaPairs、
    grid passable/centerUsed/neighborClear、segmentClear base pads/track/via/region、reservation metas/segments/vias、
    grid boxes/storage 与 grid/base/reservation/index 对象。
  - owned `RouteLanePlan` / `AutoRouteLanePlan` 结束时调用 `sharedBases.release()` 清空 cache map 并归还
    buffer；外部传入或跨 trial 共享的 sharedBases 不释放。`segmentClearGrid` 保存完整 `storage` 供回收。
  - `segmentClearRuntime` 增加绑定 `clearFn`，clear runtime arena 槽复用同一个 method value；memo clear miss
    不再每次分配闭包。
- **lane/check 热点**：
  - route result cache 在未显式提供时延迟到第二次 attempt（`trials > 1`）才创建；成功首 attempt 路径实测
    route cache 命中率为 0，跳过 map 创建与每次 put 的深克隆；重试路径仍启用缓存并保持深克隆隔离。
  - 单层 route candidate 结果切片延迟到首次接受时按 cap 1 创建，减少失败路径与过度预分配。
  - `laneGuidePointCost`/`laneAvoidCost` 先做 squared 阈值比较，只在阈值附近才调用 `math.Sqrt`；
    `scanCellBest` 使用局部 offsets/items/points 子切片；`laneHasher.addUint64` 展开 8 字节 FNV-1a 循环，
    输出与未展开实现一致。
  - `checkExistingPadCopper` 用直接结构/slice 相等辅助替代热点 `reflect.DeepEqual`；`RouteLanePlan` 的
    最终 Check 通过内部 `checkWithSharedBases` 传入 plan 自有 `sharedBases`，公共 `Check` 仍使用新实例，
    且候选/端点/via/平面接触/指标校验仍独立重算。
- **测试与性能（仅离线）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`
    （带 `KICAD_CLI`）通过；定向 `-race`、`go vet`、`gofmt -l`、`git diff --check` 通过；新增
    `TestLaneSlicePoolScansForCapacityAndClearsPointers`、`TestLaneDetailSharedBasesReleaseResetsCaches`。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**7.16–7.29 ms/op、0.468–0.487 MB/op、
    1.13–1.14k allocs/op**；1000×：**7.35 ms/op、0.477 MB/op、1.15k allocs/op**。
    较 §11.72（7.59–7.78 ms/op、2.55–2.60 MB/op、1.98–2.01k allocs/op）耗时约降 5–6%、分配字节约降 81%、
    分配对象数约降 43%。

### 11.74 forward-first flow 邻接、反向边跳过与 grid path 校验复用（2026-12-21）

- **flow template/BFS/DFS**：
  - `flowStaticTemplate` 增加 `fwdEnd []int32`，每个 node 的 CSR 邻接拆成 forward 区间
    `[offsets[v], fwdEnd[v])` 与 residual reverse 区间 `[fwdEnd[v], offsets[v+1])`；generic/lane builder
    均按 pair 顺序分别填充两类区间，保持各自内部顺序与确定性，lane template 池化 `fwdEnd`。
  - `flowGraph` 用 generation-stamped `revCount/revGen/revStamp` 跟踪当前为正的静态 reverse edge 源节点数；
    DFS 在 forward 增广使 reverse cap 0->正时 +1、reverse 被消耗到 0 时 -1；BFS/DFS 对 revCount=0 的
    node 跳过整个 reverse 区间，避免每轮扫描大量初始 cap0 反向边。新增
    `TestFlowGraphUsesActivatedReverseEdgesInLaterBFS` 覆盖需要 reverse residual 的增广路径。
  - DFS 先判 level 再读取 cap，减少 level 不匹配边的 cap load；template 构建改为直接循环，去掉
    `forEachPair` 闭包间接调用；`TestLaneFlowStaticTemplateMatchesGroupBuilder` 增加 `fwdEnd` 对账。
- **solveWithCost / Check**：
  - 新状态直接 `heapPush` 跳过 `heapPosOf`；`heapPop` 缓存 childNode，`heapPush`/`heapUpdate` 缓存 parentNode；
    dense 状态仅在 seen 时读取旧 `dDist`。
  - `Check` 委托内部 `checkPath`；`solveWithCost` 在 extra!=nil 且 dense grid edge cache 可用时，通过
    `solveGridClear` 让 Check 的网格路径段直接复用当前 solve 已由 `baseClear` 验证的
    `geSeen/geVal/geStamp`，非网格/tail/未缓存段回退 exact `baseClear`。公共 `Check` 仍走
    `checkPath(..., nil)`，路径/绕行/端点/转角/clearance 校验不省略；extra==nil 保留 `clear` edgeCache
    供 Bevel/Optimize 复用。新增 `TestCheckPathGridClearFastPathAndFallback`。
- **geometry/lane 小分配与缓存布局**：
  - `segmentClearBase` 预计算矩形 outline 四边界（`outlineMinX/MaxX/MinY/MaxY`），linear pad 扫描使用连续
    `padBounds` slice；reservation/base index boxes 直接按长度写入；`escapePortsForDemandWithOutline`
    合并 From/To 的 ports/runs backing；`withoutDemand` 无匹配时返回原 slice，`appendSelected` 单次分配。
  - `expandLanePlan` 把全部 net 的 Starts/Goals 合并到 plan 级 backing slice；`laneOrders`、
    `laneDetailRipUpOrders` 使用单一 backing；`laneDetailOrderRounds` 不再复制 initial order，`branchLog`
    预分配 8；grid builder 用栈上 `segmentClearRuntime` 数组直接调用 `clear`，避免 closure 分配与间接调用；
    `scanCellBest` 空 cell 快速返回、命中 0 提前返回，`nearestSq` 命中 0 提前返回。
  - 负收益实验已回退：guide index `cellSize=pitch/2`、`nearestSq` cell-boundary early exit。
- **测试与性能（仅离线）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`
    （带 `KICAD_CLI`）通过；定向 `-race`、`go vet`、`gofmt -l`、`git diff --check` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**6.69–6.73 ms/op、0.449–0.463 MB/op、
    987–991 allocs/op**；1000×：**6.79 ms/op、0.451 MB/op、992 allocs/op**。
    较 §11.73（7.16–7.29 ms/op、0.468–0.487 MB/op、1.13–1.14k allocs/op）耗时约降 6–7%、分配字节约降 4%、
    分配对象数约降 13%。

### 11.75 单候选直出、union 跳过路径提取、escape 池化与 guide 块 BVH（2026-12-21）

- **分配优化**：
  - `laneDetailRouteSingleWithAvoid` + `laneDetailRouteCandidatesWithAvoidUncached(..., singleOut)`：
    routeCache 为 nil 且 maxCandidates==1 时直接把接受候选写回调用方值，不再分配 `allCandidates` slice；
    单层/多层成功路径在提前返回前释放 guide/avoid/diversify cost cache。多候选与 routeCache 路径不变。
    per-depth `candidateScratch` 实验因成功路径每深度通常只调用一次、净分配无收益已回退。
  - `laneMaxFlowWithBaseContextNoPaths` 供 `laneAssignPhaseContext` 的 union 容量探测使用，跳过
    `Paths/Paired/PathCenters` 提取；并移除 `maxFlowContext` 之后重复的 `graph.bfs`（最后一次失败 BFS
    已保留 residual reachable levels 供 cut 计算）。公共 `LaneMaxFlow` 仍提取路径。
  - `escapePortsForDemandWithOutline` 在 shared cache 路径使用 `escapePortPool/escapeRunPool`，
    `DemandEscapes` 保存非导出 port/run backing，`sharedBases.release()` 回收；公开/克隆 escape 不带
    backing；新增 `TestLaneDetailSharedBasesReleaseRecyclesEscapes`。
- **CPU/Check/geometry**：
  - `solveWithCost` extra!=nil 且 gridClear 可用时，Check fallback 使用 per-solve `clear` edgeCache，
    start/end 点与 tail 段复用 endpoint/tail 检查已填充结果，网格段仍由 `solveGridClear` 直接判定；
    gridClear 不可用时仍回退 `baseClear`。
  - `laneGuidePointIndex` 从 2D 网格桶改为连续点块 BVH：每 8 点一块 bbox，池化复用 `blocks`；查询先找
    最近 bbox 块扫描，再按 bbox 下界剪枝其他块；保留 `newLaneGuidePointIndex(points, cellSize)` 签名与
    exact nearestSq。负收益实验：blockSize 4/16、bbox 距离栈缓存数组已回退；最终 blockSize=8。
  - `segmentClearRuntime.clearPoint`/`clearPointLinear` 用于 grid builder passable 点查询：rect outline
    直接按点边界判定，pad/track/via/region 先做 bbox 检查，仅首次 bbox 命中时才构造 zero-length segment；
    非 linear/polygon/indexed/reservation 情形回退 `clear(p,p)`。快速路径从 `clear` 主体移出，避免给
    所有线段 clear 增加条件开销；新增 `TestClearPointLinearMatchesGenericPointClear`。
- **测试与性能（仅离线）**：
  - `go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout ./training/corpus -count=1`
    （带 `KICAD_CLI`）通过；定向 `-race`、`go vet`、`gofmt -l`、`git diff --check` 通过。
  - `BenchmarkRouteLanePlanFourLayerCrossTen` 100×/count=3：**6.42–6.60 ms/op、0.384–0.392 MB/op、
    845–862 allocs/op**；1000×：**6.81 ms/op、0.393 MB/op、873 allocs/op**。
    较 §11.74（6.69–6.73 ms/op、0.449–0.463 MB/op、987–991 allocs/op）耗时约降 2–4%、分配字节约降 15%、
    分配对象数约降 13%。
