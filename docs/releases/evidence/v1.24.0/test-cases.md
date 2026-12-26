# v1.24.0 定向用例

本表复用 schema 3 的用例 ID，含义按本版定义。现场写入只在一次性测试工程 `ceshi` 执行；完整设计 E2E 按本版用户决定延期。

| ID | 用例 | 输入、步骤和判据 |
| --- | --- | --- |
| M1 | 全量自动回归 | 在最终候选上运行 `go vet ./...`、`go test -json ./...`、连接器 `npm test`、`tsc --noEmit`、`make agent-check`、`make skill-check`、`make release-script-test`；不得有失败，跳过项如实保留。 |
| S1 | 自动分组与直连线解耦落地 | P1 恢复到带 4 条直连导线、只登记 1 个区的状态；`sch zone-arrange --json --auto-group --decouple-wires` 规划，再 `--apply --plan`。判据：规划 pass、无 `applyRefusal`、`decoupled` 为 4 条网络；落地退出 0，断言①②③与内核对账通过；落地前后 47 只引脚的网络逐一相同；自动分组登记为虚拟组且两个组都记为按标签连接；`sch check` 没有 peripheral-not-direct 与 marker-overlap。 |
| S2 | 无名导线命名与全工程查重 | 在 U2 引脚 4 放名为 `U2_2` 的端口占住名字，再在引脚 2、3 间画一条无名导线；规划并落地。判据：`decoupled` 给出自动名 `U2_2_2`（`generated`）；落地退出 0；回读引脚 2、3 同在 `U2_2_2`，其余引脚网络不变；全工程网表里 `U2_2` 与 `U2_2_2` 各自独立；测试对象删除后回读与 S1 落地后一致。 |
| F1 | 短接符落地 | ① P1：短接符两端经无名导线接 U2 引脚 2、3；规划并落地。② `LED 指示` 页：放一个 LED 小电路块，短接符一端接电阻引脚的导线、另一端是独立端口；规划并落地。判据：①`ties` 带 `why`（随区摆放后整页排不下，留在原位），②`ties` 带 `part`（随区摆放）；两者落地退出 0、断言③通过，回读的引脚连通分组与落地前一致。 |
| F2 | PCB 连接器改动现场核对 | PCB1：`pcb stackup set --layers 4 --plane 15` 后回读，再还原；放一个 12.01/24.0199 的过孔，`pcb track-lock` 加锁、保存、`doc reload`、精确回读、解锁、删除；`pcb dump --include-copper` 读 `footprintHoles`。判据：叠层写入 `outcome` 为 verified 且回读类型一致，还原后与起点相同；过孔加锁保存重载后尺寸不变；dump 的 `footprintHoles` 可用性如实报告；PCB1 语义哈希回到起点。 |
| F3 | 原理图连接器改动现场核对 | `LED 指示` 页 `sch place --rotation 90` 与 `270` 各放一件后回读存储的旋转角；`sch page-new` 后 `sch page-rename`。判据：存储的旋转角等于请求值，命令退出 0；重命名成功时回读到新名字，被拒绝时退出非 0 并说明宿主拒绝的原因、页面名字不变；测试对象删除。 |
| E1 | v1.23.0 负对照 | 用 v1.23.0 正式 CLI 与候选对同一页面运行。判据：v1.23.0 不认识 `--auto-group`、`--decouple-wires`、`sch group join`、`pcb via-modify`；候选能给出带 `decoupled` 的方案。 |
| N1 | 写前拒绝 | 判据：带自动组的方案不带 `--auto-group` 落地、带解耦的方案不带 `--decouple-wires` 落地、页面已变化后按旧方案落地、`--groups` 不带 `--auto-group`、`--plan` 不带 `--apply`、`sch group join --by` 非法值，均退出非 0 并说明原因；页面版本与检查点数量不变。 |
| L1 | 写入检查点与恢复 | 判据：现场写入都由自动检查点钩子记录；`LED 指示` 页用本次第一个检查点恢复后保存、`doc reload`、新回读为空页；被打断的落地用检查点恢复后引脚网络与目标状态一致；P1 保存、`doc reload` 后引脚网络与 S1 起点一致。 |
| R1 | 候选与运行时等价 | 判据：DEV 运行时的本地快照 `sourceRevision` 与候选一致、`sourceDirty=false`；现场用的候选 CLI 的修订与最终候选源码树一致；用到两份运行时或较早修订的用例逐项注明。 |
| E2E | 完整设计与现场验收 | 未执行；后续按最小点灯板原始需求完成完整设计、DRC、保存重载与新回读。不能用本版定向用例或自动测试补签通过。 |

复现入口：上述命令，以及本地忽略的 `artifacts/v1.24.0-logs/` 下按用例命名的原始记录（不入库，SHA256 记于报告）。
正式 v1.24.0 制品另用 `make release-check release-build VERSION=v1.24.0` 核验，发布后还须核验真实 GitHub 资产。
