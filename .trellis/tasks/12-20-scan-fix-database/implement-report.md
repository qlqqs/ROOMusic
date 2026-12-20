# scan-fix-database 实现报告

工作目录 `scan-database`，分支 `fix/scan-database`（基线 `fix/scan-20261220`）。未提交 Git。

## 1. 改动文件

| 文件 | 说明 |
| --- | --- |
| `backend/internal/platform/postgres/embedded/process.go` | R5：内置库启动参数加 `max_locks_per_transaction=512`（返工 D27，原为 1024），常量注释写核算 |
| `deploy/production/README.md` | R5：两容器部署大库从 v0.8.17 及更早直接升级前调高该参数的提醒 |
| `backend/internal/operations/records.go` | R13a：`listFilter` 的发行/艺人/来源条件改为各走索引的 `o.id IN (… UNION ALL …)` |
| `backend/internal/curation/artist_web_queue.go` | R13b：全库开始只登记入队任务后返回；新增 `FillArtistWeb` 分页入队、`enqueueArtistWeb`；停止清空入队进度；入队中状态为 `running` |
| `backend/internal/curation/model/scheduler.go` | R13b（越出所列范围，见 2.3）：领取循环每轮先调 `FillArtistWeb`，还有下一页时立即再醒 |
| `backend/internal/catalog/library_tracks.go` | 歌曲页：`added_at_desc`、`artist` 两种排序拆成两路各取 offset+limit 再合并 |
| `backend/internal/catalog/artists_collections.go` | 歌曲页：把专辑排序键拆出 `releaseTitleOrder` 供两处复用 |
| `backend/internal/curation/release_artwork.go` | L5：目录图片在锁外（只读事务）核对归属、读文件并解码，锁内只核对归属 |
| `backend/internal/curation/program/match_selection.go` | L6：选版前在事务外取 MusicBrainz 详情；请求错误延到原来请求的位置返回 |
| `backend/internal/curation/program/match_external.go` | L6：按编号对应与预览在事务外取详情；同键重放先读收据，不再请求 |
| `backend/internal/curation/program/match_selected_parity_test.go` | 最小编译修复：辅助函数改为先 `fetchSelected` 再 `prepareSelected` |
| `backend/internal/catalog/track_analysis.go` | L8：新增进程级共享的 `AnalysisProgressCache`（30 秒、并发合并） |
| `backend/internal/playback/analysis_worker.go` | L8（越出所列范围，见 2.3）：进度提供者改用共享缓存 |
| `backend/internal/listening/albums.go` | L9：`recent` 沿索引分批倒序读取，`frequent` 在库内排序分页 |
| `backend/internal/library/upload/chunks.go`、`service.go` | L10：锁内预留、锁外写盘与哈希、锁内提交；同一文件的分块按进程内互斥串行 |
| `backend/migrations/0192_unverified_review_carry.sql` | 返工 D28：核对行改写的 NOT EXISTS 改为按主键查值行（D26 的修正直接放进 0192） |
| `backend/migrations/0193_query_indexes_and_artist_web_fill.sql`、`.down.sql` | 新迁移：入队进度两列、8 个索引、删 `playback_zones.imported_at`；不再含刷新函数 |
| `backend/internal/app/background_queues.go` | 返工 D29：后台队列面板的艺人行在全库入队未完成、余量为零时显示 running |
| `backend/internal/platform/postgres/migrations_rollback_integration_test.go` | `rollbackFixtures[193]`：只写入新列的入队进度（返工后去掉了整库刷新） |
| `backend/internal/app/testdata/api-samples/…`（6 个） | 迁移号：诊断与收件箱四个报告 193，newer-version 194 |
| `.trellis/spec/backend/*.md`（8 个） | 部署参数核算、操作记录写法、艺人网页队列、歌曲页排序、Subsonic recent/frequent、分析进度缓存、上传分块锁、imported_at 删除、0193 刷新函数 |

## 2. 各项需求

### R5 内置库锁表（返工 D27：1024 改为 512）

