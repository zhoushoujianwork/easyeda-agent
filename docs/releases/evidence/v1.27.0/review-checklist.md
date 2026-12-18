# v1.27.0 独立复核清单

请由没有参与执行的复核者只读核对，每项写“通过 / 不通过 / 无法核对”及理由。复核结论通过后，才能补 `manifest.json`（schema 3，`independentReview`）并进入发布流程。

## 来源与版本

- [ ] 候选 `20aabb95…` 是 `origin/dev` 上的提交，包含 #499、#503、#504–#513、#515 与 `3a04dbdf`、`79bbb9cf`。
- [ ] v1.26.2 → 候选之间有连接器运行时改动（`extension/src/project-delete.ts`、`extension/src/actions.ts`），按中版本发布成立。
- [ ] `prepare.json` 的 `sourceRevision` 等于候选、`sourceDirty:false`；F1 所用 `1db8beaf` 是候选的祖先，且 `1db8beaf..20aabb95` 不涉及 F1 的命令路径。

## 自动测试

- [ ] `m1/` 日志与 M1 描述一致（各命令退出 0，go 17 个包、连接器 1496、mcp 12 全部通过）；必要时在干净检出上复跑。

## 现场证据

- [ ] `live/SHA256SUMS` 校验全部通过，自身哈希与报告一致；`SHA256SUMS-all` 覆盖其余文件。
- [ ] F2：`03d-group-move-ids-2.out` 为 `ok:true`，`movedFlags`/`movedLabels` 内容与报告一致；之后确有 `sch save` 与 `doc reload`（`status:passed`），重载后的回读坐标与连通与报告一致。
- [ ] F2 观察项（重载后多出的 Name 属性）在报告中如实披露，没有被当作已排除或已证明是旧问题。
- [ ] F2 #499：`496-delete-dryrun.txt` 的字段与报告一致。
- [ ] F1：四个文件的输出与报告一致。
- [ ] E1：负对照引用的 issue #514、#496 原文与报告一致，且旧候选不含对应修复。
- [ ] N1：拒绝命令的退出码与输出与报告一致；checkpoint 回滚后的摘要与回滚前字节相同。
- [ ] L1：P1 摘要前后字节相同；PCB1 列表除响应头外相同；页列表只剩 P1。
- [ ] 报告和入库文档里没有个人路径、凭据或客户数据。

## 范围与边界

- [ ] 写“仅单测 / 未验证”的项目（紧凑布局 #504、#506–#509、#511，#513，E2E）没有被当作通过。
- [ ] Changelog 草稿与实际合入的 PR 一致，没有夸大现场覆盖范围。
