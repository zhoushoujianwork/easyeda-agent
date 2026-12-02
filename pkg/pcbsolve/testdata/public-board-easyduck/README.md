# 公开板 → pcbmodel.Board fixture（EasyDuck，真实铜）

## 来源

- 公开工程：立创开源硬件平台 **微型双足机器人 - EasyDuck**
  `https://oshwhub.com/li-chuang-kai-fa-ban/project_xyaqiktm`
- 工程 UUID：`8f83d01acd4b4a188ae550f17d5f3dfc`；PCB 文档：`PCB` / `405b89a0e20a1bfe`
- 许可：项目页标注硬件设计 Apache-2.0；上游代码/模型/结构件另有声明，不能把根许可当全部覆盖。
- 现场抓取：2026-12-02 只读 `easyeda pcb dump --include-copper`，54 器件、291 条 track、130 个 via、2 个 pour、2 铜层。原始 dump 去掉现场 `capture` 元数据后存为本目录的 `source.json`。

## 这份 fixture 哪些是真的

真实：器件、焊盘、焊盘 `shape`、规则矩阵、track、via、pour 边界、层数、live 抓取时的语义哈希来源。

合成/省略（必须读）：

| 项 | 处理 | 影响 |
|---|---|---|
| 板框 | 宿主 `outlineFormat=ambiguous:8-polylines:empty`、`points:null`；fixture 用 live AABB 生成矩形 polygon | 板边 containment / copper-to-edge 只是近似，不能当精确边界验收 |
| materialized fills / poured | 宿主 source 使用 `R` 矩形命令，当前精确轮廓解析器只支持 `L/ARC`；fixture 显式置空 | 铜障碍偏少，不能当完整铜/铺铜验收 |
| `semanticSha256` | 上述 fixture 修改后按内容重算 | 不是现场 dump 的原始哈希 |

生产适配器 `boardSnapshotToModel` 没有放宽：`TestLegacyPublicDumpStaysRefused` 仍拒绝旧的不完整 dump。

## 验证状态

`offline-verified`，仅覆盖：live dump → `pcbmodel.Board` 的转换确定性、单 demand 求解基线、独立 `pcbsolve.Check`。**不是 `live-verified`**：未做 DRC、保存重载回读、真实铜完整性或整板可布通性验收。

## 需求与基线

- 需求从板自身推导：选一对同层（TOP）、同网络、距离 100–800 mil 的不同器件焊盘；不写死位号或坐标。
- 54 件全部固定，无移动组，零过孔；单 demand、单层、线宽取板规则下限。
- 当前基线：`pass`，1 个候选，0 移动组，0 新过孔，独立 `pcbsolve.Check` 通过。这是首次转换的观测基线，不是这块板的黄金答案。

## 复现

```bash
go test ./internal/app -run TestPublicBoardToSolverFixture -count=1 -v
go test ./pkg/pcbsolve -run TestFileCases/public-board-easyduck -count=1 -v
# 重生成 fixture（会覆盖本目录三个 JSON）
EASYEDA_PUBLIC_FIXTURE_WRITE=1 go test ./internal/app -run TestPublicBoardToSolverFixture -count=1
```
