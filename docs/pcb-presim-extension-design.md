# 预仿真风险规则扩展设计

状态：M0 公共底座已实现（扩展开关与状态、多角色/目标声明、阈值策略、三态拓扑与面积采样框架、夹具 schema 扩展）；M1–M4 规则检查待实现，启用扩展在规则落地前返回 `unsupported` blocker 而非静默通过。本文定义在现有预仿真层之上继续增加关键网络长度、过孔密度、电源噪声敏感区和热启发式能力的边界、数据前提、拓扑接触模型、配置接口与验收方式。

## 背景与现状

现有预仿真层（`internal/app/pcb_check_presim.go`）默认运行四条独立规则：

- `critical-net-length`：已声明差分对偏斜/长度/换层、等长组 spread、声明或名称启发式的时钟/高速网长度与换层。
- `return-path-risk`：基于实铺 GND 填充多边形的精确覆盖求交（含 `referenceModel`、`netReferenceDomains`）。
- `power-noise-risk`：模拟电源轨去耦距离、缺失去耦、长度/宽度与铺铜。
- `thermal-risk`：大电流网无铺铜/平面或窄线宽（含 IPC-2221 线宽推导）。

配套规则 `return-via-far` 负责信号过孔到最近地孔的距离；它只判断距离，不验证该地孔是否真正接到 GND 铜。当前明确不判断：过孔密度簇、过孔层跨度/缝合（`pcb.via.list` 无层跨度）、功率器件铺铜面积与散热过孔充分性，以及负片内电层空洞。

`pkg/pcbrouting/negotiated/plane/connectivity.go` 的 `CompareConnectivity` 是候选布线阶段的离线诊断模型，依赖网格与双面板假设，不作为预仿真读取测量后板级事实的来源。

## 目标与非目标

目标：

- 在现有四条规则的语义和已签字校准基线上继续扩展，不改变 `passed`、`--strict`、DFM 汇总和写入授权边界。
- 复用现有实铺填充几何、参考模型、网域规则、声明体系和 `pcb.report` 数据。
- 新增判断均落为结构化 `evidence`，区分声明、几何和名称启发式，并明确模型限制。
- 缺数据时输出结构化 blocker/limitation，不猜测、不静默通过。

非目标：

- 不做完整 SI/PI/热数值仿真，不输出结温、阻抗或时序签核结论。
- 不自动修改工程，不通过 GUI 采集或验证。
- 不让 `return-via-far`、`decap-too-far`、coupling/3W、`power-not-poured` 等既有规则退出职责，也不重复报告同一事实。

## 已确认决策

1. **新规则通过扩展开关启用，默认关闭上线。**
   - 未启用任何扩展时，既有四条规则、L2 判定和 7 组 `human-confirmed` 校准夹具结果保持兼容。
   - 启用扩展后，`high` 项按现有 L2 语义阻断；启用扩展缺少必需数据时写入对应 blocker，使 L2 为 `incomplete`。
   - 扩展先在真实板夹具上做离线影子统计和人工复核，新增夹具签为 `human-confirmed` 后，再单独立项决定是否默认启用；默认行为变化时按仓库规则升 `riskGrade.version`。
2. **允许修改连接器补齐过孔层跨度，但先做能力探测。**
   - 仅扩展 `pcb.via.list` 的只读回读字段（起止层/贯通类型），不新增或修改写入接口，不从坐标、孔径或显示层推断。
   - 官方 API 不暴露该信息时保留 `spanKnown=false`，相关子检查不发出结论并写入 blocker；不依赖层跨度的局部过孔密度仍可运行。
   - 连接器改动按仓库流程热重载，并以 `health` 返回的新窗口和连接器版本作为生效证据；预仿真自身只执行类型化只读动作。

## 公共底座：`presimCopperTopology`

四条规则共用一次按需构建的只读板级拓扑，避免各自实现接触判断。

### 接触模型与三态结论

拓扑中的连接只允许三种结论：`connected`（已验证几何接触）、`disconnected`（已验证不相连）、`unknown`（形状或数据不足）。**`unknown` 不得当作 `connected`，也不得当作 `disconnected`。**

| 对象对（同层、同网） | connected 判定 | unknown / 限制 |
|---|---|---|
| 走线/弧线 ↔ 走线/弧线 | 线段中心线相交或端点/中点落在对方铜形内，含宽度扫掠，容差沿用现有 `pcbCoincEps`/`netPathGeomEps` | 宽线重叠按真实铜形判定，不因中心线未相交漏连 |
| 走线/弧线 ↔ 焊盘 | 与已验证焊盘形状（含旋转、圆角、多边形）的精确铜形相交 | 形状 `unsupported`、尺寸缺失或旧焊盘 → `unknown`，不假设焊盘中心圆 |
| 走线/弧线 ↔ 实铺填充 | 按走线宽度的带状铜形与填充多边形精确相交/包含，不以单点近似 | 填充几何不可用 → `unknown`；不得借用覆盖率 5 偏移采样代替连通判定 |
| 过孔 ↔ 焊盘/走线/填充 | 过孔焊盘圆与同网铜形相交（含填充多边形），判定 `via-landing` | 孔径/外径或铜形未知 → `unknown`；仅中心落在铜内不算充分 |
| 焊盘 ↔ 填充（热焊盘） | 计入 `fill=false` 热焊盘连接 stroke（路径+线宽缓冲）作为**连通证据**；**不计入参考平面面积**。焊盘直接与 `fill=true` 多边形已验证相交时直接 connected，不依赖 stroke | 接口不可用/记录不可读且连通只能靠 stroke → `unknown`；`fills:[]` 是已知无 stroke，不代表数据缺失；接口已知无 stroke 且焊盘未接触填充多边形 → disconnected |
| 对象 ↔ PLANE 内电层 | 仅已知连续 GND PLANE 视为连续铜面；过孔到达该层时视为接触平面主体 | 盲 PLANE 按层跳过；**非 GND（电源）PLANE 只输出 `planePresent` 存在性，不建立跨层连通/接触结论**，依赖它判断过孔/焊盘是否接到该平面时为 `unknown`（作用域内可改变结论→blocker）；负片空洞 API 未暴露 |
| 金属化通孔焊盘/安装孔 ↔ 铜层 | 仅在孔型、孔径、金属化及贯通层均有核实证据时，按实际贯通层建立跨层连接 | 只用焊盘层掩码或名称推断导通→`unknown`；不按 via 处理 |

