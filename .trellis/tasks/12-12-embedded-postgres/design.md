# 设计：数据库内置进 app 镜像

依据：`prd.md` 已定事项；`.trellis/spec/backend/deployment-environment-contracts.md`、`backup-management-contracts.md`；`.trellis/tasks/12-08-fnos-fpk/research/fnos-docker-fpk.md`。

## 1. 两种运行方式

| | 外部库（现状，保留） | 内置库（新增，新安装默认） |
|---|---|---|
| 判定 | 设置了 `ROOMUSIC_DATABASE_URL` | 未设置 `ROOMUSIC_DATABASE_URL` |
| 数据库进程 | 独立 postgres 容器 | app 进程的子进程 |
| 连接 | 原 URL + 密码文件 | 程序拼出的 Unix 套接字 URL + 同一个密码文件 |
| 使用者 | 老 Compose 实例、开发、测试、冒烟 | 新 Compose 安装、NAS 单文件、飞牛 fpk |

判定只看这一个变量，不做自动探测。两种方式之后的业务代码完全相同（同一个 `*sql.DB`、同一套迁移、备份、管家只读账号）。

## 2. 数据目录沿用旧布局

Compose 仍挂 `./postgres:/var/lib/postgresql`、`./secrets:/run/secrets`。官方 postgres 18 镜像的数据在 `18/docker`，内置库自己的目录是 `18/roomusic`，启动时按第 5 节决定接管、新建或直接使用。

效果：老实例换单容器时，只换 compose 文件，数据目录和密码文件原样沿用，不需要备份恢复；飞牛 v0.8.26 升级时同理，`${TRIM_PKGVAR}/postgres` 原地接管，不需要 Docker 调用权限，也不导出导入。

数据库程序用 Alpine 3.23 的 `postgresql18`、`postgresql18-contrib`（迁移用到 `pg_trgm`），与现有 `postgresql18-client` 同源。官方镜像同样基于 Alpine 3.23（musl），磁盘格式只随主版本变化；编译参数不一致时 Postgres 会在启动时读 `pg_control` 拒绝启动，不会静默损坏。接管兼容性由第 8 节的接管测试实测。不以官方 postgres 镜像为基础镜像：它声明了 `VOLUME`，外部库模式下会产生匿名卷，违反部署合同。

## 3. 运行身份

现状：app 默认 root（`PUID=0`），`cap_drop: ALL`；Postgres 拒绝以 root 运行，数据目录必须归运行用户、权限 0700。

新增镜像入口脚本 `/app/entrypoint`（同一个容器内，不是初始化容器）：

1. 当前不是 root（老 compose 写了 `user:`、开发测试）：直接 `exec /app/roomusic "$@"`，行为与现在一致。
2. 当前是 root（单容器 compose 不写 `user:`，用 `PUID`/`PGID` 环境变量，默认 0）：
   - 只在内置库模式下：密码文件缺失且 PGDATA 为空时生成 32 字节随机十六进制密码；PGDATA 非空而密码文件缺失时停止并提示（沿用现 postgres 入口的规则与中文提示）。
   - 对齐 `secrets`、`data`、`backups` 的属主与权限（沿用现 postgres 入口逻辑，失败只提示）。
   - 内置库模式下把 PGDATA 属主对齐为数据库运行用户：`PUID≠0` 时为 `PUID:PGID`，`PUID=0` 时为镜像内 `postgres`（uid 70，与官方镜像一致，所以接管 root 部署的旧目录时不用改属主）。
   - `PUID≠0` 时用 `su-exec PUID:PGID` 降权后 exec 主程序；`PUID=0` 时直接 exec。

主程序启动数据库子进程：自身非 root 时以自身身份运行；自身是 root 时以 uid/gid 70 运行（`SysProcAttr.Credential`，需要 `SETUID`、`SETGID` 能力）。

单容器 compose 的 `cap_add`：`CHOWN, DAC_OVERRIDE, FOWNER, KILL, SETUID, SETGID, NET_BIND_SERVICE`（`FOWNER` 用于 chmod 非自有目录，`KILL` 用于 root 主程序停止 uid 70 的数据库进程；实施时以最小集合实测确定），保留 `no-new-privileges`（只影响 exec 提权，不影响已有能力下的 setuid 调用）。`shm_size: 256mb`、`stop_grace_period: 60s` 从 postgres 服务移到 app。

任意 PUID 时 `initdb` 需要按 uid 查到 passwd 项，而根目录只读：镜像里 `/etc/passwd` 是指向 `/tmp/roomusic-passwd` 的符号链接（原文件存为 `/etc/passwd.image`），入口脚本每次启动生成该文件，目标 uid 缺项时追加一行。

主程序文件能力 `cap_net_bind_service=p` 与降权后的 AirPlay 对时行为保持现状（12-09 实测结论），不在本任务改动。

## 4. 数据库进程生命周期（`backend/internal/platform/postgres/embedded`）

