# four-layer-wall-eight

- 来源：人工合成的 lane 文件案例，不是公开 corpus 板；无 KiCad DRC 与现场证据。
- 开始状态：4 层，TOP/BOTTOM 全高 no-wires 墙，8 对通孔焊盘由 IN1/IN2 布通。 布局固定（`locked=true`），mil 单位，规则 clearance/trackTrack/copperToEdge 7.87、最小线宽 9.84、via 31.5/15.75。
- 参数：board 铜层数 4；demand 数 8；`pitch=20`、`width=9.84`、`seed=0`、`avoidVias=false`、`reserveCorners=false`、`reserveViaTracks=false`、`exactFallback=true`。
- 独立期望：`LaneAssign` flow = 8，`LaneDetailEmit` exact = 8；`requireCheck=true`。
- 修法：检查层感知逃逸端口、lane 切面容量/相位、精确净距预留、SMD 层限制、via 发射与 fallback 约束；失败时先看 `TestLaneFileCases` 报告的 phase/unassigned/failed。
- 验证状态：`offline-verified`（仅单元文件案例）。
