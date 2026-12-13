# v1.26.0 定向验收报告

- 源码候选：`febdf9089bd3b55476697078ef8420aebd99cae5`。
- 现场宿主：EdaDesk DEV（`127.0.0.1:60833`），EasyEDA Pro 4.1.128，工具包 `1.26.0-dev.1`。
- 起点与身份见 [baseline.md](baseline.md)，用例见 [test-cases.md](test-cases.md)。
- 现场时间：2026-12-13 06:43–07:00（UTC）。
- 原始记录保存在仓库外的本地目录，共 45 个文件，对应的 `SHA256SUMS` 文件本身的 SHA256 为 `ea29c766da267eceb3a03409022737cd676d6396c11cd3d67a646ba4c6484547`。

结论标注：**已现场验证** 指在 DEV 上用类型化命令写入、保存、重载并新回读；**仅单测** 指只有自动测试；**未验证** 指本次没有执行。

## 用例结果

| ID | 结论 | 证据与边界 |
| --- | --- | --- |
| M1 | 自动测试通过 | `make build` 产出 `easyeda-agent v1.25.2-51-gfebdf908`；`make skill-check agent-check` 退出 0（Skill 包 192 个文件，`test_agent_skills` 13 个用例 OK）；`go test ./... -count=1` 退出 0；连接器 `npm test` 1488 pass / 0 fail；`mcp` 的 `npm test`（设置 `EASYEDA_BIN`）12 pass / 0 fail。不设 `EASYEDA_BIN` 时，MCP 集成测试按设计断言失败。 |
| R1 | 已现场验证 | 安装回执 `action: upgraded`、`aligned: true`（`toolkit-install.json` a055124d…）。health 回读 daemon `v1.26.0-dev.1`（PID 15676），edadesk 窗口的连接器为 `1.26.0-dev.1`；运行时目录下三个文件的 SHA256 与快照一致。 |
| C1 | 已现场验证 | `--role power --dry-run` 只选中 `5V`、`VBUS`，before 都是 `#FF8000`（归一化 RGBA 1/0.502/0）。写入 `#E00000` 后每网 `verified:true`、actual r=0.878（`netcolor-power-write.json` 7e7d2196…）。`pcb save` 返回 saved、`doc reload` 返回 passed，新回读 5V、VBUS 仍是 `#E00000`，CC1 未被选中、保持不变。边界：角色分类器没有把 SYS、BAT 归为 power，这是分类器当前的判定，本次没有评估是否合理。 |
| C2 | 已现场验证 | `--role gnd` 只选中 `GND`：dry-run before `#0080FF`；写入 `#00A000` 后 `verified:true`（`netcolor-gnd-write.json` 7d0580e9…）；再 `--net GND --color '#0080FF'` 恢复，`verified:true`。 |
| C3 | 已现场验证 | `CC2` 的 before 为 `null`：写入 `#123456` 后 `verified:true`（`netcolor-cc2-write.json` f1b28151…），说明 v1.25.2 dev 版遇到未设色网络报 `INVALID_STATE` 的问题已不再出现；`--color default` 之后 actual 为 `null`、`verified:true`（`netcolor-cc2-default.json` 9c626350…）。 |
| C4 | 已现场验证 | 5V、VBUS 恢复为 `#FF8000`，GND 恢复为 `#0080FF`，然后保存重载。逐网回读全部 26 个网络，与起点逐行相同（`netcolor-before-all.txt` 与 `netcolor-after-all.txt` 都是 6d26f800…）。边界：恢复按 hex 写回，宿主内部存储的颜色表示（0–1 还是 0–255）可能与原值不同，回读的归一化颜色一致。 |
| T1 | 已现场验证 | 板框内右侧空白区：用代码核对过该区域没有走线、过孔和器件包络。放入 `RTEST1`（`7bb2dec23583e704`，1345,600）和 `RTEST2`（`7592f46e81999b65`，1352,606），器件为 0402 电阻 C25879，没有网络。lint 报 `RTEST1↔RTEST2` 重叠 49.3×15.3 mil，退出码 1（`lint-planted.json` 95d6bb91…）。`--fixed` 列出原板 42 个位号后 dry-run，方案只移动两个测试件，冲突 52→49，并警告板上已有 371 段走线（`tidy-dryrun.json` 0cce2396…）。 |
| T2 | 已现场验证 | `--apply --allow-routed`：`ok:true`、`applied:2`、`checkFindingsBefore 6 = After 6`，没有回滚，退出 0（`tidy-apply.json` d4731cb8…）。保存后重载 passed；新回读 RTEST1 位于 (1360,560)、RTEST2 位于 (1360,650)，原板 42 件 0 差异（`pcb-list-after-tidy.json` 3c7b0204…）；layout-lint 退出 0，overlaps、shorts、off-board 均为空（`lint-after-tidy.json` 1c8ca1ef…）。这是 v1.0.1 检查时没能验证到的“成功提交”路径。 |
| T3 | 已现场验证 | 用 MCP SDK 客户端通过 stdio 连接 `mcp/src/server.mjs`（`EASYEDA_BIN` 指向固定 60833 的包装脚本）。`listTools` 返回 15 个工具，含 `easyeda_pcb_tidy`、`easyeda_pcb_layout_lint`、`easyeda_pcb_autoroute`。重新制造重叠后：`easyeda_pcb_layout_lint` 返回实时报告（44 个器件、1 处重叠，CLI exit code 1 原样带回，`mcp-lint.txt` 7ee3584e…）；`easyeda_pcb_tidy`（未传 `apply`，带 `fixed`）返回 dry-run 方案，冲突 50→49，只移动 RTEST1、RTEST2（`mcp-tidy-dryrun.txt` d87b5d51…）。`easyeda_pcb_autoroute` 本次没有现场调用。 |
| A1 | 已现场验证 | Desk 会话 `521d026e…`（Auto，provider codex，本机订阅，06:56–07:00 UTC），过程如下（`agent-tidy-chat-state.json` 3d56f4d8…）：<br>1. agent 先读 `pcb-layout` Skill 和 `pcb tidy --help`，执行 `pcb tidy --no-compact --fixed <42 件> --json` 得到方案。<br>2. 第一次 `--apply --allow-routed` 时 `pcb check` 从 6 增至 7，tidy 自动回滚。<br>3. agent 改为再固定 RTEST1、只移动 RTEST2，dry-run 后再次 apply，成功（RTEST2 从 1367,566 移到 1365,650）。<br>4. 随后 `pcb save`、`doc reload` passed，`pcb list` 回读，`layout-lint` 退出 0、0 overlap。<br>边界：提示词明确要求只移动测试件；Codex 的 MCP 传输有一次 `ToolListChanged` 发送错误，agent 重试后成功。 |
| L1 | 已现场验证 | `pcb delete --ids 7bb2dec23583e704,7592f46e81999b65` 返回 `deleted:true`；保存后重载 passed。与起点对比：<br>- 器件 42 件、0 差异、没有多余件（`pcb-list-final.json` 21b6f32f…）<br>- layout-lint 报告与起点字节一致（4b871753…）<br>- `pcb check` 与起点字节一致（a711195e…，共 70 项）<br>- DRC passed / 0<br>- 铺铜 2 块，内容相同<br>- 走线 371 段、过孔 46 个，内容逐条相同<br>- 26 个网络颜色与起点相同（`netcolor-final-all.txt` 6d26f800…） |
| E2E | 未验证 | 完整设计 E2E 没有执行，沿用之前版本的定向范围，延期到 follow-up；不能用本次定向用例补签通过。 |
| #470 `sch sheet resize` | 仅单测 | 本次没有现场验收。 |
| #474–#476、#472 route 修复 | 仅单测 | 本次没有现场验收。 |
| #477–#479、#481、#482 Skill 文本 | 未单独验证 | 只随 `skills.tar.gz` 装入；A1 中 agent 读到了 `pcb-layout` 阶段。 |

## 失败与观察

- 起点读取颜色时，所有 26 个网络都正常返回（有颜色的返回归一化 RGBA，未设色的返回 `null`），v1.0.1 检查时 9cd55a52 版本的 `INVALID_STATE` 已不再出现。
- 同一场景下，tidy 的两个方案对 `pcb check` 的影响不同：CLI 默认方案（含 compact）6→6 成功提交；agent 第一次用的 `--no-compact` 方案 6→7 被回滚。这说明回滚保护在起作用，具体是哪一项 check finding 增加没有定位。
- 一次 Bash 包装把多个参数放进同一个变量导致 `unknown flag`，命令没有执行，也没有写入；之后改为逐个传参重跑。
- 现场没有出现需要修改代码的失败。

## 需要独立复核

本报告由执行验收的同一会话写成，发布前需要按 [review-checklist.md](review-checklist.md) 做独立只读复核。