- 启动：PGDATA 为空时 `initdb --username=roomusic --pwfile=<密码文件> --auth=scram-sha-256 --encoding=UTF8`，再建库 `roomusic`；随后 `postgres -D <PGDATA> -c listen_addresses='' -c unix_socket_directories=<私有目录> -c hba_file=<镜像内只读 hba> -c shared_buffers=… -c work_mem=… -c maintenance_work_mem=… -c max_wal_size=… -c wal_compression=lz4 -c log_min_duration_statement=5s`。参数取 `ROOMUSIC_PG_SHARED_BUFFERS` 等，默认值与现 compose 相同。
- 只听 Unix 套接字，不开 TCP 端口；套接字目录在 `/tmp` 下、权限 0700。hba 只有 `local all all scram-sha-256`，由镜像提供，接管的旧目录和新建目录行为一致。
- 等待就绪（取代 `waitForDatabase` 的轮询目标），就绪后才进入现有启动流程（`RunPendingRestore`、迁移、服务）。
- 数据库日志转到容器标准输出，加 `module=postgres` 前缀事件。
- 停止：主程序收到 SIGTERM 完成自身关闭后，向数据库发 SIGINT（快速关闭）并等待退出。
- 数据库意外退出：记录错误并以非零码退出主程序，由 Docker 重启容器；不做进程内重启。
- CLI 子命令（`restore`、重置密码等）在内置库模式下同样拉起数据库。数据库已被运行中的实例占用时，启动失败并提示“先停止应用再执行”；部署说明的命令改为先 `stop` 再 `run --rm`。

## 5. 防止两个数据库进程同时使用一个目录

风险：老用户换 compose 时没先 `down`，或飞牛升级时旧 postgres 容器没被移除；旧容器在别的 PID/IPC 命名空间里，Postgres 自身的 `postmaster.pid` 互斥跨容器不可靠。

启动时按目录状态决定，只有三种情况：

| `18/roomusic` | `18/docker` | 处理 |
|---|---|---|
| 存在 | 任意 | 内置库自己的目录，直接启动；残留 `postmaster.pid` 按 Postgres 自身崩溃恢复处理 |
| 不存在 | 非空，且无 `postmaster.pid` | 接管：同一挂载内原子改名为 `18/roomusic` 后启动 |
| 不存在 | 非空，且有 `postmaster.pid` | 拒绝启动，提示“数据库目录正在被旧的 postgres 容器使用，或上次没有正常关闭；请先执行 `docker compose down` 停止并删除旧容器后再启动” |
| 不存在 | 不存在或为空 | 新建：`initdb` 到 `18/roomusic` |

改名之后，旧 postgres 容器即使随 Docker 开机重启，也只会在 `18/docker` 新建一个空库，碰不到真实数据。

## 6. 连接与周边代码

- `config.DatabaseURL()`：内置库模式返回 `postgres://roomusic@/roomusic?host=<套接字目录>&sslmode=disable` 加密码文件里的密码；服务、CLI 共用。
- `backup.connectionArguments`：接受 `host` 查询参数形式的套接字地址（现在要求 URL 有主机名）。
- 管家只读账号（`steward_reader.go`）改用同一 URL 解析，套接字下走密码认证，不需改逻辑，需测试覆盖。
- `ROOMUSIC_PG_BIN_DIR` 不变；镜像内工具仍在 PATH。

## 7. 部署文件

- `compose.prod.yaml`：改为单服务（内置库）。顶层 `name`、容器名参数 `ROOMUSIC_APP_CONTAINER_NAME` 保留；`ROOMUSIC_POSTGRES_CONTAINER_NAME`、`ROOMUSIC_DB_PORT` 在单容器文件里不再出现。
- 外部库写法以独立文件保留：`deploy/production/compose.external-db.yaml`（即现 `compose.prod.yaml` 内容），老实例继续用，部署说明写清“已有两容器部署照常 pull 后 up；想换单容器：`down` → 换文件 → `up`”。
- `deploy/nas/compose.yaml`：同步为单服务；`scripts/check-production-compose.sh` 改为校验单容器文件、外部库文件、NAS 文件三者一致性。
- 飞牛模板：单服务，挂 `${TRIM_PKGVAR}/postgres`、`secrets`、`data`、`backups`；`PUID/PGID` 取 `${TRIM_UID}:${TRIM_GID}`，不写 `user:`；`config/resource` 的 `preload_images` 只含 app 镜像；打包脚本不再拉 postgres 镜像；`cmd/main status` 不变。
- 开发、测试、冒烟 compose 不变（外部库）。

## 8. 验证设计

- Go 单测：模式判定、内置库 URL 组装、`connectionArguments` 套接字形式、目录状态四种情况的判定与改名（用假的数据库进程接口）。
- 镜像级脚本测试（新建 `scripts/test-embedded-db.sh`，独立临时目录与唯一 Compose 项目名）：
  1. 全新单容器安装：root 默认与 `PUID=1000` 两种，`/readyz` 通过，重启后数据仍在。
  2. 接管：用现 `compose.prod.yaml`（外部库）起一个实例写入数据，`down`，换单容器文件 `up`，数据完整、目录已改名；再起旧 postgres 容器不影响数据。
  3. 未 `down` 直接换文件：拒绝启动并给出提示。
  4. CLI：`stop` 后 `run --rm app restore` 成功；未停止时给出提示。
  5. 停止：`docker stop` 后数据库为正常关闭（无 `postmaster.pid` 残留）。
- 飞牛：真机清单加“从 v0.8.26 升级后数据完整、旧 postgres 容器已不在或不再运行”。

## 9. 回滚

- 镜像回滚：外部库实例不受影响；已换单容器的实例回退到旧版本镜像时，要用外部库 compose，并把 `18/roomusic` 改回 `18/docker`。部署说明写出这一步。
- 代码回滚：内置库代码独立成包，外部库路径不改动，回退即删除新增包与入口脚本。

## 10. 不做

- Postgres 主版本升级（18 → 19，需要 `pg_upgrade`）：与现状相同，另立任务。
- 原生 fpk。
- 旧 `18/docker` 空目录和旧 postgres 容器的自动清理（说明里写手动删除方法）。
