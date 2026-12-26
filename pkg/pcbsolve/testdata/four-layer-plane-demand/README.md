# four-layer-plane-demand

- 来源：人工四层叠层案例；IN1 是同网平面（`planeNet=A`，整板填充）。
- 开始状态：两点 demand 在 TOP 直连；另有一个平面 demand 要求 `U1.1` 接到同网平面。
- 参数：mil；两点 demand `maxVias=0`；平面 demand `maxVias=1`；状态预算 100,000。
- 独立期望：两点网络照常布通；平面 demand 由 `planeTerminations=1` 见证（`U1.1` 经一个过孔
  落到平面岛），`Check` 独立验证 pad→过孔路径、过孔落岛与净距。平面统计单独记录，不并入两点
  通过率。
- 失败修法：若平面 demand 被静默跳过、或平面终止不计入独立统计，说明契约被放宽；同网平面不应
  被当作障碍，异网平面必须仍按净距阻挡。
- 验证状态：`offline-verified`（单元案例；无 KiCad DRC 与现场证据）。