- 核算：PG18 容器默认 `max_connections=100`、`max_prepared_transactions=0`，后台进程另约 36 个份额（autovacuum 16、worker 8、wal sender 10、其他 2）。
- 共享锁表名义槽位 ≈ 512 ×（100 + 36）≈ 6.96 万，约覆盖 6.5 万发行，超过 5 万的目标，余量约四成。与 `compose.test.yaml` 的 CI 测试库同值。
- 旧迁移在同一事务里每个发行取一把 advisory 锁，需要“发行数 + 关系锁”个槽位。默认 64 时约 8,700 槽，与“约 8 千发行以上失败”吻合。
- 实测：临时容器 postgres:18.7-alpine，同一事务连续取 advisory 锁。
  - 本轮，512：5 万、6.5 万、7.2 万、9 万、10 万、11 万把都成功，12 万把报 `out of shared memory`。
  - 锁表能借用共享内存的空余部分，实际上限高于名义槽位；规范按名义槽位核算。
  - 之前的数，64：8,000、9,500 把成功，60,000 把失败。1024：130,000 把成功。
- 代价（本轮实测）：`shared_memory_size` 从 150MB 到 174MB，多约 24MB；1024 时是 202MB。
- 外部库：`compose.external-db.yaml` 未改（不替用户改外部库参数），只在 README 提醒手动加 `-c max_locks_per_transaction=512`。旧迁移文件未改。

### R13a 操作记录按发行筛选

- 艺人、发行目标走两张目标表；非艺人目标走 `operations_target_index`；来源发行走 `operations_claim_source_index`。各路 `UNION ALL` 后用 `o.id IN (…)` 连回主表，List 与 ListGroups 共用。
- 合成数据：30 万操作、15 万发行目标、6 万艺人目标。
  - 改前：计数 Seq Scan on operations，滤掉 299,970 行，171.8ms；分页沿 `operations_created_index` 过滤，滤掉 199,859 行，58.9ms。
  - 改后：计数 0.537ms，分页 0.255ms（通用计划 0.181ms）。计划依次用 `operations_release_targets_release_idx`、`operations_target_index`（仅索引扫描）、`operations_claim_source_index`，再按主键嵌套循环。

### R13b 全库艺人网页入队

- POST 用短事务锁队列行：取消本代次挂起，置 `state='running'`，登记 `fill_actor`（发起人）和空的 `fill_after` 后立即提交返回。
- 后台入队由模型调度器的领取循环驱动：
  - 每轮调一次 `FillArtistWeb`，每页 200 位，按艺人 UUID 升序；
  - 证据在事务外计算；短事务 `FOR UPDATE` 核对 `fill_actor`、`fill_after` 未变后写入并推进 `fill_after`，最后一页清空两列。
- 停止：DELETE 清空两列，下一页的乐观核对失败，本页丢弃。
- 重启：候选列表缓存在进程内，重启后缓存为空，按库里的 `fill_after` 重新取候选，从其后继续。
- 重复 POST 时 `fill_after` 置空，从头重入，已入队且输入未变的跳过。
- 单艺人 POST 仍在本事务内入队这一位。
- 取舍：
  - 选调度器驱动，没有另起协程。调度器已有唤醒、轮询和重启恢复；POST 已经会唤醒它。代价是改了 `curation/model/scheduler.go`（只加一个字段和十行调用）。
  - 入队期间 `ArtistWebQueue` 报 `running`、可停止；`total` 随入队增长。
- 实测（临时探针，跑完已删）：开启调度器的应用里 401 位艺人，POST 9ms 返回，后台 1.5 秒入队完成，停止正常。

### 新迁移 0193

- `curation_artist_web_queue.fill_actor uuid REFERENCES users ON DELETE SET NULL`、`fill_after uuid`。
- 外键索引四个：
  - `release_external_descriptions(operation_id)`、`release_manual_descriptions(operation_id)`；
  - `curation_pending_items(conversation_id)`、`curation_model_exceptions(conversation_id)`。
  - 后一张表与前者同在删除会话的置空路径上，一并补上；两者都是部分索引，`WHERE conversation_id IS NOT NULL`。
