# 执行计划

工作目录：Orca worktree，分支 `feat/embedded-postgres`，基线 `main`。子代理不提交 Git；主代理审阅后合入。改动范围外的文件不得修改。

## 分工（Orca 编排）

| 任务 | 执行 | 模型 | 依赖 |
|---|---|---|---|
| T1 后端：内置库包、模式判定、URL、备份连接、主程序与 CLI 接入 | Codex | gpt-6.3-astra（high） | — |
| T2 镜像与部署：Dockerfile、入口脚本、hba、三份 compose、飞牛模板与打包、检查脚本 | Codex | gpt-6.3-astra（high） | — |
| T3 测试：Go 单测、`scripts/test-embedded-db.sh` 镜像级场景、检查脚本用例 | Codex（与 T1、T2 不同代理） | gpt-6.2-sol（high） | T1、T2 |
| T4 文档：部署说明、NAS 说明、README、规范、升级注意、飞牛真机清单 | 主代理 | — | T1、T2 |

## 步骤

1. T1 `backend/internal/platform/postgres/embedded/`：目录状态判定（design 第 5 节四种情况）、`initdb`、启动、就绪、停止、意外退出；`config` 增加内置库模式与 `ROOMUSIC_PG_*` 参数；`config.DatabaseURL()` 内置库 URL；`backup.connectionArguments` 接受套接字；`cmd/roomusic/main.go` 与 CLI 子命令接入。允许修改：`backend/internal/platform/postgres/`、`backend/internal/platform/config/`、`backend/internal/backup/pgtools.go`、`backend/cmd/roomusic/`。
2. T2 `deploy/production/Dockerfile`（`postgresql18`、`postgresql18-contrib`、`su-exec`、入口脚本、hba）；`deploy/production/entrypoint`；`compose.prod.yaml` 单服务、`deploy/production/compose.external-db.yaml`、`deploy/nas/compose.yaml`；`deploy/fnos/`（模板、resource、打包脚本 `scripts/build-fnos-fpk.sh`）；`scripts/check-production-compose.sh`、`scripts/tests/test_production_deployment.py`、`scripts/tests/test_fnos_package.py` 按新结构调整；`.github/workflows/ci.yml` 里从 `compose.prod.yaml` 读 `x-postgres-image` 的版本一致性检查改为读外部库文件，并新增“镜像内 Postgres 服务端与客户端主版本等于钉死镜像主版本”的检查；`.env.prod.example` 去掉单容器不再用的 `ROOMUSIC_DB_PORT`、`ROOMUSIC_POSTGRES_CONTAINER_NAME`（外部库文件的说明里保留）。能力集合以实测最小集合为准。
3. 主代理审 T1、T2，合到任务分支。
4. T3 写测试并运行；镜像级脚本使用独立临时目录（`temp/` 下）和唯一 Compose 项目名，结束只清理自己创建的容器、网络和目录。
5. T4 文档（主代理）：
   - 安装说明：`README.md`、`README.en.md` 安装段（“数据都在 `secrets/`、`postgres/`…”与“应用和数据库的默认容器名”两句）；`deploy/production/README.md`（单容器为主，新增“已有两容器部署”一节：照常升级、换单容器步骤、回退、旧容器与空目录手动清理、`docker exec` 进数据库、CLI 恢复先 `stop`）；`docs/install-nas.md`（第 3 行“两个容器”、极空间图形向导分建两个容器、PUID 改法、排错表的密码文件与 `PG_SHARED_BUFFERS` 两行、旧项目迁移段）。
   - 开发说明：`docs/development-environment.md` 第 104 行“开发、测试与生产的 PostgreSQL 使用同一个钉死镜像”改为生产内置库用 Alpine 包、主版本由 CI 校验一致。
   - 架构：新增 `docs/architecture/adr/0015-embedded-database.md`（内置库与外部库并存、接管规则、不做 SQLite 的理由），在 `architecture-decisions.md` 的 ADR 索引登记；`architecture.html` 的 PostgreSQL 18 节点注明“默认内置于应用容器，也可连外部库”。
   - 许可：`THIRD-PARTY-NOTICES.md` 补 PostgreSQL（PostgreSQL License），`deploy/production/licenses/` 放许可原文。镜像早已带 `postgresql18-client` 却未列出，这次一并补上。
   - 规范：`.trellis/spec/backend/deployment-environment-contracts.md`（生产 Compose、凭据、挂载、能力集合、飞牛模板差异清单、CI 检查各段）、`backup-management-contracts.md`（内置库下 CLI 恢复须先停止应用）。
   - 发版：升级注意写在任务目录 `release-notes-draft.md`，发版时并入下一版 `docs/releases/v<版本>.md`（该文件可能由其他会话同时编写，不在本分支新建）。
   - 飞牛：`store/device-checklist.md` 加“单容器版”一节；`store/listing.md` 的审核说明首个上架包仍是 v0.8.26 两容器版，替换文字放在 `release-notes-draft.md`，上架单容器版时再改。
   - 不用改：官网 `roomusic-site`（只有 `curl compose.prod.yaml`、`up`、`pull && up` 三条命令，单容器下不变）。
   - 不属于文档、发版时处理：issue #1、#2 的回复（草稿已给 qlqq）。
6. 合入前门禁（按记忆“合入前跑依赖门禁”）：依赖门禁、改动包整包单测、`scripts/check-production-compose.sh`、`python3 scripts/tests/test_fnos_package.py`、`scripts/test-embedded-db.sh`；推分支跑 CI 全量后再合 main。

## 验证命令（范围上限）

```bash
(cd backend && go test ./internal/platform/postgres/... ./internal/platform/config/... ./internal/backup/... ./cmd/roomusic/...)
scripts/check-production-compose.sh
python3 scripts/tests/test_fnos_package.py
sg docker -c scripts/test-embedded-db.sh
ROOMUSIC_TEST_RUN='TestPostgreSQL.*(Backup|Restore|Steward)' ./scripts/test-integration.sh   # 外部库路径未回归
```

## 风险与回滚点

- 接管兼容性（Alpine 包与官方镜像数据目录）：test-embedded-db 场景 2 实测；不通过则改为从官方镜像复制服务端文件。
- 能力集合与 `no-new-privileges` 下的降权：场景 1 两种身份实测。
- 飞牛升级时旧容器是否被移除：真机清单；未移除时第 5 节规则拒绝启动，不损坏数据。
- 回滚点：T1 与 T2 分别独立提交；外部库路径不改动。

## start 前检查

- `implement.jsonl`、`check.jsonl` 已填规范条目。
- qlqq 已确认最终规划总结。
