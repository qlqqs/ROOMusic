# 部署环境与 CI 合同

运行合同总览见 [Core 0 当前运行合同](./core0-runtime-contracts.md)。

### 环境与资产

- Node/Go 版本由 `.mise.toml` 管理，依赖安装使用 `npm ci`；`package-lock.json`
  是前端可重复安装依据，`package.json` 的直接依赖全部精确固定（M1a）。
- Vite 的生产构建目标是 `backend/cmd/roomusic/web/dist`（Git 忽略，不提交、不手工编辑）；`web/` 下只跟踪说明文件，
  `//go:embed web` 在没有 `dist` 时仍能编译。没有产物时后端照常启动，记一条 `platform.frontend.missing`，非 `/api` 路径返回 503 中文提示。
  生产镜像在 Node 阶段构建前端（2026-11-15 起，此前产物随源码提交并由 CI 检查漂移）。开发
  `vite.config.dev.ts` 才允许自定义 Host 和 API 代理。
- 开发 Vite 通过公网反代访问时，`allowedHosts` 只放行 `ROOMUSIC_PUBLIC_URL` 的主机名，
  不得使用 `allowedHosts: true`；后端在非生产且未配置 `ROOMUSIC_ALLOWED_ORIGINS` 时按 `ROOMUSIC_PUBLIC_URL`、Origin scheme/host
  和 `ROOMUSIC_SECURE_COOKIES` 校验写请求；生产未配置清单时按主机一致校验，只比较规范化的 Origin 与请求 Host；
  配置清单后只按清单。主机一致与清单模式的 Cookie `Secure` 都跟随请求来源协议，任何模式都不读转发头。
- `.env.dev`、`.env.prod`、`.env` 是本机配置，必须被 Git 忽略；仓库只跟踪不含真实值的
  `.env.dev.example` 与 `.env.prod.example`。开发脚本默认读 `.env.dev`，不 source 根目录 `.env`；生产可在仓库根目录用 `.env.prod`（`docker compose -f compose.prod.yaml --env-file .env.prod up -d --wait`），或从 `main` 下载部署文件，在仓库外部署目录用 `.env` 与 `compose.yaml`。部署文件默认使用 `latest`。`backend/data/` 等运行期数据（含封面缓存；旧版本的 `media-cache/` 在启动时自动删除）同样不得提交。
- 服务端渲染需要 ffmpeg：生产镜像构建时从固定摘要镜像复制，开发由部署者安装（项目不单独分发二进制）；`ROOMUSIC_FFMPEG_PATH`（绝对路径，空则在 `PATH` 中查找）。
  找不到或自检失败时应用照常启动、记 `playback.render.unavailable`，格式表为空、起播得 `503 renderer_unavailable`。`ROOMUSIC_MEDIA_CACHE_MAX_MIB` 已不再读取。
  `scripts/ffmpeg-pinned.sh` 取出按摘要固定的 ffmpeg 9.1，测试、CI 与推荐部署共用。详见[服务端渲染合同](./playback-render-contracts.md) §11。