- 歌曲页三个：`tracks_present_created_idx`、`releases_created_idx`、`catalog_search_track_artist_order_idx`（归一值前 128 字，C 排序规则）。
- L9 一个：`play_history_user_recent_idx(user_id, played_at DESC, id DESC)`。
- 删除 `playback_zones.imported_at`。动手前 grep 过，迁移之外没有引用。
  - 回退恢复该列，并按原顺序重建其后 8 列（headroom … autoplay），保持列序。
  - 迁移往返测试要求列序一致，所以不能只在表尾加列；这 8 列只有默认值和非空约束，没有视图、索引或检查约束依赖。
- D26 附加核对，结论：索引用上了，慢在别处。修正按返工 D28 直接写进 0192，0193 不再重定义刷新函数。
  - `release_id = ANY(ids)` 用上了索引：`catalog_attention_items` 唯一键索引和 `release_issue_reviews_pkey`。
  - 慢在 `NOT EXISTS(… v.id IN (SELECT … jsonb_array_elements_text …))`：规划器对每个关注项整表扫描待核实值行，没走主键。
  - 合成数据：8 千发行，24k 条 `model_unverified`，24k 修正值（一半待核实），12k 核对行。
  - 200 个发行：893ms，Join Filter 滤掉 123 万行。全库 8 千：71.2 秒，滤掉 9,600 万行。
  - 加索引解决不了这个计划形状。改法：从依据的值编号出发 `JOIN curation_correction_values v ON v.id=e.value::bigint`。
  - 返工 D28：0192 没有发版、推送或执行过，所以直接改 0192 末尾的 UPDATE，`0192….down.sql` 不动（它恢复 0177）。0193 up 删掉函数重定义，down 删掉恢复 0192 函数体的部分，`rollbackFixtures[193]` 去掉整库刷新。
  - 改后计划：子计划在 `curation_correction_values_pkey` 上按主键查找 24,000 次，关注项走唯一键位图索引。
  - 本轮实测：重建临时库，执行全部迁移，用同一组合成数据。同一 UPDATE 全库 8 千发行用时 279ms（EXPLAIN ANALYZE），改前是 71.2 秒。
  - 整个 `catalog_refresh_attention(全库)` 用时 75ms（EXPLAIN ANALYZE，计时 63ms），但这个数偏小：合成发行没有曲目与识别状态，函数前段会先清掉这些发行的关注项，UPDATE 要处理的行变少。所以以单条 UPDATE 的 279ms 为准。上一版报告里“整个刷新 89ms”也有同样的偏差。
- 同步：样本迁移号三处已改。`rollbackFixtures[193]` 写入新列的入队进度；删列及其后各列的回退，由基线里已有的 playback_zones 行（含 0172 改过的 autoplay=false）在往返数据比对中覆盖。

### 歌曲页排序（同一迁移）

- `added_at_desc`：
  - 原写法 `COALESCE(t.source_created_at, r.created_at)` 跨表，索引用不上；
  - 改成两路：有文件建立时间的曲目走 `tracks_present_created_idx`，缺值的走 `releases_created_idx` 连 media/tracks。每路取前 offset+limit 行再合并排序。
  - 合成 10 万曲、8 千发行、70% 有建立时间：改前 54ms（并行哈希连接加 top-N），改后第一页 0.67ms（通用计划 0.46ms），offset 49,950 约 67ms。
- `artist`：
  - A 路：有首位艺人投影的走 `catalog_search_track_artist_order_idx`，在 C 排序规则下按前 128 字排序后再按全值排序，结果等价；
  - B 路：缺投影的曲目做反连接。
  - 改前 92ms，改后约 34ms。A 路只读 170 行；B 路仍是全表并行哈希反连接，O(N)，见第 4 节。
- 搜索条件在两路里各自追加，相关度排序与 `title` 路径不变。

### L5 目录图片

- 与外部来源同一条路径：只读事务先查收据，未重放时核对图片属于该发行并读文件，然后回滚。
- `decodeCover` 对所有非清除来源都在锁外执行。
- 写锁内只再核对一次归属（`checkReleaseAttachment`），然后使用锁外读到的数据。

