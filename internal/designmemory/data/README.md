# 内置精选设计记忆库（预留）

本目录随 CLI 用 `go:embed` 发布，**只接受真实、已审阅、已脱敏且满足晋级门槛的设计记忆记录**
（`dm_<16 hex>/` 目录，结构与 `internal/app/testdata/design-memory/home/records/` 相同，但必须是
真实现场证据，附 `attestation.json`，不得包含原始私有 blob）。

当前没有已满足“至少两次不同目标板独立现场复用成功 + 审阅”门槛的真实记录，因此本目录**只含本说明**，
`easyeda memory match/search` 不会凭空返回合成 fixture。合成 PoC 夹具只用于自动测试，永不提升到
此目录；任何新记录进入前必须完成价值验证、脱敏审阅和 `make agent-check`/Go 测试。
