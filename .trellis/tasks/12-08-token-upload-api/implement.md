# 实施计划：令牌上传接口

## 工作目录

- 分支 `feat/token-upload-api`，基线为本地 main。用 `orca worktree create --repo path:<主仓库> --branch feat/token-upload-api --base-branch main --setup skip --name token-upload-api` 建立工作目录。
- 共用主仓库：合入前先通知其他会话。

## 步骤

1. **后端实现**（Codex `gpt-6.2-astra` high；不写新测试，只修被改动影响的已有测试）
   - 迁移（下一个空号）：放宽 scope CHECK、给 `upload_batches` 加 `token_id`、`token_name` 及 CHECK；附带 down。
   - `steward/token`：`ScopeUpload`；`Principal.TokenName`；抽出 Bearer 认证器（来源、限流、解析、校验、401/429/503），MCP 改为调用它，删掉重复代码。
   - `steward/httpapi/tokens.go`：非管理员签发 `upload` 返回 403。
   - `steward/mcp`：`upload` 范围返回 403。
   - `library/httpapi/uploads.go`：定义 `TokenAuthenticator`、`TokenCaller`，按设计分流认证；`upload.Service.Create` 接收令牌来源；`BatchInfo.token_name`。
   - `app`：装配共用限流和认证器。
   - 允许修改：`backend/internal/{steward/token,steward/mcp,steward/httpapi,library/httpapi,library/upload,app}`、`backend/migrations`、受影响的已有测试和样本。
   - 验证：`go build ./...`；`go vet` 改动包；改动包单元测试；`go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`。
2. **后端测试**（Codex `gpt-6.2-sol` high，在 1 完成后，同一工作目录）
   - 单元或集成测试覆盖 A1–A5：令牌分流（admin read_write、admin upload、read、member、无效、过期、吊销、429 共用计数）；Cookie 路径与同源不变；MCP 拒绝 upload 令牌；成员签发 upload 被拒；批次的 `token_name` 和吊销后仍保留；迁移往返。
   - 重录样本：令牌列表、上传批次、最近上传、诊断 `migration_version`。
   - 验证：按 `ROOMUSIC_TEST_RUN` 收窄到新增用例，再加上 `^TestPostgreSQL.*Upload`、`^TestPostgreSQL.*(Steward)?Token`、`MCP` 相邻用例，以及迁移往返用例；APISamples 定向用例。
3. **前端**（主代理，可以和 2 并行，以 1 定下的样本为准）
   - 令牌界面“仅上传”选项、范围标签、签发后的说明；最近上传图标与提示；双语文字。
   - 解码器和类型；更新相关测试（`app/tokens.test.tsx`、`app/agent-settings.test.tsx`、上传页测试；按 `grep -rln read_write frontend/src` 找出写死范围的测试）。
   - 验证：相关 Vitest 文件、`npx vitest run src/test/api-contract.test.ts`、`npm run typecheck`。
   - Playwright 截图（e2e 模拟接口，临时目录构建，自起端口），给 qlqq 确认。
4. **文档**（主代理）
   - `docs/upload-api.md`：流程、鉴权、错误码、bash 示例（stat 列清单、jq 建批次、dd 分块 PUT、409 续传、轮询状态）。
   - `docs/steward-mcp.md` 令牌一节补“仅上传”。
   - bash 示例：`bash -n`，有 shellcheck 时也跑；再在本地隔离开发实例（独立 Compose 项目名、合成音频）上实际跑通一次。
5. **规范更新**：`library-upload-contracts.md`（认证分流、`token_name`）、`steward-runtime-contracts.md` 第 14 节（`upload` 范围、共用认证器与限流、MCP 403）。
6. **合入前门禁**：依赖门禁、改动包整包单测、前端契约测试与 typecheck；记下发版说明要写的条目（新增“仅上传”令牌、迁移号）。

## 审查节点

- 1 完成后：检查有没有改到允许范围以外的文件，确认认证器只有一处实现，MCP 行为不变（除 upload 403 外）。
- 3 完成后：截图经 qlqq 确认才合入。

## 回滚点

- 迁移 down 往返测试通过后才合入。功能出问题时整个分支回退，down 会删除“仅上传”令牌。
