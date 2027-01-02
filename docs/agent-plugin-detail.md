# 工程插件实现细节

[返回主设计](agent-plugin.md)。以下接口为提案。当前 [MCP 服务](../mcp/src/server.mjs) 已从 easyeda actions 加载领域动作，继续保留其既有工具名与调用协议。

## 一份实现，两种接入

Go CLI 增加离线目录查询和按工具 ID 执行的类型化入口。输入为经过校验的 JSON，禁止接收 shell 片段或任意命令。外部 stdio MCP 和嵌入式宿主分别将工具调用映射到该入口。参数校验、批处理、结果裁剪和回读在 Go 层复用已有实现，不解析帮助文本、不串接第二个 MCP 服务。每个工具必须能追溯到底层命令或动作。

从命令注册、输入类型和[动作权限契约](cli-design.md#动作权限契约)生成目录。每项声明 id、说明、inputSchema、outputSchema、access、依赖动作、相关 Skill 小节和最小示例。复合工具按执行路径汇总全部副作用，预检和执行拆开注册。无底层动作的工具也须显式声明权限。未知或矛盾权限拒绝执行，调用方不得传入权限结论。

## 首批契约与示例

| 工具 ID | 业务输入 | 输出与限制 |
|---|---|---|
| project_context | 可选的文档种类 | 只读返回绑定工程内文档、可用能力与版本依据。多候选列出供选择，不自动切页 |
| component_search | items，每项有唯一 key、query、可选 limit | 按 key 返回候选、来源、截断标记或单项错误，限制批量大小和并发 |
| component_resolve | 已选候选的稳定标识列表 | 返回真实库身份、封装、引脚及缺失证据。禁止以搜索排名代替核实 |

批量检索输入示例

```json
{"items":[{"key":"mcu","query":"ATmega328P-AU"},{"key":"uart","query":"CH340C"},{"key":"usb","query":"USB-C"}]}
```

目标绑定由适配器在业务参数外提供。入口拒绝未知字段、重复 key、越界数量。输出统一携带工具 ID、版本、状态和证据。部分成功逐项区分无结果、超时与数据缺失。禁止把不完整 JSON 当成功结果，超限时按项分页。只读重试只带失败项。

## 当前页读取与检查

`schematic_read` 和 `schematic_check` 只接受活动原理图页的 documentUuid。每次响应核对窗口、工程、页和文档类型。前者按 section 读取 components、nets、floatingPins，后者在两次电路读取之间执行 schematic.check。scope=electrical 仅覆盖连接器电气检查，须另核对 sch check 的图面与紧凑布局。返回摘要及 findings，不替代原生 DRC 或保存回执。网表未知时不返回网络或悬空列表，不宣称检查通过。

首屏默认 10 项，最多 25 项。续页沿用相同工具和分区，将 nextOffset、nextSnapshot 传给 offset、snapshot。结果变化则从头重读。检查首屏也可传前一次读取的 snapshot。该摘要覆盖工程、页、器件引脚、网络与悬空信息，检查续页额外核对检查结果。它无法证明页面全部几何或源文件不变，不可用作写入授权。

## 器件放置预检与核实

`schematic_plan` 只读当前页，逐项核实库 UUID、设备 UUID、位号和放置锚点，返回最多 8 个 schematic.component.place 步骤。仅适用于单元件符号。锚点不重复不保证器件外框无碰撞。公共 MCP 不发放写入凭证。宿主自行绑定计划、原文版本、会话与授权，经现有类型化动作执行。保存重载后以同一份 placements 调用 `design_verify`，按位号唯一性、实例 ID、库身份与坐标核对，缺项或不匹配为 partial。网络连接和 DRC 仍须独立检查。

## 写入与验证

后续 schematic_read 取得文档快照，schematic_plan 生成可审阅的差异，schematic_apply 仅接受与计划、目标及当前版本匹配的输入。执行前复核权限和目标。修改后用 design_verify 分别返回执行、保存、重载回读、设计检查的证据。重载等副作用按权限单独处理。板级结果绑定 semanticSha256。超时或断线先查实际状态，禁止盲重放。检查未运行、证据不足均返回 unknown。

## 打包与回归

- 随现有工具包生成版本清单，列出协议主版本、来源修订、各平台 CLI、连接器、Skill 包与目录摘要，沿用发行校验链。小节索引、例子和参考库从公开 Skill 生成，不分叉正文。客户端安装描述只负责声明入口与依赖。
- 宿主先验清单和文件，再比对运行 CLI 的目录摘要。旧版没有目录可使用既有适配器。已声明但损坏或版本不兼容时停止激活并保留上一套。协议破坏性变更升级主版本。
- 发布通用 JSON 样例，覆盖正常、多文档、单项失败、越权参数、未知权限、旧版本和摘要不符。对同一输入比较 CLI 与 stdio 的业务结果和副作用，供宿主复用。CI 检查目录与实际命令一致、引用可解析、例子能通过 schema、旧工具列表兼容。
- 分开记录离线验证和一次性工程实测。实测记录首次有效结果耗时、工具次数、帮助次数、输入输出量、选型准确性与写后差异。只读不得改工程，写入不得以退出码代替工程证据。

### PCB 丝印

`pcb_silk_read` 只列出活动 PCB 的可见文字，`pcb_silk_plan` 只读核对 1–20 项身份、层与锚点，输出固定的 pcb.silk.add / pcb.silk.set 步骤。调整时原文和原层用于校验，不能修改。新文字取创建回执的 ID，重载后由 `pcb_silk_verify` 比对原 ID、文字、层、坐标和指定样式。旋转按 360° 等价，数值允许 0.001 的回读误差。仍需检查文字外框、焊盘间距和可读性。

## 新板机械顺序提示

查询 PCB 根命令、导入变更、板框或显示原点时，command_guide 每批只返回一份 guidance。pcb-init 和 pcb-layout 的 Skill 目录在 usage 中提供同一提示。保留真实命令参数、局部查询结果和原有授权范围。其他命令查询不附加此提示。建议仅适用于新板设计，用户指定外形和已有机械约束优先。

## 本地 Harness 安装与验证

先按[快速开始](quick-start.md)安装配套 CLI 和连接器。生成器需要 Python 3 和 Git 工作树，运行插件脚本需要 Node.js 18+。在仓库根目录执行以下命令，输出目录须不存在，重建时可以指定新路径。

```sh
python3 scripts/pack-harness.py dist/harness
node --test scripts/harness/runner.test.mjs
python3 -m unittest discover -s scripts/tests -p test_harness.py
```

每个包只带公开 Skill、许可证、图标和只读入口，不含 CLI 二进制、账号、MCP 服务或审批权限。按需选择一个宿主安装，避免同一宿主同时装独立 Skill 和插件副本。插件更新后按宿主提示复核 Hook 信任。

| 宿主 | 本地加载方式 |
|---|---|
| Codex | `codex plugin marketplace add "$PWD/dist/harness/codex"`，再执行 `codex plugin add easyeda-agent@easyeda` |
| Claude Code | `claude plugin validate dist/harness/claude/plugins/easyeda-agent`，再用 `claude --plugin-dir "$PWD/dist/harness/claude/plugins/easyeda-agent"` 试用。长期安装可添加 `dist/harness/claude` 本地市场 |
| Antigravity | `agy plugin validate dist/harness/agy/plugins/easyeda-agent --strict`，再执行 `agy plugin install "$PWD/dist/harness/agy/plugins/easyeda-agent"` |

独立使用时显式设置 EASYEDA_PLUGIN_BIN 为可信 CLI 绝对路径，用已知端点的 health 核对窗口，再指定 EASYEDA_PLUGIN_PORT、EASYEDA_PLUGIN_PROJECT（工程 UUID）、EASYEDA_PLUGIN_WINDOW（连接 ID）。不要把临时目标永久写入启动脚本。未配置 CLI 时 Hook 保持静默。脚本始终使用本机环回地址、精确端口和窗口，禁止自动启动 daemon。可在插件目录执行：

```sh
node scripts/runner.mjs status
node scripts/runner.mjs stage schematic
node scripts/runner.mjs probe
node scripts/runner.mjs project_context
```

`easyeda plugin status` 离线列出当前 CLI、解析出的 Skill 来源、目录摘要与工具 ID。参数以 `easyeda plugin catalog` 为准。脚本对照 CLI 和包内 Skill 版本，检查目录摘要并回读工程身份。需要原理图或 PCB 文档的工具必须传本次回读的 documentUuid。使用旧版 CLI 时通过插件脚本传完整绑定参数，旧二进制不识别新的终端环境变量。

EdaDesk 新本地会话提供 EDADESK_DAEMON_HOST、EDADESK_DAEMON_PORT、EDADESK_PROJECT_UUID、EDADESK_WINDOW_ID、EDADESK_CLI_PATH、EDADESK_CLI_VERSION、EDADESK_CLI_SHA256、EASYEDA_SKILLS_DIR、EDADESK_SKILL_VERSION 和 EDADESK_SKILL_SHA256。桌面端优先选已校验的配套 Skill，允许由同一 DEV 清单校验的开发 CLI 与基础 Skill 版本成对使用。新版 CLI 在该环境只接受版本、插件目录与状态、阶段读取及只读 plugin run，拒绝冲突参数。连接或版本改变后新开终端。环境绑定用于防止误操作，不能隔离有任意 Shell 权限的本地进程。桌面写入和官方终端继续走宿主管理的 MCP 与原有审批。

SessionStart 检查版本并回读活动工程与文档。PostToolUse 仅处理宿主报告的 easyeda 或 runner.mjs 命令，重新查询工程上下文，绝不重放输入命令。宿主未启用相应 Hook 时手动执行 probe。回读仅说明活动目标，仍需另做对象、保存和 DRC 核验。Hook 不批准写入、不切换文档。
