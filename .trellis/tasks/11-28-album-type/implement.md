# 执行计划

## 分工

- **后端实现：** Codex `gpt-6.2-astra`（high）。
  - 改动跨扫描、迁移、整理、修正、接口几层，按复杂任务派。
  - worktree `album-type-be`，分支 `feat/album-type`，基线 main。
- **后端测试：** 另一个 Codex `gpt-6.2-sol`（high），在同一 worktree，实现完成后开始。
- **前端：** 主代理负责。
  - worktree `album-type-fe`，分支 `feat/album-type-fe`；
  - 接口形状按 design 第 5 节先定好，与后端并行。
- 子代理不提交 Git，由主代理审阅、提交、合并。

## 步骤

1. **后端实现**，按 design 第 1–5 节。
   - 允许改动：`backend/` 的非测试文件，新增迁移 0115（含 down），`.trellis/spec/backend/` 的相关合同；
   - 不写新测试，只修因行为变化而失败的已有测试；
   - 验证：`cd backend && go build ./... && go vet ./...`，再跑改动包的单测（不连库）。
2. **后端测试**，覆盖 A1–A7。
   - 单测：
     - 类型表的规范化与校验；
     - 标签解析，包括 `Mixtape/Street` 和大小写；
     - `missingFields` 的 MusicBrainz 优先；
   - 定向集成：新文件 `*album_type*_integration_test.go`，样本用合成数据；
   - 验证只按名字收窄：`ROOMUSIC_TEST_RUN='AlbumType' ./scripts/test-integration.sh`，不跑整包。
3. **前端**，按 design 第 5 节。
   - 改动：
     - `governance/api/decoders.ts`、`field-draft.ts`、`edit-release-dialog.tsx`，以及新的类型选择组件；
     - `catalog/api/decoders.ts`、`format.ts`；
   - 补测试：`format.test.ts`、`field-draft` 的测试、编辑对话框的测试，以及 `album-detail.test.tsx` 侧栏，覆盖 A8、A9；
   - 验证：`npm run lint && npm run typecheck && npx vitest run <改动文件对应的测试>`。
4. **审阅合入。**
   - 依赖门禁：`go test ./internal/app/ -run TestPackageDependencyDirections`；
   - 子代理已跑过的单测和定向集成用例不复跑；合并有冲突时只跑冲突文件影响的用例；
   - 前端只跑改动文件对应的测试，不跑 `npm run test` 全套。
5. **文档。**
   - ADR 0010 第 3 节注明：专辑类型的显示值来自 MusicBrainz 和标签，修正层的仍只供识别；
   - 整理合同补 `album_type` 字段。
6. **生产上线**（已有授权：生产上验）。
   - 先备份，用 `pg_restore --list` 确认可读；
   - 部署后观察：
     - 重新解析完成；
     - 补齐项跑完，已匹配发行有类型的比例、请求数；
   - 抽查（A10）：
     - 几张单曲、EP、现场专辑；
     - 一张未匹配但标签带类型的专辑。

## 回滚点

- 后端合并提交可以单独回退，迁移 0115 有 down。
- 前端合并提交可以单独回退。前端对缺 `album_types` 的旧接口要按空数组处理，所以先回退后端不会报解码错误。
