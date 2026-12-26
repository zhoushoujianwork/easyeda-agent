# v1.24.0 定向验收报告

源码候选 `f6e6e81bc86993c1dbe1ef447f0d69695489dc0f`；现场宿主 EdaDesk DEV（`127.0.0.1:60833`）、EasyEDA Pro 4.1.117。
范围与起点见 [baseline.md](baseline.md)，用例见 [test-cases.md](test-cases.md)。原始记录在本地忽略的 `artifacts/v1.24.0-logs/`，SHA256 见“可追溯证据”。

## 用例结果

| ID | 结果 | 实际证据与边界 |
| --- | --- | --- |
| M1 | pass | 最终候选 `f6e6e81b` 的主检出（`m1-revision.txt`）：`go vet ./...` 退出 0（日志为空）；`go test -json ./...` 退出 0，6564 个测试 pass、1 个 skip（`TestModifyPatchWindowsPowerShell51`，平台限定）、0 失败；连接器 `npm test` 1470 pass / 0 fail；`tsc --noEmit` 退出 0；`make agent-check`、`skill-check`、`release-script-test` 退出 0（`m1-status.txt`）。此前在 `8a356d4d` 上的同一套检查也全部通过（6563 pass，记录在 `m1-8a356d4d/`）。 |
| S1 | pass | 运行时 `1.22.0-dev.41`（`sourceRevision 8a356d4d`）。P1 由检查点 `…073722…-3739` 恢复到带直连导线的状态（14 根导线；恢复回执 `verified=true`、`written=true`、`difference` 为空，但带“Snapshot restore was not confirmed”警告，`persistenceVerified=false`，所以起点以随后的独立回读 `s1-connectivity-before.json` 为准），并撤销了 U2 组的登记（此步没有留下单独记录，可由规划里 13 件在自动组 `auto_U2` 佐证）。规划 `s1-plan.json`：pass、页面版本 `056dca9e2f31`、无 `applyRefusal`、`decoupled` 为 BOOT0/NRST/OSC_IN/OSC_OUT，两个区 349×342 与 990×382（后者是自动组）。落地退出 0（检查点 `…111735…-b6b0`）：清扫 24 个图元，17 件落位，内核对账“网表逐引脚一致、无新增 bridge（17 移动 / 0 no-op）”，断言②“47 只曾连接 pin 全部仍连接且网名一致”，断言③实测框 340×334 / 984×377。独立回读（`s1-compare.txt`）：落地前后 47 只引脚的网络逐一相同；登记 U2 组，两个组 `labelJoined=true`；`sch check` 只剩 35 个未用引脚悬空与图签未填，没有 peripheral-not-direct 与 marker-overlap。边界：本用例在修复 PR #442 之前的修订上运行，该修复只改落地复判对短接符的处理，本页没有短接符。 |
| S2 | pass | 第一次运行（运行时 dev.41）在落地中途被另一会话更换 DEV 工具包、重启 daemon 打断：导线已清扫、重连时连接器断开，命令退出 1（第一次运行的规划与落地输出已被重跑的同名文件覆盖，只留下恢复回执 `s2-interrupted-restore.txt` 与恢复后的回读 `s2-after-restore-connectivity.json`；过程见“失败与修复记录”）。用 S2 布置测试对象之前的检查点 `…111910…-d32d` 恢复（回执同样带未确认持久化的警告，以回读为准）并核对后重跑，运行时 `1.23.1-dev.1`（同为 `sourceRevision 8a356d4d`）：规划 `decoupled` 为 `U2_2_2`（`generated`，引脚 U2:2、U2:3）；落地退出 0（检查点 `…112939…-16f3`），断言③通过。回读（`s2-compare.txt`）：只有 U2.2、U2.3 两只引脚变化，从宿主自动名 `$1N477` 变为 `U2_2_2`；全工程网表 `U2_2` 1 只引脚、`U2_2_2` 2 只引脚。删除测试对象后引脚网络与 S1 落地后一致。边界：占用名字的 `U2_2` 在同一页；“名字在另一页”只有单元测试。 |
| F1 | pass | 候选 CLI 为修复提交 `6293cccb`（源码树与 `f6e6e81b` 相同），daemon 与连接器为 `1.23.1-dev.1`。① P1 留在原位：规划 `ties` 为 U2_2 与 U2_3、`why` “随所在的组摆放后整页排不下”；落地退出 0（检查点 `…113745…-bc37`），“短接符:1 个保持连接(0 个随区摆放,接回 2 端)”，断言③实测框 984×377 / 规划框 990×382；回读（`s3a-compare.txt`）49 只引脚连通分组与落地前一致，U2.2、U2.3 从 `$1N628` 变为同在 `U2_2`。② `LED 指示` 页随区摆放：规划 `ties` 带 `part: SHORT1`，区成员 LED1、R3、SHORT1；落地退出 0（检查点 `…113920…-dcc3`），“1 个随区摆放,接回 2 端”，实测框 235×248 / 规划框 245×258；回读（`s3b-compare.txt`）4 只引脚网络逐一相同，短接符在 (150,615)、两端端口 TB 与 IO2，`sch check` 无发现。本用例前两次尝试未通过，见“失败与修复记录”。边界：旋转过的短接符没有现场样本。 |
| F2 | pass | PCB1，EasyEDA 4.1.117。叠层：`pcb stackup set --layers 4 --plane 15` 退出 0，`modified` 的 `outcome=verified`、`actual.type=PLANE`，`layerTypeChangeSupport.status=supported`；`show` 回读 Inner1 为 PLANE；`--signal 15` 后 `verified`/SIGNAL，`--layers 2` 后层表与起点相同（`c3-*.txt`）。过孔：`pcb via --hole 12.01 --diameter 24.0199` 后精确回读 12.01/24.0199；`pcb track-lock --net GND` 返回 `verified=true`、`geometryChanged=[]`；保存后第一次 `doc reload` 退出 1（“pcb data did not settle”，如实报告），第二次退出 0；重载后精确回读仍为 12.01/24.0199、`locked=true`；解锁后尺寸不变（`c4-*.txt`）。封装定位孔：`pcb dump --include-copper` 的 `availability.footprintHoles=available`。删除过孔并保存后的 dump（`c4-dump-final.json`，在 `doc reload` 之后）语义哈希 `23526a9f…` 与放过孔之前的 dump（`c5-dump.json`）相同（`c4-final.txt`）。边界：本机宿主支持改层类型，#402 的“宿主拒绝”路径没有现场样本；`c5-dump.json` 取在叠层还原之后、重载之前（带 `staleRisk` 提示），叠层是否还原由 `c3-show-before.txt` 与 `c3-show-final.txt` 的层表相同证明；dump 没有返回任何孔（17 个器件都没有 `footprintHoles` 字段），孔坐标换算只有离线夹具测试（`c5-summary.txt`）；本行的“退出 0/1”取自记录里的 `ok` 字段与报错文本，没有单独保存退出码。 |
| F3 | pass | `LED 指示` 页。放置旋转角：`sch place --rotation 90` 与 `270` 的回执均为 `ok:true`、没有 `notApplied`，并都带 `rotationCorrected`：请求 90 时宿主创建后实际存成 270、改写后为 90（`{"createdAs":270,"requested":90,"writtenAs":90}`），请求 270 时创建后为 90、改写后为 270（`c2-place-rot90.txt`、`c2-place-rot270.txt`）。即本机宿主创建时把旋转角存反，#423 的改正路径现场执行了两次并生效；独立回读存储的旋转角分别为 90 与 270，两件的引脚位置互为对调（`c2-readback.txt`）；测试件已删除。页面重命名：`sch page-new` 新建 P3（此时同一原理图已打开多页）；编辑器在后台时 `sch page-rename` 退出 1，原因 `host-refused-while-editor-hidden`，说明未重试、页面名字不变，回读仍为 P3（`c1-page-rename.txt`）；把编辑器切到前台后重命名退出 0，回读名字为 AccRename（`c1-page-rename-foreground.txt`、`c1-docs-after-rename.json`）；测试页已删除。边界：#423 的“改不正时列入 `notApplied` 并非零退出”路径没有现场样本；#421 报告的“两页已打开时被拒绝”在本机复现不出（前台下重命名成功），该拒绝路径只有离线测试。 |
| E1 | pass | v1.23.0 正式 CLI（SHA256 `595f49e1…`，与 v1.23.0 Release 记录一致）。`e1-negative-control.txt`：v1.23.0 对 `sch zone-arrange --auto-group`（带或不带 `--decouple-wires`）退出 1“unknown flag: --auto-group”，`sch group join` 退出 1“unknown flag: --group”，`pcb via-modify --help` 落回 `pcb` 的总帮助（没有该子命令）；候选有 `sch group join`、`pcb via-modify` 的帮助。复核后补的只读记录 `e1b-supplement.txt`（P1，S1 落地后的状态）：v1.23.0 单独带 `--decouple-wires` 退出 1“unknown flag: --decouple-wires”；不带新开关的 `sch zone-arrange --json` 两者都退出 0，v1.23.0 的输出顶层只有 arrange/keepout/sheet/verdict/zones（没有 `schema`、`pageSemanticSha256`、`wireRead`、`validation` 字段，verdict 为 blocked），候选 verdict 为 pass。候选“能给出带 `decoupled` 的方案”的证据是 F1 的 `s3a-plan.json`、`s3b-plan.json`（由候选 CLI `6293cccb` 生成，分别带 2 条 `decoupled`）以及 S1 的 `s1-plan.json`（由 `8a356d4d` 的运行时 CLI 生成，4 条）；E1 自己的记录取自 S1 落地后的 P1，页上已没有直连导线，`decoupled` 字段按 `omitempty` 不出现。边界：两个版本在不带新开关时 verdict 不同（blocked / pass），没有进一步定位是哪项改动造成的。 |
| N1 | pass | 候选 `6293cccb`，P1（`n1-refusals.txt`）：带自动组的方案不带 `--auto-group` 落地 → 退出 1“--plan 含自动分组 … 未改动画布”；再不带 `--decouple-wires` → 退出 1“--plan 把直连线改成了网络端口 … 未改动画布”；页面变化后按旧方案落地 → 退出 1“页面在固定位置之后被改动过(056dca9e2f31 ≠ 当前 d83c9e8844df)”；`--groups` 不带 `--auto-group`、`--plan` 不带 `--apply`、`sch group join --by solder` 均退出 1 并说明原因。六次调用前后页面版本同为 `d83c9e88…`，检查点数量同为 212，分组登记不变。 |
| L1 | pass | S1、S2、F1 的落地与测试对象的每次写入都有自动检查点（各用例所列编号；`LED 指示` 页在本次 F1②/F3 期间共 13 个，第一个是 `…113857…-d4c9`；同一天更早还有开发期试验留下的 13 个，不属于本次验收）。`LED 指示` 页用第一个检查点恢复（先 `--dry-run` 退出 0，再恢复，`verified=true`、`written=true`，撤销点 `…114442…-4882`），保存、`doc reload` 后新回读只有图框、导线 0 根（`l1-led-after.txt`）。S2 被打断的落地用检查点恢复后，47 只引脚的网络与 S1 落地后一致（撤销点 `…112100…-f09d`）。P1 保存、`doc reload` 后新回读 47 只引脚的网络与 `s1-connectivity-before.json` 逐一相同（`l1-p1-compare.txt`）；S1 落地不改变引脚网络，所以这说明的是重载后连接没有丢，P1 的画法仍是 S1 落地后的端口形式，不是回到了直连状态。 |
| R1 | pass | 运行时一：`1.22.0-dev.41`，快照 `sourceRevision 8a356d4d…`、`sourceDirty false`、`sourceBranch dev`（`r1-snapshot.txt`），二进制 SHA256 `bef0a15e…` 与 `r1-active.txt` 一致，用于 S1。运行时二：`1.23.1-dev.1`，由另一会话安装，快照同为 `sourceRevision 8a356d4d…`、`sourceDirty false`（`r1-runtime2-manifest.json`），二进制 SHA256 `7134a9fa…`，daemon 与连接器在 `r1-runtime2-health.json` 均为该版本，用于其余现场用例；执行者曾尝试把运行时换回 dev.41，DEV 以“不自动降级”拒绝（没有留下记录）；`r1-binary-path.txt` 是换运行时之后才写的，指向运行时二，与同批的 `r1-binary-sha256.txt`（运行时一）不是一对。两份快照的二进制都是 `vcs.modified=true`，快照元数据同时记 `sourceDirty false` 与 `versionInjected true`，推断是构建时注入版本号所致。F1、F2、F3、E1、N1、L1 用的候选 CLI 由修复提交 `6293cccb` 构建（`r1-candidate2-revision.txt`，在关联工作树里构建，二进制不带 vcs 信息）；`git rev-parse f6e6e81b^{tree}` 与 `6293cccb^{tree}` 相同。`git diff --stat 8a356d4d f6e6e81b` 只有 `internal/app` 下三个文件（落地复判 +1 行、`sch_zone_arrange_ties.go` +65 行及其测试 +34 行），`extension/` 与 `internal/daemon/` 没有变化。daemon 与 CLI 是同一个 Go 二进制，所以现场的运行时二进制不是最终候选的逐字节构建，带修复的只有候选 CLI；F2、F3 记录里的窗口 `6ad740bc…` 是连接器重连后的新窗口，没有另存当时的 health。 |
| E2E | not-run | 本版用户在被告知范围后选择“定向验收，完整设计端到端延期”；完整设计及其 DRC、保存重载、新回读延期至 follow-up，未执行，不能用本版定向用例补签通过。 |