- 热焊盘 stroke（`fill=false`）是带 `lineWidth` 的中心线路径，可能包含展平弧线：必须先按线宽/2 缓冲成带状铜，再与焊盘/走线求交，不能当实心多边形，也不能只看中心线。stroke 只用于连通证据，不进入参考平面覆盖面积。连通判定区分三种情况：焊盘直接接触 `fill=true` 填充→connected；连通只能依赖 stroke 且 stroke 数据不可用/不可读→`unknown`；`fills` 为已知空数组且无直接填充接触→disconnected（不是 `unknown`）。证据记录 `strokeModel: direct-fill | stroked-path | known-empty | unavailable`。
- 跨层连接只能由层跨度已核实的过孔，或有孔型/孔径/金属化/贯通层证据的金属化通孔焊盘建立；`spanKnown=false` 或孔证据不足时同层结论可用，跨层结论为 `unknown`，不能因为过孔默认是通孔就自动连通所有层，也不能凭焊盘层掩码推跨层。
- 所有接触判定沿用已有精确几何工具和坐标取整/容差口径；新增几何能力先在纯 Go 测试中固定单位与边界用例。
- 填充多边形仍需保持现有覆盖率规则不变；热焊盘 stroke 只扩展拓扑连通，不改变 `return-path-risk` 的参考平面覆盖统计。

### GND 过孔“落地”与主体可达

- `via-landing`：过孔在同一层与同网 GND 铜（焊盘、走线、填充或热焊盘 stroke）存在已验证接触。
- `reachesGndBulk`：从该触点或过孔可达的连通分量满足以下任一条件才算到达 GND 主体：
  1. 包含已知连续 GND PLANE 层；或
  2. 包含 `fill=true` 的 GND 实铺多边形，且该连通分量内 GND 实铺多边形面积（按顶层 `gndAreaSamplingGridMil` 确定性网格采样估算，或精确多边形面积；同层重叠去重、跨层按层求和）不小于 `minGndBulkAreaMil2`。面积只统计 `fill=true` GND 多边形（不含 track/via/stroke），面积未知时按 unknown 处理，不猜测；证据记录采样网格、覆盖单元数与 `areaScope: sum-layers`。
  仅含小面积孤立填充片、单独焊盘、仅靠 track/via 相连且未达到面积阈值或未接平面的分量不算主体；仅有连接 stroke 但未到主体也不计入有效回流地孔。
- 只有同时满足落地和主体可达的 GND 过孔才计入“已验证回流地孔”；`unknown` 在证据中列为 `unknownGndViaCount`，不参与通过结论。证据给出命中的主体条件（`bulkBy: plane | fillArea`）、主体层/面积与阈值来源。
- 平面到达与走线路径分开记录：`reachedViaCopper`、`reachedFill`、`reachedPlaneLayer` 分开输出，避免把平面视为 0 距离走线混入路径长度。

### 路径代理与惰性构建

- 对去耦地回流等需要路径证据的判断，只在由焊盘/过孔/走线/弧线组成的节点图上记录 `graphPathMil`（边长之和）与 `viaTransitions`（经过的跨层过孔数）。填充/平面连通分量在图中作为“已到达 GND 主体”的终止条件：计入到达接触前的最后一段走线长度，接触/进入填充或平面本身长度为 0，之后不再累计其内部 2D 迁移距离；因此 `graphPathMil` 只表示**首次到达主体前的节点图代理长度**，同一大片地铜/平面内两点记为已到达主体（前置路径 0 或各自到主体的路径），不是实际回流环路电感或平面内路径长度。证据带 `pathModel: node-graph-pre-bulk-proxy`。
- 拓扑按启用的扩展和声明网络按需构建：GND 连通只加载参考网络和声明敏感网；热只加载声明 `high_current` 网；邻近/密度查询使用网格索引而非全量两两比较。单次 `pcb check` 内缓存填充索引与拓扑分量。
- 输出保持确定性排序、固定取整、有界遍历，并为成员图元、簇和证据列表设置上限。

## 配置、CLI 与报告

### 按扩展分组的配置

扩展开关与自身阈值放在同一对象中校验，未知扩展名、未知字段、非正阈值直接报错，未启用扩展的配置不生效也不静默创建 blocker：

```json
{
  "extensions": {
    "critical-length-v2": {"enabled": true},
    "via-density": {"enabled": true},
    "power-noise-zone": {"enabled": false},
    "thermal-spread": {"enabled": false}
  }
}
```

各扩展的阈值字段名如下，**所有数值与默认值均待真实板夹具校准后才定，不在本文或代码中冒充标准限值**：

