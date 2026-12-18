# v1.27.0 定向验收报告

源码候选 `20aabb9534a875e892f9cf690029ad91ad6914a1`；现场宿主为 EdaDesk DEV（`127.0.0.1:60833`），EasyEDA Pro 4.1.128。范围与起点见 [baseline.md](baseline.md)，用例见 [test-cases.md](test-cases.md)。
原始记录在本地被 git 忽略的 `artifacts/v1.27.0-logs/` 下：`live/`（16:03–16:08 UTC 补跑，144 个文件，每条命令有 `.cmd`、`.out`、`.exit`，自带 `SHA256SUMS`，其自身 SHA256 `9fbf99c2ddaea1cd…`）、`issue-verify/`（同日 02:38–05:35 UTC 的 DEV 验证摘录）、`m1/`（自动测试日志）。`SHA256SUMS-all` 覆盖其余全部文件。

## 用例结果

| ID | 结果 | 实际证据与边界 |
| --- | --- | --- |
| M1 | pass | 在 Linux 容器里对候选做的干净 clone（`git rev-parse HEAD` = `20aabb95…`；`git status --porcelain` 为空只在终端查看，没有另存，`make build` 版本串无 `-dirty` 可作旁证）：`make build` 0，`make skill-check agent-check` 0，`go test ./... -count=1` 0（17 个包 ok，0 FAIL），连接器 `npm test` 1496 pass / 0 fail，`mcp` `npm test`（设置 `EASYEDA_BIN`）12 pass / 0 fail（`m1/status.txt`、`m1/*.log`）。构建出的 `bin/easyeda` 版本串 `v1.26.1-22-g20aabb95`。<br>边界：自动测试在 Linux 上跑，不是发布 Mac；发布构建由 `make release` 在 Mac 上重新执行。 |
| F1 | pass | 工具包 `1.26.3-dev.7`（源码 `1db8beaf`，候选的祖先）：<br>• #512：以 `Origin: https://evil.example.com` 连 `/eda` 返回 403，daemon 日志记 `request Origin "evil.example.com" is not authorized`（`issue-verify/510-origin.txt`）。<br>• #503：`sch route` 提示 `easyeda pcb route`；`pcb rout` 列出 5 个候选；`lib datasheet --lcs` 提示 `did you mean --lcsc?`；不带全局参数的 `datasheet` 提示 `easyeda lib datasheet`（这一条没有记录退出码；带 `--window` 等全局参数时先报 `unknown flag: --window`，没有给候选）；其余三条 exit 1（`issue-verify/462-suggest.txt`）。<br>• `3a04dbdf`：CH224D（C3975094）、CH224Q（C46061833）的加密手册均读出 353,846 字节和逐页文本，exit 0（`issue-verify/467-datasheet.txt`）。<br>• `79bbb9cf`：ceshi PCB1 上 `pcb net-path J1.A4B9→J1.B4A9` 得到 `connected:true`、exact-centerline、2 过孔；`J1.A1B12→J1.B1A12` 给出明确原因（铺铜不计入），不再报 #473 原文中的 `POLYGON pad geometry is not supported`（`issue-verify/473-netpath.txt`；该文件本身不含焊盘形状，这些焊盘为多边形 SMD 焊盘的依据是 issue #473 原文）。<br>边界：F1 用的是 `1db8beaf` 构建，`1db8beaf..20aabb95` 只多了 #513、#515，不在这些命令路径上；本次未在 `20aabb95` 构建上重跑 F1。 |
| F2 | pass（带 1 项观察） | 工具包 `1.26.3-dev.9`（源码即候选）：<br>• 补跑（`live/`）：临时页 `4dc32fea1f2e8c47`（改名 VERIFY515-tmp），U6 = AMS1117-3.3 放在 (300,300)；USB_5V 电源旗接 U6.3（`--direction left`），VERIFY_515 标签接 U6.4，`verified:true`（`03c-*`）。<br>　`group-move --group g1 --dy -5`：exit 0，“网表逐引脚一致、无新增 bridge”（`03d-group-move.out`），该路径只出文字摘要。<br>　`group-move --ids`（器件+旗+两根桩线）`--dy -5`：`ok:true`、exit 0，`movedFlags` 含 USB_5V（`557c239c→02f79766`），`movedLabels` 含 VERIFY_515（`e9cb626b`）与旗桩线的隐藏 Name（`recreatedByHost:true`），电气自检网表逐引脚不变（`03d-group-move-ids-2.out`）。<br>　`sch save` 成功后 `doc reload` 返回 `status:passed`、`saved/closed/reloaded`（`03e-sch-save.out`、`03e-doc-reload.out`）。重载后新回读：U6 (300,290)，USB_5V 旗 (225,280)，VERIFY_515 标签 (375,290)；connectivity 为 U6.3→USB_5V、U6.4→VERIFY_515，与移动前一致（`03e-list-after-reload.out`、`03e-connectivity-after-reload.out`、`03c-connectivity-before.out`）。<br>• 早先验证（`issue-verify/official/`，05:15–05:16）：同类场景两次 group-move 都 `ok:true`，旗 USB_5V 随移，可见标签 VERIFY_514 出现在 `movedLabels`。<br>• #499：对一个真实存在的旧测试工程 `--dry-run` 返回 `supported:false`、`hostStatus:unsupported`、`hostVersion:4.1.128`、`reason:HOST_DELETE_PROJECT_NOOP`，并给出“在工程列表手动删除”提示，`deleted:false`（`issue-verify/496-delete-dryrun.txt`，工具包 `1.26.3-dev.7`，已含 #499）。<br>**观察项（已知限制，issue #516）**：重载后 VERIFY_515 导线上出现第二个可见 Name 属性 `f8108e2fb9f2e95f`，位于导线中点 (360,290)，值 VERIFY_515；它只出现在 `03e-list-after-reload.out`。第二次 `--ids` 移动（16:06:25）到 `sch save`（16:06:31）之间没有属性回读，所以无法区分它是在移动写入时产生，还是在保存/重载时产生。该标签在 `movedLabels` 中没有 `recreatedByHost`/`updatedInPlace`，说明走的是新建分支；一种可能是宿主重建导线时在中点自带一个 Name，因不在目标位置连接器又新建一个，两者叠加。网络与连通不受影响。来源未定位，没有在 v1.26.2 上做对照，不当作已排除，也不当作已证明是旧问题。 |
| E1 | pass | • #514 原始复现（issue #514，工具包 `1.26.3-dev.8`，源码 `53106541`，不含 #515）：带旗整体移动几何成功，却返回 `ok:false`、`Expected one new matching Name attribute; found 0`。本候选同类操作返回 `ok:true`（F2）。<br>• #496 原始复现（issue #496，工具包 `1.26.1-dev.3`，不含 #499）：dry-run 返回 `supported=true`、`preflightVerified=true`，实删 `officialReturn=false`、工程数 105→105。本候选 dry-run 直接返回 `supported:false` 与手动删除提示（F2）。<br>边界：负对照取自 issue 中的原始记录，没有把旧连接器装回本候选环境复跑。 |
| N1 | pass | • 旗默认方向违反引脚出线方向：`ok:false`，geometryGuard `pin-exit-direction` ERROR，未写入（`03c-connect-flag.out`、`.exit`）。<br>• `group-move --ids` 漏传旗 id：电气自检报 USB_5V 消失、新增 `$28N6`，exit 1（`03d-group-move-ids.out`）；随后 `sch checkpoint restore` 回滚。restore 输出自带告警“Snapshot restore was not confirmed…”，并含 `sourceEqual:false`、`persistenceVerified:false`、`deviceAttributeReset:2`（`03d-ckpt-restore.out`）；之后的新回读与回滚前的 `--group` 移动后状态一致：`03d-after-summary.txt` 与 `03d-after-restore-summary.txt` 字节相同，完整列表 `03d-list-after-group-move.out` 与 `03d-list-after-restore.out` 只差图纸的 `@Update Time`。<br>• `project delete --project-uuid 00000000000000000000000000000515 --expected-name VERIFY515-nonexistent --dry-run`：`ok:false`、`PRECONDITION_REFUSED`、“no deletion attempted”，exit 1；ceshi 工程信息前后除请求 id、时间、seq 外相同（`05-*`）。 |
| L1 | pass | 按 id 删除临时页（`04-page-delete.out`，自带告警“could not certify mutation/save document identity… autosave was not armed”，并回读到该页已不在页列表）后 `sch save` 并 `doc reload` P1：页列表只剩 P1（`04-sch-pages-after-reload.out`）；P1 摘要与起点字节相同（`02-p1-summary.txt` = `04-p1-summary.txt`，`9f22d0f1…`）；PCB1 44 件除响应头的请求 id、时间、seq 外完全相同（`02-pcb1-list.out` 对 `04-pcb1-list.out`）。<br>边界：easyeda-agent 本地组存储里留下一个指向已删页的虚拟组 `g1`，不在工程内。 |
| R1 | pass | `issue-verify/official/prepare.json`：`kind:local-dev`、`version:1.26.3-dev.9`、`sourceRevision:20aabb95…`、`sourceBranch:dev`、`sourceDirty:false`，三个资产 SHA256 见 baseline。`install-result.json`：`action:upgraded`、`aligned:true`，CLI `v1.26.3-dev.9`（SHA256 `80fec3f9…`）。补跑开头与结尾的 health（`live/01-health.out`、`06-health-final.out`）：daemon `v1.26.3-dev.9` PID 87644、连接器 `1.26.3-dev.9`、窗口 `576017a9…`、`host.kind=edadesk`；运行时清单 `sourceRevision 20aabb95…`（`live/01-runtime-manifest.txt`）。 |
| E2E | not-run | 用户批准的范围是定向现场验收加全量自动测试，完整设计 E2E 延期到 follow-up，本次没有执行，不能用 F1、F2 等定向用例代替。 |

