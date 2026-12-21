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
  `scripts/ffmpeg-pinned.sh` 取出按摘要固定的 ffmpeg 7.1.1，测试、CI 与推荐部署共用。详见[服务端渲染合同](./playback-render-contracts.md) §11。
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
  `ROOMUSIC_BACKUP_HOUR` 点后 `pg_dump -Fc`（带 `--exclude-table-data=public.scan_observations --exclude-table-data=public.scan_held_sources`：两表只在扫描期间有效，导出结构不导出数据，恢复后为空），成功后按保留规则清理（天数与份数两个上限，最新一份不删；规则存于备份目录，
  从未在网页保存时用 `ROOMUSIC_BACKUP_KEEP_DAYS` 天，见[备份管理](./backup-management-contracts.md)），另有手动、迁移前与恢复前备份；
  写临时文件经 `pg_restore --list` 校验后原子发布，advisory lock `ROOMBACK` 串行；不备份 `/data` 或音乐文件。
  停止使用 `stop` 或 `down`，目录数据保留；密码恢复用 `docker compose exec app /app/roomusic reset-password <用户名>`。内置库下命令行恢复要先 `docker compose stop app` 再 `docker compose run --rm app restore <文件>`，程序输出的恢复与报错提示不写部署相关命令（2026-12-12 起），只说“先停止 ROOMusic，再 `roomusic restore <文件>`”；Compose 的具体写法见 `deploy/production/README.md`。
  运维与恢复步骤见[部署说明](../../../deploy/production/README.md)。

