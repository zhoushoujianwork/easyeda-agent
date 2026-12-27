# four-layer-plane-group

- 来源：人工四层叠层案例；IN1 是同网平面（`planeNet=A`，整板填充）。
- 开始状态：两个 GND（net A）焊盘分别位于板两端；两点 demand 直连。
- 参数：mil；两条平面需求都声明 `group="g"`，`maxVias=1`；状态预算 100,000。
- 独立期望：两条平面需求都接到**同一个**平面岛（`planeTerminations=2`，同一
  `planeLayer`/`planeRegion`），`Check` 独立验证；同组混用不同岛时必须失败。
- 失败修法：若组内成员被允许落在不同岛，说明同岛校验被放宽；若把组内部分成员算作已接、部分
  未接，说明组的部分成功语义被误用。
- 验证状态：`offline-verified`（单元案例；无 KiCad DRC 与现场证据）。