### L6 MusicBrainz 请求移出事务

- `SelectMatch`：
  - 加串行锁之前，先不加锁读一次冲突候选，找到所选条目就取详情；
  - 已保存方案（续做）或没有这个候选时不请求，交给锁内判断；
  - 锁内照旧核对快照、文件摘要、驳回与候选，详情缺失或类型不符按 `item_stale` 处理。
- `SelectExternal`：先用只读事务查同键收据，未重放才取详情；写事务内照旧核对证据、工作状态与匹配结论。
- `previewExternal`：在开启可重复读只读事务之前取详情。
- 取舍：
  - 请求错误（来源停用、网络、编号不符）记在详情里，由 `prepareSelected` 在原来请求的位置返回。错误先后与改前一致：先报 `item_stale`、`already_matched` 等锁内判断，再报来源错误。
  - 第一版直接返回请求错误，`TestPostgreSQLSelectedConflictPreconditions` 因此得到 `curation_disabled`，已改正。
  - 代价：状态已变化的请求也会多发一次 MusicBrainz 请求（结果丢弃）。

### L8 分析进度

- `catalog.AnalysisProgressCache` 进程级共享，键为分析版本、模型、标签版本和是否估算声音时长。
  - 30 秒内复用；
  - 持互斥锁查询，并发读取合并为一次。
- 状态字段每次按当前设置计算，显示语义不变；只有计数最多滞后 30 秒。
- 工作者每 100 项写日志时仍直接查询，不经缓存。

### L9 getAlbumList2 recent / frequent

- `recent`：
  - 沿 `play_history_user_recent_idx` 每批 500 条按 `(played_at, id)` 倒序做键集分页；
  - 组首次出现时的时间就是组内最后播放时间；
  - 凑够 offset+size 个组、且越过边界时刻后停止，再按时间倒序、编号升序截取。
- `frequent`：按曲目计数后连到组聚合，排序与分页都在一条 SQL 里。
- 合成数据：20 万条播放，10 万首不同曲目。
  - 改前每批都聚合全部历史并按文本排序，约 117.6ms 一批，翻页要约 100 批，每批还要再调 `LoadTrackFacts`；
  - 改后 `recent` 一批 5.3ms；`frequent` 单次 251ms，全量计数本身省不掉。

### L10 上传分块

- 第一段事务：锁批次，核对偏移、文件状态、目录启用，然后释放。
  - 空块重试发布和“发布失败后空块重交”两条分支仍在锁内直接提交，不涉及写盘。
- 锁外：`appendChunk` 截断到已接收长度，写入、fsync，累计 SHA-256；末块时求摘要并比对目标。
- 第二段事务：重新锁批次，核对批次仍在上传、文件仍在同一偏移且状态为 pending/failed、目录仍启用，然后写 received、哈希状态与文件状态。
  - 写盘失败走原有的 `commitFailure`；
  - 写盘期间批次被取消或中断时，清掉锁外可能重建的暂存（整批或该文件夹），返回 `upload_state_conflict`。
- 同一文件的分块用 `Service.files`（按文件编号的进程内互斥，引用计数，用完删除）串行，防止两个请求在同一偏移截断或写入。不同文件仍可并发。
- 哈希本来就按块增量（序列化 `hash_state`），未改。

### D29 后台队列面板的艺人行（返工）

- `app/background_queues.go`：艺人行照旧先 `setProgress`。之后若 `ArtistWebQueue` 报 `running` 而 `Queued+Running=0`，也就是全库入队还没落库第一页，就把这一行改为 `running`（`remaining=0`，无预计时间）。
- `setProgress` 与其他队列行不变。
- `ArtistWebQueue` 只在 `fill_actor` 非空时，对零余量报 `running`；队列跑完时报 `idle`，这一行仍是 `done`。
- 规范：`curation-contracts.md` 后台队列一段补了艺人行的这条规则。

## 2.3 越出所列范围的改动

