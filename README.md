<p align="center">
  <img src="docs/assets/easyeda-agent-logo.png" width="96" alt="easyeda-agent logo" />
</p>

<h1 align="center">easyeda-agent</h1>

<p align="center">
  <b>一段话需求 → 一块能过 DRC 的 PCB。</b><br/>
  让 Claude Code、Codex 等 AI Agent 直接在嘉立创 EDA 专业版里选型、画原理图、布局布线，并逐步回读核对。
</p>

<p align="center">
  <a href="https://github.com/zhoushoujianwork/easyeda-agent/actions/workflows/ci.yml"><img src="https://github.com/zhoushoujianwork/easyeda-agent/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
  <a href="https://github.com/zhoushoujianwork/easyeda-agent/releases/latest"><img src="https://img.shields.io/github/v/release/zhoushoujianwork/easyeda-agent?label=release" alt="Release" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT" /></a>
  <a href="https://github.com/zhoushoujianwork/easyeda-agent/stargazers"><img src="https://img.shields.io/github/stars/zhoushoujianwork/easyeda-agent?style=flat" alt="Stars" /></a>
</p>

<p align="center">
  <a href="docs/showcase-boards.md"><b>实测案例</b></a> ·
  <a href="https://github.com/zhoushoujianwork/edadesk-pcb-benchmark"><b>开源基准评测</b></a> ·
  <a href="docs/quick-start.md"><b>快速开始</b></a> ·
  <a href="docs/FEATURES.md"><b>功能清单</b></a> ·
  <a href="docs/README.md"><b>文档导航</b></a> ·
  <a href="https://eda.daboluo.cc/?ref=github_easyeda_agent#desktop"><b>EdaDesk 桌面版</b></a> ·
  <a href="README.en.md">English</a>
</p>

## 一段话需求，Agent 做出来的板子

下面每块板都只给了 Agent 一段需求原文——**没有参考原理图、BOM、网表或坐标**。选型、读手册、原理图、布局、布线和保存都由 Agent 完成，
结果以保存重载后的回读和嘉立创原生 DRC 为准。

<table>
  <tr>
    <td align="center" width="25%"><a href="docs/showcase-boards.md#atmega328p-开发板arduino-nano-类"><img src="docs/assets/boards/nano-3d.jpg" alt="ATmega328P 开发板 3D" /></a></td>
    <td align="center" width="25%"><a href="docs/showcase-boards.md#esp32-c3-原生-usb-小板"><img src="docs/assets/boards/esp32c3-pcb.jpg" alt="ESP32-C3 小板" /></a></td>
    <td align="center" width="25%"><a href="docs/showcase-boards.md#锂电充电--5v-升压板powerboost-类"><img src="docs/assets/boards/powerboost-pcb.jpg" alt="锂电充电升压板" /></a></td>
    <td align="center" width="25%"><a href="docs/showcase-boards.md#usb-c-pd-诱骗板"><img src="docs/assets/boards/pd-pcb.jpg" alt="USB-C PD 诱骗板" /></a></td>
  </tr>
  <tr>
    <td align="center"><b>ATmega328P + CH340C</b><br/>2 层 · DRC 0 · 全部连通</td>
    <td align="center"><b>ESP32-C3 原生 USB</b><br/>4 层 · 全部连通 · 天线净空</td>
    <td align="center"><b>锂电充电 + 5V 升压</b><br/>2 层 36×23 mm · DRC 0</td>
    <td align="center"><b>USB-C PD 诱骗</b><br/>2 层 · DRC 0 · 约 29 分钟</td>
  </tr>
</table>

