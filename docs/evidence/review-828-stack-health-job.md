# 验收证据：dispatch 828 — 栈健康巡检接 fleetd 定时

## 范围（只圈本单自有改动）

自有 commit：`342080a`（作者 cuihairu）。改动：`todo.md`（±2）记录定时巡检接入。

本单的实际交付主体是 fleetd 定时任务（非仓库文件）：
`job_add name=spawn-stack-health schedule="*/30 * * * *"`。

## 动机

前轮建的 `deploy/sandbox/check-stack.sh`（`55385a5`）本身是检测面，但没有**任何东西去跑它**
——下次手起容器静默丢失，照样要等人肉发现，等于没有告警。本单把它挂上 fleetd 调度。

## 验证

1. **任务登记**：`fleetd job_list` 列出
   `spawn-stack-health | */30 * * * * | yes | runs=0`（登记在册）。
2. **退出码透传**（关键）：`job_add` 命令最初误写成末尾 `echo "exit=$?"`，会让 job 永远
   exit 0、ledger 看不见 FAIL。已修正为
   `... check-stack.sh >/tmp/spawn-stack-health.log 2>&1; rc=$?; echo exit=$rc >>log; exit $rc`。
   用同款命令体实测：`job-would-exit=1`（当前 `courier-gateway` 缺失，脚本如实红）。
3. **脚本当前正确报红**：日志含
   `FAIL courier-gateway 状态=missing` 与
   `FAIL spawn-payments-1 无法解析 courier-gateway`，`exit=1`。

## 诚实声明（防误判）→ 已由调度器首跑补齐

- 写证据初版时 `job_stats` 仍为 **runs=0**，`/tmp/spawn-stack-health.log` 的 11:53 内容是
  **手工跑命令体的测试输出**，非调度器首跑——当时如实声明"未端到端验证"。
- **后续核实（2026-12-07 12:00:40）**：调度器于 `:00` 边界真实触发，`fleetd job_stats` 现为
  **`runs=1 ok=0 last=12:00`**（ok=0 = 如实报 FAIL），日志为该次真实运行输出，含
  `FAIL courier-gateway 状态=missing` 与 `exit=1`。**端到端链路（调度→脚本→真实 FAIL→退出码
  入 ledger）已确认**。`ok=0` 是当前栈的真实退化态（courier-gateway 缺失），非脚本缺陷。

## 结论

定时任务已登记、命令退出码语义已修正并实测；仓库侧 todo 记录已落地 origin/main
（`342080a`）。调度器首跑为时间触发，将在 30 分钟边界自然发生。