# 执行计划

分工：主代理规划、审阅、合入；诊断与测试、实现由不同的 Orca Codex 子代理完成（Run `run_4204fa0a7764`）。不允许子代理提交 Git。

工作目录：`/home/qlqq/workspace/.worktrees/ROOMusic/ROOMusic/curation-db-cpu`，分支 `task/curation-db-cpu`，基于本地 main `f1a0746a`。

## 步骤

1. **诊断（测试代理）**：已完成，含变体轮。报告 `temp/curation-db-cpu/before.md`。

2. **实现（实现代理，gpt-6.2-astra high）**
   - 顺序：R3 可整理性检查 → R5 连接关闭 JIT → R4 删死分支 → R2 艺人家族按需展开 → R6 compose、校验脚本与部署合同 → `database-guidelines.md` 记 JIT 约定。
   - 允许改动：`backend/internal/curation/`、`backend/internal/catalog/`（艺人家族构造及其调用方、`read_transaction.go`）、`backend/internal/personal/service.go`、`backend/internal/platform/postgres/migrate.go`、`steward_reader.go`、`compose.prod.yaml`、`deploy/nas/compose.yaml`、`scripts/check-production-compose.sh`、`.trellis/spec/backend/` 相关合同。不写新测试，不改诊断测试。
   - 验证：`cd backend && go build ./... && go vet ./internal/curation/... ./internal/catalog/... ./internal/platform/postgres/... ./internal/personal/...`；改动包单元测试 `go test ./internal/curation/... ./internal/catalog/... ./internal/platform/postgres/... ./internal/personal/...`（无测试库时集成用例自动跳过）；`./scripts/check-production-compose.sh`。

3. **测试补充与复测（测试代理，沿用第 1 步代理）**
   - 新增集成用例（A4）：本地辅助项关联发行含播客标签、无在库曲目、未稳定发行时不被选出，全部可整理时被选出；release_merge 候选不可整理时不被选出；进度统计计数与改前一致；艺人家族按需展开与全库构造对同一批艺人结果一致（含 A→B→C 链）；应用连接 `SHOW jit` 为 off。
   - 重跑诊断，`after.md`。
   - 定向集成验证：新增用例名，加上按 `grep -rln` 找到的现有相关用例（`PendingItem|ModelQueue|ModelKind|CurationProgress|ArtistMedia|LocalCleanup|StewardReader`）。

4. **验收与合入（主代理）**
   - 对照 A2–A6 核对 before/after 报告与测试结果。
   - 合入前门禁：`go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`；改动包整包单测。前端未改，不跑前端。
   - 共用主仓库：合入前先通知其他会话。

## 回退点

- 第 2 步每项单独成块，可单独撤回；无迁移。
