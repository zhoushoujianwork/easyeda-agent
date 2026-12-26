# 设计记忆离线 PoC 夹具（合成数据）

> 本目录全部是**合成的离线 PoC 夹具**，不是真实 EasyEDA 现场运行结果，也不是可发布的
> `live-verified` 设计记忆。`evidence.json` 的 blobs 只包含带 `synthetic` 标记的 JSON，用来验证
> schema、哈希、状态推导、证据依据、单元匹配与复用计划链路。

## 目录

- `home/records/dm_a227e638de118b36/`：两层 3.3V LDO 模块夹具（`ldo-3v3`，500mA 内，无低噪声要求）。
- `home/records/dm_10857f6ca3b98e24/`：四层低噪声 3.3V LDO 模块夹具（`ldo-3v3-lownoise`，300mA 内）。
- `home/evidence/<sha256>`：本地证据库 fixture blobs；供 `validate`/`match`/`reuse-plan` 计算
  `locally-replayable`。
- `queries/`：`requirements`、`facts`、`bindings` 与目标连接草稿等输入。
- `cases.json`：正/负标注设计对（应命中、无关任务不命中、事实缺失未知）。

## 本地运行

```powershell
$env:EASYEDA_MEMORY_DIR = "<repo>/internal/app/testdata/design-memory/home"
go run ./cmd/easyeda memory validate dm_a227e638de118b36 --json
go run ./cmd/easyeda memory search --text ldo --json
go run ./cmd/easyeda memory match --requirements internal/app/testdata/design-memory/queries/req_ldo_3v3.json --json
go run ./cmd/easyeda memory show dm_a227e638de118b36 --unit ldo-3v3 --json
go run ./cmd/easyeda memory reuse-plan --memory dm_a227e638de118b36 --unit ldo-3v3 `
  --requirements internal/app/testdata/design-memory/queries/req_ldo_3v3.json `
  --bindings internal/app/testdata/design-memory/queries/bindings_ldo.json `
  --out reuse.json --json
```

证据库位置由 `EASYEDA_MEMORY_DIR/evidence/<sha256>` 决定；记录目录本身不含原始 blob。
这是第 2 步手工 fixture PoC，尚未实现 `capture init/add`、`seal`、`outcome`、`usage` 等采集与台账平台。
