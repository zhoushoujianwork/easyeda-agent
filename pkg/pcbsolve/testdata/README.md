# 求解案例契约

每个子目录是一个案例，统一评价入口 `easyeda pcb layout eval --cases <本目录> --out <报告.json>` 按目录名逐个读取。

## 必需文件

- `board.json`：`pcbmodel.Board`，mil、y 向上、精确多边形板框、实测规则与层角色。
- `request.json`：`pcbsolve.Request`，schemaVersion=1；预算和单位必须随案例冻结。
- `expect.json`：严格解码的期望字段——`status`、`minCandidates`、`movedGroups`、`newVias`、`requireIndependentCheck`；未知字段会被拒绝。

## 可选文件

- `witness.json`：`[]pcbrouting.JointCandidate`，人工构造的可审查路径集合。存在时必须由 `pkg/pcbsolve/evalcheck` 独立判定通过；该判定不调用生产 `Solve`/`Check`/`CheckJoint`。独立检查覆盖声明 2–4 层上的单层零过孔与贯穿孔多层路径：需求身份、焊盘端点/网络、每层合法性与声明线宽、45°路径与转向、过孔跨度/层链/`maxVias`/尺寸、全物理跨度上的异网焊盘（外接圆保守判定）/既有铜/过孔/规则及非平面铜区净距、孔径/孔距与板边净距。现有 `two-layer-via`、`four-layer-inner`、`four-layer-inner-detour`、`four-layer-plane-stitch` 附见证。精确焊盘形状、平面/填充连通、平面 stitch/反焊盘/回流、平面 demand/终止 witness、差分/等长、盲埋微孔工艺和全局最优性仍逐项列为 `unsupported`，不等于通过；已有铜之间不互相比较。

## 报告字段

逐例记录 solve 状态与理由、候选数/状态/预算、`pcbsolve.Check` 结论、witness 独立判定、首选候选指标，以及状态数、耗时和分配字节。分配字节是生产 `Solve` 调用期间整个进程的分配量，逐例串行运行时才可比。案例的读取与判定只在 `pkg/pcbsolve/solvecase` 定义一次，`TestFileCases` 与评价入口共用；缺文件或解码失败只记该例失败并写明原因，其余案例照常运行。通过只表示在该案例的声明约束内找到并回验了候选；不声明全局最优、穷举无解或现场 EDA 验收。

## 复现

`make pcb-solver-test` 跑公共包回归；`make pcb-solver-eval` 生成统一评价报告（默认写到 `bin/pcb-solver-eval.json`，该目录被 git 忽略）。