## 现场回读

- #515 的写入在 ceshi 的临时页 `4dc32fea1f2e8c47` 上进行，CLI 固定 `--ports 60833-60833`，用 `--window 576017a9-8e78-4478-a2d7-f4657a6ea32a` 指定 edadesk 窗口，并设置 `EASYEDA_NO_AUTOSTART=1`、`EASYEDA_SKILL_PRESERVE=1`。
- 写入后执行 `sch save` → `doc reload`（16:06:33–16:06:36 UTC，`status:passed`）→ 新回读 `sch list` 与 connectivity；清理后对 P1 执行 `sch save` → `doc reload` 再回读页列表与器件。
- 窗口在补跑全程保持同一 windowId，`pageVisibility: hidden`，没有把应用切到前台。
- 未现场验收：紧凑布局 #504、#506–#509、#511；原理图检查 #513；#514 的第二条验收“真丢 Name 时仍报错”（只有单测）。这些项只有 M1 自动测试，不计入本报告的 pass。

## 失败与修复记录

- 补跑中第一次 `group-move --ids` 是执行者漏传了旗的 id（操作失误，不是产品缺陷），被电气自检拦下并用 checkpoint 回滚，见 N1。
- 旗第一次用默认方向被 preflight 拒绝，改用 `--direction left` 后成功，见 N1。
- 观察项“重载后多出第二个可见 Name 属性”见 F2，来源未定位，已开 issue #516，发布说明列为已知限制。
- 现场没有出现需要修改代码的失败。

