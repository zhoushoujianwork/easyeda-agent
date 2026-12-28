# 双层板离线协商布线

在 easyeda-agent 内统一维护。原独立 Go 求解器的栅格搜索、拥塞分析、局部拆线重布、平面检查和回归测试位于这里。复用主 CLI 的快照和写入流程。算法包不依赖编辑器。原独立工具的现场写入入口不再提供。

## 运行

```sh
easyeda pcb dump --include-copper --out board.json
easyeda pcb route batch --board board.json --net PA2 --net PA3 --width 6 --out first.json
easyeda pcb route batch --board board.json --net PA2 --net PA3 --movable PA1 --width 6 --budget 50s --seeds 2 --out retry.json
```

示例网络和宽度需换成本板参数。第二次求解允许按需替换 PA1。只给出可整网替换的普通信号。当前 CLI 限制为实测双层、直线走线、无静态填充和规则区域的快照，使用 2.5 mil 网格。求解时排除指定网络已有走线和过孔。其他网络固定，除非被明确列入可动名单。输出计划层号 0、1 对应顶层和底层。宽度省略时用板级最小值，网络类和载流能力需另行核对。

先检查固定铜下两个焊盘在当前网格是否可达。若扩大范围，先试单个可动网络；旧网未恢复的试算会被丢弃，并在 `rejectedLosses` 中列出相关旧网。可达只表示值得寻路，未证明符合所有规则。

标准输出的 JSON 区分新求得路径的请求网络、重排网络、损失、未通和离线违规。同组内不可达的焊盘对跳过寻路。对同线宽、同级别且无扇出和续接的试算，无法恢复的可动网络先保留原铜，再重新判断可达性。预算到期后停止追加重布尝试，首轮搜索、当前迭代、冲突清理与铺铜检查可能使总耗时超过预算。没有完整候选时返回非零，不创建计划文件。输出路径必须是新文件。候选格式兼容 `pcb plan-apply`，执行前仍需版本和目标核对、预检、审批及保存重载后的原生 DRC。

## 算法与边界

- `Solve` 克隆输入，按级别、线宽分组。每组比较不同顺序的搜索结果，允许按邻域扩大可动集合。程序调用方要检查 Failed、Lost、Violations，不能只看错误返回值。
- `route` 提供方向感知的八方向搜索、协商拥塞、局部拆线重布，以及 Diagnose、Blockers、SuggestMoves、Congestion。拥塞代价参考 McMurchie 与 Ebeling 的 PathFinder 方法。
- `board` 将快照投影成算法数据。焊盘采用外接矩形，异形焊盘和孔的几何可能有近似。过孔直径按至少 24 mil 估算，实际写入尺寸须另核。暂不用于差分、阻抗、长度匹配或电源地的验收。
- `check` 和 `plane` 复核已生成铜的距离、连通和回流变化。未布通的网络没有可检查路径，单独统计。实测规则、铺铜形状和实板几何以编辑器为准。

使用 `make pcb-solver-test` 和 `go test ./internal/app -run TestPCBRouteBatch` 运行合成板离线回归。测试覆盖层数、固定铜净距、受困焊盘、已有网络损失和输出保护。
