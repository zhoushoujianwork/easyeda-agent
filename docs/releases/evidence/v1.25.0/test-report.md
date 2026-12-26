# v1.25.0 定向验收报告

源码候选 `813822144cd6447e0639ba96e4cd99b1080c98ce`；现场宿主 EdaDesk DEV（`127.0.0.1:60833`）、EasyEDA Pro 4.1.126。
范围与起点见 [baseline.md](baseline.md)，用例见 [test-cases.md](test-cases.md)。原始记录在本地忽略的 `artifacts/v1.25.0-logs/`，SHA256 见“可追溯证据”。
现场时间均为 2026-12-06（UTC）。

## 用例结果

| ID | 结果 | 实际证据与边界 |
| --- | --- | --- |
| M1 | pass | 候选 `81382214` 的干净检出（`m1/m1-revision.txt`：修订与未提交文件数 0）：`npm ci` 退出 0；`go vet ./...` 退出 0（日志为空）；`go test -json ./...` 退出 0，6568 个测试 pass、1 个 skip（`TestModifyPatchWindowsPowerShell51`，平台限定）、0 失败；连接器 `npm test` 1483 pass / 0 fail / 0 skip；`tsc --noEmit` 退出 0；`make agent-check`、`skill-check`、`release-script-test` 退出 0（`m1/m1-status.txt`）。 |
| F1 | pass | 13:51 放置前（`f1/f1-dump-before.json`、`f1/f1-holes-before.json`）：17 个器件，7 个不同封装均 `available / library / elibz2`，`footprintHoles=available`。由人在 PCB1 放置两个 `Mark-Point-1mm`（MARK1 `55fe0193ed830031`、MARK2 `0bfc97978a3e17a9`）；回读两件都没有 `device` 字段（无器件）、各 1 个顶层 `ELLIPSE 39.4×39.4` 焊盘且焊盘没有 `hole` 字段（无孔）（`f1/f1-dump-with-marks.json`）。`pcb.footprint.holes`（`f1/f1-holes-with-marks.json`）对 Mark 封装 `6b951553b504332a` 返回 `status=available`、`sourceKind=project-epro2`、`fileType=epro2`、`fallbackReasonCode=malformed-payload`、`fallbackReason` “footprint source row 165 (PAD) payload is not JSON (Unexpected end of JSON input)”，焊盘 1 个 `(-100, 0)`、fills 0；其余 7 个封装仍为 `library / elibz2`。同时 `pcb dump --include-copper` 19 个器件、`availability.footprintHoles=available`、无 `partial`，dump 中没有 `footprintHoles` 孔条目。`pcb.component.delete` 以 MARK1、MARK2 的 id 调用，回执 `deleted:true`（`f1/f1-delete-marks.json`，回执本身不含 id）；删除后回读 17 个器件、两个 MARK 不再出现、语义哈希 `23526a9f…` 与放置前相同（`f1/f1-dump-after-delete.json`）。随后执行的 `pcb.save` 回执没有存档，`f3/f3-health-now.json` 记有 PCB 自动保存 `saved true`、`updatedAt 13:54:39.772839Z`。库源的报错与 #448 报告相同，说明候选在原始失败仍出现时走工程回退得到 0 孔结论。边界：库源为空与 V2 数组两条分支没有现场样本，只有自动测试；报告者的 Windows + 4.1.100 未复测。 |
| F2 | pass | `doc switch P1` 后 `sch page-new --schematic 6a4d2424355afc33` 退出 0（`f2-page-new.json`、`.exit`），检查点 `20261206T140108571649000-401c`，回执 `pageUuid=877e631f43364ba8`、`saved=true`、`restoredForeground=6abf3fbf13dc52f0`（P1）。独立回读（`f2-docs-after-new.json`）：新页名为 P2、活动文档仍为 P1。14:02 对新页 `doc reload` 退出 0（保存→关闭→重开，并恢复活动文档为 P1，`f4/f4-reload-testpage.json`），重载后新页仍在（`f4/f4-docs-after-reload.json`），说明建页时的保存已落盘。边界：宿主不把新页切到前台、或保存/切回失败而进 `notApplied` 的路径没有现场样本，只有自动测试。 |
| F3 | pass | 改名：Desk `tabs:show "home"` 返回 `null`（`f3-tabs-show-home.txt`，未存档选中状态的回读），但 8 次轮询 `health` 的 `pageVisibility` 均为 visible（`f3-visibility-poll-after-home-tab.txt`）；此时 `sch page-rename --page 877e631f43364ba8 --name AccRename125` 退出 0（`f3-rename-while-home-tab.json`），独立回读新页名为 AccRename125（`f3-docs-after-rename.json`）。可见性跟随：13:50 安装工具包时 DEV 在后台启动，回执中窗口 `d9c4c6f5…` `connectedAt 13:50:18.469Z`、`pageVisibility=hidden`（`f3/f3-toolkit-install-receipt.json`）；13:54 删除 Mark 点的回执为 visible（`f1/f1-delete-marks.json`）；14:02 `health` 仍是同一窗口、同一 `connectedAt`，`pageVisibility=visible`、`lastSeen 14:02:00`（`f3/f3-health-now.json`），即没有重连而心跳的可见性从 hidden 变为 visible。边界：编辑器 hidden 时改名的拒绝路径（`host-refused-while-editor-hidden`）没有现场样本——本机宿主只有整个 DEV 窗口隐藏时才报 hidden，本版不操作桌面窗口；该路径只有连接器自动测试覆盖，不算入本用例通过。 |
| F4 | pass | `doc reload f708451540690854 --json` 退出 0（`f4/f4-reload-pcb1.json`），`readiness.reads` 与 `steps[7].reads` 各 5 项：`document.current` 267 ms、`pcb.components.list` 16 ms、`document.current` 10 ms、`pcb.components.list` 12 ms、`document.current` 4 ms，均带 `requestId`（`req_112`–`req_116`）与 `timeoutMs 5000`。`doc ready 6abf3fbf13dc52f0 --json`（退出码未存档）输出（`f4/f4-ready-p1.json`）：`ready=true`、65 个器件、`stableSamples 2`，`reads` 5 项（`schematic.components.list` 241 ms 与 88 ms 等）。重载恢复活动文档为 P1 后，`doc ready f708451540690854` 报“document readiness expected f708451540690854, observed 6abf3fbf13dc52f0; no navigation was attempted”（`f4/f4-ready-pcb1-mismatch.txt`）；同一调用在 N1 的 r5 中重跑，退出 1、报错文本相同（`n1/n1-exits.txt`）。边界：这次失败的命令行输出只有错误文本、没有带出 `reads`；失败时读取记录写进 reload 回执 ready 步骤的路径只有自动测试。 |
| E1 | pass | v1.24.0 正式 CLI 按 Release `checksums.txt` 校验 `easyeda_darwin_arm64: OK`（`e1/e1-v124-sha-check.txt`），`--version` 输出 `easyeda-agent v1.24.0`、退出 0（`e1/e1-v124-version-and-help.txt`，复核后补的离线记录）。对同一 daemon、同一页（P1）：v1.24.0 的 `doc ready --json` 输出 `ready:true`、`doc reload --json` 输出 `status: passed`（两者退出码未存档），输出中都没有 `reads` 字段；候选的 `doc ready --json` 带 `reads`（`e1/e1-reads-compare.txt`、`e1/e1-v124-ready-p1.json`、`e1/e1-cand-ready-p1.json`、`e1/e1-v124-reload-p1.json`）。动作契约：v1.24.0 的 `pcb.footprint.holes` outputs 没有 `sourceKind`、`fallbackReasonCode`，候选两者都有；v1.24.0 的 `sch page-new --help` 原文不提 `restoredForeground` / `notApplied`（`e1/e1-v124-version-and-help.txt` 存有原文与 grep 计数 0；早先 `e1-reads-compare.txt` 中同一计数的标签误写为“saved/restored”）。边界：负对照只在 CLI 与动作契约层面；运行时连接器只有一份（`1.24.1-dev.1`），没有在 v1.24.0 连接器上复现 #448 的降级，但 F1 的库源报错与 #448 原文相同，可作为原始失败仍存在的现场证据。 |
| N1 | pass | 五项拒绝（`n1/n1-exits.txt`）均退出 1：改名不存在的页 → “Host did not confirm schematic page rename. No mutation was retried”（`hostAccepted:false`）；在不存在的原理图下建页 → “Failed to create schematic page (check schematicUuid)”；`--doc NoSuchPage-v125` → “no document named or with uuid”；空名字改名 → “--name is required”；`doc ready` 指向非活动文档 → “no navigation was attempted”。前后文档列表逐字节相同（`n1/n1-compare.txt` 的 `docs SAME`）。检查点列表多出两条（`n1/after-checkpoints.txt`）：到达宿主的前两项由写前钩子各记录一条 `kind: same`、`stored: 0` 的检查点，`bodySha256` 均为 `4a714fa3…`，即 P1 内容未变；这不是页面改动，按原样披露。 |
| L1 | pass | 检查点只覆盖原理图写入：候选的 `internal/app/checkpoint_auto.go` 在文档不是原理图时不记录，因此 F1 的 `pcb.component.delete`、`pcb.save` 与 F4 对 PCB1 的 `doc reload` 按设计没有检查点（`f4/f4-reload-pcb1.err` 为空），PCB1 的复原改由语义哈希证明。对测试页的 `doc reload` 记录了检查点 `20261206T140210457929000-449f`（full，1638 字节，`f4/f4-reload-testpage.json` 首行，该文件是命令行文本输出）。P1 的写入检查点（`l1/l1-checkpoints-final.txt`）：`page-new` 14:01:08、`page-rename` 14:01:35、`page-delete` 14:03:05、`doc reload` 14:03:14 与 14:04:04 都有记录，P1 的 `bodySha256` 每条都是 `4a714fa3…`，与 2026-12-03 的基点检查点 `20261203T120148395706000-1801` 相同。清理：`sch page-delete --page 877e631f43364ba8` 退出 0（`l1/l1-page-delete.json`）；`doc reload` P1 退出 0；新读文档列表为 PCB1、`LED 指示`、P1（`l1/l1-docs-after-reload.json`），与起点相同；PCB1 新读 dump 17 个器件、语义哈希 `23526a9fc8fcf39d…`、`footprintHoles=available`（`l1/l1-pcb1-dump-final.json`）。E1 的 v1.24.0 reload 之后再用一次被拒写入记录 P1（`l1/l1-final-probe.out`、`l1/l1-checkpoints-after-e1.txt`），`bodySha256` 仍为 `4a714fa3…`，文档列表不变（`l1/l1-docs-final.json`）。边界：`doc ready` 的 `componentSha256`（对宿主原始器件行的哈希）在 F4 时为 `8b1de071…`、清理并重载后为 `0db314d3…`，器件数都是 65；不改内容连续重载两次哈希不变，页面体哈希始终相同，差异来源没有定位，判断与测试页的增删有关但未证实。本版没有做检查点恢复。 |
| R1 | pass | DEV 运行时清单（`r1/r1-runtime-manifest.json`）：`version 1.24.1-dev.1`、`sourceRevision 813822144cd6…`、`sourceBranch dev`、`sourceDirty false`、`versionInjected true`、`bundleSha bcd87f2a…`；二进制 SHA256 `6ff5279f…`（`r1/r1-binary-sha256.txt`）与清单一致；`go version -m` 记 `vcs.revision=81382214…`、`vcs.modified=true`（`r1/r1-binary-vcs.txt`，构建副本注入版本号所致，与 `versionInjected` 对应）。`r1/r1-health.json`：daemon `v1.24.1-dev.1`（PID 5180，`lifecycle.mode=stdin`）、连接器 `1.24.1-dev.1`。快照元数据的 `sourceDirty false` 由 `scripts/build-local-snapshot.py` 固定写入（指固定修订快照），不是对构建副本的实测。M1 与现场运行时为同一源码修订；正式 v1.25.0 只在其上改版本号、Changelog 与本目录材料。 |
| E2E | not-run | 本版用户在被告知范围后回复“按这个范围发”；完整设计及其 DRC、保存重载、新回读延期至 follow-up，未执行，不能用本版定向用例补签通过。 |