- 声学指纹需要 `fpcalc`（M7 B3）：固定 chromaprint 上游官方构建 1.6.2（`linux-x86_64`、`linux-arm64` 两个压缩包，按 sha256 核对）。
  x86_64 包是静态构建；arm64 包链接 glibc 2.28 以上（`libc`、`libm`、`libstdc++`、`libgcc`，FFmpeg 已静态链入），在 Alpine 上直接运行报 `fpcalc: not found`
  （v0.8.0 首次发布时 arm64 构建因此失败），`gcompat` 缺 `fcntl64` 等符号也跑不起来。arm64 上由 `glibc` 阶段从固定摘要的 `debian:12-slim` 取加载器与这四个库，
  放进 `/opt/fpcalc/lib`，真正的二进制在 `/opt/fpcalc/fpcalc`，`/usr/local/bin/fpcalc` 是经该加载器（`--library-path /opt/fpcalc/lib`）启动它的包装脚本；
  这些库不进入 Alpine 的系统库路径。x86_64 上 `/usr/local/bin/fpcalc` 就是静态二进制。
  生产镜像的 `fpcalc` 阶段在**目标架构**上（不用 `--platform=$BUILDPLATFORM`）用 `ADD --checksum` 取两包、按 `TARGETARCH` 解开、核对 `fpcalc version 1.6.2`；
  运行镜像放在 `/usr/local/bin/fpcalc`（约 5.4 MB），构建时再核对版本，并按应用的调用方式（ffmpeg 生成合成正弦波、s16le 管道）算一次指纹；`compose.prod.yaml` 设 `ROOMUSIC_FPCALC_PATH`（绝对路径，空则在 `PATH` 中查找）。
  `scripts/fpcalc-pinned.sh` 下载并缓存到 `${XDG_CACHE_HOME:-$HOME/.cache}/roomusic/fpcalc-1.6.2/`，核对 sha256 与版本后打印路径；`--pins` 打印两架构的地址与摘要，CI 逐行在 Dockerfile 里核对。
  启动时与 ffmpeg 一起自检（合成 PCM 走一遍管道）；通过记 `playback.fingerprint.ready`（带 fpcalc 版本），不通过只记 `playback.fingerprint.unavailable`，AcoustID 显示 `fingerprint_unavailable`，其余功能不受影响。
- 内置 AcoustID 应用密钥（ADR 0006 决策记录“AcoustID 内置应用密钥”）：生产镜像 Go 构建的 `RUN` 挂载可选 BuildKit secret `acoustid_client`；文件非空才读，内容只许字母数字（否则构建失败），
  经 `-X github.com/qlqq/roomusic/backend/internal/sources/acoustid.bundledClientKey=` 链接进二进制。没有 secret 时构建照常，结果是要管理员填两把密钥的镜像。
  镜像历史只记未展开的命令；密钥在二进制与 `go version -m` 的链接参数里可见（客户端应用密钥都如此）。secret 内容不参与构建缓存键：本地先无后有地构建要 `--no-cache`，
  发布流水线以后若加构建缓存要另行处理。发布流水线从仓库 secret `ACOUSTID_CLIENT_KEY` 传入；CI 与冒烟构建不传。
  指纹只在自动整理走到这一步时按需计算，与 `ROOMUSIC_AUDIO_ANALYSIS` 无关（关掉分析时指纹仍会解码音频的前 120 秒）。
  许可：上游二进制未修改，LGPL 2.1；内含 `acoustid/ffmpeg-build` v8.0-1 的纯音频 FFmpeg 8.0 静态库（不带 `--enable-gpl`）。源码：
  `https://github.com/acoustid/chromaprint/tree/v1.6.2`、`https://github.com/acoustid/ffmpeg-build/tree/v8.0-1`。
- 开发 Compose 项目名 `roomusic-compose-dev`，只有 PostgreSQL；`scripts/dev.sh` 确保 PostgreSQL 后在宿主机运行 Go 和 Vite。
  后端经 `setsid` 在自己的进程组里运行，热重启与退出时 TERM 整个进程组并等到整组退出，`go run` 编出的子进程不会留下占着 8080；后端启动后 10 秒内退出时按 1、2、4…秒退避重启（上限 30 秒），文件变更或运行满 10 秒后退避归零。开发的 `mise run env-*` 显式使用 `--env-file .env.dev`。