| 扩展 | 阈值字段（数值待校准） |
|---|---|
| `critical-length-v2` | `maxStubMil`、`minLengthMil`、`maxDelayPs`、`maxSkewPs`、外层/内层单位延迟与过孔延迟 |
| `via-density` | `windowMil`、`maxViasPerWindow`、`maxViaDensityPerCm2`、`maxSignalViasPerReturnVia` |
| `power-noise-zone` | `noiseCouplingMinMil`、`maxExposedRunMil`、`decapReturnMaxMil` |
| `thermal-spread` | `thermalSpreadRadiusMil`、`areaSamplingGridMil`、`viaCurrentCapacityA` |
| 公共（连通/密度，顶层字段） | `minGndBulkAreaMil2`（GND 主体判定面积阈值）、`gndAreaSamplingGridMil`（GND 实铺面积确定性网格采样步长，与热扩展的 `areaSamplingGridMil` 独立，避免跨扩展隐式依赖） |

**阈值缺省策略**：

- 配置解析阶段即拒绝未知扩展、未知字段和非正值，即使该扩展 `enabled:false` 也不容忍拼写错误。
- 每个阈值必须满足以下之一：① 在扩展配置或 `netDeclarations`/目标声明中显式给出（来源 `config`/`declared`）；② 命中代码单一常量表中的 provisional default（来源 `provisional-default`，数值必须待校准并在证据中写明）；③ 属于“启用时必填”字段且缺失→配置校验直接报错，不进入运行。
- `source=provisional-default` 的结果最高只能为 `medium`，不得产生 `high` 结论；`high` 需要显式声明/配置的阈值或预算。
- 采样/窗口类必须能运行的值（如 `windowMil`、`areaSamplingGridMil`、`thermalSpreadRadiusMil`、`decapReturnMaxMil`）必须有显式配置或单一 provisional default；没有缺省可用值且未配置时，启用校验报错。
- 因此示例中的 `{"enabled": true}` 合法运行的前提是存在 provisional default 或该扩展配置/声明提供了必填值，所有取值与来源都进入 evidence。
- **零值/省略语义统一**：`netDeclarations`、目标与区域声明中的数值字段 `0` 或省略一律表示“未设置”，回退到对应扩展配置或 provisional default（不表示关闭）；配置中的阈值必须 `> 0`，非正值解析报错。关闭某子检查/规则只能用扩展或规则开关，不能用 0 值关闭；没有专门子检查布尔开关时，唯一方式是关闭该扩展。
- `minGndBulkAreaMil2`、`gndAreaSamplingGridMil` 是跨扩展共用的顶层配置字段（与核心配置同级），其余阈值位于对应扩展对象或网络/目标声明内；扩展对象启用校验只读取自身字段、公共顶层字段和显式声明，不隐式读取其他扩展的阈值。
- `disabledRules` 继续只控制核心四规则；扩展的启停由对应 `enabled` 控制，不在两处重复开关。

### 声明字段扩展

`netDeclarations` 保留现有单主类型 `type`（`analog_sensitive`、`high_current`、`clock`、`single_high_speed`、`diff_pair`），**不新增 `noise_source` 类型**。噪声源角色改为与主类型正交的布尔字段 `noiseSource: true`，使 `VBUS/VIN` 可同时是 `high_current` + 噪声源、时钟可同时是 `clock` + 噪声源；当 `noiseSource:true` 时主 `type` 可省略（仅噪声源角色）。其余可选字段：

- 关键网络：`maxStubMil`、`minLengthMil`；电长度相关 `maxDelayPs`/`maxSkewPs` 仅在用户显式声明按层单位延迟和过孔延迟时生效。
- 电源噪声区：`keepoutMil`（敏感网到噪声源的最近允许距离）、`maxExposedRunMil`（允许的平行暴露长度）。
- 热：`minCopperAreaMil2`、`minThermalVias`、`minViasPerTransition`、`viaCurrentCapacityA`。
- 声明网络须存在于板的焊盘/走线/弧线/过孔清单；不存在、块声明冲突等只写 limitation，不伪造 findings；同一网络的多角色字段合并校验，不互相覆盖。
- **字段适用范围校验**：`maxStubMil`/`minLengthMil`/`maxDelayPs`/`maxSkewPs` 仅适用于 `clock`/`single_high_speed`/`diff_pair`；`keepoutMil` 只允许写在 `analog_sensitive` 敏感网；`maxExposedRunMil` 可写在 `analog_sensitive` 或 `noiseSource:true` 的网络（双方同时设置时由后续规则取更严格预算）；`minCopperAreaMil2`/`minThermalVias`/`minViasPerTransition`/`viaCurrentCapacityA` 仅适用于 `high_current`（`minThermalVias` 亦可用于 `thermal_pad` 目标）；`noiseSource` 可与任意主类型叠加。字段出现在不适用的网络/目标上时配置校验直接报错，不静默忽略；目标级字段（`minThermalVias`、`radiusMil`、`minCopperAreaMil2`）只允许出现在对应 `kind` 的 `thermalTargets` 上。
- 网络级 `minThermalVias` 只作为已有对应 `thermal_pad` 目标的回退预算；单独声明 `minThermalVias` 而无 `thermal_pad` 目标时没有具体焊盘区域，该子检查 `not_applicable`，不猜焊盘。
- 块派生声明沿用现有 block 信号词汇（type/track_width_mil/max_via），本设计不扩展 block 词汇；`noiseSource`、`thermalTargets`、`viaDensityExemptRegions` 仅由预仿真配置提供。显式配置声明与块派生合并时：显式给了主 `type` 则覆盖主类型；显式只给 `noiseSource` 且省略 `type` 时保留块派生的主 `type` 并追加噪声源角色。

### 目标与豁免区域声明

按“具体焊盘/区域”而非仅按网络声明的对象放在配置顶层，由启用的对应扩展消费：

