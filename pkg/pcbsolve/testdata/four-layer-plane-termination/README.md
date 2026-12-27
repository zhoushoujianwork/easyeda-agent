# four-layer-plane-termination

- 来源：人工四层叠层案例；IN1 是同网平面（`planeNet=A`，整板填充），TOP/BOTTOM 各有一道异网墙。
- 开始状态：U1.1 在 TOP，J1.1 在 BOTTOM；两 pad 之间被两层铜墙隔断。
- 参数：mil；demand 声明 `allowPlaneTermination=true`、`maxVias=2`；步长 10、状态预算 100,000。
- 独立期望：每个 pad 用一个贯穿孔落到**同一**平面岛，由平面完成连接；新增过孔 2、
  `planeStitches=2`，并由 `pcbsolve.Check` 独立复验。相对的两层铜墙不能被绕过。
- 失败修法：若这里退化为普通跨面布线或返回 1 个过孔，说明平面终止没有生效；若两个过孔落在
  不同岛却通过，说明同岛校验被放宽。
- 验证状态：`offline-verified`（单元案例；无 KiCad DRC 与现场证据）。
