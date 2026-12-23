# lane

`testdata/lane/` 保存 `LaneAssign` + `LaneDetailEmit` 的文件式合成案例，供
`TestLaneFileCases` 读取 `board.json`、`request.json` 和 `lane.json`。这些案例用于补充真实板之外
的固定回归数据，覆盖 2/4 层、4–10 条 demand、通孔/SMD 焊盘、跨层 via、容量缺口和拐角/过孔净距
预留；它们不是 KiCad 现场板，也不提供 KiCad DRC 证据。

## 来源与初始状态

- 来源：人工合成的 lane 测试板（`semanticHash` 以 `lane-` 开头），不是公开 corpus 板。
- 布局：所有元件固定（`locked=true`），无移动组；布局只用于提供焊盘和规则区域。
- 规则（mil）：clearance / trackTrack / copperToEdge = 7.87，最小线宽 = 9.84，
  via 直径/钻孔 = 31.5/15.75，holeClearance/holeToHole = 9.84。
- 焊盘：通孔焊盘使用 `layer=12` 且 `drill=6`；SMD 焊盘使用 `layer=1`。
- 阻挡：`kind=rule`、`rules=["no-wires"]` 的区域按指定铜层阻挡走线与过孔。
- `request.json` 采用标准 `pcbsolve.Request`（mil），每例的 demand 数见下表。
- 运行命令：

```bash
go test ./pkg/pcbsolve -run TestLaneFileCases -count=1 -v
```

## 案例与独立期望

| 案例 | 层 | 焊盘/阻挡 | demand | lane 关键选项 | assign | exact | Check |
|---|---:|---|---:|---|---:|---:|---|
| `two-layer-corridor-eight` | 2 | 8 对通孔焊盘，开放走廊 | 8 | 默认 | 8 | 8 | 通过 |
| `two-layer-bottleneck-two` | 2 | 3 对通孔焊盘；L1 墙体仅留 2 lane 缺口 | 3 | `avoidVias=true` | 2 | 2 | 不检查（部分解） |
| `two-layer-smdc-corridor-four` | 2 | 4 对 SMD(TOP) 焊盘，开放走廊 | 4 | 默认 | 4 | 4 | 通过 |
| `four-layer-wall-eight` | 4 | 8 对通孔焊盘；TOP/BOTTOM 全高墙体 | 8 | 默认 | 8 | 8 | 通过 |
| `four-layer-cross-ten` | 4 | 10 对通孔焊盘（5 横 + 5 竖交叉） | 10 | 默认 | 10 | 10 | 通过 |
| `four-layer-smd-top-four` | 4 | 4 对 SMD(TOP) 焊盘，开放走廊 | 4 | 默认 | 4 | 4 | 通过 |
| `four-layer-wall-capacity-four` | 4 | 6 对通孔焊盘；每层墙体仅留 1 lane 缺口 | 6 | `exactFallback=false` | 4 | 4 | 不检查（容量受限） |
| `four-layer-turn-six` | 4 | 6 对通孔焊盘，L 形转向布局 | 6 | 默认 | 6 | 6 | 通过 |
| `four-layer-reserve-corners-four` | 4 | 4 对通孔焊盘，L 形转向布局 | 4 | `reserveCorners=true`, `reserveViaTracks=true` | 4 | 4 | 通过 |
| `two-layer-via-cross-two` | 2 | 2 对 SMD(TOP) 交叉网络 | 2 | 默认，允许 via | 2 | 2 | 通过 |
| `four-layer-cross-edge-two` | 4 | 2 对通孔焊盘贴近板边，十字交叉拓扑 | 2 | 默认；用于自动层分配/re-layer 回归 | 2 | 2 | 通过 |

## 期望含义与失败修法

- `assignFlow` 是 `LaneAssign` 的配对 cell 路径数，`exactRoutes` 是
  `LaneDetailEmit{ExactFallback: lane.json.exactFallback}` 返回的精确路线数；当
  `requireCheck=true` 时，测试会把全部路线组装成 `Candidate` 交给独立 `pcbsolve.Check`。
- `two-layer-bottleneck-two` 和 `four-layer-wall-capacity-four` 是**有界容量案例**：
  `requireCheck=false` 明确表示只返回部分路线，不能写成整板通过。
- 修法提示：
  - 8/10 网案例失败先检查 lane 相位/切面容量、`EscapePortsForDemand` 的层感知端口和精确布局边界；
  - 4 层墙体案例失败检查内层 signal 是否参与 lane 图、通孔焊盘是否在所有允许层起布；
  - SMD 案例失败检查 `padLayersIn` 是否把 SMD 端口限制在焊盘所在表面层；
  - 拐角案例失败检查 `ReserveCorners` / `ReserveViaTracks` 是否误封锁或未检查精确倒角/via 净距；
  - 交叉案例失败检查 via 发射、via 站点重定位和 `ExactFallback` 是否保持已选路线约束。

## 验证状态

`offline-verified`（单元文件案例；合成输入，无 KiCad DRC 与现场证据）。

## blocker-detour-two 专用 fixture

`blocker-detour-two/` 只有 `board.json` 与 `request.json`（无 `lane.json`，不进入 `TestLaneFileCases`），
由 `TestLaneDetailBlockerAlternativeRouteFixture` 专用：1000×1400 mil 单层 `TOP`、两面墙（x=500..540）
各留一个单轨缺口（y=900..940 与 y=100..140）。两条 lane path 初始都经过上缺口；单 order 初始 detail
失败并报告 `dB` 的 `exact-same-layer-conflict` blocker `dA`，`Rounds=2` 的 blocker 替代路线让 `dB` 先
通过上缺口、`dA` 借下缺口绕行，候选通过独立 `Check`。同时验证多候选 route（上/下缺口两条路径）与
已选精确路线 polyline 的软避让；它是合成回归，不是公开 corpus 板或现场证据。

## blocker-cascade-three 专用 fixture

`blocker-cascade-three/`（无 `lane.json`）由 `TestLaneDetailThreeNetworkCascadeFixture` 使用：
1200×2000 mil 单层墙（x=600..640）有上/中/下三个单轨缺口（y=920/520/120），`dA` 初始 guide
经上缺口阻断 `dB`；`dB` 选中后 `dA` 多候选 route 同时包含中缺口（阻断 `dC`）与下缺口（放行
`dC`）。测试显式断言第一个候选使 `dC` 无路、后续候选使 `dC` 可布，并验证 `Rounds=2` 递归分支
最终发射 3 条路线且通过独立 `Check`。

## blocker-layer-auto 专用 fixture

`blocker-layer-auto/`（无 `lane.json`）由 `TestAutoRouteLanePlanPrioritizesBlockerLayerFixture`
使用：两层板、`TOP` 上有宽 80 mil 的 L 形通道；需求线宽 13 mil（`TrackTrack` 7.87 → 精确间距
20.87 > lane pitch 20），因此初始固定 `dA/dB` 同为 L1 时 lane assignment 2/2 但精确 `dB` 报告
`exact-same-layer-conflict blocked by dA@L1`（距离 7.07 mil）。`dA` 允许 L1/L2、`dB` 仅 L1；
`AutoRouteLanePlan` 优先尝试 blocker，首 trial `relayer dA -> L2` 即 `complete=true, checked=true`，
`relayered=[dA]`。该 fixture 是合成回归，不是公开 corpus 板或现场证据。