| 字段 | 条目 | 语义与校验 |
|---|---|---|
| `thermalTargets[]` | `{kind: "thermal_pad", designator, pad, net, minThermalVias?}` | 指向板上具体大焊盘/热焊盘；`net` 必须与实际焊盘网络一致；`minThermalVias` 缺省回退到该网 `netDeclarations` 的同名字段。声明后用于散热过孔阵列检查，并自动作为 `via-density` 的密度豁免区域（仅豁免密度簇） |
| `thermalTargets[]` | `{kind: "heat_source", designator, pad, net, radiusMil?, minCopperAreaMil2?}` | 定义热展开面积估算的窗口中心和预算；`radiusMil` 缺省用扩展默认值（provisional 或必填）；`minCopperAreaMil2` 缺省回退该网声明 |
| `viaDensityExemptRegions[]` | `{kind: "stitching", net, shape: "rect", rect: [x1,y1,x2,y2]}` | 声明的 GND 缝合区域；要求 `net` 为 GND-like，`x1<x2、y1<y2`；仅命中该网的过孔豁免密度簇 |
| `viaDensityExemptRegions[]` | `{kind: "thermal_array", designator, pad}` | 对已存在/已声明焊盘区域的显式豁免；与 `thermal_pad` 自动产生的豁免去重 |

- 目标解析：`designator + pad` 必须唯一匹配板上已读焊盘且网名一致；未匹配、网不一致、匹配到多个候选或焊盘形状未知时，不应用该目标并写 limitation；若该目标位于已启用扩展的声明规则作用域内且其未知会改变该条结论，则按 unknown 规则写 blocker。
- 豁免区域的过孔匹配按过孔中心是否位于区域内且网络相符；区域只豁免 `via-density-risk` 的钻井密度簇预算，不影响参考穿孔比例中的回流地孔计数，也不改变热规则对 `minThermalVias` 的要求。
- 未声明任何目标时，对应子检查状态为 `not_applicable`，不报错也不产生 blocker。

### 报告与 L2 语义

- `preSim.extensions` 按扩展名排序输出每个请求扩展的状态：
  - `ran`：实际执行（通常含发现或无违规）；
  - `not_applicable`：已启用但板内没有该扩展需要的声明对象/网络，不写 blocker；
  - `incomplete`：缺少可改变结论的输入，附 blocker；
  - `unsupported`：平台/连接器缺少必需能力（如层跨度），附 blocker 并归入 `incomplete` 语义；
  - `disabled`：请求配置中 `enabled:false`。
  未在配置中出现的扩展不输出。状态优先级为 `disabled` > `not_applicable` > `unsupported` > `incomplete` > `ran`：无能改变结论的声明对象时为 `not_applicable`（即使平台缺层跨度也不报 blocker）；声明对象需要但平台/连接器缺能力为 `unsupported`；能力具备但数据缺失/不可读为 `incomplete`；两者同时存在取 `unsupported` 并保留全部对应 blocker。
- **`not_applicable` 按子检查判定**：扩展内所有已启用子检查都因没有所需声明对象而无法运行时，扩展状态为 `not_applicable`；只要有一个子检查可运行，扩展为 `ran`（或按缺数据/能力升级为 `incomplete`/`unsupported`），并在 `evidence`/扩展诊断列出被跳过的子检查及原因。示例：`power-noise-zone` 只有 `noiseSource` 没有 `analog_sensitive` 时噪声耦合/去耦回流均无对象→`not_applicable`，只有 `analog_sensitive` 有声明时去耦回流可运行、耦合子检查跳过；`thermal-spread` 区分 heat_source 面积、thermal_pad 散热过孔、过孔瓶颈（需声明阈值/容量）各自是否适用。
- `unknown` 的阻断粒度：仅当未知对象位于已声明规则的作用域内、且其取值可能改变该条规则结论时，写入该扩展归属 blocker，使 L2 为 `incomplete`；与声明对象无关或只能产生非阻断证据的 `unknown` 只记 limitation。仅影响铜形精度的既有焊盘 `unsupported` 退化保持原语义，不升级为默认阻断。
- `preSim.scope` 按实际启用的规则动态生成，不再保留“不判断过孔密度”等与已启用能力矛盾的静态文案。
- `preSim.findings` 沿用 `type/category/source/confidence/severity/evidence/suggestion/primitives/at`；`summary` 增加 `viaDensityRisk`，既有字段含义不变。`L2.preSim` 可增加按扩展的 finding/blocker 计数明细，不改变既有总计数含义。
- **去重与聚合接口**：预仿真输入接收主检查已产生 finding 的稳定索引（规则类型、排序后的网络对、相关图元/器件），用于判断同一事实是否已由 `coupling`/3W、`return-via-far`、`decap-too-far` 等覆盖；命中时预仿真不再新增 finding，而在 `preSim.suppressed` 记录 `{subcheck, key, coveredBy}` 审计项（不是动态数据 limitation）。
- **稳定 `matchKey` 与聚合键**：每条预仿真 finding 在 `evidence.matchKey` 给出与被聚合问题对应的稳定键，规则/夹具按它匹配，不按 message 文本：
  - `critical-net-length`：单网 `net:<net>`、差分对 skew `pair:<sortedA|sortedB>`、等长组 `group:<name>`。差分对 skew 与成员网长度/换层预算属于独立约束，保持独立 finding/key（`pair:` 与 `net:`），不强制合并，但证据互相引用 pair/网名，夹具分别核对；其他子检查按上述键聚合；
  - `via-density-risk`：按簇 `cluster:<峰值窗口中心x,y round2>|<peakCount>`，`Net` 可为空，成员网络摘要放 `Nets`/evidence；同键冲突时追加按成员图元排序后的确定性后缀；
  - `power-noise-risk`：按敏感网 `sensitive:<net>`（噪声源网名放 evidence）；
  - `thermal-risk`：按声明网 `net:<net>`（目标焊盘标识放 evidence）。
  同一键的多个子检查/目标合并为一条 finding，以 `evidence.subchecks[]`/`issues[]` 聚合，避免同一问题多条入口。