- 端口：应用端口（Vite、Go 后端）绑 `0.0.0.0`，开发与测试的 PostgreSQL 只绑 `127.0.0.1`。
- 开发与测试的 PostgreSQL 镜像与 `deploy/production/compose.external-db.yaml` 的 `x-postgres-image` 是同一个钉死字符串，CI 校验三者一致；CI 另校验生产镜像里 `postgresql18` 服务端与客户端的主版本等于该钉死镜像的主版本。
- 生产镜像固定 Node、Go、Alpine、PostgreSQL 基础镜像版本与摘要，ffmpeg 与 `scripts/ffmpeg-pinned.sh` 同一摘要；
  Node 阶段（`--platform=$BUILDPLATFORM`，版本与 `.mise.toml` 一致，CI 校验）`npm ci` 后 `npm run build`，Go 阶段校验 `dist/index.html`、
  运行 `TestEmbeddedAssetsAreContentHashed` 后内嵌；运行镜像不含 Node。构建上下文的排除规则在 `deploy/production/Dockerfile.dockerignore`。应用以 `PUID:PGID`（默认 0:0）运行（单容器经入口脚本降权，见下），音乐目录可读写挂载：管理员网页上传往所选音乐目录新增文件（`library-upload-contracts.md`），扫描与整理不写音乐文件；管理员要禁止上传时可自行加 `read_only`，上传页显示为只读。
  生产 Compose（`compose.prod.yaml`，2026-12-12 起，ADR 0015）只有 app 一个服务，PostgreSQL 18 内置在应用镜像里由应用启停（`backend/internal/platform/postgres/embedded`），顶层 `name: roomusic-server`。固定容器名默认为 `roomusic-server`，通过 `ROOMUSIC_APP_CONTAINER_NAME` 配置。
  两容器写法保留为 `deploy/production/compose.external-db.yaml`（postgres（健康检查）→ app，容器名另有 `ROOMUSIC_POSTGRES_CONTAINER_NAME`，数据库只发布 `127.0.0.1:${ROOMUSIC_DB_PORT:-55439}`，独立项目网络与可选 override 子网只属于这份文件）；已有两容器部署照常 pull 后 up。这份文件已预告废弃（2026-12-12），文档默认引导换成单容器，以后的版本移除；`ROOMUSIC_DATABASE_URL` 入口长期保留。移除时要把 CI 读取的钉死 PostgreSQL 镜像字符串（上文 `x-postgres-image`）换到别处，并同步 `scripts/check-production-compose.sh`、部署测试与本机生产实例。
  模式判定只看 `ROOMUSIC_DATABASE_URL`：非空连外部库，行为与此前相同；为空用内置库。内置库只听 `${ROOMUSIC_PG_SOCKET_DIR:-/tmp/roomusic-postgres}` 套接字（`listen_addresses=''`；必须是绝对路径，加 `/.s.PGSQL.5432` 不超过 107 字节），hba 由镜像 `/app/postgres/pg_hba.conf` 提供（`local all all scram-sha-256`），连接 URL 由 `config.DatabaseURL()` 组装，服务、CLI、备份工具、管家只读账号共用。主连接和管家只读连接都经 `postgres.parseConfig` 读地址，规则只在这一处；写查询串时空格用 `%20`，因为 pgx 与 libpq 一样，把 `+` 当字面字符。
  内置库目录 `${ROOMUSIC_PG_DATA_ROOT:-/var/lib/postgresql/18}/roomusic`。启动时：`roomusic/` 存在直接用；不存在且 `docker/`（官方镜像留下的目录）非空、无 `postmaster.pid` 时原子改名接管；有 `postmaster.pid` 拒绝启动并提示先停止旧数据库；都没有时 `initdb` 到 `roomusic.init/`（密码经 stdin 传入，`--encoding=UTF8 --locale-provider=builtin --builtin-locale=C.UTF-8 --locale=C.UTF-8`，2026-12-12 起，不依赖系统 locale；之前建的库保持 musl `en_US.utf8`）成功后改名为 `roomusic/`。数据根与密码文件上级目录不存在时以 0700 创建。数据根目录的 `roomusic.lock` 在内置库运行期间持有 `flock` 排他锁；拿不到锁时，本容器套接字连得上就直接使用正在运行的库（`docker compose exec` 的命令行），连不上就提示先停止应用（另一容器里的 `docker compose run --rm`）。数据库意外退出时应用以非零码退出，由 restart 策略（飞牛原生包为守护循环）拉起；停止时应用关闭后向数据库发 SIGINT 并等待；postgres 以 `Pdeathsig=SIGQUIT` 启动，应用被强杀时随之退出。本进程要自己启动内置库时（拿到锁之后），以 root 运行而数据目录（不存在时看 PG 数据根）属主不是 root 即拒绝，提示以应用用户运行；连接正在运行的库（`docker compose exec`）不检查。数据库输出逐行写入应用日志，事件 `platform.embedded_db.output`，就绪、等待、失败分别为 `platform.embedded_db.ready`、`.waiting`、`.failed`。同机多实例使用不同名称。首次安装直接 up，升级 pull 后 up。应用镜像仓库由 `ROOMUSIC_IMAGE` 指定，默认 `qlqqs/roomusic`（Docker Hub；发布流程同时推送 `ghcr.io/qlqqs/roomusic`，两边清单摘要一致）。必填仅 `ROOMUSIC_MUSIC_DIR`。
  `./secrets`、`./postgres`、`./data`、`./backups` 全部为 bind mount；PostgreSQL 18 挂载点为 `/var/lib/postgresql`，不创建命名或匿名卷。单容器的 `./secrets` 可写。
  单容器以 `user: "0:0"` 启动，`PUID`、`PGID` 是环境变量。镜像入口 `/app/entrypoint`：每次启动由 `/etc/passwd.image` 生成 `/tmp/roomusic-passwd`（`/etc/passwd` 是指向它的符号链接，目标 uid 缺项时追加，供任意 PUID 的 `initdb` 查用户）；非 root 启动（两容器文件的 `user: PUID`、开发测试）直接 exec 主程序；root 启动时把 secrets/data/backups 顶层目录对齐 `PUID:PGID`、0700，`PUID≠0` 时把 backups 里属主不对的文件改归 `PUID:PGID`（每次都查，`docker compose exec` 以 root 做的备份也能改回）；data 只在 `/data/.roomusic-owner` 记录的不是当前 `PUID:PGID` 时逐个改，改成功后写入该记录，以 root 运行时删除记录（大数据目录不再每次全量遍历），密码文件存在时属主 `PUID:PGID`、0600（失败只提示）；内置库模式下把 `/var/lib/postgresql` 下属主不对的文件改归数据库运行用户（`PUID≠0` 为 `PUID:PGID`，否则镜像内 `postgres` 70:70）；`PUID≠0` 时以 `setpriv --reuid --regid --clear-groups --inh-caps=-all,+net_bind_service --ambient-caps=-all,+net_bind_service` 降权（2026-12-20 起，替换 `su-exec`）：ambient 能力在 no-new-privileges 下经 execve 保留，主程序的 effective 集合带 `NET_BIND_SERVICE`。内置库的密码文件由应用生成：缺失且无旧库时原子写入 32 字节随机十六进制，已有库而密码文件缺失或为空时停止。
  两容器文件里，postgres 服务入口沿用原规则对齐目录并生成密码；PostgreSQL 官方入口以 root 读取 `POSTGRES_PASSWORD_FILE`，导出密码并清除文件变量后降权；应用通过 `ROOMUSIC_DB_PASSWORD_FILE` 在 config.DatabaseURL 中读取，使用 URL 编码组装，服务和所有 CLI 共用。未配置文件时保留原 DATABASE_URL 行为；文件模式不接受 URL 内另一份密码，读取错误不输出密码或路径。
  生产应用默认使用 host 网络，监听 `0.0.0.0:${ROOMUSIC_HTTP_PORT:-38988}`。健康检查访问实际监听端口；同机多实例的 HTTP 端口需独立（两容器部署的数据库端口也需独立）。
  app 在 host 网络收发 UDP 319/320，以 PUID:PGID 和只读根运行，启用 no-new-privileges。cap_drop 为 ALL；单容器 cap_add 为 CHOWN、DAC_OVERRIDE、FOWNER（入口脚本对齐属主与权限）、SETUID、SETGID（降权与以 postgres 用户运行数据库）、KILL（root 应用停止 uid 70 的数据库进程）、NET_BIND_SERVICE，两容器文件保持 CHOWN、DAC_OVERRIDE、NET_BIND_SERVICE。`shm_size: 256mb`、`stop_grace_period: 60s` 设在单容器的 app 上。镜像不给主程序设文件能力：no-new-privileges 下文件能力不生效（PUID≠0 时 PTP 因此绑不上，2026-12-20 改为入口的 ambient 能力）。root 运行直接有该权限；单容器 PUID≠0 由入口降权保留；两容器文件以 `user: PUID` 非 root 启动时拿不到，必须 PTP 的设备显示“精确对时不可用”。设备直接读取进程内时钟。缺少低端口权限、UDP 端口占用或网络不可用时，兼容设备使用 NTP，必须 PTP 的设备显示“精确对时不可用”。生产镜像对时演练使用独立网络命名空间。
  局域网设备所需的入站端口（mDNS 5353/UDP、SSDP 1900/UDP 与单播回包、UPnP 与 Cast 拉流的 HTTP 端口、AirPlay 随机计时与控制端口、PTP 319/320）列在 `deploy/production/README.md` 与 `docs/install-nas.md` 的入站端口表里，新增协议时同步两处。
  只支持 host 部署，不提供 bridge 覆盖文件。host 模式默认采用发现设备的网卡地址，`ROOMUSIC_LAN_URL` 可指定设备拉流地址。主文件和无锚点的 NAS 单文件支持 Compose v2.20.1。
  `scripts/check-production-compose.sh` 检查 host 配置、NAS 单文件与主文件的等价性，以及外部库文件的原有约束。备份目录可用 `ROOMUSIC_BACKUP_DIR` 指定，两容器部署中 postgres 和 app 挂载同一路径。子网默认由 Docker 分配，可通过 override 设置；不同开发测试项目使用独立网络和目录。
  镜像直接执行 `/app/roomusic`。生产服务在恢复和迁移前等待数据库接受连接，首次等待及此后每 30 秒记录 `platform.database.waiting` 和 `waited_seconds`。`/readyz` 用于镜像健康检查（迁移期间为 starting 或 unhealthy）。
  先监听后迁移（2026-12-20）：服务进程先绑定 `config.HTTPAddress()`（`ROOMUSIC_HTTP_ADDR`，`0.0.0.0` 只建 IPv4 套接字），再启动内置库或等待外部库、执行待恢复的备份、连接并迁移、装配应用；端口被占用时记 `platform.server.listen_failed` 立即以 1 退出，绑定成功记 `platform.server.listening`。装配完成前由启动处理器应答：`/healthz` 200；`/readyz` 503 `{"status":"not_ready","phase":"database|restoring|migrating|starting"}`；`/api` 请求 `503 database_unavailable` 并带 `Retry-After: 5`；其他路径 503 内联中英说明页（`Retry-After: 5`、5 秒自动刷新，不依赖前端产物）。装配完成后原子切换到完整处理器（数据库不可用时为降级处理器），再记 `platform.server.starting`。启动阶段的响应不带 `X-RooMusic-Frontend`。生产的 `ROOMUSIC_ALLOWED_ORIGINS` 可选，不配时按主机一致模式，反代须保留 Host（含端口）与 Origin；格式与冲突由后端校验。
