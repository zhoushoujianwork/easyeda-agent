# v1.26.0 定向验收报告

源码候选 `febdf9089bd3b55476697078ef8420aebd99cae5`；现场宿主为 EdaDesk DEV（`127.0.0.1:60833`），EasyEDA Pro 4.1.128，工具包 `1.26.0-dev.1`。
范围与起点见 [baseline.md](baseline.md)，用例见 [test-cases.md](test-cases.md)。原始记录在本地被 git 忽略的 `artifacts/v1.26.0-logs/` 下，共 82 个文件，SHA256 见“可追溯证据”。
现场时间：2026-12-13 06:52–07:14（UTC，工具包安装 06:52:36 至 N1 结束 07:14:05）。负对照记录取自 2026-12-12 08:26–08:33（UTC）。

保存与重载的证据来自 daemon 审计日志中 DEV 窗口 `86150e51…` 的摘录（`audit/audit-dev-window-0640-0720.jsonl`，按 06:40–07:20 窗口截取，实际记录为 06:53:03–07:14:05，共 1067 条），时间线见 `audit/audit-mutation-timeline.txt`。命令行 `pcb save`、`doc reload` 当时的输出没有另存文件；审计日志按 action 记录了 `pcb.save`、`document.close`、`document.open` 的时间、`ok` 和发起命令。

## 用例结果

