# 数据库内置进 app 镜像（单容器）

## Goal

把 Postgres 放进 app 镜像，由程序自己启停，新安装只需一个容器，用户不必单独安装或管理数据库。回应 issue #1（希望飞牛 fpk 不依赖 Docker，嫌容器多）、#2（希望支持 SQLite，原话“不想单独安装这种数据库”），并为以后的原生 fpk 打基础。

## Key Decisions（2026-12-12，qlqq 在选择框中选定）

- 不做 SQLite，改为内置 Postgres。理由：代码深度依赖 Postgres（343 个迁移、jsonb、咨询锁、`FOR UPDATE`/`SKIP LOCKED`、触发器与函数、`pg_unicode_fast`/`"C"` 排序、`pg_dump`/`pg_restore` 备份），双数据库成本过高。
- Docker Compose 老实例：两种方式并存。配置了 `ROOMUSIC_DATABASE_URL` 就连外部库，没配就用内置库；老 compose 不改，照常 pull 后 up；新安装默认单容器。代价是两种运行方式长期并存、说明写两份。
- 飞牛 v0.8.26 用户（GitHub Release 下载 44 次：x86 34、arm 10）：升级时自动迁移，用户不用做任何事。
- 规划中发现更简单的迁移办法（技术决定，见 design 第 2、5 节）：内置库直接接管旧的数据库目录和密码文件。老 Compose 实例换单容器只需 `down` → 换 compose 文件 → `up`，不必备份恢复；飞牛升级原地接管，不需要给应用加 Docker 调用权限，也不导出导入。

## 现状（仓库证据）

- 部署形态：`compose.prod.yaml`、`deploy/nas/compose.yaml`、`deploy/fnos/app/docker/docker-compose.yaml.tpl` 都是 app + postgres 两个服务。postgres 用官方镜像 `postgres:18.1-alpine3.23`（固定摘要），入口脚本生成密码文件、修正 `secrets`/`data`/`backups` 属主权限、传入 `shared_buffers` 等参数；数据目录挂 `./postgres:/var/lib/postgresql`，数据库进程以 uid 70 运行。
- app 默认以 root 运行（`user: "${PUID:-0}:${PGID:-0}"`），`cap_drop: ALL` 后只加 `CHOWN`、`DAC_OVERRIDE`、`NET_BIND_SERVICE`，启用 `no-new-privileges`、根目录只读；飞牛包 app 以 `TRIM_UID` 运行。Postgres 拒绝以 root 运行。
- 连接配置：`ROOMUSIC_DATABASE_URL` 必填，可配 `ROOMUSIC_DB_PASSWORD_FILE`（`backend/internal/platform/config/config.go:231`）。
- 备份恢复：`backend/internal/backup/` 调 `pg_dump`/`pg_restore`，恢复时 `DROP DATABASE`/`CREATE DATABASE` 后整库导入（`restore.go:358`、`restore.go:373`）；连接参数解析要求 URL 带主机名（`pgtools.go:107`）。app 镜像已装 `postgresql18-client`（`deploy/production/Dockerfile:122`），基础镜像 `alpine:3.23`。
- 迁移只用到 `pg_trgm` 一个扩展。
- 开发与测试用外部库：`compose.dev.yaml`、`compose.test.yaml`、`ROOMUSIC_TEST_DATABASE_URL`（`postgrestest.go:20`）、`deploy/smoke/compose.yaml`。

## Requirements

- R1 未设置 `ROOMUSIC_DATABASE_URL` 时，app 自行启动内置 Postgres 18；设置时行为与现在完全一致。
- R2 内置库只听容器内 Unix 套接字，不开 TCP 端口；参数（`shared_buffers` 等）默认值与现 compose 相同，可用 `ROOMUSIC_PG_*` 覆盖。
- R3 内置库能接管官方 postgres 18 镜像留下的数据目录和密码文件，数据完整；接管后旧容器即使再启动也碰不到真实数据。
- R4 旧 postgres 容器仍在使用数据目录时，内置库拒绝启动并给出中文提示，不损坏数据。
- R5 默认 root 和 `PUID` 非 0 两种身份都能运行；目录属主对齐、密码文件生成沿用现 postgres 入口的规则。
- R6 备份、恢复（网页发起与 CLI）、管家只读账号在内置库模式下可用；CLI 在数据库被运行中的实例占用时给出提示。
- R7 容器停止时数据库正常关闭；数据库意外退出时 app 退出并由 Docker 重启。
- R8 部署文件：`compose.prod.yaml` 与 NAS 单文件改为单容器；外部库写法保留为 `deploy/production/compose.external-db.yaml`；飞牛模板改单容器，安装包只带 app 镜像。
- R9 文档：部署说明写清新安装（单容器）、已有两容器部署照常升级、换单容器的步骤、回退方法、`docker exec` 访问数据库的方法；README 中英文、NAS 说明、开发说明、ADR 0015、架构图节点、第三方许可（补 PostgreSQL）、后端规范、下一版升级注意、飞牛商店介绍与真机清单同步更新。完整清单见 `implement.md` 第 5 步。

## Acceptance Criteria

- [ ] A1 全新单容器安装（root 与 `PUID=1000`）`/readyz` 通过，重启容器后数据仍在。（R1、R2、R5）
- [ ] A2 用外部库 compose 起实例写入数据，`down` 后换单容器文件 `up`：数据完整、目录已改名；再启动旧 postgres 容器，内置库数据不受影响。（R3）
- [ ] A3 不 `down` 直接换文件：app 拒绝启动并输出提示，旧数据目录未被改动。（R4）
- [ ] A4 内置库模式下：定时与手动备份成功；`stop` 后 `run --rm app restore <文件>` 成功；运行中执行给出提示；管家只读查询可用。（R6）
- [ ] A5 `docker stop` 后数据目录无 `postmaster.pid` 残留；杀掉数据库子进程后容器被重启并恢复服务。（R7）
- [ ] A6 外部库模式的备份、恢复、管家相关集成测试通过（未回归）。（R1）
- [ ] A7 `scripts/check-production-compose.sh`、`scripts/tests/test_fnos_package.py` 通过；飞牛包内只含 app 镜像。（R8）
- [ ] A8 `implement.md` 第 5 步列出的文档全部更新；飞牛真机清单加入“从 v0.8.26 升级后数据完整、旧 postgres 容器不再运行”。真机升级由 qlqq 执行。（R8、R9）

## Out of Scope

- SQLite；原生 fpk；Postgres 主版本升级（18 → 19）。
- 本机生产与其他老实例的切换（保留外部库，按需另做）。
- 旧 `18/docker` 空目录和旧 postgres 容器的自动清理（说明里写手动删除方法）。
- 开发、测试、冒烟 compose 改为内置库。

## Planning Record

- 选择方式：人工选择。选择人 qlqq：在选择框中定了数据库方向、老实例兼容、飞牛升级三项；2026-12-12 回复“开始”确认最终规划总结（含补全的文档清单）。
