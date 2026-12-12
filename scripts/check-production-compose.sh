#!/usr/bin/env bash
set -Eeuo pipefail
trap 'printf "生产 Compose 静态校验失败（第 %s 行）\n" "$LINENO" >&2' ERR

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
umask 077
mkdir -p "$ROOT_DIR/temp"
work=$(mktemp -d "$ROOT_DIR/temp/compose-config.XXXXXX")
trap 'rm -rf -- "$work"' EXIT

# 在独立目录中仅使用假值；不会读取工作区或部署目录的配置，也不创建容器与网络。
cp "$ROOT_DIR/compose.prod.yaml" "$work/compose.yaml"
cp "$ROOT_DIR/deploy/production/compose.external-db.yaml" "$work/external.yaml"
printf '%s\n' 'ROOMUSIC_MUSIC_DIR=./music' > "$work/required.env"
: > "$work/empty.env"
cp "$work/required.env" "$work/bind.env"
printf '%s\n' 'ROOMUSIC_BACKUP_DIR=/srv/x' >> "$work/bind.env"

compose() {
  local env_file=$1
  shift
  if [[ -n "$env_file" ]]; then set -- --env-file "$work/$env_file" "$@"; fi
  (cd "$work" && env -i PATH="$PATH" HOME="$HOME" \
    docker compose "$@")
}

expect_missing() {
  local env_file=$1 variable=$2
  if compose "$env_file" config --quiet > /dev/null 2> "$work/error"; then
    printf '缺少 %s 时应拒绝配置\n' "$variable" >&2
    exit 1
  fi
  grep -qF "请在 .env 里填写 $variable" "$work/error"
}

compose required.env config --quiet
expect_missing empty.env ROOMUSIC_MUSIC_DIR

# 完整 config 只进入管道；断言只读取非敏感字段，不向终端打印配置。
compose required.env config --format json | jq -S 'del(."x-logging")' > "$work/main.json"
jq -e '
  .name == "roomusic-server" and
  (.services | keys) == ["app"] and
  (.networks | length) == 0 and (.volumes | length) == 0 and
  (.services.app |
    .container_name == "roomusic-server" and .image == "qlqqs/roomusic:latest" and
    .user == "0:0" and .entrypoint == null and .depends_on == null and .pull_policy == null and
    .environment.PUID == "0" and .environment.PGID == "0" and
    .environment.ROOMUSIC_ENV == "production" and
    .environment.ROOMUSIC_FPCALC_PATH == "/usr/local/bin/fpcalc" and
    .network_mode == "host" and (.ports | length) == 0 and
    .environment.ROOMUSIC_HTTP_ADDR == "0.0.0.0:38988" and
    .environment.ROOMUSIC_DATABASE_URL == null and
    .environment.ROOMUSIC_DB_PASSWORD_FILE == "/run/secrets/postgres_password" and
    .environment.ROOMUSIC_PG_SHARED_BUFFERS == "512MB" and
    .environment.ROOMUSIC_PG_WORK_MEM == "16MB" and
    .environment.ROOMUSIC_PG_MAINTENANCE_WORK_MEM == "256MB" and
    .environment.ROOMUSIC_PG_MAX_WAL_SIZE == "2GB" and
    .shm_size == "268435456" and .stop_grace_period == "1m0s" and
    .read_only and (.security_opt | index("no-new-privileges:true") != null) and
    .cap_drop == ["ALL"] and
    .cap_add == ["CHOWN", "DAC_OVERRIDE", "FOWNER", "SETUID", "SETGID", "KILL", "NET_BIND_SERVICE"] and
    all(.volumes[]; .type == "bind") and
    ([.volumes[] | select(.read_only != true) | {key: .target, value: (.source | split("/") | last)}] | from_entries) ==
      {"/music":"music", "/data":"data", "/backups":"backups", "/run/secrets":"secrets", "/var/lib/postgresql":"postgres"}
  )
' "$work/main.json" > /dev/null

