# four-layer-inner

- 来源：人工四层叠层案例（TOP / IN1 signal / IN2 plane GND / BOTTOM），不是真实板。
- 开始状态：两端是贯穿孔焊盘（layer 12），TOP 与 BOTTOM 各有一道异网铜墙；IN2 是平面层，不是布线空间。
- 参数：mil；demand 只允许 IN1（层 15），`maxVias=0`；步长 10、最大绕行 30、状态预算 100,000。
- 独立期望：在 IN1 上直接布通，移动 0 组、新增过孔 0，并由 `pcbsolve.Check` 独立复验。
- 失败修法：确认内层被视为 signal 布线空间、贯穿孔焊盘在所有铜层可接入，且没有静默生成过孔方案；平面层与超过两层的 via 请求必须被明确拒绝。
- 独立见证：`witness.json` 给出 IN1（层 15）零过孔直连，由 `evalcheck` 独立核对层合法性、路径与净距；平面 stitch/回流规则仍标 `unsupported`。
- 验证状态：`offline-verified`（单元案例；无 KiCad DRC 与现场证据）。
