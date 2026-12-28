# pcbsolve

社区入口：[问题范围、可认领任务与离线验证](../../docs/pcb-solver-community-design.md)。

协调 `pcblayout` 与 `pcbrouting` 的 PCB 布局布线求解器，长期覆盖多层，当前支持 2–4 个
已声明铜层。
它先生成完整布局候选，再在每个固定投影上
共同求解所有声明网络；实际拒绝线段中的焊盘、已有铜和竞争路径驱动相关完整组让位。布局、共同路由和单次寻路受
同一总状态预算约束，预算耗尽报告 `incomplete`，不声称全局无解。

当前支持固定装配面、原面平移/90°倍数旋转、TOP/BOTTOM、直线/45°路径，以及一个网络最多
两个实测尺寸的通孔。层计划覆盖同层直达、同面双过孔回绕和跨面/混合层单过孔（入口段在起点 pad
所在层、出口段在终点 pad 所在层）；多层板在直达成功时仍保留一条有界换层/过孔替代
（`factoryCap/16`，直达排第一），让联合搜索能换路而不只是换顺序；2 层板维持“直达成功则延迟
via 方案”的历史行为。叠层可以显式声明 2–4 个铜层，联合求解可在声明的 signal 层上直接布线，并可用
**贯穿孔**在同面回绕或跨层；plane 层不是布线空间，平面铜只作为同网连接目标（异网铜由制造生成
反焊盘），异网间距仍由 KiCad DRC 判定。通过硬约束的结果依次比较移动
组数、总位移、旋转次数、新增过孔、实际线长和转折数，最多返回三个候选。净距检查按“需求×层”预计算
焊盘、过孔和区域的包围盒，先做保守剔除再算精确距离；跳过只发生在距离必然大于 margin 时，判定
结果不变。规则区域支持 `no-wires`（禁走线与过孔）和 `no-vias`（只禁过孔，走线仍合法）；两条走线
之间使用 `Rules.TrackTrack`，不与 pad/via 的 `Clearance` 混用。多层布局反馈、平面/回流、盲埋孔、
差分、等长、自动铺铜和翻面不在当前能力内。

