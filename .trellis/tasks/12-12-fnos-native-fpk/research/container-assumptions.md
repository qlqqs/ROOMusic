# 代码中的容器环境假设盘点（2026-12-12，只读调研）

# ROOMusic 飞牛原生 fpk 运行：容器环境假设盘点

结论：Go 主程序里写死的路径大多能用环境变量改掉。真正挡路的有五处：
- 内置库套接字目录写死在 `/tmp/roomusic-postgres`，环境变量改不了；
- 进程意外退出、或在 root 身份下运行时，数据库进程的处理方式默认了"在容器里"；
- 目录浏览在宿主机上会把 `/vol1` 整卷挡掉；
- 换用 glibc 版 PG 后，原来 musl 版初始化的库存在排序规则不一致的风险；
- fnOS 的打包脚本全部基于 docker。

---

## 1. 写死的路径与可覆盖的环境变量

### 1.1 Go 代码中写死、环境变量改不了的

| 位置 | 内容 | 说明 |
|---|---|---|
| `backend/internal/platform/config/embedded.go:11` | `EmbeddedSocketDirectory = "/tmp/roomusic-postgres"` | 是常量，没有环境变量。三处在用：`DatabaseURL()` 里的 `host=`（`config.go:237`）、`embedded.go:48` 用 `privateDirectory` 创建该目录（0700）、`process.go:120` 给 `postgres -c unix_socket_directories=` 传参 |
| `backend/internal/library/roots.go:28` | 系统目录黑名单 `/proc /sys /dev /etc /usr /bin /sbin /lib* /boot /run /app` | 不能登记为曲库。`/app` 只在容器里有意义。名单里没有 `/var /tmp /root /opt /home /srv /mnt`，而 `deploy/fnos/cmd/render-compose:23` 的过滤名单比它宽 |
| `backend/internal/insights/service.go:87-89` | 读 `/.dockerenv`、`/run/.containerenv` | 见第 5 节 |
| `backend/internal/library/folders.go:55` | 读 `/proc/self/mountinfo` | 见 4.9 节 |

### 1.2 有默认值、可用环境变量覆盖的

位置在 `backend/internal/platform/config/`。

| 变量 | 默认值 | 位置 |
|---|---|---|
| `ROOMUSIC_DATA_DIR` | `./data`（相对路径） | `config.go:60-66`、`backup.go:28-31` |
| `ROOMUSIC_BACKUP_DIR` | `$DATA_DIR/backups`；显式设成空值会报错；默认目录只在非生产环境自动创建 | `backup.go:32-39,60` |
| `ROOMUSIC_DEPLOY_DIR` | 空 | `config.go:125` |
| `ROOMUSIC_DB_PASSWORD_FILE` | `/run/secrets/postgres_password` | `embedded.go:28-30` |
| `ROOMUSIC_PG_DATA_ROOT` | `/var/lib/postgresql/18` | `embedded.go:46` |
| `ROOMUSIC_PG_HBA_FILE` | `/app/postgres/pg_hba.conf` | `embedded.go:49` |
| `ROOMUSIC_PG_BIN_DIR` | 空，即走 PATH（镜像里由 `ENV PATH=/usr/libexec/postgresql18`，见 Dockerfile:123）；必须是绝对路径 | `embedded.go:32-38`，备份也用它（`backup.go:56`） |
| `ROOMUSIC_PG_SHARED_BUFFERS` / `WORK_MEM` / `MAINTENANCE_WORK_MEM` / `MAX_WAL_SIZE` | 512MB / 16MB / 256MB / 2GB | `embedded.go:50-53` |
| `ROOMUSIC_FFMPEG_PATH`、`ROOMUSIC_FPCALC_PATH` | 空，即走 PATH；必须是绝对路径 | `config.go:86-93` |
| `ROOMUSIC_EMBED_PATH` | `/usr/local/bin/roomusic-embed` | `config.go:102-108` |
| `ROOMUSIC_HTTP_ADDR` | `:8080` | `config.go:223-228` |
| `ROOMUSIC_TIMEZONE` | `Asia/Shanghai`；tzdata 已编进二进制（`backup/tzdata.go`） | `backup.go:48-55` |
| `ROOMUSIC_DATABASE_URL` | 空，即使用内置库 | `embedded.go:24-26` |