# 两容器部署保留独立数据库、回环端口和可覆盖的桥接子网。
compose required.env -f external.yaml config --format json | jq -e '
  .name == "roomusic-server" and
  (.services | keys) == ["app", "postgres"] and
  (.services.postgres.image | test("^postgres:[^@]+@sha256:[0-9a-f]{64}$")) and
  .services.postgres.healthcheck.test == ["CMD-SHELL", "pg_isready -U roomusic -d roomusic"] and
  .services.app.user == "0:0" and
  .services.app.entrypoint == null and
  .services.app.environment.ROOMUSIC_ENV == "production" and
  .services.app.image == "qlqqs/roomusic:latest" and
  .services.app.container_name == "roomusic-app" and
  .services.postgres.container_name == "roomusic-postgres" and
  ((.volumes // {}) | length) == 0 and
  ([.services[].volumes[]? | .type == "bind"] | all) and
  .services.app.depends_on.postgres.condition == "service_healthy" and
  .services.app.environment.ROOMUSIC_FPCALC_PATH == "/usr/local/bin/fpcalc" and
  .services.app.environment.ROOMUSIC_DB_PASSWORD_FILE == "/run/secrets/postgres_password" and
  .services.postgres.environment.POSTGRES_PASSWORD_FILE == "/run/secrets/postgres_password" and
  .services.postgres.environment.PG_SHARED_BUFFERS == "512MB" and
  .services.postgres.environment.PG_WORK_MEM == "16MB" and
  .services.postgres.environment.PG_MAINTENANCE_WORK_MEM == "256MB" and
  .services.postgres.environment.PG_MAX_WAL_SIZE == "2GB" and
  (.services.postgres.entrypoint[-1] | contains("-c log_min_duration_statement=5s")) and
  .services.postgres.shm_size == "268435456" and
  .services.app.read_only and
  (.services.app.security_opt | index("no-new-privileges:true") != null) and
  ([.services.app.volumes[] | select(.target == "/run/secrets") | .read_only] == [true]) and
  ([.services.app.volumes[] | select(.target == "/music") | .read_only // false] == [false]) and
  .services.app.cap_drop == ["ALL"] and
  .services.app.cap_add == ["CHOWN", "DAC_OVERRIDE", "NET_BIND_SERVICE"] and
  (.services.app.depends_on | keys) == ["postgres"] and
  .services.app.network_mode == "host" and
  (.services.app.ports | length) == 0 and
  .services.app.environment.ROOMUSIC_HTTP_ADDR == "0.0.0.0:38988" and
  .services.app.environment.ROOMUSIC_DATABASE_URL == "postgres://roomusic@127.0.0.1:55439/roomusic?sslmode=disable" and
  .services.postgres.ports[0].host_ip == "127.0.0.1" and
  .services.postgres.ports[0].published == "55439" and
  .services.postgres.ports[0].target == 5432 and
  (.networks.roomusic.ipam // {}) == {} and
  ([.services.app.volumes[] | select(.target == "/backups") | .source | endswith("/backups")] | all) and
  ([.services.postgres.volumes[] | select(.target == "/var/lib/postgresql") | .source | endswith("/postgres")] | all) and
  ([.services[] | has("pull_policy")] | any | not)
' > /dev/null
# 将两份配置的挂载路径对齐到同一临时目录，比较服务和所有网络、卷等字段。
sed -e 's|/path/to/roomusic/|./|g' -e 's|/path/to/music|./music|g' \
  "$ROOT_DIR/deploy/nas/compose.yaml" > "$work/nas.yaml"
compose '' -f nas.yaml config --format json | jq -S . > "$work/nas.json"
diff -u "$work/main.json" "$work/nas.json"

printf '%s\n' 'ROOMUSIC_IMAGE=example/roomusic' 'PUID=1026' 'PGID=100' 'ROOMUSIC_PG_SHARED_BUFFERS=256MB' >> "$work/bind.env"
compose bind.env config --format json | jq -e '
  .services.app.image == "example/roomusic:latest" and
  .services.app.user == "0:0" and
  .services.app.environment.PUID == "1026" and
  .services.app.environment.PGID == "100" and
  .services.app.environment.ROOMUSIC_PG_SHARED_BUFFERS == "256MB" and
  ([.services.app.volumes[] | select(.target == "/backups") | .source] == ["/srv/x"])
' > /dev/null
compose bind.env -f external.yaml config --format json | jq -e '
  .services.app.image == "example/roomusic:latest" and
  .services.app.user == "1026:100" and
  .services.postgres.environment.PUID == "1026" and
  .services.postgres.environment.PGID == "100" and
  .services.postgres.environment.PG_SHARED_BUFFERS == "256MB" and
  ([.services.app.volumes[] | select(.target == "/backups") | .source] == ["/srv/x"]) and
  ([.services.postgres.volumes[] | select(.target == "/prep/backups") | .source] == ["/srv/x"])
' > /dev/null

printf '%s\n' 'ROOMUSIC_APP_CONTAINER_NAME=test-app' 'ROOMUSIC_POSTGRES_CONTAINER_NAME=test-postgres' >> "$work/bind.env"
compose bind.env -f external.yaml config --format json | jq -e '
  .services.app.container_name == "test-app" and
  .services.postgres.container_name == "test-postgres" and
  ((.services.postgres.depends_on // {}) | length) == 0
' > /dev/null

printf '%s\n' 'ROOMUSIC_HTTP_PORT=19090' 'ROOMUSIC_DB_PORT=55450' 'ROOMUSIC_LAN_URL=http://192.168.1.2:19090' >> "$work/bind.env"
compose bind.env config --format json | jq -e '
  .services.app.container_name == "test-app" and
  .services.app.environment.ROOMUSIC_HTTP_ADDR == "0.0.0.0:19090" and
  .services.app.environment.ROOMUSIC_DATABASE_URL == null and
  .services.app.environment.ROOMUSIC_LAN_URL == "http://192.168.1.2:19090"
' > /dev/null
compose bind.env -f external.yaml config --format json | jq -e '
  .services.app.environment.ROOMUSIC_HTTP_ADDR == "0.0.0.0:19090" and
  .services.app.environment.ROOMUSIC_DATABASE_URL == "postgres://roomusic@127.0.0.1:55450/roomusic?sslmode=disable" and
  .services.app.environment.ROOMUSIC_LAN_URL == "http://192.168.1.2:19090" and
  .services.postgres.ports[0].published == "55450"
' > /dev/null
cat > "$work/compose.override.yaml" <<'YAML'
networks:
  roomusic:
    ipam:
      config:
        - subnet: 10.203.51.0/24
YAML
compose required.env -f external.yaml -f compose.override.yaml config --format json | jq -e '
  .networks.roomusic.ipam.config[0].subnet == "10.203.51.0/24"
' > /dev/null

# 用应用中心项目名解析飞牛包；让主 Compose 取相同的配置值，再逐字段比较。
mkdir -p "$work/roomusic" "$work/appdest/docker"
sed 's/@VERSION@/3.2.1/g' "$ROOT_DIR/deploy/fnos/app/docker/docker-compose.yaml.tpl" > "$work/appdest/docker/docker-compose.yaml.tpl"
env -i PATH="$PATH" TRIM_UID=1234 TRIM_GID=5678 TRIM_SYS_TIMEZONE=Etc/UTC \
  TRIM_PKGVAR="$work" TRIM_APPDEST="$work/appdest" TRIM_DATA_SHARE_PATHS="$work/music" \
  FNOS_COMPOSE_OUTPUT="$work/roomusic/docker-compose.yaml" "$ROOT_DIR/deploy/fnos/cmd/render-compose"

cat > "$work/fnos-main.env" <<'ENV'
ROOMUSIC_VERSION=3.2.1
ROOMUSIC_APP_CONTAINER_NAME=roomusic-fnos-app
ROOMUSIC_MUSIC_DIR=./music
PUID=1234
PGID=5678
ROOMUSIC_TIMEZONE=Etc/UTC
ROOMUSIC_UPDATE_CHECK_DISABLED=true
ENV
compose fnos-main.env -f compose.yaml -p roomusic config --format json |
  jq -S --arg deploy "$work/appdest/docker" '
    del(."x-logging")
    | (.services.app.volumes[] | select(.target == "/deploy").source) = $deploy
  ' > "$work/fnos-expected.json"
compose empty.env -f roomusic/docker-compose.yaml config --format json | jq -S . > "$work/fnos.json"
diff -u "$work/fnos-expected.json" "$work/fnos.json"

printf '%s\n' '生产 Compose 静态校验通过'
