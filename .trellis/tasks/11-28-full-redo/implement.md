# 执行计划：全库重做

## 前置

- `task/integration-1128` 已合入 main（迁移 0126–0129）。从最新 main 建 `task/full-redo` 工作目录（`orca worktree create`）。
- 迁移编号 0132：0131 由 task/correction-owner（模型修正只认范围当前轮次）先合入 main，本分支在它合入后基于新 main 继续。

## 分工（Orca 编排，实现与测试由不同子代理）

| 步 | 内容 | 实现 | 测试 | 依赖 |
|---|---|---|---|---|
| S1 | 迁移 0132：两个 `redo_requested_at`、`rejudge` kind 与索引、`decision_operation_id` 及回填、`curation_redo_runs`；down 把 `kept` 改回 `undetermined` | sol | sol：往返迁移测试 | — |
| S2 | 全部重新修正（`correction_api.go`、`correction_scopes.go`、`correction_write.go`、`model/scheduler.go`、handlers） | sol | sol | S1 |
| S3 | `kept` 结论与方式一（`model_failures.go`、`stewardtools/verification.go`、`stewardtools/tools.go`、`app/curation_model.go`、`recheck.go`、`local_items.go`、`work_states.go`） | astra | sol | S1 |
| S4 | 全部重新查询（`unlisted.go`、`model_queue.go`、`program/queue_query.go`、`program/release_route.go`、`program/edition_review.go`），变组记 `requery_disagrees` 冲突 | astra | sol | S1 |
| S5 | 强制撤销（`operations/kind.go`、`governance/artist_revert.go`、`governance/release_merge_revert.go`、外部/艺人对应撤销、`personal/albumfavorites/merge.go` 增量恢复、`curation/revert.go` 的 `RevertForced`） | astra | astra | — |
| S6 | 方式二（`pending_items.go`、`verification.go`、`model_judge.go`、`release_merge.go`、`release_merge_evidence.go`、`model_queue.go`、`model/queue.go`、`model/item.go`、新 `stewardtools/rejudge.go`、`program/queue_recovery.go`、`app/app.go`） | astra | astra | S3、S5 |
| S7 | 全库重扫阶段机、preview、progress 字段、`409 redo_running` 互斥（新 `curation/redo_runs.go`、`progress.go`、handlers、`app/app.go`、library 启动/停止扫描端口） | astra | sol | S2、S3、S4、S6 |
| S8 | 前端（主代理）：行改名与行序、四个确认框、全库重扫一行、停用与原因、组件测试 | 主代理 | 子代理（vitest） | S7 的 DTO |
| S9 | 规范与 ADR 0011（见 design.md） | 主代理 | — | S1–S8 |

S2、S3、S4、S5 可并行；S6 等 S3、S5；S7 最后合流。

## 验证命令（只跑本步涉及的）

- 单测：`cd backend && mise exec -- go test ./internal/curation/... -run '<本步用例>'`，以及改动的其他包整包单测。
- 集成：`sg docker -c "ROOMUSIC_TEST_RUN='<本步用例正则>' mise exec -- ./scripts/test-integration.sh"`
  - S1 `TestPostgreSQLCurationRedoMigration`
  - S2 `TestPostgreSQLFieldLayersScope|TestPostgreSQLCorrectionRedo`
  - S3 `TestPostgreSQLJudgeNameKeep|TestPostgreSQLCurationShelved|TestPostgreSQLCurationRedoUnsettled`
  - S4 `TestPostgreSQLCurationQueuePriority|TestPostgreSQLRequeryAll`
  - S5 `TestPostgreSQLReleaseMergeRevert|TestPostgreSQLJudgeSameArtistMergeAndRevert|TestPostgreSQLForcedRevert`
  - S6 `TestPostgreSQLJudge|TestPostgreSQLRejudge`
  - S7 `TestPostgreSQLRedoRun`
- 前端：`cd frontend && mise exec -- npx vitest run src/features/curation src/features/library/components src/app/curation-settings.test.tsx`，`npm run typecheck`，`npm run lint`。
- 合入前：`go test ./internal/app -run '^TestPackageDependencyDirections$'`，`go build ./...`。
- 接口样本：新端点录正常、`409 redo_running`、模型不可用三种状态。

## 回滚点

- 每步单独提交；S1 迁移有 down。
- S5 强制撤销只能经 `RevertForced` 进入，出问题时停用方式二与「已定的也重来」入口即可，不影响其他步骤。

## 开工前检查

- integration-1128 已合入，迁移编号已核对。
- `implement.jsonl`、`check.jsonl` 已登记规范。
