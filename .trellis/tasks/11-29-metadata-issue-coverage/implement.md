# 执行计划：元数据问题覆盖

- Orca 工作目录，分支 `qlqqs/metadata-issue-coverage`，基线本地 main（含 0137）。
- 后端实现 gpt-6.2-astra（high）；测试 gpt-6.2-sol（high）；前端主代理。

## 顺序

1. 后端实现：迁移 0138（含 down）、governance 读取与核对、apicontract、管家工具枚举与说明、规范。
2. 测试代理：
   - 关注项投影的定向集成用例（AC1–AC5）；
   - 问题列表与核对；
   - 接口样本。
3. 前端：新类别、详情动作、文案、受影响测试。

## 允许修改

- `backend/migrations/`（新迁移）
- `backend/internal/catalog/governance/`
- `backend/internal/apicontract/`
- `backend/internal/catalog/stewardtools/`、`backend/internal/steward/apitools/`、`backend/internal/steward/skills/admin-queues.md`（元数据一节）
- `.trellis/spec/backend/issue-review-contracts.md`、`.trellis/spec/backend/curation-contracts.md`（相关条文）
- 前端 `frontend/src/features/governance/`、`frontend/src/features/steward/`

## 验证（范围上限）

- 改动包单测：`./internal/catalog/governance/... ./internal/apicontract/... ./internal/catalog/stewardtools/... ./internal/steward/apitools/...`
- 依赖门禁、`go build ./...`
- 迁移与投影的定向集成（`ROOMUSIC_TEST_RUN` 收窄）
- 前端：issues 相关测试、tsc、eslint
