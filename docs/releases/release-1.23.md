# v1.23.0 已发布

本版本经用户于 2026-12-02 批准具体版本（v1.23.0）与定向验收范围后，从固定干净的 `main` 提交执行
`make release VERSION=v1.23.0` 发布。现场验收使用 EdaDesk DEV 的独立运行时（`127.0.0.1:60833`，见证据），
没有重启或替换当时正在运行的正式版 daemon（60832）或连接器。

## 来源与范围

- 发布准备 PR [#399](https://github.com/zhoushoujianwork/easyeda-agent/pull/399)（版本同步、Changelog 与定向验收材料）
  合入 `dev`（`86b6e63a`），源码与验收候选 `2ecff69a` 相同、只多验收材料与 Changelog；冻结为 `release/v1.23.0`，经发布 PR
  [#400](https://github.com/zhoushoujianwork/easyeda-agent/pull/400) 合入 `main`，合并提交
  `e217d422aa371b22b57b0bf1fde03752bce185e0`。
- 变更见 `extension/CHANGELOG.md` 的 `[1.23.0]`：一键布局“绝不交出更差的板子”与密板整组移动、`simulate --rigid`、
  离线 `pcb layout ripup`（含 `--previous` 续算）、连接器读出 `R` / `CARC` / 分段闭合板框、外壳按外接矩形生成时警告、
  `pcb outline-get --sources`、原理图多单元器件按子件放置与写 NC（#389）、Skill 冷启动（#379）。
- 连接器运行时有变化（板框解析、`includeSources`、多子件），用户需更新连接器，按中版本发布。

## 合入与检查

- 本机（macOS arm64）候选 `2ecff69a`：`go vet`、`go test`（6487 个测试 pass / 0 失败 / 1 平台限定 skip）、
  连接器 1449 项、`tsc`、`make agent-check skill-check release-script-test` 通过。
- 定向验收 M1、S1、F1–F3、E1、N1、L1、R1 全部 pass；完整设计 E2E 按用户选择延期（not-run）。
  报告见 [evidence/v1.23.0/test-report.md](evidence/v1.23.0/test-report.md)。
- **独立复核**：独立 Agent 只读复核证据与原始记录。第一轮 `fail`（11 处证据与表述问题），第二轮 `fail`（飞线表述），
  修正后第三轮 `pass`。

## 正式发布及验证结果

- [v1.23.0](https://github.com/zhoushoujianwork/easyeda-agent/releases/tag/v1.23.0) 于 2026-12-02T03:03:37Z 发布，
  非草稿、非预发布，GitHub Latest 指向本版。附注标签对象 `ad1c3cd88d2ae9912f085adbc27bdb48a25cb874` 绑定
  main 合并提交 `e217d422`。
- 12 个资产（五平台 CLI、连接器 `.eext`、`skills.tar.gz`、`easyeda-agent-dsh.tgz`、安装脚本、`checksums.txt`、
  `test-evidence.zip`）。发布后重新下载全部资产，`shasum -c checksums.txt` 11 项通过，远端 `checksums.txt`
  （SHA256 `7205998e…`，940 字节）与本地构建逐字节一致：

| 资产 | SHA256 |
| --- | --- |
| easyeda_darwin_amd64 | 1210850e4cbe50a82afcd11d3a279649a04d888c96bb8a0e104b47361ed822ce |
| easyeda_darwin_arm64 | 595f49e146fdf5d92b786fd8769e0471857b70ed138beafd5e6f9edee5b36022 |
| easyeda_linux_amd64 | 772fcc166e717205a2bb31a8d6c81f25283b6ebd372fb276eec0042b644b05ed |
| easyeda_linux_arm64 | 64711ad8d8044306513eb0e062ef30e9a0557ad8cf91329fa4c010a30928414d |
| easyeda_windows_amd64.exe | cc9c2673c2217782416ac61f270efd262cccfcdf54956277f07b915802f16772 |
| easyeda-agent-connector.eext | 3ccf975d8fc5765127c972336fe29378d2a855a17c30e46b32dfb5e789b5b977 |
| skills.tar.gz | d17c4a6a7c35334476843761615984f40ab8d0af3d883c61d9ba17e95867fccd |
| easyeda-agent-dsh.tgz | 6ba9714167429f5361e246b5a687c3098ec1a801a5ea5cb1501080bca9ad14db |
| install.sh | ffa54418416b1f93351c8eb30917ebc05338a99e8a2199b130e7d2d4342ac21e |
| install.ps1 | 58b408b01e4fe90d8350e75c7d364e4f9252bac7fb8c0b7cd95635770b3d21bc |
| test-evidence.zip | bb41f655f6c517ef7919856e339a389aed1c17bf8c578c90abd193ef74625b9b |

- 下载的 macOS arm64 CLI 报 `easyeda-agent v1.23.0`。
- EdaDesk 0.2.6 内置本版（`DESKTOP_RUNTIME_CHECKSUMS` 固定上面的 `checksums.txt`）。正式槽位安装 0.2.6 后：
  应用托管的 daemon v1.23.0 在 60832；内置连接器经应用内确认从 1.22.0 更新为 1.23.0，`health` 版本一致性 `ok`；
  ceshi / PCB1 只读回读 `pcb outline-get --sources`、`pcb dump` 与 `pcb enclosure plan` 通过（按精确板框、无板框警告）。
- 安装冒烟与升级路径（`install.sh`、`easyeda update`）本轮未执行。

## 发布后观察

- PCB1（17 个器件，语义哈希 `a84bfd08…`）上 `pcb layout simulate --keep-unmoved --spread`：v1.22.0 0 个移动；
  v1.23.0 移动全部 17 个（U1 585 mil 并旋转）。原因是本版新增的去耦电容距离检查把原板 C4/C5/C6/C8 判为 P2
  （122–184 mil，上限 100 mil），铺开后降为 3 个，得分 8728→8307；符合“不交出更差的板子”的设计。
  为修一个外围器件而整体搬动主芯片的幅度偏大，用户决定照常发布，作为后续调优（先就地调整外围器件再考虑移动主芯片）。

## 外部市场状态

- ClawHub：返回 `Published easyeda-agent@1.23.0`；公开 latest 是否已切换未核对。
- SkillHub：`Publish skill to skillhub.cn` workflow 成功（`easyeda-agent v1.23.0`，2026-12-02T03:03:40Z），前台审核状态未核对。
- DSH 插件市场：目录条目已用 latest 下载地址，无需另提 PR。
- 立创连接器市场：本版 `.eext` 尚未上传。
