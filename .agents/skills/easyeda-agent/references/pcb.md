
# EasyEDA PCB

Drive `easyeda-agent` typed actions. Run `easyeda actions` for the live machine-readable
list. 工程写入只允许参数化数据经 Cobra 子命令、typed action 或 `easyeda apply` 执行；
缺接口就补工具并验证，禁止用 `debug.exec_js`、GUI、CUA 或手工编辑兜底。

> **PCB design rules live in this skill's references** — especially
> [`pcb-layout-conventions.md`](./pcb-layout-conventions.md)
> (placement priority P0–P7, stackup-conditioned decoupling, thermal/SI/DFM/grid rules,
> each with a data-detectable check). This operational skill **links** to it — single
> source, never copy the rules here.

> **本文导航**:块的 PCB 约束(先查)· 坐标系与模型 · Workflow · Actions(Navigation / Board /
> View / Read·inspect / Routing / Copper pour / Keep-out regions / Filled region / Sch→PCB sync /
> Layout adjust)· Board outline(板框)· Auto-layout · Guardrails。

## 块的 PCB 约束(先查)

板上任何来自**电路块**的模块,其 PCB 约束在块里——`easyeda blocks show <id>` 读四张 map。做 PCB
前先把本板用到的块 show 一遍,把 `severity=must` 的约束抄进对应阶段:

- `placement` → **P2** 板边 / 朝向(edge/side/orientation;非对称连接器 USB/SD/IPEX 朝外,须用户确认)
- `pcb_layout` → **P2** 去耦/晶振贴脚距离(`*-adjacency`)· **P8** EP 热过孔/接地缝合(`ep-*`)·
  **P4** RF keepout / 巴伦镜像(`rf-*` / `balun-mirror`)
- `signals` → **P7.0** 差分 / 阻抗 / 等长
- `silk` → **P9** 逐脚标注

通用启发式布局会漏掉 CC1101 巴伦镜像、ESP32 模组 EP 热过孔、去耦 ≤2mm 贴脚这类块专属约束——design-flow
的 P 阶段会逐个引用,这里是提醒:**做 PCB 前先 show 一遍本板的块**。

## Coordinate system & model (load-bearing)

