#!/usr/bin/env bash
# 为开发与集成测试生成固定 PostgreSQL 镜像的工具包装；只用宿主机网络，不创建 Docker 网络。
set -euo pipefail
PG_IMAGE='postgres:18.7-alpine3.23@sha256:339a86bf416979bb4d3d2e30a1f9e096e7302564faff4151b804cf53463059d5'
if [[ "${1:-}" == '--image' ]]; then printf '%s\n' "$PG_IMAGE"; exit 0; fi
command -v docker >/dev/null || { echo '找不到 docker，无法准备 PostgreSQL 工具' >&2; exit 1; }
DIGEST="${PG_IMAGE##*sha256:}"
CACHE_ROOT="${XDG_CACHE_HOME:-${HOME:?HOME 未设置}/.cache}/roomusic"
mkdir -p "$CACHE_ROOT/pg-client-${DIGEST:0:12}"
TARGET_DIR="$(cd "$CACHE_ROOT/pg-client-${DIGEST:0:12}" && pwd -P)"
# 先拉取并验证，失败即中止；工具调用时不需要依赖父进程的 Docker 配置环境。
if ! docker image inspect "$PG_IMAGE" >/dev/null 2>&1; then docker pull "$PG_IMAGE" >&2; fi
docker run --rm --network host "$PG_IMAGE" pg_dump --version | grep -q '^pg_dump (PostgreSQL) 18\.'
for tool in pg_dump pg_restore; do
  staged="$(mktemp "$TARGET_DIR/.${tool}.XXXXXX")"
  cat >"$staged" <<SCRIPT
#!/bin/sh
for last; do :; done
# 容器里的标准输入是管道，并行恢复要能重开归档，先落成容器内的文件。
if [ "\$last" = /proc/self/fd/0 ]; then
  exec docker run --rm -i --network host -e PGPASSWORD -e PGAPPNAME -e PGCONNECT_TIMEOUT '$PG_IMAGE' \\
    sh -c 'cat >/tmp/archive && exec "\$0" "\$@" </tmp/archive' '$tool' "\$@" </proc/self/fd/0
fi
exec docker run --rm -i --network host -e PGPASSWORD -e PGAPPNAME -e PGCONNECT_TIMEOUT '$PG_IMAGE' '$tool' "\$@"
SCRIPT
  chmod 0755 "$staged"
  mv -f "$staged" "$TARGET_DIR/$tool"
done
printf '%s\n' "$TARGET_DIR"
