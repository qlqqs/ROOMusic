#!/usr/bin/env bash
# 测试只使用独占项目、随机数据库和默认 bridge；不读取本机 .env。
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# 与真实播放入口使用相同的独占项目命名规则。
COMPOSE_PROJECT="${ROOMUSIC_TEST_COMPOSE_PROJECT:-roomusic-compose-test-${RANDOM}-${RANDOM}}"
[[ "$COMPOSE_PROJECT" =~ ^roomusic-compose-test(-[a-z0-9]+)*$ ]] || {
  echo '测试项目必须是 roomusic-compose-test 或其小写字母数字后缀项目' >&2; exit 1;
}
COMPOSE=(docker compose --env-file /dev/null -f "$ROOT_DIR/compose.test.yaml" -p "$COMPOSE_PROJECT")
exec 9>"${TMPDIR:-/tmp}/roomusic-playback-e2e.lock"
flock -n 9 || { echo '已有数据库集成测试或真实播放测试运行中' >&2; exit 1; }
existing_containers="$(docker ps -aq --filter "label=com.docker.compose.project=$COMPOSE_PROJECT")"
existing_volumes="$(docker volume ls -q --filter "label=com.docker.compose.project=$COMPOSE_PROJECT")"
existing_networks="$(docker network ls -q --filter "label=com.docker.compose.project=$COMPOSE_PROJECT")"
[[ -z "$existing_containers$existing_volumes$existing_networks" ]] || {
  echo "$COMPOSE_PROJECT 已有容器、卷或旧项目网络，拒绝接管历史测试资源" >&2; exit 1;
}
export ROOMUSIC_TEST_PG_PORT="${ROOMUSIC_TEST_PG_PORT:-$(python3 - <<'PY'
import socket
with socket.socket() as sock:
    sock.bind(('127.0.0.1', 0))
    print(sock.getsockname()[1])
PY
)}"
export ROOMUSIC_TEST_PG_DATABASE="integration_${RANDOM}_${RANDOM}"
export ROOMUSIC_TEST_PG_USER=roomusic_test
export ROOMUSIC_TEST_PG_PASSWORD=roomusic_test
export ROOMUSIC_TEST_DATABASE_URL="postgres://${ROOMUSIC_TEST_PG_USER}:${ROOMUSIC_TEST_PG_PASSWORD}@127.0.0.1:${ROOMUSIC_TEST_PG_PORT}/${ROOMUSIC_TEST_PG_DATABASE}?sslmode=disable"

# 工具准备失败时立即退出，不允许相关用例静默 SKIP。
if [[ -z "${ROOMUSIC_TEST_FFMPEG:-}" ]]; then
  ROOMUSIC_TEST_FFMPEG="$("$ROOT_DIR/scripts/ffmpeg-pinned.sh")"
fi
if [[ -z "${ROOMUSIC_TEST_FPCALC:-}" ]]; then
  ROOMUSIC_TEST_FPCALC="$("$ROOT_DIR/scripts/fpcalc-pinned.sh")"
fi
if [[ -z "${ROOMUSIC_TEST_PG_BIN_DIR:-}" ]]; then
  ROOMUSIC_TEST_PG_BIN_DIR="$("$ROOT_DIR/scripts/pg-client-pinned.sh")"
fi
export ROOMUSIC_TEST_FFMPEG ROOMUSIC_TEST_FPCALC ROOMUSIC_TEST_PG_BIN_DIR

# ROOMUSIC_TEST_RUN 可缩小测试集；未设置时保留原有 PostgreSQL/ffmpeg 范围。
test_run="${ROOMUSIC_TEST_RUN:-TestPostgreSQL|TestFFmpeg}"
# ROOMUSIC_TEST_SHARD=i/n 把匹配的顶层测试按 scripts/integration-test-durations.tsv 的实测耗时分成 n 份，只跑第 i 份；
# CI 用它把集成测试分到并行的作业，分法见 scripts/integration-shards.py。每个测试使用自己的 schema 或数据库，分开运行不改变结果。
if [[ -n "${ROOMUSIC_TEST_SHARD:-}" ]]; then
  if [[ ! "$ROOMUSIC_TEST_SHARD" =~ ^([1-9][0-9]*)/([1-9][0-9]*)$ ]] || (( BASH_REMATCH[1] > BASH_REMATCH[2] )); then
    echo 'ROOMUSIC_TEST_SHARD 必须是 i/n，且 1 ≤ i ≤ n' >&2; exit 1
  fi
  shard_index="${BASH_REMATCH[1]}" shard_count="${BASH_REMATCH[2]}"
  shard_tests="$(cd "$ROOT_DIR/backend" && go test -list "$test_run" ./... |
    python3 "$ROOT_DIR/scripts/integration-shards.py" assign "$shard_index" "$shard_count" | paste -sd '|')"
  [[ -n "$shard_tests" ]] || { echo "分片 $ROOMUSIC_TEST_SHARD 没有测试" >&2; exit 1; }
  printf '分片 %s：%s 个测试\n' "$ROOMUSIC_TEST_SHARD" "$(tr '|' '\n' <<<"$shard_tests" | wc -l)" >&2
  test_run="^(${shard_tests})\$"
fi

cleanup() {
  local result=$?
  trap - EXIT INT TERM
  if [[ "${ROOMUSIC_TEST_KEEP_DB:-false}" != true ]]; then
    "${COMPOSE[@]}" down -v --remove-orphans >/dev/null || result=1
  else
    echo '保留 PostgreSQL 测试容器（ROOMUSIC_TEST_KEEP_DB=true）' >&2
  fi
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
"${COMPOSE[@]}" up -d --wait postgres
printf '运行隔离 PostgreSQL 与 ffmpeg 集成测试：project=%s database=%s port=%s\n' "$COMPOSE_PROJECT" "$ROOMUSIC_TEST_PG_DATABASE" "$ROOMUSIC_TEST_PG_PORT" >&2
# 不分片时 app 包串行约 75 分钟（标注样本评分单条约 12 分钟）；CI 按耗时分 5 片，每片的 app 包约 15 分钟。
test_timeout=25m
# 显式真实曲库试用有独立的来源退避观察窗，给 28 张的 140 分钟和评分留足时间。
if [[ -n "${ROOMUSIC_LIVE_MODE:-}" ]]; then
  test_timeout=3h
fi
(cd "$ROOT_DIR/backend" && go test -v ./... -run "$test_run" -count=1 -timeout "$test_timeout")