- `preSim.suppressed` 仅作审计，不影响 L2；其键值必须来自稳定字段，不能依赖翻译后的 message 文本。
- 顶层 `preSim.blockers` 汇总所有启用扩展的 blocker（完整 `{code,message}`），`preSim.extensions[].blockers` 保留同一扩展归属的相同条目用于定位；`preSim.limitations` 保持原字符串格式不参与扩展状态判定。
- 新增 blocker code 按扩展归属记录，如 `PRESIM_VIA_SPAN_UNKNOWN`、`PRESIM_PLATED_HOLE_UNVERIFIED`、`PRESIM_THERMAL_FILL_UNAVAILABLE`、`PRESIM_ZONE_STACKUP_UNVERIFIED`、`PRESIM_TOPOLOGY_INPUT_INCOMPLETE`。

## 规则设计

### 1. `critical-net-length` 扩展（`critical-length-v2`）

保留现有差分对偏斜/长度/换层、等长组 spread、声明或名称启发式时钟/高速网检查，新增：

- **分支/残桩**：复用现有 0.05mil 吸附/T 接分割图，但叶端必须锚定到焊盘、过孔、分支点或明确未端接端点；不能把焊盘出口的度数为 1 的走线当残桩。点对点双端网不产生残桩告警；长度超过声明 `maxStubMil` 才报，证据给长度、主路径/分支端点与图元。
- **有效过孔与换层**：只统计拓扑中实际接触该网铜的过孔；证据分开记录 `connectedViaCount`、`effectiveLayerTransitionCount` 和 `viaCount`，既有 `maxVias` 预算仍按过孔数判定，新增阈值可基于换层次数。层跨度未知时换层次数保持 `unknown`，不以“过孔数×层数”推测。
- **电长度（可选且仅声明）**：仅当显式提供按层单位延迟与过孔延迟时输出 `electricalLengthPs` 及来源，定位为声明假设下的相对比较指标，不称为时序仿真；首版不作为默认启用检查，也不为未声明叠层参数自动推断介电常数。
- 测量来源优先级保持 `pcb.report` > `track+arc-sum`；置信度：显式声明且有报告来源为高，回退汇总或默认预算为中，名称启发式为低。

### 2. `via-density-risk`（新规则，扩展 `via-density`）

分两个子检查，互不替代：

- **局部过孔密度（不依赖层跨度）**：以每个过孔中心为窗口中心做确定性滑动窗口统计（避免以板原点对齐导致的漏报/偏置），窗口边长 `windowMil`；超过 `maxViasPerWindow`（或对应每 cm² 密度阈值）的中心点归并成簇报告。证据给簇包围盒、峰值窗口数、簇内过孔数、密度（每 cm²）、成员图元 ID、按网络分布及同坐标堆叠过孔数；同坐标多条记录不静默合并，层跨度已知后再区分堆叠盲埋孔。纯几何扫描为 `geometry/medium`；仅在显式声明密度预算并被几何突破时为 `declared/high`。
- **与热过孔阵列/声明 GND 缝合区的豁免**：命中已声明热焊盘区域内的散热过孔阵列，或已声明的 GND 缝合区的过孔，从“过孔密度簇”预算中排除，证据记录 `exemptedBy`（声明类型/区域）；豁免**只**作用于钻井密度 finding，不减少参考穿孔检查中的回流地孔计数，也不降低热规则对 `minThermalVias` 的要求。未声明区域不得自动豁免。
- **参考平面穿孔/回流地孔比例（依赖拓扑与层跨度）**：在局部窗口内统计跨越参考层的信号过孔数，以及经拓扑验证落地并到达 GND 主体（非孤立岛）的 GND 过孔数；超过 `maxSignalViasPerReturnVia` 或回流地孔不足时报告。层跨度未知、实铺 GND 几何不可用或回流地孔连接状态 `unknown` 时，该子检查不发出结论并写 blocker/limitation。
- 证据区分“钻井密度”和“回流穿孔压力”；不换算为未通网络数、制造良率或认证结论。

### 3. `power-noise-risk` 扩展（`power-noise-zone`）

保留现有模拟电源轨去耦/长度/线宽/铺铜检查，新增敏感区视角，输出仍归 `power-noise-risk`，以 `evidence.subcheck` 区分：

- **噪声耦合暴露**：
  - 层对模型：默认只判断同层；相邻铜层仅在叠层顺序已证明且两层之间**不存在已知连续 GND 参考平面**时判断；有完整 GND 屏蔽或跨层关系无法证明时不按平面 X/Y 距离报耦合。叠层顺序未知时只判断同层并写 limitation。
  - 度量：除最近距离外，仅对**线段—线段**铜对在横向距离低于阈值时统计平行暴露长度（按方向过滤与投影重叠计算）；焊盘、过孔等点状对象与线段、以及交叉/非平行线段对只按最近距离判定，证据中 `exposureLength` 省略或为 null，不估算暴露长度。支持 `keepoutMil` 和 `maxExposedRunMil`（每网声明覆盖扩展默认）；报告最近点、双方网络/层/图元、距离、暴露长度（适用时）与来源。声明预算优先级：网络声明字段 > 扩展配置 > provisional default；声明中的 0/省略表示未设置并回退（不表示关闭），配置阈值必须 > 0，关闭只能通过扩展/规则开关，不能用 0 值关闭。
  - 与既有 coupling/3W 规则分工：通用平行走线间距仍由现有 coupling 规则负责；本子检查只针对声明的敏感网与 `noiseSource:true` 网络，当同一对网已被现有 coupling/3W finding 覆盖时，按上文 `preSim.suppressed` 接口只记去重审计，不重复输出 finding。
