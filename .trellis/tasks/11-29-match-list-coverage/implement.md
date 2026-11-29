# 执行计划：外部匹配列表覆盖

- Orca 工作目录，分支 `qlqqs/match-list-coverage`，基线本地 main。
- 后端实现 gpt-6.2-astra（high）；测试 gpt-6.2-sol（high）；前端主代理。

## 顺序

1. 后端：去闸门、未匹配列表接口、确认不对应与点名对未匹配放开、管家接口工具与技能说明、规范。
2. 测试代理：AC1–AC5 定向集成，接口样本。
3. 前端：未匹配标签、列表与详情、点名组件抽取、受影响测试。

## 允许修改

- `backend/internal/curation/`（列表、进度、待办、确认不对应、httpapi 路由）
- `backend/internal/curation/program/`（只限点名对 `unmatched` 放开，如需要）
- `backend/internal/catalog/curation_disc.go`（只限删除无调用方的常量）
- `backend/internal/steward/apitools/`、`backend/internal/steward/skills/admin-queues.md`（外部匹配一节）
- `backend/migrations/`（仅确需放宽约束时）
- `.trellis/spec/backend/curation-contracts.md`
- 前端 `frontend/src/features/curation/`、`frontend/src/app/`（路由与测试）

## 验证（范围上限）

- 改动包单测：`./internal/curation/... ./internal/steward/apitools/...`
- 依赖门禁、`go build ./...`
- 定向集成：冲突列表、进度、未匹配列表、确认不对应、点名
- 前端：matches 相关测试、tsc、eslint