其余几个开关：`ROOMUSIC_SONIC_ANALYSIS`、`ROOMUSIC_AUDIO_ANALYSIS`、`ROOMUSIC_UPDATE_CHECK_DISABLED`、`ROOMUSIC_INSIGHTS_*`、`ROOMUSIC_SCAN_WORKERS`、`ROOMUSIC_AUDIO_ANALYSIS_WORKERS`。

`ROOMUSIC_MEDIA_CACHE_MAX_MIB` 仍写在 compose 里，但 Go 已不再读取。

### 1.3 Dockerfile 和 compose 里写死的路径

`deploy/production/Dockerfile`：
- 第 130 行：建 `/app/postgres /data /backups`，`/backups` 设为 0700。
- 第 131-133 行：`/app/entrypoint`、`/app/postgres/pg_hba.conf`（0444，内容只有 `local all all scram-sha-256`）、`/app/roomusic`。
- 第 136 行：`/usr/local/bin/ffmpeg`，静态构建。
- 第 79 行：arm64 上 `/usr/local/bin/fpcalc` 是包装脚本，**写死** `/opt/fpcalc/lib/ld-linux-aarch64.so.1 … /opt/fpcalc/fpcalc`。x86 上是静态二进制。
- 第 117 行：`/usr/local/bin/roomusic-embed` 包装脚本**写死** `d=/opt/roomusic-embed`，经自带的 Debian glibc 加载器启动，并带 `--model`、`--heads` 参数。
- 第 155 行：`/etc/passwd` 改成指向 `/tmp/roomusic-passwd` 的符号链接。

`deploy/fnos/app/docker/docker-compose.yaml.tpl:26-46` 把这些挂载点接起来：`/deploy`、`/data`、`/backups`、`/run/secrets`、`/music` 和 `/var/lib/postgresql`，分别映射到 `${TRIM_APPDEST}/docker` 与 `${TRIM_PKGVAR}/{data,secrets,backups,postgres}`。

### 1.4 为什么要把 `/etc/passwd` 链到 `/tmp/roomusic-passwd`

- `initdb` 和 `postgres` 启动时都要用 `getpwuid()` 查当前有效 uid。查不到就报 "could not look up effective user ID … user does not exist" 并退出。
- 容器里 PUID 可以是任意值（1026、568 等），镜像的 passwd 里没有对应条目。根文件系统又是只读的（`read_only: true`），只有 `/tmp` 是 tmpfs。所以把 `/etc/passwd` 指到 `/tmp`，由入口脚本每次启动重新生成（entrypoint 第 16-24 行）：复制 `/etc/passwd.image`，缺这个 uid 就追加 `roomusic-user:x:PUID:PGID::/data:/sbin/nologin`。
- spec 里也写明这是"供任意 PUID 的 `initdb` 查用户"（`.trellis/spec/backend/deployment-environment-contracts.md:50`）。
- **原生环境不需要这一步**：fnOS 应用用户本来就在宿主机 passwd 里。上线前需确认它是 files 源、`getpwuid` 能查到。

---

## 2. 内置 Postgres（`backend/internal/platform/postgres/embedded/`）

