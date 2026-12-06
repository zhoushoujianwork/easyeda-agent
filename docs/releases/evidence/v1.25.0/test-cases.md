# v1.25.0 定向用例

本表复用 schema 3 的用例 ID，含义按本版定义。现场写入只在一次性测试工程 `ceshi` 执行；完整设计 E2E 按本版用户决定延期。

| ID | 用例 | 输入、步骤和判据 |
| --- | --- | --- |
| M1 | 全量自动回归 | 在候选 `81382214` 的干净检出上运行 `npm ci`、`go vet ./...`、`go test -json ./...`、连接器 `npm test`、`tsc --noEmit`、`make agent-check`、`make skill-check`、`make release-script-test`；不得有失败，跳过项如实保留。 |
| F1 | #448 Mark 点封装读取 | 由人在 PCB1 从系统封装库放置 `Mark-Point-1mm`；`pcb.footprint.holes` 与 `pcb dump --include-copper` 回读。判据：Mark 实例 `device` 为空、单个顶层焊盘无孔；其封装 `status=available`，库源不可用时给出 `fallbackReasonCode` 并回退工程源；整板 `availability.footprintHoles=available`、无 `partial`；测试件按 id 删除后语义哈希回到放置前。 |
| F2 | `sch page-new` 保存并切回 | P1 在前台时 `sch page-new --schematic <原理图>`。判据：退出 0，回执 `saved=true`、`restoredForeground` 为 P1；独立回读新页存在且 P1 仍在前台；对新页 `doc reload` 后新页仍在（已持久化）。 |
| F3 | `page-rename` 与心跳可见性 | 用 Desk `tabs:show` 把工作台切到其他标签（不动窗口、不抢焦点）后对测试页 `sch page-rename`；对照心跳 `pageVisibility` 的变化。判据：编辑器报告 visible 时改名退出 0 且独立回读到新名字；同一连接（`connectedAt` 与窗口 id 不变）下 `health` 的 `pageVisibility` 从 hidden 变为 visible。编辑器 hidden 时的拒绝路径（`host-refused-while-editor-hidden`）需要隐藏整个窗口，本版不操作桌面，做不出时只记为离线测试覆盖，不算入本用例通过。 |
| F4 | ready 阶段读取记录 | `doc reload PCB1 --json`、`doc ready <活动页> --json`。判据：reload 回执 ready 阶段与 `doc ready` 输出带 `reads`，每项有 `action`、`requestId`、`timeoutMs`、`elapsedMs`；目标不是活动文档时 `doc ready` 退出非 0 且不导航。 |
| E1 | v1.24.0 负对照 | 用校验过的 v1.24.0 正式 CLI 与候选对同一 daemon、同一页运行。判据：v1.24.0 的 `doc ready` / `doc reload` 输出没有 `reads`，候选有；v1.24.0 的 `pcb.footprint.holes` 动作契约没有 `sourceKind` / `fallbackReasonCode`，候选有。 |
| N1 | 写前拒绝 | 改名不存在的页、在不存在的原理图下建页、`--doc` 指向不存在的文档、空名字改名、`doc ready` 指向非活动文档。判据：均退出非 0 并说明原因；前后文档列表相同；P1 页面体哈希不变。 |
| L1 | 写入检查点与保存重载回读 | 原理图写入由自动检查点钩子记录（PCB 写入按设计不记录检查点，PCB1 的复原以语义哈希判断）；删除测试页后 `doc reload` P1，再新读文档列表、P1 页面体哈希与 PCB1 语义哈希。判据：每次原理图写入有检查点；重载后文档列表与起点相同；P1 页面体哈希与起点相同；PCB1 语义哈希为 `23526a9f…`。 |
| R1 | 候选与运行时等价 | 判据：DEV 运行时清单 `sourceRevision` 等于候选、`sourceDirty=false`、`sourceBranch=dev`；二进制 SHA256 与清单一致；`health` 中 daemon 与连接器为同一版本；M1 在同一修订上运行。 |
| E2E | 完整设计与现场验收 | 未执行；后续按最小点灯板原始需求完成完整设计、DRC、保存重载与新回读。不能用本版定向用例或自动测试补签通过。 |

复现入口：上述命令，以及本地忽略的 `artifacts/v1.25.0-logs/` 下按用例命名的原始记录（不入库，SHA256 记于报告）。
正式 v1.25.0 制品另用 `make release-check release-build VERSION=v1.25.0` 核验，发布后还须核验真实 GitHub 资产。
