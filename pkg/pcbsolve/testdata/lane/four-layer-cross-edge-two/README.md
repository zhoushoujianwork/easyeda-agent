# four-layer-cross-edge-two

- 来源：人工合成的 lane 文件案例，不是公开 corpus 板；无 KiCad DRC 与现场证据。
- 开始状态：4 层板，两个通孔网络分别跨越左右和上下，焊盘贴近板边形成拓扑交叉走廊；mil 单位，规则 clearance/trackTrack/copperToEdge 7.87、最小线宽 9.84。
- 参数：board 铜层数 4；demand 数 2；`pitch=20`、`width=9.84`、`seed=0`、`avoidVias=false`、`reserveCorners=false`、`reserveViaTracks=false`、`exactFallback=true`。
- 独立期望：`LaneAssign` flow = 2，`LaneDetailEmit` exact = 2；`requireCheck=true`。
- 修法：同层十字交叉无法平面布通，检查自动层计划/冲突驱动 re-layer 是否能把其中一网移到另一 signal 层并通过独立 Check。
- 验证状态：`offline-verified`（仅单元文件案例）。