## 失败与修复记录

- S2 第一次落地被打断（以下数字来自当时的终端输出，原始文件已被重跑覆盖）：2026-12-03 11:19（UTC）落地进行到“清扫 97 个图元、移动 3 件”后，另一会话向 DEV 安装了 `1.23.1-dev.1` 并重启 daemon，连接器断开，重连与恢复段都失败，命令退出 1，页面停在导线已清、未接回的状态。用落地前的检查点恢复、保存并回读核对后，在新运行时上重跑通过。
- F1 ① 第一次尝试无效：测试导线创建时返回 `SCHEMATIC_GEOMETRY_INVALID`（当时的终端输出，没有存成文件），页上只有一个没接线的短接符，方案里没有 `ties` 也没有 `decoupled`；落地后断言③报红（U2 区实测框 984×400 / 规划框 990×382）。
- F1 ① 第二次尝试暴露缺陷：短接符接好线后规划与落地的电气结果正确（连通分组一致），但断言③仍报红（U2 区实测框 978×402 / 规划框 990×382；当时命令退出 1，两次失败尝试都没有单独保存退出码文件）。原因是留在原位的短接符和它的端口被算进了旁边区的实测框。PR #442 修复（落地复判前剔除未随区摆放的短接符及只挂在它身上的导线和标记），用修复提交构建的 CLI 重跑通过。两次失败的记录保留为 `s3a-attempt1-*`、`s3a-attempt2-*`。
- F2 第一次 `doc reload` 报“pcb data did not settle”并退出 1，数秒后重试成功；加锁过孔的尺寸在重载后的回读里不变。
- F3 的页面重命名在编辑器后台时被拒绝，这是宿主的已知行为，命令如实报告；切到前台后成功。

