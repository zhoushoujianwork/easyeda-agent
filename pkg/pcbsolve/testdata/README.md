# 求解案例契约

每个子目录是一个案例，统一评价入口 `easyeda pcb layout eval --cases <本目录> --out <报告.json>` 按目录名逐个读取。

## 必需文件

- `board.json`：`pcbmodel.Board`，mil、y 向上、精确多边形板框、实测规则与层角色。
- `request.json`：`pcbsolve.Request`，schemaVersion=1；预算和单位必须随案例冻结。
- `expect.json`：严格解码的期望字段——`status`、`minCandidates`、`movedGroups`、`newVias`、`requireIndependentCheck`；未知字段会被拒绝。

## 可选文件

- `witness.json`：`[]pcbrouting.JointCandidate`，人工构造的可审查路径集合。存在时必须由 `pkg/pcbsolve/evalcheck` 独立判定通过；该判定不调用生产 `Solve`/`Check`/`CheckJoint`。多层或过孔形式的 witness 明确记为 `unsupported`，不等于通过。间距只比较 witness 与同层、不同网络的铜（witness 之间、已有走线、过孔、焊盘），已有铜之间不互相比较；焊盘按外接圆保守判定，精确焊盘形状仍是 `unsupported`。

## 报告字段

逐例记录 solve 状态与理由、候选数/状态/预算、`pcbsolve.Check` 结论、witness 独立判定、首选候选指标，以及状态数、耗时和分配字节。分配字节是生产 `Solve` 调用期间整个进程的分配量，逐例串行运行时才可比。案例的读取与判定只在 `pkg/pcbsolve/solvecase` 定义一次，`TestFileCases` 与评价入口共用；缺文件或解码失败只记该例失败并写明原因，其余案例照常运行。通过只表示在该案例的声明约束内找到并回验了候选；不声明全局最优、穷举无解或现场 EDA 验收。

## 复现

`make pcb-solver-test` 跑公共包回归；`make pcb-solver-eval` 生成统一评价报告（默认写到 `bin/pcb-solver-eval.json`，该目录被 git 忽略）。