**运行身份**（`process.go:21-38`）
- `os.Geteuid() != 0` 时返回 nil，即 PG 和主程序同 uid，不切换身份。
- 只有 euid 为 0 时才 `user.Lookup("postgres")`，再用 `SysProcAttr.Credential` 以该用户运行 initdb 和 postgres（`process.go:99,124`）。同时会 chown 数据目录和套接字目录（`privateDirectory`，`process.go:40-51`），并 chown 密码管道（`process.go:91-95`）。
- **非 root 时**：PG 直接以应用用户运行，这正是原生想要的。fnOS 容器版现在就是这样：entrypoint 第 76-77 行用 su-exec 降权到 `TRIM_UID`，PG 与应用同 uid。
- **以 root 运行的情况**：例如管理员 ssh 登录后以 root 执行 `roomusic backup`、`restore` 或 `reset-password`。宿主机上可能没有 `postgres` 用户，这时直接报错；也可能有一个属于别的软件的 `postgres` 用户，这时会把数据和套接字目录 chown 给它，并以 root 身份生成锁文件和密码文件，之后应用用户就打不开了。**原生必须处理。**

**套接字**
- 位置是 `/tmp/roomusic-postgres`（常量），`listen_addresses=` 为空，即只走 Unix 套接字（`process.go:120`）。
- 宿主机的 `/tmp` 是全机共享的，有三个问题：
  - 目录可能被其他 uid 抢先创建；`process.go:44` 的 Chmod 会因 EPERM 失败。
  - 同机多实例会冲突。
  - 可能被 tmp 清理机制删掉。
- 原生需要把它做成可配置，或放进实例私有目录。注意套接字路径加上 `.s.PGSQL.5432` 总长要小于 108 字节。

**pg_hba**：`-c hba_file=$ROOMUSIC_PG_HBA_FILE`（`process.go:121`），文件必须对运行用户可读。

**密码文件**（`storage.go:189-219` 的 `ensurePassword`）
- 用 `CreateTemp(filepath.Dir(path))` 原子写入 32 字节随机十六进制，权限 0600。
- **不会创建上级目录**，所以 `secrets/` 目录必须事先存在。
- 已有库但缺密码文件时拒绝启动，提示文案里写的是 `secrets/postgres_password`。

**数据目录布局**（`storage.go:157-187`）
- 结构是 `$DATA_ROOT/roomusic.lock` 和 `$DATA_ROOT/roomusic/`。新建时先 initdb 到 `roomusic.init/`，再改名为 `roomusic/`（`embedded.go:53-66`）。
- `lockDataRoot`（`storage.go:142-155`）直接 `OpenFile($DATA_ROOT/roomusic.lock)`，**不会 MkdirAll**。容器里靠 entrypoint 第 71 行 `mkdir -p "$data_root"`，原生必须由 Go 或 fpk 脚本建好。
- initdb 参数为 `--locale=en_US.utf8`（`process.go:97`）。在 Alpine/musl 上这个 locale 总是可用；在 Debian glibc 宿主机上**若没有生成该 locale，initdb 会失败**。

**旧版两容器数据目录接管**（`storage.go:158-185`）
- `roomusic/` 不存在、而 `docker/` 非空且没有 `postmaster.pid` 时，原子改名接管。
- 有 `postmaster.pid` 时拒绝启动，提示"请先 docker compose down"（第 178 行）。
- entrypoint 第 35-38 行有一份同样文案的检查。

**拿不到锁时**（`embedded.go:23-29`）：如果当前套接字能连上，就直接使用正在运行的库（对应 `docker compose exec` 的场景）。

**生命周期**（`embedded.go:71-99`）
- PG 用 `Setpgid` 起在独立进程组。
- PG 意外退出时，函数返回 1，靠容器 restart 策略重新拉起。
- 正常退出时发 SIGINT 并等待。
- **原生风险**：主进程如果被 SIGKILL，PG 不会跟着死（容器里 PID 1 一死整个容器清空），会留下孤儿 postmaster 占着数据目录。目前没有 Pdeathsig，也没有孤儿清理逻辑。