## 可追溯证据

本地 `artifacts/v1.24.0-logs/`（不入库）的 `SHA256SUMS` 覆盖目录下除它自身以外的全部 150 个文件，包括子目录 `m1-8a356d4d/`、候选 CLI `candidate-easyeda` 与 v1.23.0 CLI `e1-easyeda-v1.23.0`。报告引用的主要文件（前 16 位）：

| 文件 | SHA256 |
| --- | --- |
| m1-status.txt | 60f879c95643fcc2 |
| m1-go-test.json | 548e5bc5a99f18fe |
| m1-npm-test.txt | 767c38c69218bc7c |
| s1-plan.json | 33b766226b95b79c |
| s1-apply.out | ffe315862ca3500d |
| s1-compare.txt | 4df402abd03da22c |
| s2-plan.json | eb169f93eb86f62a |
| s2-apply.out | 569d0afd652f9019 |
| s2-compare.txt | 84da5b0cffc1b099 |
| s3a-plan.json | 609e3c6b786f297d |
| s3a-apply.out | 878542243d6c6029 |
| s3a-compare.txt | 8bea35339f61c3d6 |
| s3a-attempt2-apply.out | e6a6e53a34cf6203 |
| s3b-plan.json | 10765654879c0cee |
| s3b-apply.out | 6ab9a8d8a7c0556c |
| s3b-compare.txt | 98a68ac8a9631883 |
| c1-page-rename.txt | 8a9775363cf45bc3 |
| c1-page-rename-foreground.txt | 8787d0b39b214e09 |
| c2-readback.txt | aa9d89cca3cd31c2 |
| c3-set-4-plane15.txt | 3e0ef84dff632777 |
| c4-via-list-locked-reloaded.txt | 71b7547c2014655c |
| c4-final.txt | 6a63edb21511561c |
| c5-summary.txt | d455858616e2086e |
| e1-negative-control.txt | 2dd6ace83eac5a88 |
| n1-refusals.txt | 5fb13b0dff0671f0 |
| l1-led-after.txt | e45055b63f433421 |
| l1-p1-compare.txt | 1ce35c5319ea98ff |
| r1-snapshot.txt | 1400feccdb7dce27 |
| r1-runtime2-manifest.json | 2237a0a24c53a35f |
| e1b-supplement.txt | 9d90f2e66680cbae |
| c2-place-rot90.txt | 93bc818416dc34f2 |
| c2-place-rot270.txt | 73a649d33c1635c4 |

