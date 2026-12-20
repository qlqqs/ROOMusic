# scan-fix-database 测试报告

工作目录 `scan-database`，分支 `fix/scan-database`。只改测试文件，没有改实现，没有提交 Git。

## 1. 改动文件

新增：

| 文件 | 说明 |
| --- | --- |
| `backend/internal/platform/postgres/embedded/process_test.go` | R5：`postgresCommand` 的参数里有且只有一个 `-c max_locks_per_transaction=512` |
| `backend/internal/operations/list_filter_plan_integration_test.go` | R13a：发行、艺人、专辑、来源四路筛选，结果与改前 OR 写法逐条一致；计数与分页的计划用到四个索引，没有 `Seq Scan on operations` 和 `SubPlan` |
| `backend/internal/curation/program/match_request_outside_tx_integration_test.go` | L6：MusicBrainz 替身在处理请求时另开连接尝试拿同一发行的选择串行锁；覆盖 `SelectMatch`、`SelectExternal` 和外部预览；请求期间替换快照后仍拒绝为 `item_stale`；同键重放不再请求来源 |
| `backend/internal/catalog/analysis_progress_cache_integration_test.go` | L8：16 个并发读取只聚合一次，30 秒内复用旧计数；把缓存时间往回拨一个有效期后重查；参数变化时也重查 |
| `backend/internal/playback/analysis_progress_shared_integration_test.go` | L8：同一个提供者被 8 个并发的 `LoadProgress`、`LoadQueueProgress` 读取，只聚合一次 |
| `backend/internal/catalog/library_tracks_sort_parity_integration_test.go` | 歌曲页 `added_at_desc` 和 `artist` 两种排序：用 6 种页大小逐页翻完，结果与改前的 ORDER BY 参照查询逐行一致，“播放全部”的顺序也一致；计划里用到新索引 |
| `backend/internal/listening/album_lists_integration_test.go` | L9：recent 和 frequent 用 6 种页大小翻完所有偏移，结果与改前的整体聚合一致；recent 的分批读取能走 `play_history_user_recent_idx` |
| `backend/internal/app/upload_chunk_locking_integration_test.go` | L10：同一文件同一偏移并发、不同文件在写盘期间并发、写盘期间取消批次、写盘期间取消文件夹 |

修改：

| 文件 | 说明 |
| --- | --- |
| `backend/internal/app/artist_web_search_queue_integration_test.go` | 改写四条既有用例。新增 `TestPostgreSQLArtistWebSearchBackgroundFill`，加上辅助函数 `fillArtistWeb`、`waitArtistWebFilled`、`requireArtistWebBackgroundRow` |
| `backend/internal/app/release_artwork_behavior_integration_test.go` | L5：`RejectsUnsafeInputs` 增加两种过期版本的情况：图片不属于该发行时报 `invalid_input`，图片属于该发行时报 `revision_conflict` |
| `backend/internal/playback/analysis_settings_integration_test.go` | 新增 `expireAnalysisProgress`；`waitAnalysisProgress` 每次轮询前清空提供者的进度缓存 |
| `backend/internal/playback/analysis_progress_eta_integration_test.go` | 每次检查前清空缓存 |
| `backend/internal/playback/analysis_worker_sonic_integration_test.go` | 三处读取进度前清空缓存 |

## 2. 各项与取舍

### 既有用例的修改

