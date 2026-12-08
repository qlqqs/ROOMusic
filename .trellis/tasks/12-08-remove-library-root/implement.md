# 实施计划：移除曲库目录

## 分工

- 后端实现：Codex `gpt-6.2-astra`（high，跨 library/catalog/迁移）。
- 后端测试：另一个 Codex `gpt-6.2-sol`（high），在实现完成后补集成测试，不改实现代码。
- 前端：主代理自己做；界面定稿前用 Orca 内嵌页面给 qlqq 看截图。
- 用 Orca 编排（实现 → 测试有先后依赖），工作目录 `orca worktree create`，分支 `feat/remove-library-root`，基线 `main`。子代理不提交 Git。

## 步骤

1. 后端实现（Codex 实现代理）
   - 迁移：`library_root_operations` 操作类型检查约束加 `remove`（up/down），编号取实现时最新号。
   - `apicontract`：操作类型常量、`scan_running` 错误码。
   - catalog 侧删除入口：按 `design.md` 第 3–9 步实现，复用 `cleanupReplacedSources` 的锁序与清理列表写法；先写断言查询确认 root 发行不含其他目录曲目。
   - library 侧 `RemoveRoot`：幂等、协调锁、状态校验、调用 catalog 入口、写操作记录、删目录、提交后 `Discard` 封面。
   - httpapi：`DELETE /api/v1/library-roots/{id}` 路由与处理函数；`routes_test.go` 路由表加一行。
   - 允许修改：`backend/internal/library/**`、`backend/internal/catalog/**`（仅新增删除入口所需）、`backend/internal/apicontract/**`、`backend/internal/app/routes*.go`、`backend/migrations/**`。
   - 验证：`go build ./...`、`go vet` 改动包、改动包单测、`routes_test`。
2. 后端测试（Codex 测试代理）
   - 集成测试覆盖 PRD 验收 A1–A8（合成数据，A8 用临时目录真实扫描）；撤销已删对象的 revert 走“目标不存在”一条用例。
   - 用 `ROOMUSIC_TEST_RUN` 只跑新增用例与 `RootOperation`/`Relocate` 相关已有用例。
3. 前端（主代理）
   - `endpoints.ts`、`decoders.ts`、`use-root-commands.ts`、`root-table.tsx`、新 `remove-root-dialog.tsx`、`messages.ts`（中英）、操作历史标签。
   - 测试：`library-roots.test.tsx` 加菜单仅对已停用目录显示、确认框文案、成功与不确定失败重试；`fake-library.ts` 补 DELETE。
   - 验证：改动测试文件的 vitest、`typecheck`、前端契约测试（动了 API 样本时）。
   - 截图给 qlqq 看确认框与菜单。
4. 规范与文档
   - `.trellis/spec/backend/library-scan-contracts.md` §2/§3 加移除接口、幂等指纹、错误码与删除范围。
   - ADR 0003 第一节“目录新增、停用、恢复是窄实现”补“移除”。
5. 合入前
   - 依赖门禁与改动包整包单测（见记忆 merge-run-dependency-gate）；迁移号与共用主仓库其他会话核对后再合。

## 回滚点

- 后端提交与前端提交分开；迁移只改检查约束，down 先删 `remove` 记录再还原约束。
