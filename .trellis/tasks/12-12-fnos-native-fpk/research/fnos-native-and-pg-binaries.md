# 飞牛原生应用规范与 PG 可携带二进制调研（2026-12-12）

结论先说三点：
- 原生 fpk 整体可行。
- 包用户运行时绑不了 UDP 319/320，换成原生后 AirPlay 精确对时大概率没有。
- PG 来源建议用 theseus-rs，zonky 不能直接拿来用。

除 B 部分的本机实测外，所有说法按【官方】【社区】【推断】标注；【官方旧版】指 web.archive 存的 2026-03 官方文档。

## A. 飞牛原生应用规范

**A1 包结构、启停与日志**
- 【官方】`app/` 目录的内容安装后就是 `target`，即 `TRIM_APPDEST`（`/var/apps/<appname>/target`，实际在 `/vol{n}/@appcenter/<app>`）。同级还有：
  - `etc`（`@appconf`）、`var`（`@appdata`）、`tmp`（`@apptemp`）、`home`（`@apphome`）、`shares/`。
- 【本机实测】fnpack 1.3.4 打出的 `app.tgz` 保留了符号链接和可执行位，PG 的 `lib/*.so` 链接不会丢。
- 【官方】`cmd/main` 处理 start/stop/status。退出码：0 成功或运行中，1 失败，3 未运行。
- 【官方】start 时要自己把服务放到后台并写 pid。官方示例是 `node ... &` 加 `echo $! > $TRIM_PKGVAR/app.pid`。
- 【官方】官方模板的 stop 先发 TERM，等 10 秒再发 KILL。系统层面的 start/stop 总超时文档没写。
- 【官方 FAQ】start 不能只看进程起来了，要在合理时间内确认服务就绪。失败原因写进 `TRIM_TEMP_LOGFILE` 后 `exit 1`，前台会弹窗显示。
- 【官方旧版】`config_*` 和 `uninstall_*` 脚本里 `TRIM_TEMP_LOGFILE` 不起作用。
- 【官方】日志放在 `$TRIM_PKGVAR/app.log`。
- 【社区】安装脚本的 stderr 会进 `/var/log/apps/<app>.log`（来源 `conversun/fnos-apps` 的 `shared/cmd/common`）。
- 【社区，fnos-apps 的 shared/cmd/common，真机 1.2.0203】两个坑：
  - 生命周期脚本拿到的环境里只有 TRIM_* 变量，完全没有 `PATH`。需要自己 `export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin`。
  - start 一返回系统就会查 status，服务还没起来就报 code 10500。他们的做法是轮询最多 15 秒确认进程还活着。
- 【推断】`HOME` 也没有设置，要在启动前写 `export HOME="$TRIM_PKGHOME"`。gitea、syncthing 的包都这么做。

**A2 运行身份、低位端口和 setcap**
- 【官方】`run-as=package` 时，生命周期脚本和服务都以包用户身份运行（`TRIM_UID`/`TRIM_GID`）；`TRIM_RUN_*` 是当前执行脚本的身份。
  - 【社区】这一点在 fnos-apps 的 AGENTS.md 里也写明了：脚本不会隐式以 root 运行。
- 【官方】没有单独让某个脚本以 root 运行的办法。要 root 只能整个包配 `run-as=root`。
- 【官方 FAQ 原文】
  > 应用应以独立的包用户运行，仅授予所需权限。配置 `run-as=root`，或 Web 服务、后台监听进程长期以 root 运行的应用不能上架。
  > 安装准备确需特权时，应将特权操作限制在必要范围，并在对外提供服务前降到包用户运行。
- 【官方旧版】
  > Root 权限模式仅适用于飞牛官方合作的企业开发者。第三方应用默认无法在应用中心发布需要 root 权限的应用。
