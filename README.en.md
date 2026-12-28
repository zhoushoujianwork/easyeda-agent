<p align="center">
  <img src="docs/assets/easyeda-agent-logo.png" width="96" alt="easyeda-agent logo" />
</p>

<h1 align="center">easyeda-agent</h1>

<p align="center">
  <b>One paragraph of requirements → a PCB that passes DRC.</b><br/>
  Let Claude Code, Codex and other AI agents pick parts, draw schematics, place and route boards inside EasyEDA Pro — and verify every step by reading the project back.
</p>

<p align="center">
  <a href="https://github.com/zhoushoujianwork/easyeda-agent/actions/workflows/ci.yml"><img src="https://github.com/zhoushoujianwork/easyeda-agent/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
  <a href="https://github.com/zhoushoujianwork/easyeda-agent/releases/latest"><img src="https://img.shields.io/github/v/release/zhoushoujianwork/easyeda-agent?label=release" alt="Release" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT" /></a>
  <a href="https://github.com/zhoushoujianwork/easyeda-agent/stargazers"><img src="https://img.shields.io/github/stars/zhoushoujianwork/easyeda-agent?style=flat" alt="Stars" /></a>
</p>

<p align="center">
  <a href="docs/showcase-boards.md"><b>Board showcase</b></a> ·
  <a href="https://github.com/zhoushoujianwork/edadesk-pcb-benchmark"><b>Open benchmark</b></a> ·
  <a href="docs/quick-start.md"><b>Quick start</b></a> ·
  <a href="docs/FEATURES.md"><b>Features</b></a> ·
  <a href="docs/README.md"><b>Docs</b></a> ·
  <a href="https://eda.daboluo.cc/?ref=github_easyeda_agent#desktop"><b>EdaDesk Desktop</b></a> ·
  <a href="README.md">中文</a>
</p>

## Boards an agent built from a single paragraph

Each board below started from a plain-language requirement only — **no reference schematic, BOM, netlist or coordinates**.
The agent chose parts, read datasheets, drew the schematic, placed, routed and saved. Results come from save → reload → readback
and EasyEDA's native DRC, not from screenshots.

<table>
  <tr>
    <td align="center" width="25%"><a href="docs/showcase-boards.md"><img src="docs/assets/boards/nano-3d.jpg" alt="ATmega328P board 3D" /></a></td>
    <td align="center" width="25%"><a href="docs/showcase-boards.md"><img src="docs/assets/boards/esp32c3-pcb.jpg" alt="ESP32-C3 board" /></a></td>
    <td align="center" width="25%"><a href="docs/showcase-boards.md"><img src="docs/assets/boards/powerboost-pcb.jpg" alt="Li-ion charger + boost board" /></a></td>
    <td align="center" width="25%"><a href="docs/showcase-boards.md"><img src="docs/assets/boards/pd-pcb.jpg" alt="USB-C PD trigger board" /></a></td>
  </tr>
  <tr>
    <td align="center"><b>ATmega328P + CH340C</b><br/>2 layers · DRC 0 · fully routed</td>
    <td align="center"><b>ESP32-C3 native USB</b><br/>4 layers · fully routed · antenna keepout</td>
    <td align="center"><b>Li-ion charger + 5 V boost</b><br/>2 layers 36×23 mm · DRC 0</td>
    <td align="center"><b>USB-C PD trigger</b><br/>2 layers · DRC 0 · ~29 min</td>
  </tr>
</table>

