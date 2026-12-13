# 设计：飞牛原生 fpk

依据：`prd.md`；`research/container-assumptions.md`（代码盘点，下称“盘点”）；`research/fnos-native-and-pg-binaries.md`（飞牛规范与 PG 二进制，下称“调研”）；旧任务 `.trellis/tasks/12-08-fnos-fpk/design.md`。

## 1. 边界

| 位置 | 改动 |
|---|---|
| `deploy/fnos/` | 整体改为原生包：去掉 `app/docker/`、`render-compose`、`docker-project` 与 `preload_images`；新增启动包装、守护循环、pg_hba、各生命周期脚本 |
| `scripts/build-fnos-fpk.sh` | 从同版本发布镜像取出程序文件，下载固定校验和的 PG 二进制，组装 `app/`，调用 fnpack |
| `backend/internal/platform/config/` | 新增 `ROOMUSIC_PG_SOCKET_DIR`、`ROOMUSIC_BROWSE_ROOTS_FILE` |
| `backend/internal/platform/postgres/embedded/` | socket 目录可配置；数据根目录自动创建；PG 随主进程退出；新库改用 builtin 排序；root 运行 CLI 时拒绝 |
| `backend/internal/library/` | 配置了浏览根列表文件时，首层只列这些目录；权限错误的部署相关提示 |
| `backend/cmd/roomusic/` | 新增从 Docker 版数据迁移的子命令 |
| `frontend/src/features/library/` | 首层条目显示完整路径；没有权限的提示按部署方式区分 |
| 报错与 CLI 文案 | 去掉写死的 `docker compose` 字样，改为不依赖部署方式的说法 |
| `scripts/check-production-compose.sh`、`scripts/tests/test_fnos_package.py`、`.github/workflows/{ci,fnos,release}.yml` | 去掉飞牛 compose 比对，测试与流水线改为原生包 |
| `docs/install-nas.md`、`.trellis/spec/backend/deployment-environment-contracts.md` | 飞牛一节与合同改写 |

Docker 镜像（`deploy/production/`）与 Compose 部署不变，只受 §4 的 initdb 排序变化影响。

## 2. 包结构

```text
deploy/fnos/
├── manifest                  # 去掉 docker 相关；platform 分 x86、arm；service_port=38988、checkport=true
├── config/privilege          # run-as package，username/groupname = roomusic（与 Docker 版相同，保证 UID 不变）
├── config/resource           # 只留 data-share「ROOMusic」
├── cmd/common                # 公共函数：export PATH、HOME、ROOMUSIC_* 环境；pid 路径；日志
├── cmd/main                  # start/stop/status
├── cmd/install_*、config_*、upgrade_*、uninstall_*
├── wizard/                   # 空
└── app/                      # 构建时组装
    ├── bin/roomusic          # 取自发布镜像 /app/roomusic
    ├── bin/ffmpeg            # 取自镜像 /usr/local/bin/ffmpeg（静态）
    ├── bin/fpcalc            # x86 静态二进制；arm 为包装脚本，经自带加载器启动 lib/fpcalc/
    ├── bin/roomusic-embed    # 包装脚本，按自身位置找 lib/embed/ 的加载器、库与模型
    ├── lib/fpcalc/、lib/embed/   # 取自镜像 /opt/fpcalc、/opt/roomusic-embed
    ├── pgsql/                # theseus-rs postgresql-binaries 18.x gnu 版，裁剪后
    ├── locale/               # 迁移旧库用的 en_US.UTF-8 编译 locale（LOCPATH）
    ├── postgres/pg_hba.conf  # 与镜像相同：local all all scram-sha-256
    ├── share/licenses/       # 镜像里的许可文本 + PG 与其依赖库的声明
    └── ui/                   # 桌面图标与入口
```

包装脚本只用 `$0` 推导目录：应用调用 ffmpeg、fpcalc、embed 时子进程环境只有 `LC_ALL=C`（盘点 4.6），不能靠 `PATH`、`LD_LIBRARY_PATH`。PG 的 `bin/` 用 `$ORIGIN/../lib` 的 RUNPATH，`pg_dump`、`pg_restore` 在精简环境下也能运行（调研 B2，盘点 4.2）。

## 3. 运行与生命周期