**排序规则（collation）风险**
- 现有库都是 musl 版 PG 初始化的：Alpine 的 postgresql18，以及 v0.8.26 用的 `postgres:18.1-alpine`。
- 如果原生改用 glibc 版 PG 打开同一数据目录，`en_US.utf8` 的排序结果会变，文本索引可能与实际排序不一致。
- 需要在打包 musl 版 PG（连同其加载器）与迁移时 REINDEX / 整库导出导入之间二选一。

---

## 3. entrypoint 做了什么，原生由谁接手

对照 `deploy/production/entrypoint` 逐段：

| 行 | 作用 | 原生如何处理 |
|---|---|---|
| 4-15 | 推导 PUID/PGID；root 启动时默认 0 | 不需要，fnOS 已以应用用户运行 |
| 16-24 | 生成 `/tmp/roomusic-passwd` | 不需要（见 1.4） |
| 26-28 | 非 root 时直接 exec 主程序 | 原生就走这条路径 |
| 30-40 | 旧 `docker/postmaster.pid` 检查 | Go 里已有（`storage.go:177`），可删 |
| 42-62 | `/run/secrets`、`/data`、`/backups` 改属主并设 0700；`find … chown`；密码文件改属主并设 0600 | fpk 脚本以应用用户 `mkdir -m 0700` 创建 data、backups、secrets、postgres 各目录。从 Docker 版 fpk 迁移时文件已归 `TRIM_UID` 所有，无需 chown |
| 64-74 | `mkdir -p $data_root`；把 `/var/lib/postgresql` 下文件改属主给数据库用户 | **需要移到 Go**（`lockDataRoot` 前 `MkdirAll`）或 fpk 脚本 |
| 76-79 | su-exec 降权 | 不需要。但需要在 CLI 层面防止以 root 执行（见第 2 节） |

另外两件事原本由容器承担，原生必须另行实现：
- **进程守护与重启**：PG 崩溃后应用以退出码 1 退出、依赖 `restart: unless-stopped` 拉起。
- **健康检查**：Dockerfile:158-159 和 compose 的 `wget /readyz`。

---

## 4. 依赖部署方式的功能

### 4.1 `ROOMUSIC_DEPLOY_DIR`

**不解析 compose**，只有两个用途：
1. 作为曲库保留路径。`config.go:55-57` 的 `ReservedLibraryPaths()` 返回 data、backup、deploy 三个目录，与它们重叠的路径不能登记为曲库。
2. 作为管家诊断工具 `list_files`/`read_file` 可读的根目录之一。见 `diagnostics/access.go:76-96`、`stewardtools/files.go:28,34`。它会拒绝读取 deploy 目录下的 `secrets postgres data backups` 子目录（`access.go:16`），也拒绝读取 deploy 目录里的硬链接文件（`access.go:159`）。

原生可以指向安装目录，或干脆留空。

### 4.2 备份与恢复

- **网页恢复后的重启是进程内完成的**：`cmd/roomusic/main.go:141-144` 设置 restart 标志，`79-86` 在 `withDatabase` 返回（PG 已停）后 `syscall.Exec(os.Executable())`。**不依赖容器重启**，原生可直接用。
- 恢复连接等待逻辑：`backup/restore.go:185` 的注释说明进程内重启跳过了容器入口，所以这里自己等待数据库就绪。
- **调用 pg 工具时环境是"完整的、不合并父进程"的**：`backup/pgtools.go:19,44` 只传 `PGAPPNAME`、`PGCONNECT_TIMEOUT`、`LC_ALL`、`PGPASSWORD`（`pgtools.go:133-141`）。原生自带的 `pg_dump`/`pg_restore` **拿不到 `LD_LIBRARY_PATH`**，必须用 rpath（`$ORIGIN`）或静态链接，或改代码透传。
- 内置库模式下 PG 子进程继承父进程环境（`process.go` 没有设置 Env），不受此影响。
- 工具查找（`pgtools.go:35-41,144-149`）：设置了 `PG_BIN_DIR` 就用绝对路径，否则在父进程的 PATH 里 LookPath。