- 结论：包用户绑不了 1024 以下端口，install_callback 也拿不到 root，无法 setcap。
- 【社区】佐证：
  - SmartDNS 的包把 DNS 改到 6053 端口。
  - mihomo 以包用户 setcap 失败，最后改成 `run-as=root`。
  - `chenpingonline/nginx-web-fnos` 的 full-ports 版本：`run-as=root`，生命周期里 `setcap cap_net_bind_service=ep`，再用 `exec runuser -u <包用户>` 降权（见 `packaging/fnos/variants/full-ports/privilege.sh`）。这个版本只发在 GitHub，按上面的规定不能上架。
- 【推断】AirPlay 精确对时（PTP）用的 319/320 在上架的原生包里拿不到，要么回退到非 PTP 的对时，要么去问飞牛审核。
- 【推断】`/vol` 的挂载选项（是否 nosuid）和 btrfs 对文件 capabilities 的支持都没核实。

**A3 授权目录与共享目录**
- 【官方】`data-share` 目录用 Windows ACL 模型，安装时自动给应用用户授权。路径从 `TRIM_DATA_SHARE_PATHS` 取，或走 `/var/apps/<app>/shares/` 下的软链。
- 【官方】授权目录也是给应用用户写 ACL。原生进程直接按路径读写即可，不需要挂载。
- 【官方旧版】`TRIM_DATA_ACCESSIBLE_PATHS` 只列出读写或只读的目录：
  > 当变更时，通过 cmd/config_init 和 cmd/config_callback 应用配置流程来通知变化。应用脚本内开发者自行结合实际业务场景将路径信息通知应用进程
- 【官方现行】后端可以在运行中查询授权目录：经 Unix socket `/var/run/trim_open_gateway_apiscope.socket` 调 `trim.file.getSharedAccessibleFolders`。
  - 要求系统 1.2.0401+，并声明 `api-scope: trim.file.sharedAccess`。
  - `TRIM_API_TOKEN` 只在系统调用脚本时注入，每次调用都从环境变量读，不要落盘。
- 【推断】ACL 是每次访问时由内核检查的，授权后进程不重启就能访问。但已经运行的进程里那份环境变量是旧的，需要 config_callback 通知或走开放 API 查询。系统会不会自动重启应用，文档没写。

**A4 环境变量与数据保留**
- 【官方】全集：
  - `TRIM_APPNAME`、`TRIM_APPVER`、`TRIM_OLD_APPVER`、`TRIM_APP_STATUS`
  - `TRIM_APPDEST`、`TRIM_PKGETC`、`TRIM_PKGVAR`、`TRIM_PKGTMP`、`TRIM_PKGHOME`、`TRIM_PKGMETA`、`TRIM_APPDEST_VOL`
  - `TRIM_USERNAME`、`TRIM_GROUPNAME`、`TRIM_UID`、`TRIM_GID`、`TRIM_RUN_USERNAME`、`TRIM_RUN_GROUPNAME`、`TRIM_RUN_UID`、`TRIM_RUN_GID`
  - `TRIM_SERVICE_PORT`、`TRIM_DATA_SHARE_PATHS`、`TRIM_DATA_ACCESSIBLE_PATHS`、`TRIM_API_TOKEN`
  - `TRIM_TEMP_LOGFILE`、`TRIM_TEMP_UPGRADE_FOLDER`、`TRIM_PKGINST_TEMP_DIR`、`TRIM_TEMP_TPKFILE`
  - `TRIM_SYS_VERSION`（以及 `_MAJOR`、`_MINOR`、`_BUILD`）、`TRIM_SYS_ARCH`、`TRIM_KERNEL_VERSION`、`TRIM_SYS_MACHINE_ID`、`TRIM_SYS_LANGUAGE`、`TRIM_SYS_TIMEZONE`（1.2.1200+）
  - 向导字段直接作为同名变量，不带前缀。
- 【官方旧版】卸载时删除 `target`、`tmp`、`home`、`etc`，保留 `var` 和 `shares`。需要彻底删除的话，用 `wizard/uninstall` 让用户选，再在 uninstall_callback 里清理。
- 【官方】升级时如果应用在运行，先停止，换包，再启动。
- 【社区】真机验证过升级后 `TRIM_PKGVAR` 里的数据保留；"先卸载再装"会删掉 @appdata。

