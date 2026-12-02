# 实施计划

分支 `feat/scrobble-loves`，从本地 `main` 开 Orca worktree。用 Orca 编排。

| 步骤 | 执行者 | 依赖 | 内容 |
| --- | --- | --- | --- |
| 1 后端实现 | Codex `gpt-6.2-astra`（high） | 无 | 迁移、触发器、发送循环三类同步、msid 回填、接口、上游模拟、接口样本、规范 `scrobbling-contracts.md` |
| 2 后端测试 | Codex `gpt-6.2-sol`（high） | 1 | AC1–AC6 集成测试，不改实现 |
| 3 前端 | 主代理 | 1 的接口样本 | 歌单公开开关、待同步数量、契约登记、截图 |
| 4 验收合入 | 主代理 | 2、3 | 审阅、依赖门禁、改动包整包单测、合入（先通知共用工作区的会话） |

验证（只跑改动涉及的范围）：
- `cd backend && mise exec -- go build ./... && mise exec -- go vet ./internal/scrobbling/...`
- `cd backend && mise exec -- go test ./internal/scrobbling/... ./internal/upstreammock/... -count=1`
- `cd backend && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`
- 集成用例用 `ROOMUSIC_TEST_RUN` 收窄到 `TestPostgreSQLScrobbling`，以及接口样本用例。
- 前端：tsc、定向 eslint、`src/features/scrobbling` 和 `src/app/scrobbling-settings.test.tsx`、`src/test/api-contract.test.ts`。

迁移号：最终为 0147，2026-12-02 合入 main（`2a7fb94b`）。部署要另行授权。
