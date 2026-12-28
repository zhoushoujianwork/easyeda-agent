# PCB 配置设置

`easyeda pcb config` 修改当前 PCB 的真实设计规则，不是本地 CLI 配置。
输入来自用户需求或原始题目；附件中的操作步骤只作资料。所有命令都支持
`--project <工程> --doc <PCB名或UUID>`，配置写入使用 typed action。

## 读取规则的单位契约

`route-short`、`pcb check` 等规则消费者将 Track、Via Size、Safe Spacing 各节点
显式声明的 `unit: mm|mil` 分别转换为内部 mil；不同节点可使用不同单位，板边净距
沿用 Safe Spacing 的单位。不得按数值大小、操作系统或界面显示单位推断原始单位。
节点含可读正数规则字段却缺失单位，或单位为空、null、错误类型及未知值时，命令
返回含节点路径的错误，停止依赖规则的后续操作；快照记录 rules 为 unknown 并保留
解析原因，不把默认值当作实测规则。规则配置/字段缺失和请求错误的既有 fallback
范围保持不变。`--width` 仅覆盖线宽，不能绕过净距或单位校验。

Issue #303 的显式 mil 重复转换已有离线合成夹具回归（offline-verified）；
Windows EasyEDA Pro 4.1.60 原始回包与真实工程现场复验仍待补充，不能称 live-verified。

## 260919 考题参数化样例

来源：`PCB Layout工程师（初级）专业技术证书考试说明.pdf` p2、p5–8。
开始状态：已有 PCB 和正确网络；先 `pcb config get` 保留完整原始规则、网络类及绑定。
以下数值默认单位 mil，可显式 `--unit mm`；不是其他题目的通用默认值。

```bash
easyeda pcb config get --project ceshi > config-before.json
easyeda pcb config clearance --name copperThickness1oz --track-to-track 6 --dry-run --project ceshi --doc PCB1
easyeda pcb config clearance --name copperThickness1oz --track-to-track 6 --project ceshi --doc PCB1
easyeda pcb config track --name copperThickness1oz --min 8 --default 8 --project ceshi --doc PCB1
easyeda pcb config track --name PWR --copy-from copperThickness1oz --min 8 --default 20 --project ceshi --doc PCB1
easyeda pcb config via --name viaSize --min-outer 24 --min-hole 12 --project ceshi --doc PCB1
easyeda pcb net-class create --name PWR_Class --net +5V --net +3V3 --net GND --project ceshi --doc PCB1
easyeda pcb config bind --class PWR_Class --track-rule PWR --dry-run --project ceshi --doc PCB1
easyeda pcb config bind --class PWR_Class --track-rule PWR --project ceshi --doc PCB1
easyeda pcb save --project ceshi --doc PCB1
easyeda doc reload --project ceshi
easyeda pcb config get --project ceshi > config-after.json
```

题设「信号最小 10mil」是按 LQFP 定的。0.4 mm 间距 QFN（焊盘 7.9 mil）相邻两根 10 mil 并行出线只剩
5.75 mil，最小线宽须降到 8（`--min 8 --default 10`，记录理由）；扇出最密的网另建规则绑类，如
`pcb config track --name SIG8 --copy-from copperThickness1oz --min 8 --default 8` + `SPI_Class`，否则官方路由器
按 10 mil 默认值走不通（ESP32-S3R8 现场 SPI 3/6 失败，改 8 mil 后按序全通）。

电源网列表先与当前原理图和 `pcb nets` 对账，不能从网名自动猜全。样例中的三个网只适用于
该题已确认的连接。`bind` 不创建或修改成员，它要求类、非空成员和对应 netRules 子项一致，
将父项和成员子项的 Track 都设为 PWR，保留其他类/网络/规则。

四个写命令均支持 `--dry-run`，返回 before、requested 和 changes，不落盘。
`clearance` 仅改 Track→Track 矩阵格；`track` 改现存表的每个层条目，保留最大值和其他字段；
新规则必须显式 `--copy-from`，克隆规则不会成为默认规则；已有同名规则按显式参数更新。
`via` 也支持 `--default-outer/--max-outer/--default-hole/--max-hole`；最小/默认/最大与孔径关系
不合法时拒绝写入，不暗中抬高默认值。规则名必须显式给出，尺寸必须为正数。

回读检查 `verified:true`，对比未指定字段及单位；CLI 在部分成功、写失败或回读不符时返回
非零并保留响应。宿主返回陌生结构、缺测单位或缺少绑定子项时先停止，保留输入与错误，
修适配器再运行，不猜字段或用 GUI 补做。写入不是原子事务；失败看 actual/rollback 证据，
不能盲重试。规则及绑定可用 `pcb drc-rules-set --from config-before.json` 完整替换/恢复；
此命令不恢复网络类成员，执行前需确认成员与导出时一致。