还有一块 **CH340 USB 转串口板：39 分钟一次跑通，DRC 0，零人工干预**。每块板的需求原文、用时、人工介入和没做好的地方，
都写在 [实测案例](docs/showcase-boards.md) 里；多模型在 5 块开源板上的统一可复现评分与延时实录见
[edadesk-pcb-benchmark](https://github.com/zhoushoujianwork/edadesk-pcb-benchmark) 与 [在线交互榜单](https://eda.daboluo.cc/benchmark?ref=github_easyeda_agent)。

## 三步开始

**1. 安装 CLI 和 Skill**（自动识别 Claude Code、Codex、Codex Desktop）

```bash
# macOS / Linux
curl -fsSL https://raw.githubusercontent.com/zhoushoujianwork/easyeda-agent/main/install.sh | bash
```

```powershell
# Windows PowerShell
irm https://raw.githubusercontent.com/zhoushoujianwork/easyeda-agent/main/install.ps1 | iex
```

**2. 安装连接器**：在 [立创插件市场](https://jlc-ext.com/item/zhoushoujian/easyeda-agent-connector) 安装
EDA Agent Connector（或从 [Releases](https://github.com/zhoushoujianwork/easyeda-agent/releases/latest) 下载 `.eext` 导入），
打开工程并启用 **设置 → 允许外部交互**，然后检查：

```bash
easyeda health   # 逐项列出 daemon、连接器、EasyEDA 与工程是否就绪，没就绪会告诉你下一步
```

**3. 对 Agent 说需求**：

```text
请使用 easyeda-agent，在当前工程里做一块 CH340C USB 转 TTL 串口小板：USB-C 输入，
3.3V/5V 跳线可选，引出 GND/VCC/TXD/RXD/DTR/RTS 排针，两层板尽量小。
自行选型并核对数据手册，完成原理图、布局、布线和丝印，最后跑 DRC 并保存。
```

> 只想装 Skill（例如在其他 Agent 宿主里）：`npx skills add zhoushoujianwork/easyeda-agent --skill easyeda-agent`。
> Skill 仍需本机 `easyeda` CLI，按第 1 步安装即可。安装细节、代理与排障见 [快速开始](docs/quick-start.md)；
> MCP 接入见 [mcp/README.md](mcp/README.md)。Codex、Claude Code、Antigravity 的本地插件见[安装与验证](docs/agent-plugin-detail.md#本地-harness-安装与验证)。

## 开源 CLI 还是 EdaDesk 桌面版？

`easyeda-agent` 引擎、Skill 与 MCP 始终按 [MIT 许可](LICENSE) 开源；如果你不想手动配置命令行环境，可以直接使用基于同款引擎构建的 **[EdaDesk 桌面版](https://eda.daboluo.cc/?ref=github_easyeda_agent)**（支持 Windows x64 与 macOS Apple Silicon）：

| 对比维度 | easyeda-agent（CLI / Skill / MCP） | EdaDesk 桌面版（Desktop） |
|---|---|---|
| **适合人群** | 已在用 Claude Code / Codex / 自定义脚本的开发者 | 希望开箱即用、免配命令行与插件环境的硬件工程师 |
| **安装与更新** | 手动安装 CLI + `.eext` 连接器 | 一键安装包，内置引擎与工具自动安装更新 |
| **工作界面** | 终端对话 + 独立切换 EasyEDA Pro | 工程、AI 对话、原理图 / PCB / 3D 预览同屏联动 |
| **模型与 Agent** | 自备本机 AI Agent / 模型订阅 | 支持本机 Codex / Claude Code、自带模型或官方模型服务 |
| **过程复盘** | 命令行日志与审计产物 | 支持一键导出 AI 画板全过程延时 GIF |
| **许可与入口** | MIT 开源 · [快速开始](docs/quick-start.md) | 独立桌面软件 · [官网下载](https://eda.daboluo.cc/?ref=github_easyeda_agent#desktop) · [GitHub Releases](https://github.com/zhoushoujianwork/edadesk-release) · [使用说明](docs/edadesk-desktop.md) |

> macOS 用户也可直接通过 Homebrew 安装桌面版：`brew install --cask zhoushoujianwork/edadesk/edadesk`。

## 合作伙伴

以下是**广告**：通过链接注册并付费，本项目会获得分成。工具功能不受影响，也不限定你用哪家模型。

- **[OpenDesign Router ↗](https://router.open-design.ai/?utm_source=affiliate&utm_medium=creator&utm_campaign=affiliate_evergreen&utm_content=aff_140&ref=ad993c06e2d8474dabd34e9917d5702c)**（广告）：一个密钥调用 GPT、Claude、DeepSeek、Gemini 等模型，兼容 OpenAI 与 Anthropic 接口。

想合作？见 [合作说明与联系邮箱](docs/partners.md)。

## 它能做什么

| 场景 | 能力 |
|---|---|
| **从需求做到一块板** | 选型、读数据手册、原理图、分区布局、板框、叠层、AI 逐段布线、铺铜、丝印、DRC 与保存 |
| **拿 PDF / 尺寸图建库** | 从数据手册提取引脚与封装证据，创建 Symbol、Footprint、Device，校验 pin↔pad 映射。[实战：AS07 私有库](docs/examples/as07-m1101d-sma/README.md) |
| **原理图整理与修复** | 读取完整连接图，检查悬空、短路、跨页网名、位号与模块归属，按模块重新排版并逐脚回读 |
| **器件标准化** | 用 LCSC C 号或准确型号替换非标准器件，保留位号、位置和 PCB 同步身份 |
| **PCB 布局与布线** | 模块感知布局、`pcb tidy` 一键推开重叠、规则感知走线与换层过孔、4 层电源平面、天线 keepout |
| **走线质量检查** | `pcb check` 查碎线段、长斜线、T 型分叉、穿器件、回流地孔过远等官方 DRC 不管的问题。独立报告提示线长、回流路径、电源和散热风险，`--pre-sim-all` 可加入按网名推测的低置信度提示 |
| **丝印与交付** | 丝印避让焊盘与板框、板注与 Logo；BOM、网表、制造文件、截图与审计日志 |
| **复用成熟电路** | 内置 CH340、ESP32 自动下载、USB Hub、降压等电路块，放件、连线并对账 |

完整能力与边界见 [功能清单](docs/FEATURES.md)，当前可用范围见 [CLI Status](docs/cli-STATUS.md)。

## 为什么可靠

直接往编辑器里丢 JavaScript 很难审查，也说不清哪一步失败了。easyeda-agent 把能力封装成有明确输入输出的 **typed actions**：

- **写前核对**：目标工程、页面、器件身份和源数据对不上就不写；
- **写后回读**：引脚、网络、几何和对象绑定逐项回读，不凭截图或 Agent 自述判断成功；
- **分项检查**：原理图 `layout-lint → check → bridge-check → DRC`，PCB `layout-lint → check → 官方 DRC`；
- **不盲目重试**：部分成功、超时和无法确认的结果会停下来报告；
- **显式保存**：关键节点保存并重载回读，自动保存只是安全网。

```text
AI Agent + easyeda-agent Skill        工作流、设计规则、参考案例
        │
        ▼
easyeda CLI + 本地 daemon              typed actions · 校验 · 审计 · 产物
        │
        ▼
EDA Agent Connector (.eext)           运行在 EasyEDA 内，调用官方 eda.* API
        │
        ▼
嘉立创 EDA 专业版工程
```

细节见 [架构说明](docs/architecture.md) 与 [协议说明](docs/protocol.md)。

## 更多提示词

<details>
<summary>用 PDF 创建器件库</summary>

```text
请使用 easyeda-agent，根据附件 ABC123.pdf 为完整型号 ABC123-QFN 建库。
先检查 EasyEDA 和 LCSC 库是否已有完全匹配的器件；没有再通读整份数据手册，核对订购
后缀、引脚表、封装尺寸图和推荐焊盘。自动创建 Symbol、Footprint 和 Device，保留证据页码，
先运行离线规格校验，再写入个人库。完成后回读 pin↔pad 映射并放置一个实例检查 Pin-1。
只有手册确实存在多个无法消歧的封装或缺少关键尺寸时再问我。
```

规格契约见 [数据手册驱动的自动建库](.agents/skills/easyeda-agent/references/library-authoring.md)。

</details>

<details>
<summary>做一块 ESP32-S3 四层最小系统板</summary>

```text
请使用 easyeda-agent，在项目 ceshi 中完成一块 ESP32-S3-WROOM-1 最小系统板：
5V 端子输入，降压到 3V3，CH340 USB 下载，BOOT/RESET 按键，一颗 GPIO 控制的 LED，
四角 M3 固定孔。做 4 层板，GND 内电层，模组天线区域所有层 keepout。
请自行选型并核对数据手册，从原理图、布局、布线、铺铜、丝印一直做到 DRC 和保存完成。
```

完整实战见 [一份需求文档 → ESP32-S3 四层板](docs/showcase-esp32-mini.md)。

</details>

<details>
<summary>整理当前 PCB 的丝印</summary>

```text
请使用 easyeda-agent 检查当前 PCB 的全部位号和自由丝印。把压焊盘、超板框、重叠、
朝向不一致和底层未镜像的问题整理好；保留 LED 正负极、接口名称和必要板注。
完成后运行 pcb check 和官方 DRC，导出一张复核图并保存。
```

</details>

<details>
<summary>标准化原理图器件</summary>

```text
请使用 easyeda-agent 扫描当前原理图，把无准确料号、非标准符号或封装不一致的器件列出来。
优先匹配标准器件库和准确 LCSC C 号，核对型号、封装及引脚后再替换。
替换时保留位号、位置和 uniqueId；如果 pinDiff 非空，修复接线并重新运行 sch check、
bridge-check 和官方 DRC。最后输出替换清单和仍无法确定的器件。
```

</details>

<details>
<summary>全面检查并修复已有工程</summary>

```text
请使用 easyeda-agent 全面检查当前原理图和 PCB。先读取真实器件、引脚、网络、板框、叠层和
DRC 规则，再修复可以确定的问题。不要凭截图猜连接；所有修改完成后回读对账、运行连接/几何/DRC 检查、
保存，并把仍需人工决策的问题单独列出。
```

</details>

## 更多效果

<details>
<summary>数据驱动的原理图组合（门禁控制板）</summary>

Agent 先在本地连接数据中核对器件、引脚和网络，再计算模块内部布局并写回 EasyEDA；粉色虚线框表示独立功能区，Apply 后逐脚回读。

![门禁控制板的电源与 RF 主控原理图](docs/images/access-control-power-rf.png)

![原理图实际 Apply 过程](docs/assets/access-control-sch-apply.gif)

</details>

<details>
<summary>从模块尺寸图到个人私有库（AS07-M1101D-SMA）</summary>

按用户提供的尺寸与引脚图创建 Symbol、Footprint 和 Device，核对 8 个引脚与 8 个通孔焊盘映射，丝印全部放在模块覆盖区域外。
输入是尺寸图而非完整原厂 PDF，焊盘采用明确假设计算，未做实物装配验证。[查看需求图、规格与回读结果](docs/examples/as07-m1101d-sma/README.md)。

![AS07 原理图符号](docs/examples/as07-m1101d-sma/symbol.png)

</details>

<details>
<summary>嘉立创 PCB 初级考试第十八期：AT32F415 参数化布局</summary>

69 个器件、15 个功能区、90 × 50 mm 圆角板框，验证“样例关系 → 算法候选 → AI 选择 → typed 写入 → 回读”的布局方法；
仅为布局阶段结果。[执行指导](docs/260919-exam-execution-guide.md)。

<img src="docs/assets/demo-at32f415-exam-layout.png" width="720" alt="AT32F415 学习板参数化 Layout" />

</details>

<details>
<summary>ESP32-S3 四层板与丝印整理（历史案例）</summary>

![AI 在 EasyEDA 中完成 PCB 布局、板框和铺铜](docs/assets/demo-pcb-layout.gif)

| 板框贴合 | 丝印避让 |
|---|---|
| <img src="docs/assets/demo-outline-before.png" width="300" alt="板框贴合前"/> → <img src="docs/assets/demo-outline-after.png" width="300" alt="板框贴合后"/> | <img src="docs/assets/demo-silk-before.png" width="300" alt="丝印整理前"/> |

</details>

## 能力边界

- 需要 **EasyEDA Pro V4**（推荐 V4.1.60 或更新），`easyeda health` 会单独报告宿主版本。
- 稠密板布线仍可能需要多轮迭代；官方自动布线默认不调用，只在你明确要求时使用。
- EasyEDA 扩展 API 没有编程式 undo，项目用源数据、写前守卫、回读和失败回滚降低风险。
- 受控阻抗所需的介质厚度、Er 和铜厚无法从当前 API 完整读取，不会自动声称阻抗合格。
- PDF 建库以具体型号和原厂证据为准；封装后缀不明或缺少焊盘依据时会停下来问你。
- 实测案例均未做实物打样与上电测试。

## 反馈与参与

- CLI / Skill / MCP / 连接器问题：[easyeda-agent Issues](https://github.com/zhoushoujianwork/easyeda-agent/issues)
- EdaDesk 桌面版问题：[edadesk-release Issues](https://github.com/zhoushoujianwork/edadesk-release/issues/new/choose) 或应用内 Feedback
- PCB 算法贡献：[公共 Go 包、数学问题与可认领任务](docs/pcb-solver-community-design.md)（`make pcb-solver-test` 无需 EDA 即可运行）
- 电路块贡献：[standard-blocks-contributing.md](.agents/skills/easyeda-agent/references/standard-blocks-contributing.md)
- 开发环境与仓库约定：[dev-environment.md](docs/dev-environment.md) · [AGENTS.md](AGENTS.md) · [Skill 入口](.agents/skills/easyeda-agent/SKILL.md)

感谢嘉立创 EDA 专业版开放扩展接口，也感谢
[@jlceda/pro-api-types](https://www.npmjs.com/package/@jlceda/pro-api-types)、
[Freerouting](https://github.com/freerouting/freerouting) 及
[EasyEDA 官方开源扩展](https://github.com/easyeda) 提供的基础与参考。

## 许可证

[MIT](LICENSE)。`extension/src/beautify/` 中移植自
[Easy_EDA_PCB_Beautify](https://github.com/m-RNA/Easy_EDA_PCB_Beautify) 的文件沿用
Apache-2.0，详见 [NOTICE](NOTICE)。

## Star History

[![Star History Chart](https://api.star-history.com/svg?repos=zhoushoujianwork/easyeda-agent&type=Date)](https://www.star-history.com/#zhoushoujianwork/easyeda-agent&Date)