- `curation/model/scheduler.go`：R13b 后台入队需要驱动者，只加一个字段和十行调用。没碰模型运行时相关改动。
- `playback/analysis_worker.go`：L8 的缓存要由进度提供者持有，改了 2 行。
- `catalog/library_tracks.go`、`artists_collections.go`：歌曲页查询改写。需求写明“写法让索引用不上就一起改查询”。
- `curation/program/match_selected_parity_test.go`：签名变化后的最小编译修复，没有新增断言。

## 3. 验证

本轮实际运行（都在 `backend/`，用 `mise exec --`）：

- `gofmt -l <改动的 .go 文件>`：无输出。
- `go build ./...`：通过。
- `go vet` 改动的包：catalog、curation、curation/model、curation/program、library/upload、listening、operations、platform/postgres、platform/postgres/embedded、playback，外加 app，全部通过。
- `go test <上述 10 个包> -count=1`（单元）：全部 ok。L6 延后错误的改动之后单独重跑 `./internal/curation/program/`：ok。
- `go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`：ok。
- 定向集成：`scripts/test-integration.sh`，用 `ROOMUSIC_TEST_RUN` 限定，独立 Compose 项目。
  - 第一轮通过：
    - 操作记录：ListUnionsReleaseAndGroupTargets、ListFiltersBySourceRelease、ExternalOperationList；
    - 歌曲页：LibraryTrackSortingAndPagination、AddedAtUsesSourceCreatedAt、LibraryTrackSearch；
    - 听歌记录与 Subsonic：RecentAlbumTrackCursor、TestSubsonicBrowsePersonalAlbumLists；
    - 上传：AdminMusicUpload、AdminMusicUploadCompetingBatches；
    - 封面：ReleaseArtworkAttachmentUndoAndReplay、ReleaseArtworkRejectsUnsafeInputs；
    - 选版：SelectedCatalogNumberAlbumAndRestoreConflict、SelectedExternalPartialTrackPairs；
    - 艺人网页搜索 21 条（ArtistWebSearch.* 中除下面 4 条外）。
  - 第一轮失败：
    - `TestPostgreSQLArtistWebSearchOrderedQueue`、`QueueAcrossPages`、`StopResume`、`Configuration`：预期的行为改变，见下节；
    - `TestPostgreSQLSelectedConflictPreconditions`：已修，第二轮通过；
    - `TestPostgreSQLMigrationRollbackRoundTrip`：先是 imported_at 列序，后是 downmix 漏列，已修，第三轮通过（321s）。
  - 第二轮：SelectedConflictPreconditions、SelectedExternalLooseRecording 及第一轮的两条选版用例通过。
  - 第三轮：`TestPostgreSQLMigrationRollbackRoundTrip` 通过，临时探针 `TestPostgreSQLProbeArtistWebFill` 通过。探针文件已删除，未交付。
- 迁移在临时容器里手动执行 up → down → up：成功。down 前后的 `playback_zones` 列序、约束和数据摘要一致。
- 查询计划都用合成数据和 EXPLAIN ANALYZE 取得，数据见第 2 节。临时容器 `roomusic-scandb-explain` 和三个测试 Compose 项目都已清理。

返工轮（D27–D29）本轮实际运行：

- `gofmt -l`：`background_queues.go`、`process.go`、`migrations_rollback_integration_test.go`，无输出。
- `go build ./...`：通过。
- `go vet ./internal/app/ ./internal/platform/postgres/embedded/` 与 `go vet -tags integration ./internal/platform/postgres/`：通过。
- `go test ./internal/platform/postgres/embedded/ -count=1`：ok。
- `go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`：ok。
- `go test ./internal/app -run '^TestBackgroundQueueStatePriority$' -count=1`：ok。这是 `go test -list` 找到的后台队列单元用例。
- 临时容器 `roomusic-scandb-locks`（512 实测）与重建的 `roomusic-scandb-explain`（0192 EXPLAIN）都已删除。
- 定向集成，`ROOMUSIC_TEST_RUN='^(TestPostgreSQLMigrationRollbackRoundTrip|TestPostgreSQLModelUnverifiedReviewSurvivesScopeReplacement|TestPostgreSQLAttentionRefreshLockLimit|TestPostgreSQLAttentionRefreshWithDuplicateAndNullReleaseIDs|TestPostgreSQLBackgroundQueuesAPISamples|TestPostgreSQLBackgroundQueuesLoudnessModesAPISamples)$'`。后两条是 `go test -list` 找到的后台队列接口集成用例。结果：6 条全部通过（迁移往返 323s；BackgroundQueuesAPISamples、LoudnessModesAPISamples、ModelUnverifiedReviewSurvivesScopeReplacement、AttentionRefreshLockLimit、AttentionRefreshWithDuplicateAndNullReleaseIDs），脚本退出码 0。