- **Data unit = `1 mil`** (schematics are `10 mil` / 0.01in — different). **y-UP**: +y renders upward.
- **Component `x`/`y` = the ANCHOR (footprint origin), usually NOT the bbox center** — and the anchor-to-center offset rotates with the part, so the mismatch is worst on rotated parts (#105). **Plan in bbox centers, write with center semantics**: `pcb list --include-bbox` returns each part's `center` `{x,y}` (bbox geometric center, CLI-computed) alongside `bbox`; `pcb modify --id <pid> --center --x <cx> --y <cy>` takes the DESIRED center and converts to anchor via the live bbox. `--center` refuses a same-call rotation change (rotating alters the offset the conversion reads) — rotate first, then `--center` in a second call. Raw `--patch '{"x":…,"y":…}'` stays anchor semantics.
- **显示原点不移动几何**：`easyeda pcb origin get/set --x <mil> --y <mil>` 读写画布显示 offset。
  设置前后用 `outline-get` 和一个器件坐标核对几何完全不变；迁移已有板时根据实际 offset 语义计算，
  不通过平移整板伪造左下原点。
- Every component is bound to a **layer** (`TOP` / `BOTTOM`). **No left/right mirror — only flip** (change layer via `pcb.component.modify`).
- **No programmatic undo.** Snapshot before/after into the audit log; pull a **fresh `primitiveId`** right before mutating.
- `pcb.component.delete` returns a boolean meaning *"operation completed"*, **not** *"actually deleted something"* — don't rely on it; verify with `pcb.components.list`.
- Layout actions (`align` / `distribute` / `grid_snap` / `components.move` / `components.arrange`) require explicit `primitiveIds` (CLI `--ids`); they never act on the canvas selection, which may be the user's.

## Workflow

1. `easyeda daemon health` → confirm a connected window (route by `--project <name>`; `--window <windowId>` only for fine control). Context is live — refreshed on every action AND, with connector ≥ v0.5.7, pushed by the heartbeat within ~3s of a UI tab-switch (so health follows the UI even with no command run). `connectorVersionOk: false` flags a stale connector loaded in an open window (fully quit + relaunch EasyEDA).
2. `easyeda doc ls --project <name>` → see every openable doc (★=active). If the active doc isn't the target PCB, `easyeda doc switch <PCB-name|uuid> --project <name>` (cross-type PCB↔schematic works). **With 2+ windows open, `--project`/`--window` is REQUIRED** — without it the command only auto-targets when exactly one window is connected, else errors `no EasyEDA connector is available` (a momentary connector reconnect can also trigger this — just retry). (Low-level equivalent: `document.current` → `pcb.documents.list` → `document.open <pcbUuid>`.)
3. **Inspect before mutating**: `pcb.components.list` (`includeBBox`+`includePads`), `pcb.layers.list` (read `copperLayerCount`), `pcb.nets.list`, `pcb.board.info`.
4. 模块布局先以 `pcb dump` 保存实测 anchor/bbox/pads，再用 `pcb layout-plan` 离线生成候选；
   选择后经 `easyeda apply` 串行写入，禁止在现场逐件试摆。
5. 小批执行后回读对象与差异；稳定检查点显式保存，需要持久化证据时再做有界 reload/readback。
6. 删除、清板等不可逆动作只在用户已授权范围内执行并保留前快照；普通布局、保存和只读检查
   不依赖 workflow/stage、评分或人工签字。
7. Summarize moved/changed primitives, warnings, and artifacts.

`pcb check --strict` 对任何 WARN/ERROR 返回非零，包括只由当前规则产生的 `clearance`
ERROR；INFO 不阻断。读取 `findings`、`summary.errors`、`limitations` 与 stderr 的跳过项，
不能以进程码或 `passed` 替代未覆盖项目的证据。`summary.errors`/`warnings`/`infos` 按 finding 级别各计一次，三者之和等于 `total`；
clearance 明细只列前 40 条，其余计入 `summary.omitted` 与 `errors`，并在 `limitations` 写明。

已有工程的 SCH↔PCB 对账同时保留带真实引脚的 `sch list`、connectivity、带焊盘的
`pcb list` 与 `pcb dump --include-copper`。当前 canonical/dump 投影不足以替代原始
`uniqueId` 关联键；按键核对器件、位号和 pin→pad→net，机械件及显式 NC 单独解释。
Board 绑定正确且可见 pin/net 一致时，官方 `Import Changes` 告警仍可能未解释；保留
原始 DRC，不以自动 rebind/import 消警。未知或不支持的焊盘几何不是空铜；源码 getter
也不保证包含封装库，见[源码依赖边界](document-source.md#已有-pcb-的依赖边界)。

## Actions

### 制造文件导出

先完成该版本的保存、真实重载、新回读以及独立设计/制造检查；导出本身只读，不代替这些步骤。

```sh
easyeda pcb export-gerber --project <uuid> --doc <pcb-uuid> --window <window-id> --out ./board-gerber.zip
easyeda pcb export-placement --project <uuid> --doc <pcb-uuid> --window <window-id> --format csv --unit mm --out ./board-placement.csv
easyeda pcb export-placement --project <uuid> --doc <pcb-uuid> --window <window-id> --format xlsx --unit mil --out ./board-placement.xlsx
```

命令仅封装官方 beta `getGerberFile` / `getPickAndPlaceFile`，保留宿主返回的文件原字节。
Gerber 默认 mm/4:5、不生成彩色丝印；`--unit inch` 默认 3:6，可显式 `--digital-format 3:6`。
坐标默认 csv/mm，可选 xlsx、mil。`--name` 是传给宿主的文件 basename，默认取输出 basename。
必须指定活动 PCB 的精确窗口及不存在的输出文件，前后完整板回读的身份、tab 和 semantic SHA
须一致；输出 JSON 保留 artifactId、文件大小/SHA、exportContext、板版本及内容读取结果。
Gerber ZIP 列出文件名、大小、SHA 和可识别类型；坐标文件读取 designator/midX/midY/layer/rotation，
单位保持请求单位，不擅自转换。CSV 支持 UTF-8 或带 BOM 的 UTF-16（官方常返回 UTF-16LE/tab），
分隔符支持逗号、分号或 tab；只解码读取，不改写原字节。XLSX 读取实际单元格及共享字符串，
公式、缺字段或非数值坐标拒绝。未知文件结构失败，不猜测或重写成“可用文件”。
文件上限 20 MiB，ZIP 展开上限 100 MiB；空板、getter 无文件、宿主不支持、版本漂移或校验失败
均非零退出，不产生最终文件，不自动重试或使用 GUI/任意 JS 兜底。已有输出拒绝覆盖。
`manufacturingAccepted:false` 明确表示仅验证了导出传输与内容结构；清单不证明层覆盖、钻孔、
坐标原点、底面镜像或装配旋转已经过制造商审核。下单前逐项核对，不自动下单。

### 真实 PCB 三维导出

```sh
easyeda health
easyeda doc switch <pcb-uuid> --project <project-uuid> --window <edadesk-window-id>
easyeda pcb export-3d --format obj --project <project-uuid> --doc <pcb-uuid> --window <edadesk-window-id> --out ./board-3d
easyeda pcb export-3d --format step --project <project-uuid> --window <edadesk-window-id> --out ./board-step
```

`pcb.export.3d` 只走官方 beta `pcb_ManufactureData.get3DFile`，要求活动页是 PCB，
原样传输返回文件，大小上限 20 MiB。接口说明：
[get3DFile](https://prodocs.lceda.cn/cn/api/reference/pro-api.pcb_manufacturedata.get3dfile.html)。
命令要求精确 `--window` 和不存在的 `--out` 目录；先后采集完整板回读并核对身份与
`semanticSha256`，校验模型字节、哈希、OBJ 网格或 STEP 签名，以及 ZIP 的 CRC、路径和展开上限。
目录含 `board-before.json`、`board-after.json`、`export-response.json`、模型和 `manifest.json`。
失败保留已有证据，不自动重试；`manifest.status=export-verified` 不等于交互预览或制造验收通过。

默认 `--format obj --model-mode Outfit --elements 'Component Model'`，导出板体和元件。
需额外表面图形时显式加 `--elements 'Component Model,Via,Silkscreen,Wire In Signal Layer'`；
附加几何以宿主输出为准，不能据文件存在证明铜面与丝印显示正确。
官方宿主可能返回 ZIP，不能按扩展名假设是裸 OBJ。OBJ 预览要保留同包材质路径。
默认不自动生成器件模型；`--auto-generate-models` 明确请求按高度生成的占位外形，必须标注。
`models[].status=bound|unbound|unknown` 只证明当前绑定状态，不证明模型成功进入导出文件。
STEP 仅能包含从 STEP 导入的元件模型。导出后独立核对板体、器件、朝向、缺项及可旋转缩放；
不以文件非空、命令成功或所有模型已绑定代替显示与完整性验证。

### 参数化外壳（离线生成 STL）

EDA 内置 3D 外壳没有创建接口，外壳由 CLI 离线生成，不写回工程：

```sh
easyeda pcb dump --project <project> --out board.json
easyeda pcb 3d models --project <project> > models.json
easyeda pcb enclosure plan --board board.json --models models.json --top-cutout SW1 --height J1=8.5 --out spec.json
easyeda pcb enclosure build --spec spec.json --out ./enclosure
```

- `plan` 的 warnings 列出用默认高度的器件：查规格书后用 `--height REF=mm` 重跑，别手改总高。
- 螺丝柱只从真实钻孔识别：圆孔 ≥ 2.1 mm（按孔径选 M2–M6）且该器件焊盘无信号网络（空或 GND）。
  位号不参与判断（很多板把排针叫 H1）；回读缺孔数据时只按 HOLE/MOUNT 封装名兜底并给警告。
- 没有安装孔时用 `--pillar X,Y[,M3]` 加螺丝柱（位置须避开器件，`build` 会检查）；都不加时上下壳自动放 4 个卡扣。
- `--type slide` 生成推盖盒（需矩形外形，`--slide-side` 选出盖方向）；`build` 会检查盖板能否滑出。
- 交付前打开 `preview.png` 看一眼；靠得太近的推导开孔会自动合并，warnings 里仍有细于 0.8 mm 的结构就调整参数。`--step` 另出 STEP（未经 CAD 验证）。
- 挖槽/开孔/凸台统一写在 `features[]`：平面形状 + `z` 范围，`op` 为 `add` 或 `cut`。
- `build` 失败只写 `manifest.json`；交付前看预览，注意相邻开孔间的细小隔条。

### 器件 3D 模型核对与修正

```sh
easyeda pcb 3d models --project <project> [--missing]
easyeda pcb 3d transform --ref J1 --offset-z -3 --unit mm --dry-run --project <project> --doc <pcb>
easyeda pcb 3d bind --ref U1 --model <modelUuid> --model-library <libUuid> --dry-run --project <project> --doc <pcb>
easyeda pcb 3d export-shell --format stl --window <id> --out ./shell.stl
```

- `models` 只读：逐器件给出绑定模型、摆放（`3D Model Transform` 的尺寸/旋转/偏移 XYZ，mil/度，
  映射为现场样本推断 `inferred`）、`Height` 属性与 bound/unbound/unknown 计数。补模型前先跑 `--missing`。
- `transform` 只改给出的轴，其他轴与其他属性保持；`bind` 只改这一个实例，不改器件库关联
  （库级用 `lib device set-model3d`），摆放沿用旧值，换绑后用 `models` 复核尺寸与偏移。
- 两个写命令先 `--dry-run`；回读出现任何别的属性或位号变化即 `partial` 非零退出并附写前值，
  不要重试。持久性按 `pcb save → doc reload → pcb 3d models` 确认，几何以导出模型为准。
- `export-shell` 只导出在官方外壳编辑器里画好的外壳；接口不能创建外壳，未设计时明确报错。
- 状态：四个命令已在 Web 4.1.78 现场验证（写命令经保存重载回读与导出几何核对）；
  摆放 9 个数中只有偏移 Z 经几何验证，其余按尺寸/旋转/偏移 XYZ 推断。外壳正向导出未验证。
  设计与边界见仓库 `docs/pcb-3d-design.md`。

### Navigation

- `pcb.documents.list` — all PCB documents in the project (uuid + name); pair with `document.open`.
- `pcb.document.delete` — delete one **unbound** PCB document (**confirm** — no undo) after an exact `--uuid` + `--expected-name` preflight; a PCB still bound to a Board is refused (use `board.delete`, or `board delete --keep-documents` to unbind first). Verified by a fresh readback that it is no longer listed; documents removed with a reuse-module PCB are reported in `alsoDeleted`. CLI: `easyeda pcb doc-delete --uuid <pcbUuid> --expected-name <name> [--dry-run] [--no-tree-refresh]`; refreshes the project tree like `board.delete`.
- `document.open` — open any document (schematic page or PCB) by uuid; the cross-type switch entry. `doc open/switch`
  now require both active-UUID match and a settled object inventory; a tab ID or URL change with unreadable objects returns
  failure instead of a false success.
  打开前通过当前 tab 查询官方分屏 ID，存在时显式传给宿主，避免关闭 PCB 后默认分屏
  定位挂起；查不到时保留宿主默认行为，不猜 ID。返回 `ready:true` 至少要求当前 UUID
  与目标一致；PCB 身份确认不代表器件数据已完成加载，后续仍需读取验证。
- `pcb.board.info` — current Board (schematic↔PCB linkage) + current PCB; the prerequisite context for `import_changes`.
- `easyeda pcb import-changes --schematic <uuid>` — typed 导入只点击一次确认，后续只观察弹框关闭；关闭超时或 PCB 非空 uniqueId 重复属于未验证的部分写入，保留原回包与实例 ID，不自动回填、重试或继续队列。导入后仍须将全部位号、uniqueId 与焊盘网逐项对参数源，并保存重载；数量相同或 imported:true 不代替身份和电气验证。

### Board (板子/组合 — the schematic↔PCB binding)

A **Board groups exactly one schematic + one PCB** — that is how the two are kept
together, and what `import_changes` follows. Boards are identified by **name**, not
uuid. CLI: `easyeda board …`. Maps to `eda.dmt_Board.*`.

- `board.list` / `board.current` — all boards (name + bound schematic + pcb) / the current one. A board can hold only a PCB or only a schematic — the missing side is reported as `null`.
- `board.create` — bind a schematic and/or PCB into a new board (`--schematic` / `--pcb`). The fix for a floating/unlinked PCB before `import_changes`.
- `board.rebind` — repair a **stale/orphaned** Board binding (e.g. a rebuild-from-empty PCB left the Board pointing at a deleted schematic uuid, crashing `board list` and faking a DRC Netlist Error): deletes the old Board (by `--name`, else current) and re-creates it bound to `--schematic` (+ `--pcb`), rolling back on failure; `--force` to move a schematic already bound elsewhere. 曾被 daemon 挡成 `UNKNOWN_ACTION`(protocol 目录漏登记),现已可用——不必再走 `board delete` + `board create` 手工两步。CLI: `easyeda board rebind --schematic <schUuid> --pcb <pcbUuid>`.
- `easyeda pcb new-board` (`board.new_pcb`) — new board + fresh empty PCB page bound to a schematic. **A schematic belongs to only ONE board**, so this refuses if the target schematic is already bound (it would MOVE it out, orphaning the old board's PCB — the "原理图没了" trap). Work inside the existing board instead; pass `--force` only to move it deliberately.
- `board.new` — **bootstrap an empty project**: a new Board holding a new schematic (at least one page) and a new PCB. `--project` must be the exact current project UUID; `--doc` is not needed; `--name` optional (an existing name is refused). A failed step deletes what the call created and reports the rollback; success is a fresh `board.list` + document readback (`verified`). Returns `boardName`, `schematicUuid`, `schematicPageUuid`, `pcbUuid`. CLI: `easyeda board new --project <uuid> [--name <name>]`. Use `pcb new-board` instead when a schematic already exists.
- `board.rename` — rename a board (`--name` → `--new`).
- `board.copy` — duplicate a board (its schematic + PCB).
- `board.delete` — delete a board by name **together with its bound PCB and schematic (all pages)** (**confirm** — no undo). The platform's `deleteBoard` only unbinds, so the documents are deleted explicitly; run `--dry-run` first to list them. The result is decided by a fresh document readback: `deleted[]` is proven gone, `residual[]` is still listed (`partial` → non-zero exit; inspect before retrying). `--keep-documents` only removes the binding. The official project tree keeps listing deleted documents until the Web page reloads (no SDK refresh), so after a verified delete the CLI saves the active document, **reloads the whole Web editor page** and restores that document (same flow as `easyeda web reload`) — this interrupts the editor and other open documents must already be saved. Reported as `treeRefreshed`/`treeRefresh`; a failed refresh never fails the delete; dry-run, `--keep-documents` and partial deletes do not refresh; `--no-tree-refresh` skips it.

### View (canvas — shared with the schematic editor)

Act on the focused canvas; the editor view shortcuts. CLI: `easyeda view …`.

- `view.fit` — zoom to fit all primitives (适应全部, the `K` shortcut) → `easyeda view fit`.
- `editor.panels` — open/close the left/right side panels (UI only, not a mutation): `easyeda editor panels --left closed --right closed && easyeda view fit` to give the canvas the full width and centre the design. The SDK cannot read whether a panel is open, so the result reports the call made and each panel's lock (pin) state; a locked panel is reported and never unlocked.
- `view.zoom` — pan/zoom to a center coordinate and/or scale percent (`--x/--y/--scale`; omitted keeps current).
- `view.region` — zoom to a rectangular region (`--left/--right/--top/--bottom`, mil).

### PCB 文本参数

`silk-add` / `silk-set` 支持 `--font-family`（例如 Arial），`silk-list` 回传实际字体；
省略时 `silk-add`、`silk-netnames`、`silk-label-pads` 使用内置 `default` 字体和
`LEFT_TOP`（1）对齐，坐标为文字左上锚点。官方文本 API 会拒绝空字体名；
对齐值合法范围为 1–9，不能传 0。宿主常把这些参数错误统一包装成
“无法创建文本图元”，这不等同于连接断开或 PCB 未加载。

`silk-delete --id <primitiveId>` 只删一条自由丝印字符串（层 3/4），命令参数、拒绝条件和失败语义见 [pcb-layout.md](pcb-layout.md) 的 `silk-delete` 条目。

### 天线禁铜区域

`easyeda pcb antenna-keepout [--margin 20] [--pad-clearance 40] [--chip-margin 120]`
从当前真实元件 bbox、pad 与块库深度生成区域，单位 mil；`--dry-run` 只读取和计算。
模块只覆盖 pad-free 天线端，要求 `no-wires`、`no-fills`、`no-pours`，并在多层板禁内电层；
离散芯片天线保留允许馈线进入的例外，只禁 fills/pours/inner-electrical。
该例外需要芯片天线器件名和尺寸共同匹配；模块型号或仅 `ANT*` 位号不能凭小 bbox 放开走线。
这些默认值是几何启发式，不能替代器件资料规定的天线净空；定制净空应保存参数化 polygon 后用
`pcb region create --points ... --layer 12 --rule ... --locked`。

禁止区域不传 `--name`，该字段仅适用于 `follow-rule`。复合创建只在非 `partial`、
fresh `verified:true` 且实际 PID、规则、层与 polygon 完整回读时计为成功；失败输出非零，
保留已经创建对象的实际 PID 与差异，先检查再重算，不能重复运行来堆叠区域。
写请求缺回包或缺少可追踪 PID 时，除明确写前拒绝外，输出 `stateUnknown:true`；
SDK/宿主异常不保证原子零写入，先回读现场再决定修法，不自动重试创建。
幂等与 `pcb check` 共用完整覆盖证明：所需规则必须齐全，铜层必须覆盖，真实 polygon 必须完整
包含所需天线净空；任意规则、bbox 相交、仅 `no-pours` 或一小块重叠区域都不足。
ARC、缺失 source、多轮廓等尚不能证明的几何记为不可验证，不能用 bbox 认证通过。
多层板缺少实际层信息时仅接受具有完整外层禁铜及 `no-inner-electrical` 的 MULTI 区域。
`pcb region list` 只接受 SDK 明确返回的数组：真实 `[]` 表示已知为空，`undefined`、`null`
或其他非数组明确报告 `EDA_CALL_FAILED`／区域库存不可用，依赖它的幂等创建停止。
该缺测分支已有离线回归，Web 保存重载与现场缺测传播仍待验证。
执行后仍须 `save → reload → fresh region/list/check → DRC`；离线回归不证明宿主已保存。

### Read / inspect

- `pcb.components.list` — placed footprints. `includeBBox` → per-component rendered extent (for overlap/spacing reasoning); via the CLI (`pcb list --include-bbox`) each bbox'd part also carries `center` `{x,y}` — the bbox geometric center, CLI-computed — use it (not the anchor `x`/`y`) when planning positions; `includePads` → pads + net、原始 `shape` / `rotation` / `specialPad`，以及支持形状的旋转后轴对齐 `width`/`height` 包络。`POLYGON` 和特殊焊盘不伪造尺寸。Connector ≥0.12.1；需要连通证据时必须按原始 shape 判断，不能把 bbox 当铜面积。
- `pcb.layers.list` — layers (id/name/type), `currentLayer`, and `copperLayerCount` (2-layer vs 4+-layer — gates the decoupling rules).
- `pcb.nets.list` — nets (`net` / `length` / `color`).
- `easyeda pcb net-path --from REF.PAD [--through REF.PAD] --to REF.PAD [--layer 1]`
  — 只读按支持的原始焊盘 shape 与 track/arc/via 构图，证明指定焊盘间的连续铜路径并回报层、线宽、
  过孔数；`--through` 是有序必经焊盘，`--layer` 是求路约束且会排除物理过孔。同网名不
  等于连通；未知焊盘几何、缺失圆弧回读或有序证明遇到重叠铜时返回 unknown/error。铺铜、填充和 PLANE 固定列入 JSON `excludedCopper`。完整范围与例子见
  [pcb-routing.md](pcb-routing.md)。
- `easyeda pcb outline-get` — 读取真实板框。名义尺寸用 `centerlineBBox` / `width` / `height`，
  不用包含描边的 rendered `bbox`。圆角 polyline 用 `sourceArcs` / `nativeArcs` 计数；
  `arcs` / `legacyArcs` 只统计旧式独立 Arc 图元。结果还返回 `radius`、`lineWidth`、`locked`。
- `pcb.report` — **read-only design report** driven by per-net copper length: every net's routed length, each **net class**'s aggregate length, **differential-pair** P/N lengths + `skew` (`|lenP−lenN|`, rounded to 0.001 mil; `null` comes with `skewUnavailable` naming the net whose length was not returned, and pairs in an unrecognised shape are listed in `differentialPairsUnrecognized` instead of dropped), and **equal-length-group** per-net lengths + `spread` (`max−min`). No DRC run — the quantitative companion to `pcb.drc.check` for routing-quality gates (diff skew / length matching). Pure read.
- `easyeda pcb check` — **reconstructed DFM (design-for-manufacture) audit** — the PCB sibling of `sch check`, and the quality checks the native `pcb drc` (rule clearance) does NOT flag. Copper rules compute **purely Go-side** from placed copper (`pcb.line.list` + `pcb.via.list` + `pcb.components.list --include-pads`) and never mutate; the silkscreen rule reads `pcb.silk.list` (text layer + mirror + **reverse + rotation + fontSize**), the antenna rule reads `pcb.region.list` (real polygon + complete rule types + layer) and component bboxes/pads; its proof and unknown cases follow [天线禁铜区域](#天线禁铜区域). Rules: **dangling-end** (a track end anchored to no pad/via/track → floating copper), **acute-angle** (两条同网同层线段在精确同网焊盘铜外形成 <90° 夹角 → acid trap；焊盘内的分支/终端连接豁免，未知形状不豁免), **non-orthogonal** (a single track off the 0/45/90/135° grid → free-angle routing, WARN — catches lazy pad-to-pad diagonals), **track-over-pad** (a track body crosses a pad center it doesn't terminate on, on a layer the pad has copper on — an SMD pad its own layer, a through-hole pad (layer 12) every layer: cross-net = **ERROR** short, same-net = WARN), **silkscreen-flipped** (a silkscreen text 放反 — three modes: a designator on the opposite silk layer from its component **ERROR**; a text whose **reverse** flag is set on either silk layer, or whose **mirror** flag is set on TOP silk, reads backwards **ERROR** — bottom-side `mirror` is deliberately NOT judged, its platform semantics are unverified and the in-repo sources disagree (the vendored reference boards ship `mirror=false`, `pcb silk-align` writes `mirror=true`), so either polarity would misreport; a reference designator (`key=="Designator"`) not reading **upright** — 180° upside-down / 90°·270° sideways — **WARN**), **overlapping-via** (two vias stacked), **single-layer-via** (a *signal* via that changes no layer — power/GND stitch vias are skipped, they connect to a pour not a track), **width-mismatch** (a 2-pin part with asymmetric neck-down → INFO), **duplicate-segment** (collinear overlapping redundant copper), the routing-tidiness rules, all **INFO** and never blocking `--strict` — **short-segment** (a < 0.5mm piece with a track continuing from both ends; 45° bends and pad/via escape stubs are exempt), **long-diagonal** (a 45°/135° run longer than 3mm), **t-junction** (a track ending on the body of another same-net track with no pad or via there), **track-between-pads** (a track within 0.35mm of the centre of a 2-pad SMD part it does not connect to), **return-via-far** (a signal via with no ground via within 1mm; ground and power-rail vias are skipped), **antenna-keepout** (an antenna component — ESP WROOM/WROVER module, an `ANT*` part, or a **discrete chip antenna** matched by device name `2450AT`/`ANT-SMD` (#123: auto-designators like AE1 defeated the ANT* test) — whose required antenna clearance lacks a complete polygon/rule/layer coverage proof → WARN, naming missing or unavailable evidence; see the antenna-region contract above), **netless-pour** (a copper pour bound to **no net** — dead copper that occupies board area but connects nothing, issue #34; arises from `pcb pour` without `--net`, or pouring directly on a flipped PLANE layer → WARN, remove with `pcb pour-clean --netless`), **via-crosses-plane** (a via whose net differs from an inner **PLANE/内电层**'s net, issue #30 — official bug [easyeda/pro-api-sdk#32](https://github.com/easyeda/pro-api-sdk/issues/32): a via created **after** the plane exists gets **no anti-pad** cut into the negative plane, DRC reports Plane Zone to Via / Hole to Plane Zone and `pour-rebuild` alone doesn't repair it → WARN with fix guidance: prefer removing the via and routing on outer layers, or `easyeda doc reload` then `pcb pour-rebuild`, then confirm with `pcb drc`. Reads the stackup via `pcb.layers.list` (`type=="PLANE"`) + plane nets from `pcb.pour.list`. **Best-effort**: the API exposes no anti-pad/creation-order data, so a via placed *before* the plane flip — proper anti-pad, clean DRC — is flagged too; treat `pcb drc` as the arbiter of which flagged vias are actually broken. A PLANE layer with **no net-bound pour visible** gets its own **INFO** (not WARN, not `--strict`-gated — issue #110: after `doc reload` a PLANE-layer pour is loaded into the negative-plane store and becomes **invisible to `pcb.pour.list`**, with no extension-API read path, so "plane net unknown" is usually a reload artifact, not a defect; treat `pcb drc` Connection=0 as the arbiter before adding any pour — blindly re-pouring stacks duplicates. If the plane is genuinely empty: pour while the layer is SIGNAL, then flip), dangling-end anchors a track endpoint by **via area** too (a same-net endpoint anywhere inside the via copper counts as anchored — track↔via conducts on its own; the former **via-bond** ERROR rule that flagged bare track↔via junctions was removed after [pro-api-sdk#31](https://github.com/easyeda/pro-api-sdk/issues/31) proved to be our misdiagnosis — the "floating" symptom was stale pour connectivity, fixed by `pcb pour-rebuild`, not by fills), **floating-track-island** (a connected **group** of ≥2 tracks/vias in which no endpoint anchors to any pad — dangling-end's blind spot, members anchor each other → WARN listing all member ids for `pcb track-delete`; islands under a same-net pour are exempt), **power-not-poured** (a power/GND net with ≥2 pads that has **no same-net pour and is bound to no PLANE** → WARN — power should be delivered by copper area, not thin tracks, the #1 DRC source; fix `pcb pour-fit --net N` on 2-layer / `pcb power-planes` on 4-layer; single-pad nets and already-poured nets are exempt. **#117 nuance**: when the board carries an inner **PLANE layer with unknown net** — its pour is platform-invisible after `doc reload`, #110 — a GND-class finding degrades to **INFO** (non-blocking, not `--strict`-gated): that plane almost certainly IS the GND pour, so verify with `pcb drc` Connection=0 instead of re-running `power-planes`), **width-under-spec** (a routed **power** track thinner than its net-class spec width — 公制圆整阶梯 branch 0.25mm / trunk 0.4mm / high-current 0.5mm (≈9.84/15.75/19.69mil, 规范 §1.2), see `pcb net-classes` → WARN, one aggregated finding per net with the thinnest offender; **fine-pitch narrowing and via-stitch stubs are exempt**, and signal nets are not checked since their spec is the live default and fine-pitch narrowing is legitimate), **silk-over-pad** (silk text whose estimated extent covers a same-side pad — fab clips silk on exposed copper → WARN; fix with `pcb silk-align`/`pcb silk-set`; text extent from string length × the REAL `fontSize` (40mil fallback), pads tested against their real width/height, 规范 §11.2), **decap-too-far** (a 2-pad C\* with one pad on a power rail + one on GND sitting >100mil/2.5mm from the nearest same-rail U\* pin → WARN — a decap must hug its IC ≤2mm; rails with no IC pad (bulk/input caps), switching-regulator output storage caps whose power pad sits ≤100mil from a same-rail L\* inductor pad and nearer to it than to any same-rail U\* pin (#405), and signal-signal caps are exempt, 规范 §3.1), **via-in-pad** (a **same-net** via ON a pad center → WARN — solder wicks down the barrel AND this project proved via-on-pad ≠ connected; offset with a dog-bone stub; cross-net via↔pad stays the clearance rule's ERROR, 规范 §2.3), **copper-near-edge** (routed track/via copper within the live copper-to-edge rule of the board-outline bbox — fallback 8mil routed edge → WARN, aggregated per net with the worst offender, 规范 §5.1; needs `pcb.outline.get`, skipped without an outline), **fiducial-missing** (an SMT-scale board — ≥30 top pads — with <3 `FID*`/`MARK*` fiducial parts → **INFO** only, since JLC panel rails add their own marks; local marks matter for fine-pitch, 规范 §9), **zone-violation** (#126: a part claimed by a `pcb zones set` functional-zone module whose bbox center sits **outside its zone's board sub-rectangle** → WARN with the module/zone named, 规范 §3.3 模拟/数字分区 — the S0 spec's partitioning decision finally verified at P2; only runs when the project has zone claims, and an edge-bound part on the wrong side keeps getting flagged until the claim or the edge assignment is fixed). 规范 §refs point into `docs/pcb-design-rules.md` (the fact-standard手册 the check messages cite). **Pre-simulation heuristic layer** (default ON, **high/medium-confidence subset only**; `--pre-sim=false` disables; low-confidence name heuristics are EXCLUDED by default and enabled with `--pre-sim-all` or config `includeNameHeuristics:true`; JSON `preSim` also reports `includeNameHeuristics`, static `scope`, and dynamic `limitations`; zero-hint text output is one compact line (dynamic limitation count only), while non-empty text groups hints by rule + confidence (high first), expands high/single-finding groups and renders repeated medium/low hints as compact one-liners pointing to full JSON `preSim.findings`; all INFO in a SEPARATE report — never enters DFM summary, never changes `passed`, never blocks `--strict`; each hint carries `category`, `source` (declared|geometry|name-heuristic), `confidence` (high|medium|low), quantified `evidence`, and `suggestion`): **critical-net-length** (declared diff-pair skew/length + equal-length-group spread from `pcb.report`, plus declared `clock`/`single_high_speed`/`diff_pair` nets from config `netDeclarations` **or derived from block `signals` via `--spec` modules' block ids** (`type`/`track_width_mil`/`max_via`, unmatched block nets → limitations; explicit config wins) — all default-included; `maxLengthMil`/`maxVias` (0 = no transitions) override budgets with `lengthBudgetSource`/`maxLayerTransitionsSource` evidence; `diff_pair` with `pairWith` explicitly joins a pair without constraint inventory; clock/high-speed name heuristics stay low-confidence and require name heuristics enabled, narrow tokens only), **return-path-risk** (exact interval intersection against materialized GND fill polygons from `pcb.poured.list`: straight track segments and connector-flattened arc polylines, 5 copper-width offsets (center, ±width/4, ±width/2) with coverage requiring centerline AND >=3/5 offsets; uncovered runs merge via a per-net/per-layer connectivity graph with 0.05mil endpoint snapping, T-junction splits and longest-path branch traversal (tree diameter; small cycles bounded); referenceModel selects adjacent (default, immediate neighbours), adjacent-coplanar (neighbours + same-layer GND fill within coplanarMaxGapMil) or nearest-plane (all GND layers through voids + coplanar); optional referenceNets filters allowed GND-like nets (case-insensitive exact names, including VSS aliases) and netReferenceDomains overrides the allowed reference-net list per signal net using exact names or `*` wildcard patterns (exact beats patterns, longest literal pattern wins; unmatched keys/patterns become limitations); evidence reports referenceDomainKey when a domain matched; board net inventory includes pads/tracks/arcs/vias; known GND PLANE layers treated as continuous reference, negative-plane voids NOT sampled (documented in scope/limitations); evidence reports gndFillNets/gndPlaneNets/referenceModel/referenceNetScope (and gndReferenceNets in fallback); a gap only reports when the contiguous uncovered run reaches `minReferenceGapMil` (default 100mil) so normal anti-pad clearances do not fire; evidence carries `coverageModel=exact-interval-intersection`; `coverageStepMil` is accepted only for config compatibility, parsed then fully ignored (no default/positive validation); falls back to stackup-order + layer-presence with a dynamic limitation when fills are unavailable; distance-to-ground-via stays owned by `return-via-far`; blind PLANE is degraded per layer (paths on or adjacent to a blind PLANE layer are skipped with `blindPlaneSkippedPaths`/`blindPlaneSkippedLayers` evidence + a limitation, other known reference layers are still checked); unknown stackup skips as before; large fills (>=2048 edges) use a 64x64 edge-grid + winding index, per-segment local transform and per-offset scratch reuse so exact coverage stays fast on real boards; BenchmarkPresimReferenceModes benchmarks all four repo calibration dumps across adjacent/adjacent-coplanar/nearest-plane), **power-noise-risk** (declared `analog_sensitive` nets — config or block signals — are default-included/declared; non-global analog name-heuristic rails only when enabled: decap distance vs `pcbDecapMaxMil`, missing C*/GND cap, long/thin routing vs `analogRailMaxLengthMil`/branch width or declared `maxLengthMil`/`trackWidthMil`; declared `currentA` is evidence/assumption only, not a width derivation; global rails defer to existing `decap-too-far`/`power-not-poured`), **thermal-risk** (declared `high_current` nets are default-included/declared with optional `trackWidthMil` budget; when `trackWidthMil` is omitted, declared `currentA` derives required width via IPC-2221 using config `currentCopperThicknessOz` (default 1oz, both sides) with optional `currentOuterCopperThicknessOz`/`currentInnerCopperThicknessOz` overrides (0/omitted inherit the base) and `currentMaxTempRiseC` (default 10°C), separately for outer/internal layers (evidence records outer/inner thickness); explicit `trackWidthMil` wins; `currentA`-derived or type-only declarations are medium confidence; name-heuristic explicit input rails only when enabled; no visible pour/plane or explicit declared width required; no current declaration found = heuristic assumption). Optional requests are minimized: `pcb.report` is called only when declared constraints/clock-highspeed declarations/name heuristics need lengths/skew, `pcb.poured.list` only when a GND pour boundary exists; internal `gatherPcbCheckReport` consumers (workflow gate/refine) stay DFM-only. Declarations whose net is absent from pads/tracks/vias are ignored with a `limitations` entry; report+constraints double-unavailable is merged into one limitation. `--pre-sim-config <json>` overrides thresholds, `disabledRules`, `includeNameHeuristics`, `netDeclarations` (`analog_sensitive|high_current|clock|single_high_speed|diff_pair` with optional `currentA`/`trackWidthMil`/`maxLengthMil`/`maxVias`/`pairWith`; `maxVias:0` means no transitions; `pairWith` requires `diff_pair` and another board net; `rf`/other block types are skipped, not accepted), `currentCopperThicknessOz`, `currentOuterCopperThicknessOz`, `currentInnerCopperThicknessOz`, `currentMaxTempRiseC`, `minReferenceGapMil`, `referenceModel` (`adjacent`|`adjacent-coplanar`|`nearest-plane`), `coplanarMaxGapMil` (positive), `referenceNets` (non-empty GND-like net names, including VSS aliases), `netReferenceDomains` (signal net or `*` wildcard pattern -> non-empty GND-like reference net list; exact net wins, most-specific pattern wins, evidence referenceDomainKey) (`coverageStepMil` accepted for compatibility and ignored, including 0/negative; per-side copper thickness 0 inherits the base, negative rejected; unknown fields/values rejected). Offline calibration lives in `internal/app/testdata/presim-calibration/*.presim.json` with a human-adjudication sidecar (`reviewStatus=provisional|pending-human|human-confirmed`, per-finding verdicts/notes/confidence). Validation requires for `human-confirmed`: non-empty reviewer, no `pending` verdict, non-empty note and confidence for every finding; pending/provisional fixtures log `HUMAN REVIEW PENDING`. Seven real fixtures are human-confirmed (reviewer 85124, 144 findings total): the four default adjacent baselines are: EasyDuck (8 true-positive gaps after recalibration, clearThresholdMil=600, negative-fill control on); the EasyEDA Pro 4.1.97 official waveform-conversion example (13 accepted-feature gaps after save+reload, GND pour on layer1 only, clearThresholdMil=1500); the native OpenEMG 4-layer AFE board (37 accepted-feature return-path gaps after recalibration; `DRDY#`/`BIAS_DRV1` eliminated by the 5-offset width rule, clearThresholdMil=1100, negative-fill control on); and the native OpenEMG Strap FPC A 2-layer arc/via board (`openemg-strapa-fpc.presim.json`, 42 copper arcs, 186 vias, `declaredPairs` for CH2/4/5/6/7/8; 17 high return-path + 12 medium declared diff-pair length findings = 29 accepted-feature, clearThresholdMil=1200, negative-fill control on). Mode-specific baselines (default remains adjacent) are EasyDuck `adjacent-coplanar` (2 true-positive gaps, coplanarMaxGapMil=20, clearThresholdMil=600, negative-fill control on), OpenEMG 4-layer AFE `nearest-plane` (27 accepted-feature gaps, coplanarMaxGapMil=20, clearThresholdMil=1100, negative-fill control on; adjacent 37, 10 removed, 24 runs shortened, none added), and OpenEMG 4-layer AFE `nearest-plane` + `netReferenceDomains` (`EL_CH*`/`BIAS_DRV*` -> AGND; 28 accepted-feature gaps, adding `EL_CH15_N` vs nearest-plane, clearThresholdMil=1100, negative-fill control on). Schema supports finding `type`/`classification` and fixture `declaredPairs`; offline/dump net-length fallback now includes flattened arc lengths (`track+arc-sum`); precise `pcb.line.list` keeps the raw sweep angle captured before the host 4.1.97 reset() mutation to a start-angle radian value (live hot-reload re-dump verified all 42 arc angles and 29 findings against the fixture). Live verification on 2026-12-26 used EasyEDA Pro 4.1.97 + built connector 1.27.0 + built daemon under `D:\easyeda-presim-verify`: on the 2-layer example the exact materialized path (`gndFillLayers=[1]`, `coverageSource=materialized-fill-polygons+plane-layers`, `coverageModel=exact-interval-intersection`), save+reload stability, `--pre-sim=false` leaving DFM summary/passed unchanged, and live `--pre-sim-config netDeclarations` producing a declared clock finding for `VO1` (`pcb.report` length 1850.7mil). A 4-layer copy with inner GND pour on layer15 and two vias (VO1/GND), saved+reloaded, verified `stackupOrderTopToBottom=[1,15,16,2]`, `gndFillLayers=[1,15]`, no fallback limitation, and live config with `VO1` clock `maxVias:0` (1 via over budget), `$1N10436` `diff_pair`+`pairWith:$1N13327`, and `$1N14821` `high_current`+`currentA:2` (IPC-2221 30.76/80.03mil) generated the expected declared findings. Native open-source re-validation on 2026-12-26 imported AgentPad S3 Rev2 (native 4-layer, 621 vias, 85 return-path hints: 4 high + 81 medium), OpenEMG 4-layer AFE (234 vias, 20 high return-path hints), OpenEMG Strap FPC A (2-layer, 42 copper arcs, 186 vias: 17 high return-path + 12 declared medium differential-pair length hints; routedLengthMil matches line+arc length, proving live arc coverage), and OpenEMG 6-layer mainboard (blind PLANE layers 15/17: per-layer degradation judged layer-2 paths against known GND layers and produced 32 medium return-path hints with blindPlaneSkippedPaths/blindPlaneSkippedLayers evidence and a limitation stating adjacent blind-PLANE paths were not judged). The 4-layer/arc/Strap boards were save+reloaded with no preSim limitations; `--pre-sim=false` left DFM summary/passed unchanged. Real-board coverage timing with the edge grid was ~54ms (AgentPad, 743k fill edges), ~17ms (OpenEMG 4-layer) and ~12ms (Strap A), vs ~3.0s/1.03s/152ms before. Evidence stays under `D:\easyeda-presim-verify\artifacts\`; fixture verdicts were human-confirmed by reviewer 85124. Not judged: via-density clusters; via stitching/layer spans (`pcb.via.list` carries no layer span; `return-via-far` owns via-to-ground-via distance); power-device copper-area/thermal-via sufficiency; negative-plane voids and same-layer coplanar GND reference in coverage. Existing `return-via-far`, `decap-too-far`, `power-not-poured`, `width-under-spec` also now carry `category`/`source`/`confidence`/`suggestion`/`evidence` in JSON. `--json` for the full list; `--strict` exits non-zero on any WARN/ERROR (gate-able). Complements `pcb layout-lint` (placement/routability) + `pcb drc` (rule clearance). Clearance also judges **through-hole pads against tracks on every copper layer** (native "TH Pad to Track"; `pcb route-short` gates with the same layer rule) and **Hole↔Track** (drill wall to track copper vs the live `holeToTrack` rule; a plated hole's own net is exempt; pads whose drill offset/rotation is unverified, or a board without the measured rule, are listed in `limitations`, not passed). Arcs are out of scope for v1 (line/via/pad only; auto/short-routed copper is line segments). Core + tests in `internal/app/pcb_check.go`.
- `easyeda pcb dfm [--from board.json] [--material FR4|HDI|RF|Aluminum|Copper] [--thickness 1.6] [--outer-copper 1] [--inner-copper 0.5] [--smt none|economy|standard] [--same-net-pad-spacing 0] [--strict] [--json]` — **嘉立创下单前制造工艺 DFM 体检**（公开 Go 包 `pkg/jlcdfm`，只读）：离线模式读取 `pcb dump --include-copper` 快照，在线模式拉取当前 PCB 的板框、层叠、焊盘、走线、过孔与丝印，按嘉立创公开板材/层数/铜厚分档检查层数、板框尺寸、板厚、内外层铜厚、过孔钻孔与焊环、通孔焊盘钻孔与焊环、最小线宽、同层异网最小线距、旋转焊盘到走线间距（区分普通/BGA）、丝印清晰度、可选同网焊盘间距，以及可选的经济型/标准型 SMT 检查（焊接面、层数、板厚、尺寸、最小 EIA 阻容封装、IC 引脚距、BGA 球距）。器件、焊盘几何、铜线与圆弧、过孔或丝印数据缺失时，相关检查标为 `unknown`。默认无已知违规时返回 `incomplete`，已知违规或严格模式缺测时返回 `fail`。槽孔、盲埋孔叠层和封装内部非焊盘铜仍须结合 `pcb drc` 与嘉立创下单页复核。当前状态：`offline-verified`（离线单测与快照 CLI 回归已通过，在线真板回读待现场复验）。
- `easyeda pcb drc` (`pcb.drc.check`) — native rule-clearance DRC, normalized to `{passed, violations}`. **`--json` flattens** the panel's nested tree into one row per violation `{rule, objType, ruleName, net, x, y, layer, objs, message}` plus `counts` (rows per rule) and `netCounts` (distinct nets per rule — Connection Error rows are one per missing ratsnest line, so 63 rows can be 26 nets), with **x/y in real mil** (raw leaves store mil/10 — the flattener owns the ×10) — pipe to `jq`, feed `objs` ids straight into `pcb via-delete`/`track-delete`. **`--timeout <s>`** (default 60) bounds the wait AND is forwarded to the daemon, which answers with a structured error *before* the HTTP client gives up. ⚠️ **Foreground constraint**: a background/occluded EasyEDA window **never finishes** the DRC canvas recompute — on timeout, bring the window to the FOREGROUND and run **once**; do **not** retry in a loop (each retry piles another recompute onto the webview). The daemon enforces this: a second `pcb drc` on a window whose first hasn't settled is rejected immediately (`ACTION_BUSY`).
- `pcb.drc.rules` — read the active PCB's **DRC rule configuration** (clearances, track widths, via sizes, …) **without running a check**. Use to feed real rule values into layout reasoning / gates, or to see what `pcb.drc.check` enforces. Safe spacing is an **object-pair matrix**, not one scalar: the daemon preserves Track↔Track separately from Track↔Pad/Via, so `pcb check` judges each pair by its own live rule (the standard double-layer table is 4mil vs 6mil). Routing still uses the binding Track↔Pad value. The normalized rule set also carries track widths and via sizes in mil (`internal/app/pcb_rules.go`).
- `easyeda pcb net-classes [--json]` — print the daemon's **heuristic role→spec-width guide**: `signal` / `power-branch` / `power-trunk` / `high-current` / `gnd`. It classifies by net name/voltage and helps `route-short` / `pcb check`; it does **not** prove an EasyEDA native class exists.
PCB 几何与保存判定补充：

- `pcb list --include-pads --include-bbox` 的 `availability` 分别报告 requested 数据可用性；
  `captureErrors` / `padFailures` 保留失败代码和对象。`[]` 只在 getter 成功返回数组时表示已知为空。
  原始 `shape`、`specialPad`、rotation 与 native `uniqueId` 均应传入 dump，不按宽高相近猜圆。
  `getState_SpecialPad` 成功返回未设置值是 SDK 可选字段；缺 getter 或调用异常仍是未知。
- `layout-lint`、`layout-score` 与 `check` 输出 `coverage` 和 `incomplete`，区分已知、unsupported、unknown 与
  legacy extent-only；未实现的 POLYGON 等形状不能被静默跳过后认证通过。诊断仍输出观测事实，
  覆盖不完整时 `layout-lint` / `layout-score` 的 `ok:false`，`check` 的 `passed:false`；
  显式 `--min-score` 或 `check --strict` 对必要覆盖不完整返回非零。普通动作不受评分许可门禁控制。
- `refine` 同样输出评分输入的 `coverage` / `incomplete`，摘要和 warning 明示缺测。
  它的 `ok` 表示精修步骤执行与回退结果，`converged` 表示参与评分维度达到目标；
  两者均不能代替完整布局几何检查、保存重载和布局复核包。
- 原生 `pcb drc` 的布尔 `passed:false` 或缺少可信结论均非零退出，`--json` 保留 `nativeResult`。
  `pcb save` / `sch save` 和 daemon 必须确认布尔 `saved:true`；后台 autosave 仅接受前后身份
  一致的 `mutationContextAvailable:true` / `mutationContext`，并在 FIFO 中检查 `expectedContext`。
  handler 结束时的 `context` 只是活动页诊断；漂移、缺测或旧 connector 缺认证时不 arm，
  显式保存也不能据后置 context 取消 timer。warning / `health.autosave` / 审计保留原因。
  前后采样不证明期间没有 ABA 切页；显式保存、真实重载和 fresh 回读仍是持久化证据。

- `easyeda pcb net-class list/create` — read or create the **real persisted EasyEDA net classes** and their net/rule associations. Use singular `net-class` for requirements such as `PWR_Class`; create, save/reload, then list and compare members. Do not substitute the heuristic plural report.
- `easyeda pcb config get/clearance/track/via/bind` — 参数化修改真实设计规则，支持 mil/mm、dry-run、保留未指定字段与写后回读；考试数值、PWR 绑定及能力边界见 [pcb-config.md](pcb-config.md)。创建网络类后仍需显式绑定规则。
- `easyeda pcb drc-rules-set --from <rules.json>` — write a complete edited copy of the current rule configuration, then re-read it. `--from` accepts the full JSON envelope emitted by `easyeda pcb drc-rules`, a top-level `{name,config}` wrapper, a bare host config, or an explicit `{ruleConfiguration,netRules}` spec; the connector writes only the bare `config` required by Web 3.2.203. This is the path for track clearance/default/minimum width, via outer/hole limits, per-class rules and other full-rule changes. `--dry-run` compares without writing. The compatible `--pour-clearance <mil>` shortcut still patches only pour/plane clearance and remains raise-only; follow copper-clearance changes with `pcb pour-rebuild`. A write on an immutable system preset (`JLCPCB Capability(...)`) creates a per-board `自定义配置` copy — expected.
  > **Fresh-PCB trap — the rules snapshot**: a PCB document **created in the current session and never reloaded** computes pour reflow from a **creation-time rules snapshot** — rule writes (readback shows them!), `pour-rebuild`, and tab-switching away/back all have NO effect on the reflow. Only a real close+reopen (`easyeda doc reload` — saves first, no edits lost) refreshes it; after the reload, `pcb pour-rebuild` reflows under the live rules (clearance AND thermal spokes). Already-reloaded documents (e.g. any board that survived an EasyEDA restart) honor rule writes immediately. The esp32-mini playbook encodes the full recipe: `rules-pour-margin` → pours → `reload-pcb` (`doc reload`) → `pour-rebuild-2`; verified on a fresh board: DRC 55 → **1** (remainder = the known add-component netlist false positive).
  > **Raw-API trap** (if scripting rules via `debug exec` instead): `eda.pcb_Drc.overwriteCurrentRuleConfiguration()` takes the **BARE config content** — `getCurrentRuleConfiguration()` returns `{name, config}`, and passing that whole wrapper **silently no-ops** (resolves `undefined`, readback unchanged). Pass `cfg.config` → returns `true`.
  > **Fab-rule baseline: [`fab-rules-jlcpcb.json`](fab-rules-jlcpcb.json)** — the canonical JLCPCB fabrication capabilities (min trace/space, via drill+pad, annular ring, copper-to-edge, silk, by layer count + copper weight), captured from JLCPCB's published capabilities. JLCPCB is the fab behind EasyEDA Pro, so a live board's `pcb.drc.rules` converges with this file's **recommended** column (verified on ceshi: clear 6mil / width 10mil / via 0.3–0.6mm). **Always prefer the live rule; use this JSON as the fallback seed + as clamp floors** (never emit a track/via/gap below the `manufacturingMin`). The **`boardTypeRulesLive`** section holds the AUTHORITATIVE real per-board-type rules exported from JLCEDA (single / double / multi-layer / metal-core), fingerprint-classified + confirmed against named exports — `defaultPcbRules` uses the **doubleLayer** row (clear 6 / width 10 / min 5 / via 0.3–0.6mm / copper-to-edge 10). Controlled impedance is intentionally omitted (not derivable from platform data — see task #27).

### Routing (copper tracks + vias)

**已移至 [`pcb-routing.md`](pcb-routing.md)** —— 本节内容整体搬出，减少每次调用的上下文成本（RFC #178）。需要时读那个文件。

- `easyeda pcb fanout --escapes <escape-plan.json> --board <dump.json> --project-uuid <uuid>` — 写入：把 `status=pass` 且语义哈希与 `--board` 一致的 `escape-plan` 预留写成走线与过孔，沿用 `plan-apply` 回读对账，成功后只锁新建图元（`--lock` 默认开，`--dry-run` 只读）。扇出网络上已有铜则拒绝，先 `pcb rip-up --net`；不保存，之后 `pcb save` → `doc reload` → 新 dump。见 [pcb-routing.md](pcb-routing.md#整板布线顺序p7与扇出诊断offline-verified未现场复验)。
- `easyeda pcb route-diagnose --board <dump.json> --drc <drc.json> [--net N] [--out report.json]` — 只读离线：对 `pcb drc --json` 里 `Connection Error` 的每个网络，复用 `routability` 的泛洪给出 `trapped`（被困焊盘与阻挡对象）、`not-locally-trapped` 或 `unknown`；DRC 与 dump 须来自同一次保存重载后的状态，非 `pass` 退出非零。

### Schematic → PCB sync + component CRUD

**已移至 [`pcb-layout.md`](pcb-layout.md)** —— 本节内容整体搬出，减少每次调用的上下文成本（RFC #178）。需要时读那个文件。

## PCB mutation 后的读取与 `staleRisk`

首次把系统规则转为自定义配置时，宿主可能规整未请求修改的孔间距，见
[问题 #258](https://github.com/zhoushoujianwork/easyeda-agent/issues/258)。
`pcb config` 写入时会在 stderr 提示复核，读取和 `--dry-run` 不提示。
先保留完整配置，再核对实际差分与保存重载结果。单位换算和自定义配置恢复见
[规则回读](pcb-config.md)。`verified:false` 仍按失败处理。

Web 4.1.60 的区域名称仅适用于 `follow-rule`。dev.18 曾给 `no-pours` 传名称并
回显输入，误把它当作已保存；dev.19 起拒绝该组合，创建后回读真实名称、层、规则和
几何。无名称禁布区与具名规则区均已保存重载验证，详见 [区域契约](pcb-routing.md#keep-out--rule-regions-禁止区域)。

区域、铺铜和静态填充的 `--width` 仅支持省略或 `0.2` mil：Web 4.1.60 的多边形
引擎将这些边界固定为 0.2mil，`modify` 也不能兑现其他值。typed 创建在写入前拒绝
其他显式宽度，不静默替换，不留下待清理的对象。这里是边界显示线宽，不能作为铜导线
宽度或禁布包络的补偿量；需要调整铜形状时修改参数化 polygon。历史 1→0.2mil
失败仍保留，写前拒绝修复不代表宿主支持任意边界线宽。

显式 `pcb pour --priority <N>` 使用每层原生顺序：0 最高，数值越小越靠前。已有同层
原生顺序须完整且连续为 0..数量−1，新增位置只接受 0..数量；非法位置写前拒绝。
创建后按公开 setter 显式等待 `done()`，从官方文档源码验证 `POUR.order` 和同层旧对象
顺移，其他层及旧对象的其余字段必须保持。省略参数保留宿主默认行为。
`getState_PourPriority()` 的 SDK 值会误报原生 0，不能凭 `pour-list.priority` 推断最高
顺序；显式创建的 `orderProof` 与保存重载后 `doc source get` 的原生 order 才提供该证据。
排序验证不签异网交叠后的铜归属或连通，仍须读取材料化铜并检查 DRC。

dev.18 对过期 PCB 器件 ID 的修改曾触发宿主 `isAsync` 异常；dev.19 起先读当前板
器件清单并在 ID 缺失时写前拒绝。下方“过期器件 ID”说明当前处理方式。

改完铜再读,读到的是**旧引擎状态**:每个 PCB 文档有自己的枚举缓存,
rip-up / route / delete / via / track / pour 这类 mutation 之后,
`pcb list` / `line.list` / `via.list` / `pour.list` / `nets.list` / `drc.check` / `report`
都可能返回 mutation 之前的画面,直到文档被真正关闭重开。

daemon 不再拒绝这种读取，而是在响应和 CLI stderr 中附加非阻塞 `staleRisk`。即时结果可用于
定位明显差异，但不能单独作为持久化或最终验收证据。例如：

```
⚠ staleRisk: pcb.components.list 发生在 pcb.line.create 之后、文档尚未 reload；宿主枚举可能仍是旧状态。
```

- 最终可信读取：`pcb save → easyeda doc reload ... → readback`。确定性复位示例为
  `rip-up → save → reload → track-list/check/drc`。
- 铜面或 via 变化后按需要先 `pcb pour-rebuild`，再读取连通并运行 DRC；它修复的是铺铜连接，
  不能代替保存重开对持久化的证明。
- `pcb.documents.list` / `pcb.board.info` 只读文档身份和 Board 绑定，可随时用于定位目标。
- `pcb save`、`pcb pour-rebuild`、`--dry-run` 和视图操作不产生需要枚举刷新的几何写入。
- `pcb snapshot` 也可能带 `staleRisk`；截图发白或视口未刷新时先把窗口切到前台。截图只作辅助。
- `--force-stale-read` 作为旧脚本兼容参数保留；正常流程无需使用，它也不会让缓存数据变成权威结果。

## Guardrails

- 删除、导入或批量重排只在当前任务已授权的范围内执行；已有授权不重复询问。
- 每个稳定检查点显式保存并验证 `saved:true`；用户明确要求逐步确认时再按其节奏暂停。
- Do not claim completion after a mutation until readback / DRC verifies it (or state the remaining risk).
- No undo — record before/after into the audit log so a move can be reversed by re-applying the old coordinates.
- Treat `File`/`Blob` outputs (gerber/pick-and-place/3D) as artifacts.

### Windows PowerShell JSON 补丁（#192）

`pcb modify --id <pid> --patch-file patch.json` 从 UTF-8 文件读取 JSON 对象，支持 UTF-8 BOM，
绕过 PowerShell 5.1 传递原生程序参数时剥离 JSON 引号的问题。`--patch-file` 与 `--patch` 互斥。
PowerShell 可用 `'{"rotation":90}' | Set-Content -Encoding UTF8 patch.json` 创建补丁文件；
不要使用默认输出 UTF-16 的 `Out-File`。
原理图的显式 `--x/--y/--rotation/--designator` 仍覆盖文件中的同名键；
PCB 的 `--center` 仍不允许补丁包含 x/y/rotation。

### 过期器件 ID

`pcb modify` 在写入前读取当前板器件清单，ID 不存在时返回 `PRECONDITION_REFUSED`，
清单不可读则停止；不要把上次回包的 ID 当作永久有效。拒绝后重新 `pcb list`，
确认工程、页面与位号，再根据当前 ID 决定是否仍需要修改。

`pcb add-component` 在绑定位号/uniqueId 后重新读取器件清单，返回实际位号与链接键；
`bindingVerified:false` 或 `partial:true` 表示绑定未验证，CLI 非零退出并保留已创建 ID。
`bindingVerified` 只核对明确请求的身份字段，不代表焊盘网络已验收；未请求的字段只报告回读值。
不要因回包失败重复放置，先核对该 ID。
