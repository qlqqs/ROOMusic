**扫描保存阶段：单个候选专辑的写入与派生数据刷新**

只读调查，没有改任何文件。下文路径都相对 `backend/`。

## 1. 一个候选专辑在保存阶段开的事务，以及事务内调用的顺序

所有事务都开在扫描独占的那一条 `*sql.Conn` 上（scans.go:136 取连接，scanner.go:142/378 包成 `uncancelableScanExecutor`）。这个包装类型只覆盖了 Exec/Query/QueryRow（scanner.go:66-76），`BeginTx` 用的就是原连接的。`withScanTransaction`（scanner.go:56）只把上下文换成 WithoutCancel，本身不开事务。

**事务之前，自动提交执行的语句：**
- `StagedScopes`/`PlannedStagedScopes`、`LoadStagedScope`（scanner.go:936-947）
- `PlannedVersionGroup`（scanner.go:969）
- 增量模式下的 `CandidateUnchanged`（scanner.go:984）。命中“未变化”时执行 `TouchTracks`（scanner.go:988），然后跳过这张专辑
- 抓轨日志诊断 `recordDiagnosticWith`（scanner.go:1002）

**事务 T1：`PersistCandidateAttachments`（persist.go:48 BeginTx(nil)，默认隔离级别）**

- 锁
  - `LockProjectionWrites` → `writegate.Lock`（persist.go:59、383），即 `pg_advisory_xact_lock(0x43415450, hashtext(schema))`（writegate/*.go:17）
- (a) 源数据读写
  - `loadTrackPlans`（persist_track.go:38）
  - `protectLateReplacements`（replaced_sources.go:44）：对 releases、release_groups、tracks 加 `FOR UPDATE`（replaced_sources.go:56-58）；如有变化，再执行一次 `loadTrackPlans`（persist.go:72）
- (c) 反馈“之前”快照：`feedback.beginCandidate`（persist.go:77 → scan_feedback.go:104），见下面 (c)
- (a) 源数据读写（续）
  - `artistPreviousReleases`（artist_projection.go:14）
  - `persistRelease`：INSERT 或 UPDATE releases，新组还要写 release_groups（persist.go:252-286）
  - release_attachments 先 DELETE 再 INSERT（persist.go:90-94）
  - 读取 release_merges（persist.go:101）
  - `invalidateMemberConfirmation`（confirmation.go:18）
  - 每张碟执行 `persistMedium`（merged_media.go:61）
  - 每首曲目，按顺序：
    1. `persistTrack`（persist_track.go:74）：先 `vacateSourceIdentity`（persist_track.go:119），**它在循环里就调用了 `searchindex.RefreshTrackVisibility`，属于 (b) 类**（persist_track.go:142）；再 INSERT 或 UPDATE tracks
    2. track_observations 先 DELETE 再 INSERT（persist.go:141-147）
    3. `persistTrackIdentifiers`（persist_track.go:159）
    4. `persistTrackFileIDs`（persist_track.go:145）
    5. track_credits 先 DELETE（persist.go:155）；`splitKnownCredits`（artist_projection.go:84）读 `artistgraph.KnownName`（legacy_keys.go:245）；再 INSERT（persist.go:163）
    6. `persistArtistEvidence`（artist_projection.go:40）
  - 删除空 media（persist.go:174）
  - `LayoutMergedMedia`（persist.go:188）
  - release_field_decisions、release_scan_values、release_credits 先删再写（persist.go:193-217）
  - release_grouping_evidence 用 upsert（persist.go:227）
- (b) 派生数据刷新：`projections.Refresh`（persist.go:237 → projections/refresh.go:21），按以下顺序：
  1. `fieldlayers.RefreshReleases`（fieldlayers/refresh.go:66）
     - 再取一次 writegate（:70）
     - releases 加 `FOR NO KEY UPDATE`（:74）
     - 读 catalog_layer_values 视图（:77）
     - `applyExternalOrder` 读 curation_identification_order（external_order.go:6）
     - `protectRoleNames` → `artistnames.Protect`（:203/:250）
     - DELETE 并 INSERT catalog_field_layers（:85-121）
     - `catalog_refresh_attention()`（:132）：函数内对每个发行取 advisory 锁（migrations/0162:43-44），并改写 catalog_attention_items（0162:239-245）
  2. `artistgraph.Refresh`（artistgraph/refresh.go:12），依次是：
     - `generation`
     - `refreshFacts`（facts.go:85）：可能 `UPDATE tracks SET artist`（facts.go:251），**并嵌套调用 `fieldlayers.RefreshTracks` 和 `searchindex.RefreshTracks`**（facts.go:259/262）；还会新建 artists、artist_name_keys、artist_names（names.go:113/118/142）
     - `refreshEffective`
     - `refreshProfiles`，含 artist_search_names
     - `refreshCandidates`
     - 写 artist_projection_releases.applied_generation（refresh.go:46）
  3. 对本专辑和合并目标逐个执行 `searchindex.RefreshRelease`：先 bump catalog_projection_subject_state，再 `Apply`，写 catalog_search_values（write.go:19-112）
  4. `searchindex.RefreshTracks(trackIDs)`（batch.go:17-140）
- (c) 反馈“之后”快照：`feedback.finishCandidate`（persist.go:240 → scan_feedback.go:132）
- 提交：Commit（persist.go:243）

(c) 反馈的捕获方式：都在 T1 内，用 `SAVEPOINT scan_feedback` 包起来，并临时把 `lock_timeout` 设为 500ms（scan_feedback.go:74-101）。每个事务都会执行建临时表的 DDL：`CREATE TEMP TABLE … ON COMMIT DROP`（scan_feedback_snapshot.go:12-25），还会 `ANALYZE` 这些临时表（:28-38）。
- 之前快照 `lockFeedbackGraph`：releases 加 `FOR UPDATE OF r`（:53），release_groups 加 `FOR SHARE`（:69），然后 `snapshotFeedbackGraph(false)`（:75）
- 之后快照：`collectFeedbackGroups`，再 `snapshotFeedbackGraph(true)`，再 `recordChanges`（scan_feedback_changes.go:8）写 scan_catalog_changes；最后 INSERT scan_added_releases（scan_feedback.go:153）

**事务之后：**
- 自动提交的 `RecordCandidateState`（scanner.go:1018）和 `ReleaseGroupOf`（scanner.go:1024）

**事务 T2：封面绑定 `bindWithFeedback`（artwork/scan_feedback.go:38 BeginTx(nil)）**

1. 读来源：`selectArtwork`（scanner.go:1251），延迟封面要查 scan_observations
2. `writegate.Lock`（:49）
3. `CaptureArtworkBefore`（:53）：会再次建临时表并加 `FOR UPDATE`
4. releases 加 `FOR UPDATE`（:57）
5. 读 release_artworks
6. `WriteIfChanged`：取 ARTW advisory 锁（artwork.go:124），把文件写到磁盘
7. INSERT 或 DELETE release_artworks（:66-75）
8. (d) **`fieldlayers.RefreshRelease`（:80）**：同样会调用 `catalog_refresh_attention`。原因是 artwork 字段由 release_artworks 通过 `catalog_release_scan_fields` 派生（migrations/0135）
9. `CaptureArtworkAfter`（:84）
10. Commit

如果封面键变了，提交后还有**事务 T3**：`Discard` 用 ReadCommitted 开新事务（artwork.go:229）。

另外，每处理完一个目录范围，`scopeDone` 会写进度。它有自己的事务（scan_progress.go:220），里面 `SET LOCAL statement_timeout`。

## 2. 后续步骤读了哪些派生数据（决定能否推迟）

- **艺人投影依赖字段层（同一专辑内）**：
  - 读 catalog_field_layers 的位置：facts.go:35、facts.go:271、facts.go:308/313、credits_sql.go:33（`shownArtistCreditsCTE`）、role_credits.go:23
  - 顺序必须是“字段层 → 艺人”
- **搜索依赖字段层**：`loadValues`/`loadTrackValues` 读的是 release_effective 和 track_effective（write.go:122/138，batch.go:146），这两个视图就是对 catalog_field_layers 做聚合（migrations/0123:155-180）
- **关注项依赖字段层**：`catalog_refresh_attention` 读 catalog_field_layers（0162:65、77、224、235）
- **字段层也反过来依赖艺人投影**：艺人刷新改写 tracks.artist 之后，会对这些曲目重跑字段层和搜索（facts.go:251-262）；`protectRoleNames` 读 artist_name_keys、bindings、external_links（artistnames/names.go:59-65）
- **跨专辑的依赖（前一张专辑 → 后一张）**：
  - `splitKnownCredits` → `KnownName` 读 artist_name_keys、artist_search_names、catalog_projection_state（legacy_keys.go:253-263），这些行由前面专辑的 `artistgraph.Refresh` 写入，**决定后面专辑的紧凑斜杠署名拆不拆，结果写进 track_credits（源数据）**
  - 字段层的 `protectRoleNames` 也读前面专辑产生的 artist_name_keys
- **反馈“之后”快照不读 catalog_field_layers 或 catalog_layer_values**，读的是：
  - tracks 的列（包括 **t.artist**）、track_credits（scan_feedback_snapshot.go:82-88）
  - releases 的列、release_scan_values、release_credits、release_artworks（:89-96）
  
  但 t.artist 可能刚被 `artistgraph.refreshFacts` 改写过（facts.go:251）。所以推迟艺人刷新会让 metadata md5 的结果变化。
- **候选分配与合并不读派生表**：`loadTrackPlans`、`PlannedVersionGroup`、`ReleaseGroupOf`、`CandidateUnchanged` 只读 scan_observations、tracks、media、releases、scan_candidate_states（persist_track.go:45-50，version_group.go:11/24，candidate_state.go:37）。身份规划在保存阶段之前完成（scanner.go:583）。在 identity_plan 和 staging 里没有找到对派生表的引用。
- **字段层的输入是视图 `catalog_layer_values`**（migrations/0143:23 起），实时读源表：
  - releases、release_scan_values、release_field_decisions、tracks、track_observations
  - 通过 `catalog_track_scan_fields` 读 track_identifiers 和 track_credits（0123:18/22）

## 3. 其他调用同一组刷新函数的路径

都在调用方自己的写事务内同步刷新，并要求已持有 CATP。注释里也写明了：artistgraph/refresh.go:11 写“调用者须已取 CATP”；fieldlayers/refresh.go:116 写可重复读事务下返回 40001、由调用方重试。

- **`projections.Refresh`**：
  - governance/track_corrections.go:253、release_merge_write.go:56、claim_object_write.go:93、fresh_redo.go:32、snapshot_fields.go:64、artist_state.go:247
  - maintenance/external_order.go:64
  - ingest/artist_projection.go:77：扫描收尾时标记缺失（persist.go:411、scan_feedback_missing.go:69）
- **`projections.RefreshGroups`**：governance/group_change.go:196、revert.go:324
- **单独调用 fieldlayers**：artwork/scan_feedback.go:80、governance/artist_state.go:237/240、maintenance/batch.go:57、artist_batch.go:156
- **单独调用 artistgraph.Refresh**：curation_artist_credits.go:132/137、governance/artist_state.go:250
- **单独调用 `catalog_refresh_attention`**：governance/issue_unverified.go:34、replaced_sources.go:103、fresh_redo.go:35；另外有一批 SQL 触发器（0162:250-283），但不在 releases、tracks 上
- **这些路径把 catalog_field_layers 当作当前值来读**：
  - 人工修正：corrections.go:406、track_corrections.go:53
  - curation_artist_credits.go:122
  - 整理管家：curation/verification.go、correction_api.go、unmatched.go、match_results.go、program/artist_media_pass.go

  也就是说，扫描在 CATP 之下推迟了某张专辑的刷新后，这些写者会基于过期的字段层做判断。

## 4. 已有的“待刷新”机制

- **搜索**：catalog_projection_subject_state 的 `input_revision` 与 `search_applied_input_revision`、`search_applied_generation` 对比（write.go:30、:99；batch.go:55、:137）
  - 发布前的缺口判定：publish.go:11-15
  - catalog_projection_work 和 catalog_projection_phases 是按 build 的清单（discover.go:31-36，batch.go:13-80）
- **艺人**：artist_projection_releases.applied_generation（refresh.go:46），缺口判定见 artist_batch.go:13
- **局限**：维护 worker 只在版本没就绪时跑一次构建，就绪后就退出（worker.go:38-50、:103-105），不是常驻的脏队列消费者
- **字段层和关注项**：未找到任何 dirty、generation 或队列机制。fieldlayers.Version 只体现在其他两个投影的版本号上（artistgraph/state.go:13，searchindex/state.go:14）
- **未找到** outbox 或 pending_refresh 类的表

## 5. 扫描期间界面看到的是什么

- **列表和详情**：`ReleaseSource = release_effective releases`（releasesql/release.go:5）
  - 视图里 title、album_artist、year 等都来自 catalog_field_layers；只有在没有非扫描层的 album_artist 时，artist 才回落到 releases.artist（0123:156-168）
  - 专辑标题、封面、日期、国家也直接读字段层（release.go:18、48；read.go:151-154；release_summaries.go:21）
  - 曲目读 track_effective（read.go:215）
- **新建但还没刷新的专辑**：可见性只看 tracks.source_status（release.go:7-13），所以会出现在列表里，但标题是 `''`，年份等为空，没有封面。如果已有专辑没刷新，显示的是旧值。
- **艺人链接**：读 artist_effective_credits，并受 artistgraph Ready 控制（artist_refs.go:16、30-69）
- **搜索**：读 catalog_search_values（search_*_sql.go）

## 6. 曲目循环里的逐曲语句有没有在后面被读取

- 循环内部，track_observations、track_identifiers、track_file_ids、track_credits、artist_tag_evidence **都没有被同一循环的后续语句读取**
- 循环内唯一存在“先写后读”的是 tracks 本身：`vacateSourceIdentity` 按 source_identity 改写前面曲目写入的行（persist_track.go:120-124）
- 同一专辑稍后读取这些表的步骤：
  - 字段层视图：track_observations、track_identifiers、track_credits
  - 艺人 facts：track_observations、artist_tag_evidence、track_credits（facts.go:176-178），以及 role_credits.go:29
  - 搜索：track_credits（batch.go:166）
  - 反馈快照：track_credits
- track_file_ids 在保存阶段没有被读取（只有 curation 路径读）
- `splitKnownCredits` 的缓存按专辑划分（persist.go:123），不读 track_credits

## 7. `synchronous_commit` 能设在哪里

保存阶段的 BeginTx 位置：

| 用途 | 位置 | 选项 |
|---|---|---|
| 专辑写入 | persist.go:48 | nil |
| 封面绑定 | artwork/scan_feedback.go:38 | nil |
| 旧封面清理 | artwork/artwork.go:229 | ReadCommitted |
| 进度写入 | scan_progress.go:220 | nil |
| 收藏转移（保存之后） | favorite_moves.go:23 | nil |
| 收尾 | scanner.go:280，直接用连接 | nil |

- **反馈不单独开事务**，借用 T1、T2 里的 savepoint
- **没有共同的 begin 辅助函数**：`withScanTransaction` 不开事务；ingest 和 artwork 各自定义了 `TxBeginner` 接口（persist.go:17，artwork/scan_feedback.go:14）
- **唯一的共同点是 `uncancelableScanExecutor`**（scanner.go:53）：它目前没有覆盖 `BeginTx`，前四行（专辑写入、封面绑定、旧封面清理、进度写入）都经过它；收尾直接用 `*sql.Conn`
- 仓库里目前只有测试代码读过 `synchronous_commit`（maintenance/artist_batch_diagnostic_test.go:187/193）。那里的审计备注写着“不允许直接 synchronous_commit=off”，适用的是艺人回填批次
