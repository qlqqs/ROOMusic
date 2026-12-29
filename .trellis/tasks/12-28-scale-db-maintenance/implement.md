# 实施

通用约定见父任务的 `agent-guide.md`（`.trellis/tasks/12-28-scale-200k/agent-guide.md`）。

## 顺序

1. 实现代理：R1 → R2（Go 取值函数、启动参数、四处部署文件与校验脚本、文档）→ R3 与 R5 同一条迁移（临时编号 0196，附 `.down.sql`）→ R4 → R6 与规范同步（`deployment-environment-contracts.md`、`deployment-fnos-contracts.md`、`database-guidelines.md`、`database-migration-guidelines.md` 的迁移清单表）。
2. 测试代理（另一个）：对照 prd 验收补用例；为新迁移补 `rollbackFixtures`（若需要）；同步迁移号样本；修因有意变化而失败的旧用例（例如断言 512 或 2GB 的用例）。

## 注意

- 迁移里不写 `CONCURRENTLY`；`DROP INDEX IF EXISTS` 与 `ALTER TABLE … SET` 都可以在事务里执行。
- R3 的表名逐个核对现行迁移（以编号最大的定义为准）；不存在的表不写。
- R4 只删不属于当前构建的行；不得改变 `live_updated`、发布判断和进度统计的结果。
- 部署文件：`check-production-compose.sh` 会校验 `compose.prod.yaml` 与 `deploy/nas/compose.yaml` 的默认值和等价性，改完要跑通。

## 验证

```bash
cd backend
mise exec -- go build ./...
mise exec -- go vet ./internal/platform/... ./internal/catalog/maintenance/...
mise exec -- go test ./internal/platform/... ./internal/catalog/maintenance/... -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1
python3 ../scripts/check-specs.py
bash ../scripts/check-production-compose.sh
python3 -m pytest ../scripts/tests/test_fnos_package.py -q   # 或按文件里的运行方式
# 测试代理：定向集成用例，名字用 go test -list 核对
sg docker -c "TMPDIR=$PWD/../temp/it ROOMUSIC_TEST_RUN='^TestPostgreSQL(MigrationRollbackRoundTrip|DiagnosticsAPISamples|SystemAPIResponseSamples|InboxAPISamples)$|<新用例>' mise exec -- ../scripts/test-integration.sh"
```

## 回退

迁移带 `.down.sql`；参数可用环境变量覆盖回旧值。
