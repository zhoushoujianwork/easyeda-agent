# 公开板 → pcbmodel.Board fixture 可行性样例

## 来源与用途

- 原始输入：`internal/app/testdata/boards/bbclaw-ai-voice-terminal.json`，立创开源硬件平台上的 **BBClaw 开源 AI 语音终端**，`pcb dump` 原样快照（2026-08-09 抓取，69 件、270 焊盘、2 铜层、精确多边形板框）。
- 用途：验证「公开板 → `pcbmodel.Board` fixture」的机械通路，并把生成的 `board.json` / `request.json` / `expect.json` 接入 `pkg/pcbsolve` 的文件案例；PR #397 合入后也可由 `pcb layout eval` 直接评价。
- 生成器：`internal/app/pcb_public_fixture_test.go`。设置 `EASYEDA_PUBLIC_FIXTURE_WRITE=1` 运行该测试可重生成这三个文件。

## 关键边界：合成数据，不是现场证据

原始 dump 早于 `--include-copper`、没有 `shape` 字段、也没有 `semanticSha256`。为了让 fail-closed 适配器能消费它，生成器**显式合成**了三部分：

| 合成项 | 做法 | 为什么不能当证据 |
|---|---|---|
| 铜清单 | 合成 known-empty 的 lines/arcs/vias/pours/poured/regions/fills | 真板很可能有已布铜；这里只是让适配器走通，不代表板上无铜 |
| 焊盘形状 | 用 width/height 合成 `RECT`，圆角 0 | 真实封装形状未知；`pcbmodel.Board.Validate` 接受它不等于读到了真实 pad 几何 |
| `semanticSha256` | 按合成后快照内容重算 | 不是现场 `pcb dump --include-copper` 的抓取哈希 |

生产适配器 `boardSnapshotToModel` 没有放宽：`TestLegacyPublicDumpStaysRefused` 确认未经合成的原始快照仍被拒绝。

## 验证状态

`offline-verified`，仅覆盖：公开 dump → `pcbmodel.Board` 的转换确定性、求解器基线、独立 `pcbsolve.Check`。**不是 `live-verified`**：未验证真板铜、真实封装形状、DRC、保存重载回读，也不能据此宣称这块板可布通或布局质量合格。

## 需求与基线

- 需求从板自身推导：选一对同层（TOP）、同网络、距离 100–800 mil 的不同器件焊盘；不写死位号或坐标。
- 所有 69 件固定，无移动组，零过孔；单 demand、单层、线宽取板规则下限。
- 当前基线：`pass`，1 个候选，0 移动组，0 新过孔，独立 `pcbsolve.Check` 通过。基线是本次转换的观测值，不是这块板的黄金答案。

## 复现

```bash
go test ./internal/app -run TestPublicBoardToSolverFixture -count=1 -v
go test ./pkg/pcbsolve -run TestFileCases/public-board-bbclaw -count=1 -v
```
