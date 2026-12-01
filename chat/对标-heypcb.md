# 对标 HeyPCB（heypcb.ai）

> 记录：2026-12-02。范围：只读公开网页、公开仓库与 npm 元数据；未登录、未调用
> `api.heypcb.ai/mcp`、未操作任何 EDA 工程。证据状态 `source-only`，工具行为未现场验证。

## 结论

1. HeyPCB 是托管式 AI-native EDA（KiCad 内核 + Inky agent），MCP 是产品入口，不是可离线
   复用的求解器；其演示中的 0 DRC/0 ERC 不能继承为本仓证据。
2. 公开 MCP 面可核对：66 个远程工具、6 个公开的本地文件工具，仓库与 npm 包均为 MIT。
   “高层任务 + 底层 typed 工具”、`fixWith`、`preview_placement → apply_placement` 值得对照。
3. Circuit World/Explore 有 40,013 个 `/world/b/` 板页（博客口径 11,000+），但公开页只
   暴露名称、作者、尺寸、器件数和许可证；设计文件需登录。它只能当发现原始开源项目的索引，
   不能直接当批量校准语料。
4. 对标不改变本仓的 typed 写入、独立 checker、保存重载回读和证据分级；HeyPCB 的托管引擎、
   付费额度与账号体系不进入本仓架构。

## 1. 公开数据面：有索引，不等于有语料

2026-12-02 拉取 `https://heypcb.ai/sitemap.xml`，共 40,053 个 `<loc>`，其中：

| 路径 | 数量 | 说明 |
|---|---:|---|
| `/world/b/` | 40,013 | Circuit World 板页，URL 为不可读哈希 |
| `/blog/` | 12 | 博客索引 + 11 篇文章 |
| `/store/` | 6 | 商店页 |
| 其他 | 22 | 首页、MCP、Comment、条款等静态页 |

博客《We built a map of open-source hardware》（2026-10-05）称 Explore 收录 11,000+ 块
开源板；sitemap 的 40,013 与博客口径不同，未核实差异原因（可能是 Explore 子集、统计时间
或 Circuit World 全量），**不能把 40,013 当作可复用板数**。

抽样板页 `https://heypcb.ai/world/b/8caa14efa409`：

- 页面标题与 meta 描述给出 `nrfmicro`、作者 `joric`、`18 × 33 mm`、`25 parts`、
  `Unlicense`；正文只有 “Open this board.” 和 “Sign in to see it”。
- 另抽样到 `badgemagic-hardware`（Apache 2.0）、`hackrf`（CERN-OHL-P v2）、
  `CC BY-SA 4.0`、`GPL-2.0` 等许可证。许可证并不统一，逐板核对是硬前提。
- 公开页没有几何、网表、坐标、布线或可下载工程；这些内容需要登录后进入 Circuit World。

站点自己的 `https://heypcb.ai/llms.txt` 也写明：发布到 Circuit World 的板“readable by
signed-in accounts, not by the open web”，并称 sitemap 不列板页。实际 sitemap 仍列出
40,013 个板页，但页面只到登录墙；两处表述不一致，采用实际页面行为，不把 llms.txt 当完整
契约。

`robots.txt` 对通用 UA 禁止 `/explore`、`/dashboard`、`/api/`、`/p/` 等路径，允许
`/world/b/`、`/mcp`、`/blog`、`/comment`。本次没有抓取被禁止的 `/explore` 或
`/dashboard`；用户给出的 `/dashboard` 需要登录，未访问。

