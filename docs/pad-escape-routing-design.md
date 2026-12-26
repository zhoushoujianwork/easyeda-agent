# 焊盘几何逃逸与分层车道路由设计

状态：**离线逃逸端口、分层车道容量分配、精确细布/回退与 2–4 层支持已实现并通过自动回归；属于 opt-in
能力，不改变默认 `Solve` 两点联合搜索语义。** 现场 EDA/GUI 写入与完整设计验收未由本能力执行。

当前 API、参数、缓存与并发语义以 `pkg/pcbsolve/README.md` 为准；lane 文件式夹具的来源、命令与逐例期望见
`pkg/pcbsolve/testdata/lane/README.md`。一次性运行日志与逐次调参记录不入库，需要追溯时查看 Git 历史。

## 1. 目标与范围

解决窄通道与细间距器件的**通道分配**问题，把问题拆成三层：

1. 每个焊盘按真实几何和邻距生成合法逃逸端口（`EscapePort`）；
2. 在分层车道图上按容量做显式分配（`LaneMaxFlow` / `LaneAssign`）；
3. 以 lane 路径为软引导，在细网格上精确细布、**有界**拆线/替代路由并逐条通过独立 `Check`。

非目标：差分/等长、阻抗、盲埋孔、平面分割、热焊盘形状等；这些仍按现有边界明确拒绝或保留未实现状态。

## 2. 数据模型

每个焊盘已有中心、宽/高、旋转、形状、层（含 `LayerMulti` 贯穿孔）、钻孔和所属网络。新增逃逸端口：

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
- 端口终点必须能按 ≤45° 转向接入对应 signal 层的车道节点；
- 通孔焊盘可在每个允许的 signal 层起布，SMD 焊盘仅在其所在表面层起布。

## 3. 逃逸端口生成

`EscapePorts` / `EscapePortsForDemand` 对每个允许层和焊盘生成候选端口：

1. **候选方向**：8 个全局方向，优先焊盘长轴最近的两个方向，再按与长轴夹角升序；
   贯穿孔焊盘不区分长轴，保持自然方向顺序。
2. **逃逸长度**：沿方向按细网格步长推进，检查整段到其他网络焊盘、keepout 与板边的精确净距，
   取首个满足最小逃逸长度且整段清晰的点；超过上限或仍落在邻焊盘禁区则作废。
3. **走廊**：记录 `run` 覆盖的车道格与端口终点邻域，供 lane 分配预留或作为软避让代价。
4. **转向与去重**：端口接入车道和出口方向必须满足 ≤45° 转向；相近终点合并，每焊盘保留有界数量端口。

关键点：方向由**焊盘长轴、旋转与邻距**共同决定，不做全方向盲采样；QFN、细间距连接器等器件必须越过
相邻焊盘的净距带后再进入车道。

## 4. 分层车道图与容量分配

- **lane pitch**：由 `ceil((track width + clearance)/step)*step` 得到；节点按层和板框建立。
- **节点阻塞**：其他网络焊盘、keepout、规则区域和板边；端口走廊按配置参与软/硬预留。
- **边**：层内 8 方向边与同格跨层 via 边；对角线仅在 `pitch/sqrt(2)` 足够容纳
  `width + TrackTrack` 时生成，否则省略并由容量诊断标记保守限制。
- **容量**：单位方格中心节点共享容量 1，使两条交叉对角边不能同时使用；via 站点单独计容量；
  `BlockedVia`、`BlockedCenters` 与已用路线在顺序分配中传递。
- **最大流/最小割**：`LaneMaxFlow` 在 union lane 图上计算 cell-disjoint 最大流与 binding cut，
  返回逐流路径与配对状态；`FanoutLanes` / `FanoutCapacity` 量测指定 cut 的可用 lane 数。
- **顺序分配**：`LaneAssign` 按相位搜索，对每个网络用单网 max-flow 选路并封锁已用 cell/中心，
  可按选项预留拐角两侧 cell 与走线邻域 via 站点；`Seed` 控制可重放顺序，`NoVias` 固定单层网络。
- **取消与预算**：`LaneMaxFlowContext` / `LaneAssignContext` 检查取消；超时返回有界部分结果并标记
  `Interrupted` / `Incomplete`，不把部分结果写成全板通过。

## 5. 精确细布、回退与独立验证

- **`LaneEmit`**：把 lane cell 路径发射为 45°/via 候选；每条路线逐网通过精确 checker，失败时用
  `pcbrouting` 重布对应层段。
- **`LaneDetailEmit`**：以 lane 路径为软引导，在细网格上精确重布并做有界 rip-up/reorder。
  默认将 90° cell guide 转为 45° chamfer guide（`GuideChamfer`，默认 `pitch/2`，负值禁用），
  同时保留原始 guide 作为回退；失败时尝试“失败网+全部 blocker”“blocker 先于失败网”和逐 blocker
  单拆分支，并对 blocker 尝试有界多候选替代路线（主 guide、低权重 guide、避让权重与更细切角）。
