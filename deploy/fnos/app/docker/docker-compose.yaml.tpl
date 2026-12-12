services:
  app:
    container_name: "roomusic-fnos-app"
    user: "${TRIM_UID}:${TRIM_GID}"
    image: "qlqqs/roomusic:@VERSION@"
    network_mode: host
    environment:
      ROOMUSIC_ENV: production
      ROOMUSIC_HTTP_ADDR: "0.0.0.0:38988"
      ROOMUSIC_LAN_URL: ""
      ROOMUSIC_INSIGHTS_DISABLED: "false"
      ROOMUSIC_UPDATE_CHECK_DISABLED: "true"
      ROOMUSIC_INSIGHTS_URL: ""
      ROOMUSIC_SOURCE_URL: ""
      ROOMUSIC_DATABASE_URL: "postgres://roomusic@127.0.0.1:55439/roomusic?sslmode=disable"
      ROOMUSIC_DB_PASSWORD_FILE: /run/secrets/postgres_password
      ROOMUSIC_ALLOWED_ORIGINS: ""
      ROOMUSIC_SCAN_WORKERS: "4"
      ROOMUSIC_AUDIO_ANALYSIS_WORKERS: "1"
      ROOMUSIC_SONIC_ANALYSIS: "on"
      ROOMUSIC_DEPLOY_DIR: /deploy
      ROOMUSIC_DATA_DIR: /data
      ROOMUSIC_BACKUP_DIR: /backups
      ROOMUSIC_FPCALC_PATH: /usr/local/bin/fpcalc
      ROOMUSIC_FFMPEG_PATH: /usr/local/bin/ffmpeg
      ROOMUSIC_TIMEZONE: "${TRIM_SYS_TIMEZONE}"
      ROOMUSIC_BACKUP_HOUR: "3"
      ROOMUSIC_BACKUP_KEEP_DAYS: "14"
      ROOMUSIC_MEDIA_CACHE_MAX_MIB: "10240"
    healthcheck:
      test: ["CMD-SHELL", 'wget -q -O /dev/null "http://127.0.0.1:$${ROOMUSIC_HTTP_ADDR##*:}/readyz"']
    volumes:
      - "${TRIM_APPDEST}/docker:/deploy:ro"
      - type: bind
        source: "${TRIM_DATA_SHARE_PATHS}"
        target: /music
        bind: { create_host_path: false }
      - "${TRIM_PKGVAR}/data:/data"
      - "${TRIM_PKGVAR}/secrets:/run/secrets:ro"
      - "${TRIM_PKGVAR}/backups:/backups"
      # @ACCESSIBLE_VOLUMES@
    read_only: true
    tmpfs: ["/tmp:size=64m,mode=1777"]
    cap_drop: [ALL]
    # NET_BIND_SERVICE 用于 AirPlay 精确对时端口 UDP 319/320。
    cap_add: [NET_BIND_SERVICE]
    security_opt: ["no-new-privileges:true"]
    depends_on:
      postgres: { condition: service_healthy, restart: true }
    restart: unless-stopped
    logging:
      driver: json-file
      options: { max-size: "10m", max-file: "5" }

  postgres:
    container_name: "roomusic-fnos-postgres"
    image: postgres:18.1-alpine3.23
    entrypoint:
      - /bin/sh
      - -ec
      - |
        password_file=$$POSTGRES_PASSWORD_FILE
        if [ ! -s "$$password_file" ]; then
          if [ -d "$$PGDATA" ]; then
            existing=$$(find "$$PGDATA" -mindepth 1 -maxdepth 1 -print -quit)
            if [ -n "$$existing" ]; then
              echo '数据库已存在但缺少密码文件 secrets/postgres_password，请从备份恢复该文件' >&2
              exit 1
            fi
          fi
          (
            umask 077
            set -o pipefail
            tmp=$$(mktemp "$$password_file.XXXXXX")
            trap 'rm -f "$$tmp"' EXIT
            od -An -v -N32 -tx1 /dev/urandom | tr -d ' \n' > "$$tmp"
            test "$$(wc -c < "$$tmp")" -eq 64
            mv "$$tmp" "$$password_file"
          )
        fi
        for dir in /run/secrets /prep/data /prep/backups; do
          if [ "$$(stat -c '%u:%g' "$$dir")" != "$$PUID:$$PGID" ]; then
            chown "$$PUID:$$PGID" "$$dir" || echo "请在 NAS 上为 $$PUID:$$PGID 授予 $$dir 的读写权限" >&2
          fi
          if [ "$$(stat -c %a "$$dir")" != 700 ]; then
            chmod 0700 "$$dir" || echo "无法收紧 $$dir 的权限（网络存储或 ACL），请在 NAS 上只给 $$PUID:$$PGID 读写" >&2
          fi
        done
        # 以普通用户运行时，把 data、backups 里属主或属组不对的文件改回 PUID:PGID：以 root 运行过或换过 PUID 留下的文件，
        # app 才读写得了。PUID 为 0 时 root 不受属主限制，不动这些文件。-h 只改链接本身，不改链接指向的文件。
        if [ "$$PUID" != 0 ]; then
          find /prep/data /prep/backups \( ! -user "$$PUID" -o ! -group "$$PGID" \) -exec chown -h "$$PUID:$$PGID" {} + ||
            echo "无法把 data、backups 里的文件属主改为 $$PUID:$$PGID（网络存储或 ACL），请在 NAS 上手动修改" >&2
        fi
        chown "$$PUID:$$PGID" "$$password_file" || echo "请在 NAS 上将密码文件属主设为 $$PUID:$$PGID" >&2
        if [ "$$(stat -c %a "$$password_file")" != 600 ]; then
          chmod 0600 "$$password_file" || echo "无法收紧密码文件的权限，请在 NAS 上只给 $$PUID:$$PGID 读取" >&2
        fi
        # 数据库参数取自下方环境变量，主文件可在 .env 中覆盖；内存小于 2 GB 的机器可调低 shared_buffers。
        exec docker-entrypoint.sh postgres -c shared_buffers="$$PG_SHARED_BUFFERS" -c work_mem="$$PG_WORK_MEM" \
          -c maintenance_work_mem="$$PG_MAINTENANCE_WORK_MEM" -c max_wal_size="$$PG_MAX_WAL_SIZE" -c wal_compression=lz4 -c log_min_duration_statement=5s
    environment:
      PUID: "${TRIM_UID}"
      PGID: "${TRIM_GID}"
      POSTGRES_DB: roomusic
      POSTGRES_USER: roomusic
      POSTGRES_PASSWORD_FILE: /run/secrets/postgres_password
      PG_SHARED_BUFFERS: "512MB"
      PG_WORK_MEM: "16MB"
      PG_MAINTENANCE_WORK_MEM: "256MB"
      PG_MAX_WAL_SIZE: "2GB"
    volumes:
      - "${TRIM_PKGVAR}/postgres:/var/lib/postgresql"
      - "${TRIM_PKGVAR}/secrets:/run/secrets"
      - "${TRIM_PKGVAR}/data:/prep/data"
      - "${TRIM_PKGVAR}/backups:/prep/backups"
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U roomusic -d roomusic"]
      interval: 5s
      timeout: 5s
      retries: 12
    shm_size: 256mb
    stop_grace_period: 60s
    networks: [roomusic]
    restart: unless-stopped
    logging:
      driver: json-file
      options: { max-size: "10m", max-file: "5" }
    ports:
      - "127.0.0.1:55439:5432"

networks:
  roomusic:
    driver: bridge
