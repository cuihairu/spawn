#!/usr/bin/env bash
# check-stack.sh 联合沙箱栈健康巡检——专抓「手起容器静默消失」这类 compose 服务
# healthy、却无人告警的盲区（2026-12-07 事件：courier-gateway 容器因缺 --restart
# 在宿主重启时丢失，支付链对 Courier 全 502 白丢 3 天）。
#
# 与 seed-example-game.sh 不同：本脚本只读巡检、不写库、不重建容器，可随时跑。
#
# 检查项：
#   1. compose 各服务容器在跑（服务全集由 `docker compose config --services`
#      驱动，不硬编码——增删服务自动跟随）；
#   2. 每个容器 restart 策略非 "no"（宿主/daemon 重启后能自动回来；手起容器
#      最易漏，见 build-courier-gateway.sh）；
#   3. 手起容器 courier-gateway 存在且在跑（不受 compose 管理，单独查）；
#   4. payments 容器内能解析 courier-gateway（网络别名可达，即支付链可触达）。
#
# 退出码：0=全绿，1=有失败项（可接 CI/巡检告警）。
set -uo pipefail

cd "$(dirname "$0")/../.."
COMPOSE_FILE="${COMPOSE_FILE:-docker-compose.yaml}"
COMPOSE_PROJECT="${COMPOSE_PROJECT:-spawn}"
HANDRUN_CONTAINER="${HANDRUN_CONTAINER:-courier-gateway}"   # 手起、非 compose
PAYMENTS_CONTAINER="spawn-payments-1"

fail=0
ok()   { printf '  \033[32mOK  \033[0m %s\n' "$1"; }
bad()  { printf '  \033[31mFAIL\033[0m %s\n' "$1"; fail=1; }
info() { printf '  --  %s\n' "$1"; }

echo "==> compose 服务容器在跑 + restart 策略"
# 服务全集由 compose 驱动，避免硬编码清单随增删服务漂移。
services=$(docker compose -f "$COMPOSE_FILE" config --services 2>/dev/null | sort)
if [ -z "$services" ]; then
  bad "无法读取 compose 服务全集（$COMPOSE_FILE 缺失或 docker 不可用）"
fi
for svc in $services; do
  c="${COMPOSE_PROJECT}-${svc}-1"
  state=$(docker inspect "$c" --format '{{.State.Status}}' 2>/dev/null || echo missing)
  if [ "$state" != "running" ]; then
    bad "$c 状态=$state（期望 running）"
    continue
  fi
  rp=$(docker inspect "$c" --format '{{.HostConfig.RestartPolicy.Name}}' 2>/dev/null || echo unknown)
  if [ "$rp" = "no" ] || [ "$rp" = "unknown" ]; then
    bad "$c restart 策略=$rp（宿主重启后不会自动拉起，应 unless-stopped/always）"
  else
    ok "$c (restart=$rp)"
  fi
done

echo "==> 手起容器 $HANDRUN_CONTAINER（非 compose 管理）"
cg_state=$(docker inspect "$HANDRUN_CONTAINER" --format '{{.State.Status}}' 2>/dev/null || echo missing)
if [ "$cg_state" != "running" ]; then
  bad "$HANDRUN_CONTAINER 状态=$cg_state（期望 running；重建会丢订单史，仅确认缺失）"
else
  cg_rp=$(docker inspect "$HANDRUN_CONTAINER" --format '{{.HostConfig.RestartPolicy.Name}}' 2>/dev/null || echo unknown)
  if [ "$cg_rp" = "no" ]; then
    ok "$HANDRUN_CONTAINER (restart=no — 会静默丢失，建议 build-courier-gateway.sh 的 --restart unless-stopped)"
  else
    ok "$HANDRUN_CONTAINER (restart=$cg_rp)"
  fi
fi

echo "==> payments 内解析 courier-gateway（网络别名可达）"
if [ "$(docker inspect "$PAYMENTS_CONTAINER" --format '{{.State.Status}}' 2>/dev/null)" = "running" ]; then
  if docker exec "$PAYMENTS_CONTAINER" sh -c 'getent hosts courier-gateway >/dev/null 2>&1' 2>/dev/null; then
    ok "$PAYMENTS_CONTAINER 可解析 courier-gateway"
  else
    bad "$PAYMENTS_CONTAINER 无法解析 courier-gateway — 支付链对 Courier 将全 502"
  fi
else
  info "$PAYMENTS_CONTAINER 不在跑，跳过网络可达检查"
fi

echo
if [ "$fail" -eq 0 ]; then
  echo "==> 全绿"
else
  echo "==> 有失败项（exit 1）"
fi
exit "$fail"