**可用范围**：板名、作者、尺寸、器件数、许可证和原项目线索，可作为选案例的发现索引；顺着
作者/项目名回到原始开源仓库，再按原仓库许可证取文件、锁 commit、记录转换和来源。
**不可用范围**：把 Circuit World 当批量几何/网表语料、绕登录抓设计文件、把页面许可证当
法律结论。校准集若要用真实板，仍按 [求解研究 §6](../docs/pcb-layout-solver-research.md#6-算法投入优先级与验证方式)
的路径，逐板取得授权并保留来源。

## 2. MCP 工具面

公开来源：

- <https://heypcb.ai/mcp>（接入方式，远程 `https://api.heypcb.ai/mcp`，OAuth）
- <https://github.com/HeyPCB/heypcb-mcp>（MIT；2026-12-02 快照 83 stars、9 forks，
  2026-10-12 创建，2026-11-28 最后推送）
- <https://www.npmjs.com/package/@heypcb/mcp>（MIT；latest `0.1.8`，2026-11-02 发布）

README 列出的工具共 **66 个远程工具 + 6 个公开的本地工具**（本地包另有未宣传的
`install_parts`，在服务端提供 parts-assets API 前拒绝写入）。分组如下：

| 组 | 数量 | 代表工具 |
|---|---:|---|
| 任务、项目、检查、导出 | 18 | `build_board`、`ask_inky`、`check_board`、`route_board`、`export`、`estimate` |
| 器件、网络、原理图 | 19 | `search_parts`、`add_block`、`connect`、`get_netlist`、`get_capable_pins` |
| PCB 布局与铜 | 16 | `set_board_outline`、`move_part`、`add_ground_pour`、`tune_lengths`、`tidy_silkscreen` |
| 观察、历史、指南 | 13 | `get_board_layout`、`inspect_net`、`check_placement`、`list_history`、`get_guide` |
| 本地文件桥 | 6 | `open_kicad_project`、`upload_kicad_project`、`save_export`、`check_local`、`export_local`、`restore_local` |

七个工具执行付费引擎工作：`build_board`、`ask_inky`、`answer_decision`、`check_board`、
`route_board`、`place_parts`、`preview_placement`；`estimate` 先报价。其余工具在描述中
标为免费或限流。

值得对照的设计：

1. **双层自主度**：`build_board` 一次完成整板，底层又有 parts/layout/check 的细粒度工具。
   与“工作流封装 + typed action”一致，但 HeyPCB 把两层都暴露给 Agent。
2. **可执行 finding**：`check_board` 的每条 finding 带 `fixWith`，直接指出修复调用。
   本仓原理图布局评分已有 `fix` 字段，PCB check 也有修复提示；可核对是否所有 finding 都
   有统一的机器可读修复入口。
3. **预览后落地**：`preview_placement` 在副本上规划并展示，`apply_placement` 作为一次可
   撤销变更精确落地。与本仓 `solve → check → render → apply` 的审查链同向，但本仓多了
   宿主回读和独立 checker。
4. **检查作为导出前置**：README 把 `check_board` 描述为到 fab-ready 的闭环；导出前先
   检查的 UX 值得保留，不能因此把检查结果当独立验收。
5. **服务端 schema 自描述**：工具描述和输入 schema 由服务端返回，Agent 每次读当前版本。
   本仓用 `easyeda actions`、Cobra `--help` 和 `make actions` 达到类似效果。
6. **历史与检查点**：`undo`、`redo`、`list_history`、`restore_board`、`save_checkpoint`
   把“回到某个版本”做成 typed 工具；本仓更多依赖宿主撤销与保存/重载流程。
7. **内置 playbook**：`get_guide` 返回自行设计板的工作流说明；本仓把同类知识放在公开
   Skill 的 `references/`，边界更明确。

以上均来自厂商 README/页面，未握手、未调用、未验证实际返回；工具名和数量可能随版本变化。

## 3. 与本仓的对照

| 维度 | HeyPCB | 本仓 | 判断 |
|---|---|---|---|
| 接入 | 远程 MCP（OAuth）+ 本地 stdio 代理 | connector ↔ daemon ↔ CLI/Skill | 都是“宿主桥接 + 上层 Agent”，方向相反：它代理自家引擎，我们桥接用户已开的 EasyEDA Pro |
| 设计对象 | 托管 KiCad 项目 | 用户当前工程/文档 | 它把设计、引擎和文件托管在同一侧；我们受宿主 API、文档状态和权限约束 |
| 工具面 | 66 远程 + 6 本地 | 以 `easyeda actions` 为准的 typed 动作 + 工作流 | 两者都自描述；它 MCP-native，我们 CLI-native；另有 DSH/MCP 桥接，主入口仍是 CLI + Skill |
| 检查 | DRC/ERC/placement/fab + `fixWith` | `sch check`、`pcb check/drc`、layout-score、`pcbsolve.Check` | 它的修复 UX 更集中；我们的独立复验和保存重载证据链更强 |
| 变更 | 预览、应用、撤销、历史 | solve/check/render/apply playbook，宿主保存重载 | 都有两阶段；我们要求 fresh dump 与真实回读 |
| 数据 | Circuit World 元数据 + 登录后文件 | 本地案例、授权真实板和公开样例 | 不直接复用；它可当发现索引 |
| 计费 | 订阅 + 付费工具额度 | 本地/开源 | 不比较 |
| 验证口径 | 厂商演示与自报检查 | 独立 checker + 两轮自检 + 现场回读 | 不继承厂商的 0 DRC/0 ERC 声明 |

## 4. 建议吸收与不做

- **P0（文档）**：把 HeyPCB 记为 `source-only` 对照；明确 Circuit World 不是可直接下载的
  校准语料，避免“有 4 万板页”被误读成“有 4 万可复用工程”。
- **P1（接口）**：核对本仓检查输出，把可执行的修复动作统一成稳定的机器可读字段；保留
  `fix`/`suggest*` 的现有兼容性，不为了对齐而改语义。
- **P1（流程）**：继续把“预览/候选 → 独立检查 → 用户确认 → typed apply → fresh 回读”
  作为主链；HeyPCB 的 `preview_placement` 可作为命名和交互参考，不替代本仓验收。
- **P2（语料）**：用板页元数据筛选少量有代表性的开源板，回源取得许可证允许的文件，建立
  带来源、版本、转换和独立期望的小型校准集；先做 3～5 块，不追求数量。
- **不做**：接入 HeyPCB API、登录抓取 Circuit World 文件、复用其托管引擎或付费额度、
  把其演示结果写成本仓验证。

## 5. 未验证与边界

- 未注册/登录，未调用任何 MCP 工具，未读取工具 schema，未复现其 DRC/ERC/布线演示。
- sitemap 数量是 2026-12-02 快照；11,000+ 与 40,013 的口径差异未核实。
- 页面许可证只是元数据，未做法律审查；原项目许可证与 Circuit World 页面可能不一致。
- 工具数量、名称和付费范围来自公开 README，可能随版本变化。
- 本次没有修改任何 EDA 工程，也没有把任何外部数据写入仓库。

## 来源

- <https://heypcb.ai/>、<https://heypcb.ai/mcp>、<https://heypcb.ai/comment>
- <https://heypcb.ai/blog/we-built-a-map-of-open-source-hardware>
- <https://heypcb.ai/blog/your-agent-can-now-build-hardware>
- <https://heypcb.ai/llms.txt>、<https://heypcb.ai/robots.txt>、<https://heypcb.ai/sitemap.xml>
- <https://github.com/HeyPCB/heypcb-mcp>、<https://www.npmjs.com/package/@heypcb/mcp>