- **艺人网页队列**（`OrderedQueue`、`StopResume`）：这两条开了调度器。POST 后轮询 `fill_actor IS NULL AND fill_after IS NULL`，间隔 10 毫秒，最多等 15 秒，再用 GET 核对总数。原来对顺序、位置、停止与接续、代次的断言都保留。`StopResume` 加了一条断言：停止后两列已清空。
- **`QueueAcrossPages` 和 `Configuration`**：这两条不开调度器。断言 POST 立即返回 `running` 且 `total=0`，然后循环调用 `FillArtistWeb` 直到返回 false，再核对原来的跨页总数和证据。401 位候选应分成 3 页。
- **L8 带来的进度用例回归（实现代理没有跑这些用例）**：分析进度改为进程内缓存 30 秒后，playback 里会在数据变化后立刻读进度的用例会读到旧计数，在轮询的 5 秒内必然失败。涉及 `waitAnalysisProgress` 的几条用例、`SonicAnalysisRemainingSeconds`、`SonicAnalysisProgress` 和 `AnalysisWorkerSonicWithoutLibraryLoudness`。
  - 计数可以滞后 30 秒是有意的设计，所以没有改实现。测试在读取前清空提供者的缓存。
  - 写法：在包内把字段赋为零值，`p.counts = catalog.AnalysisProgressCache{}`。
  - app 层的两条分析进度样本用例前后两次读到的计数相同，不受影响，本轮实际运行也通过了。

### 按验收项新增的用例

- **R5**：只写了参数单元测试，没有做 53200 的大规模复现。实现代理的实测数是：512 时同一事务取 11 万把 advisory 锁成功，12 万把报 `out of shared memory`；默认 64 时 6 万把失败。
- **R13a**：样本是 6000 条噪声记录加 9 条目标记录，其中包括同时命中多路、目标列和目标表都有、同一时刻并列的记录。在只读事务里 `SET LOCAL enable_seqscan=off` 后看计划，计数和分页都必须用到四个索引。
  - 改前的写法用 OR 连接 EXISTS，计划里会出现 `SubPlan`，也用不上 `operations_target_index`，所以这条断言在改前会失败。
- **R13b 与 D29**（`BackgroundFill`，450 位艺人）。下面各项都有断言：
  - POST 立即返回 `running` 且 `total=0`，入队任务登记了发起人，后台队列面板的艺人行是 `running`、`remaining=0`（D29）；
  - 每一步 `fill_after` 都等于候选按 UUID 排序后第 200、400 位；
  - 换一个新的 `ArtistWebFill` 模拟重启，从 `fill_after` 之后继续；
  - DELETE 之后两列清空，旧的和新的 Fill 都返回 false，也不再写入；
  - 停止后再次开始时从头重入，入队过程中再 POST 一次，`fill_after` 回到开头；
  - 最终 450 位，没有任何艺人有重复项；完成后两列清空。
- **歌曲页排序**：样本覆盖有无文件建立时间混合、跨两路的同一时刻并列、发布后才加入因而缺投影的曲目、艺人名中英文都超过 128 字且前 128 字相同、多人署名、空艺人和缺失曲目。参照查询直接用包里没有改过的 `releaseTrackOrder`、`artistTrackOrder` 拼出改前的 ORDER BY。
  - 结果对照在改前当然也通过（参照就是改前的写法），它保证的是“改后与改前逐行一致”。
  - 能在改前失败的是计划断言（`SET LOCAL enable_seqscan=off`），因为改前没有这两个索引。
- **L5**：用过期版本选“不属于该发行的图片”时得到 `invalid_input`，改前会先报 `revision_conflict`，所以这条在改前会失败。对照组是用过期版本选该发行自己的图片，得到 `revision_conflict`。原来的成功、重放、撤销用例 `AttachmentUndoAndReplay` 由实现代理跑过，本轮没有重跑。
- **L6**：串行锁试锁这个办法在改前的 `SelectMatch` 和 `SelectExternal` 上必然失败，因为改前请求发生在持锁的事务里。
  - 外部预览原来用的是不加锁的只读事务，试锁检测不到，所以预览只核对请求次数。
  - 没有用 `pg_stat_activity` 查 `idle in transaction`：集成测试各个包并行共用同一个数据库，会被别的包的会话误判。
