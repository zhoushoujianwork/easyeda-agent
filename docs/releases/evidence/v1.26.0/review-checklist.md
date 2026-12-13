# v1.26.0 独立复核清单

请由没有参与执行的复核者只读核对，每项写“通过 / 不通过 / 无法核对”及理由。复核结论通过后，才能补 `manifest.json`（schema 3，`independentReview`）并进入发布流程。

## 来源与版本

- [ ] `baseline.md` 的候选修订 `febdf908…` 是 `origin/dev` 上的提交，且包含 #480、#481、#482、#483、#470、#471。
- [ ] v1.25.2 → 候选之间有连接器运行时改动（`extension/src/pcb-net-color.ts`），所以按中版本发布成立。
- [ ] 快照文件的 SHA256（`easyeda_darwin_arm64`、`.eext`、`skills.tar.gz`）可以从同一修订重新构建得到，或与本地快照目录一致。

## 自动测试

- [ ] 在干净检出上复跑 `make skill-check agent-check`、`go test ./...`、`extension` 的 `npm test`、`mcp` 的 `npm test`（设置 `EASYEDA_BIN`），结果与 M1 一致。

## 现场证据

- [ ] C1–C4：报告引用的 SHA256 前缀与原始记录的 `SHA256SUMS` 一致；`netcolor-before-all.txt` 与 `netcolor-final-all.txt` 内容相同。
- [ ] C3 确实覆盖了 before 为 `null` 的网络，并且 `--color default` 回读为 `null`。
- [ ] T2：`tidy-apply.json` 中 `ok:true`、没有 `rolledBack`；之后确实有保存、重载和新回读（不是 apply 自带的回读）。
- [ ] T3：MCP 工具数为 15，两个新工具的输出来自实时板（44 个器件），不是离线 dump。
- [ ] A1：会话 provider 为 codex（本机订阅），不是官方模型；agent 调用了 `pcb tidy` 并在 apply 后执行了保存、重载、回读。
- [ ] L1：lint、check 的 before/final 文件哈希相同；走线、过孔、铺铜、器件对比结论成立。
- [ ] 报告和证据目录里没有个人路径、凭据或客户数据。

## 范围与边界

- [ ] 写“仅单测 / 未验证”的项目（#470、route 修复、E2E、`easyeda_pcb_autoroute`）没有被当作通过。
- [ ] Changelog 草稿与实际合入的 PR 一致，没有夸大现场覆盖范围。