## 现场回读

- S1：落地前后各读一次 `sch connectivity`，47 只引脚的网络逐一相同；落地后 `sch group list` 与工作流状态显示两个组、均 `labelJoined`；`sch check` 2 条发现都与布局无关。
- S2：落地前后各有 50 只已连接引脚；落地后 U2.2、U2.3 同在 `U2_2_2`，其余 48 只（原有 47 只加上占名用的 U2.4）不变；`sch nets --all` 显示 `U2_2` 与 `U2_2_2` 是两个网络。
- F1：两页落地后的连通分组（P1）与引脚网络（`LED 指示`）都与落地前一致。
- F2：叠层、过孔的每一步都有写后回读；过孔在保存与 `doc reload` 后再次精确回读；PCB1 最终语义哈希 `23526a9f…` 与放过孔之前的 dump 相同，叠层层表与改动前相同。
- F3：放置后的旋转角、重命名后的页面名字都来自新的回读，不取命令的即时返回。
- L1：`LED 指示` 页与 P1 都在保存、`doc reload` 之后新读，分别为空页与 47 只引脚网络一致。
- 收尾状态：P1 停在 S1 落地后的状态（已保存，登记 g1、g2 两个组）；`LED 指示` 页恢复为空页并撤销了块登记的组；PCB1 的层表与语义哈希同上；另一会话的 P2 页未动。

