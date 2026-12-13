# v1.26.0 定向验收用例

起点与环境见 [baseline.md](baseline.md)，结果见 [test-report.md](test-report.md)。本版按 schema 3 `cli-fixes` 定向范围验收：只覆盖本版新增或修改的能力，完整设计 E2E 延期到 follow-up。

现场写入只在一次性工程 `ceshi` 的 PCB1 上进行，全部用类型化命令；每次写入后都执行保存 → 重载 → 新回读。

| ID | 用例 | 输入与步骤 | 通过条件 |
| --- | --- | --- | --- |
| M1 | 全量自动回归 | 在候选的干净检出上执行 `make build`、`make skill-check agent-check`、`go test ./... -count=1`，以及连接器和 `mcp` 的 `npm test`（`mcp` 测试设置 `EASYEDA_BIN=bin/easyeda`） | 全部退出 0，0 失败 |
| F1 | net-color 按角色着色、未设色网络、清回默认（#481、#483） | 1. 逐网回读全部 26 个网络的颜色作为起点。<br>2. `--role power --dry-run` 查看选中的网和 before。<br>3. 以 `#E00000` 写入，保存、重载后新回读。<br>4. `--role gnd` 先 dry-run，再写 `#00A000`，然后按原色恢复。<br>5. 对 before 为 `null` 的 `CC2` 写入 `#123456`，再执行 `--color default`。<br>6. 全部恢复后保存重载，再逐网回读 26 个网络。 | 每次写入 `verified:true`；重载后新颜色仍在；未设色网络可以写入；`default` 后回读为 `null`；最终 26 个网络与起点逐行相同 |
| F2 | pcb tidy 成功提交、MCP 工具、内置 agent 整理布局（#480） | 1. 在板框内的空白区（经核对没有走线、过孔和器件包络）放入 2 个无网络的 0402 测试电阻，使其重叠，用 `--fixed` 固定原板 42 个器件。<br>2. 依次执行 dry-run、`--apply --allow-routed`，然后保存 → 重载 → 新回读 → `layout-lint`。<br>3. 重新制造重叠后，用 MCP stdio 客户端调用 `listTools`、`easyeda_pcb_layout_lint`、`easyeda_pcb_tidy`（dry-run）。<br>4. 在 Desk 新会话（Auto，本机订阅 Codex）中让 agent 用 tidy 只移动测试件，并保存、重载、回读。 | apply 返回 `ok:true`、没有回滚、`pcb check` 不变差，重载后 lint 0 重叠，原板 42 件 0 差异；MCP 工具数为 15，两个工具都读到实时板；agent 调用了 `pcb tidy` 并应用成功，回读 0 重叠 |
| E1 | 负对照：上一候选的失败在本候选不再出现 | 对照 2026-12-12 在同一 DEV、同一 ceshi 板上用工具包 `1.25.3-dev.7`（源码 `9cd55a52`，不含 #483）的原始记录：net-color dry-run 的结果；在已布线板上执行 tidy apply 的结果。与本候选在同一场景下的结果比较 | 旧候选记录到 `INVALID_STATE`，本候选同一类读取正常；旧记录中的成功提交路径没有验证到，本候选验证通过 |
| N1 | 拒绝与回退：不写入、不越权 | 现场执行以下 5 个命令，都不应写入：<br>1. 在已布线板上执行 `pcb tidy --apply`，不带 `--allow-routed`<br>2. net-color 指定不存在的网<br>3. net-color 颜色格式不合法<br>4. net-color 用不支持的 `--role`<br>5. net-color 同时给 `--net` 和 `--role`<br>此外核对 F2 中 tidy 让 check 变差时自动回滚的记录。之后回读器件与颜色 | 5 个命令都退出 1 并给出明确原因；器件和颜色与执行前相同；回滚后的位置与回滚前一致 |
| L1 | 清理与回归 | 按 id 删除测试件，保存重载，然后与起点对比器件、layout-lint、`pcb check`、DRC、铺铜、走线、过孔和网络颜色 | 全部与起点一致 |
| R1 | 运行时身份 | 从候选修订构建 DEV 快照，经 `runtime:local-dev-request-install` 安装，然后回读安装回执、health 和运行时文件的 SHA256 | CLI、daemon、连接器、Skill 都是 `1.26.0-dev.1`，`aligned:true`，SHA256 与快照一致 |
| E2E | 完整设计 E2E | 按用户批准的范围不执行，延期 follow-up | 保持 not-run，不用定向用例代替 |
