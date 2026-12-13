# v1.25.0 已发布

本版本经用户于 2026-12-06 批准具体版本（v1.25.0）与定向验收范围后，从固定干净的 `main` 提交执行
`make release VERSION=v1.25.0` 发布。现场验收使用 EdaDesk DEV 的独立运行时（`127.0.0.1:60833`，见证据），
没有触碰正式版 daemon（60832）或连接器。

## 来源与范围

- 源码候选 `81382214`（PR #451 合入后）。发布准备 PR [#452](https://github.com/zhoushoujianwork/easyeda-agent/pull/452)
  （版本同步、Changelog 与定向验收材料）合入 `dev`（`07bc9107`），冻结为 `release/v1.25.0`，经发布 PR
  [#453](https://github.com/zhoushoujianwork/easyeda-agent/pull/453) 合入 `main`，合并提交
  `6ef1e12427576cefc2d215aaa1386b22495f2c36`（源码树与发布分支相同）。
- 变更见 `extension/CHANGELOG.md` 的 `[1.25.0]`：`pcb.footprint.holes` 封装源按 `elibz2` 读取并在库源不可用时回退工程源（#448）；
  `sch page-new` 建页后保存新页并切回原前台（#421）；`sch page-rename` 在编辑器后台被拒时报告原因（#421）；心跳上下文纳入
  `pageVisibility`；`doc ready` / `doc reload` 的 ready 阶段记录每次读取。原误放在已发布 `[1.24.0]` 下的 #448 条目移到本版。
- 连接器运行时有变化，用户需更新连接器，按中版本发布。

## 合入与检查

- 候选 `81382214`：`go vet`、`go test`（6568 个测试 pass / 0 失败 / 1 平台限定 skip）、连接器 1483 项、`tsc`、
  `make agent-check skill-check release-script-test` 通过。#452、#453 的 CI 全部通过。
- 定向验收 M1、F1、F2、F3、F4、E1、N1、L1、R1 全部 pass；完整设计 E2E 按用户选择延期（not-run）。
  报告见 [evidence/v1.25.0/test-report.md](evidence/v1.25.0/test-report.md)。
- **独立复核**：独立 Agent 只读复核证据与原始记录。第一轮 `fail`（四处阻断：L1 没说明 PCB 写入不记检查点；R1 的进程归属、
  E1 的 v1.24.0 版本与退出码、F3 的标签选中状态没有记录支撑），修正并补一份离线记录后第二轮 `pass`。

## 正式发布及验证结果

- [v1.25.0](https://github.com/zhoushoujianwork/easyeda-agent/releases/tag/v1.25.0) 于 2026-12-06T14:44:15Z 发布，
  非草稿、非预发布，GitHub Latest 指向本版。附注标签对象 `66685d24d9ac639d5fab461f6aff5d497cbf7d43` 绑定
  main 合并提交 `6ef1e124`。
- 发布工作树由固定 main 修订新建，`npm ci` 后干净；`make release` 一次成功。
- 12 个资产（五平台 CLI、连接器 `.eext`、`skills.tar.gz`、`easyeda-agent-dsh.tgz`、安装脚本、`checksums.txt`、
  `test-evidence.zip`）。发布后重新下载全部资产，`shasum -c checksums.txt` 11 项通过，远端 `checksums.txt`
  （SHA256 `4438cbec…`，940 字节）与本地构建逐字节一致：

| 资产 | SHA256 |
| --- | --- |
| easyeda_darwin_amd64 | b235037c96778142f076b773553d0e08870dd0444d35060674594853c1d8df20 |
| easyeda_darwin_arm64 | a4b0060de763221090466f528b9dff0aa2d5b54ed2f11cc004660355b6e4e1e5 |
| easyeda_linux_amd64 | 7af323e221bfc9554ca9901bb29ff4450d2d513808856f5d149ddc4ae55ac0c0 |
| easyeda_linux_arm64 | 08c257cc8cb41d990118fcf22600d0c8680b59a74540f5dcc309d69e1ea775e6 |
| easyeda_windows_amd64.exe | 6e75d92eac82adc01b898abf9e40d86fd4f68ecff7234ab3240a493f59faa77c |
| easyeda-agent-connector.eext | d49d04cc42ba06ab148f1de8b3f2166e782d73e0a6b721cb6018c3b7139ed695 |
| skills.tar.gz | 7c67b7b4ee08fe9305d4f03ef530e9cced3b46a7b709d5ae3dfc9d9c8e004a1c |
| easyeda-agent-dsh.tgz | 927516d5d691ab76e53371b399cac4c1314195fa19da56d37011cad588bb627a |
| install.sh | ffa54418416b1f93351c8eb30917ebc05338a99e8a2199b130e7d2d4342ac21e |
| install.ps1 | 58b408b01e4fe90d8350e75c7d364e4f9252bac7fb8c0b7cd95635770b3d21bc |
| test-evidence.zip | 8c7f7c091a6c7879fc44827524188f602fb2cee36f99bb8a6022935f8796caa0 |

- 下载的 macOS arm64 CLI 报 `easyeda-agent v1.25.0`。
- 安装冒烟与升级路径（`install.sh`、`easyeda update`）本轮未执行。
- EdaDesk 尚未内置本版；DEV 运行的是同一源码修订的本地包 `1.24.1-dev.1`。

## 已知限制

- 编辑器 hidden 时 `sch page-rename` 的拒绝路径、`page-new` 进 `notApplied` 的路径、封装库源为空与 V2 数组两条回退分支、
  `doc ready` 失败时带出读取记录，只有离线测试。
- #448 报告者的 Windows + EasyEDA Pro 4.1.100 环境未复测。
- `doc ready` 的 `componentSha256` 在测试页增删前后不同而页面体哈希相同，差异来源未定位。

## 外部市场状态

- ClawHub：返回 `Published easyeda-agent@1.25.0`（`k9703xb51zp7pyxjne1pgvp59h8kk1bn`）；公开 latest 是否已切换未核对。
- SkillHub：`publish-skill.yml` 第一次在安装 skillhub CLI 时网络断开（`curl: (35) Connection reset by peer`）失败，重跑第 2 次成功：检出发布提交 `6ef1e12`，`make publish-skill-hub VERSION=1.25.0` dry-run 通过，返回 `Published: skillId=163177`。
- DSH 插件市场：未核对。
- 立创连接器市场：本版 `.eext` 尚未上传。
