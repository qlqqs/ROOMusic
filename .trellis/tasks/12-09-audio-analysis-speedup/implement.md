# 执行计划

分工：后端实现（Codex `gpt-6.2-astra` high，跨 catalog/zones/playback/config/app）→ 后端测试（Codex `gpt-6.2-sol` high，另一个代理）；前端与文档由主代理完成。
用 Orca 编排（两个子代理有先后依赖）。工作目录：`orca worktree create` 新建，分支 `feat/audio-analysis-speedup`，基线本地 `main`。子代理不提交 Git。

## 1. 后端实现（实现代理，不写新测试）

1. `platform/config`：`AnalysisWorkers` 与 `configuredAnalysisWorkers()`（1–16，默认 1，错误信息与扫描线程数同格式）。
2. `catalog/track_analysis.go`：候选查询加 `AnalysisCandidateFilter{Only, Exclude}`，判定条件只保留一份；调用方同步更新。
3. `zones`：`(*Service).UpcomingTrackIDs(perZone int) []string`（见 design 第 2 节），只读、不持锁返回。
4. `playback/analysis_worker.go`：去掉固定休息；dispatcher + N runner；优先曲目先派；扫描中只派优先曲目；状态与取消语义按 design 第 4 节。`NewAnalysisWorker` 增加并发数与 `upcoming func() []string` 参数。
5. `app`：装配 `zonesService.UpcomingTrackIDs` 与 `settings.AnalysisWorkers`；诊断 `runtime.analysis_workers`。
6. 让现有测试编译通过（只改调用签名，不新增用例）。

允许修改：`backend/internal/{platform/config,catalog,zones,playback,app}/` 及其现有测试的调用签名。不动迁移、分析命令、`analysis.Version`。

验证：`cd backend && go build ./... && go vet ./internal/playback/ ./internal/zones/ ./internal/catalog/ ./internal/platform/config/ ./internal/app/`；
`go test ./internal/platform/config/ ./internal/playback/analysis/`。

## 2. 后端测试（测试代理）

- config：`ROOMUSIC_AUDIO_ANALYSIS_WORKERS` 默认、合法、越界、非整数。
- zones 单测：顺序 / 循环全部（回绕不重复）/ 单曲循环 / 随机 / 暂停区不计 / 多区去重。
- playback（假分析器，`analysis_worker_integration_test.go` 现有夹具）：
  - 连续两首之间没有 2 秒休息；
  - 有优先曲目时先分析队列中最靠前的未分析曲目；优先曲目已有结果或在失败冷却内时不重复分析；
  - 扫描进行中只分析优先曲目，没有时不分析；
  - 并发 N=2 时最多 2 个同时运行，同一曲目不重复；取消后 `Run` 返回且没有残留 runner。
- catalog 隔离库：`Only` 保序、`Exclude` 生效、判定与原查询一致（`internal/app/analysis_integration_test.go` 内追加）。
- 重录诊断与收件箱样本（`analysis_workers` 字段），跑依赖门禁。

验证（只跑改动范围）：
```bash
cd backend
go test ./internal/platform/config/ ./internal/zones/... ./internal/playback/ ./internal/catalog/
go test ./internal/app/ -run 'TestPostgreSQL(Analysis|APIResponseSamples)|TestPackageDependencyDirections' -count=1
```

## 3. 前端（主代理）

- `use-track-analysis.ts`：`refetchInterval` 在 `status === "pending"` 且 `dataUpdateCount < 25` 时为 5000，否则 false；保持 `staleTime` 规则。
- 单测：pending 重读、done 后停止、达到次数上限后停止（`vitest` 只跑该文件）。
- 诊断样本变化后跑前端契约测试与 `typecheck`。

## 4. 文档与收尾（主代理）

- `.trellis/spec/backend/audio-analysis-contracts.md` 第 3 节与配置段；`deploy/production/README.md`；前端规范中分析重读说明（如有）。
- 审阅子代理改动范围（无越界文件），合入前按"合入前跑依赖门禁"与改动包整包单测。
- 回滚点：每步独立；出问题回退 worker 调度即可，配置与查询改动无数据影响。
