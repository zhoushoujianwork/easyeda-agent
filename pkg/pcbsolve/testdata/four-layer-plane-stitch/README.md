# four-layer-plane-stitch

- 来源：人工四层叠层案例；IN1 是同网平面（`planeNet=A`，填充区域覆盖整板），不是真实板。
- 开始状态：U1.1 在 TOP，J1.1 在 BOTTOM，必须用一个贯穿孔跨层。
- 参数：mil；demand 允许 TOP/BOTTOM，`maxVias=1`；步长 10、最大绕行 30、状态预算 100,000。
- 独立期望：用 1 个贯穿孔布通；该孔与同网平面接触被记录为 **`planeStitches=1`**，并由
  `pcbsolve.Check` 从板几何独立重算核对；篡改该记录必须失败。
- 失败修法：确认贯穿孔跨全部铜层、同网平面不被当作障碍、异网平面仍按净距阻挡；平面本身不能
  作为布线层。
- 独立见证：`witness.json` 给出 TOP/BOTTOM 两段与一个贯穿孔，`evalcheck` 独立核对过孔跨层与净距；同网平面 stitch、异网反焊盘和回流路径仍明确列为 `unsupported`，不由路线见证代替。
- 验证状态：`offline-verified`（单元案例；无 KiCad DRC 与现场证据）。
