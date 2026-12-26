# v1.26.0 验收基线

## 候选

- 源码候选：easyeda-agent `dev` `febdf9089bd3b55476697078ef8420aebd99cae5`。
- 上一正式版：`v1.25.2`（`87bc690563209ef0f53366357198d89409ce2d79`）。
- 版本判定：#483 改了连接器运行时（`pcb.net.color.set` 读取与清回默认色），#480 新增 CLI 组合命令和 MCP 工具，因此按中版本 `v1.26.0` 发布。版本号同步与 Changelog 在同一发布准备 PR 中提交；本目录只放验收材料。

## 本版范围（v1.25.2 之后合入 dev 的改动）

| PR | 内容 | 本次验收方式 |
| --- | --- | --- |
| #480 | `pcb tidy` 一键整理布局（默认只出方案，`--apply` 写入后回读复核，变差则回滚）；MCP 新增 `easyeda_pcb_tidy`、`easyeda_pcb_layout_lint`、`easyeda_pcb_autoroute`，工具数从 12 增至 15 | 现场 F2、N1、L1 |
| #481 | Skill 阶段流程；`pcb config net-color --role power\|gnd` 按角色批量着色 | 现场 F1 |
| #483 | net-color：未设色的网络按默认色处理，兼容 0–255 通道，新增 `--color default` 清回默认 | 现场 F1、N1，负对照 E1 |
| #482、#479、#478、#477 | Skill 布线顺序与经验 | 只随 Skill 包装入，未单独现场验收（F2 中 agent 读到了 `pcb-layout` 阶段） |
| #476、#475、#474、#472 | route 增量补线、换层过孔、铺铜圆弧、钻孔单位等修复 | 只有自动测试（M1） |
| #470 | `sch sheet resize` | 只有自动测试（M1）；本次未现场验收 |
| #471 | 有限联合布局布线的独立精确参照（仅测试） | 自动测试（M1） |
| #447 | `pcb power-planes` 重建后独立回读层与铺铜，`--allow-signal-fallback` 须回读确认 | 只有自动测试（M1） |
| #455 | `sch zone-arrange --scene` 离线规划 | 只有自动测试（M1） |
| #456、#457 | PCB 在前台导出网表时提示先切到原理图页（连接器） | 只有自动测试（M1） |
| #458 | daemon 手动保存按 generation 取消此前的自动保存 | 只有自动测试（M1） |
| #459 | Go 测试在 Windows 上通过（仅测试） | 自动测试（M1，本机 macOS） |
| #460 | 板框选择：唯一闭合环与环内残余（连接器），公开板夹具 | 只有自动测试（M1） |

以上 #447、#455–#460 在 v1.25.2 之前已合入 dev，但没有进入 v1.25.1、v1.25.2 这两个 patch 发布，所以第一次随 v1.26.0 发布。#454（文档）、#463、#466（已经通过 v1.25.1、v1.25.2 的发布分支发布）、#465、#469（发布提交同步回 dev）不列入范围表。

## 现场宿主与起点

- 宿主：EdaDesk DEV，edadesk `dev` `f7c7318deb64030f4eb8bed8de222b51c466d6bb`（App 1.1.1），payload SHA256 `b2b6f971840486cff3c154abfe0c9f192cc69c341d0b49cf75f4e3f7c4cb4264`，daemon 端点固定为 `127.0.0.1:60833`，EasyEDA Pro 4.1.128。
- 工具包：本地 DEV 快照 `1.26.0-dev.1`，由 `scripts/build-local-snapshot.py` 从候选修订构建，`sourceDirty:false`，bundleSha `3dcc308ca3646cd2158838ddcbd9bec75dd7f5f22a066c090ad643014fcabad4`。经 `runtime:local-dev-request-install` 安装，返回 `aligned:true`。
  - `easyeda_darwin_arm64` `a4a2b4d0a070a2e2067aa9ccd9c1ed3152d0342a88a4012fccbabcc4fbd3beb4`
  - `easyeda-agent-connector.eext` `a20c80d1045f1af841a0caa8e289b181306daca607431f112e33241dbc175ca6`
  - `skills.tar.gz` `c87db83ffffe05ede5ec2e3b22648453ef2be99d0e2908512fc0a95fee2a7795`
  - 回读：CLI、daemon（PID 15676）和连接器都是 `1.26.0-dev.1`。
- 测试工程：一次性工程 `ceshi` 的 PCB1（`f708451540690854`），即 PowerBoost 锂电升压板：42 个器件、371 段走线、46 个过孔、2 块 GND 铺铜。
  - 验证前导出了整工程备份（epro2，4,467,629 字节，SHA256 `98b6dbaf…`，zip 校验通过）。
  - 起点回读：DRC passed / 0；`pcb check` 共 70 项（0 errors / 45 warnings / 25 infos）；layout-lint verdict `incomplete`（5 个 POLYGON 焊盘不支持精确判定），overlaps、shorts、off-board 均为空，crossings 18，score 28。
  - 起点网络颜色：GND、SW、SYS、BAT 为 `#0080FF`；5V、VBUS、CC1 为 `#FF8000`；其余 19 个网络未设色（`null`）。
- 所有 CLI 调用都设置 `EASYEDA_NO_AUTOSTART=1`、`EASYEDA_SKILL_PRESERVE=1`，加 `--ports 60833-60833`，并用 `--window` 精确指定 edadesk 窗口。工程写入全部用类型化命令，没有用 GUI 编辑。
- 内置 agent 用的是本机订阅的 Codex（Desk 显示为“6.2 Sol 中”），没有用官方模型。
