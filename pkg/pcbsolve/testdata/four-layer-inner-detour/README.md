# four-layer-inner-detour

- 来源：人工四层叠层案例（TOP / IN1 signal / IN2 plane GND / BOTTOM），不是真实板。
- 开始状态：两端是 TOP 贴片焊盘；TOP 与 BOTTOM 各有一道异网铜墙，IN1 空闲；IN2 是平面层。
- 参数：mil；demand 允许 TOP/IN1/BOTTOM，`maxVias=2`；步长 10、最大绕行 30、状态预算 100,000。
- 独立期望：用两个贯穿孔形成 TOP/IN1/TOP 路径（中间段在内层 signal 上），新增过孔 2，并由
  `pcbsolve.Check` 独立复验。
- 失败修法：确认内层 signal 可作为同面回绕的中间层，过孔净距仍检查全部铜层（包括平面），
  且平面本身不能作为布线层。
- 独立见证：`witness.json` 给出 TOP/IN1/TOP 三段与两个贯穿孔；`evalcheck` 按物理层叠顺序检查过孔穿过的全部铜层，而不只检查 `fromLayer`/`toLayer`。
- 验证状态：`offline-verified`（单元案例；无 KiCad DRC 与现场证据）。