- 生产 postgres 参数（2026-12-07；2026-12-12 起单容器由应用读取 `ROOMUSIC_PG_*` 直接以 `-c` 传给内置库，默认值与下同，日志写入应用日志）：外部库文件以 `ROOMUSIC_PG_SHARED_BUFFERS`（默认 `512MB`）、`ROOMUSIC_PG_WORK_MEM`（`16MB`）、`ROOMUSIC_PG_MAINTENANCE_WORK_MEM`（`256MB`）、`ROOMUSIC_PG_MAX_WAL_SIZE`（`2GB`）设容器环境变量 `PG_*`，入口脚本以 `-c` 传给 postgres，另固定 `wal_compression=lz4`、`shm_size: 256mb`。内置库另固定 `max_locks_per_transaction=512`（2026-12-20，`embedded.maxLocksPerTransaction`，与 `compose.test.yaml` 的 CI 测试库同值）：共享锁表槽位 = 本值 ×（`max_connections` 100 + `max_prepared_transactions` 0 + 自动清理、后台工作进程与 WAL 发送进程约 36 个份额）≈ 6.96 万。0125、0128、0134、0137、0139、0162 等旧迁移在同一迁移事务里逐个发行取 advisory 锁，从 v0.8.17 及更早版本直接升级需要“发行数 + 关系锁”个槽位；默认 64 约在 1 万发行处报 53200，512 约覆盖 6.5 万发行，超过 5 万发行的目标，余量约四成。PostgreSQL 18.7 实测：单事务连续取 advisory 锁，11 万个成功、12 万个报 53200（锁表能借用共享内存的空余部分，实际上限高于名义槽位，核算以名义槽位为准）。代价是共享内存比默认多约 24MB（`shared_buffers` 128MB 时 `shared_memory_size` 150MB → 174MB）。两容器外部库不改默认，`deploy/production/README.md` 提醒大库从旧版本升级前手动加该参数。两份配置均传入 `-c log_min_duration_statement=5s`，把耗时至少 5 秒的语句记录到 postgres 容器日志。`deploy/nas/compose.yaml` 写同样的默认值，`scripts/check-production-compose.sh` 校验默认值、覆盖值和两文件等价。只对更新了 compose 的部署生效；dev/test/smoke compose 不跟随。
- `ROOMUSIC_SCAN_WORKERS`：空值默认 4，整数 1–16；非整数或越界启动失败，固定错误 `ROOMUSIC_SCAN_WORKERS must be an integer between 1 and 16`。`config.Server.ScanWorkers` 经 app 的 `library.NewService(...).WithScanConcurrency(...)` 传给解析池与指纹规划；设为 1 串行读盘，数据库始终单写入者。生产 compose 使用 `${ROOMUSIC_SCAN_WORKERS:-4}`，`.env.prod.example` 提供注释示例，不要求配置者额外填写。
- `ROOMUSIC_AUDIO_ANALYSIS`：`on`（默认）/`off`，见[后台音频分析合同](./audio-analysis-contracts.md)。生产 compose 与两容器文件用 `${ROOMUSIC_AUDIO_ANALYSIS:-on}` 转发（2026-12-20 起，此前显式环境列表漏了它，设成 off 不生效），`deploy/nas/compose.yaml` 写 `"on"`，`.env.prod.example` 提供注释示例。
- `ROOMUSIC_AUDIO_ANALYSIS_WORKERS`（2026-12-09）：空值默认 1，整数 1–16；非整数或越界启动失败，固定错误 `ROOMUSIC_AUDIO_ANALYSIS_WORKERS must be an integer between 1 and 16`。2026-12-11 起它只是网页未设置时的回落值：`config.Server.AnalysisWorkers` 经 app 传给 `playback.NewAnalysisSettings`，`audio_analysis_settings.workers` 为空时生效，管理员在网页保存过一次后以数据库值为准（见[后台音频分析合同](./audio-analysis-contracts.md#运行时设置)）。生产 compose 使用 `${ROOMUSIC_AUDIO_ANALYSIS_WORKERS:-1}`，`deploy/nas/compose.yaml` 写 `"1"`，`.env.prod.example` 提供注释示例。

#### 飞牛 fnOS 应用包（2026-12-11；2026-12-12 起原生包）

- 源目录 `deploy/fnos/`，包名 `org.roomusic.app`，fpk 版本等于应用版本，x86、arm 各一包，`os_min_version=1.2.1200`（`TRIM_SYS_TIMEZONE` 从此版本起提供）。原生包不依赖 Docker：`config/privilege` 为 `run-as: package`（用户 `roomusic`），`config/resource` 只声明 data-share「ROOMusic」。授权目录由飞牛以 ACL 直接授予应用用户，无需挂载或重启；其上层目录（`/vol1`、`/vol1/1000`、`/vol1/@appshare` 均为 `d---------`）只给穿越权限，所以 `library.OpenMusicDirectory` 中间各级用 `O_PATH` 查找、只有末级 `O_RDONLY` 打开（逐级 `O_NOFOLLOW`），不能从 `/` 起逐级读打开。
- `app/`（安装后为 `TRIM_APPDEST`）：`bin/roomusic`、`bin/ffmpeg`、x86 的 `bin/fpcalc` 取自同版本发布镜像；arm 的 `bin/fpcalc` 与 `bin/roomusic-embed` 是包装脚本，只按 `$0` 找 `lib/fpcalc/`、`lib/embed/` 下的加载器与库（应用调子进程时环境只有 `LC_ALL=C`）；`pgsql/` 为 theseus-rs postgresql-binaries 18.7.0 gnu 版（RUNPATH `$ORIGIN/../lib`，固定 sha256 并验证来源证明，只留 initdb、postgres、pg_ctl、pg_dump、pg_restore、psql）；`locale/en_US.utf8` 由 Debian 12 `localedef` 生成，只供迁移时打开 musl 建的旧库（`LOCPATH`）；`postgres/pg_hba.conf` 复制自 `deploy/production/postgres/`。
- `cmd/common` 被每个生命周期脚本 source：设 `PATH`、`HOME=$TRIM_PKGHOME`、`umask 077`，导出全部 `ROOMUSIC_*`（数据、备份、密码文件沿用 Docker 版的 `${TRIM_PKGVAR}/{data,backups,secrets}`；内置库 `ROOMUSIC_PG_DATA_ROOT=${TRIM_PKGVAR}/pgdata`；socket `${TRIM_PKGVAR}/run`；`ROOMUSIC_BROWSE_ROOTS_FILE=${TRIM_PKGVAR}/browse_roots`；`ROOMUSIC_UPDATE_CHECK_DISABLED=true`）。
- `cmd/main start`：建目录、更新浏览根、38988 被占用时失败（只读 `/proc/net/tcp*`，不调用 docker）、需要时迁移、`setsid` 起守护循环 `cmd/run-roomusic`、pid 写 `${TRIM_PKGVAR}/roomusic.pid`、轮询存活端点 `/healthz` 至多 300 秒（应用先监听后迁移，能响应即返回 0，迁移在后台继续；进程退出或超时才失败）；失败把原因与 `app.log` 末尾写进 `TRIM_TEMP_LOGFILE` 后返回 1。守护循环不带参数运行 `roomusic`，非零退出 5 秒后重启，60 秒内连续 5 次失败停止，TERM 转发给应用；输出写 `${TRIM_PKGVAR}/app.log`，按 10 MB 轮转保留 5 份。`stop` 先 TERM 组长，组长已退出时 TERM 整组，60 秒后 KILL 整组，只把非僵尸进程算作残留。`status` 为 pid 存活且 `/healthz` 200 时 0，否则 3。
- 浏览根：`install_callback`、`config_callback`、`upgrade_callback` 与每次 start 把 `TRIM_DATA_SHARE_PATHS`（第一行）与 `TRIM_DATA_ACCESSIBLE_PATHS`（冒号分隔）规范化、去重、过滤系统目录后逐行写入 `browse_roots`（flock、临时文件改名）。未设置 `TRIM_DATA_ACCESSIBLE_PATHS` 时保留原授权（首次从 Docker 版留下的 `accessible_paths` 导入），显式为空即撤销。`config_callback` 不重启应用。重装后飞牛清空可访问文件列表（旧 ACL 可能残留，以飞牛显示的列表为准）。后端把这份列表当作唯一允许范围：浏览、登记、扫描、播放、写回都不出列表（ACL 拦不住 `/tmp`、`/var`、`/mnt` 这类人人可读的目录），见[音乐目录浏览合同](./library-folder-contracts.md) §3。
- 卸载：`wizard/uninstall` 的单选 `wizard_app_data`（`keep` 默认 / `delete`）；`uninstall_callback` 在 `delete` 时清空 `${TRIM_PKGVAR}` 的内容（目录本身属飞牛管理），删除失败不阻断卸载（v0.8.26 留下的 uid 70 旧库删不了）。共享文件夹不动。
- 从 Docker 版升级：旧容器由飞牛的 Docker 项目管理在升级时删除（fnOS 1.2.1202 真机确认），旧镜像留给用户手动删；应用用户没有 docker.sock 权限，生命周期脚本不调用 docker。start 发现 `pgdata/roomusic` 不存在而 `${TRIM_PKGVAR}/postgres/18/{roomusic,docker}` 存在时，以 `LOCPATH=$TRIM_APPDEST/locale` 运行 `roomusic migrate-legacy-db --from ${TRIM_PKGVAR}/postgres/18 --music-prefix /music=<共享目录>`：双锁；旧库属主不是当前用户（v0.8.26 两容器版为 uid 70）时报错，提示先装 v0.8.27；旧库在临时 socket 只读启动，`pg_dump -Fc --no-privileges` 到 `backups/roomusic-legacy-migration-*.dump`；新库按 builtin 规则 initdb 到 `roomusic.init`、单事务 `pg_restore`，在同一新库里把 `library_roots.path` 与 `upload_batches.root_path` 的 `/music` 前缀改为共享目录（标签写回开关、操作历史不动），停库后改名为 `roomusic`。任何一步失败删除半成品，旧库原样保留（装回 Docker 版可继续用）。
- 打包：`scripts/build-fnos-fpk.sh <版本> <x86|arm> <输出目录> [--nosign]`，程序取自 `FNOS_SOURCE_IMAGE`（默认 `ghcr.io/qlqqs/roomusic:<版本>`；签名包必须是带 `@sha256:` 摘要的镜像，否则在下载与调用 docker 之前失败），fnpack 1.3.4 固定 sha256；在 Debian 12（glibc 2.36）容器里以 nobody 自检 locale、initdb、PG 起停、pg_trgm、pg_dump/pg_restore、ffmpeg、fpcalc、embed（arm 用 QEMU）。changelog 取 `docs/releases/v<版本>.md` 中文部分，转成纯文本（标题→【】、列表→•，去掉加粗、代码标记和链接网址）后以真换行写入：飞牛应用中心不渲染 Markdown、只把换行转成 `<br/>`，fnpack 也不解析转义，字面 `\n` 会原样显示。签名读 `FNOS_DEVELOPER_KEY_FILE`、`FNOS_DEVELOPER_CRT_FILE`。CI 的 PG 主版本一致性检查覆盖脚本里的 `pg_version`。
- 发布：`.github/workflows/fnos.yml`（`workflow_call` 与 `workflow_dispatch`，输入 `tag`、`upload`、`image`）先校验标签格式，再以 `tag` 为 ref 检出、校验 Release 与更新说明，确定程序来源：`release.yml` 传入 merge 作业核对过平台的 GHCR 清单摘要 `ghcr.io/qlqqs/roomusic@sha256:…`，手动补打时留空则按标签解析一次摘要；两架构都以 `FNOS_SOURCE_IMAGE` 用同一摘要构建。`upload` 为真时用仓库 secret `FNOS_DEVELOPER_KEY`、`FNOS_DEVELOPER_CRT` 签名并 `gh release upload --clobber`；`release.yml` 只显式传这两个 secret，不用 `secrets: inherit`。持有私钥的构建作业里，arm 的 `setup-qemu-action` 用固定摘要的 `tonistiigi/binfmt` 镜像，不拉 `latest`。`release.yml` 在 Release 创建后调用，打包失败不影响镜像与 Release；可手动对已有 tag 补打。测试在 `scripts/tests/test_fnos_package.py`，CI 中与 shellcheck 同一作业运行。
- AirPlay 精确对时：应用用户绑不了 UDP 319/320，HomePod、Sonos Era 显示“精确对时不可用”；`docs/install-nas.md` 写明以 sysctl `net.ipv4.ip_unprivileged_port_start=319` 开启。

#### 声音向量分析

后端在 `backend/internal/platform/config/config.go` 读取下列变量。生产镜像自带分析程序与模型，实际运行取决于[启动自检](./audio-analysis-contracts.md#声音向量执行与启动检查)。

| 变量 | 后端默认值与校验 | Compose 文件 | 环境变量示例文件 |
| --- | --- | --- | --- |
| `ROOMUSIC_SONIC_ANALYSIS` | 空值默认 `on`，另可设 `off`。其他值导致配置加载失败，提示 `ROOMUSIC_SONIC_ANALYSIS must be on or off`。2026-12-11 起是部署层的许可：`on` 时由管理员开关（[运行时设置](./audio-analysis-contracts.md#运行时设置)），`off` 时 `sonic_status=deployment_off` | `compose.prod.yaml` 用 `${ROOMUSIC_SONIC_ANALYSIS:-on}` 传给 app。 `deploy/nas/compose.yaml` 的 app 环境使用同一默认值 | `.env.dev.example`、`.env.prod.example` 均有注释示例 |
| `ROOMUSIC_EMBED_PATH` | 空值默认 `/usr/local/bin/roomusic-embed`，非空值须为绝对路径，否则配置加载失败，提示 `ROOMUSIC_EMBED_PATH must be an absolute path` | `deploy/nas/compose.yaml` 的 app 环境中有注释示例。根目录生产 Compose 的 app 环境只传声音分析开关 | `.env.dev.example` 有注释示例 |

开发 Compose 仅启动数据库，开发后端从宿主机环境读取这两项。

### CI 质量门禁

- `.github/workflows/ci.yml` 在 Pull Request、推送到 `main` 和手动触发时运行，权限
  固定为 `contents: read`，同一分支的新运行会取消旧运行。
- 所有工作流的 `uses:` 固定到完整提交 SHA，并以 `# vX.Y.Z` 注明版本（2026-12-20）。`.github/dependabot.yml` 每周检查 github-actions、gomod（`backend/`）、npm（`frontend/`）、docker（`deploy/production`、`deploy/models`）与 docker-compose（根目录、`deploy/production`），同生态的小版本与补丁版本合成一个 PR；镜像大版本（如 PostgreSQL）不由它提。Go、Node 镜像和 `@types/node` 大版本要跟 `.mise.toml` 一起改，只在本机构建的 `roomusic-squeezelite` 在 Docker Hub 上查不到，都在配置里排除。钉死的 PostgreSQL 镜像还出现在 `scripts/pg-client-pinned.sh` 等处，Compose 的 PR 合入前要同步，CI 的一致性检查会拦住漏改。
- 工作流使用 `.mise.toml` 中的 Go `1.26.12` 和 Node.js `24.22.1`。后端门禁从
  `backend/` module 运行 `gofmt`、`go test -race`（覆盖普通 `go test`，不再单跑）、`go vet` 和 `go build`；
  前端作业使用 `frontend/package-lock.json` 依次执行 `npm ci`、lint、typecheck、`npm run test`
  （Vitest）与 `npm run build`，没有“入口缺失”分支。
- e2e 是独立的 3 片矩阵 job（`End-to-end (i/3)`）：`npx playwright install --with-deps chromium` 后运行
  `npm run test:e2e -- --shard=i/3`（对生产构建的浏览器冒烟、无障碍与响应式检查，失败时按分片上传报告）。
  配置检查 job（`Configuration checks`）逐个执行 `bash -n` 检查 `scripts/*.sh` 与 `deploy/production/*.sh`，校验开发、测试 Compose，运行
  `scripts/check-production-compose.sh`（假值、只解析不启动：必填中文提示、服务与端口、默认与自定义备份目录、无数据卷、无初始化服务及依赖、固定容器名参数、override 子网），
  检查 ffmpeg、Go 与 PostgreSQL 客户端主版本一致性（CI 不构建镜像），运行 `python3 scripts/tests/test_release_check.py`
  与 `git diff --check`。集成是 10 片矩阵 job（`PostgreSQL integration (i/10)`），各自以 `ROOMUSIC_TEST_SHARD=i/10` 运行
  `./scripts/test-integration.sh`（每个包时限 40 分钟，job 45 分钟）：脚本用 `go test -list` 列出匹配的顶层测试，按名字排序后轮流分片，
  每片独占一个 PostgreSQL；各测试本来就使用自己的 schema 或数据库，API 样本也只核对本测试产出的部分，所以分片不改变结果。该脚本先经 `scripts/ffmpeg-pinned.sh`、`scripts/fpcalc-pinned.sh` 取出固定版本的 ffmpeg 与 fpcalc（`ROOMUSIC_TEST_FFMPEG`、`ROOMUSIC_TEST_FPCALC`；取不到即失败，
  派生用例不得静默跳过），真实启动 PostgreSQL 18（一次性测试库关闭 `fsync`、`synchronous_commit` 与 `full_page_writes`）并运行 `TestPostgreSQL|TestFFmpeg`，结束时清理专用容器和数据卷。
  真实播放 job 运行 `./scripts/playback-e2e.sh`，同样经该脚本取得同一个 ffmpeg。
- **API 响应样本**：集成测试 `TestPostgreSQLAPIResponseSamples`（`backend/internal/app/api_samples_integration_test.go`）
  经真实 handler 走固定流程，把响应写成 `backend/internal/app/testdata/api-samples/` 下的 JSON 样本（只含状态码与响应体）：
  UUID 与时间戳规范化为固定值、请求 ID 固定、按键排序。默认**逐字比较**，不一致或目录里有本次没有产出的文件都失败；
  确认是有意的合同变更后用 `ROOMUSIC_UPDATE_API_SAMPLES=1 ./scripts/test-integration.sh` 重写（会删除多余文件），并同步前端
  decoder。样本由集成作业把关漂移，前端作业读取它们（`frontend/src/test/api-contract.test.ts`，Playwright 的受控响应也取自样本）。
  测试断言样本不含登记根目录的绝对路径、临时目录前缀、`password`、`roomusic_session`、会话令牌与测试密码；扫描素材是临时目录里的
  合成文件，不读取真实音乐。
- CI 不启动或依赖 Redis/Meilisearch，不读取生产 `.env.prod`，也不使用真实音乐目录。普通
  测试因未设置 `ROOMUSIC_TEST_DATABASE_URL` 而跳过时，不得被视为 PostgreSQL 集成门禁
  通过。


## 外部接口 mock 地址

所有环境均可设置 `ROOMUSIC_UPSTREAM_MOCK_URL`。值为带主机的 HTTP(S) 绝对基础地址，可带路径前缀，不能含凭据、查询或片段。
加载时检查协议、主机与有效端口，地址无效则启动失败。空值沿用官方外部源及 Tavily 的公网出站策略。
启用后启动日志以 WARN 记录 `sources.mock.enabled` 和目标地址。仅四个外部音乐源与 Tavily 增加这个主机与有效端口的放行项；
CAA 的重定向同时接受该目标，成员端点放行名单和网页抓取策略照常。运行方式见 [开发环境](../../../docs/development-environment.md#外部接口-mock)。