## 失败与修复记录

- F3 第一次设想用切换工作台标签让编辑器进入 hidden，实测编辑器仍报告 visible；改为在同一连接内对照心跳可见性的实际变化，hidden 时的拒绝路径如实记为离线测试覆盖。
- 原始记录里 F3 的四个文件起初按“hidden”命名，与实际不符，已在生成 `SHA256SUMS` 前改名为 `*-after-home-tab*`、`*-while-home-tab*`、`f3-docs-after-rename.json`。
- L1 中一次 `sch list --json` 因参数不存在失败（`l1/l1-sch-list-a.json`、`l1-sch-list-b.json` 内容为 “unknown flag: --json”），改用 `doc ready` 对照；14:04:23 的被拒改名（`l1/l1-body-probe.out`，检查点 `-4bab`）是用来记录 P1 页面体哈希的探针。
- 现场没有出现命令失败需要修复代码的情况。

## 可追溯证据

本地 `artifacts/v1.25.0-logs/`（不入库）的 `SHA256SUMS` 覆盖目录下除它自身以外的全部 87 个文件，包括子目录 `m1/`、`f1/`、`f3/`、`f4/`、`n1/`、`l1/`、`e1/`（含下载的 v1.24.0 CLI 与 `checksums.txt`）、`r1/`。报告引用的主要文件（前 16 位）：