### 环境

`cmd/common` 先 `export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin`、`HOME=$TRIM_PKGHOME`，再导出：

| 变量 | 值 |
|---|---|
| `ROOMUSIC_ENV` | `production` |
| `ROOMUSIC_HTTP_ADDR` | `0.0.0.0:38988` |
| `ROOMUSIC_DATA_DIR` / `ROOMUSIC_BACKUP_DIR` | `$TRIM_PKGVAR/data` / `$TRIM_PKGVAR/backups`（与 Docker 版相同目录） |
| `ROOMUSIC_DB_PASSWORD_FILE` | `$TRIM_PKGVAR/secrets/postgres_password`（同上） |
| `ROOMUSIC_PG_DATA_ROOT` | `$TRIM_PKGVAR/pgdata`（新目录；旧库 `$TRIM_PKGVAR/postgres/18/roomusic` 见 §5） |
| `ROOMUSIC_PG_SOCKET_DIR` | `$TRIM_PKGVAR/run` |
| `ROOMUSIC_PG_BIN_DIR`、`ROOMUSIC_PG_HBA_FILE` | `$TRIM_APPDEST/pgsql/bin`、`$TRIM_APPDEST/postgres/pg_hba.conf` |
| `ROOMUSIC_FFMPEG_PATH`、`ROOMUSIC_FPCALC_PATH`、`ROOMUSIC_EMBED_PATH` | `$TRIM_APPDEST/bin/...` |
| `ROOMUSIC_BROWSE_ROOTS_FILE` | `$TRIM_PKGVAR/browse_roots`（§6） |
| `ROOMUSIC_DEPLOY_DIR` | `$TRIM_APPDEST`（只用作曲库保留路径与诊断可读目录） |
| 其余 | 与现模板相同：`ROOMUSIC_UPDATE_CHECK_DISABLED=true`、`ROOMUSIC_TIMEZONE=$TRIM_SYS_TIMEZONE`、`ROOMUSIC_PG_*` 资源参数、扫描与分析并发、`ROOMUSIC_SONIC_ANALYSIS=on` |

`ROOMUSIC_MEDIA_CACHE_MAX_MIB` 已无人读取（盘点 1.2），不再写。

### start / stop / status

- `start`：建好 `data`、`backups`、`secrets`、`run`、`pgdata` 目录（0700）；需要时先跑 §5 的迁移；用 `setsid` 在后台起守护循环 `run-roomusic`，pid 写 `$TRIM_PKGVAR/roomusic.pid`，输出追加到 `$TRIM_PKGVAR/app.log`（按大小轮转，保留 5 份 10 MB，与 Docker 日志配置相同）；轮询 `http://127.0.0.1:38988/readyz`，就绪返回 0。首启 initdb 加迁移可能较慢，等待上限按真机实测定（先定 300 秒）；超时或守护循环退出时，把 `app.log` 末尾的错误写进 `TRIM_TEMP_LOGFILE` 后 `exit 1`。
- 守护循环：`roomusic`（不带参数，与镜像入口相同） 以非零码退出时（例如内置库意外退出，`backend/internal/platform/postgres/embedded/embedded.go:90-97`）等待 5 秒重启，连续快速失败 5 次后停止；以 0 退出或收到 TERM 时结束。替代容器的 restart 策略。网页恢复后的重启在进程内完成，不经过守护循环（盘点 4.2）。
- `stop`：向守护循环发 TERM，它转发给应用并等待；应用关闭后向 PG 发 SIGINT 并等待，已有逻辑。最多等 60 秒，再按进程组 KILL。
- `status`：pid 存活且 `/readyz` 返回 200 为 0，否则 3。

### 孤儿 PG

主进程被 KILL 时 PG 不会随容器一起消失（盘点 2）。启动 postgres 时设置 `Pdeathsig: SIGQUIT`（锁定 OS 线程后启动，避免线程退出误触发）；守护循环的 stop 兜底按进程组清理。启动时若 `postmaster.pid` 指向的仍是本数据目录的 postgres 进程，按现有 flock 逻辑处理：能连上就等它退出后再启动，不直接复用。

### 生命周期回调