**错误提示和 CLI 输出里写死了 docker compose**，原生需要换成 fpk 的操作说明：

| 位置 | 内容 |
|---|---|
| `backup/pending_restore.go:182-184` | 恢复受阻时提示的命令 |
| `backup/restore.go:62` | 连接占用提示 "docker compose stop app" |
| `cmd/roomusic/restore_command.go:70,86,88` | 恢复完成和失败后的提示 |
| `platform/postgres/migrate_rollback.go:234` | 迁移无法回退时的恢复命令 |
| `embedded/storage.go:13,51` | 数据库占用、旧容器占用目录 |

### 4.3 自更新与新版本检查

- 没有自更新，只有版本检查：`updatecheck/service.go:35-39` 请求 GitHub API。
- fnOS 模板里 `ROOMUSIC_UPDATE_CHECK_DISABLED: "true"`（tpl 第 14 行），`app.go:495` 据此不启动检查。用环境变量就能保持现状。

### 4.4 诊断信息

- `diagnostics/environment.go:67-93`（管家工具 `get_runtime_environment`）：输出 `ROOMUSIC_*`、`TZ`、`PUID`、`PGID`、mountinfo、uid/gid/CapEff。不判断"是否容器"。原生下 `PUID`/`PGID` 不存在，只是少两项。
- `app/diagnostics_features.go:70-81,114-121` 的运行时摘要里只有 `ffmpeg_path_custom`/`fpcalc_path_custom`，同样没有容器判断。

### 4.5 健康检查

`/healthz`、`/readyz` 在 `app.go:342,514`。原生 `cmd/main status` 当前是 `docker inspect`（`deploy/fnos/cmd/main:6`），需要改成检查 pid 或访问 `/readyz`。

### 4.6 `ROOMUSIC_SONIC_ANALYSIS`、ffmpeg、fpcalc、embed

- 都可以用环境变量配置（见 1.2）。sonic 开关为 `off` 时直接跳过（`app/analysis.go:36`）。
- **子进程环境只有 `LC_ALL=C`**：`render/ffmpeg/process.go:83`、`fingerprint/fingerprint.go:118`、`analysis/analysis.go:183,374`。所以 embed 和 arm64 fpcalc 的包装脚本**不能依赖 PATH 或 LD_LIBRARY_PATH**，必须在安装时把绝对路径写死进去，或用 `$0` 推导自身所在目录。
- 自检失败只会降级为"不可用"，不影响启动。
- 自检用的临时文件走 `os.TempDir()`：`render/ffmpeg/selftest.go:73`、`dspsettings/httpapi/ir.go:82`、`irload/loader.go:229`。宿主机 `/tmp` 可用。

### 4.7 AirPlay/PTP 端口 319/320

- `ptp/network.go:34,50,54` 监听 `udp4` 319/320。
- `ptp/capability_linux.go:10-27` 只把**已在 permitted 集合里**的 `CAP_NET_BIND_SERVICE` 提升到 effective。容器靠的是 Dockerfile:50-53,134-135 对二进制执行 `setcap cap_net_bind_service=+p`，加上 compose 的 `cap_add NET_BIND_SERVICE`。
- 拿不到权限时（`ptp/service.go:53,82-85`）会降级：兼容设备改用 NTP，必须 PTP 的设备显示"精确对时不可用"。
- **原生情况**：应用用户不是 root，fpk 脚本以 `run-as: package` 身份运行，通常无法 setcap；安装目录如果在 nosuid 挂载上，文件 capability 也不生效。可选方案是 root 安装钩子或系统级 sysctl `ip_unprivileged_port_start`；做不到就接受降级。

### 4.8 曲库路径校验：`library/roots.go`

