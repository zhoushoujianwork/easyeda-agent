# 公开板 → pcbmodel.Board fixture（EasyDuck，真实铜与真实板框）

## 来源

- 公开工程：立创开源硬件平台 **微型双足机器人 - EasyDuck**
  `https://oshwhub.com/li-chuang-kai-fa-ban/project_xyaqiktm`
- 工程 UUID：`8f83d01acd4b4a188ae550f17d5f3dfc`；PCB 文档：`PCB` / `405b89a0e20a1bfe`
- 许可：项目页标注硬件设计 Apache-2.0；上游代码/模型/结构件另有声明，不能把根许可当全部覆盖。
- 现场只读抓取（2026-12-03，连接器热重载本次改动后）：
  `easyeda pcb dump --include-copper`，54 器件、291 条 track、130 个 via、11 个静态 fill（铜层 5 个）、2 个 pour、2 铜层、16 个铜区域。去掉现场 `capture` 元数据后存为 `source.json`。
- 板框在同一份 dump 中直接给出：`source=polygon`、`format=arc-polyline;ring-among-open:8`、184 个点。连接器把 8 条 outline source 中唯一闭合的 ARC/L 环选为外框，并要求另外 7 条开放残余都在环内或边界上、不穿过环。

## 这份 fixture 哪些是真的

真实：器件、焊盘、焊盘 `shape`、规则矩阵、track、via、静态 fill、pour 边界与材料化铜、层数、板框中心线。

省略/调整（必须读）：

| 项 | 处理 | 影响 |
|---|---|---|
| `fill:false` 的 poured 描边 | 121 条（顶层 93、底层 28）被省略；`boardSnapshotToModel` 只建模 filled copper area | 细描边铜与部分热焊盘连接不在 `pcbmodel.Board` 内，不能当完整铺铜/连通性验收 |
| materialized pour 轮廓 | 仅对 >500 点的闭合轮廓做 RDP，容差 0.05 mil；相对于转换器已采样的点列，实际最大偏差 0.048984 mil，删除 134,138 个冗余采样点，保留全部铜区与孔 | 提交的 `board.json` 从约 13 MB 降到 1.5 MB；RDP 额外误差 ≤0.05 mil，ARC 仍按既有矢高误差采样，不是逐点精确复制 |
| 非铜层 fill | 层 12（multi）5 个、层 3（silk）1 个 CIRCLE，被层过滤排除 | 安装孔/开窗等切边不在 `pcbmodel.Board` 内，板边与孔位验收需另做 |
| `semanticSha256` | 上述省略/简化后按内容重算 | 不是现场 dump 的原始哈希 |

`materialized fills / poured` 本身已真实保留：Go 精确轮廓解析器支持 `R` 矩形 source（未旋转矩形精确，圆角与连接器一致按 ≤2° 采样），`TestPolygonSourceContoursParsesEasyEDARectangle` 覆盖；`ARC/CARC` 按矢高 ≤0.00025 mil 采样；圆形 `CIRCLE` source 仍 fail-closed，不会被悄悄近似。RDP 只作用在这些已采样点列上，额外误差另计。`TestPublicBoardRawDumpConvertsExactly` 用未简化的 live dump（仅剔除 `fill:false` 描边）验证全部 filled 材料化铜的转换；提交的求解夹具再用上面的 RDP 控制体积。

生产适配器 `boardSnapshotToModel` 没有放宽：`TestLegacyPublicDumpStaysRefused` 仍拒绝旧的不完整 dump。

## 验证状态

`offline-verified`，仅覆盖：live dump → `pcbmodel.Board` 的转换确定性、单 demand 求解基线、独立 `pcbsolve.Check`，以及当前 `dev` 的 `pcb layout eval` 兼容性。**不是 `live-verified`**：未做 DRC、保存重载回读、切边/孔位、真实铜完整性或整板可布通性验收。

`pcb layout eval --cases pkg/pcbsolve/testdata --case public-board-easyduck` 实测 `pass`（1/1 case）：1 个候选、生产独立 `Check` 通过、3 个搜索状态、33 ms、约 16.5 MB 分配。本目录没有 `witness.json`，因此 eval 不做独立 witness 判定；这不是 A1 witness 级验证。

## 需求与基线

- 需求从板自身推导：选一对同层（TOP）、同网络、距离 100–800 mil 的不同器件焊盘；不写死位号或坐标。
- 54 件全部固定，无移动组，零过孔；单 demand、单层、线宽取板规则下限。
- 当前基线：`pass`，1 个候选，0 移动组，0 新过孔，独立 `pcbsolve.Check` 通过。这是首次转换的观测基线，不是这块板的黄金答案。

## 复现

```bash
# Go 侧：live dump → fixture，并跑独立检查
go test ./internal/app -run 'TestPublicBoardRawDumpConvertsExactly|TestPublicBoardToSolverFixture|TestLegacyPublicDumpStaysRefused' -count=1 -v
go test ./pkg/pcbsolve -run TestFileCases/public-board-easyduck -count=1 -v
go run ./cmd/easyeda pcb layout eval --cases pkg/pcbsolve/testdata --case public-board-easyduck --out artifacts/easyduck-eval.json

# 连接器侧：唯一闭合环选择（含 EasyDuck 的真实 8 条 source）
cd extension && npm test -- --test-name-pattern 'EasyDuck|selectBoardOutlineSources'

# 重生成 fixture（会覆盖本目录 board/request/expect 三个 JSON）
EASYEDA_PUBLIC_FIXTURE_WRITE=1 go test ./internal/app -run TestPublicBoardToSolverFixture -count=1
```
