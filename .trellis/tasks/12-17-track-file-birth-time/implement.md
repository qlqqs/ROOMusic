# 实现计划

## 分工

- 实现：Codex `gpt-6.3-astra`（high），涉及迁移、扫描、入库、目录查询多个模块。不写新测试，只修改因改动而失效的现有测试。
- 测试：另起 Codex `gpt-6.2-sol`（high），在实现完成后补测试。
- 前端不改。主代理验收、更新规范、提交。

## 实现步骤

1. 迁移 `backend/migrations/0189_track_source_created_at.sql` 与 `.down.sql`：两张表各加 `source_created_at TIMESTAMPTZ`。
2. `internal/library`：新增读取建立时间的函数（statx，读不到或失败用修改时间，UTC、截到微秒）；`scan_pipeline.go:324`、`:496` 给观察填值。
3. `internal/catalog/ingest`：`SourceObservation.SourceCreatedAt`；`staging.go` 写入与读回；`persist_track.go` 的计划、行结构、INSERT，以及 UPDATE 的 `COALESCE(t.source_created_at,n.source_created_at)`（不放进 `trackScanColumns`）。
4. `candidate_state.go:44` 加 `t.source_created_at IS NOT NULL`。
5. `ingest.GroupingVersion` 13 → 14，更新注释。
6. `internal/catalog/library_tracks.go` 的 `added_at_desc`：`COALESCE(t.source_created_at, r.created_at) DESC,` + `releaseTrackOrder`。
7. 诊断与报告样本的迁移号改为 189（`internal/app/testdata/api-samples/diagnostics/admin.json`、`inbox/{open-report,report-opened,report-closed,report-fix}.json`），用 `ROOMUSIC_UPDATE_API_SAMPLES=1` 重录，不手改。

## 测试（测试代理）

- 单元：读取函数对临时文件返回非零时间，且不晚于当前时间。
- 集成（`ROOMUSIC_TEST_RUN` 收窄）：
  - 首次扫描写入建立时间；改标签内容后重扫，值不变；标签回写改基后值不变。
  - 曲目这一列为 NULL 时，未变候选不跳过，重扫后补上。
  - 歌曲列表 `added_at_desc`：按文件时间倒序；时间相同按曲序；NULL 退回发行入库时间；带关键词搜索时顺序一致；“播放全部”队列顺序与列表一致。
  - 迁移往返测试覆盖 0189。
- 已有用例：`library_tracks_integration_test.go`、`scan_rule_upgrade_integration_test.go`、候选跳过相关用例。

## 合入前

- 依赖门禁、改动包整包单测（见 `docs/development-environment.md`）。
- 动了样本，跑前端契约测试。
- 不跑整套集成测试。

## 风险

- 升 `GroupingVersion` 会让升级后的第一次扫描重写所有候选，大曲库耗时与以往升版本相同。
- 补齐时被 ROOMusic 回写过标签的文件拿到回写日期。