**A5 系统底座**
- 【社区博客，2025-05】
  - Debian 12 bookworm，内核 6.12.18-trim，systemd 252，`/vol*` 是 btrfs。
  - 系统自带 PostgreSQL 15.8：`/usr/lib/postgresql/15/bin/postgres -D /var/lib/postgresql/15/main`，库名有 ai_manager、appcenter、dm。
- 【推断】glibc 2.36（Debian 12 的版本）。系统 PG 很可能占着 5432 端口。我们的内置 PG 现在只用 Unix socket（`listen_addresses=` 留空），不冲突，也不应该去用系统那份 PG15。
- 【官方】架构有 x86 和 arm（aarch64），ARM 版目前是公测（Radxa 文档）。原生包含二进制，官方建议按架构分别打包，不要用 `all`。

**A6 同一个包名从 Docker 型换成原生型**
- 【社区】有反方向的先例：fnos-apps 在 2026-02 把 Kavita 等 5 个应用从原生改成 Docker，包名不变。但没有记录升级的结果。
- 官方文档没提这种情况。
- 【推断】有三个要真机确认的风险：
  1. 新包里没有 `docker-project` 时，系统会不会删掉旧的 compose 项目和容器。如果不删，旧容器用 host 网络继续占着 38988，`checkport` 会挡住原生版启动。
  2. 应用用户名不变（roomusic），UID 很可能不变。现有 Docker 版 `PUID=TRIM_UID`，`var/data` 和 `var/postgres` 的属主已经是 `TRIM_UID`（见 `deploy/production/entrypoint` 第 65–73 行），原生版可以直接接着用。
  3. 排序规则不一致（大风险）：旧库由 Alpine（musl）的 initdb 用 `en_US.utf8` 建立，musl 实际按字节排序；换到 glibc 下排序规则变了，而 musl 不记录排序规则版本，PG 不会报警。文本索引会悄悄失效，迁移时必须 REINDEX，或者 dump 后再恢复。

**A7 参考包**
- 官方 Native 案例（Notepad）：后台启动，写 pid，TERM 后等 10 秒再 KILL，服务监听 `${TRIM_APPDEST}/app.sock` 接入统一网关。
- 【社区】`conversun/fnos-apps`：
  - 59 个原生包共用 `shared/cmd/{main,common}`，各应用的 `cmd/service-setup` 只设 `SERVICE_COMMAND`。
  - 启动包装脚本 `bin/<app>-server` 负责设环境变量，再 `exec` 真正的程序。
  - 用 `pkill -x` 兜底清理残留进程。
  - Jellyfin 自带 jellyfin-ffmpeg，并 `join-groups:["video","render"]`。
  - 真机原生测试报告在 `test/report-native.md`。
- 【社区】`xiaolu12-up/fnos-PostgreSQL`：最接近我们需求的先例，原生 PG 18.7，包用户 `fnpostgres`，已提交审核但未见上架。
  - 二进制用 theseus-rs 的 gnu 版本，安装时解压到 `target/pgsql`。
  - 数据在 `$TRIM_PKGVAR/data`，权限 0700。
  - 用 `pg_ctl -w -t 120 start` 和 `-m fast -w -t 120 stop`。
  - initdb 的 locale 依次尝试 `C.UTF-8`、`C`、`en_US.utf8`。
  - 大版本升级走 pg_upgrade，失败自动回滚。
- 【社区】`chenpingonline/nginx-web-fnos`：root 加 setcap 再用 runuser 降权的写法（见 A2）。start 时等 socket 出现，并实际请求一次健康检查才算成功。

## B. PostgreSQL 18 可携带二进制

**B1 来源对比**