| ID | 结果 | 实际证据与边界 |
| --- | --- | --- |
| M1 | pass | 候选 `febdf908` 的主工作树，0 个未提交文件（`m1/m1-status.txt`）。<br>• `bin/easyeda` 为 `easyeda-agent v1.25.2-51-gfebdf908`，SHA256 `1d38d182…`，`go version -m` 显示 `vcs.revision=febdf908…`、`vcs.modified=false`（`m1/m1-build-identity.txt`）。<br>• `make skill-check agent-check`：Skill 包 192 个文件，`test_agent_skills` 13 个用例 OK（`m1/m1-skill-agent-check.log`）。<br>• `go test ./... -count=1`：17 个包 ok，0 个 FAIL（`m1/m1-go-test.log`）。<br>• 连接器 `npm test`：1488 pass / 0 fail（`m1/m1-extension-npm-test.log`）。<br>• `mcp` 的 `npm test`（设置 `EASYEDA_BIN`）：12 pass / 0 fail，退出码 0（`m1/m1-mcp-npm-test.log`、`.exit`）。<br>各命令的退出码 0 由执行者汇总在 `m1-status.txt`。 |
| F1 | pass | 起点逐网颜色见 `netcolor-before-all.txt`：GND、SW、SYS、BAT 为 `#0080FF`，5V、VBUS、CC1 为 `#FF8000`，其余 19 个网为 `null`。<br>• power：`--role power --dry-run` 只选中 5V、VBUS（`netcolor-power-dryrun.json`）。06:53:42 写入 `#E00000`，两网都 `verified:true`、actual r=0.878（`netcolor-power-write.json`）。随后审计日志记有 06:53:42.489 `pcb.save`，06:53:43 `doc reload` 的 `pcb.save` / `document.close` / `document.open`，全部 ok。重载后 06:53:50 的三次 `dryRun:true` 回读：5V、VBUS 的 before 为 r=0.878（`#E00000`），CC1 仍是 `#FF8000`；06:53:58 恢复写入（`netcolor-restore.log`）读到的 before 同样是 r=0.878。这说明重载后新颜色仍在，未选中的 CC1 没有变化。<br>• gnd：只选中 GND；写入 `#00A000`（g=0.627）后 `verified:true`（`netcolor-gnd-write.json`），再按 `#0080FF` 恢复，`verified:true`。<br>• 未设色网络：CC2 的 before 为 `null`，写入 `#123456` 后 `verified:true`（`netcolor-cc2-write.json`）；`--color default` 后 actual 为 `null`、`verified:true`（`netcolor-cc2-default.json`）。<br>• 收尾：审计记有 06:54:04 的 `pcb save` 和 `doc reload`（close/open ok）。之后 06:54:07–08 逐网回读 26 个网，`netcolor-after-all.txt` 与起点字节相同（`6d26f800…`）。<br>边界：06:53:50 的回读值只在审计 jsonl 的响应里，没有单独另存文件；按 hex 写回时，宿主内部存储格式可能与原值不同，但归一化回读一致；角色分类器没有把 SYS、BAT 归为 power，本次未评估。 |
| F2 | pass | • tidy 提交：在右侧空白区（x≈1300–1400，y≈500–760 mil）放入 RTEST1 `7bb2dec23583e704`（1345,600）和 RTEST2 `7592f46e81999b65`（1352,606），器件为 0402 C25879，无网络；用 `lines.json`、`vias.json`、`pcb-list-bbox.json` 核对过该区域没有走线、过孔和器件包络。<br>　lint 报两者重叠 49.3×15.3 mil（`lint-planted.json`）。`--fixed` 列出原 42 件后 dry-run，只移动这两件（`tidy-dryrun.json`）。<br>　`--apply --allow-routed` 返回 `ok:true`、`applied:2`、check 6→6，没有回滚字段（`tidy-apply.json`）；审计记有 06:55:12 两次 `pcb.component.modify`。<br>　随后审计记有 06:55:20 `pcb save` 和 `doc reload`（close/open ok）。06:55:23 新回读 RTEST1 在 (1360,560)、RTEST2 在 (1360,650)，原 42 件 0 差异（`pcb-list-after-tidy.json`）；lint 的 overlaps、shorts、off-board 均为空（`lint-after-tidy.json`）。<br>• MCP：06:55:30 用 `pcb modify` 把 RTEST2 移到 (1367,566)，与 RTEST1 (1360,560) 重新重叠（审计有记录，命令输出未另存）。stdio 客户端连接主工作树（干净的 `febdf908`）里的 `mcp/src/server.mjs`，`listTools` 返回 15 个工具，含三个新工具。`easyeda_pcb_layout_lint` 返回实时报告（44 件、1 处重叠，CLI code 1 原样带回；`mcp-lint.txt` 只截取了前 3286 字节）；`easyeda_pcb_tidy` dry-run 的 `source:live`，只移动两个测试件（`mcp-tidy-dryrun.txt`）。<br>• 内置 agent：Desk 会话 `521d026e…`（Auto，provider codex，模型显示为“6.2 Sol 中”，06:56–06:59 UTC，`agent-tidy-chat-state.json`）。<br>　1. agent 先读 `pcb-layout` Skill 和 tidy 帮助，dry-run 得到方案。<br>　2. 第一次 apply：check 6→7，`rolledBack:true`，restored 2。<br>　3. 改为只移动 RTEST2 后 apply 成功：check 6→6，RTEST2 移到 (1365,650)。<br>　4. 之后 `pcb save` 返回 `saved:true`，`doc reload` 为 passed，`layout-lint` exit 0、0 overlap（审计在 06:59:05–14 也有对应的 save、close、open）。<br>　会话共 6 次工具失败：`doc current` 是未知命令；`doc list --json` 是未知参数；有重叠时 layout-lint 两次按设计 exit 1；第一次 apply 被回滚；Codex MCP 传输有一次 `ToolListChanged` 错误，重试后成功。审计另记有一次 `pcb.save` `PRECONDITION_REFUSED`（06:58:54），来源不明（没有 command 和 clientId），推断为 Desk 自动保存，不是 agent 发起的命令。<br>边界：`easyeda_pcb_autoroute` 没有现场调用；agent 的提示词指定了只移动测试件；MCP server 取自源码检出，不是 runtime bundle 内的副本。 |
| E1 | pass | 负对照的原始记录在 `e1/`，来自 2026-12-12 同一 DEV 槽位、同一 ceshi 工程和 PCB1；当时的宿主构建为 edadesk `c688817`，窗口 `f6872b03…`，工具包为 `1.25.3-dev.7`（源码 `9cd55a52`，不含 #483）。<br>• `e1-netcolor-dryrun.json`：`--role power --dry-run` 的 5V、VBUS 都返回 `INVALID_STATE: Network color is unavailable or does not use the supported normalized RGBA schema`；GND、BAT 也是同样的错误（见 `e1-20261212-report.md` §6）。本候选在同一工程上 26 个网全部读取成功（F1）。<br>• `e1-tidy-apply.json`：当时在已布线板上执行 `--apply --allow-routed`，19 处移动后 check 7→40，`rolledBack:true`，restored 19。回滚后与起点相比只有人工放置的 LED3 不同（`e1-pcb-list-after-tidy-rollback.json`），成功提交路径没有验证到；本候选在 F2 中验证通过。<br>边界：负对照用的是前一天的原始记录，没有把旧连接器装回本候选环境复跑。 |
| L1 | pass | 07:00:13 `pcb delete --ids 7bb2dec23583e704,7592f46e81999b65` 返回 `deleted:true`（`delete-rtest.json`）。审计随后记有 07:00:13 `pcb save`，07:00:14 `doc reload`（close/open ok）。重载后与起点比较：<br>• 器件 42 件、0 差异、没有多余件（`pcb-list-final.json` 对 `pcb-list-before.json`）<br>• layout-lint 文件与起点字节相同（`4b871753…`）<br>• `pcb check` 文件与起点字节相同（`a711195e…`，70 项：0 errors / 45 warnings / 25 infos）<br>• DRC passed / 0（`drc-final.json`）<br>• 铺铜 2 块、371 段走线、46 个过孔：去掉时间戳后逐条相同（`pour-*`、`lines*`、`vias*`）<br>• 07:00:26–27 逐网回读 26 个网络，颜色与起点相同（`netcolor-final-all.txt`） |
| N1 | pass | 5 个拒绝命令都退出 1，命令行见 `n1/n1-commands.txt`，输出和退出码见 `n1/*.out`、`n1/*.exit`：<br>• 已布线板上 `pcb tidy --apply` 不带 `--allow-routed`：拒绝，提示板上已有 371 段走线，移动器件会断线<br>• net-color 指定不存在的网 `NO_SUCH_NET_V126`：`INVALID_STATE`，提示该网颜色不可用<br>• `--color red`：提示必须是 `#RRGGBB` 或 `default`<br>• `--role signal`：提示 role 只能是 power 或 gnd<br>• 同时给 `--net` 和 `--role`：提示只能给其中一个<br>审计在 07:14 这段时间没有 `pcb.component.modify` 或 `pcb.save`，只有一次失败的 `pcb.net.color.set`（`INVALID_STATE`）和之后的只读回读。执行前后器件列表完全相同（`n1/n1-list-before.json`、`n1-list-after.json`），GND、5V、CC2 的颜色与起点一致（`n1/n1-colors-after.txt`）。<br>回退：F2 中 agent 第一次 apply 时 check 6→7，被自动回滚，审计 06:58:11 的两次移动与 06:58:12 按原位置 (1367,566)、(1360,560) 写回，证明回滚后位置与回滚前一致；E1 记录中 check 7→40 的回滚经逐件对比，除人工放置的 LED3 外完全复原。 |
| R1 | pass | • 快照：由 `scripts/build-local-snapshot.py --version 1.26.0-dev.1 --revision febdf908…` 构建，`local-dev.json` 记 `sourceRevision febdf908…`、`sourceDirty:false`；三个文件的 SHA256 见 `r1/r1-snapshot-local-dev-and-sha256.txt`。<br>• 安装：回执为 `action: upgraded`、`aligned: true`（`toolkit-install.json`）。<br>• 运行时：`r1/r1-runtime-manifest.json` 的 bundleSha 为 `3dcc308c…`，`sourceDirty:false`；`r1/r1-active.json` 指向该 bundle。运行时目录下 `easyeda_darwin_arm64` 的 SHA256 `a4a2b4d0…`、`.eext` 的 `a20c80d1…`、`skills.tar.gz` 的 `c87db83f…`，与快照一致（`r1/r1-runtime-sha256.txt`）。<br>• health：daemon `v1.26.0-dev.1`（PID 15676），edadesk 窗口 `86150e51…` 的连接器为 `1.26.0-dev.1`。<br>• 起点备份：epro2 共 4,467,629 字节，SHA256 `98b6dbaf…`，zip 校验通过（`r1/r1-ceshi-backup.txt`）。 |
| E2E | not-run | 用户批准的范围是定向现场验收加全量自动测试，完整设计 E2E 延期到 follow-up，本次没有执行，不能用 F1、F2 等定向用例代替。 |

