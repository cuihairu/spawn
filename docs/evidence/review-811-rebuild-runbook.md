# 验收证据：dispatch 811 — courier gateway 重建 runbook

## 范围（只圈本单自有改动）

自有 commit：`2f6b32f`、`46bb47a`（作者 cuihairu）。

改动文件（`git diff --stat 14a424e..46bb47a`）：
`deploy/sandbox/README.md`（+35）、`todo.md`（±1）。无他人提交混入。

## 动机

上单（dispatch 794）修好了"容器怎么丢的"，但没有"容器真丢了怎么恢复"的可执行步骤——
文档里那段的 env 值是散落的，读者要自己拼、还要记着重建后必重同步 SKU。
本单把重建降到一条命令。

## 关键事实（均已实测，非推论）

1. **无需外部凭据**：`COURIER_PAYMENTS_CHANNEL_SECRET`/`COURIER_PAYMENTS_DELIVER_SECRET`/
   `COURIER_PAYMENTS_ADMIN_TOKEN` 均可从 payments 活栈 env 推导。实测推导链：
   ```
   COURIER_PAYMENTS_ADMIN_TOKEN=tapp…
   COURIER_PAYMENTS_DELIVER_SECRET=sand…
   COURIER_PAYMENTS_CHANNEL_SECRET=tapp…
   ```
   （`PAYMENTS_SANDBOX_SECRET`→`CHANNEL_SECRET`、`PAYMENTS_DELIVERY_SECRET`→`DELIVER_SECRET`）
2. **重建后 SKU 空表需恢复**：`COURIER_PAYMENTS_STATE` 落容器可写层且无卷，订单史已随容器
   丢失；状态文件只保订单不保 SKU，空表下单会 404 `PAYMENT_SKU_NOT_FOUND`。
3. **恢复路径幂等且已确在代码里**：`services/payments/internal/handler/routes.go:53`
   注册 `POST /admin/games/:gameId/products/sync`（`SyncSkusHandler`），非测试代码。
4. **活跃游戏可推导**：
   `sqlite3 -readonly /app/data/payments.db "SELECT DISTINCT game_id FROM payment_products WHERE enabled=1;"`
   → 3 个 `game-*` id（`game-7ec0e616…`、`game-513bedda…`、`game-653da916…`）。

## 文档落点

`deploy/sandbox/README.md` 新增「重建 courier-gateway（容器确已丢失时）」节：
env 推导命令（`docker inspect` + `grep` + `sed` 链，用推导而非硬编码 ID，rerun 不脆）
+ 重建后对 3 个活跃游戏各跑一次 sync 的恢复步骤。
`todo.md` GP-307 旁注指向本 runbook（`46bb47a`）。

## 结论

文档已落地 origin/main（`2f6b32f`、`46bb47a`）。未执行重建——属运维拍板项，且需先确认
发货账本对已消失 courier 订单 id 的悬挂引用。