| 文件 | SHA256 |
| --- | --- |
| m1/m1-status.txt | 109cd6edd3f184f6 |
| m1/m1-go-test.json | d19cdcb35e219347 |
| m1/m1-npm-test.txt | a10e22d8a99041bf |
| f1/f1-holes-with-marks.json | 335cd7b95e3c8c1c |
| f1/f1-dump-with-marks.json | 4c2c867bff533801 |
| f1/f1-delete-marks.json | 92f4827e9efbc7ad |
| f1/f1-dump-after-delete.json | 691b49b8ddcc3fe7 |
| f2-page-new.json | b39b1cc59c7dc738 |
| f2-docs-after-new.json | 7e991963e49dc339 |
| f3-rename-while-home-tab.json | 0ba2f63780ea19c1 |
| f3-visibility-poll-after-home-tab.txt | 590fb294a6bdc422 |
| f3-docs-after-rename.json | 5686b3c7578b53d6 |
| f3/f3-toolkit-install-receipt.json | 67f1fca34e0bd16c |
| f3/f3-health-now.json | dc0e0da4328d9517 |
| f4/f4-reload-pcb1.json | b3b9150a9a36cb7a |
| f4/f4-ready-p1.json | d3d15727e19f16ca |
| f4/f4-reload-testpage.json | 7b7b4d0aaaa55d8f |
| f4/f4-ready-pcb1-mismatch.txt | 9d6972b057074310 |
| e1/e1-v124-sha-check.txt | b61796fd87272440 |
| e1/e1-reads-compare.txt | 35e03f22504dd6e3 |
| e1/e1-v124-ready-p1.json | 37186632eb6875d0 |
| e1/e1-cand-ready-p1.json | 8868ca0a48decae8 |
| e1/e1-v124-reload-p1.json | 088e15c636d81cf6 |
| e1/e1-v124-version-and-help.txt | ce198cf7c4bdb31f |
| n1/n1-exits.txt | d13dcd1ac86f7b70 |
| n1/n1-compare.txt | 81cbeb05851b3a84 |
| l1/l1-page-delete.json | 515ec25d412e7ffd |
| l1/l1-docs-after-reload.json | d8a9f99103f1b115 |
| l1/l1-pcb1-dump-final.json | eec50608fa291701 |
| l1/l1-checkpoints-final.txt | 5e46ac491897fe9e |
| l1/l1-final-probe.out | 18e05b8be069c03a |
| l1/l1-checkpoints-after-e1.txt | 65fdaabae6b5cbcc |
| r1/r1-runtime-manifest.json | c2944079cc347bd8 |
| r1/r1-binary-sha256.txt | 39c0be213e608cc9 |
| r1/r1-binary-vcs.txt | 382a9c795025a338 |
| r1/r1-health.json | aad1510783f6e92c |