## 现场回读

- 所有写入都在 `ceshi` 的 PCB1（`f708451540690854`）上进行，CLI 固定 `--ports 60833-60833`，用 `--window` 指定 edadesk 窗口，并设置 `EASYEDA_NO_AUTOSTART=1`、`EASYEDA_SKILL_PRESERVE=1`。
- 每轮写入后都按“保存 → 重载 → 新回读”执行，审计记录的保存与重载时间如下：
  - F1：06:53:42–43 和 06:54:04
  - F2 CLI：06:55:20
  - F2 agent：06:59:05–14
  - L1：07:00:13–14
- 审计摘录中的 windowId 始终为 `86150e51…`。
- 命令行 `pcb save` / `doc reload` 的输出当时只在终端查看，没有另存文件；本报告以审计日志、重载之后的回读文件为准。
- 未现场验收：#470 `sch sheet resize`；#447 power-planes；#455 zone-arrange `--scene`；route 修复 #472、#474、#475、#476；#458 autosave；#456/#457 网表提示；#460 板框选择；`easyeda_pcb_autoroute`；Skill 文本改动 #477–#479、#481、#482（只随 Skill 包装入，F2 中 agent 读到了 `pcb-layout` 阶段）。这些项不计入本报告的 pass。

## 失败与修复记录

