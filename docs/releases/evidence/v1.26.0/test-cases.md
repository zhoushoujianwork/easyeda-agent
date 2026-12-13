# v1.26.0 定向验收用例

起点与环境见 [baseline.md](baseline.md)，结果见 [test-report.md](test-report.md)。

| ID | 目标 | 步骤 | 通过条件 |
| --- | --- | --- | --- |
| M1 | 自动回归 | 在候选上执行 `make build`、`make skill-check agent-check`、`go test ./...`、连接器 `npm test`、`mcp` 的 `npm test`（用 `EASYEDA_BIN` 指向本地 CLI） | 全部退出 0，没有失败 |
| R1 | 运行时身份 | 构建 DEV 快照并装入 EdaDesk DEV，然后回读 health 与运行时清单 | CLI、daemon、连接器、Skill 版本一致，SHA256 与快照一致 |
| C1 | `--role power` 写入与持久 | 先 `--dry-run` 看清单和 before；写入另一颜色，看逐网回读；`pcb save` → `doc reload` → 新回读 | 每个网 `verified:true`，重载后颜色仍是新值 |
| C2 | `--role gnd` | 先 `--dry-run`，再写入，最后按原 hex 恢复 | `verified:true`，恢复后回读与原值一致 |
| C3 | 未设色网络与 `--color default` | 对一个 before 为 `null` 的网写入颜色，再用 `--color default` 清回 | 第一次写入不再报 `INVALID_STATE`；清回后回读为 `null` |
| C4 | 恢复 | 把所有改过的网恢复，保存重载后逐网回读全部 26 个网络 | 与起点逐行相同 |
| T1 | tidy 方案 | 在板内空白区（无走线、无器件）放 2 个无网络的测试电阻，使其互相重叠；用 `--fixed` 固定原板 42 个器件，执行 dry-run | lint 报重叠；方案只移动两个测试件 |
| T2 | tidy 成功提交 | 执行 `--apply --allow-routed`，然后保存 → 重载 → 新回读 → layout-lint | `ok:true`、没有回滚、`pcb check` 没有变差；重载后测试件在新坐标，lint 无重叠，原板 42 件 0 差异 |
| T3 | MCP | 经 MCP stdio 调用 `easyeda_pcb_layout_lint` 和 `easyeda_pcb_tidy`（dry-run） | 工具数为 15；两个工具都读到实时板 |
| A1 | 内置 agent | 重新制造重叠；在 Desk 新会话（Auto，本机 Codex）中要求只移动测试件来整理布局 | agent 调用 `pcb tidy` 并应用，之后保存、重载，回读 lint 无重叠 |
| L1 | 清理与回归 | 按 id 删除测试件，保存重载；与起点对比器件、lint、check、DRC、铺铜、走线、过孔和网络颜色 | 全部与起点一致 |
| E2E | 完整设计 | — | 本版沿用定向范围，不执行（见报告） |