## 现场回读

- F1：Mark 点放置后与删除后各做一次 `pcb dump --include-copper`；删除后语义哈希与放置前相同，`pcb.save` 后由 L1 的重载新读再次确认 PCB1 为 `23526a9f…`。
- F2：新页的保存由针对该页的 `doc reload` 证实（重开后仍在），活动文档由独立的 `doc ls` 回读。
- F3：页名来自改名之后的 `doc ls` 新读，不取命令的即时返回。
- F4：读取记录取自命令自身的 JSON 输出。
- L1：测试页删除后 `doc reload` P1，再新读文档列表、PCB1 dump 与 P1 页面体哈希，均与起点一致。
- 收尾状态：ceshi 为 PCB1、`LED 指示`、P1 三个文档，活动文档 P1；PCB1 17 个器件、语义哈希 `23526a9f…`；P1 页面体哈希 `4a714fa3…`；测试页与两个 Mark 点已删除。

## 独立复核

独立 Agent（与执行者不同的子 Agent，只读：只读文件、解析与哈希、只读 git 查询，不接触 daemon、编辑器和网络）对照原始记录复核本报告、基准与用例。

- 第一轮：`fail`。没有发现数字算错或与记录矛盾的判定；四处阻断都是披露或依据问题：L1 写“每次写入有检查点”，但 PCB 写入按设计不记录检查点，报告没有说明；R1 的“`serve-owned`、父进程为 DEV”在记录里找不到；E1 的 v1.24.0 `--version`、两条命令的退出码与 `page-new --help` 的 grep 内容没有对应记录；F3 的“工作台选中首页”没有回读。另有若干非阻断备注（F1 的 `device`/`hole` 实为字段缺失、删除回执不含 id、`pcb.save` 回执未存档、F4 退出码未存档、未引用的失败记录、`sourceDirty` 为脚本常量等）。
- 修正：L1 判据与报告收窄为原理图写入并说明 PCB 写入无检查点、补上测试页检查点 `-449f`；R1 改为记录中的 `lifecycle.mode=stdin` 并说明 `sourceDirty` 的来源；E1 补一份离线记录 `e1/e1-v124-version-and-help.txt`（v1.24.0 `--version` 与 `page-new --help` 原文，未连接 daemon），两条命令改写为输出字段、注明退出码未存档；F3 改为 `tabs:show` 返回 `null`、未回读选中状态；非阻断备注逐条写进对应行；重算覆盖 87 个文件的 `SHA256SUMS`。
- 第二轮：`pass`，无阻断项。复核者重算了 `shasum -c SHA256SUMS`（87/87）与报告哈希表 36 行，读了新增的离线记录，逐行对照了 F3、E1、L1、R1 的修改，并沿用第一轮对 M1/F1/F2/F4/N1/L1/R1 计数、哈希与时间的重算。它提示 L1 判据是在现场执行后收窄的（原因已在本节披露），E1 里“早先标签误写”一句无法核实、只作说明接受。
- 复核者明确没有核实、只作为披露接受的陈述：用户的范围回复、Mark 点由人工放置、v1.24.0 `checksums.txt` 的来源（复核时不联网）、F3 记录改名发生在生成 `SHA256SUMS` 之前、M1 在干净检出上运行、离线记录生成时未连接 daemon，以及只有离线测试覆盖的各条边界路径。