## 独立复核

复核者是另起的子 Agent，没有参与验收执行。复核全程只读：没有连接 daemon、编辑器或网络服务，也没有运行 easyeda / edadesk 命令；只用了 git、sha256sum、`python3 -I`，并用 `gh api` 只读拉取 issue。没有在干净 clone 里重跑 M1。

- **核对内容：**
  - `live/SHA256SUMS` 143 项和 `SHA256SUMS-all` 175 项全部校验通过，`live/SHA256SUMS` 自身哈希为 `9fbf99c2ddaea1cd…`；报告表中 31 个前缀逐项一致。
  - 用 git 确认候选 `20aabb95` 是 `origin/dev` 的 HEAD，并包含 #499、#503、#504–#513、#515 及 `3a04dbdf`、`79bbb9cf`（经 PR #505 合入）。v1.26.2 之后的改动涉及 `extension/src/actions.ts`、`project-delete.ts`，按中版本发布成立。`1db8beaf..20aabb95` 只涉及 #513、#515 的文件，不在 F1 的命令路径上。
  - `53106541` 不含 #515，`48efce4e` 不含 #499；issue #514、#496、#473、#467、#462、#510 的原文与 E1、F1 的描述一致。
  - 用 Python 解析 F2、N1、L1 的原始 JSON。重载后 U6、旗、标签的坐标和 connectivity 与报告一致，重载前后网络不变。checkpoint 回滚前后的完整列表只差图纸的 Update Time。P1、PCB1 的前后列表除响应头外完全相同，页列表只剩 P1。
  - R1 的安装回执、运行时清单与首尾 health 一致。M1 五项日志都是 0 退出：17 个 go 包、连接器 1496、mcp 12 全部通过。
  - 三份入库文档中没有个人路径或凭据。
