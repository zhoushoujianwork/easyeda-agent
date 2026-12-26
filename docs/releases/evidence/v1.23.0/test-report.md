# v1.23.0 定向验收报告

源码候选 `2ecff69abd975ae7302f756df386e4ad2febc8e3`；现场宿主 EdaDesk DEV（`127.0.0.1:60833`）、EasyEDA Pro 4.1.117。
范围与起点见 [baseline.md](baseline.md)，用例见 [test-cases.md](test-cases.md)。原始记录在本地忽略的 `artifacts/v1.23.0-logs/`，SHA256 见“可追溯证据”。

## 用例结果

| ID | 结果 | 实际证据与边界 |
| --- | --- | --- |
| M1 | pass | 候选 `2ecff69a` 的分离检出（`M1-summary.txt` 只记修订）：`go vet ./...` 退出 0（日志为空）；`go test -json ./...` 退出 0，6487 个测试 pass、1 个 skip（`TestModifyPatchWindowsPowerShell51`，平台限定）、0 失败；连接器 `npm test` 1449 pass / 0 fail；`tsc --noEmit` 退出 0（日志只有 npm 配置警告）；`make agent-check`、`make skill-check`、`make release-script-test` 均退出 0。 |
| S1 | pass | 运行时 `1.22.0-dev.18`（按 edadesk 记录同源 `bd2cde58`）跑 8 个 PCB（`summary.md`，其中 `Revision` 为 EdaDesk DEV 应用修订）：P1/P2/未放置与交叉均不增加（飞线 5341704A、RK3568-2 增加，按得分整体更好），RK3568-1 由 dev.17 的 10 个移动变为没有更好的（降幅不足 0.5%），RK3568-2 42 个移动、交叉 8648→8269；未放置一栏来自 edadesk 记录的离线表与 `S1-rigid-rows.json`（RK3568-2 为 0）。运行时 `1.22.0-dev.21` 在 RK3568-2（`S1-rigid-rows.json`）：铺开 42 个移动（38 个 carried），用保留位姿重跑 42 个移动且坐标与铺开结果相同；拖动 U6 +200 mil 后 U6 与其 28 个外围器件平移 (+200,0)、其余不动、未放置 0（该项仅见 edadesk 记录 `layout-dense-rigid-20261130.md`）。板框解析改动后用候选离线重跑 5341704A 的 dev.26 回读（`S1-5341704A-candidate.txt`）：51 个移动、交叉 154→150、P2 14→8、P1 0、未放置 0（飞线 60932.55→61750.51 mil 增加），P1/P2/未放置与交叉仍不增加。工程未写入。 |
| F1 | pass | 运行时 `1.22.0-dev.24`（按 edadesk 记录同源 `8144051f`），EdaDesk DEV `a40b309`。C3 板版本 `c34777fb`：248 器件、2229 段走线、530 过孔、锁定 0；一键布局 234 个移动，计划清除 1975 段走线 + 174 过孔 = 2149。用户点击“应用到工程”后 Desk 日志（`F1-events.jsonl`）：`applied:234`、`cleared:2147`、`clearTotal:2149`、`replans:1`、`rematerialized:0`、`saved:true`、`verified:true`、`leftover:0`、`mismatches:0`。独立回读（版本 `246dd6a9`）：234 个移动器件位姿与模拟一致，14 个未移动器件不变，计划内图元 0 残留；剩余 254 段 + 356 过孔在数量上等于原有减计划清除，按 ID 有 3 段 GND 走线被编辑器重新分段（e1860、e3356、e8763 换成新 ID，其中两段端点改变）；未移动器件间铜皮连通 9 组与预期一致（该项仅见 edadesk 记录）。未跑 DRC。 |
| F2 | pass | `pcb outline-get --sources`（`5341704A.json`、`C3.json`、`MIPI.json`、`S3R8N8.json`、`RK3568.json`）：5341704A 板框为 `['R',0,2165.3543,3346.4567,2165.3543,0,118.1102]`；C3 共 60 个图元（49 段 `L`、11 段 `CARC`），是含 V-cut 条与标记的拼板；MIPI、S3R8N8 板框层只有一条两段的开放线；RK3568 `outlineFormat:"empty"`。dev.26 回读 5341704A（`F2-5341704A-board.json`）：`source polygon`、`format rounded-rect`、184 点、0–3346.4567 × 0–2165.3543 mil。Desk `enclosure:generate`（运行 `7b20f489`，`F2-enclosure-run.json`、`F2-enclosure-spec.json`）：spec 板框 184 点、外形 90×60×14.6 mm、无板框警告、`board-clearance` 通过；器件间隙未过是 44 个器件无已知高度（默认 3 mm），与板框无关。外接矩形情形：候选对 C3 回读的外壳计划 `warning True`（`E1-N1.txt` E1-e），警告文字取自源码 `pkg/enclosure/plan.go`。 |
| F3 | pass | 运行时 `1.22.0-dev.26`，ceshi P1 页（17 个器件），由 EdaDesk 内置 AI 执行（会话事件见 `F3-events.jsonl`）。改动前连接图（run 469）无任何 `noConnected`；`sch no-connect --designator U2 --pin 10 --doc 6abf3fbf13dc52f0` 后连接图（run 478）只有 U2 脚 10 `noConnected:true`；`sch no-connect --id 2ab51838c5574891 --pin 10 --clear` 返回 `noConnected:false`、`notApplied:[]`；清除后（run 490）与保存重载后（run 497）`sch check --page P1` 都为 35 个悬空脚（含脚 10）、18 项 findings，两次一致。没有改动前的 `sch check`。多子件步骤未执行：测试页 EDAD73-A/B/C 在会话中被并发会话删除（延期见 baseline）。 |
| E1 | pass | v1.22.0（SHA256 `9a6b96e4…`，与 v1.22.0 Release 记录一致）。`E1-N1-r2.txt`：v1.22.0 `pcb layout` 子命令为 check/render/simulate/solve，候选多 `ripup`；RK3568-2 `--keep-unmoved --spread`：v1.22.0 0 个移动、交叉 8648，候选 42 个移动（38 carried）、交叉 8269；同一候选 CLI 对旧连接器回读的 5341704A（`bbox`、`unexpected-start:R`）得 4 点外接矩形且带警告，对 dev.26 回读得 184 点、无警告。`E1-N1.txt`：v1.22.0 `simulate --rigid` 报 `unknown flag: --rigid`；C3 回读的外壳计划 v1.22.0 无板框警告、候选有。`E1-N1.txt` 的 N1、E1-c、E1-d 与 `E1-N1-r2.txt` 第一段 E1-d 已作废（构造错误：退出码取自管道末端、所选 id 恰好存在于另一板、对比板选错、`--out` 不覆盖已有文件导致读到旧输出），以 `E1-N1-r2.txt` 末段重跑为准。 |
| N1 | pass | 候选：`ripup --moved nope-id` 退出 1，`moved ids not on the board: nope-id`；`ripup --previous` 用另一块板做 previous 时退出 1，`moved id e1 is not on the --previous board`；`simulate --rigid` 不带 `--keep-unmoved` 退出 1，`--rigid needs --keep-unmoved`。均未写出结果。 |
| L1 | pass | F3 的写入都由自动检查点钩子记录（`F3-events.jsonl`）：加 NC `20261202T020836906988000-b52d`（delta）、清除 `20261202T021455485830000-2220`（delta，435 字节）、清除后 `sch check`（run 490）`…021544…-302e`（delta，296 字节）、保存（run 491）`…021601…-35be`（same，0 字节）、重载（run 494）`…3e21` 与之后检查（run 497）`…4143` 均为 same、0 字节；日志无 `⚠ no checkpoint`。恢复以清除后与保存重载后的新回读证明（见 F3），未执行 `checkpoint restore`。 |
| R1 | pass | dev.26 快照（`R1-local-dev.json`）：`version 1.22.0-dev.26`、`sourceRevision 2ecff69abd975ae7302f756df386e4ad2febc8e3`、`sourceDirty false`、`sourceBranch dev`；DEV `R1-active.json` 为 dev.26、bundleSha `3fb4a285…`；E1/N1 候选二进制 `vcs.revision=2ecff69a…`、`vcs.modified=false`（`E1-candidate-binary.txt`）。S1 沿用 dev.18/dev.21（`bd2cde58`）：此后 Go 侧布局只有 ripup 文件、`ripupReport` 抽取与命令注册，单测断言与模拟结果相同，候选离线重跑 RK3568-2 得 42/38/8269 与 DEV 相同；连接器 #396 改了板框解析（一键布局用板框点），因此 5341704A 用候选在 dev.26 回读上重跑（见 S1），C3、RK3568 仍为外接矩形不受影响。F1 沿用 dev.24（`8144051f`）：其后到候选无布局、ripup 与清线相关 Go 文件改动，C3 板框仍为外接矩形，#396 不影响该结果。 |
| E2E | not-run | 本版用户在被告知范围后选择“定向验收，E2E 延期”；完整设计及其 DRC、保存重载、新回读延期至 follow-up，未执行，不能用本版定向用例补签通过。 |

