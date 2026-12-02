# 实施计划

分支 `feat/subsonic-gaps`，从本地 `main` 开 Orca worktree，和 `scrobble-loves` 并行。用 Orca 编排。

| 步骤 | 执行者 | 依赖 | 内容 |
| --- | --- | --- | --- |
| 1 后端实现 | Codex `gpt-6.2-astra`（high） | 无 | R1–R4 后端、迁移、接口样本、规范 `subsonic-contracts.md` |
| 2 后端测试 | Codex `gpt-6.2-sol`（high） | 1 | AC1–AC4 集成测试，不改实现 |
| 3 前端 | 主代理 | 1 的接口样本 | 账号页 Subsonic 一组的密钥管理、契约登记、截图 |
| 4 验收合入 | 主代理 | 2、3 | 审阅、依赖门禁、改动包整包单测、合入 |

验证（只跑改动涉及的范围）：
- `cd backend && mise exec -- go build ./... && mise exec -- go vet ./internal/subsonic/...`
- `cd backend && mise exec -- go test ./internal/subsonic/... -count=1`
- 依赖门禁：`go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`
- 集成用例用 `ROOMUSIC_TEST_RUN` 收窄到 `TestPostgreSQLSubsonic`，以及接口样本用例。
- 前端：tsc、定向 eslint、`src/features/subsonic` 相关组件测试、`src/test/api-contract.test.ts`。

迁移号：先占 0146（`scrobble-loves` 占 0145），合入时按 main 当前值加一调整。