- 第 28 行的系统目录列表见 1.1。
- **`permits` 是双向检查**（第 71-73 行）：路径不能在保留目录里面，保留目录也不能在路径里面。也就是说，**保留目录的任何上级目录都不能登记、不能浏览**；`folders_test.go:220-222` 专门断言了"拒绝浏览保留目录的上级"。
- 原生环境下，如果数据目录放在 `/vol1/@appdata/…` 或备份目录放在 `/vol1/…`，那么 `/vol1` 在根列表里会被隐藏，也进不去。用户就无法从界面走到 `/vol1/1000/Music`。**这必须改。**
- 如果 `TRIM_PKGVAR` 在系统盘（例如 `/var/apps/...`）则不受影响；飞牛的 `@appdata` 布局需要真机确认（调研笔记 `.trellis/tasks/12-08-fnos-fpk/research/fnos-docker-fpk.md`）。

### 4.9 目录浏览首层：`library/folders.go` 的 `ListFolders`

- 第 41-63 行：请求 `/` 时读 `/proc/self/mountinfo`，再用 `mountedTopDirectories`（135-157 行）算出"有真实挂载的顶层目录名"。
- 排除的情况：伪文件系统，包括 proc、tmpfs、cgroup、**overlay** 等；挂载点本身就是 `/` 的。
- 第 120 行：只显示同时满足"`boundary.permits` 通过"且"在 mounted 集合里"的条目。
- 在容器里，这样恰好只剩用户挂载的 `/music` 和授权目录。
- **在宿主机上不会列出整个根目录**，但会列出所有有独立挂载的顶层目录。例如 `vol1`、`vol2`，以及可能出现的 `mnt`、`media`、`home`、`var`（若 `/var/...` 是独立分区）、`srv`、`tmp`（若不是 tmpfs）。`boot`、`run`、`dev` 被系统列表挡住。
- 结合 4.8，最可能出现的是 `/vol1` 被隐藏，同时 `/var` 之类的目录被显示。
- 应用用户读不了的目录会报 `FolderPermissionError`（第 110 行），前端提示文案是"在 .env 中修改 PUID、PGID"（`frontend/src/features/library/messages.ts:40-41,368,416-417,739`），不适合原生。

### 4.10 其他依赖 root/uid 的地方

以下都只是以 root 运行时才生效的分支，非 root 时无害：
- `library/scans.go:447-470`：以 root 运行时提示 root_squash / PUID。
- `library/upload/filesystem.go:53`：仅 root 时继承属主。
- `tagwriteback/filesystem.go:115`：Chown。

### 4.11 从 Docker 版 fpk 升级到原生的数据迁移

- `library_roots.path` 存的是绝对路径（`migrations/0002_core_slice.sql:22`）。
- 用户在 Docker 版登记的根目录是**容器内路径 `/music/...`**（共享目录挂在 `/music`）；授权目录是原路径挂载，不受影响。
- 原生后 `/music` 不存在，需要把它重写为 `TRIM_DATA_SHARE_PATHS`。目前只有手动"改路径"操作（`library/root_operations.go:303`），且会关闭标签回写。

---

## 5. 检测"是否在容器里"的代码

只有一处：`backend/internal/insights/service.go:87-89`。它检查 `/.dockerenv` 和 `/run/.containerenv`，结果作为 `container` 字段上报（`service.go:156`、`insights/schema/payload.go:34`）。原生下会如实变成 false。

没有任何 cgroup 检测。`folders.go:145` 里出现的 `cgroup` 只是文件系统类型过滤，不是容器检测。

---

## 6. 测试与 CI 中的关键依赖

