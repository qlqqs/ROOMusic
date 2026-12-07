# 实施：管家只读诊断

## 顺序

1. 后端实现（Codex，复杂任务模型）
   - 迁移：屏蔽表的 `_masked` 视图与 down 迁移；同步诊断样本的 `migration_version`。
   - 启动同步：只读账号、随机密码、账号属性、授权（`backend/internal/platform/postgres` 下新文件，由 app 启动在迁移后调用）。
   - 只读连接池：从 `ROOMUSIC_DATABASE_URL` 复制主机、端口、库名、search_path，换成只读账号与内存密码。
   - 五个工具（design.md 第 1、3、4、4a 节）及注册。
   - 发布的 compose（`compose.prod.yaml`、`deploy/nas/compose.yaml`）挂部署目录、加 `ROOMUSIC_DEPLOY_DIR`；部署说明与下个版本的升级注意写明“换新 compose 后管家才能读部署文件”。
   - `get_system_status` 的连接池信息里加只读池一项。
2. 后端测试（Codex，另一个子代理，一般任务模型）
   - 合同测试：凭据样式的列都已登记；屏蔽视图与屏蔽表一致。
   - 集成：只读账号不能写（INSERT/UPDATE/DDL 报权限或只读错误）；`RESET ROLE`、`set_config('role',...)`、`SET SESSION AUTHORIZATION` 无法取得更高权限；直接查屏蔽表报 `42501`，查 `_masked` 视图看不到原值；多语句被拒；超时生效；`pg_stat_activity` 能看到另一连接在等 advisory lock 及等待时长。
   - 单元：环境变量与 `.env`/YAML 屏蔽；mountinfo 与 CapEff 解析；部署目录拒读清单；数据目录越界、符号链接逃逸、`instance.key` 拒读、二进制只给元数据；goroutine 归并与等待时间解析。
3. 主代理：ADR 0005 修订；管家技能里加“查程序问题”的读取顺序（先 `get_scan_status`/日志，再运行现场和 `pg_stat_activity`，再查表）；工具描述。
4. 审阅合入：检查越界改动，跑合入门禁；在生产上验收（部署需用户授权）。

## 验证命令（范围上限）

- `cd backend && mise exec -- go test ./internal/platform/... ./internal/steward/... -count=1`
- `ROOMUSIC_TEST_RUN='<新增集成用例名前缀>' ./scripts/test-integration.sh`
- `cd backend && mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestStewardAPIRouteCoverage|TestAPISamples.*)$' -count=1`
- 迁移往返：按名字定向运行现有迁移 up/down 用例

## 验收（生产，只读）

- 管家用 `query_database` 查到扫描记录与 `pg_stat_activity`；查 `users` 报权限错误，查 `users_masked` 只看到 `password_hash_present`。
- 管家用 `get_runtime_snapshot` 看到扫描相关 goroutine。
- 管家读不到 `steward/instance.key` 内容。
- 换新 compose 后，管家能读 `/deploy/compose.yaml`，`.env` 密钥值被屏蔽。
- 部署前验证：`docker compose -f compose.prod.yaml config` 通过；按 AGENTS.md 用独立 Compose 项目名验证容器启动。

## 风险与回滚点

- 启动同步失败不能阻断应用启动：记 WARN，五个工具里依赖只读池的 `query_database` 不可用（`Available` 返回 false），其余照常。
- 回滚点：去掉工具注册；down 迁移删除视图。
