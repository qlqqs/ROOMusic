# 执行计划

分工：后端实现派 Orca Codex（gpt-6.2-sol，high），后端测试另派一个 Codex；前端由主代理实现。工作目录用 `orca worktree create` 建任务分支 `task/model-context-window`，基线 main。

## 步骤

1. 后端实现（Codex A）
   - 迁移 0186 与回退（0185 被别的任务占用）。
   - 设置读写、HTTP、管家工具与预览标签。
   - 输出上限传到修正、试填、判断、诊断四处。
   - 修正超长拒收归入 `request_budget`。
   - 调高上限时重开搁置的修正范围。
   - `context_hint` 文案。
   - 自检：`go build ./...`、`go vet` 改动包；不写新测试。
2. 后端测试（Codex B，实现完成后）
   - `internal/curation` 设置更新：上限调大才重开 `request_budget`、`output_limit` 修正范围；不该重开的不动。
   - `internal/curation/model` 修正批次：上游 `content_too_long` 拆半、单项搁置、模型状态不变。
   - `internal/steward/runtime` / `httpapi`：输出上限与日额度、本项额度取小，为空时不设。
   - 迁移往返用例。
3. 前端（主代理）：DTO、解码器、“上下文长度”卡片收纳发送与回复两项、文案；`pnpm typecheck` 与改动组件的测试；截图给 qlqq 看。
4. 规范：`curation-contracts.md`（462、622、677、679 行附近）、`database-guidelines.md`、前端 `interface-layout-guidelines.md:174`、`state-management.md:61`。

## 验证命令（范围上限）

- `go test ./internal/curation/... ./internal/steward/runtime/... ./internal/steward/httpapi/... ./internal/app/...`：只跑改动包，按用例名收窄。
- 迁移往返与依赖门禁：按 `docs/development-environment.md` 的合入前门禁执行。
- 前端：`pnpm typecheck`；改动组件与解码器的测试；契约测试（动了样本）。

## 回滚点

- 迁移 0185 独立可回退；各步骤分别提交，按提交回滚。