多层扩展继续使用本包协调层叠、允许换层、共同通道与布局反馈；模型、独立检查和搜索按
[A4 多层任务](../../docs/pcb-solver-community-design-detail.md#a4多层布局布线协调)分步推进。
当前已支持 2–4 层叠层的显式声明、内层 signal 直达与贯穿孔跨层；plane 层不是布线空间，平面铜
作为同网连接目标、不参与异网实体阻挡，异网间距由 KiCad DRC 判定。多层布局反馈、跨岛 stitching、
平面/回流语义与盲埋孔仍未实现，文档中的长期职责不表示它们已经可用。

实验性、尚未接入默认求解器的几何原语：`EscapePorts` / `EscapePortsForDemand` 按焊盘长轴、
旋转、邻距和 `padLayersIn` 生成合法逃逸端口（通孔焊盘每层都可起布，SMD 焊盘只在本层）；
`FanoutLanes` / `FanoutCapacity` 沿指定 cut 用同一套精确净距模型统计可用 lane，用于区分
“扇出容量不足”和“调度失败”；`LaneMaxFlow` 在 union lane 图上做 cell-disjoint 最大流/最小割，
返回 binding cut 和每条流的路径/配对状态，用于判定容量不足还是多商品配对失败；`LaneAssign`
按相位搜索 + 单网 max-flow + 已用 cell 封锁，给出显式的配对互斥 lane 路径，并可预留拐角两侧
cell 与走线邻域的 via 站点；`LaneMaxFlow.Seed` 控制起终点顺序（0 为排序确定性，非 0 可按种子
重放），`LaneMaxFlow.CutCells` 保留带层的 binding cut，`LaneFlowNet.NoVias` 让固定层网络在顺序分配时
禁止换层；每个单位方格新增共享容量 1 的中心节点，使两条交叉对角边不能同时使用；`LaneMaxFlow.PathCenters`
返回每条路径消耗的中心资源，`LaneFlowRequest.BlockedCenters` 在顺序分配中封锁已用中心（`LaneAssign` 自动传递）。
对角边还受精确走线间距约束：只有 `pitch/sqrt(2) >= width + trackSpacing(Rules)`（相邻对角/正交 lane 的最小中心距足够）时才生成对角边；
否则省略对角边，仅保留 cell 互斥的正交边（最小中心距为 `pitch`），由 `LaneFlowResult.DiagonalEdgesDisabled` 标记，
容量诊断在 limitations 说明；`pitch` 本身小于要求间距时也会记录保守性提示。
`LaneMaxFlow` 在每个相位缓存 via 可放置点和几何 passable/edge 基础图，`LaneAssign` 在
同一相位的 full 与逐网 max-flow 间复用该基础图（只改变 Blocked/BlockedVia/BlockedCenters/Nets）。
端口优先使用最近 lane cell（半格边界保留并列候选）；当最近格被障碍或已选路线占用且端口带
`EscapePort.Run` 走廊时，回退到距该走廊 ≤1 pitch 且几何可通行的候选 lane cell，不再做任意
±3 邻域搜索；仍不可用则在 `LaneFlowResult.PortIssues` 记录 `occupied`/`no-clear-lane-cell`
等原因，不同的 start/goal 不能坍缩到同一 cell 形成零长度连接。`LaneMaxFlowContext` /
`LaneAssignContext` 与内部相位/order/net/grid/max-flow 循环检查取消，超时返回 best partial
并标记 `LaneAssignment.Interrupted`、`LanePlanResult.Incomplete` 或
`LaneCapacityDiagnosis.Incomplete`。`LaneEmit` 把 cell 路径发射为
45°/via，逐网过精确 checker，失败时用 `pcbrouting` 重布该层段；`LaneDetailEmit` 以 lane 路径
为软引导，在细网格上精确重布并做有界 rip-up/reorder，`ExactFallback` 可对失败网用
`routeCandidates` 精确补齐；`LaneDetailEmit` 的独立顺序轨迹并行执行，但按原顺序选择最早完整
成功或最高部分结果，因此输出与顺序实现一致。`LanePlanConfig` + `BuildLaneFlowNets` +
`RouteLanePlan` 把显式 per-demand 层分配、单层自动 `NoVias`、预留和可选 `ExactFallback` 作为
通用 opt-in 入口，并在全部 demand 发射后调用独立 `Check`。`LaneDetailEmit` 默认先把 90° cell
guide 转成 45° chamfer guide（`LaneDetailOptions.GuideChamfer`，默认 pitch/2，负值禁用），并保留原始
guide 作为回退；失败轨迹的顺序/拆线搜索会生成“失败网+全部 blocker”“blocker 先于失败网”和逐 blocker
单拆分支（有序去重、`Rounds` 有界）。对 blocker 还尝试多候选替代路线：`laneDetailRouteCandidatesWithAvoid` 按模式尝试主 guide、零/
低权重自身 guide、四分之一/两倍避让权重、更细 45° 切角（最多 3 个去重候选，受 bounded solve
次数约束，`no-path-within-bounds` 立即停止）；每找到一条候选后，会把其重采样 polyline 加入
`diversify` 多样性软避让组（`laneDetailDiversityWeight=8`）以寻找下一条不同拓扑路线。另在
`SolveCost` 中叠加失败 lane corridor 与
**已选精确路线重采样 polyline** 的软避让代价（`laneAvoidCost`/`combinedAvoidCost`，不放松精确
checker）。`laneDetailOrderDetailedWithAvoid` 对 blocker 候选递归尝试（最多 3 个候选）；替代
尝试中失败网/后续 demand 也启用有界候选分支（最多 2 个），并用确定性 `laneDetailBranchScore`
（已布通数×1000 − blocker 数×10 − 失败原因惩罚）选最佳部分分支；每个尝试写入
`LaneDetailFailure.Branches`（`demandId`/`candidate`/`layer`/`routed`/`failedDemandId`/
`failureReason`/`score`/`selected`，及 `pruned`/`pruneReason`）；失败网/blocker 两种先后顺序都会尝试。
多候选分支按 `laneDetailCandidatePriority`（相对 lane guide 的超额绕行、via 数、避让点邻近度；不耗
solve states）做确定性最佳优先排序，平局保持原 candidate 索引；候选 meta 在每个多候选节点预计算
`hash`/`priority`，递归以不可变 linked choice path 保存选择而不是每分支克隆 selected map（choice 节点按 8 节点 chunk 链式 arena 分配；路径恢复 `laneDetailChoiceRoutes` 用栈上 `[16]` entries 手写插入排序，仅在更长链时分配临时 entries）；重复
`(pos, selectedHash)` 状态剪枝（`duplicate-state`），预算跳过/重复分支标 `Pruned=true`。每条
order/rip-up 轨迹内另有纯几何 memo（`laneDetailGeometryMemo`）：按预计算 demand/path tag、
selectedHash、layer 缓存 guide variants、segmentClear、已选路线重采样避让组、via 合法 site
与 blocker 详情，不改变 solve/state 预算语义。segmentClear 将静态障碍快照（pads/track 段/vias/
regions 及其 bbox）按 `(demandTag, layer)` 缓存，只把随 selected 变化的已选线段/过孔阈值放在
`(demandTag, layer, layerRelevantSelectedHash)` reservation 中；静态障碍 >=24 项、selected reservation >=8 项时分别构建不可变网格空间索引（`segmentClearGrid`），
查询状态放在每个 `segmentClearRuntime` 闭包内（`baseQuery`/`resQuery`；lane detail memo 内按 8 槽 chunk arena 分配 runtime，memo reset 时 chunk 进入 free list 复用，query reset 保留 seen/buckets 容量并按需 clear 复切），查询用线段 bbox + 每项
bbox 预过滤，未装箱 region 等进入 always 列表；保留 observe 时按原 candidate→route→via 顺序扫描。
静态 `segmentClearBase` 另由 `laneDetailSharedBases`（默认 FIFO 64 条，key 为
board.SemanticHash+demand 几何+layer）跨同一 `LaneDetailEmit` 的并行 order 轨迹及
`AutoRouteLanePlan` 的全部 trial 共享的同一 `laneDetailSharedBases` 还持有编译式
`compiledBoardGeometry`/`compiledOutline`（矩形/bbox outline O(1) 判定、一般多边形边 bbox 预过滤；compiledBoardPad 存
component/number 原串，observed hit 才拼接 `component.number`，供 clearance 与 escape 使用）、Auto 跨 trial 的 escape ports 缓存（默认 FIFO 64，内部 raw 返回只读快照供 expand/assign 复用，对外 wrapper 返回深克隆）与
`laneBaseGrid` 缓存（默认 FIFO 64，key 含 board/pitch/有效 width/shift/orthogonal/AvoidVias）；
selected reservation（含其网格索引）按 (board+demand 几何+layer+layerRelevantSelectedHash) 共享（默认 FIFO
256 条，不可变对象 + 闭包独立 query state）；guide variants 亦按 (demandTag/layer/range/chamfer/alternate) 跨轨迹共享（FIFO 256）；route cache 默认 FIFO 上限 512 条，几何 memo 各表默认上限 256 条（internal
`laneBoundedMap`，淘汰只影响性能不影响结果；热表构造用小 hint 预分配 entries 与上限 4 的 order，clears/reservations 用 16、其余 8 以平衡增长分配和保留字节；geometry memo 与 per-trajectory routeCache 使用 64 容量 GC-stable channel pool，release 时清空 map/order/chunk/counters 后复用）。route cache 命中同时返回预计算 candidate meta
（`index`/`layer`/`hash`/`priority`），递归不再重算 hash/priority。`pcbrouting.SolveCost` 在单次
solve 内按 grid `(x,y)` 缓存 `extra(p)`，并按规范化的无向段 key 缓存 `clear` 布尔结果（覆盖端点
检查、不同 heading 重复边、尾部与最终 Check/Bevel/Optimize），clear 缓存为 pooled
`solveClearCache` 开放寻址表（canonical 无向 `[4]float64` key、-0 归一、generation stamp、load 0.6
扩容）；grid state <=40 万时使用有界 GC-stable channel pool 复用 dense workspace，通过 generation
stamp 判定 state/extra 访问而不每次清零 `dist/seen/parent` 与 extra 表，否则用预分配 map；solveWithCost 将 workspace 的 seen/dist/parent、extra 与 gridEdge 切片绑定为循环内局部变量；dense 堆用
24 字节 `denseNode`（cost/estimate float64 + sequence/id int32，弹出时由 `stateFromIndex` 还原 state）
和带 `heapPos/heapSeen` 代际索引的 decrease-key 二叉堆（同 state 只保留一份，不再依赖 stale duplicate
跳过），保持 `(estimate asc, cost desc, sequence asc)` 确定性平局；邻居 `withinDetourBox` 用预计算端点
包围盒与 `(MaxDetour+epsilon)²` 平方裁剪，尾部接入用 `(Step*2)²` 半径，`dirCosts` 预计算 8 向步长，
启发式与 `distance` 直接用 sqrt，`Check` 的 `within` 保持原 `math.Hypot` 独立语义；dense/阈值内网格另按 x/y 轴预计算 detour 平方偏差表供邻居裁剪，non-dense 回退 `withinDetourBox`。
clearance 热路径使用 `pointSegmentDistanceBelow`/`segmentDistanceBelow`/`segmentRectDistanceBelow`
平方判定和直接 sqrt；clear 每查询预计算一次 `segmentClearSegment` bbox 并传给 hit/grid query，query 用
手工 min/max、粗 bbox 与 grid 全局范围不相交直接返回（grid 预计算 invCellSize 避免除法）、`int32` cellOffsets/cellItems 与按需延迟分配的 `uint32` generation
seen（单格/越界查询不分配；runtime 内嵌 base/res query 状态减少独立分配）；grid item 把 kind/index 编码进 box payload，clear 直接解码不再经 items 表；pad 按编译旋转外接矩形与
clearance/hole 半径生成紧致 AABB，无孔非圆 pad 跳过 `centerSq`，轴对齐椭圆/矩形 pad 用世界坐标 fast path；
compiledOutline 复用 segment bbox 做矩形/边 bbox 快速拒绝，矩形边界检查合并为单次 4 比较；linear clearance fallback 内联 pad/track/via AABB 拒绝后再调用 `hitIndexed`。
pad/via/reserved via 的预过滤/铜/孔阈值在 base 构建时预计算为平方，
`pointSegmentDistanceSquared` 对轴对齐和 45° 段走无除法快路径，其余段保留通用投影；pad 在 base 构建时
编译为 `compiledPadGeometry`（shape/cos/sin/尺寸/圆角内框），
segment/点 clearance 走 `segmentBelow`/`pointBelow` 与专用点到 rect/oval/circle 距离
（`padPointDistance` 直接用 `pointDistance`）；`laneBaseGrid` 的 via 检查用一次性编译的
`viaClearChecker`（outline/compiled pad/过滤后 track 段与 via 平方阈值/bbox/region 判定，pad 障碍也预计算扩展 AABB
跳过远处 pad，aligned pointBelow 内联 local 变换）；
`segmentsIntersect` 用内联 min/max；`laneBaseGrid` 从缓冲池复用 `edges` 容量（模板生成后释放）并直接调用
`buildLaneFlowStaticTemplate` 一次生成静态 CSR `flowStaticTemplate`（不再构造 passable/center/edge 临时
pairs/meta 切片），`flowStaticEdge` 压缩为 int32 to/rev（24→12→8 字节，残量方向复用 `origCaps`），
template `offsets` 改 `int32`（不再保存 pairForward，viaPairs 直接记录 forward edge 索引）、`laneBaseEdge` 改 `int32 from/to`（via 标志打包进 from 符号位，12B→8B），via mask 以紧凑 viaPairs
记录按需线性匹配不再常驻 CSR 索引（避免 blockedVia 常用时重复存储）；BFS/DFS level 与 generation 合并到
单个 `[]uint64`，blocked 实体入射静态边由 maskStatic 置 cap=-1（BFS/DFS 不再逐节点检查 blocked），BFS 缓存 slices/长度与每节点 CSR 边界，DFS 缓存 levels/caps/iter/edge 切片与 staticEnd 局部量，flow result path/center 复用 flowPortScratch 缓冲后按最终长度精确复制，flow caps/origCaps 压为 int8、模板 viaPairs 预分配；同 template reset 只按
`capsTouched`/`capsTouchGen` generation 恢复被 `maskStatic` 或 DFS 修改过的静态 cap，首次或切换 template
才全量复制静态 origCaps；`viaPairs` 用于 blockedVia/avoidVias mask 将 via pair cap 置 -1，blocked 实体直接沿
`offsets/edgeRev` 遍历 in/out 节点邻接边将 pair 正反向 cap 置 -1（不再维护 entity→pair 反向索引），再仅为 source/net/port 添加少量动态 pairs 并 finalize 小动态 CSR；BFS
发现 sink 即早停（只保留到 sink level 的最短路径层图），BFS/DFS 按静态 CSR + 动态 CSR 连续遍历并保持
原边顺序；端口映射用有界 GC-stable `flowPortScratch` 池复用 positions/available/seen 缓冲，`nearestTiedCells`
返回固定 `[2]int,count`，`filterPort` 用线性 scratch 去重不再建 map；reservation 共享 metadata 表，段/过孔不存冗余 bbox（按需由端点/threshold/expand 计算），pad 障碍引用 board 级 compiledBoardPad（共享 net/ref/component/compiled geom），
segment/via 仅存 `int32 metaIndex`；flowGraph、dense workspace、clear cache、点成本开放寻址表均使用有界 GC-stable channel pool
（避免 sync.Pool 被 GC 清空后反复重建），indexed decrease-key solveWithCost heap 复用 workspace.heap，
grid 内 edge 用 workspace 的 dense `gridEdgeVal/gridEdgeSeen`（cell*8+dir 规范化无向槽）缓存，
通用 open-addressing `solveClearCache` 保留给 endpoint/off-grid/tail/Check/Bevel/Optimize；
`segmentClearGrid` 使用 CSR `cellOffsets/cellItems` 替代 `[][]int`，二者共用单 `[]int32` backing store，计数/ cursor 在 <=512 格时走栈数组；compiledOutline rect 判定内联并在 base 预计算 outlineLimit；`segmentClearBase` 按计数预分配
pads/trackSegs/vias/regions，reservation 及其索引预先按计数分配容量，索引总数低于阈值时在分配前直接返回 nil；`segmentDistanceBelow` 加 AABB
下界，rect 段路径角点按 segment bbox 过滤。lane detail 每个 leg 用 `laneDetailPointCostMemo`/
`laneDetailGuideCostCache`/`laneDetailAvoidCostCache` 缓存 weight=1 的 guide/avoid 几何成本（guide/avoid cache 池化、memo 值切片、guide index 按 cache 复用并池化释放；空 avoid/diversify 按需创建；guide weight=0 直接返回共享零成本闭包跳过最近点计算；avoid/guide 层列表用栈 scratch/精确预分配）；demand/attempt key
（`laneDemandPathKey`/`laneAvoidListKey`/keyState prefix/无 keyState 动态 route key）全部改用 `laneHasher` 二进制流式 hash（shared base/reservation key 用 laneHash）；escape 去重用位掩码替代 map，方向序固定 `[8]int` 零分配、pad 旋转三角复用，chamfer 预分配容量，escape ports 按 per-pad From/To 合并预分配 ports/runs 并由 appendEscapePorts 直接写入，`expandLanePlan` 私有 sharedBases 让 escape/assign/detail 复用静态 base 与 base grid；guide/avoid
与 blocker 详情/rip-up/avoid cost 内层先比较平方距离再统一 sqrt 一次；单次使用 guide 直接成本跳过点成本 memo，>=9 个 guide 点时建立 `laneGuidePointIndex` 连续点块 BVH（每 8 点一块 bbox，`blocks` 池化复用；查询先找最近 bbox 块扫描，再按 bbox 下界剪枝其他块），点成本 memo 使用 NaN 空槽哨兵开放寻址表（GC-stable 池化复用，
leg 后释放）替代 map；候选 hash 用零分配 FNV-1a 128 二进制流式 `laneHasher`（addUint64/addString 尾部均以 local lo/hi 处理字节，addUint64 将 8 字节 FNV-1a 步骤展开，addString 尾部以 local lo/hi 处理字节，避免逐字节调用与字段反复读写），去重按 128-bit hash +
精确字段复核（小 maxCandidates 用栈 hash/index 数组线性匹配，>16 回退 map；单层路径在 mode 成功时按已接收 candidate path 去重并直接写入 allCandidates，跳过 legPaths/pathCombos 中间切片；route cache key 用紧凑 laneHash 值 key 而非拼接 string）；visited-state key 改为值结构避免字符串拼接；route candidate 的 changes/viaOptions/layers/ranges/avoidSets/starts/ends/legOptions、mode 去重与 rip-up seen/front 使用有界栈 scratch，candidate Routes/Vias 精确预分配，cloneLaneCandidates 使用连续 backing store；无 translation-search groups 的 request 校验提前返回。`SolveCost` 模式用有效 extra-cost key 去重（空
avoid groups、零 guide weight、重复 primary 模式不重复 solve 且不耗 solve 预算），并在
`no-path-within-bounds`/`state-budget`/`grid-limit`、预算耗尽或 context 取消/超时后立即停止该 leg
后续模式。rip-up 轨迹的 best Failed/FailureDetails map 使用 clear 复用 bucket，best.Routes 复用容量，排序 id 用栈缓冲；单个 blocker 的 alternative-route 复用同一 avoid map，队列初始容量 4。
单 blocker rip-up 跳过与前两条重复的 per-blocker order 生成；递归受每轨迹全局 `MaxBranchStates`
（默认 128，`LanePlanConfig.maxBranchStates` 可配）、`MaxRouteSolves`（默认 128，`maxRouteSolves`）与
`MaxSolveStates`（默认 8,000,000，`maxSolveStates`）限制；SolveCost 的 `MaxStates` 被裁剪到剩余
state 预算并累计实际 `result.States`。耗尽时失败标 `BranchBudgetExhausted`/`SolveBudgetExhausted`/
`StateBudgetExhausted`（原因 `branch-budget`/`solve-budget`/`state-budget`）；`MaxBranchRecords`
（默认 32）限制每个失败保留的 `Branches` 数量，超出或预算耗尽置 `BranchesTruncated=true`；
`LaneEmitResult`/`LanePlanResult` 暴露 `BranchStates`/`BranchesTruncated`/`RouteSolves`/`SolveStates`/
`SolveBudgetExhausted`/`StateBudgetExhausted`。
同一 order/rip-up 轨迹内按 `(board, step, demand+path, selectedHash, avoids, guide mode/weights,
alternate/avoidSelected, maxCandidates)` 缓存 `laneDetailRouteCandidatesWithAvoid` 的成功/失败结果：
`LaneDetailEmit` 预计算 board/step 与各 demand path key，递归增量 XOR 维护 `selectedHash`、轨迹预计算
avoid key tag，per-trajectory 线程安全 map 返回深克隆候选/失败，不改变并行 order 的预算确定性。
未显式提供 route cache 时，首 attempt 不创建 cache，只有进入重试（第二个 attempt 起）才启用；
成功首 attempt 通常没有重复 route key，可省去 map 与 put 深克隆开销，重试仍复用缓存并保持深克隆隔离。
maxCandidates==1 且无 route cache 时通过 `laneDetailRouteSingleWithAvoid` 直接把接受候选写回调用方值，
不分配 `allCandidates` slice；多候选路径仍在首次接受候选时按容量 1 延迟创建结果切片。

lane flow 静态模板在 lane 路径用 `edgeRev` 符号位编码 forward unit-cap（不再分配 `origCaps`，
`viaPairs` 去掉可由 target node 恢复的 `baseB`）；generic 模板保留 `origCaps`/`viaBaseBs`。
`laneSlicePool[T]` 以有界 GC-stable channel 池复用 template/grid、segment-clear base/reservation
及 grid index 的 slice backing；`get` 在已排队 buffer 中扫描足够容量并归还其余，pointer 元素 slice
put 时清空引用。owned `RouteLanePlan`/`AutoRouteLanePlan` 结束时 `sharedBases.release()` 将上述
buffer 归还池并清空 map，外部传入的共享 cache 不释放。grid builder 对外部空间对称的每个无向邻边
只调用一次 clearance 并写入 `neighborClear` bitmask，随后仍按原 cell/dir 顺序建边以保持 flow 确定性。
guide/avoid cost 在 squared 阈值外直接返回，避免热点路径 `math.Sqrt`；`segmentClearRuntime` 每个 arena 槽缓存绑定的 `clearFn`。
`checkExistingPadCopper` 对热点 pad/track/via/region 比较改用直接结构/slice 相等辅助，不调用
`reflect.DeepEqual`；`RouteLanePlan` 的最终独立 `Check` 通过内部 `checkWithSharedBases` 复用 plan
的不可变 base/reservation 静态快照，同时仍独立重算候选、端点、via、平面接触与指标。
flow 静态模板把每个 node 的 CSR 邻接拆为 forward 区间与 residual reverse 区间（`fwdEnd`），
`flowGraph` 用 generation-stamped `revCount/revGen/revStamp` 记录当前为正的静态 reverse 边；
BFS/DFS 跳过 revCount=0 的 node 的 reverse 区间，DFS 先查 level 再读 cap，reverse 增广时维护计数。
grid builder 用栈上 `segmentClearRuntime` 数组直接调用 `clear`，避免 closure 分配和间接调用。
`solveWithCost` 新状态直接 `heapPush` 并跳过 `heapPosOf`，堆操作缓存 parent/child node，dense seen
时才读取旧距离；extra!=nil 的 cost-aware 路径校验通过 `checkPath`/`solveGridClear` 复用本次 solve
已确认的 dense grid edge 结果，start/end 与 tail 段回退使用已由 endpoint/tail 检查填充的 per-solve
`clear` edgeCache（gridClear 不可用时回退 `baseClear`），公共 `Check` 语义不变。
`segmentClearBase` 预计算矩形 outline 四边界，linear pad 扫描使用连续 `padBounds` slice；reservation/base
index boxes 直接按长度写入；escape ports/runs 与 `expandLanePlan` 的 Starts/Goals 合并 backing，
shared cache 的 escape port/run backing 在 `sharedBases.release()` 回收；
`laneOrders`/`laneDetailRipUpOrders` 使用单一 backing；`withoutDemand` 无匹配时返回原 slice、
`appendSelected` 单次分配；`branchLog` 预分配 8；`nearestSq` 零距离快速返回。
`laneMaxFlowWithBaseContextNoPaths` 为 union 容量探测跳过 Paths/Paired/PathCenters 提取，并去掉
max-flow 后重复的 BFS；grid builder passable 点查询走 `clearPoint`/`clearPointLinear`（rect outline
与 bbox 直接按点判定，仅命中 bbox 才构造 zero-length segment，其他情形回退 `clear(p,p)`）。
失败详情写明 `rip-up/alternative attempts`
次数。失败诊断通过 `LaneEmitResult.FailureDetails` /
`LanePlanResult.FailureDetails` 输出 `LaneDetailFailure`：`reason`（如
`exact-same-layer-conflict`、`no-path-within-bounds`、`state-budget`、`grid-limit`、
`via-sites-unavailable`、`via-clearance-conflict`、`empty-lane-path`）、层、详情与同层
`Blockers`（demand/net/layer/最小 centerline distance，最多 8 个）；`Failed` 保留含 blocker 的摘要。
`LaneDetailOptions.Restrictions`
把计划层集与 `NoVias` 传入精确 fallback，禁止 fallback 静默扩层；`AutoRouteLanePlan` 使用
缓存的 union+paired 容量探测结果（`cell-capacity` cut 层降权，`pairing-order` 单独归因），
目标列表先列 `FailureDetails` 指向的 blocker（`exact-same-layer-conflict` 或带 `blockers` 的失败，
blocker 优先动作），再列失败 demand，以便失败网单层锁死时先移动 blocker；在目标间轮转分配尝试预算（默认 8 次、
硬上限 32），支持单层 re-layer 和受限的两网 swap（双方允许对方层），只接受评分严格提升的候选；
`guidance` 附加 detail failure 的 blocker 摘要，`LanePlanAttempt.Failure` 细分
`detail-failed:<reason>`；仓库内 `blocker-detour-two`、`blocker-cascade-three`、
`blocker-layer-auto` 分别固化 blocker 替代路线、3 网递归候选选择与 Auto blocker 入层优先动作。
attempt 记录
`Kind`/`Peers`/`PeerLayer`/`Failure`/`RemainingBudget`，并在 `CutLayers` 记录观察到的
binding cut 层。`DiagnoseFixedLayout` 对固定摆放给出逐 demand 的 `routed/unrouted/partial`、
聚合冲突 `conflictSummary`、带建议的 `causes`、有界 lane 切面容量 `capacity`（含带层的
`Cut` cell 列表，以及 `unionMaxFlow` / `pairedFlow` / `maxFlow`；`maxFlow` 取配对顺序可行流，
union 上界与配对下界分开报告，避免终点可互换造成的乐观结论）、阻挡者、预算与限制；它拒绝
可移动 `layout.groups`，`fail/incomplete` 不是全局不可行证明。以上仍服务 lane 原型与诊断，
默认联合求解路径不变。

组可声明 `translationSearch: {"step":10,"maxDistance":80}`（mil），不必提前给出成功坐标。
动态搜索以原始 anchor 为中心，遵守固定轴和最大距离；机械冲突可继续驱动邻组让位，状态去重
防止往返。每次移动都重新共同求解全部 demand，既有外部铜接触不得默默断开。
自动让位要求所有离开移动组的网络具有完整 demand 连接图；未覆盖的外部连接直接报错。
旧 `offsets` 请求仍按声明范围运行，不由少量需求推断整板可布。

共同试布先按声明顺序做一次单遍尝试，再在固定布局中有界回溯路径与排网顺序，避免某条先走的
短路线独占通道后立即归因为布局需要让位。布局反馈邻域同时探索允许的整体转角，原地无法旋转
的组可在移动后重新尝试该朝向。每次 demand 的候选生成（直达层与各 via 方案）共享同一个局部
上限，避免一次调用把共享预算花在单个被阻挡的分支上；各尝试共享总预算。局部上限随声明预算缩放
（总预算 /16 与 /32，取与历史 200k/100k 的较大者），因此 2M 基线保持原值，大板档位可以给难网
更多搜索空间。这仍是有限启发式搜索，不保证枚举所有同层或换层替代路线。

多层板在联合搜索未完成时会运行**有界拆线重布**：预留 25% 预算，从最佳部分解出发，读取精确
checker 记录的真实阻塞 demand（`Conflict.ConflictDemandID`），先尝试只拆一个阻塞者、再尝试拆
全部；拆线后先布缺失 demand，再按声明顺序重布被拆 demand，全部通过同一 checker 才接受，最终
仍由独立 `Check` 复验。它只能做 demand 级局部修复，不替代网格级协商拥塞；预算耗尽或重布失败
时保持 `incomplete`，不把部分解写成通过。

`routing.negotiate` 可选开启**网格级协商拥塞**（默认关闭）：`pcbrouting.SolveCost` 给 A* 加逐点
附加代价并在有代价时跳过平滑，`negotiateRoutes` 按 `(layer, x/step, y/step)` 维护单元历史代价，
每轮全量重布 demand，全部通过精确 checker 才算成功。当前实验结论是 4M/16M 下 Kobold 仍有
11–12 条冲突未收敛：每轮约 2.4M 状态，16M 档只够约 1.6 轮；多数 demand 只有 1 条候选，via 站点
不感知代价。因此保持 opt-in，不改变默认路径。

`Attempt.conflicts` 是实际拒绝线段与对象/网络/层的记录（每次尝试最多保留 256 个不同对象观察）；
它不是全局阻挡证明。状态预算或网格资源上限耗尽时不据此生成让位。`partialRoutes` 是失败尝试
中找到的部分路径，不代表所有网络共同通过。`Candidate.reservations` 保存同一完整路由及
线宽/净距/过孔，独立检查会重建对账；它不增加 `Board` 铜。`searchComplete` 仅表示当前有界
候选工作队列处理完毕，动态启发式没有枚举全部连续布局，也不保证最优。

`Check` 从原始板、独立请求和候选声明的 move 重建投影，再调用独立共同路径检查；它不调用
`Solve`，不相信候选状态或指标。候选由板语义哈希和请求哈希绑定，旧快照或篡改路径会失败。
routeChecker 在同一次 checker 生命周期内用局部 `laneDetailSharedBases` 复用静态 base/selected reservation，并把 `clearSelected := withoutDemand(selected,d.ID)` 提到 route 循环外；RouteLanePlan 的最终 Check 通过内部 `checkWithSharedBases` 传入 plan 的共享静态快照；缓存仅共享不可变几何快照，不改变独立校验。

`Board.Rules.HoleClearance`/`HoleToHole` 与 `Pad.Drill` 是可选规则：零值保持原有铜间距行为；
KiCad 导入器会填入工程规则，候选生成和独立检查同时约束钻孔到异网铜、任意两孔间距以及
footprint 内的无网铜/cutout。它们只覆盖已声明的规则和几何，不替代 KiCad DRC。

`Candidate.PlaneStitches` 记录候选过孔与**同网平面**的实际铜接触（`viaId`/层/区域/坐标）。
它是从板几何推导的事实，不是候选声明：`Solve` 写入后，`Check` 用投影板独立重算并逐项比对，
篡改会失败。平面不参与异网净距阻挡：真实制造会为异网铜生成反焊盘，模型只把平面当作同网连接
目标，异网间距仍由 KiCad DRC 判定。

demand 可显式声明 `allowPlaneTermination`：允许每个 pad 用一个贯穿孔落到**同一个**同网平面填充岛，
由平面完成连接，而不是要求一条连续走线。该模式要求 `maxVias>=2` 且存在承载该网络的平面层，
否则在请求校验阶段明确拒绝；候选必须是 2 条“pad→过孔”路径 + 2 个过孔，`Check` 验证两端过孔
同层同网且落在同一填充岛。默认关闭，语料未启用。

`RoutingRequest.PlaneDemands` 是独立的“单 pad 到平面”需求：`{id, net, pad, layers?, maxVias, group?}`。
`maxVias=0` 只接受 pad 本身已与平面重叠（例如贯穿孔 pad 穿过内层平面）；`maxVias>=1` 允许一条
`pad→via` 短路径把焊盘接到同网填充岛。过孔候选点按距焊盘由近到远排序，逐个尝试并在每点独立
验证 `pad→via` 逃逸（最近点被异网铜挡住时继续试下一个，最多 24 个点），不会因第一个候选失败就放弃。
`Candidate.PlaneTerminations` 保存每个平面需求的见证
（含 `planeLayer`/`planeRegion`），`Check` 从板几何独立重算（pad/网络、过孔落岛、岛身份、净距、
路径端点）；无法到达的 pad 会出现在 `Attempt.PlaneUnmet`，不静默跳过。
`Attempt.planeDemands/planeDemandsMet/planeStitchVias` 单独统计，**不进入**两点网络的 `verified`
分子。`group` 非空时，同组需求必须落在**同一个**平面岛：生成阶段整组一起尝试同一岛，任一成员不
成立则整组 `planeUnmet`；`Check` 独立要求同组的 `planeLayer`/`planeRegion` 一致，跨岛候选报
`plane group ... spans different islands`。同一组混用不同网络在请求校验阶段拒绝。
`PlaneCoverage` 是导出的独立入口：不依赖两点布线结果、只按板内已有铜测量覆盖（上界），调用方
必须把结果标注为 `board-only` 之类的模式。

`EvaluateLayout` 是固定布局评价入口：只接收绝对 move，从原始板重建投影，依次检查机械发现、
既有焊盘/铜接触、共同路由和独立 `Check`，返回尝试记录、机械发现和可路由候选。它不枚举其他
布局，也不接受调用方提供的投影板或指标；预算耗尽只表示本次评价未完成。

`testdata/` 保存文件式典型案例，每例包含来源、开始状态、参数、独立期望和验证状态。期望可用
`errorContains` 声明**显式拒绝**分支：求解器必须报错并包含该文本，而不是返回候选。
`four-layer-inner`、`four-layer-inner-detour`、`four-layer-plane-stitch` 等附有
`witness.json`，由 `pkg/pcbsolve/evalcheck` 独立验证 2–4 层贯穿孔路径、跨度、预算、分段
连续性和异网净距；平面 stitch/回流、精确焊盘形状和差分/等长等仍明确记为 `unsupported`。

`Request.PlacementSeed` 默认空/`movement` 保持冻结的最小移动候选排序；显式设为
`congestion` 时，用声明的需求方向与通道占用估计重排**同一有限初始候选池**（见
`placement_seed.go`），报告写入 `placementSeed` 与逐候选 `placementEstimates`。该估计忽略
既有铜障碍和过孔落点，只作引导，不排除机械合法候选；冲突反馈扩展仍按原最小移动目标，
所有候选最终都通过同一 Router、同一共享预算和独立 `Check`（A3 对照与“估计好但不可布”负例
见 `placement_seed_test.go`）。

`testdata/lane/` 保存 11 个文件式 lane 合成案例（`TestLaneFileCases`），覆盖 2/4 层、2–10 条
demand、8 网并行走廊、10 网横竖交叉、贴边十字交叉、通孔/SMD 焊盘、TOP/BOTTOM 墙体容量、
每层 1 lane 缺口、via 交叉换层以及拐角/via-走线预留。9 个完整案例（48 条 demand）经独立
`Check` 验收，2 个容量受限案例只验证部分路线并标记 `requireCheck=false`；每例说明见
`testdata/lane/README.md`。`DiagnoseFixedLayout` 测试还覆盖固定布局 pass、聚合冲突/建议/容量、
可移动 group 拒绝和非法请求拒绝；`RouteLanePlan` 测试覆盖显式 4 层分片计划 + `ExactFallback`、
非法计划拒绝和并行 detail 的确定性；`AutoRouteLanePlan` 用 `four-layer-cross-edge-two` 覆盖
同层交叉失败后冲突驱动 re-layer 成功。

```bash
go test ./pkg/pcbsolve
# 保存可复核 SVG/JSON（仅离线测试输入，无 EDA 写入）
EASYEDA_PCB_SOLVE_ARTIFACT_DIR=/tmp/pcbsolve-review go test ./internal/app -run TestPCBAutomaticChannelArtifacts -v -count=1
```
