# Dev Environment & Debug Playbook

How to stand up a working loop against **EasyEDA Pro** and iterate on the
connector fast. Covers both the **desktop client** and the **web editor**
(`pro.lceda.cn/editor`), plus a **hot-reload** trick that skips the
uninstall→re-import dance entirely.

Companion docs: [connector-contract.md](connector-contract.md) (the wire
protocol & runtime constraints) and [protocol.md](protocol.md) (message
envelopes). This file is the operational "how do I run it" guide.
For Codex Desktop's in-app browser and a versioned local test, follow the
[Codex Web EDA runbook](codex-web-eda-runbook.md).

## 任务分支与 worktree

分支规则以 [AGENTS.md 的“分支与提交”](../AGENTS.md#分支与提交)为准；日常任务统一为：

`最新 origin/dev → 独立任务分支和 worktree → 验证 → PR 合入 dev → 核对远端 → 清理本任务分支和 worktree`

在已有仓库中先检查 `git status --short`、`git worktree list` 和活跃任务，再依次执行以下示例。
将 `fix/task-id` 和 `../easyeda-agent-wt-task-id` 替换为本任务唯一且尚未使用的名称；
fetch 失败或远端缺少 `dev` 时停止，不退回本地旧分支或 `main`：

```bash
git fetch origin
git rev-parse origin/dev
git worktree add -b fix/task-id ../easyeda-agent-wt-task-id origin/dev
cd ../easyeda-agent-wt-task-id
# 在此开发、运行与改动相关的检查，并只提交本任务文件。
git push -u origin fix/task-id
gh pr create --base dev --head fix/task-id --title "修复说明" --body-file pr-description.md
```

PR 描述文件是本地交付辅助文件，不纳入无关源码提交；合并和清理前也须处理该文件，
不能带着未跟踪文件强制移除 worktree。通过审阅和仓库要求的检查后合并 PR，回读合并状态
与 revision，并 fetch 核对 `origin/dev` 中的结果。主目录的 `dev` 仅在确认无 WIP、无活跃
会话冲突时用 `git pull --ff-only origin dev` 同步；有分歧则先协调，不 reset 覆盖。

交付记录保留任务 head、PR、合并 revision 和验证结果后，按根规则核对并移除本任务
worktree、本地及远端任务分支；其他工作树、未整合修改和冻结证据保留。正式发布另走
[发布集成流程](release-workflow.md#分支集成与发布来源)，任务 PR 不直接合入 `main`。

## The AI-agent automation testing loop (what this whole setup is for)

The pieces below combine into one repeatable loop an AI agent (or you) runs to
develop + regression-test the connector against a LIVE editor, hands-free:

1. **Bootstrap the live environment** — with a browser-control tool
   (chrome-devtools MCP) the agent opens the web editor, opens a project by
   `#id=<projectUuid>`, and waits for the connector to attach — no manual clicks.
   The agent-facing SOP (exact steps, retries, pitfalls) is
   [`.agents/skills/easyeda-agent/references/environment-setup.md`](../.agents/skills/easyeda-agent/references/environment-setup.md);
   §1–4 below are the manual equivalent.
2. **Iterate the connector fast** — edit `extension/src`, `make eext`, then
   **hot-reload** into the running editor via IndexedDB (§5) — no uninstall /
   re-import / restart. Go/daemon changes hot-reload via `air` (`make dev`).
3. **Verify against real geometry, not tests alone** — drive the typed actions
   against the live board; judge by data (`sch/pcb list`, `drc`, `check`,
   `layout-lint`), never by a screenshot alone (stale/blank-frame traps, Core
   Rule 7 in the skill). "Builds + unit tests pass" ≠ "works live" — several bugs
   this project shipped only surfaced on a real board.
4. **Probe → file → fix → merge → re-verify** — run a real design task as the
   probe (the default regression is the [minimal blink board](test-case-esp32-blink.md);
   the four-layer `esp32MiniRequire.md` board is an extended case;
   the copy-a-golden-board harness is `training/copy-check.py`), file each gap as
   a GitHub issue labeled `ready-for-agent`, let ClawFlow implement + open a PR,
   then **you merge and live-verify** (the operator can't do runtime acceptance —
   see the advisory-loop section at the bottom). The rolling gap/roadmap ledger is
   [2026-07 历史探针记录](https://github.com/zhoushoujianwork/easyeda-agent/blob/3283c05f8e42cdf8694bedf58330b71b3f3c667c/docs/reviews/2026-07-esp32mini-findings.md).

## TL;DR loop

```
make dev                       # daemon with air hot-reload (rebuilds on .go change)
# open EasyEDA (desktop or web), open a project, import the .eext once,
# enable "Allow external interaction"
easyeda daemon health          # windows[] should list your connected editor
easyeda project info --project <name>   # first typed action round-trip
```

## Prerequisites

- Go toolchain + `make` (see repo root `Makefile`).
- `air` for daemon hot-reload: `go install github.com/air-verse/air@latest`.
- Node ≥ 20 for building the connector `.eext` (`make eext`); run
  `npm install` in `extension/` once (brings `ws`, used by the hot-reload server).
- EasyEDA Pro: desktop client **or** the web editor `https://pro.lceda.cn/editor`.
- For the hands-free agent loop (optional): a **chrome-devtools MCP** server (drives
  the web editor + runs the hot-reload inject) and the **`gh` CLI** (the
  probe → issue → PR → merge cycle). Without them the manual §1–5 flow still works.

## 1. Start the daemon

```bash
make dev                 # air live-reload; leave running in a terminal
# or one-shot:
./bin/easyeda daemon start &
./bin/easyeda daemon health   # status=found; windows[] empty until a connector attaches
```

The daemon listens on `127.0.0.1:60832-60841` (`0xEDA0`-`0xEDA9`) and speaks the handshake in
[connector-contract.md](connector-contract.md).

普通命令发现已运行 daemon 时，仅正式 release CLI 可自动替换较旧、且 health 未声明 `lifecycle` 的 legacy 实例。`-dev.N`、git-describe 与源码开发 CLI 不自动替换；任何 `lifecycle` 字段（包括未知、不完整或 null）以及不可读 health 均不作为自动替换依据。自动替换还要求 health 提供有效正整数 `pid`，并从停止前同一份完整 health 绑定 PID 与版本交给现有停止身份复核；这不构成原子停止协议。`EASYEDA_NO_AUTOSTART` 优先禁止隐式启动与替换；缺失 daemon 时既有 release / `-dev.N` 自动启动策略、显式 daemon 命令及人工 update 不变。

旧版未声明 `lifecycle` 的 isolated 服务无法从 legacy 实例区分；隔离验收应显式设置 `EASYEDA_NO_AUTOSTART=1`，不能据此守卫宣称所有历史 isolated 实例均受保护。

连接器 WebSocket（`/eda`）只接受嘉立创 EDA 网页源（`lceda.cn`、`easyeda.com` 及其子域）、专业版桌面端（Electron）的精确来源 `https://client`，或不带 `Origin` 的本机进程，其他网页发起的握手会被拒绝并写入 `daemon.log`（`connector accept failed ... origin=...`）。被拒的来源同时出现在 `/health` 的 `rejectedOrigins` 里，`easyeda health` 会在没有窗口连上时直接提示“来源被拒”，这种情况重装连接器无效。在其他宿主地址打开编辑器时，用 `EASYEDA_CONNECTOR_ORIGINS=host1,*.host2,https://exact-host` 追加允许的源（带 `scheme://` 的写法按协议+主机精确匹配）后重启 daemon；Windows PowerShell 用 `$env:EASYEDA_CONNECTOR_ORIGINS = "..."`，须在启动 daemon 的同一会话里设置。

## 2. Open a project (this step is manual)

The connector activates via `onStartupFinished`, which only fires once a
project is open in the editor. **The CLI cannot open a not-yet-open project**
— that first open is always done in the editor UI:

- Desktop: File → Open, or pick a recent project.
- Web: double-click a project in the list, or navigate to
  `https://pro.lceda.cn/editor#id=<projectUuid>`.

Once open, document switching *is* scriptable:

```bash
easyeda doc ls --project <name>            # list pages/PCBs, ★ = active
easyeda doc switch <page|pcb|uuid> --project <name>
```

## 3. Import the connector + grant permission (first time per install)

1. **高级(A) → 扩展管理器(E)… → 导入** and pick the versioned package that
   `make eext` prints on its last line,
   `extension/build/dist/easyeda-agent-connector_v<version>.eext`. (A top-level
   `dist/*.eext` is a stale leftover from older builds — do not import it.)
2. A security prompt appears: external-interaction permission is **disabled
   by default**. Confirm it.
3. Enable the permission: in the connector's detail page, open the
   **配置 (Config)** tab and tick **允许外部交互 (Allow external interaction)**.
   Without it, every `eda.sys_WebSocket` call throws (see connector-contract.md).

After enabling, the connector's watchdog reconnects within a few seconds —
no manual Reconnect needed.

## 4. Confirm the round-trip

```bash
easyeda daemon health          # windows[] now lists connectorVersion / easyedaVersion / context
easyeda project info --project <name>          # structured data flows back
easyeda notify --project <name> --message "hi" --type success   # visible toast in the editor
```

Prefer `--project <name>` over `--window <id>`: it routes by project and
survives windowId churn across reconnects.

## 5. Hot-reload the connector (skip uninstall → re-import)

Re-importing a `.eext` is slow and error-prone: EasyEDA dedups by UUID, so you
must uninstall the old one first (a version bump alone silently fails), and an
already-open window keeps running the OLD code until reloaded. There's a much
faster path once you know where EasyEDA keeps installed extensions.

### Where extensions live: IndexedDB

EasyEDA Pro stores every installed extension in the browser's **IndexedDB**,
not on disk. This is true for both the web editor and the Electron desktop
client (the desktop app is a Chromium webview).

- **Database**: `User_<ownerUuid>_v6`. Inspect the existing names with
  `indexedDB.databases()` first: the desktop client can use the logged-in user's
  UUID rather than the project's `teamUuid`. Supply that existing owner UUID as
  `TEAM`; the injector still requires the exact installed connector UUID, version,
  permissions and bundle hash, and never creates a database.
- **Object stores**:
  - `extensionsIndex` — one record per extension, keyed by `uuid`. Fields:
    `config` (the parsed `extension.json`), `isEnable`,
    `isAllowExternalInteractions` (yes — the permission is just this boolean),
    `fileIndex`, `fileSize`.
  - `extensionsObjectStorage` — one record per file, key = `<uuid>|<path>`,
    with `source` being a `File` object. The connector's only executable file
    is `<uuid>|dist/index.js`.
  - `extensionsUserConfig`, `standaloneScript`.

### 固定修订的本地 DEV 工具包

无需改动原仓版本文件，可从 `dev` 历史的完整提交 SHA 构建独立工具包：

```bash
python3 scripts/build-local-snapshot.py --version 1.17.1-dev.1 --revision <完整40位SHA> --out <绝对输出目录>
```

脚本只提取固定修订到临时源码副本，在副本注入 connector/npm/Skill 版本与 changelog，
共享现有 `extension/node_modules` 依赖后执行 `make local-build` 及原有资产校验。
不安装、不启动 daemon、不发布；输出目录已存在时拒绝覆盖，失败不暴露半包。
`local-dev.json` 的 `sourceDirty:false` 指固定修订快照，不描述调用者工作目录；
未提交文件不进入构建。`versionInjected:true` 表明 DEV 版本由构建副本注入，原提交并不自带此版本。
完整多平台资产和校验清单保留，另将 metadata 的 SHA256 加入 `checksums.txt`。
缺少已有依赖时直接失败，不自动安装。
离线 smoke 仅在显式 `--local-dev` 下接受可选的 `local-dev.json`，并校验其 SHA256、固定修订及版本元数据；没有该文件的普通本地构建仍兼容。
该校验只证明本地候选包完整性，不代表正式发布或现场 EDA 验收通过。

### The trick

Overwrite the `<uuid>|dist/index.js` record with a freshly-built bundle, bump
`config.version` in `extensionsIndex`, then reload the page. EasyEDA re-reads
the extension from IndexedDB on load, so the new code runs — **no uninstall,
no re-import, no file dialogs**.

### Transport constraint

The editor is HTTPS, so `fetch('http://127.0.0.1/...')` is blocked as mixed
content. But `ws://127.0.0.1` is allowed (that's exactly how the connector
reaches the daemon). So move the new bundle over a **local WebSocket**, not
HTTP.

### Steps

Two committed scripts do this end to end — no external tooling needed:
`extension/scripts/hot-reload-server.mjs` (the WS file server) and
`extension/scripts/hot-reload-inject.js` (the browser-side IndexedDB writer).

```bash
# 0. One-time: install the ws devDependency the server uses.
(cd extension && npm install)

# 1. Prepare an independent X.Y.Z-dev.N version in connector/npm/Skill metadata
#    and changelog; build and install the local package (no public release).
make local-build VERSION=vX.Y.Z-dev.N DIST="$PWD/dist/local-vX.Y.Z-dev.N"

# 2. Serve the fresh bundle over a local WebSocket (one-shot; exits after serving).
node extension/scripts/hot-reload-server.mjs &     # ws://127.0.0.1:8790

# 3. In the EDITOR PAGE, run hot-reload-inject.js. Agent-driven default (no CDP):
#      easyeda debug exec --project <project> --timeout 60 --code \
#        "$(cat extension/scripts/hot-reload-inject.js); return await hotReloadConnector({...})"
#    EXPECTED_SHA256 = the installed bundle:
#      unzip -p extension/build/dist/easyeda-agent-connector_v<old>.eext dist/index.js | shasum -a 256
#    (A wrong guess is safe: the injector aborts both writes on mismatch.)
#    Fallbacks: paste into the browser console, or a chrome-devtools evaluate_script.
#    Call hotReloadConnector with TEAM, UUID, VERSION, EXPECTED_VERSION,
#    EXPECTED_SHA256 (fresh installed bundle hash) and BUNDLE_SHA256 (local hash).
#    It checks the existing permission/version/hash, atomically updates both
#    records, verifies the stored result, then schedules the host reload.

# 4. Verify the new code is live.
easyeda daemon health                       # connectorVersion shows the new version
```

If the editor has unsaved/open library documents, Chrome may show “重新加载此网站？”
after step 3. Confirm **重新加载** in the browser; until that dialog is handled the old
connector's `debug.exec_js` request can remain at the head of its FIFO and later typed
actions will correctly refuse with `CONNECTOR_QUEUE_BLOCKED`. After reload, wait for a
new `windowId`/`connectedAt` in `easyeda daemon health` before issuing a write.

The inject script writes the IndexedDB records described above; the server reads
`extension/dist/index.js` + the version from `extension.json`. The server takes `--port`, `--bundle` and `--keep`; the injector accepts
`PORT` and `RELOAD` options — see the file headers. Both hashes are required.
The injector rejects missing/disabled installations and never changes permission
flags. Its single readwrite transaction remains alive while hashing the old File;
puts execute inside an IndexedDB event callback so the transaction is active.
An identity/hash error or failed put aborts both writes.

`connectorVersion` in `daemon health` is compiled into `index.js`
(`CONNECTOR_VERSION`), so a changed value is proof the new bundle is running.

For a same-version development build, `make connector` is sufficient; do not
infer loaded code from the version alone. Compare the stored bundle hash with
`extension/dist/index.js`, confirm a new window ID / connectedAt after reload,
and run the changed action through the ordinary CLI. The inject script also
works via `easyeda --project ceshi debug exec` in the in-app browser (verified
2026-09-08): this avoids browser-control timeouts and manual reinstall. Save
open schematic and PCB documents first. Prefer this committed workflow before
asking the user to uninstall/import the connector.

### Minimal WS protocol (if you build your own transport)

Server is request/response over a JSON WebSocket:

- Client → `{"action":"getUpdatedFileTree","fileList":[]}`
  Server → `{"action":"getUpdatedFileTree_Response","fileList":[{path,id,hash,status},...]}`
  (empty `fileList` makes the server mark everything as `add`.)
- Client → `{"action":"updateFile","file":{"path":"index.js","id":..,"hash":..}}`
  Server → `{"action":"updateFile_Response","success":true,"file":{path,hash,size,mtime,content}}`
  where `content` is base64.

The IndexedDB key uses the connector's install path (`dist/index.js`), while
the server's `dir` root maps to that dir's contents — so a server file `index.js`
lands at IndexedDB key `<uuid>|dist/index.js`. Mind that offset.

## Troubleshooting

- **`daemon health` shows `windows: []`** — the connector isn't attached.
  Check: project actually open? permission "允许外部交互" enabled? For a
  freshly-imported connector in an already-open window, reload the page to
  trigger `onStartupFinished`.
- **Permission toggle is hard to find** — it's not on the extension card;
  it's in the connector's **detail page → 配置 (Config)** tab.
- **Uninstall confirm dialog is flaky to automate** — ticking the "I
  understand" checkbox re-renders the confirm button. Prefer the hot-reload
  path (section 5), which never uninstalls.
- **`fetch` to the daemon/localhost fails in the editor** — expected;
  HTTPS→HTTP mixed content is blocked. Use `ws://127.0.0.1` (the connector and
  the hot-reload transport both rely on this being allowed).
- **Automating the web editor via chrome-devtools**: it uses a dedicated
  Chrome profile. If it errors with "browser already running", a stale Chrome
  is holding that profile — kill the process using that `--user-data-dir` and
  let the tooling relaunch. The extension install persists in the profile, so
  you don't need to re-import after the relaunch.
- **Network blocks a git host** (e.g. a corporate gateway blocking a mirror) —
  clone from a machine with open egress (a cloud VM) and copy the tree back.
- **Connector port-scans forever (`WebSocket ... closed before ... established`
  on every port 60832–60841), `daemon health` shows a daemon but `windows: 0`** —
  usually TWO daemons fighting over the port: `air` restarted the daemon after a
  `.go` edit but a previous instance lingered, so `/health` answers on the port
  while the other instance's `/eda` WebSocket never completes the handshake.
  Diagnose + fix:
  ```bash
  pgrep -fl "easyeda daemon"          # >1 line = orphans fighting
  lsof -iTCP:60832 -sTCP:LISTEN -n    # which PID owns the port
  pkill -f "easyeda daemon"; sleep 2  # kill all, then start ONE clean:
  nohup ./bin/easyeda daemon start > /tmp/easyeda-daemon.log 2>&1 &
  ```
  Then reload the editor page so the connector re-handshakes. (If you run the
  daemon under `make dev`/air, prefer letting air own it — but after a messy
  restart, a single clean `daemon start` is the reliable reset.)

## Notes

- The connector persists in the browser/profile's IndexedDB, so it survives
  restarts of the editor. Wiping site data removes it.
- The hot-reload approach touches EasyEDA-internal IndexedDB structures that
  are **not an official, stable API** — treat it as a dev-only convenience and
  re-verify the store names/keys if EasyEDA bumps its schema version
  (`_v6` today).

## Native net-label compatibility (verified 2026-09-05)

EasyEDA's official `eda.sch_PrimitiveAttribute.createNetLabel(x, y, net)` API
is documented as a **BETA** API and is marked **"ADD since EDA v4"**. The
arguments are simply the schematic X/Y coordinate and a non-empty net name;
there is no alternate direction/rotation argument. The connector's
`net_label` implementation passes that signature correctly.

Do not infer support from the editor UI alone: manual placement of a net label
may work while the typed connector call hangs. In EasyEDA 3.2.186, a live
`sch connect --kind net_label` probe timed out while awaiting the native promise
and rolled back the stub wire, even with connector 1.3.1. The same page could
still be made electrically correct by placing EN as a net label in the UI;
the connector readback exposed the EN net name but did not enumerate the native
label as `componentType: "netlabel"`.

When diagnosing this class of issue, follow this order:

1. Run `easyeda health` and record the exact EasyEDA and connector versions.
2. Read the official API page and check its "ADD since"/BETA note before
   changing arguments.
3. Run a one-pin live probe, then immediately `sch read`/`sch check`; never
   assume a timeout means nothing landed.
4. If the native promise does not settle, retain the input, created IDs and
   fresh inventory as an unknown/partial write. Do not retry or delete a stub
   while the original call can still complete. V3 is rejected before dispatch;
   use a supported V4 runtime for a new isolated probe.

2026-09-25 correction for **Web 4.1.60**: the native promise can settle with an
empty return after actually creating a visible wire `Name` attribute. dev.19+
verifies a unique new attribute, its coordinates/visibility and parent wire
network, rather than assuming an empty return means no write. Both direct
labels and `connect_pin` passed save/reload checks. See the
[B06 evidence](https://github.com/zhoushoujianwork/easyeda-agent/blob/3283c05f8e42cdf8694bedf58330b71b3f3c667c/docs/reviews/2026-09-24-v1.6.0-dev19-B06-repair.md); this does not
change the historical V3 compatibility boundary or authorize GUI engineering.

## Advisory loop: what the implement operator can and cannot do

ClawFlow's implement operator runs `claude -p` in a **headless worktree** — it
has the repo source but **no live EasyEDA editor, no connected connector, no
running daemon with an attached window**. That draws a hard line:

| Task type | Operator? | Examples |
|---|---|---|
| **Code / doc change** | ✅ yes | new `pcb check` rule, `sch rebind-*`, netlist cross-check |
| **Runtime acceptance** | ❌ no | end-to-end board bring-up, any `pcb drc passed:true` gate |

**Why runtime acceptance can't go through the operator**: its pass criteria
(`pcb drc passed`, `pcb check` 0 ERROR, BOM saved) are **runtime products** that
only exist by driving a live editor through the S0–S6 / P0–P10 flow. No source
edit produces them, and the headless worktree shows `windows: []` — every flow
command returns `NO_CONNECTOR`. A correct operator run on such an issue **fails
and says so** (it must not fabricate a "DRC passed" PR — that violates the
"never feed a pre-cooked answer" rule).

**The advisory loop, done right:**
- Code/doc issues → label `ready-for-agent` → operator evaluates, implements,
  opens a PR, auto-merges → **you re-verify** with the editor loop (build + tests
  for code correctness, then run the new command against a live board).
- Runtime-acceptance issues (e.g. the ESP32 end-to-end regressions) → **do NOT**
  label `ready-for-agent`. Mark them as interactive/manual and run them from a
  session that has chrome-devtools MCP + a live daemon + a connected editor.

Verified 2026-07-06: issues #44 (rebind actions) and #45 (netlist cross-check)
went code → operator → PR → auto-merge → re-verified in an editor session; issue
#42 (ESP32 end-to-end) was correctly `agent-failed` by the operator with a
precise "no attached editor" explanation.
