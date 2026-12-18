# v1.27.0 验收基线

## 候选

- 源码候选：easyeda-agent `dev` `20aabb9534a875e892f9cf690029ad91ad6914a1`。
- 上一正式版：`v1.26.2`（`c19e269acee1337623a4f5bff6eadd6fab47fb88`）。
- 版本判定：#499（工程删除宿主能力判定，`extension/src/project-delete.ts`、`actions.ts`）与 #515（`schematic.group.move` 网名属性重放，`actions.ts`）改了连接器运行时，因此按中版本 `v1.27.0` 发布。版本号同步与 Changelog 在同一发布准备 PR 中提交；本目录只放验收材料。

## 本版范围（v1.26.2 之后合入 dev 的改动）

| PR / 提交 | 内容 | 本次验收方式 |
| --- | --- | --- |
| #499（`23e38e17`） | 连接器：已知 no-op 宿主（4.1.78、4.1.128）上 `project delete` 标为 `supported:false` 并提示手动删除；CLI 在 `officialReturn=false` 时附加提示 | 现场 F2（dry-run），N1 |
| #515（`20aabb95`） | 连接器：`sch group-move` 带旗整体移动时，宿主自行带回或原地更新的 Name 属性不再误报失败 | 现场 F2（含保存→重载→新回读），E1，N1，L1 |
| #512（`1db8beaf`） | 安全：外部布线器路径改走环境变量不进 shell；daemon `/eda` WebSocket 校验 Origin | 现场 F1（伪造 Origin 被拒），M1 |
| #503（`64cc6205`） | 未知命令与参数给出最接近的候选 | 现场 F1，M1 |
| `3a04dbdf`（经 PR #505 合入） | `lib datasheet` 打开只设所有者密码的 AES-256 加密手册（#467） | 现场 F1，M1 |
| `79bbb9cf`（经 PR #505 合入） | `pcb net-path` 直边多边形焊盘按精确轮廓判定接触（#473） | 现场 F1，M1 |
| #504、#506–#509、#511 | 紧凑布局：`sch check` 提示下一步、未落地算不通过并非 0 退出、`compact-waive` 书面豁免、保留区直连导线、`zone-arrange --out`、Skill 命令 | 只有自动测试（M1）；本次未现场验收 |
| #513（`53106541`） | 原理图检查看见横放电源旗的名字重叠 | 只有自动测试（M1）；本次未现场验收 |

## 现场宿主与起点

- 宿主（F2、N1、L1、R1）：EdaDesk DEV（`/Applications/edadesk Dev.app`，App 1.1.3 版本号，源码 edadesk `dev` `ee9855d3059cf16ebb9648256a0c8acbb4ba9751`），profile `edadesk-dev`，daemon 端点固定为 `127.0.0.1:60833`，EasyEDA Pro 4.1.128。窗口始终在后台（`pageVisibility: hidden`）。
- 工具包（F2、N1、L1、R1）：本地 DEV 快照 `1.26.3-dev.9`，由候选修订 `20aabb95` 构建，`sourceDirty:false`，bundleSha `9871f6084e58181a4c14ecc059997d0cf8c83c760da74fac7525a3b6052adffb`，经 `runtime:local-dev-request-install` 安装，回执 `action: upgraded`、`aligned: true`。
  - `easyeda_darwin_arm64` `80fec3f9e86d52c545d979fd203f085998323ed8d58e7a5bf337e889ed3c45f2`
  - `easyeda-agent-connector.eext` `cac621d85fd710305d08f982c8e5af61f214e8896ca5509f863f0fd1c917fbd2`
  - `skills.tar.gz` `3fedb71ae2a2351e743c815a19ff57564c4568273e2a2888f220e8e72467f004`
  - 回读：CLI、daemon（PID 87644）和连接器都是 `1.26.3-dev.9`，窗口 `576017a9…`，`host.kind=edadesk`。
- 工具包（F1）：同一 DEV 槽位上较早的安装，宿主 edadesk `dev` `f4ed12e2518ccea60e1cce89602b2a7ffcf43673`（payload `274527fb…`），快照 `1.26.3-dev.7`，daemon PID 50745，窗口 `5eb989de…`，源码 `1db8beaf`（候选的祖先，包含 #499、#503、#512、`3a04dbdf`、`79bbb9cf`）。`1db8beaf..20aabb95` 只多了 #513（原理图检查）与 #515（group-move），不涉及 F1 所测的命令路径。
- 测试工程：一次性工程 `ceshi`。起点：原理图只有 P1 一页（`6abf3fbf13dc52f0`，45 个器件），PCB1 44 个器件。#515 的写入全部在新建的临时页上进行，结束后删除。
- 所有 CLI 调用设置 `EASYEDA_NO_AUTOSTART=1`、`EASYEDA_SKILL_PRESERVE=1`，加 `--host 127.0.0.1 --ports 60833-60833`，并用 `--window` 精确指定 edadesk 窗口。工程写入全部用类型化命令，没有用 GUI 编辑。
- 现场时间（UTC）：F1 2026-12-18 02:38–02:42；12-18 的 #514 首次验证 05:15–05:16；本次补跑 16:03–16:08。
