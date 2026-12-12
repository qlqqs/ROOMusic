services:
  app:
    container_name: "roomusic-fnos-app"
    user: "0:0"
    image: "qlqqs/roomusic:@VERSION@"
    network_mode: host
    environment:
      PUID: "${TRIM_UID}"
      PGID: "${TRIM_GID}"
      ROOMUSIC_ENV: production
      ROOMUSIC_HTTP_ADDR: "0.0.0.0:38988"
      ROOMUSIC_LAN_URL: ""
      ROOMUSIC_INSIGHTS_DISABLED: "false"
      ROOMUSIC_UPDATE_CHECK_DISABLED: "true"
      ROOMUSIC_INSIGHTS_URL: ""
      ROOMUSIC_SOURCE_URL: ""
      ROOMUSIC_DB_PASSWORD_FILE: /run/secrets/postgres_password
      ROOMUSIC_PG_SHARED_BUFFERS: "512MB"
      ROOMUSIC_PG_WORK_MEM: "16MB"
      ROOMUSIC_PG_MAINTENANCE_WORK_MEM: "256MB"
      ROOMUSIC_PG_MAX_WAL_SIZE: "2GB"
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
      - "${TRIM_PKGVAR}/postgres:/var/lib/postgresql"
      - "${TRIM_PKGVAR}/secrets:/run/secrets"
      - "${TRIM_PKGVAR}/backups:/backups"
      # @ACCESSIBLE_VOLUMES@
    read_only: true
    tmpfs: ["/tmp:size=64m,mode=1777"]
    cap_drop: [ALL]
    # KILL 让 root 运行的应用能向其他用户的数据库进程发送停止信号。
    # NET_BIND_SERVICE 用于 AirPlay 精确对时端口 UDP 319/320。
    cap_add: [CHOWN, DAC_OVERRIDE, FOWNER, SETUID, SETGID, KILL, NET_BIND_SERVICE]
    security_opt: ["no-new-privileges:true"]
    shm_size: 256mb
    stop_grace_period: 60s
    restart: unless-stopped
    logging:
      driver: json-file
      options: { max-size: "10m", max-file: "5" }