- `ROOMUSIC_TIMEZONE`（默认 `Asia/Shanghai`）同时用于备份与定时扫描；启动时校验为有效时区，经 `config.Server.Backup.Location` 传入调度器。定时扫描默认每天 4 点、备份默认 3 点；扫描开关与整点由数据库设置接口管理，详见[扫描协调合同](./scan-coordination-contracts.md)第 9 节。
- 备份内置在应用（`backend/internal/backup`）：镜像含与数据库同主版本的 `postgresql18-client`（单容器另含 `postgresql18`、`postgresql18-contrib`，工具在 `/usr/libexec/postgresql18`，已加入 PATH）；连接 URL 可以是套接字形式（无主机名、`host` 查询参数为绝对路径）；按 `ROOMUSIC_TIMEZONE` 每天
  `ROOMUSIC_BACKUP_HOUR` 点后 `pg_dump -Fc`（带 `--exclude-table-data=public.scan_observations --exclude-table-data=public.scan_held_sources`：两表只在扫描期间有效，导出结构不导出数据，恢复后为空），导出前与成功后各按保留规则清理一次、导出前先检查剩余空间（见[备份管理合同](./backup-management-contracts.md)；天数与份数两个上限，最新一份不删；规则存于备份目录，
  从未在网页保存时用 `ROOMUSIC_BACKUP_KEEP_DAYS` 天，见[备份管理](./backup-management-contracts.md)），另有手动、迁移前与恢复前备份；
  写临时文件经 `pg_restore --list` 校验后原子发布，advisory lock `ROOMBACK` 串行；不备份 `/data` 或音乐文件。
  停止使用 `stop` 或 `down`，目录数据保留；密码恢复用 `docker compose exec app /app/roomusic reset-password <用户名>`。内置库下命令行恢复要先 `docker compose stop app` 再 `docker compose run --rm app restore <文件>`，程序输出的恢复与报错提示不写部署相关命令（2026-12-12 起），只说“先停止 ROOMusic，再 `roomusic restore <文件>`”；Compose 的具体写法见 `deploy/production/README.md`。
  运维与恢复步骤见[部署说明](../../../deploy/production/README.md)。

