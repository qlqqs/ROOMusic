# 执行计划

## 分工

- **后端实现：** Codex `gpt-6.2-sol`（high），worktree `media-family-be`，分支 `feat/media-family`，基线 main。
- **后端测试：** 另一个 Codex `gpt-6.2-sol`（high），在同一 worktree，实现完成后进行。
- **前端：** 主代理在 worktree `media-family-fe`，分支 `feat/media-family-fe`。
- 子代理不提交 Git，由主代理审阅、提交、合并。

## 步骤

1. 后端实现（design 第 1 节）。
   - 只允许改动：`backend/internal/curation/program/` 的非测试文件、`.trellis/spec/backend/curation-contracts.md`；
   - 不写新测试，只修因行为变化而失败的已有测试；
   - 验证：`cd backend && go build ./... && go test ./internal/curation/program/`。
2. 后端测试。
   - 单测：`match_media_test.go`，覆盖对照表和 `versionCandidates`；
   - 集成：在 `program` 包新增 `release_rule_113_integration_test.go`，覆盖验收 A1–A6，样本用合成数据；
   - 验证：`go test ./internal/curation/program/`；`ROOMUSIC_TEST_RUN='Rule113|MediaFamily' ./scripts/test-integration.sh`。
3. 前端（design 第 2 节）。
   - 改 `format.ts`、`version-nav.tsx`、`comparison.ts`；
   - 补测试：`format.test.ts`、`comparison.test.ts`，以及 `album-detail.test.tsx` 的侧栏和版本标签，覆盖 A7、A8；
   - 前端与后端互不依赖，可以并行；
   - 验证：`cd frontend && npm run lint && npm run typecheck && npx vitest run src/features/catalog src/app/album-detail.test.tsx src/app/version-comparison.test.tsx`。
4. 审阅合入。
   - 合入 main 前跑依赖门禁 `go test ./internal/app/ -run TestPackageDependencyDirections`，以及改动包的整包单测：`go test ./internal/curation/program/ ./internal/app/`；
   - 前端跑 `npm run test` 全套。
5. ADR 0010 第 7 节注明；规范按第 1.5 节核对。
6. 生产上线（已有授权：生产上验）。
   - 先备份，`pg_restore --list` 确认可读；
   - 部署后快照识别结论，逐张核对组级匹配中 web 副本的选版（A9）；
   - 用只读账号看侧栏和版本标签的显示。

## 回滚点

- 后端合并提交可以单独回退；规则版本回到 112 即可。
- 前端合并提交可以单独回退。