- 第一次批量 power 写入时，包装脚本把多个参数放在同一个 shell 变量里，导致 `unknown flag`，命令没有执行。这次失败只在终端看过，没有留存文件；审计在 06:53:42 之前也没有对应的写入。之后改为逐个传参重跑。
- 两次 tidy 的起点不同：CLI apply 时测试件在 (1345,600)/(1352,606)，默认方案（含 compact）check 6→6 成功提交；agent 处理的是重新制造的重叠 (1360,560)/(1367,566)，它第一次用的 `--no-compact` 方案 check 6→7，被回滚。具体是哪一项 finding 增加没有定位，记为观察项。
- 现场没有出现需要修改代码的失败。

## 独立复核

复核者是另起的子 Agent，没有参与验收执行。两轮都是只读复核：没有连接 daemon、编辑器或网络，也没有运行 easyeda / edadesk 命令。

- **第 1 轮：fail。**
  - 核对了当时 73 个原始文件的 SHA256 和报告引用的前缀。
  - 用 Python 逐项核对 F1、F2、E1、N1、L1、R1、M1：器件按 primitiveId 比较坐标、角度、层；走线、过孔、铺铜去掉时间戳后比较；用 lines/vias/bbox 重算测试件空白区；用 `git show 9cd55a52` 核对旧版 `dryRun` 字段的含义；逐条解析 agent 会话的 38 次工具调用；运行 `check_case_results` 和隐私 grep。
  - 阻断：F1、F2、L1 的 CLI 保存/重载没有原始记录，F1 的“重载后新颜色仍在”拿不出证据。
  - 非阻断：若干退出码没有对应文件；M1、R1 有几项只有汇总；两次 tidy 的起点被写成“同一场景”；agent 的失败只写了一次；E1 的宿主构建不同；N1 缺命令行。
