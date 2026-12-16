# 执行计划

工作目录：Orca worktree，分支 `feat/loudness-analysis-modes`，基线 `main`。子代理不提交 Git。

## 后端（Codex 实现，gpt-6.3-astra high：迁移＋工作者＋接口跨模块）

1. 迁移 `backend/migrations/0188_loudness_mode.sql` 与 `.down.sql`。
2. `playback/analysis_settings.go`：字段、读写、校验、`modeVersion` 递增规则（design §2）。
3. `playback/httpapi/analysis_settings.go`：接受 `loudness_mode`，错误文案。
4. `catalog/track_analysis.go`：`AnalysisCandidateFilter.Loudness`、`ListAnalysisCandidates`、`NextAnalysisRetry`。
5. `playback/analysis_worker.go`：`nextCandidate` 按挡位设过滤；`LoadQueueProgress` 按 design §4。
6. `app/background_queues.go`：响度行 `loudness_playback`、`loudness_off`。
7. `playback/stewardtools/tools.go` 说明。
8. 诊断样本 `migration_version` 改 188。

允许修改：`backend/migrations/`、`backend/internal/playback/`、`backend/internal/catalog/track_analysis.go`、`backend/internal/app/background_queues.go`、`backend/internal/app/testdata/api-samples/`（仅版本号与设置样本）。

## 后端测试（另一个 Codex，gpt-6.2-sol high）

- `analysis_settings_integration_test.go`：挡位读写、非法值 400、部署不可用 409、重启（重新 Load）保持。
- `analysis_worker_integration_test.go` / `analysis_queue_integration_test.go`：`playback` 只分析队列与优先曲目；`off` 不产生 `track_analyses`；非 `library` 下声音照常推进。
- 进度口径：三种情况的顶层计数与 `state`。
- 重录 `audio-analysis/settings-*.json`、`progress*.json` 样本，新增 `settings-loudness-off.json`。

验证命令（只跑改动包）：
```bash
cd backend && go test ./internal/playback/... ./internal/catalog/... -run 'Analysis|Loudness'
cd backend && ROOMUSIC_TEST_RUN='AudioAnalysis|APISamples|BackgroundQueues' make test-integration-app   # 以 docs/development-environment.md 实际命令为准
```
加上依赖门禁与迁移往返测试（memory：合入前跑依赖门禁；加迁移跑往返）。

## 前端（主代理实现）

1. `features/library/api/decoders.ts`、`messages.ts`（中英）。
2. `analysis-summary.tsx` 显示 `off`。
3. `audio-analysis-settings.tsx` 改组与挡位控件；先用 Playwright 截图预览给用户确认。
4. `features/background/components/background-queues-section.tsx`、`messages.ts`。
5. 跑相关组件测试、前端契约测试（样本有变）与 typecheck。

## 收尾

- 更新 `.trellis/spec/backend/audio-analysis-contracts.md`。
- 独立结构审查后合入 main；下一版更新说明写“响度分析可设为三挡”。

## 回滚点

- 迁移 down 删列；前端改动独立提交，可单独回退。
