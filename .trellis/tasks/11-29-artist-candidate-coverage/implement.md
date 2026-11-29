# 执行计划：重复艺人覆盖

- Orca 工作目录，分支 `qlqqs/artist-candidate-coverage`，基线本地 main。
- 后端实现 gpt-6.2-astra（high）；测试 gpt-6.2-sol（high）；前端主代理。

## 顺序

1. 后端：
   - 列表加 `kind` 与两类查询；
   - 拒绝原因只读计算；
   - 管家工具与技能说明；
   - 规范。
2. 测试代理：AC1–AC4 定向集成，接口样本。
3. 前端：分区标签、两类行与动作、受影响测试。

## 允许修改

- `backend/internal/catalog/governance/`（艺人候选相关文件）
- `backend/internal/catalog/httpapi/`（艺人候选路由）
- `backend/internal/curation/`（只限暴露只读的合并证据检查与身份建议查询）
- `backend/internal/steward/apitools/`、`backend/internal/steward/skills/admin-queues.md`（重复艺人一节）
- `.trellis/spec/backend/artist-contracts.md`
- 前端 `frontend/src/features/governance/`

## 验证（范围上限）

- 改动包单测：governance、httpapi、curation（被改的）、apitools
- 依赖门禁、`go build ./...`
- 定向集成：艺人候选列表
- 前端：artist-candidates 相关测试、tsc、eslint