- **结论：pass，没有阻断问题。**
- **非阻断发现与已作的修正（执行者按复核意见修改，改动的事实都是复核者已核对过的）：**
  - F2 观察项：第二次 `--ids` 移动到保存之间没有回读，重复 Name 的来源无法区分，措辞已改为来源未定，引用跟进 issue #516。重复的 Name 在导线中点 X=360，对应标签走的是新建分支，可能是宿主自带的中点 Name 与连接器新建叠加所致。
  - N1：补充 checkpoint restore 自带的告警，以及 `sourceEqual:false`、`persistenceVerified:false`、`deviceAttributeReset:2`。
  - L1：补充 page-delete 的身份认证告警。
  - F1：更正 `datasheet` 的退出码说法；注明多边形焊盘形状只依据 #473。M1 注明 `git status` 没有另存。
  - baseline：更正 F1 宿主为 edadesk `f4ed12e2`、PID 50745，补上 #505。
  - 边界：补充 #514 “真丢 Name 仍报错”未做现场验证。
  - 待办：Changelog 和 `scopeDecision` 的日期、来源在发布准备 PR 中补齐。
- 范围内 pass 只代表 schema 3 `cli-fixes` 的定向验收；#504、#506–#509、#511、#513 只有自动测试，完整设计 E2E 保持 not-run。

## 可追溯证据

`artifacts/v1.27.0-logs/` 不入库。报告引用的主要文件（SHA256 前 16 位）：

| 文件 | SHA256 |
| --- | --- |
| live/SHA256SUMS | 9fbf99c2ddaea1cd |
| m1/status.txt | b841f87b9af9c1b0 |
| live/01-health.out | 3991994a252fdb8a |
| live/01-runtime-manifest.txt | 44ac25f2b88278e5 |
| live/02-p1-summary.txt | 9f22d0f132f999e0 |
| live/04-p1-summary.txt | 9f22d0f132f999e0 |
| live/02-pcb1-list.out | c843ed9c2aa58dd2 |
| live/04-pcb1-list.out | 022eb5423e7714e2 |
| live/03c-connect-flag.out | 95d5c313e24f4355 |
| live/03c-connect-label.out | 0acb9e97bc02a44f |
| live/03c-connectivity-before.out | 3d1347edb03cb8c7 |
| live/03d-group-move.out | 7b181fb342eddb0a |
| live/03d-group-move-ids.out | 2f223005878de772 |
| live/03d-ckpt-restore.out | 54af6e7381a3cbbe |
| live/03d-group-move-ids-2.out | 7c8cff5311e56b45 |
| live/03e-sch-save.out | 4cce882525716d2d |
| live/03e-doc-reload.out | 297f89ab4fdad13c |
| live/03e-list-after-reload.out | 94b6a294c84d82f9 |
| live/03e-connectivity-after-reload.out | 85cf6eb6a9e2dd7a |
| live/04-page-delete.out | f5d328bae385cf8b |
| live/04-sch-pages-after-reload.out | c223c0adf3b6e0a0 |
| live/05-project-delete-dryrun.out | 6c1d3d17d2c02768 |
| issue-verify/official/prepare.json | 25e69dc67c59a132 |
| issue-verify/official/install-result.json | 905106987c567407 |
| issue-verify/official/514-group-move.json | d26737bf11698d79 |
| issue-verify/official/514-group-move-2.json | 8021d4ee2222bc50 |
| issue-verify/510-origin.txt | a9f96c99237c5df5 |
| issue-verify/462-suggest.txt | 85f0e15ce01861e6 |
| issue-verify/467-datasheet.txt | 79923219739901ba |
| issue-verify/473-netpath.txt | 2403fd2723c363d5 |
| issue-verify/496-delete-dryrun.txt | 605ee90c795179b1 |