## 独立复核

独立 Agent（与执行者不同的子 Agent，只读：只读文件、解析与哈希、只读 git 查询，不接触 daemon、编辑器和网络）对照原始记录复核本报告、基准与用例。

- 第一轮：`fail`。四处阻断：F3 把放置旋转角写反了（记录显示宿主创建时存反、#423 的改正路径现场执行两次并生效，报告却写“没有 `rotationCorrected`”）；E1 有两句没有记录支撑（候选在 E1 的页面上并不输出 `decoupled`，候选不带新开关的运行、v1.23.0 单独带 `--decouple-wires` 的运行都没有记录）；“现场回读”里 S2 的引脚数写错（应为 50 只中 48 只不变）；`SHA256SUMS` 没有覆盖全部原始文件。另有十余条非阻断备注（恢复回执带未确认持久化的警告、若干陈述没有留下记录、F2 基准 dump 的时点等）。
- 修正：按记录重写 F3 与 E1，补三份只读记录（`e1b-*`），更正引脚数，重新生成覆盖全部 150 个文件的 `SHA256SUMS`，把非阻断备注逐条写进对应行。
- 第二轮：`pass`，无阻断项。复核者重算了 `shasum -c SHA256SUMS`（150/150）、报告哈希表 32 行、三份 `e1b-*` 记录的字段，并沿用第一轮对 M1 计数、全部引脚网络比对、方案 JSON、落地输出、N1、L1、F2、F3、R1 与 git 树相等（`d474e694…`）的重算。它判断 E1 里两个版本不带新开关时 blocked / pass 的差异不影响任何结论。
- 第二轮之后本报告只按复核者的非阻断备注改了三处措辞（E1 引用的方案文件与字段举例、F2 与收尾状态里“与起点相同”的说法），并写入本节；没有改动任何用例结论或数字。
- 复核者明确没有核实、只作为披露接受的陈述：S2 第一次运行的数字、F1 第一次尝试的 `SCHEMATIC_GEOMETRY_INVALID`、F1 第二次尝试的退出码、DEV 拒绝降级、若干命令的退出码（记录里只有 `ok` 字段与报错文本）。