- **执行者修正：**
  - 补充 daemon 审计摘录（DEV 窗口 1067 条）与时间线，以及 `r1/`、`m1/m1-build-identity.txt`、`n1/n1-commands.txt`，原始文件增至 82 个。
  - 按原始记录改写 F1、F2、L1、M1、E1、N1 和“现场回读”，删除没有原始文件的退出码说法，在 baseline 中补上 #447、#455–#460。
- **第 2 轮：pass。**
  - 82/82 个文件哈希一致，报告 26 个前缀全部一致。
  - 复核者用 jsonl 独立重建写入时间线，与执行者的时间线逐行相同。
  - 按时间段核对了 F1（06:53:42 写入 → save → 06:53:43 reload → 06:53:50 回读 → 06:53:58 恢复）、F2 CLI（06:55:12 modify → 06:55:20 save/reload → 06:55:23 回读）、agent（06:58:11–12 回滚写回、06:58:51 移动、06:59:05–14 save/reload）、L1（07:00:13 delete → save → 07:00:14 reload）、N1（07:14 段没有写入成功的 action）。
  - 用审计中 `project.export` 的 size 交叉验证了备份大小；确认 #447、#455–#460 是候选的祖先、不在 v1.25.x 的 tag 内；release-check 结构检查通过；三份入库文档中没有个人路径和凭据。
- 第 2 轮之后，只按复核者的非阻断建议改了措辞，改动的事实都是复核者已核对过的：F1 改用 06:53:50 的回读作为证据，并恢复“CC1 不变”；06:58:54 那次保存的来源改为“不明、推断”；现场时间按审计改为 06:52–07:14；“没有重连”改为“windowId 不变”；N1 的回退补充审计写回记录；baseline 说明了未列入范围表的 PR。

## 可追溯证据

本地 `artifacts/v1.26.0-logs/` 不入库，其中的 `SHA256SUMS` 覆盖除它自身外的全部 82 个文件（含子目录 `m1/`、`n1/`、`e1/`、`r1/`、`audit/`）。报告引用的主要文件（SHA256 前 16 位）：

| 文件 | SHA256 |
| --- | --- |
| m1/m1-status.txt | da26e92fa2c877dc |
| m1/m1-build-identity.txt | cfb4f5188f9b4027 |
| audit/audit-dev-window-0640-0720.jsonl | c84e387a43b5d781 |
| audit/audit-mutation-timeline.txt | d178446644190288 |
| toolkit-install.json | a055124d4b8be1d0 |
| r1/r1-runtime-sha256.txt | cd35ed623cf1d151 |
| r1/r1-runtime-manifest.json | 281cf5817d7c7a33 |
| netcolor-before-all.txt | 6d26f80027b08a99 |
| netcolor-power-write.json | 7e7d2196686bf658 |
| netcolor-gnd-write.json | 7d0580e9c4730135 |
| netcolor-cc2-write.json | f1b28151c99f91e9 |
| netcolor-cc2-default.json | 9c6263504a4c2cc8 |
| lint-planted.json | 95d6bb9178dbc103 |
| tidy-apply.json | d4731cb834aa1d03 |
| pcb-list-after-tidy.json | 3c7b02046419681d |
| lint-after-tidy.json | 1c8ca1efcd495915 |
| mcp-lint.txt | 7ee3584ed27e82b0 |
| mcp-tidy-dryrun.txt | d87b5d51fe616c4f |
| agent-tidy-chat-state.json | 3d56f4d89e30a937 |
| e1/e1-netcolor-dryrun.json | 4b63ec47f656a470 |
| e1/e1-tidy-apply.json | c7115a128ddec3e5 |
| n1/n1-commands.txt | 7ec2bb5993427c9f |
| n1/n1-tidy-apply-routed.out | 4843be06dd04715b |
| delete-rtest.json | 2fd1534c5b318300 |
| pcb-list-final.json | 21b6f32f3d3f659b |
| check-final.json | a711195e6d054b27 |