- **L8**：见上面两条新用例。把缓存时间往回拨一个有效期来模拟过期，不实际等待。改前提供者每次都直接聚合，“只聚合一次”的断言会失败。
- **L9**：样本里最近 700 条播放都在同一组，第二个组要跨过第一批 500 条才会出现。另外覆盖 10 个组在同一时刻并列、缺失曲目的播放时间更晚、一组有两个版本、另一位用户有 400 条播放。偏移覆盖到末尾和越过末尾。
  - 计划断言：合成样本只有 65 首曲目，规划器会改为按曲目回查、再在上层排序，它在这个规模下的选择是合理的。所以在只读事务里同时关掉 seqscan 和 sort，证明索引能直接给出顺序；没有这个索引时只剩排序路径，断言会失败。
  - 实际规模下的计划，以实现代理在 20 万条播放上测的 5.3 毫秒一批为准。
- **L10**：
  - 同一文件同一偏移：并发发送内容不同的两块，结果必须是一个成功、一个 `offset_conflict`，暂存文件的内容必须是赢家那一块，后续分块从赢家的位置接着写。如果两块在锁外同时写盘，就可能出现暂存内容与已提交进度不一致。
  - 写盘期间：没有给实现加测试钩子。办法是发一个 32 MiB 的分块，等暂存文件已经建立、请求还没有返回时，去发另一个文件的分块，或者取消批次、取消文件夹。
    - 不同文件：另一个文件的分块必须在大分块返回之前完成。
    - 取消：大分块必须返回 `upload_state_conflict`，暂存目录被清掉，文件状态是 `cancelled`，批次状态是 `cancelled`（取消批次时）或 `uploading`（取消文件夹时）。
    - 观察窗口来自写盘和 fsync 的耗时。每项最多换 10 个批次重试，10 次都没观察到才判失败；本机每项第一次就观察到了。
    - 改前整个过程都在行锁内，另一个文件的分块、取消请求都要等大分块写完，“写盘期间”的观察条件不会成立，所以这几项在改前会失败。

### 范围与新出现的取舍

- **没有直接测 R13b 页内的乐观核对**：`FillArtistWeb` 在“事务外算好证据”和“锁内核对”之间被停止的那一刻没有测试钩子，测不到这个时间点。现有用例覆盖的是两页之间停止。实现是在锁内用 `fill_actor`、`fill_after` 做乐观核对，代码审阅后没有发现问题。
- **迁移 0193 的重放用例**：用 `migrations.Files.ReadFile` 重放旧迁移的用例里，只跑了重放内容涉及 `playback_zones`、`catalog_refresh_attention` 或会经过 0193 回退的那些：
  - 0177 会重定义 `catalog_refresh_attention`：`CatalogIndexesAttentionStatements`、`CatalogIndexesCorrectionRetryAll`、`CatalogIndexesCorrectionSummaryAndInboxParity`；
  - 0170 涉及 `playback_zones`：`SonosMergeAndMigration`；
  - 这一条会把 0091 之后的回退全部执行一遍，再重新升级，其中包括 0193 和 0192：`整理迁移旧待办为可采纳建议`。

  其余的没有跑，理由如下：
  - 从空库只升级到 0084、0145、个人同步迁移，或 steward 的 0051、0053 为止：不会执行到 0193；
  - 重放 0052、0054、0055、0064、0156、0163、0169、0180：经 grep 核对，这些文件都不涉及上面几个对象。

## 3. 验证

本轮实际运行（都在 `backend/` 下用 `mise exec --`；Docker 用 `sg docker -c`）：