| | zonky（Maven `io.zonky.test.postgres`） | theseus-rs/postgresql-binaries | PGDG bookworm 的 deb 解包 |
|---|---|---|---|
| 18.x | 有，最新 18.7.0，含 linux-amd64 和 arm64v8 | 有，18.7.0，x86_64 和 aarch64 的 gnu 版 | 有，18.7-1.pgdg12+5 |
| 体积 | amd64 jar 15 MB，解压后 60 MB | tar.gz 约 40 MB，解压后 117 MB，可裁剪 | 服务端 deb 7.3 MB，加客户端和 libpq |
| 程序 | 只有 initdb、pg_ctl、postgres，没有 pg_dump、pg_restore、psql | 全套客户端和工具 | 全套 |
| 扩展 | 有 pg_trgm、unaccent 等（共 60 个 control 文件） | 有，contrib 全套 | contrib 全套 |
| 依赖 | glibc ≥ 2.27，用系统的 libstdc++；自带 OpenSSL 1.1.1 和 ICU 60（都已停止维护）；**不支持 lz4** | 自带 Debian 12 的库（ICU 72、OpenSSL 3），只依赖系统的 libc、libm、libresolv，符号版本最高 GLIBC_2.36，正好对上 fnOS | 依赖系统的 libicu72、libssl3、liburing2、libnuma1、libllvm 等，fnOS 上不一定都有，要自己带库 |
| 校验 | Maven 的 sha1/sha256 和 .asc 签名 | sha256 加 sigstore 来源证明（`gh attestation verify` 本机通过）加 SBOM，并记录了源码 commit | apt 签名和 SHA256 |
| 许可 | 构建脚本 Apache-2.0，加 PG 许可 | 仓库为 PostgreSQL 许可；附带的 readline 是 GPL-3、libdb 是 Sleepycat 等，`dependency-notices/` 里有声明文本，需要并进 THIRD-PARTY-NOTICES | 同 Debian |

zonky 有两处不兼容我们现有的代码（【本机实测】）：
- `wal_compression=lz4` 被拒绝，报 `invalid value`。我们 `process.go` 里写了这个参数。
- 没有 pg_dump 和 pg_restore，备份功能要用。

推荐 theseus gnu 版，构建时固定 sha256 并验证来源证明，同时删掉 include、静态库、plpython、ecpg 等用不到的部分。

**B2 可重定位**
- 【实测】zonky 和 theseus 两套 PG 挪到任意目录后，`initdb` 和 `pg_ctl start` 都能直接用；`CREATE EXTENSION pg_trgm` 可用；theseus 的 `pg_dump -Fc` 也正常。
- 原因有两点：
  - PG 运行时按可执行文件的位置推算 share 和 lib 目录（源码 `src/port/path.c` 的 make_relative_path），只要 bin、share、lib 之间的相对布局不变就行。
  - 两套二进制的 RUNPATH 都是 `$ORIGIN/../lib`。
- theseus 的 prefix 是 `/opt/postgresql`，所以扩展库在 `lib/`、共享文件在 `share/`。
- PGDG 的布局是 `usr/lib/postgresql/18/bin` 加 `usr/share/postgresql/18`，保留整棵 usr 目录树也能重定位，但仍然依赖系统库。

**B3 非 root 运行**
- postgres 拒绝以 root 运行。
- 数据目录必须属于运行它的用户，权限 0700，或者用 initdb `-g` 建的 0750。
- 包用户直接运行就满足这些条件。我们的 `databaseUser()` 在非 root 时直接用当前用户，不切换。
- 还需要：socket 目录可写，`/dev/shm` 可用（POSIX 共享内存）。

## 关键结论与风险

