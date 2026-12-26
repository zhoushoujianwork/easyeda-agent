# v1.25.0 定向验收基准

## 本版用户范围决定

2026-12-06，用户在 EdaDesk DEV 上确认 #448 的修复后要求“发布 easyeda-agent 新版本”。执行者说明 `dev` 自 v1.24.0 以来的 6 个提交里有三处
连接器运行时改动（#448 封装源读取、`sch page-new` 保存并切回、`sch page-rename` 后台拒绝与心跳可见性），用户要更新连接器才能用上，
只能按中版本 v1.25.0 发布，并需要验收材料与独立复核。执行者提出定向范围：全量自动测试；在 `ceshi` 上用 DEV 逐项现场核对
#448 Mark 点封装读取、`page-new` 保存并切回、`page-rename` 后台拒绝、reload 回执的读取记录、端口与心跳改动，以及写前拒绝和保存重载回读；
完整设计 E2E 照 v1.24.0 延期；独立复核由另起的子 Agent 只读完成。用户回复 **“按这个范围发”**。本版因此采用 schema 3 `cli-fixes` 定向范围：

- 全量自动回归（M1）；
- #448 系统库 Mark 点封装源读取与工程回退（F1）；
- `sch page-new` 保存新页并切回原前台（F2）；
- `sch page-rename` 的后台拒绝报告与心跳可见性跟随（F3）；
- `doc ready` / `doc reload` ready 阶段的读取记录（F4）；
- v1.24.0 正式 CLI 的负对照（E1）、写前拒绝（N1）、写入检查点与保存重载回读（L1）、候选与运行时等价（R1）。

完整设计 E2E 延期至 follow-up。该决定只绑定 v1.25.0；`pass` 只表示下列用例在所述边界内通过。

## 起点

- 源码候选：easyeda-agent `dev` 的 `813822144cd6447e0639ba96e4cd99b1080c98ce`（PR #451 合入后）。发布准备只在其上同步版本号、Changelog
  与本目录材料，不改代码。
- 现场宿主：EdaDesk DEV（`127.0.0.1:60833`，profile `edadesk-dev`），EasyEDA Pro 4.1.126（网页版，宿主 `host.kind=edadesk`）。
- 现场运行时：由 `scripts/build-local-snapshot.py` 从候选修订构建的本地包 `1.24.1-dev.1`（`sourceRevision 81382214…`、
  `sourceDirty false`、`versionInjected true`），经 Desk 校验后安装；CLI、daemon、Skill、连接器均为该版本。
- 一次性测试工程 `ceshi`（`68c21a0bda4a41c2acf02f77dfeda78d`）：原理图（`6a4d2424355afc33`）下 `P1`（`6abf3fbf13dc52f0`）与
  `LED 指示`（`8fb55bd61d0986a9`）两页；`PCB1`（`f708451540690854`，17 个器件、无布线，语义哈希 `23526a9f…`）。
  P1 的页面体哈希 `4a714fa3…`，与 2026-12-03 v1.24.0 验收后的检查点基点相同。
- 负对照 CLI：从 v1.24.0 GitHub Release 下载的 `easyeda_darwin_arm64`，按该 Release 的 `checksums.txt` 校验通过。

## 通过阈值

- 自动测试无失败；跳过项如实保留。
- 现场写入：命令退出 0，回执字段与独立回读一致；写入的测试对象用后删除，回读与起点一致。
- 写前拒绝：退出非 0、说明原因，文档列表与页面内容不变。
- 现场复现不出的路径在报告里写明，只有离线测试，不补签。
- 完整设计 E2E 保持 `not-run`。

## 边界

- 现场只在 `ceshi` 上写入，不使用预制答案。F1 的两个 Mark 点由人在编辑器里从系统封装库放置（CLI 没有直接往 PCB 放置
  无器件封装的类型化动作），其余写入都经 CLI 类型化动作完成。
- 现场运行时是同一源码修订的本地包，版本号由构建副本注入；正式 v1.25.0 资产另由 `make release-check release-build` 与发布后远端回读核验。
- 本机为 macOS + EasyEDA Pro 4.1.126；#448 报告者的 Windows + 4.1.100 环境未复测。