- **去耦地回流闭环（两级结论）**：
  1. 连通性：敏感轨去耦电容的 GND 焊盘是否经已验证铜路径（含热焊盘 stroke、过孔和实铺地铜）到达 GND 主体/已知 GND PLANE；
  2. 代理距离：连通时记录 `graphPathMil` 和 `viaTransitions` 并与 `decapReturnMaxMil` 比较，明确这是节点图代理值，不是平面内真实回流长度或环路电感。
  - 不满足连通或代理距离超预算时报告路径长度/断点/未知原因；不重复 `return-via-far` 的单过孔距离与 `decap-too-far` 的电容到引脚欧氏距离。`graphPathMil` 采用“到 GND 主体前的节点图代理长度”，同一填充/平面内不计算 2D 内外迁移距离。
- 同一敏感网归属的多项问题合并为一条 `power-noise-risk` finding，以 `evidence.subchecks[]`/`issues[]` 区分 `noiseCoupling` 与 `decapReturn`。
- 显式声明预算被精确几何突破时为 `high`；纯几何邻近或默认阈值提示为 `medium`，名称启发式仍为 `low`。

### 4. `thermal-risk` 扩展（`thermal-spread`）

在现有大电流窄线/无铺铜和 IPC-2221 线宽推导基础上增加几何瓶颈，仍明确为启发式，不输出结温：

- **过孔电流瓶颈**：仅对显式声明 `minViasPerTransition`，或同时声明 `currentA` 与 `viaCurrentCapacityA` 的 `high_current` 网执行。分组规则：按有向层对 `(topLayer, bottomLayer)`（来自过孔跨度）和过孔两端在同层接触到的同网铜连通分量标识组成瓶颈组键；同一组内只计入两端均拓扑接触、层跨度与组层对一致且连通的过孔，不统计全网过孔总数。同一层对若因网分支存在多个独立铜分量组，分别成组并各自输出组标识与所需过孔数（需求按每组应用）；组内任一关键接触/层跨度为 unknown 时该组结论为 unknown/blocker。容量默认值不用于 `high` 结论，无显式容量时只给 evidence 提示并标 `unknown`。证据记录每组过孔数、所需数、层对、两端分量标识、接触/跨度状态和容量来源。
- **功率器件铺铜展开面积**：实铺填充解析扩展为按网选择，对声明 `high_current` 网估算热源焊盘/器件 `thermalSpreadRadiusMil` 窗口内同网铜面积，与声明 `minCopperAreaMil2` 比较。采用**确定性网格采样**（不使用未验证的多边形布尔裁剪）：在窗口内按 `areaSamplingGridMil` 布置单元格，单元格中心落在任一覆盖形状内即计数，覆盖形状包括同网实铺填充多边形、走线/弧线铜带、焊盘和过孔铜形；同一单元格只计一次，天然避免重叠填充/走线重复计数。证据写 `areaModel: deterministic-grid-sampling`、`gridMil`、`windowRadiusMil`、`cellCount`、`coveredCellCount`、`estimatedAreaMil2`、`areaScope: sum-layers` 与分辨率限制，明确面积是网格估计值而非精确值；同一层内重叠填充/走线/焊盘/过孔的同一单元仅计一次，不同层分别累计。内电层 API 只有网络绑定、无多边形几何，只输出 `planePresent` 存在性证据，不计算面积，也不并入表层填充面积。目标网实铺几何缺失时写 blocker/limitation，不按“无铺铜”误判。
- **散热过孔阵列**：仅对显式声明的热焊盘/大焊盘区域统计焊盘范围内真正接触该网铜的过孔数，对比声明 `minThermalVias`；焊盘形状未知或区域声明不唯一时写 limitation，不凭封装猜测。声明的散热过孔阵列区域同时作为过孔密度规则的豁免区域，两条规则不互相冲突，豁免仅影响密度预算、不豁免热要求。
- 证据包含电流、温升/铜厚假设、窄线长度、过孔瓶颈、展开面积/预算、散热过孔数/预算和模型限制。

## 数据能力与规则职责矩阵

### 数据能力矩阵