- **确定性与预算**：分支按预计算优先级做最佳优先排序，重复状态剪枝，solve 次数和递归回溯受有界
  预算约束；并行顺序轨迹仍按原顺序选择结果，输出与顺序实现一致。预算耗尽只报告部分结果和原因。
- **精确回退**：`ExactFallback` 可对失败网调用精确候选补齐；所有最终候选必须再经独立
  `Check`（重放几何、净距、via、平面与指标），不信任求解器内部状态。
- **OPT-IN 入口**：`LanePlanConfig` + `BuildLaneFlowNets` + `RouteLanePlan` 提供显式 per-demand
  层计划、单层自动 `NoVias`、预留与精确回退；`AutoRouteLanePlan` 在失败时做有界 blocker 换层试验。
- **诊断**：`easyeda pcb layout diagnose` 为只读离线入口，按 demand 汇总状态、冲突类别、blocker、
  平面需求、容量限制、预算与取消；失败/超时输出显式原因，不把“未完成”写成“不可布”。

## 6. 多层支持与失败边界

- 模型与求解器接受 **2–4 个显式声明且有序的铜层**；内层 signal 层可作为布线层，
  plane 层不是布线空间，只作为同网连接目标（异网间距由 KiCad DRC 判定）。
- 平面需求支持 `PlaneDemand` 分组、贯穿 via 落在同网平面岛的 `PlaneStitch` 以及
  `AllowPlaneTermination` 的独立 pad-to-plane witness；均由独立检查重算。
- via 默认建模为**贯穿孔**，跨完整声明叠层；盲孔/埋孔 span、超过 4 层、内层未声明铜与平面分组混网
  在请求校验阶段显式拒绝，并给出包含声明层数或 span 的 `unsupported` 诊断。
- 四层布局/布线支持内层 signal 直达、同面绕行、plane stitch/termination；盲埋孔、>4 层、差分/等长、
  阻抗、回流与自动铺铜不在当前能力内。

## 7. 自动回归与验证边界

- `pkg/pcbsolve/testdata/lane/` 保存 11 个带 `lane.json` 的 lane 文件案例及 3 个 blocker 专用夹具，
  覆盖 2/4 层、4–10 条 demand、通孔/SMD 焊盘、跨层 via、容量缺口、L 形转向、拐角/via 预留与
  自动换层；逐例期望见该目录 README。
- `testdata/four-layer-*` 与 `pkg/pcbsolve/*_test.go` 覆盖四层直达/绕行、plane stitch、
  plane termination、失败拒绝、内层铜、独立检查与缓存/确定性契约。
- 常规离线验证：

```bash
go test ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout -count=1
go test -race ./pkg/pcbsolve ./pkg/pcbrouting ./pkg/pcbmodel ./pkg/pcblayout -count=1
go vet ./pkg/pcbsolve/... ./pkg/pcbrouting/... ./pkg/pcbmodel/... ./pkg/pcblayout/... ./internal/app/...
```

- 这些自动回归使用离线输入，不提供 KiCad DRC 或现场 EDA 写入证据，也不替代完整设计验收；
  现场操作与完整验收仍需按仓库规则单独执行并记录。

## 8. 性能与实现取舍

- **流模板与工作区**：静态 CSR flow 模板、紧凑 `laneBaseEdge` / `flowStaticEdge`、代际 stamp 的
  dense workspace 与 indexed decrease-key 堆，减少重复构图与清零；`Blocked`/via mask 只在模板上
  切换容量掩码。
- **几何查询**：`segmentClear` 按静态障碍快照与动态 reservation 分层缓存；障碍或 reservation
  达到阈值时构建不可变网格索引（BVH/网格空间索引），查询状态放在闭包 runtime 中复用；
  `compiledBoardGeometry` / `compiledOutline` / 编译式 pad 几何承担矩形、bbox 与距离快路径。
- **共享与缓存**：`laneDetailSharedBases` 在并行 order 与 Auto 的多个 trial 间共享 segmentClear
  base、compiled board、escape 端口与 lane base grid；显式 FIFO/容量上限的 guide、route candidate、
  geometry memo 缓存只影响性能，不改变结果；缓存 key 包含 board、几何、层与 selectedHash。
- **成本搜索**：`SolveCost` 在单次 solve 内缓存网格点 extra 与无向段 clear；guide/avoid 软避让
  与精确 checker 分离，精确净距条件不放松；失败/淘汰路径只影响性能，不影响确定性输出。
- 性能数字随机器与并行负载波动，仅作趋势对比，不构成 SLA；当前代表命令为
  `BenchmarkRouteLanePlanFourLayerCrossTen`（`go test ./pkg/pcbsolve -run '^$' -bench ... -benchmem`）。

## 9. 风险与后续工作

- 细间距 QFN 的阵列内部可能小于最小线宽+净距，须依赖阵列边界逃逸；旋转焊盘只能使用 8 方向端口，
  必要时在焊盘外加一次 45° 折线并占用额外走廊。
- 端口走廊软/硬预留的取舍、via-in-pad/热焊盘/dogbone、平面分割与回流语义、盲埋孔和差分/等长
  仍不在实现内；需要时按新任务扩展模型、校验与回归，不用 GUI 或临时脚本补结论。