1. 改原生 fpk 可行。官方 Native 案例、fnos-apps 的 59 个原生包、原生 PG18 包都可以照着写。
2. 上架包只能 `run-as=package`。包用户绑不了 UDP 319/320，也不能 setcap，AirPlay 精确对时在原生版里大概率没有。能否例外只能去问飞牛审核，root 加降权的写法按 FAQ 原文不能上架。
3. 授权目录对原生进程直接生效，不用挂载，这是相比 Docker 的最大好处。变更通知走 `config_callback`，或用开放 API 在运行中查询。
4. 生命周期环境里没有 `PATH`，`HOME` 推断也未设置，`cmd/main` 里要显式 `export`。
5. start 返回前要确认服务就绪：内置 PG 初始化加迁移可能比较慢，要给出明确失败信息；超时上限没有文档。
6. stop 时官方模板 10 秒就 KILL。roomusic 用 Setpgid 起的 postgres 会成为孤儿进程，所以 stop 要等 PG 正常关闭，并兜底按进程组清理。
7. PG 来源推荐 theseus-rs gnu 版：带全套客户端、支持 lz4、对上 glibc 2.36、有来源证明。zonky 缺 pg_dump 且不支持 lz4，不能直接用。
8. `initdb --locale=en_US.utf8` 在 glibc 上依赖系统装了这个 locale，fnOS 上没核实。fnos-PostgreSQL 的回退链说明不一定有。建议新装改用 PG17+ 内置的 `--locale-provider=builtin --builtin-locale=C.UTF-8`，不依赖系统。
9. 从 Docker 版迁过来时，旧库是 musl 下的 `en_US.utf8`，换到 glibc 后排序规则变了且不会报警，必须 REINDEX 或 dump 后恢复。
10. 同一个包名从 Docker 型换成原生型，没有官方说明，也没有升级结果的记录。旧容器会不会被清掉、端口会不会冲突，要真机验证。
11. 迁移时数据属主大概率可以直接沿用（已经是 `TRIM_UID`），数据库在 `var/postgres/18`，密码在 `var/secrets`。
12. fnOS 自带 PG15 很可能占着 5432。我们只用 socket 不冲突，但 socket 目录现在写死为 `/tmp/roomusic-postgres`，原生版建议改到 `$TRIM_PKGVAR` 下。
13. 按架构分别打 x86 和 arm 两个包；带上 PG 后每个包预计多出约 25–40 MB。
14. 原生版里 ffmpeg、fpcalc、roomusic-embed 都放在 `target` 下：x86 的 fpcalc 是静态的；arm64 的 fpcalc 和 roomusic-embed 沿用现在"自带加载器加 `--library-path`"的办法即可。roomusic-embed 用的 ORT 包是 glibc 的，在 Debian 12 上【推断】可以直接跑。
15. 文档里没写的点都要真机确认：授权变更后会不会自动重启、start/stop 超时、`systemd-unit` 资源字段的用途。

下载和实测的文件都在 `/home/qlqq/workspace/ROOMusic/temp/fnos-native-research/`，包括：
- 官方文档全量 `docs/llms-full.txt`
- 克隆的社区仓库 `repos/`
- zonky 和 theseus 的解包与实测数据库 `zonky/`、`theseus/`
- PGDG 包索引 `pgdg/`
- fnpack 打包测试 `fnpacktest/`

这些是只读调研的临时文件，已在 Git 忽略范围内，共约 440 MB，可以清理。

链接：
- [飞牛官方文档全量](https://developer.fnnas.com/llms-full.txt)
- [conversun/fnos-apps](https://github.com/conversun/fnos-apps)
- [xiaolu12-up/fnos-PostgreSQL](https://github.com/xiaolu12-up/fnos-PostgreSQL)
- [chenpingonline/nginx-web-fnos](https://github.com/chenpingonline/nginx-web-fnos)
- [theseus-rs/postgresql-binaries](https://github.com/theseus-rs/postgresql-binaries)
- [zonky 的 Maven 目录](https://repo1.maven.org/maven2/io/zonky/test/postgres/)
- [fnOS 底层探索（Debian 12 与自带 PG15）](https://corvo.myseu.cn/2025/05/18/2025-05-18-%E9%A3%9E%E7%89%9Bnas%E7%9A%84%E4%B8%80%E4%BA%9B%E5%BA%95%E5%B1%82%E6%8E%A2%E7%B4%A2%E5%92%8C%E7%A3%81%E7%9B%98%E6%89%A9%E5%AE%B9/)
- [启用飞牛内置 postgresql（论坛）](https://club.fnnas.com/forum.php?mod=viewthread&tid=27957)
- [V2EX：fnOS 是 Debian 12](https://v2ex.com/t/1069728)
- [Radxa 的 fnOS ARM 说明](https://docs.radxa.com/orion/o6n/other-os/fnos)