# 执行计划：选定的外部对应不再核对

- 一个 Orca 工作目录，分支 `qlqqs/selection-no-check`，基线本地 main 最新（含 8794084f 规则 120）。
- 后端：
  - 实现代理 gpt-6.2-astra（high）：跨点名两条路径，涉及写入计划；
  - 测试代理 gpt-6.2-sol（high）。
- 前端（主代理）：删提示与注释。

## 顺序

1. 后端实现：按 design.md 改 `prepareSelected`，新增 `selectedPairs`，调整 `RequireAll` 与来源说明，删除无调用方的点名核对函数。
2. 规范：改写 `curation-contracts.md` 第 2.6 节相关段落；改写管家技能中相关句子。
3. 测试代理：补 AC1–AC7 的单元或集成用例，修掉因行为变化而过时的点名用例（拒绝类用例改为期望写入）。
4. 前端：
   - `match-candidates.tsx` 去掉 `insufficient_corroboration` 提示；
   - `conflict-detail.tsx:366` 相关分支删除；
   - `endpoints.ts`、`decoders.ts` 的注释改写。

## 允许修改

- `backend/internal/curation/program/`
- `backend/internal/curation/`（仅 `external_link.go` 的 `RequireAll` 语义，如需要）
- `backend/internal/curation/stewardtools/`、`backend/internal/steward/skills/admin-queues.md`（仅相关句子）
- `.trellis/spec/backend/curation-contracts.md`
- 前端 `frontend/src/features/curation/`

## 验证（范围上限）

- 单元测试：
  ```sh
  cd backend && mise exec -- go test ./internal/curation/program/... ./internal/curation -count=1
  ```
- 依赖门禁 `TestPackageDependencyDirections` 与 `go build ./...`。
- 定向集成：用 `ROOMUSIC_TEST_RUN` 收窄到点名、外部编号点名、撤销恢复冲突的用例。
- 前端：`match-candidates`、`conflict-detail` 相关测试文件，tsc、eslint。

## 回滚

- 单独提交；无迁移。