| 脚本 | 内容 |
|---|---|
| `install_callback` | 记录授权目录（§6） |
| `config_callback` | 记录授权目录（§6）；不重启应用 |
| `upgrade_init` | 旧版是 Docker 型（存在 `$TRIM_PKGVAR/postgres/18/roomusic` 或 `docker`）时，尝试 `docker rm -f roomusic-fnos-app`；没有 docker 权限或命令失败时，记录下来留给 start 检查 |
| `upgrade_callback` | 记录授权目录 |
| `uninstall_*` | 不做额外清理，按飞牛自带选项 |

start 发现旧容器 `roomusic-fnos-app` 仍在运行或 38988 被占用时失败，`TRIM_TEMP_LOGFILE` 写明“请在飞牛 Docker 里删除 roomusic 项目后重新启动 ROOMusic”。

## 4. 内置库改动（后端）

1. `ROOMUSIC_PG_SOCKET_DIR`：默认 `/tmp/roomusic-postgres`（Docker 行为不变）；替代 `config.EmbeddedSocketDirectory` 常量的三处使用（`backend/internal/platform/config/embedded.go:11`、`config.go:237`、`embedded.go:48`、`process.go:120`）。必须是绝对路径，路径加 `/.s.PGSQL.5432` 超过 107 字节时启动报错。
2. 数据根目录在 `lockDataRoot` 前 `MkdirAll` 为 0700（`storage.go:143`）；密码文件上级目录同样创建（`storage.go:204`）。
3. 新库 initdb 改为 `--locale-provider=builtin --builtin-locale=C.UTF-8 --locale=C.UTF-8`（`process.go:97`）：不依赖系统 locale，排序按码位，与旧 musl 库 `en_US.utf8` 的实际排序（musl 按码位）相同。Docker 与原生新装共用这一条规则；已有库不变。
4. postgres 子进程 `Pdeathsig`（§3）。
5. euid 为 0 且数据目录属主不是 root 时，CLI 直接报错，提示以应用用户运行（盘点 2“以 root 运行的情况”）。Docker 镜像以 root 启动、由入口脚本降权，主程序本身不受影响；仍有的 root 分支（`process.go:21-38`）保持不变。
6. 报错与 CLI 输出里的 `docker compose ...`（`backup/pending_restore.go:182-184`、`backup/restore.go:62`、`cmd/roomusic/restore_command.go:70,86,88`、`platform/postgres/migrate_rollback.go:234`、`embedded/storage.go:13,51`）改为“先停止 ROOMusic”这类不依赖部署方式的说法；Compose 用的具体命令写在 `docs/` 里。

## 5. 从 Docker 版升级

旧数据位置（Docker 版挂载）：`$TRIM_PKGVAR/{data,secrets,backups}` 与新版相同，直接沿用；库在 `$TRIM_PKGVAR/postgres/18/roomusic`（v0.8.27）或 `.../18/docker`（v0.8.26 两容器）。

新增子命令 `roomusic migrate-legacy-db --from <旧数据根> --music-prefix /music=<共享目录>`，由 `cmd/main start` 在新库不存在且旧库存在时调用：

1. 取得新旧两个数据根的锁。旧库属主不是当前用户时停止：v0.8.26 两容器版的库由官方 postgres 镜像以 uid 70 建立、权限 0700（`git show 22a13485^:deploy/fnos/app/docker/docker-compose.yaml.tpl`），应用用户读不了，也没有 root 可以改属主；提示“请先安装 v0.8.27 Docker 版启动一次，再升级到本版本”（v0.8.27 启动时会把库改归应用用户）。
2. 以 `LOCPATH=$TRIM_APPDEST/locale` 在临时 socket 目录启动旧库（只读用途、`listen_addresses=''`）。glibc 下打开 musl 建的 `en_US.utf8` 库需要这个 locale；fnOS 是否自带由真机确认，带上则不依赖。
3. 用包内 `pg_dump -Fc` 导出到 `$TRIM_PKGVAR/backups/`（文件名标明来自迁移），停止旧库。
4. 按 §4 的规则 initdb 新库到 `pgdata/roomusic.init`，`pg_restore` 后改名为 `pgdata/roomusic`。
5. 在新库里把 `library_roots.path` 等于 `/music` 或以 `/music/` 开头的行改写为共享目录下的同一相对路径；不改 `tag_writeback_enabled`（同一批文件，只是路径写法不同，区别于手动改路径会关掉写回，`backend/internal/library/root_operations.go:303`）；操作历史里的旧路径不改。授权目录在 Docker 版里本来就以原路径登记，不受影响。实现时核对其他存绝对路径的列（盘点 4.11 只发现 `library_roots.path`；文件路径都相对根目录）。
6. 旧库原样保留在原位置，不改名、不删除：新库存在后 start 不再触发迁移；装回 Docker 版时它能直接接着用旧库。应用日志提示旧库占用的空间与删除方法（`docs/install-nas.md` 写明）。任何一步失败都不动旧库，删掉半成品新库，start 失败并给出原因。