| 规则/子检查 | 必需输入 | 缺失时 |
|---|---|---|
| 拓扑接触判定 | 焊盘已校验铜形、走线/弧、填充多边形、热焊盘 stroke（路径+线宽）、过孔几何 | 对应接触为 `unknown`；仅在声明规则作用域内且可能改变结论时写 `PRESIM_TOPOLOGY_INPUT_INCOMPLETE` 或按扩展 blocker，否则 limitation |
| 跨层连接 | 过孔层跨度，或经能力探测可读的焊盘孔型/孔径/金属化/贯通层（数据前提 1/2） | 缺能力→`spanKnown=false`/`platedHoleKnown=false`，跨层 `unknown`；需跨层结论的扩展写 `PRESIM_VIA_SPAN_UNKNOWN`/`PRESIM_PLATED_HOLE_UNVERIFIED` |
| 内电层 PLANE | GND PLANE 可作连续 GND 主体；非 GND PLANE 仅网络绑定/存在性 | 非 GND PLANE 只输出 `planePresent`，不判断过孔/焊盘接触与跨层导通；依赖时 unknown/blocker |
| 关键网络长度：残桩/有效过孔 | 走线/弧线/焊盘/过孔 + 拓扑 | 缺焊盘形状→对应触点 unknown；缺报告可回退 `track+arc-sum` |
| 关键网络电长度 | 显式按层/过孔延迟声明 | 未声明则跳过该子项，不推断叠层介电常数 |
| 过孔局部密度 | 过孔 x/y/孔径/外径、可选声明热/缝合豁免区域 | 过孔清单不可用→该扩展 blocker；未声明区域不豁免 |
| 参考平面穿孔比例 | 通过孔层跨度、实铺 GND、拓扑、叠层顺序 | `PRESIM_VIA_SPAN_UNKNOWN` / materialized GND blocker |
| 噪声耦合 | 声明敏感网、`noiseSource:true` 网、焊盘/走线铜形、叠层顺序与屏蔽平面 | 叠层未知时仅同层判断并 limitation；多角色字段合并校验 |
| 去耦地回流 | GND 焊盘/地铜/过孔/热焊盘 stroke + 拓扑 | 填充不可用→对应扩展 blocker；热焊盘 stroke 缺失→unknown |
| 热过孔瓶颈 | 声明阈值/容量、过孔层跨度与接触、拓扑 | 缺声明容量→仅 evidence；缺层跨度→blocker |
| 热展开面积 | 声明 `high_current` 网实铺填充/走线/焊盘铜形、`thermalSpreadRadiusMil`、`areaSamplingGridMil` | 目标网填充不可用→`PRESIM_THERMAL_FILL_UNAVAILABLE`；网格默认值待校准；仅内电层时只给 `planePresent` 不计面积 |
| 散热过孔阵列 | 声明热区域、已验证焊盘几何、过孔/拓扑 | 焊盘未知→limitation；未声明→不执行；声明区域同时作为过孔密度豁免 |

### 规则职责矩阵

| 事实/问题 | 归属规则 | 预仿真扩展的处理 |
|---|---|---|
| 信号过孔到最近地孔的距离 | `return-via-far` | 不重复报告；只补充该地孔是否落地/到达 GND 主体的拓扑证据 |
| 电容到模拟 IC 引脚的欧氏距离 | `decap-too-far` / 现有 `power-noise-risk` 去耦距离 | 不重复；新扩展只判断去耦 GND 焊盘到 GND 主体的回流连通与代理路径 |
| 普通不同网平行走线 3W/耦合 | 现有 coupling/3W 规则 | 不重复；只对声明敏感网—`noiseSource` 做带层屏蔽/暴露长度的区域检查，同一对网命中既有 finding 时记 `preSim.suppressed` 审计，不新增 finding |
| 大电流窄线/无铺铜 | 现有 `thermal-risk` | 保留原判定；扩展追加过孔瓶颈、展开面积、声明散热过孔阵列 |
| 密集散热/缝合过孔 | 过孔密度规则与热/缝合声明 | 声明热焊盘阵列与声明 GND 缝合区豁免密度簇预算，但继续计入参考回流地孔和热要求，两条规则不互相否定 |
| 地铜覆盖率/参考面缺口 | 现有 `return-path-risk` | 复用覆盖几何与参考模型；拓扑连通不改变覆盖统计口径 |
| 构建热焊盘 stroke 连通 | 新拓扑 | 以路径+线宽缓冲后作为连通证据，不计入参考平面覆盖面积 |

### 校准夹具 schema 扩展

- 夹具可选顶层 `extensions` 对象（与 `--pre-sim-config` 同结构、同校验），省略时只运行核心规则，既有 7 组夹具的期望集合与匹配逻辑保持不变。
- 新 finding 类型进入夹具支持列表；统一按 finding 的 `evidence.matchKey`（见上文）与类型匹配，不依赖 message 文本；`via-density-risk` 允许夹具 finding 的 `net` 为空，并可用峰值窗口中心/峰值计数等规范字段核对簇；其他类型按主网络/对/组匹配。
- 输出上限只截断成员图元等列表示例，不改变 `matchKey`、严重度、置信度、核心计数/峰值指标和 fixture 匹配；夹具不应断言被截断后的完整成员列表。
- 夹具用 `expectedExtensions: [{name, status, blockers?}]` 声明期望的扩展状态与 blocker code，并可记录期望的 `suppressed` 审计项；`human-confirmed` 仍需 reviewer 与非 pending verdict。
- 所有采样上限边界单元统一按“单元中心点是否落在覆盖形状/窗口内”计入（GND 主体面积与热展开面积同一规则）。

## 数据前提与实现约束

1. **过孔层跨度只读探测**：扩展连接器 `pcb.via.list` 返回起止层/贯通类型；官方接口不提供时不伪造，保持 `spanKnown=false`。连接器字段属于可选能力：旧连接器缺字段继续可用，不影响既有快照语义；涉及板快照/`snapshotDigest` 的采集需明确按可用性兼容，并用旧/新连接器对照测试。新增字段后按仓库流程热重载并以 `health` 新窗口/版本留证。
2. **金属化通孔焊盘证据探测**：先探测当前连接器/官方 API 是否提供焊盘的孔型（通孔/盲埋/非金属化）、孔径、金属化与贯通层字段；与过孔跨度同属可选只读能力，不暴露或旧连接器缺失时保持 `platedHoleKnown=false`，相关跨层结论为 `unknown`（作用域内可改变结论→`PRESIM_PLATED_HOLE_UNVERIFIED` blocker），不从焊盘层掩码、封装名或坐标推断。能力字段的可用性兼容和快照处理与过孔跨度一致。
3. **非 GND 实铺填充**：复用 `pcb.poured.list` 现有解析与边网格/绕数索引，按网络筛选并缓存；不重复调用；热面积采用确定性网格采样估算，不依赖多边形布尔裁剪/并集库。非 GND（电源）PLANE 仅作 `planePresent` 存在性，不解析为可接触铜面。
4. **纯 Go 可离线回放**：规则判断基于已采集数据的纯函数，保持确定性排序、固定取整、有界循环/输出上限，便于 `testdata` 最小复现和校准夹具回放。
5. **只读边界**：所有新能力都在 `pcb check` 只读分析中，不新增写入动作或 GUI 操作。
6. **不精确认领**：所有路径长度、展开面积、过孔容量结论均在 evidence 中标明模型/假设与 unknown 状态；不输出未经计算的阻抗、电感或结温。

