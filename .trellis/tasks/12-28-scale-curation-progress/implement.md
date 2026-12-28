# 实施

通用约定见父任务的 `agent-guide.md`（`.trellis/tasks/12-28-scale-200k/agent-guide.md`）。

## 顺序

1. 实现代理：R1 → R4 → R3 → R2（先在小样本测试库上看计划，再定索引）→ 同步规范。
2. 测试代理（另一个）：对照 prd 验收补用例；为新迁移补 `rollbackFixtures`（若需要）；同步迁移号样本。

## 验证

```bash
cd backend
mise exec -- go build ./...
mise exec -- go vet ./internal/curation/... ./internal/app/... ./internal/sources/...
mise exec -- go test ./internal/curation/... ./internal/sources/... -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*|TestBackgroundQueues.*)$' -count=1
python3 ../scripts/check-specs.py
sg docker -c "TMPDIR=$PWD/../temp/it ROOMUSIC_TEST_RUN='^TestPostgreSQL(MigrationRollbackRoundTrip|DiagnosticsAPISamples|SystemAPIResponseSamples|InboxAPISamples)$|<列表与进度用例>' mise exec -- ../scripts/test-integration.sh"
```

## 回退

迁移带 `.down.sql`；回到旧版本即可。
