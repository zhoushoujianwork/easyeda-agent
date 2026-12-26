# easyeda-agent MCP

Local stdio MCP adapter over the existing `easyeda` CLI/daemon. It exposes 15 legacy
tools: connection health, action discovery, one tool for each of the seven safe
action domains, circuit blocks, the guarded workflow state machine, project transfer,
and three PCB layout/routing composites (`easyeda_pcb_layout_lint`, `easyeda_pcb_tidy`,
`easyeda_pcb_autoroute`). The
arbitrary-JavaScript debug domain is deliberately not exposed.

With a CLI supporting `easyeda plugin catalog`, up to seven additional read tools
are available. Pass an explicit window to `easyeda_project_context`,
`easyeda_component_search` and `easyeda_component_resolve`. Use up to eight
keyed items per batch, retry only failed items, and verify identity before
placement. Missing pin data stays unknown.

For the current schematic, pass window and documentUuid to
`easyeda_schematic_read` (components, nets or floatingPins) or
`easyeda_schematic_check` (electrical findings only, also run `sch check --json` for layout). Use `easyeda_command_guide` with up to eight command paths in `commands` for offline flag and subcommand discovery. For the next page pass nextOffset as
offset and nextSnapshot as snapshot. The digest covers returned circuit data,
not the full sheet source. Checks do not save, switch tabs or run native DRC.
A missing netlist cannot establish unconnected pins or a passing check. See [tool examples](../docs/agent-plugin-detail.md).

```bash
npm ci --ignore-scripts
EASYEDA_BIN=/absolute/path/to/easyeda npm test
EASYEDA_BIN=/absolute/path/to/easyeda npm start
```

Use `easyeda_schematic_plan` for a read-only placement preflight and
`easyeda_design_verify` to compare placements with the active sheet.
Both accept window, documentUuid and placements (1–8 entries with uuid,
libraryUuid, designator, x and y). The plan is data only. Hosts must authorize
and version-check any subsequent write separately.

Codex registration:

```bash
codex mcp add easyeda-agent \
  --env EASYEDA_BIN=/absolute/path/to/easyeda \
  -- node /absolute/path/to/mcp/src/server.mjs
```

The MCP process does not access EasyEDA directly. Mutations still pass through
the Go daemon, connector, workflow gates, audit log, and official `eda.*` API.
Mutating typed actions except `project.create` require both `project` and `doc`; use `easyeda_actions`
before calling a domain tool to inspect its typed payload. Workflow operations
use structured MCP fields instead of accepting arbitrary CLI options.

After registration, restart the MCP client so it discovers the new server. Run
`easyeda_health` first, then use `easyeda_actions` to select the exact typed
action. The Skill's inspect-before-mutate, save, reload, DRC, and workflow-gate
rules continue to apply to MCP calls.

## PCB layout and routing tools

These wrap CLI composites so an agent can plan **and apply** layout work, not
only a person in the desktop panel. All three require `project` and a PCB `doc`.

- `easyeda_pcb_layout_lint` (read-only): pad-level overlap/short/off-board,
  spacing and ratsnest crossings. Run before routing.
- `easyeda_pcb_tidy`: one-click tidy. `apply:false` (default) returns the move
  plan; `apply:true` pushes overlapping envelopes apart to `gapMil` (default
  20 mil), pulls loose small parts toward their neighbours, re-reads and rolls
  back on regression. Refuses a routed board unless `allowRouted`.
- `easyeda_pcb_autoroute`: the official router on the named `nets` (one or two
  per call); existing copper is kept. Off by default: routing is done by the
  agent, and the tool requires `userRequest` (the user's own words asking for
  autorouting), which it passes as `--user-requested`.

Every write still ends with save → reload → fresh readback (and DRC after
routing); MCP hosts should show these as destructive tools for approval.

## DeepSeek Harness (DSH) 集成

DSH 原生支持 skill 与 MCP client 两种形态，本仓库两者都已具备，接入是配置级
工作：详见 [`docs/dsh-integration.md`](../docs/dsh-integration.md)。要点：skill
软链到 `~/.dsh/skills/` 即被发现；MCP 在 profile 的 `cordis.patch.yml` 加一个
`@deepseek-ai/dsh-mcp-client` 实例（`serverName: easyeda`，指向本目录
`src/server.mjs`）即可，工具以 `mcp__easyeda__easyeda_*` 命名。注意 in-box
插件无需 pnpm 安装（fallback 从 dsh 安装目录解析），profile 里误装旧版会遮蔽
fallback。

## Creating a project from the home screen

Call `easyeda_health` and choose the intended connected window. Then call
`easyeda_project` with the following shape (replace the window ID):

```json
{
  "action": "project.create",
  "window": "<windowId from easyeda_health>",
  "payload": { "friendlyName": "New project", "open": true }
}
```

Do not supply `project` or `doc`: the new project is not an existing routing
target, and a home tab such as `tab_page1` is not a schematic/PCB document.
The adapter rejects contradictory routing instead of forwarding it to the
CLI document guard. The explicit window requirement also prevents implicit
selection between multiple editor windows.

Creation only makes the project container. Inspect the returned `created`,
`opened`, and `partial` fields and read back project state before continuing;
an open failure must not trigger blind duplicate creation. Document creation
is a separate operation. This exception does not relax routing requirements
for other mutations, including `schematic.page.create` and `board.create`.

The connected extension must implement `project.create`. If the call returns
`UNKNOWN_ACTION`, update the connector to a version providing that handler;
a compatible version reported by `easyeda_health` alone does not prove action
availability. Do not retry creation with a fabricated `doc` to work around it.


## Project transfer

Use `easyeda_project_transfer` for `operation: "open"` or `"export"`. Both require
an explicit `window` and `projectUuid`, without `project`/`doc` routing. Opening
requires `allowDiscardUnsaved: true` after saving all documents; optional `pageUuid`
waits for a schematic page and verifies its active identity. Export requires a new
`out` path ending in `.epro2`; it verifies the active project before/after capture,
validates ZIP integrity and reports SHA-256 without overwriting an existing file.
`restoreVerified: false` means an import round trip has not been verified.

These commands require the matching CLI build. Fixed official-API adapters support
released connectors without exposing arbitrary JavaScript to the MCP caller.

Project transfer requires connector handlers `project.open` and `project.export` and the matching CLI/daemon catalog. Both are catalogued; prefer `easyeda_project_transfer` for native export because the CLI validates and writes the archive. Old daemons/connectors reject unknown actions; no debug.exec_js fallback.

For visible PCB markings use `easyeda_pcb_silk_read`, `easyeda_pcb_silk_plan` and `easyeda_pcb_silk_verify`. These only inspect the active PCB. A plan does not authorize changes or prove geometric clearance.
