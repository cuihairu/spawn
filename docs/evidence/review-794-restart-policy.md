# 验收证据：dispatch 794 — courier gateway 静默丢失修复

## 范围（只圈本单自有改动，排除他人提交）

本单自有 commit：`7299ae5`、`c82f78e`、`acb2a76`（作者 cuihairu）。

**显式排除**：`4be5c3d..acb2a76` 区间内另有 `fd6f9e2 build(deps): bump dompurify`
（作者 `dependabot[bot]`）与 `4ba7cd1 Merge pull request #21 … dependabot/npm_and_yarn`，
以及 `apps/web-client/package.json` / `pnpm-lock.yaml` 的 1125 行变更——均为 dependabot
PR，非本单产出，不计入本单验收。

## 缺陷

`deploy/sandbox/courier-gateway` 容器由 `build-courier-gateway.sh` 的 `docker run` 手起、
不受 compose 管理，原缺 `--restart`，默认策略 `no` → 宿主/dockerd 重启后不自动拉起，
容器静默消失且 compose 侧 11 个服务照常 healthy、零告警。实测：
2026-12-04 18:12 宿主重启（`ps -o lstart -p $(pgrep -o -f dockerd)` + `uptime` 对齐）
至 2026-12-07 共 3 天无人发现，期间 `spawn-payments-1` 内
`getent hosts courier-gateway` 返回不可解析，支付链对 Courier 全 502。

## 改动

- `deploy/sandbox/build-courier-gateway.sh`：`docker run -d` 补 `--restart unless-stopped`
  （与 compose 11 服务策略一致）。
- `deploy/sandbox/README.md`：补重建判据。
- `todo.md`：GP-307 旁注记录。

## 验证

- `bash -n deploy/sandbox/build-courier-gateway.sh` → syntax OK。
- flag 语义用一次性探针容器验证（不重建真容器以免冲订单史）：
  `docker run -d --restart unless-stopped --name restart-probe-2 alpine:3 sleep 600`
  → <code v-pre>docker inspect --format '{{.HostConfig.RestartPolicy.Name}}'</code> = **unless-stopped**，
  `State.Running` = true；随后 `docker rm -f restart-probe-2`。
- 活栈未被改动：`docker ps --filter name=spawn-` 恒为 11，`courier-gateway` 计数 0。
- `gofmt -l` 对改动范围干净（改动为 bash/markdown，无 Go 文件）。

## 结论

修复已落地 origin/main（`7299ae5`、`c82f78e`、`acb2a76`）。重建容器本身仍是运维拍板项，
不在本单范围。