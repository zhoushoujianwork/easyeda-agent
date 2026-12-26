# v1.24.0 已发布

本版本经用户于 2026-12-03 批准具体版本（v1.24.0）与定向验收范围后，从固定干净的 `main` 提交执行
`make release VERSION=v1.24.0` 发布。现场验收使用 EdaDesk DEV 的独立运行时（`127.0.0.1:60833`，见证据），
没有重启或替换当时正在运行的正式版 daemon（60832）或连接器。

## 来源与范围

- 源码候选 `f6e6e81b`。发布准备 PR [#443](https://github.com/zhoushoujianwork/easyeda-agent/pull/443)（版本同步、Changelog 与定向验收材料）
  合入 `dev`（`83e3c6fc`），冻结为 `release/v1.24.0`，经发布 PR
  [#444](https://github.com/zhoushoujianwork/easyeda-agent/pull/444) 合入 `main`，合并提交
  `72290fb8b502c098ec477e87365f7d1c8a45da79`（源码树与发布分支相同）。
- 变更见 `extension/CHANGELOG.md` 的 `[1.24.0]`：原理图布局的自动分组、直连线解耦、无名导线命名与全工程查重、短接符、整页适配与
  落地硬门预判；`sch check` 对按标签连接的模块不再报外围未直连；导线连通按真实线段判断；`sch place` 旋转角复核（#423）、
  `sch page-rename` 拒绝报告（#421）；PCB 叠层类型校验（#402）、过孔锁定保留精确尺寸与 `pcb via-modify`（#403）、
  封装定位孔 `footprintHoles`（#406）及若干 PCB 修复。
- 连接器运行时有变化，用户需更新连接器，按中版本发布。

## 合入与检查

- 本机（macOS arm64）最终候选 `f6e6e81b`：`go vet`、`go test`（6564 个测试 pass / 0 失败 / 1 平台限定 skip）、
  连接器 1470 项、`tsc`、`make agent-check skill-check release-script-test` 通过。
- 定向验收 M1、S1、S2、F1、F2、F3、E1、N1、L1、R1 全部 pass；完整设计 E2E 按用户选择延期（not-run）。
  报告见 [evidence/v1.24.0/test-report.md](evidence/v1.24.0/test-report.md)。
- 验收中发现并修复一个缺陷：留在原位的短接符被算进旁边区的实测框，落地复判误报（PR #442）。
- 验收中途另一会话更换了 DEV 的工具包并重启 daemon，打断了一次落地；页面用写入前检查点恢复后重跑。
- **独立复核**：独立 Agent 只读复核证据与原始记录。第一轮 `fail`（四处阻断：F3 旋转角表述与记录相反、E1 两句没有记录支撑、
  S2 引脚数写错、`SHA256SUMS` 覆盖不全），修正后第二轮 `pass`。

## 正式发布及验证结果

- [v1.24.0](https://github.com/zhoushoujianwork/easyeda-agent/releases/tag/v1.24.0) 于 2026-12-03T12:28:10Z 发布，
  非草稿、非预发布，GitHub Latest 指向本版。附注标签对象 `0d5e0bfb4aaf7824969c054aa8ac518aa1ff745e` 绑定
  main 合并提交 `72290fb8`。
- 第一次执行 `make release` 在构建阶段失败（新建的发布工作树没有安装连接器依赖，`tsc: command not found`），
  没有打标签也没有上传；`npm ci` 后在同一提交重跑成功。
- 12 个资产（五平台 CLI、连接器 `.eext`、`skills.tar.gz`、`easyeda-agent-dsh.tgz`、安装脚本、`checksums.txt`、
  `test-evidence.zip`）。发布后重新下载全部资产，`shasum -c checksums.txt` 11 项通过，远端 `checksums.txt`
  （SHA256 `a4252afd…`，940 字节）与本地构建逐字节一致：

| 资产 | SHA256 |
| --- | --- |
| easyeda_darwin_amd64 | 29e6c8618f727ff1dc530c1905afc416ba5f7d0b780d5adc0eebc6379882f4ce |
| easyeda_darwin_arm64 | 71cb12d2bbce3370d71bfe3f1a8ce06c5fccbc0e6bd3ea01c13ac8004bed10ba |
| easyeda_linux_amd64 | 8cf59a9a8deafbda94f712f1734d9aa943eb884e6e1b942c9b8ddb9fba85fe34 |
| easyeda_linux_arm64 | e636423298f1a462d778a6b4d305a2c7b967a8262efb4d53ed83092b76af896f |
| easyeda_windows_amd64.exe | 34fb2696cc0d903b7948a9540b28dd7d5bf5f97cd5b59c127a3b18393457cb79 |
| easyeda-agent-connector.eext | 035be5536d751d5d431ea9f5fa32147bdfaa8c0b9e0edc62892dc21b000f7a58 |
| skills.tar.gz | d0ceed99db28b94754c736dd9ed78c7acc825cd4e416453a9585eb7f04d47052 |
| easyeda-agent-dsh.tgz | 493407d6c3cd4753984b15b8db23587c64f202bd9d2b71c37800250864c06ec7 |
| install.sh | ffa54418416b1f93351c8eb30917ebc05338a99e8a2199b130e7d2d4342ac21e |
| install.ps1 | 58b408b01e4fe90d8350e75c7d364e4f9252bac7fb8c0b7cd95635770b3d21bc |
| test-evidence.zip | dea249db666e08e99d59bcab546075a3f4959585f3253fcfeca8e7254e945810 |

- 下载的 macOS arm64 CLI 报 `easyeda-agent v1.24.0`。
- 安装冒烟与升级路径（`install.sh`、`easyeda update`）本轮未执行。
- EdaDesk 0.2.7 内置本版；正式槽位的复验结果记在 edadesk 的 0.2.7 发布记录里。

## 已知限制

- 无名导线自动名“占用的名字在另一页”、写着两个网络名的导线按网表取名、旋转过的短接符，只有单元测试。
- #402 的宿主拒绝路径、#421 的两页已打开时被拒绝、#423 的 `notApplied` 路径、#406 的真实定位孔，本机复现不出或没有样本，只有离线测试。
- 同一页面不带新开关规划，v1.23.0 给出 blocked、本版给出 pass，没有定位是哪项改动造成的差异。
- 重画分区框时不把短接符算进框的范围。

## 外部市场状态

- ClawHub：返回 `Published easyeda-agent@1.24.0`；公开 latest 是否已切换未核对。
- SkillHub、DSH 插件市场：未核对。
- 立创连接器市场：本版 `.eext` 尚未上传。