## 分阶段落地与验收

### 阶段

- **M0 公共底座**：`presimCopperTopology` 三态接触模型（含热焊盘 stroke 带状缓冲/已知无 stroke 区分、GND 主体平面/面积判定、过孔落地、金属化通孔跨层证据、unknown 降级与作用域判断）、多角色声明（`noiseSource` 与 `type` 叠加）与目标/豁免声明（`thermalTargets`、`viaDensityExemptRegions`）、阈值缺省策略与按扩展分组配置、per-extension 状态优先级（含 `not_applicable`/`unsupported`）、`matchKey` 聚合与 `preSim.suppressed` 接口、动态 scope、按需构建/空间索引/输出上限、连接器层跨度探测与快照兼容、校准夹具 schema 扩展；纯 Go 单测与性能基准。
- **M1 关键网络长度扩展**：残桩（焊盘/分支锚定）、有效过孔/换层证据；电长度显式声明作为可选子项后置，不作为默认检查。
- **M2 过孔密度**：局部确定性密度先上线（不依赖层跨度，含声明热/缝合区域豁免），参考平面穿孔比例在跨度可用后启用。
- **M3 电源噪声敏感区**：`noiseSource` 正交角色、层屏蔽/暴露长度检查、去耦地回流两级结论（含 `preSim.suppressed` 去重与同网合并）。
- **M4 热启发式**：非 GND 实铺与走线/焊盘/过孔的确定性网格采样面积、按换层瓶颈统计、声明散热过孔阵列。

### 验收标准

- 未启用扩展时，既有核心规则输出和 7 组已签字校准夹具结果不变。
- 每个新子检查具备正例、反例和缺数据用例；`unknown` 输入不产生通过结论；只有规则作用域内可改变结论的 unknown 写 blocker，域外仅 limitation；声明多角色（如 `high_current`+`noiseSource`）校验与合并测试通过。
- 目标与豁免声明测试覆盖：`thermalTargets`/`viaDensityExemptRegions` 唯一匹配、网不一致/未匹配/多候选/形状未知的 limitation 与作用域内 blocker、未声明时 `not_applicable`、`fills:[]` 已知无 stroke 与接口不可用的区别。
- 阈值缺省策略测试覆盖：未知字段/非正值解析报错、provisional default 来源入证据且不产生 `high`、必填字段缺失启用校验报错；声明 `0`/省略回退默认而非关闭，关闭只能通过扩展/规则开关。
- 声明字段适用范围测试覆盖：字段放到不适用网络/目标类型时直接配置报错，不静默忽略。
- 内电层测试覆盖：非 GND PLANE 仅输出 `planePresent`，依赖其接触/跨层导通的规则返回 unknown/blocker；GND 主体面积仅统计 `fill=true` 多边形并按 `gndAreaSamplingGridMil` 记录采样证据。
- 金属化通孔焊盘能力探测测试覆盖：连接器/API 提供字段时使用已核实证据；字段缺失时 `platedHoleKnown=false` 并降级，不从层掩码/名称推断。
- `not_applicable` 子检查判定测试覆盖：仅部分子检查有声明对象时扩展状态为 `ran` 且证据标出跳过的子检查；全部不适用才为 `not_applicable`。
- 现有真实板夹具上做离线影子统计并人工复核误报；新增夹具核对几何与预期后签为 `human-confirmed`，方可作为校准证据；省略 `extensions` 的旧夹具仍严格匹配原期望，新夹具可匹配扩展 finding/状态/suppressed 审计项。
- 接触模型覆盖热焊盘 stroke 路径+线宽缓冲、走线宽度扫掠、焊盘未知形状、过孔—填充接触和金属化通孔跨层证据；负例验证 `unknown` 不会误报为 connected/disconnected；GND 主体按平面/面积阈值判定用例通过。
- 过孔密度与声明热焊盘/缝合区域的豁免测试确认互不冲突：豁免只影响密度 finding，不影响回流地孔计数与热 `minThermalVias` 检查。
- 热过孔瓶颈测试覆盖按层对+两端连通分量分组、同层对多分支分别成组，以及组内 unknown 导致阻塞。
- 扩展状态优先级、`matchKey` 聚合、`suppressed` 审计及输出上限不影响夹具匹配的测试通过。
- 热展开面积测试覆盖网格采样、同一单元格重叠填充/走线只计一次、证据字段（`gridMil`/`windowRadiusMil`/`cellCount`/`coveredCellCount`）、内电层仅 `planePresent` 不计面积以及分辨率限制说明。
- 连接器层跨度字段无官方来源时，相关子检查保持明确 `unsupported`/blocker，不以默认假设通过；旧连接器兼容测试通过。
- 性能基准覆盖大填充、数千走线/过孔板；新增拓扑构建按需且不显著放大 `pcb check` 延迟。
- 现场只读验证沿用既有保存/重载/回读流程与 JSON 证据；扩展默认启用与否作为单独变更评审，并遵守 `riskGrade.version` 规则。
