# pcbrouting

双层板多网络协商、拥塞诊断、拆线重布和回流检查见 [negotiated](negotiated/README.md)。

社区入口：[问题范围、可认领任务与离线验证](../../docs/pcb-solver-community-design.md)。

板级联合求解 `SolveJoint` 先在共享预算内按声明顺序做一次单遍尝试（每个 demand 取第一个被
检查器接受的候选），失败后按“失败 demand 提前”“逆序”做两次确定性顺序重启，再失败才进入
MRV 回溯并标记 `restarts`。语料实测中，大板常能由某个固定顺序完成，而 MRV 会把搜索锁定在
一个随后挡住其余网络的首个 demand 上。它复用调用方的候选工厂与路径检查，不保证枚举所有
同层或换层几何路线，也不把预算耗尽解释为全局无解。

可被其他 Go 项目直接引用的 PCB 局部寻路内核：

```go
import "github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"

request := pcbrouting.Request{
    From: pcbrouting.Point{0, 0}, To: pcbrouting.Point{100, 0},
    Step: 5, MaxDetour: 20, MaxStates: 100000,
}
result, err := pcbrouting.Solve(ctx, request, segmentClear)
// 仅当 err == nil && result.Status == pcbrouting.Found 时有可用路径。
// 复验不调用 Solve：
err = pcbrouting.Check(ctx, request, result.Points, segmentClear)
```

板级多网络使用 `SolveJoint`。候选工厂必须依据已经选中的全部路径生成备选。公共内核先按声明
顺序做一次带检查的单遍尝试，并按失败 demand 提前与逆序做确定性重启，仍失败才在根节点采用
MRV、深层惰性展开和有限回溯；`CheckJoint` 独立确认每个 demand 恰好一个候选，并按同一顺序
重验共同占用。联合层只管理候选、共享状态预算和回溯，层/过孔/板几何仍由宿主 checker 明确
提供。

`Solve` 找到路径后会调用同包的 `Optimize45`，在逐段重新检查净距的前提下，先减少真实转折，
再缩短中心线。调用方已有合法路径时也可单独调用该函数；输入超过 4096 点时只做确定性压缩
和复验，避免可见性优化产生无界计算。

`segmentClear(from, to)` 由调用方实现：对**整段**应用真实障碍、所选铜层、线宽、净距和板边
规则；零长度查询表示端点能否容纳铜。先拒绝未知几何，不能只查中心线端点。调用期间使用
固定快照，回调必须确定且无编辑器副作用。独立 `Check` 重放候选几何，不信任求解器状态或
测量值；宿主级 DRC 仍是另一层验证。

包仅依赖 Go 标准库，不引用 `internal/app`、Cobra、daemon、Connector 或文件系统。
当前仓库直接把它嵌入 `easyeda pcb route solve/check`，晶振规划器也引用同一实现；不需要
另装 CLI。该包随仓库 Go module 分发，尚无独立 module 或稳定 v1 API 承诺。

目前支持单层零过孔、八方向网格搜索与最多 45° 转向，以及非网格终点的合法接入。
`SolveLayers` / `CheckLayers` 在同一网格上加层维度：调用方给出可走层、两端焊盘所在层、
逐层 `LayerSegmentClear` 与过孔位置检查 `ViaSiteClear`，搜索可在轨迹移动后的网格点换层
（不连打两个孔），每孔加 `ViaCost`，受 `MaxVias`（≤4）与新过孔间距 `ViaSpacing` 约束；
找到后逐段平滑并用 `CheckLayers` 独立复验。结果为 `Legs`（每段一层）与 `Vias`。
坐标、步长和绕行距离使用统一单位，数值比较容差为该单位的 `1e-6`。
`MaxDetour` 是到端点轴对齐包围矩形的欧氏距离上限，不在对角方向额外放宽。
搜索包含方向状态、确定性平局顺序、context 取消、状态数量预算和有界路径压缩。常见网格使用有界
GC-stable channel pool 的 dense workspace（generation stamp 懒重置状态/清距/无向边缓存）、24 字节
`denseNode`（弹出时由 id 还原 state）与 indexed decrease-key 二叉堆（`heapSlots` 单 uint64 代际索引并预存 stamp bits（弹出时 root 直接写 clear bits），同
state 仅一份，按 `(estimate asc, cost desc, sequence asc)` 确定性排序）；邻居扩展用预计算端点包围盒
平方和尾部半径平方判断 detour/tail（dense/阈值内网格预先按 x/y 轴生成 `detourX/detourY` 平方偏差表直接裁剪邻居，non-dense 保留 `withinDetourBox`），方向步长预计算，超出 dense state 阈值退化为预分配 map 与普通堆。
`Check` 的绕行边界保留原独立 `within`/`math.Hypot` 语义；路径校验每段只算一次距离 `segLen` 并复用上一段 `prevLen` 做转角归一化。
`Direct45` 拆出 `direct45Into`，`solveWithCost` tail 检查用 `[4]Point` 栈缓冲仅在 reconstruct 时复制；straight/diagonal 分支按需预分配，straight 去重不调用 `Compress`；`Compress` 按输入长度预分配且空输入返回 nil；`Metrics` 用栈压缩流直接计算长度与转折数，不复制完整路径切片。
`heapPop` 缓存 childNode，`heapPush`/`heapUpdate` 缓存 parentNode；新状态直接 `heapPush` 跳过
`heapPosOf`，dense seen 时才读取旧 `dDist`。`Check` 内部委托 `checkPath`；`solveWithCost` 在
extra!=nil 的 cost-aware 路径校验中使用 `solveGridClear` 复用本次 solve 已确认的 dense grid edge
结果，start/end 与 tail/非网格/未缓存段回退使用本次 solve 已填充的 `clear` edgeCache（gridClear
不可用时回退 `baseClear`），公共 `Check` 仍独立重放候选几何与边界校验。

`found` 证明一条可行路径，不承诺最优。其余可行性搜索结果为 `incomplete`，原因包括
`endpoint-blocked`、`no-path-within-bounds`、`state-budget`、`grid-limit`；它们都不证明
物理板全局无解。非法请求与 context 取消还返回 Go error。
`Request.MaxStates` 必须由调用方显式声明，硬上限为 `MaxSearchStates = 128,000,000`；较大的值
只用于显式的大板档位，默认基线仍使用 2,000,000。
`Solve` 本身仍是单层零过孔；换层用 `SolveLayers`。`SolveJoint` 提供多网共同选择；二层换层策略由 `pcbsolve`
使用公共单次寻路和共同检查组合。差分、等长、阻抗及回流策略仍不属于当前实现。

验证：`go test ./pkg/pcbrouting`；性能采样：
`go test ./pkg/pcbrouting -run '^$' -bench BenchmarkSolveDetour -benchmem`。