**Go 测试**
- `platform/config/sonic_test.go:13`：断言 embed 默认路径是 `/usr/local/bin/roomusic-embed`。
- `postgres/embedded/storage_test.go`：断言 `docker/` 接管和"旧的 postgres 容器"文案。没有任何测试真正跑 initdb/postgres，内置库运行时只在 Docker 部署测试里覆盖。
- `library/roots_test.go:10-60`、`library/folders_test.go:148-229`：系统目录、保留目录上级、mountinfo 过滤。
- `backup/pgtools_test.go:40`：套接字形式的 URL 固件。
- 多处测试按 `os.Geteuid()==0` 分支（folders、upload、backup retention/deletion 等）。
- 集成测试的 pg 工具来自 `scripts/pg-client-pinned.sh`：一个 `docker run` 的包装，用 `-e PGPASSWORD` 透传，用的是 Alpine 镜像的 PG。

**脚本与 CI**
- `scripts/check-production-compose.sh:168-190`：渲染飞牛 compose 模板，与 `compose.prod.yaml` 逐字段对比。由 `ci.yml:149` 调用。
- `scripts/tests/test_fnos_package.py`：render-compose 路径过滤（93-110 行）、upgrade_callback 的 docker stop/rm（246-260 行）、包内只含 app 镜像（332 行起）。由 `ci.yml:176` 调用。
- `scripts/tests/test_production_deployment.py:316-503`：在 Docker 中覆盖内置库的 PUID 1000、接管 fnOS 0.8.26 库、网页恢复后重启、崩溃恢复、密码复用等。
- `scripts/build-fnos-fpk.sh:26-30,89-90`：`docker pull`/`docker save` 生成 `images.tar`，改写 compose 模板。
- `.github/workflows/fnos.yml` 以及 `release.yml:329` 的 fnos 作业。
- `deploy/fnos/config/resource` 声明 `docker-project`、`preload_images`。
- `ci.yml:169`：PG 版本一致性检查，读取 `pg-client-pinned.sh` 里的镜像字符串。

---

## 原生运行必须改的点（按必要性排序）

1. **fnOS 包结构整体从 docker 改为原生**：
   - `config/resource` 去掉 docker-project；`cmd/main` 改为真正的 start/stop/status（pid 文件、SIGTERM 后等待约 60s、status 访问 `/readyz`）。
   - 删除 `render-compose` 和 compose 模板；`upgrade_callback` 里的 docker 逻辑改为"停旧容器并迁移"。
   - 重写 `build-fnos-fpk.sh`（放入二进制、PG、ffmpeg、fpcalc、embed，不再 docker save）、`test_fnos_package.py`、`check-production-compose.sh` 中的飞牛部分。
2. **套接字目录可配置**：`config/embedded.go:11` 的常量会被 `DatabaseURL()`、`embedded.go:48`、`process.go:120` 共用，宿主机 `/tmp` 下有冲突和权限风险。应改为环境变量（例如放到 `TRIM_PKGVAR` 下），并注意 108 字节的长度上限。
3. **进程守护和孤儿 PG**：
   - 原来依赖 restart 策略：PG 意外退出时应用返回 1（`embedded.go:90-97`）。
   - 主进程被 SIGKILL 后 PG 成为孤儿。需要加 Pdeathsig（注意要 LockOSThread），或启动时识别并清理残留 postmaster；同时需要一个外层守护或重启循环。
4. **目录浏览和登记边界**（`library/roots.go:28,71-73`、`library/folders.go:54-58,120`）：
   - 保留目录的上级不可浏览，原生下数据目录在 `/volN` 内时会把整卷隐藏。
   - 系统黑名单缺 `/var /tmp /root /opt /home /srv` 和安装目录，宿主机根列表会多出这些目录。
   - 前端的 PUID/.env/Compose 提示文案也要改。