- `go vet`：app、operations、curation/program、catalog、playback、listening、platform/postgres/embedded，全部通过。`gofmt -l` 检查了所有新增和修改的测试文件，没有输出。
- `go test ./internal/platform/postgres/embedded/ -run TestPostgresCommandSetsMaxLocksPerTransaction -count=1`：通过。
- `go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`：通过。
- 第一轮定向集成，45 条。用例名已用 `go test -list` 核对，45 条都存在。日志在 `temp/test-run-1.log`。
  - 41 条通过：
    - 艺人网页队列 4 条改写的用例；
    - `ReleaseArtworkRejectsUnsafeInputs`；
    - 上传 8 条：`AdminMusicUpload` 下的 LooseScanScope、RootUnavailable、DefersScan、DefersScanWithoutRunningScan、Bearer、BearerAuthorization、BearerSharesMCPThrottle、APISamples；
    - 样本 3 条：`TestPostgreSQL(DiagnosticsAPISamples|SystemAPIResponseSamples|InboxAPISamples)`；
    - 重放 5 条（见上一节）；
    - 分析进度：`AudioAnalysisProgressAPISamples`、`AudioAnalysisSettingsAPISamples`，以及 playback 里 9 条进度相关用例（含新增的 `AnalysisProgressProviderSharesAggregate` 和非 TestPostgreSQL 前缀的 `TestAnalysisWorkerSonicReanalyzesLegacyTagsAndRefreshesIndex`）；
    - 歌曲页：`LibraryTracksAPISamples`、`LibraryQueue`；
    - 操作记录：`ListTargetFiltersUseIndexes`、`ListOrdersPagesAndFiltersByTarget`、`CurationFilterPlans`；
    - 选版：`SelectedRequestsHoldNoTransaction`；
    - 分析进度缓存：`AnalysisProgressCacheSharesOneAggregate`。
  - 4 条失败，都是我新写的用例本身有问题，实现没有缺陷：
    - `BackgroundFill`：开始后的断言把 `fill_actor` 写成了应为空；
    - `UploadChunkLocking`：批次名拼进了带斜杠的子用例名，清单被拒为 `invalid_input`；
    - 歌曲页计划断言：用 “UNION ALL” 去匹配，误捕获了取摘要的 SQL，结果对照部分全部通过；
    - L9 计划断言：小样本下规划器选按曲目回查（见上），结果对照部分全部通过。
- 第二轮，只重跑修过的 4 条：`^(TestPostgreSQLArtistWebSearchBackgroundFill|TestPostgreSQLAdminMusicUploadChunkLocking|TestPostgreSQLLibraryTrackSortsMatchReference|TestPostgreSQLAlbumListsMatchFullAggregation)$`，全部通过，脚本退出码 0。日志在 `temp/test-run-2.log`。
- 测试脚本建的 Compose 项目已自动清理，`docker ps -a` 里没有残留的 `roomusic-compose-test` 项目。

沿用实现代理的结果，没有重跑（相关代码没有再改）：

- `TestPostgreSQLMigrationRollbackRoundTrip`；
- 后台队列的两条样本用例；
- 艺人网页搜索的另外 21 条；
- `ReleaseArtworkAttachmentUndoAndReplay`；
- 选版的 4 条既有用例；
- 操作记录的 `ListUnionsReleaseAndGroupTargets`、`ListFiltersBySourceRelease`；
- 歌曲页的 3 条既有用例；
- `RecentAlbumTrackCursor`、`TestSubsonicBrowsePersonalAlbumLists`；
- `AdminMusicUpload`、`AdminMusicUploadCompetingBatches`；
- 各改动包的单元测试。

没有运行：

- `-race`：本机没有 gcc，留给 CI；
- 前端契约测试：只改了样本里的迁移号，由主代理合入后跑；
- `TestStewardAPIRouteCoverage`：没有改管家路由或工具目录；
- 整包集成测试。

## 4. 遗留与范围外发现

- **L8 的可见滞后**：分析在跑时，进度页和后台队列面板最多滞后 30 秒才看到新计数，用户手动刷新也一样。这是设计取舍，在这里记一笔。如果希望分析进行中更及时，可以让工作者写入结果后让缓存失效，这不在本子任务范围内。
- **R13b 页内的乐观核对**：见第 2 节，没有测试钩子。
- **R5 大规模复现**：沿用实现代理的实测数，没有在测试里复现。
- **L10 的观察窗口**依赖写盘和 fsync 的耗时。如果 CI 的磁盘极快（比如 tmpfs），可能 10 次都抓不到窗口，用例会报“10 次都没能在写盘期间完成观察”。本机每项第一次就成功。
- **实现代理第 4 节列出的遗留项没有变化**：歌曲页艺人排序的 B 路仍是全表反连接；深分页的代价；`frequent` 要全量按曲目计数；还有其他外键没有索引。