## 可追溯证据

本地 `artifacts/v1.23.0-logs/`（不入库）全部原始记录的 SHA256 见其中的 `SHA256SUMS`，报告引用的主要文件：

| 文件 | SHA256 |
| --- | --- |
| M1-go-test.json | 4266c416db476dd8 |
| M1-connector-test.log | edcb88b91a5c8257 |
| M1-summary.txt | 7cac554c91f7de05 |
| M1-release-script-test.log | 72a3115dd3037d33 |
| E1-N1-r2.txt | bd1fedd50b8f6ed2 |
| E1-N1.txt | d5cd0a81d2ad78f4 |
| E1-candidate-binary.txt | ffcc54ac09867f23 |
| S1-5341704A-candidate.txt | 4d08fd41bb92f370 |
| S1-rigid-rows.json | cfd3c84956fb6e53 |
| summary.md | 0b1ca0e566083d74 |
| F1-events.jsonl | 482b6d75305f7bb9 |
| F1-c3-before-board.json | b5c6be4a75015238 |
| F1-c3-after-board.json | 2185df4237f823b7 |
| F1-c3-spread.json | adf7f001386b1c89 |
| F2-5341704A-board.json | 567eebd303a83a3e |
| F2-enclosure-run.json | 152ad7b51a9c58d2 |
| F2-enclosure-spec.json | 2cccecfc61896825 |
| 5341704A.json | 7018568008a5079e |
| C3.json | 9ca226ef198c4ace |
| MIPI.json | 02e8a5d0e080b7e8 |
| S3R8N8.json | a2de9f08e6ee7d31 |
| RK3568.json | e10db56c4a7c0fbe |
| F3-events.jsonl | 0e38977017cd2f1e |
| R1-local-dev.json | a6fbd72e7c169813 |
| R1-active.json | d4c12e1c0d56f775 |