未运行：

- `-race`（本机没有 gcc，留给 CI）；
- 整包集成测试与前端契约测试；
- 接口样本相关的整组用例（只改了迁移号）。

## 给测试代理：需要改的现有测试（行为有意改变）

1. `app/artist_web_search_queue_integration_test.go` 中的四条用例：
   - `TestPostgreSQLArtistWebSearchOrderedQueue`（约 130 行）；
   - `TestPostgreSQLArtistWebSearchQueueAcrossPages`（约 168 行）；
   - `TestPostgreSQLArtistWebSearchStopResume`（约 196 行）；
   - `TestPostgreSQLArtistWebSearchConfiguration`（约 280 行）。

   它们都假定全库 POST 响应里 `total` 已包含全部艺人。现在 POST 立即返回 `total=0, state=running`，由调度器后台入队。

   `newArtistWebSearchFixture(..., runModel=false)` 不启动调度器，入队不会推进，可以二选一：
   - 在用例里循环调用 `f.writer.FillArtistWeb(ctx, &curation.ArtistWebFill{})`，直到返回 false；
   - 开启调度器后轮询 `fill_actor IS NULL`。
2. 建议新增覆盖：
   - 后台入队跨页推进，以及 `fill_after` 的推进；
   - 页与页之间停止生效；
   - 进程重启（新的 `ArtistWebFill`）后从 `fill_after` 继续；
   - 入队中重复 POST 从头重入且不产生重复项；
   - L10 同一文件并发分块、写盘期间取消批次后暂存被清掉；
   - L8 并发读取合并为一次查询；
   - 0193 刷新函数的核对行改写语义（与 0192 等价）。
3. 改变但现有测试未覆盖的行为：
   - 进度计数最多滞后 30 秒，同一进程内 30 秒内两次查询可能拿到旧计数；
   - 目录图片选为封面时，“图片不属于该发行”的错误现在先于版本冲突返回，因为在锁外先核对；
   - L6 状态已变化的请求会多发一次 MusicBrainz 请求。
4. 返工后的变化：
   - `rollbackFixtures[193]` 已去掉整库刷新；0192 的刷新函数由现有的 `ModelUnverifiedReviewSurvivesScopeReplacement` 与 `AttentionRefresh*` 覆盖。
   - 第 2 点里“0193 刷新函数的核对行改写语义”的建议改为针对 0192。
   - 后台队列：建议补一条用例，全库开始后、第一页落库前，`GET /api/v1/admin/background/queues` 的 `artist_web` 行为 `running`、`remaining=0`。
   - R5 的值改为 512，没有测试依赖这个值。

## 4. 遗留与范围外发现

- 歌曲页 `artist` 排序的 B 路（缺首位艺人投影的曲目）仍是全表反连接，10 万曲约 34ms。要彻底解决，得保证投影对每首 present 曲目都有一行。
- 歌曲页深分页（offset 约 5 万）约 67ms，是 offset 分页本身的代价。
- `frequent` 需要全量按曲目计数，20 万条播放 251ms，没有维护计数表。
- 还有其他外键没有索引，删除路径少见，未纳入本迁移：users 上的多处引用、`upload_batches`、`scan_runs`、`library_roots` 的部分引用等。可以用 `pg_constraint` 对 `pg_index` 的查询列全再定。
- 上一版列出的“`background_queues` 艺人行在入队未完成时显示已完成”，已按 D29 修正。
- 外部库（两容器）的 `compose.external-db.yaml` 没有加参数，只写了提醒；要不要直接改部署文件，由部署子任务或人工决定。