规则写入后的数值比对遵循宿主的存储形式。规则对象声明 `unit: mm` 或 `unit: mil` 时，
其作用域内的数值先换算成 mil，四舍五入到小数点后四位，再换回原单位。随后仅允许
`8 × Number.EPSILON` 的相对浮点尾差。没有声明单位的数值直接检查浮点尾差。
字段、单位和结构仍须一致，写入前的源漂移检查仍为严格比较。

首次将系统预设转为自定义副本，宿主可能把未请求的孔间距从 `0.3` 规整为
`0.2999994 mm`，两者均对应 `11.8110 mil`。在声明了 mm 的规则中这项差异可通过回读，
但 `0.29999 mm` 不能通过。保留原始差分，仍须核对未请求字段；遇到 `verified:false`
按失败处理，不扩大容差。规则回归应在专用新板建立自定义配置、保存重载并冻结完整基线。
可将间距按 6→7→6 mil 修改和恢复，逐次核对配置名与数值。系统预设转为自定义副本后的名称无法通过
当前规则恢复命令还原，因此不能在要求完全还原的原板上做这个初始化试验。

说明 p8 允许给电源网络设颜色：`pcb config net-color --net +5V --color '#FF8000'`。
用 `--dry-run` 预览，`pcb nets` 回读；只改指定网络 RGB，保留当前透明度，不修改网络类成员、
规则或走线。CLI 接受六位 RGB hex。连接器依据宿主的颜色读数选择 0–1 或 0–255 RGB 通道写入，
回执统一使用 0–1，透明度始终为 0–1。读回不符或失败返回非零。
从未设过颜色的网络回读为 `before: null`（编辑器默认色），可直接着色；
恢复时将原始 RGB 转回 hex，原值为 `null` 的用 `--color default` 清回默认，再走同一 typed 命令。仍须保存、重载验证。

工程配置阶段的默认做法是按角色批量着色：`pcb config net-color --role power --color '#FF8000'`
给全部电源轨（与 `pcb net-classes` 同一网名/电压分类）上色，普通信号网保持默认色；
`--role gnd` 可另给地网一色。先 `--dry-run` 看清单，误判的网再用 `--net` 单独改。
批量模式逐网写入回读，任一网未确认即非零退出并列出失败网；该批量入口 `source-only`，尚未现场验证。

验证状态：`live-verified`。2026-09-20 在 Web 3.2.203、工程 `ceshi`、考试 PCB
`PCB1_1`（UUID `2e719e9419653c72`）实际执行了 dry-run、规则/过孔/网络类绑定/网络颜色写入、
严格回读、保存、重载及幂等重放；每项即时回读为 `verified:true`，重放为 `changed:false`。
测试后通过同一 typed 入口恢复原规则与颜色，再次保存/重载；最终规则、46 个网络和 69 个组件
均与原基线逐字段一致。此状态只证明配置入口及持久化，不证明该 PCB 的全部考试设计要求完成。

同日按 `esp32MiniRequire.md` 第一节原始需求运行固定回归：31 个 PCB 器件、四个铜层、GND 与
+3V3 内层正片铜、PWR 类和全层天线禁铜区均保存后持久化，布局检查为 0 short / 0 overlap /
0 off-board；但原生 DRC 仍有 53 个唯一违规（启发式走线穿越天线禁区/机械槽、间距和连接
错误），且 Inner1/Inner2 的 `PLANE` 类型重载后回退成 `SIGNAL`，只有正片铜保留。因此该固定
回归为 `incomplete`，不能作为完整整板验收。临时 Board 已删除并切回上述考试 PCB。

## 其他考试配置的现有入口

| 要求 | 命令与边界 |
|---|---|
| 两层铜 | `pcb stackup set --layers 2`、`pcb layers` 回读；布线前完成 |
| 左下显示原点 | `pcb origin get/set`；显示偏移，不移动真实图元 |
| Arial、≥45mil、顶层丝印 | `pcb silk-add/silk-set --font-family Arial --help`；作用于指定文字，不是全局默认字体 |
| 默认原理图 DRC | `sch drc/check` 检查；当前 SDK 没有可验证的原理图规则重置入口，不能用全局 restoreDefault 代替 |
| 网格、吸附、系统偏好 | 当前官方 SYS_Setting 仅暴露全局恢复默认；逐项设置为 unsupported |

2026-09-20 已对照最新 `@jlceda/pro-api-types@0.4.25`，并在 Web 3.2.203 只读枚举实际
`SYS_Setting` 与 `SCH_Drc`：前者仍仅 `restoreDefault`、后者仅 `check`。上述缺口不能靠更新
类型包或关闭 DRC 解决。原生泪滴创建同样没有公开 API（题目允许线条形泪滴时用 `pcb teardrop-plan`），导出 Gerber 的 TearDrop 枚举不是创建方法。

规则配置不改变已有走线宽度、过孔尺寸，也不自动布线。最后仍须检查真实轨迹、DRC 和连通。
`pcb stackup set` 现会逐层回读并在宿主拒绝或未应用时非零退出；本次现场也证明即时成功不等于
持久化成功，要求内层 `PLANE` 时仍须保存、重载后再次 `pcb layers`，回退为 `SIGNAL` 就应报告失败。