EdaDesk 侧的现场记录见 edadesk 仓库 `docs/validation/layout-dense-rigid-20261130.md`、`layout-apply-dense-failure-20261201.md`、`enclosure-outline-20261201.md`。

## 现场回读

- S1：DEV 调试通道 `layout:simulate` 结果与离线回放一致；RK3568-2 重跑后坐标逐一相同，拖动后 U6 及 28 个外围器件位移均为 (+200,0)。
- F1：应用前回读 `c34777fb` 与应用后独立回读 `246dd6a9` 逐项比较（器件位姿、计划内图元、剩余图元数、未移动器件之间的铜皮连通分组）。
- F2：dev.26 连接器的 `pcb dump` 板框与 `pcb outline-get --sources`；Desk 外壳运行 `7b20f489` 的存档 `F2-enclosure-run.json`、`F2-enclosure-spec.json`。
- F3/L1：连接图与 `sch check` 在加 NC、清除、保存重载后的三次回读；检查点日志。
- 测试对象：F3 的 NC 已清除并保存重载；F1 是用户确认用于测试的 C3 板，应用后的布局与清线保留（被清除网络待重新布线）。

## 独立复核

独立 Agent 只读复核两轮。第一轮 fail：报出 11 处问题（证据归属、措辞、未哈希的原始记录、#396 板框解析对一键布局的影响），修正后第二轮报出 S1 关于飞线的错误措辞与 F2 引用文件名，修正后结论 pass。

- 独立复核（只读，2026-12-02）：结论 pass。复算：`SHA256SUMS` 30 项与报告所列 25 个前缀；M1 go test 6487 pass/1 skip/0 fail 与连接器 1449/0；F1 应用前后回读与模拟计划（234 个移动位姿一致、14 个未移动器件不变、计划内 1975+174 图元 0 残留、剩余 254+356，3 段 GND 换 ID 重新分段）；F2 板框源图元计数、5341704A 184 点 rounded-rect 与外壳检查项；F3/L1 各次 NC 回读、`sch check` 输出与检查点到命令的对应；E1/N1 输出；R1 快照、候选二进制与两段 git 区间差异（含 #396 对按板框的一键布局的影响及 5341704A 候选重跑）；v1.22.0 二进制 SHA256；`release-check.py` 用例结构。
- 仅阅读、未复算：dev.17 的 10 个移动、U6 与 28 个外围器件平移 (+200,0)、dev.18/dev.21/dev.24 的源码修订对应、F1 未移动器件间 9 组铜皮连通（均来自 edadesk 验证记录），以及 F3 由内置 AI Auto 执行与 M1 检出状态。
