# v1.27.0 定向验收用例

起点与环境见 [baseline.md](baseline.md)，结果见 [test-report.md](test-report.md)。本版按 schema 3 `cli-fixes` 定向范围验收：只覆盖本版新增或修改的能力，完整设计 E2E 延期到 follow-up。

现场写入只在一次性工程 `ceshi` 的临时原理图页上进行，全部用类型化命令；写入后执行保存 → 重载 → 新回读，结束后删除临时页并与起点对比。

| ID | 用例 | 输入与步骤 | 通过条件 |
| --- | --- | --- | --- |
| M1 | 全量自动回归 | 在候选的干净检出上执行 `make build`、`make skill-check agent-check`、`go test ./... -count=1`，以及连接器和 `mcp` 的 `npm test`（`mcp` 测试设置 `EASYEDA_BIN=bin/easyeda`） | 全部退出 0，0 失败 |
| F1 | CLI / daemon 修复现场行为（#512、#503、#467、#473） | 1. 以 `Origin: https://evil.example.com` 连接 daemon 的 `/eda`。<br>2. 输入错误命令与错误参数（`sch route`、`pcb rout`、`lib datasheet --lcs`、`datasheet`）。<br>3. `lib datasheet` 读取 CH224D、CH224Q 的加密手册。<br>4. 在 ceshi PCB1 上对 USB-C 多边形焊盘执行 `pcb net-path` | 伪造 Origin 被拒（403）；错误命令返回最接近的候选；两份手册能读出页文本；net-path 对多边形焊盘给出确定结论（connected 或明确原因），不再整体放弃 |
| F2 | 连接器改动现场行为（#515、#499） | 1. 新建临时页，在 (300,300) 放 AMS1117-3.3（C6186），引脚 3 接电源旗 `USB_5V`，引脚 4 接网络标签 `VERIFY_515`。<br>2. `sch group-move --group` 与 `--ids`（器件+旗+两根桩线）各下移 5。<br>3. `sch save` → `doc reload` → 新回读器件、旗、标签坐标与连通。<br>4. 对一个真实工程执行 `project delete --dry-run` | group-move 返回 ok:true，`movedFlags` 含 USB_5V，`movedLabels` 含 VERIFY_515，网表逐引脚不变；重载后坐标为移动后的值，U6.3→USB_5V、U6.4→VERIFY_515；4.1.128 上 dry-run 返回 `supported:false`、`hostStatus:unsupported`、`reason:HOST_DELETE_PROJECT_NOOP` 与手动删除提示 |
| E1 | 负对照：上一候选的失败在本候选不再出现 | 对照 issue #514（工具包 `1.26.3-dev.8`，源码 `53106541`，不含 #515）与 #496（工具包 `1.26.1-dev.3`，不含 #499）的原始复现记录，与本候选同类操作的结果比较 | 旧候选：带旗移动返回 ok:false（`Expected one new matching Name attribute; found 0`），删除 dry-run 返回 supported=true 而实删无效；本候选同类操作分别返回 ok:true 与 supported:false |
| N1 | 拒绝与回退：不写入、不越权 | 1. 不合法的旗方向（preflight 几何守卫）。<br>2. `group-move --ids` 漏传旗 id，触发电气自检。<br>3. `project delete --dry-run` 用伪造的 uuid。<br>4. 对 2 的结果执行 `sch checkpoint restore` 并回读 | 1 返回 `mutationApplied=false`；2 退出 1 并说明网表变化；3 返回 `PRECONDITION_REFUSED`、未尝试删除；4 回读与回退前的移动后状态逐项一致 |
| L1 | 清理与回归 | 按 id 删除临时页，保存并重载 P1，回读页列表、P1 器件、PCB1 器件与工程信息 | 页列表只剩 P1；P1 45 件与起点一致；PCB1 44 件与起点一致；工程信息前后一致 |
| R1 | 运行时身份 | 从候选修订构建 DEV 快照，经 `runtime:local-dev-request-install` 安装，回读安装回执、health 和运行时清单 | CLI、daemon、连接器都是 `1.26.3-dev.9`，`aligned:true`，源码修订为候选、`sourceDirty:false` |
| E2E | 完整设计 E2E | 按用户批准的范围不执行，延期 follow-up | 保持 not-run，不用定向用例代替 |
