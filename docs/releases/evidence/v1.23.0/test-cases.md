# v1.23.0 定向用例

本表复用 schema 3 的用例 ID，含义按本版定义。现场写入只在一次性测试工程 `ceshi` 与用户指定的 C3 测试板执行；完整设计 E2E 按本版用户决定延期。

| ID | 用例 | 输入、步骤和判据 |
| --- | --- | --- |
| M1 | 全量自动回归 | 在源码候选上运行 `go vet ./...`、`go test -json ./...`、连接器 `npm test`、`tsc --noEmit`、`make agent-check`、`make skill-check`、`make release-script-test`；不得有失败，跳过项如实保留。 |
| S1 | 一键布局密板与整组模式 | EdaDesk DEV 调试通道 `preview:layout` + `layout:simulate {spread:true}` 跑 8 个真实 PCB；在 RK3568-2 上整组铺开后用保留位姿重跑、再拖动一颗芯片 +200 mil。判据：没有一块板 P1/P2/未放置增加；RK3568-1 改进不足 0.5% 时报没有更好的；重跑坐标与铺开结果逐一相同；拖动的芯片带着它全部外围器件同样平移、其余不动。工程不写入。 |
| F1 | 应用到工程续算清线 | C3 上 `preview:layout` + 一键布局，用户点击“应用到工程”。判据：清线中出现 notFound 时 Desk 调 `pcb layout ripup --previous` 续算后继续；移动全部写入并保存，Desk 核对通过；独立回读：移动器件全部在模拟位置、未移动器件不变、计划内铜皮 0 残留、未移动器件之间铜皮连通与预期一致。 |
| F2 | 板框解析与外壳警告 | 用 `pcb outline-get --sources` 读取真实板框；新连接器回读 5341704A 后 Desk 生成外壳；对读不出精确板框的回读运行 `pcb enclosure plan`。判据：5341704A 板框为精确多边形（`rounded-rect`），外壳沿板框、无板框警告、板子与外壳间隙检查通过；外接矩形情形的计划带有写明原因的警告。 |
| F3 | 原理图 NC 单子件回归 | 经 EdaDesk 内置 AI（Auto）在 `ceshi` P1 页对单子件器件空闲脚 `sch no-connect` 加 NC，回读，`--clear` 清除，保存重载回读。判据：NC 只落在目标脚；清除后该脚回到改动前状态，页面检查结论前后一致。 |
| E1 | v1.22.0 负对照 | 用 v1.22.0 CLI 与候选对同一输入运行。判据：v1.22.0 没有 `pcb layout ripup`、不认识 `--rigid`；RK3568-2 一键布局 v1.22.0 无移动、候选有整组移动；旧连接器回读得到外接矩形、外壳无警告。 |
| N1 | 写前拒绝 | 判据：`ripup` 对不在板上的 moved id、`--previous` 板上不存在的 moved id、`simulate --rigid` 缺 `--keep-unmoved` 均退出非 0 并说明原因，不产生结果。 |
| L1 | 写入检查点与恢复 | 判据：F3 的原理图写入（加 NC、清除、保存）都由自动检查点钩子记录检查点，不报 `⚠ no checkpoint`；恢复以清除后新回读与保存重载回读证明，不宣称执行过 `checkpoint restore`。 |
| R1 | 候选与运行时等价 | 判据：DEV 运行时 `1.22.0-dev.26` 快照 `sourceRevision=2ecff69a…`、`sourceDirty=false`，`active.json` 与快照一致；E1/N1 用的候选二进制 `vcs.revision=2ecff69a…`、`vcs.modified=false`；沿用较早运行时的 S1、F1 需说明期间相关代码无改动或结果复现。 |
| E2E | 完整设计与现场验收 | 未执行；后续按最小点灯板原始需求完成完整设计、DRC、保存重载与新回读。不能用本版定向用例或自动测试补签通过。 |

复现入口：上述命令，以及本地忽略的 `artifacts/v1.23.0-logs/` 下按用例命名的原始记录（不入库，SHA256 记于报告）。
正式 v1.23.0 制品另用 `make release-check release-build VERSION=v1.23.0` 核验，发布后还须核验真实 GitHub 资产。