Plus a **CH340 USB-to-serial board: done in one 39-minute run, DRC 0, zero human intervention**. Requirements, timings,
human interventions and known shortcomings for every board are in the [showcase](docs/showcase-boards.md) (Chinese);
reproducible multi-model 5-board scores and full timelapses are published in
[edadesk-pcb-benchmark](https://github.com/zhoushoujianwork/edadesk-pcb-benchmark) and the
[live interactive leaderboard](https://eda.daboluo.cc/benchmark?ref=github_easyeda_agent).

## Get started in three steps

**1. Install the CLI and Skill** (detects Claude Code, Codex and Codex Desktop)

```bash
# macOS / Linux
curl -fsSL https://raw.githubusercontent.com/zhoushoujianwork/easyeda-agent/main/install.sh | bash
```

```powershell
# Windows PowerShell
irm https://raw.githubusercontent.com/zhoushoujianwork/easyeda-agent/main/install.ps1 | iex
```

**2. Install the connector** from the [EasyEDA extension marketplace](https://jlc-ext.com/item/zhoushoujian/easyeda-agent-connector)
(or import `easyeda-agent-connector.eext` from the [latest release](https://github.com/zhoushoujianwork/easyeda-agent/releases/latest)),
open your project, enable **Settings → Allow external interaction**, then check:

```bash
easyeda health   # lists daemon, connector, EasyEDA host and project readiness, with next steps
```

**3. Tell your agent what to build:**

```text
Use easyeda-agent to design a small CH340C USB-to-TTL serial board in the current project:
USB-C input, 3.3 V / 5 V selectable by jumper, header with GND/VCC/TXD/RXD/DTR/RTS,
two layers, as small as practical. Choose parts and check datasheets yourself, then finish
the schematic, placement, routing and silkscreen, run DRC and save.
```

> Skill only (e.g. for another agent host): `npx skills add zhoushoujianwork/easyeda-agent --skill easyeda-agent`.
> The Skill still needs the local `easyeda` CLI from step 1. See [quick start](docs/quick-start.md) for proxies and
> troubleshooting, and [mcp/README.md](mcp/README.md) for MCP clients.

## Open-source CLI vs. EdaDesk Desktop

The `easyeda-agent` engine, Skill and MCP stay open source under [MIT](LICENSE). If you want an out-of-the-box desktop workbench without wiring up CLI and extension updates by hand, try **[EdaDesk Desktop](https://eda.daboluo.cc/?ref=github_easyeda_agent)** (Windows x64 & macOS Apple Silicon):

| Dimension | easyeda-agent (CLI / Skill / MCP) | EdaDesk Desktop |
|---|---|---|
| **Best for** | Developers already using Claude Code, Codex or custom scripts | Hardware engineers wanting a zero-setup desktop workbench |
| **Install & updates** | Manual CLI + `.eext` connector setup | One-click installer with bundled auto-updating tools |
| **Workspace** | Terminal chat alongside EasyEDA Pro | Projects, AI chat and schematic / PCB / 3D preview in one window |
| **Models & agents** | Bring your own local AI agent / model | Local Codex / Claude Code, BYO models or hosted model service |
| **Design replay** | CLI logs and audit artifacts | Export full AI board-design runs as time-lapse GIFs |
| **License & links** | MIT open source · [Quick start](docs/quick-start.md) | Separate desktop app · [Download](https://eda.daboluo.cc/?ref=github_easyeda_agent#desktop) · [GitHub Releases](https://github.com/zhoushoujianwork/edadesk-release) |

> macOS Apple Silicon users can also install via Homebrew: `brew install --cask zhoushoujianwork/edadesk/edadesk`.

## Partners

The link below is an **ad**: if you sign up through it and pay, this project earns a commission. It does not affect how the
tools work, and you can use any model provider you like.

- **[OpenDesign Router ↗](https://router.open-design.ai/?utm_source=affiliate&utm_medium=creator&utm_campaign=affiliate_evergreen&utm_content=aff_140&ref=ad993c06e2d8474dabd34e9917d5702c)** (Ad): one key for GPT, Claude, DeepSeek, Gemini and other models, with OpenAI- and Anthropic-compatible APIs.

Want to partner with us? See [partner guidelines and contact](docs/partners.md) (Chinese).

## What it can do

| Scenario | Capability |
|---|---|
| **From requirement to board** | Part selection, datasheet reading, schematic, zoned placement, outline, stackup, AI routing, pours, silkscreen, DRC and save |
| **Libraries from PDFs** | Extract pin and package evidence, create Symbol, Footprint and Device, verify pin↔pad mapping |
| **Schematic cleanup** | Read the full connectivity graph, check floating pins, shorts, cross-sheet nets and designators, re-layout by module |
| **Part standardization** | Replace non-standard parts by LCSC C number while keeping designators, positions and PCB identity |
| **PCB placement and routing** | Module-aware placement, `pcb tidy` overlap clean-up, rule-aware routing with layer-change vias, 4-layer power planes, antenna keepouts |
| **Routing quality checks** | `pcb check` finds tiny segments, long diagonals, T-junctions, traces through parts and distant return vias that DRC ignores. A separate report flags potential length, return-path, power and thermal issues. Use `--pre-sim-all` to include lower-confidence hints based on net names. |
| **Silkscreen and delivery** | Label avoidance, board notes and logos; BOM, netlist, fabrication files, screenshots and audit logs |
| **Proven circuit blocks** | Reuse CH340, ESP32 auto-download, USB hub and buck blocks with placement, wiring and reconciliation |

See [features](docs/FEATURES.md) and [CLI status](docs/cli-STATUS.md) for the full scope.

## Why it is reliable

Dropping arbitrary JavaScript into an editor is hard to review and hard to recover from. easyeda-agent wraps capabilities in
**typed actions** with explicit inputs and outputs:

- **Check before writing** — target project, page, part identity and source data must match;
- **Read back after writing** — pins, nets, geometry and bindings, never screenshots or the agent's own claims;
- **Layered checks** — schematic `layout-lint → check → bridge-check → DRC`, PCB `layout-lint → check → native DRC`;
- **No blind retries** — partial success, timeouts and unconfirmed results stop and report;
- **Explicit saves** — key checkpoints save and reload; autosave is only a safety net.

```text
AI agent + easyeda-agent Skill        workflow, design rules, reference cases
        │
        ▼
easyeda CLI + local daemon            typed actions · validation · audit · artifacts
        │
        ▼
EDA Agent Connector (.eext)           runs inside EasyEDA, calls the official eda.* API
        │
        ▼
EasyEDA Pro project
```

See [architecture](docs/architecture.md) and [protocol](docs/protocol.md).

## Limitations

- Requires **EasyEDA Pro V4** (V4.1.60 or newer recommended); `easyeda health` reports the host version.
- Dense boards may still take several routing iterations; the official autorouter is only used when you explicitly ask for it.
- The extension API has no programmable undo. Source checks, write guards, readbacks and failure rollback reduce risk.
- Dielectric thickness, Er and copper weight are not fully readable through the current API; controlled impedance is never auto-approved.
- Datasheet-based library creation needs exact part identity and adequate evidence; otherwise the agent stops and asks.
- None of the showcase boards has been fabricated or powered up yet.

## Feedback and contributing

- CLI / Skill / MCP / connector issues: [easyeda-agent issues](https://github.com/zhoushoujianwork/easyeda-agent/issues)
- EdaDesk Desktop issues: [edadesk-release issues](https://github.com/zhoushoujianwork/edadesk-release/issues/new/choose) or in-app Feedback
- [Public PCB solver packages and contribution plan](docs/pcb-solver-community-design.md): run `make pcb-solver-test` offline
- [Circuit-block contribution guide](.agents/skills/easyeda-agent/references/standard-blocks-contributing.md)
- [Documentation index](docs/README.md), [development environment](docs/dev-environment.md), [repository rules](AGENTS.md), [public Agent Skill](.agents/skills/easyeda-agent/SKILL.md)

Thanks to EasyEDA Pro for its official extension API,
[@jlceda/pro-api-types](https://www.npmjs.com/package/@jlceda/pro-api-types),
[Freerouting](https://github.com/freerouting/freerouting), and the
[official EasyEDA extensions](https://github.com/easyeda).

## License

[MIT](LICENSE). Files ported from
[Easy_EDA_PCB_Beautify](https://github.com/m-RNA/Easy_EDA_PCB_Beautify)
under `extension/src/beautify/` retain Apache-2.0; see [NOTICE](NOTICE).
These engine licenses do not grant a license to the private Desktop source.

## Star History

[![Star History Chart](https://api.star-history.com/svg?repos=zhoushoujianwork/easyeda-agent&type=Date)](https://www.star-history.com/#zhoushoujianwork/easyeda-agent&Date)