dump/restore 让所有索引在新排序规则下重建，解决 musl 到 glibc 排序变化不报警的问题（调研 A6.3）。

## 6. 授权目录与文件夹选择

- `install_callback`、`config_callback`、`upgrade_callback`、每次 start：把 `TRIM_DATA_SHARE_PATHS` 与 `TRIM_DATA_ACCESSIBLE_PATHS`（冒号分隔）规范化后逐行写入 `$TRIM_PKGVAR/browse_roots`（先写临时文件再改名）。没设置 `TRIM_DATA_ACCESSIBLE_PATHS` 的回调保留原有记录；显式为空表示全部撤销。
- 后端 `ROOMUSIC_BROWSE_ROOTS_FILE` 设置时：`ListFolders("/")` 每次请求读该文件，只返回其中真实存在的目录，条目名为完整路径；不设置时沿用 mountinfo 逻辑（Docker 不变）。浏览子目录、登记曲库仍走现有校验（`roots.go`），不额外限制在列表内：应用用户读不了的目录由 ACL 拦住。
- 授权变更后不需要重启：ACL 立即生效，列表文件每次请求读取。
- 读目录被拒时，后端错误带上部署方式标记（`ROOMUSIC_BROWSE_ROOTS_FILE` 设置即视为飞牛），前端提示“在飞牛应用设置的授权目录里勾选这个文件夹”；Docker 仍提示 PUID、PGID（`frontend/src/features/library/messages.ts:40-41`）。

## 7. AirPlay 精确对时

不改代码：拿不到 319/320 时已降级（盘点 4.7）。`docs/install-nas.md` 写明：要用 HomePod、Sonos Era，以管理员 SSH 执行一次
`echo 'net.ipv4.ip_unprivileged_port_start=319' | sudo tee /etc/sysctl.d/99-roomusic.conf && sudo sysctl --system`，然后重启 ROOMusic；同时说明这会让普通程序也能使用 319 以上的端口。

## 8. 构建与发布

- `scripts/build-fnos-fpk.sh <版本> <x86|arm> <输出目录> [--nosign]`：`docker create --platform linux/<arch> qlqqs/roomusic:<版本>`，用 `docker cp` 取出程序文件（与镜像同一份构建，内置密钥一致），不在 fpk 流水线里重编；下载 theseus-rs `postgresql-18.x-<arch>-unknown-linux-gnu.tar.gz`，固定 sha256 并 `gh attestation verify`，删去 include、静态库、plpython、ecpg 等；在 Debian 12 容器里 `localedef` 生成 `en_US.UTF-8` 放进 `app/locale/`；许可文本并入 `app/share/licenses/`。
- 包内自检：在构建容器（Debian 12 slim，glibc 2.36）里以非 root 用户运行 `initdb` + `postgres` + `pg_dump`、`ffmpeg -version`、`fpcalc -version`、embed 合成正弦波（arm 用 QEMU）。
- 流水线沿用 `fnos.yml`（手动补打与 Release 调用），产物名不变；`check-production-compose.sh` 去掉飞牛模板比对。
- PG 小版本跟随：theseus 的 18.x 版本号与 sha256 写在构建脚本里，升级时一起改；`ci.yml` 的 PG 主版本一致性检查加上这一处。

## 9. 回滚

- 合入前：任务分支，main 不受影响。
- 发布后：原生包有问题时，用户可在应用中心安装回上一版 Docker 型 fpk；迁移不删除旧库（§5 第 6 步），Docker 版能直接接着用旧库。迁移后新产生的数据不会带回。