5. **排序规则一致性**：现有库由 musl 版 PG 初始化。原生要么打包 musl 版 PG（带加载器，与 fpcalc/embed 的做法一样），要么迁移时 REINDEX 或导出导入。同时 initdb 的 `--locale=en_US.utf8`（`process.go:97`）在 glibc 宿主机上要求该 locale 已存在。
6. **防止以 root 执行 CLI**：`process.go:21-38` 在 root 下会 `user.Lookup("postgres")` 并改属主，原生应拒绝或改为降权到数据目录属主。
7. **`lockDataRoot` 前要 `MkdirAll` 数据根目录**（`storage.go:143`）；密码文件的上级目录也要预先创建（`storage.go:204`）。这原本由 entrypoint 第 71 行负责。
8. **自带的 PG 工具必须不依赖环境变量就能运行**：`pg_dump`/`pg_restore` 的环境是精简过的（`backup/pgtools.go:44,133-141`），要用 rpath 或静态链接；initdb 还要能按相对路径找到 share 目录。
9. **embed 和 arm64 fpcalc 的包装脚本**去掉写死的 `/opt/...`（Dockerfile:79,117）；子进程环境只有 `LC_ALL=C`，所以要在安装时写入绝对路径，或用 `$0` 推导目录。
10. **从 Docker 版 fpk 迁移**：
    - 把 `library_roots` 里的 `/music` 前缀改写为 `TRIM_DATA_SHARE_PATHS`。
    - 数据目录沿用 `${TRIM_PKGVAR}/postgres/18/roomusic`，属主已是 `TRIM_UID`。
    - 升级时先停止并删除 `roomusic-fnos-app` 容器，避免两边同时持有数据目录。
11. **把 docker compose 字样换成原生操作说明**：`pending_restore.go:182-184`、`restore.go:62`、`restore_command.go:70,86,88`、`migrate_rollback.go:234`、`storage.go:13,51`（可以按部署方式切换文案）。
12. **PTP 低端口**：要么在安装时（需 root）setcap，要么设系统 sysctl，要么接受降级为 NTP。代码本身已经能降级，不需要改。

## 只靠环境变量就能解决的点

fpk 启动脚本统一导出以下变量：

| 变量 | 取值 |
|---|---|
| `ROOMUSIC_ENV` | `production` |
| `ROOMUSIC_HTTP_ADDR` | `0.0.0.0:38988` |
| `ROOMUSIC_DATA_DIR` | `${TRIM_PKGVAR}/data` |
| `ROOMUSIC_BACKUP_DIR` | `${TRIM_PKGVAR}/backups` |
| `ROOMUSIC_DB_PASSWORD_FILE` | `${TRIM_PKGVAR}/secrets/postgres_password` |
| `ROOMUSIC_PG_DATA_ROOT` | `${TRIM_PKGVAR}/postgres/18`（可原地接管 Docker 版数据） |
| `ROOMUSIC_PG_HBA_FILE` | `${TRIM_APPDEST}/postgres/pg_hba.conf` |
| `ROOMUSIC_PG_BIN_DIR` | 安装目录下 PG 的 bin，PG 服务和备份共用 |
| `ROOMUSIC_PG_SHARED_BUFFERS` 等 | 同现值 |
| `ROOMUSIC_FFMPEG_PATH`、`ROOMUSIC_FPCALC_PATH`、`ROOMUSIC_EMBED_PATH` | 安装目录内的绝对路径 |
| `ROOMUSIC_SONIC_ANALYSIS` | `on` 或 `off` |
| `ROOMUSIC_TIMEZONE` | `${TRIM_SYS_TIMEZONE}` |
| `ROOMUSIC_UPDATE_CHECK_DISABLED` | `true` |
| `ROOMUSIC_DEPLOY_DIR` | 留空或指向安装目录（只影响诊断可读范围和曲库保留路径） |
| `ROOMUSIC_SCAN_WORKERS`、`ROOMUSIC_AUDIO_ANALYSIS_WORKERS`、`ROOMUSIC_INSIGHTS_*`、`ROOMUSIC_ALLOWED_ORIGINS`、`ROOMUSIC_LAN_URL` | 与现在相同 |

此外：
- 网页恢复后的重启、insights 上报的 `container` 字段、诊断里的环境与挂载输出，都不需要改代码。
- `/etc/passwd` 的符号链接和 su-exec 降权在原生下都不再需要。