# 实施

通用约定见父任务的 `agent-guide.md`。

依赖：“调度”（`retry.failed_at`、`retry.since`、插件游标保留 `retry`、每天重试）和“扫描”（`curation/unlisted.go`、`curation/redo_stages.go`）合入集成分支后开始。

## 顺序

1. 后端实现代理：设计第 1 至 6 节和后端合同。不写新测试，不改管家说明。
2. 主代理：前端（第 7 节）、管家说明（第 8 节）、前端规范。后端接口定下来后与第 3 步并行。
3. 测试代理（另一个）：对照 prd 验收补用例，录接口样本。
4. 主代理：前端契约测试、组件测试、三种宽度的截图核对。

## 现成的复现

在主仓库 `temp/curation-review-20261228/` 下，用例 `PasteByState`，日志 run17。四种状态各跑一遍来源对照、粘贴预览、粘贴、重查、忽略。

## 会受影响的用例

- 样本：`inbox/open*.json`、`curation/match-results*.json`、`inbox-sources/*.json`、后台队列样本。
- `TestPostgreSQLInboxAPISamples`、`TestPostgreSQLInboxSourcesAPISamples`、`TestPostgreSQLInboxRecheck`、`TestPostgreSQLCurationMatchDismissal`、`TestPostgreSQLCurationUnmatchedDismissal`、`TestPostgreSQLStewardReviewDismissMatchConflictEvidence`、`TestPostgreSQLStewardAdminQueuesDismissalPlan`、`TestPostgreSQLInboxStewardTool`、`TestPostgreSQLCatalogIndexesCorrectionSummaryAndInboxParity`。
- `steward/skills/admin_queues_test.go`、`steward/apitools/tools_test.go`、`preview_test.go`、`TestStewardAPIRouteCoverage`、`TestAPIEnums`。

用例名以仓库里的实际名字为准，只跑改动影响到的。

## 验证

```bash
cd backend
mise exec -- go build ./...
mise exec -- go vet ./internal/curation/... ./internal/inbox ./internal/steward/... ./internal/app
mise exec -- go test ./internal/curation/... ./internal/inbox ./internal/steward/... -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestStewardAPIRouteCoverage)$' -count=1
python3 ../scripts/check-specs.py
ROOMUSIC_TEST_RUN='<用例名>' ../scripts/test-integration.sh

cd ../frontend
mise exec -- npm run typecheck
mise exec -- npx vitest run src/test/api-contract.test.ts src/app/inbox.test.tsx src/app/inbox-release.test.tsx <改动文件旁的测试>
```

## 回退

无迁移。旧代码不认识 `query_error` 这个列表状态，但旧后端也不会返回它。确认不匹配时补的“没认出”结论是普通结论，旧代码能读、能撤销。
