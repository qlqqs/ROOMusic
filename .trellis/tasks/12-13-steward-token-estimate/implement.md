# 实施计划

工作目录：Orca worktree，分支 `fix/steward-token-estimate`，基线本地 `main`。后端交 Codex（实现与测试分开），前端主代理自己做。

## 顺序

1. **后端实现（Codex，gpt-6.3-astra high）**——设计 §1–§4 的后端部分：
   - `steward/provider/client.go` 估算重写与计数拆分。
   - `steward/runtime`：`EndContextTooSmall`、`fitConversationBudget` 分支、`Runner.EstimateFirstTurn`。
   - `steward/httpapi`：`required_context`、`BackgroundContextWindow`、模型窗口查找抽共用函数。
   - `curation`：`EffectiveRequestBudget`、`modelConditions` 封顶、`ModelProgress` 新字段与提示、`StopLongInputs` 快照与新原因。
   - `app/steward_diagnosis.go` 封顶；`app` 装配。
   - 更新受影响的现有测试中写死的估算值；不写新测试。
2. **后端测试（另一 Codex，gpt-6.2-sol high）**：AC1（夹具比例）、AC2（`context_too_small` 与原流程）、AC3（设置返回所需大小）、AC4（封顶取值三种情况）、AC5（进度字段、停项原因）、AC6（上限变化不停项）。录 `steward/event-context-too-small.json` 与设置、进度接口样本（录样本前通知共用主仓库的其他会话）。
3. **前端（主代理）**：`decoders.ts`（`context_too_small`、`required_context`、进度新字段）、`run-ended.tsx` 标题、`probe-result.tsx` 上下文一行与提示、`curation-model-section.tsx` 实际上限显示、中英文文案。用 Playwright 截图给 qlqq 看。
4. **审阅与合入**：检查越界改动；依赖门禁；改动包单测；定向集成用例；前端改动文件对应测试、typecheck、契约测试。

## 验证命令（范围上限）

- `cd backend && go test ./internal/steward/provider/ ./internal/steward/runtime/ ./internal/curation/ ./internal/curation/model/`
- 定向集成：`go test ./internal/steward/httpapi/ -run 'FillTrial|Settings|ContextTooSmall'`、`go test ./internal/app/ -run '<新增用例名>|StewardReport|CurationModel.*Budget'`（按实际用例名收窄）
- 依赖门禁：按 `docs/development-environment.md` 的门禁命令。
- 前端：`npx vitest run <改动文件对应测试>`、`npm run typecheck`、接口契约测试。

## 回滚点

- 无迁移；回退本任务提交即可。
- 估算系数是唯一会影响已上线整理批次大小的改动，可单独回退 `client.go`。
