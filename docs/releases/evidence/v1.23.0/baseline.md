# v1.23.0 定向验收基准

## 本版用户范围决定

2026-12-01，用户在 EdaDesk 一键布局与“应用到工程”的一系列修复合入后问“可以发新版本了吗”。被告知 EdaDesk 新代码依赖未发布的
CLI（`--rigid`、`pcb layout ripup --previous`），须先发 easyeda-agent、再发 EdaDesk，且 dev 含另一会话的两项原理图多子件改动
（#393、#395）尚未现场验证后，用户回复“Yes, release both”。2026-12-02，执行者现场回归原理图 NC 时多子件测试页被并发会话删除，
随后向用户提出定向范围（M1、S1、F1、F2、F3、E1、N1、L1、R1，完整设计 E2E 与多子件现场验证延期），用户回复 **“Yes, that scope”**。
本版因此采用 schema 3 `cli-fixes` 定向范围：

- 全量自动回归（M1）；
- 一键布局密板改进、最小改进门槛与 `--rigid` 整组重跑/拖动的现场运行（S1）；
- “应用到工程”清线中线段 ID 变化后用 `pcb layout ripup --previous` 续算的现场写入与回读（F1）；
- 连接器板框解析（`R`、`CARC`、分段拼接）与外壳退回外接矩形时的警告（F2）；
- 原理图 `sch no-connect` 在单子件器件上的现场回归（F3）；
- v1.22.0 正式 CLI 的负对照（E1）、写前拒绝（N1）、写入检查点与恢复（L1）、候选与运行时等价（R1）。

完整设计 E2E 与多子件（`sch place --sub-part`、按子件写 NC/断开）的现场验证延期至 follow-up。该决定只绑定 v1.23.0；`pass` 只表示下列用例通过。

## 起点

- 源码候选：easyeda-agent `dev` 的 `2ecff69abd975ae7302f756df386e4ad2febc8e3`（PR #396 合入后）。
- 现场宿主：EdaDesk DEV（`127.0.0.1:60833`，profile `edadesk-dev`），EasyEDA Pro 4.1.117。
- 一次性测试工程 `ceshi`（`68c21a0bda4a41c2acf02f77dfeda78d`）：原理图页 `P1`（`6abf3fbf13dc52f0`，17 个器件、10 个网络标识与图框）。
- 用户指定的测试板：`立创·实战派ESP32-C3开发板`（C3，PCB `59b866fe228340b4960a2d0a2b9adcf0`）用于真实写入；
  `瑞芯微 RK3568 四层嘉立创免费工艺_copy`、`5341704A-人体存在感应板` 等只读。
- 负对照：EdaDesk 正式版内置 v1.22.0 CLI（SHA256 `9a6b96e4cc6e284a49d8185103430dad15e4216cdf36dffc1ce163df08a4b06c`，与 v1.22.0 Release 记录一致）。