- 生产 postgres 参数（2026-12-07；2026-12-12 起单容器由应用读取 `ROOMUSIC_PG_*` 直接以 `-c` 传给内置库，日志写入应用日志）：外部库文件以 `ROOMUSIC_PG_SHARED_BUFFERS`（默认 `512MB`）、`ROOMUSIC_PG_WORK_MEM`（`16MB`）、`ROOMUSIC_PG_MAINTENANCE_WORK_MEM`（`256MB`）、`ROOMUSIC_PG_MAX_WAL_SIZE`（`2GB`）设容器环境变量 `PG_*`，入口脚本以 `-c` 传给 postgres，另固定 `wal_compression=lz4`、`shm_size: 256mb`。内置库的 `work_mem`、`maintenance_work_mem` 默认值相同，另外两项不同（2026-12-28）：`max_wal_size` 默认 `4GB`；`shared_buffers` 在环境变量为空时由 `config.defaultSharedBuffers` 取可用内存的八分之一，按 MB 向下取整，限在 256MB–2GB，读不到 `/proc/meminfo` 时用 512MB，环境变量非空时原样使用。可用内存由 `platform/sysmem.Available` 探测：`MemTotal` 与 cgroup 内存上限（v2 `memory.max`，没有该文件时读 v1 `memory.limit_in_bytes`）中的较小者，其他按内存取默认值的参数也用它。`compose.prod.yaml`、`deploy/nas/compose.yaml` 把 `ROOMUSIC_PG_SHARED_BUFFERS` 默认留空，飞牛包不导出它，自动取值才生效。内置库另固定 `wal_compression=lz4`、`default_toast_compression=lz4` 和 `max_locks_per_transaction=2048`（`embedded.maxLocksPerTransaction`；`compose.test.yaml` 的 CI 测试库为 512）：共享锁表槽位 = 本值 ×（`max_connections` 100 + `max_prepared_transactions` 0 + 自动清理、后台工作进程与 WAL 发送进程约 36 个份额）≈ 27.8 万。0125、0128、0134、0137、0139、0162 等旧迁移在同一迁移事务里逐个发行取 advisory 锁，从 v0.8.17 及更早版本直接升级需要“发行数 + 关系锁”个槽位；默认 64 约在 1 万发行处报 53200，512 约覆盖 6.5 万发行，2048 覆盖 20 万发行加关系锁。PostgreSQL 18.7 在 512 下实测：单事务连续取 advisory 锁，11 万个成功、12 万个报 53200（锁表能借用共享内存的空余部分，实际上限高于名义槽位，核算以名义槽位为准）。代价是共享内存比 512 多约 80MB。两容器外部库不改默认，`deploy/production/README.md` 提醒大库从旧版本升级前手动加该参数。两份配置均传入 `-c log_min_duration_statement=5s`，把耗时至少 5 秒的语句记录到 postgres 容器日志。`deploy/nas/compose.yaml` 与 `compose.prod.yaml` 的默认值相同，`scripts/check-production-compose.sh` 校验默认值、覆盖值和两文件等价。只对更新了 compose 的部署生效；dev/test/smoke compose 不跟随。
- Go 内存软上限（2026-12-28）：`roomusic` 服务进程在建立数据库连接之前设置（`cmd/roomusic/memory_limit.go`）。`GOMEMLIMIT` 非空（含 `off`）时由 Go 运行时自己处理；否则取 `sysmem.Available` 的一半，下限 768 MiB，且不超过可用内存；读不到内存时不设。启动日志 `platform.memory.limit` 带 `limit`（取值，不限制时为 `off`）与 `source`（`env`、`auto`、`unset`）。它是软上限，只让回收提前，不限制 PostgreSQL 与分析子进程。没有对应的 `ROOMUSIC_*` 变量，生产 Compose 也不转发 `GOMEMLIMIT`，需要时由部署者写进 app 服务的 `environment`；命令行子命令不设置。
- `ROOMUSIC_SCAN_WORKERS`：空值默认 4，整数 1–16；非整数或越界启动失败，固定错误 `ROOMUSIC_SCAN_WORKERS must be an integer between 1 and 16`。`config.Server.ScanWorkers` 经 app 的 `library.NewService(...).WithScanConcurrency(...)` 传给解析池与指纹规划；设为 1 串行读盘，数据库始终单写入者。生产 compose 使用 `${ROOMUSIC_SCAN_WORKERS:-4}`，`.env.prod.example` 提供注释示例，不要求配置者额外填写。
- `ROOMUSIC_AUDIO_ANALYSIS`：`on`（默认）/`off`，见[后台音频分析合同](./audio-analysis-contracts.md)。生产 compose 与两容器文件用 `${ROOMUSIC_AUDIO_ANALYSIS:-on}` 转发（2026-12-20 起，此前显式环境列表漏了它，设成 off 不生效），`deploy/nas/compose.yaml` 写 `"on"`，`.env.prod.example` 提供注释示例。
- `ROOMUSIC_AUDIO_ANALYSIS_WORKERS`（2026-12-09）：空值默认 1，整数 1–16；非整数或越界启动失败，固定错误 `ROOMUSIC_AUDIO_ANALYSIS_WORKERS must be an integer between 1 and 16`。2026-12-11 起它只是网页未设置时的回落值：`config.Server.AnalysisWorkers` 经 app 传给 `playback.NewAnalysisSettings`，`audio_analysis_settings.workers` 为空时生效，管理员在网页保存过一次后以数据库值为准（见[后台音频分析合同](./audio-analysis-contracts.md#运行时设置)）。生产 compose 使用 `${ROOMUSIC_AUDIO_ANALYSIS_WORKERS:-1}`，`deploy/nas/compose.yaml` 写 `"1"`，`.env.prod.example` 提供注释示例。

#### 声音向量分析

后端在 `backend/internal/platform/config/config.go` 读取下列变量。生产镜像自带分析程序与模型，实际运行取决于[启动自检](./audio-analysis-contracts.md#声音向量执行与启动检查)。

| 变量 | 后端默认值与校验 | Compose 文件 | 环境变量示例文件 |
| --- | --- | --- | --- |
| `ROOMUSIC_SONIC_ANALYSIS` | 空值默认 `on`，另可设 `off`。其他值导致配置加载失败，提示 `ROOMUSIC_SONIC_ANALYSIS must be on or off`。2026-12-11 起是部署层的许可：`on` 时由管理员开关（[运行时设置](./audio-analysis-contracts.md#运行时设置)），`off` 时 `sonic_status=deployment_off` | `compose.prod.yaml` 用 `${ROOMUSIC_SONIC_ANALYSIS:-on}` 传给 app。 `deploy/nas/compose.yaml` 的 app 环境使用同一默认值 | `.env.dev.example`、`.env.prod.example` 均有注释示例 |
| `ROOMUSIC_EMBED_PATH` | 空值默认 `/usr/local/bin/roomusic-embed`，非空值须为绝对路径，否则配置加载失败，提示 `ROOMUSIC_EMBED_PATH must be an absolute path` | `deploy/nas/compose.yaml` 的 app 环境中有注释示例。根目录生产 Compose 的 app 环境只传声音分析开关 | `.env.dev.example` 有注释示例 |

开发 Compose 仅启动数据库，开发后端从宿主机环境读取这两项。


本主题分成几份，章节编号沿用拆分前的：

| 文件 | 内容 |
|---|---|
| 本文件 | 环境与资产、声音向量分析 |
| [飞牛 fnOS 应用包](./deployment-fnos-contracts.md) | 飞牛 fnOS 应用包 |
| [CI 质量门禁](./ci-quality-gates.md) | CI 质量门禁、外部接口 mock 地址 |
