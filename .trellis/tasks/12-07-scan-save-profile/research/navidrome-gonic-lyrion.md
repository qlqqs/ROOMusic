# 外部项目扫描设计调研

我调研了三个项目，结论都来自源码。三个仓库都浅克隆在 `temp/scanner-research/`（该目录不进 Git），版本如下：Navidrome `a7269e6`（2026-12-07 的 master）、gonic `753207b`（v0.23.0）、Lyrion `46663a9`（public/9.2 分支）。没有改动任何项目文件。

## 一、Navidrome（v0.55 引入的新扫描器）

官方资料：仓库里的 `scanner/README.md`；v0.55.0 发行说明 https://github.com/navidrome/navidrome/releases/tag/v0.55.0 ；PID 文档 https://www.navidrome.org/docs/usage/pids/ ；缺失文件文档 https://www.navidrome.org/docs/usage/missing-files/ 。

**流程**（`scanner/scanner.go`）
1. 第 1 阶段处理目录，写入新增和改动的文件。
2. 第 2 阶段在缺失曲目里找被移动的文件。
3. 第 3 阶段（刷新专辑）和第 4 阶段（导入播放列表）并行执行。
4. 收尾依次是：垃圾清理、补排封面队列、刷新艺人和标签统计、更新库状态。

**跳过未改动内容，分两层**
- **目录级**（`folder_entry.go` 的 `hash()`）：对目录 mtime、子目录数、图片更新时间，以及每个文件的“文件名、大小、mtime”算 MD5。哈希和库里存的一致，整个目录直接跳过，连库都不查。注释里说明加入文件大小和 mtime，是为了应对 `rsync -a` 保留目录 mtime 的情况。
- **文件级**（`phase_1_folders.go`）：目录有变化时，只重读“文件 mtime 晚于库里 `UpdatedAt`”、库里没有、或已标记缺失的文件。
- 全量扫描靠 `LastScanStartedAt` 判断，所以中断后可以续扫。

**并发**
- 遍历目录只有一个 goroutine。
- 处理目录（读库加读标签）的并发数是 `DevScannerThreads`，默认 5。同一目录内按 200 个一批串行读标签，读取库是 go-taglib（WASM 版）。
- 写库阶段注释写明 `persistChanges is not reentrant`，并发固定为 1。每个目录一个事务（`WithTxRetry`，遇到数据库忙会重试），事务内逐行写入，没有批量插入。

**曲目身份与缺失处理**
- 曲目 ID 是随机生成的，按路径匹配已有记录。
- 另有可配置的 PID，默认 `musicbrainz_trackid|albumid,discnumber,tracknumber,title`。
- 文件不见了先标 `missing`，不删除。第 2 阶段按 PID 把缺失记录和本次新增记录分组配对，配对依次尝试：内容哈希完全相同 → 只有一对一候选 → 文件名相同。配上后新记录改用旧 ID，播放、收藏等记录得以保留。
- 是否删除缺失记录由 `Scanner.PurgeMissing` 控制，默认 `never`。

**专辑归组与统计重算**
- 专辑 ID 由按标签配置的 PID 决定，默认 `musicbrainz_albumid|albumartistid,album,albumversion`；配成 `folder` 就按目录归组。PID 配置变了会自动触发全量重扫。
- 第 1 阶段只写不完整的专辑，并把它标为“待刷新”。第 3 阶段对这些专辑读出全部曲目，重新算出专辑，有变化才写回。艺人统计和标签计数放到扫描结束后统一刷新。

**目录监视**
- 用 `rjeczalik/notify` 监听，`WatcherWait` 默认 5 秒去抖；正在扫描时推迟到 3 倍等待时间再试。
- 默认只扫描有变动的目录（`DevSelectiveWatcher=true`）。
- 定时扫描 `Scanner.Schedule` 默认关闭；`ScanOnStartup` 默认开启。

**数据库与性能手段**
- SQLite 连接参数：`_busy_timeout=15000&_journal_mode=WAL&synchronous=normal`，最大连接数取 max(4, CPU 数)。
- 全文检索是 FTS5，由触发器同步维护（`db/migrations/20260220173400_add_fts5_search.go`）。
- 封面在同一事务里写入 `artwork_queue` 表，由后台 worker 异步解析；全量扫描时只给还没有封面的条目排队。
- 默认在子进程里扫描（`DevExternalScanner=true`），防止主进程内存膨胀。
- 收尾会跑 ANALYZE（`db/optimize.go`）。

**用户反馈的问题**
- #3236（扫描超过 24 小时并内存溢出）、#3408（全量扫描内存暴涨）：都是 v0.55 之前的问题，维护者让用户试 develop 构建后关闭。
- #4781：上次更新信息的查询参数太多，报 "Expression tree is too large"。提交 `cde5992` 改为分批查询修复。
- #4835：每次全量扫描都会重刷部分多碟专辑。最终被自动标陈旧关闭，没有看到修复。
- #6594（未关闭）：复制时保留 mtime 会导致文件大小停在截断时的值。

## 二、gonic

**流程**（`scanner/scanner.go`）
- 用 `filepath.WalkDir` 单线程遍历。
- 每个目录：先 `ReadDir`，再逐个文件取时间信息，然后用一条查询读出该目录在库里的曲目。
- 增量扫描只处理“mtime 晚于 `UpdatedAt`”或新出现的文件；全量扫描（`IsFull`）全部重读。
- 没有目录级跳过，每次都要遍历并检查每个文件。
- 收尾依次清理曲目、专辑、专辑元数据、艺人、流派、书签。

**并发与写库**
- 全程单线程。
- 标签在事务外读取（注释说明是为避免读盘时占着数据库锁），然后每个目录一个事务。
- 清理阶段按 999 个 ID 一个事务分块删除（`db/db.go` 的 `TransactionChunked`）。

**曲目身份与缺失**
- 专辑就是目录（`root_dir`、`left_path`、`right_path` 三个字段）；曲目由“专辑 ID + 文件名”确定。
- 缺失处理是标记-清除：扫描时记下见过的 ID，结束后直接删掉没见过的。
- 没有找到移动检测。

**专辑归组**
- README 要求“同一专辑的文件必须在同一目录，一个目录只放一张专辑”。
- 专辑元数据只取目录里第一首曲目的标签（`populateTrackAndArtists` 里的 `first`）。

**目录监视与定时**
- fsnotify 监听，批处理间隔 10 秒。
- 收到删除事件就跑一次带清理的扫描；其他事件只重新遍历变动的目录，不做清理。
- `-scan-interval` 按分钟定时，默认关闭。

**数据库**
- ncruces 的 SQLite（WASM 版）。PRAGMA：`busy_timeout(30000)`、`journal_mode(WAL)`、`foreign_keys(ON)`、`cache_size(-32000)`；最大连接数 4。
- 封面只存图片文件名，或存带内嵌封面的曲目 ID。

**用户反馈的问题**
- #480：20 万文件的增量扫描吃掉超过 5 GB 内存，原因是 taglib 文件句柄没关。提交 `7cd1beec` 加上 `defer f.Close()` 后降到约 100 MB。
- #187：201 万曲目首次扫描 9 到 11 小时，清理艺人一步就花了 36 分钟。现在的实现是一条 `DELETE ... NOT IN (UNION)` 语句。
- #768：目录里有一个坏文件就整目录跳过。现在的代码会跳过坏文件、继续处理其余文件。

## 三、Lyrion Music Server

**流程**
- 扫描在独立的 `scanner.pl` 进程里跑（`Slim/Music/Import.pm` 用 `Proc::Background` 启动）。
- 第一步：异步遍历目录，把每个文件的 `url`、mtime、大小写入 `scanned_files` 表（`Slim/Utils/Scanner/Local/AIO.pm`，最多 8 个 AIO 并发请求）。
- 第二步（`Slim/Utils/Scanner/Local.pm` 的 `rescan`）：用 SQL 生成三张临时表——`dbonly`（库里有、磁盘上没有）、`diskonly`（新文件）、`changed`（mtime 或大小变了），按“删除 → 更新 → 新增”顺序处理。粒度是单个文件。
- 全量扫描就是 `--wipe`：清空库，全部当作新文件导入。
- 收尾（`runScanPostProcessing`）：后处理导入器，其中全文检索按权重 90 整表重建（`Slim/Plugin/FullTextSearch/Plugin.pm`）→ 封面导入器 → `updateStandaloneArtwork` → 预生成缩略图 → `optimizeDB`（对 library.db 和 persist.db 做 VACUUM）。

**并发与写库**
- Perl 单线程，标签由 Audio::Scan（XS 扩展）逐个读取。
- 扫描进程关闭自动提交（`AutoCommit=0`），SQLite 下每 50 条提交一次（`CHUNK_SIZE`，注释说明这个值决定 WAL 文件的最大体积）。
- 待处理列表用 `LIMIT` 分页读取，避免长时间读查询挡住 WAL checkpoint。

**曲目身份与缺失**
- 以 URL（路径）为准。缺失文件直接删除；移动文件等于删除后重新新增。
- 播放统计单独存在 persist.db，用 `urlmd5` 或 MusicBrainz ID 找回（`Slim/Schema/TrackPersistent.pm`）。PR #1638 改为优先用 `MUSICBRAINZ_RELEASETRACKID`。

**专辑归组**（`Slim/Schema.pm` 的 `_createOrUpdateAlbum`）
- 按标签归组：专辑名，加上 MusicBrainz 专辑 ID、碟号或总碟数（受 `groupdiscs` 设置影响）、专辑艺人（合辑时用“群星”）、合辑标记。
- 只有缺少 MusicBrainz ID、碟号、总碟数时，才退回按“同一目录”判断。
- 专辑在每首曲目入库时更新。曲目有改动时，对受影响的专辑用 SQL 整批重建 `contributor_album`。

**目录监视与定时**
- 自动重扫设置 `autorescan` 默认关闭。
- Linux 下用 Linux::Inotify2。文件事件上提到所在目录，`BATCH_DELAY=15` 秒去抖，去掉被父路径包含的子路径。正在扫描时直接丢弃事件；重扫期间关闭监视。
- 网络共享退回到按 `autorescan_stat_interval`（默认 10 分钟）轮询，逐个检查每个文件。
- 定时重扫由 Rescan 插件（`Slim/Plugin/Rescan`）负责。

**数据库**（`Slim/Utils/SQLiteHelper.pm`）
- `synchronous=OFF`、WAL。`wal_autocheckpoint` 在扫描进程里是 10000，在服务进程里是 200。
- `cache_size` 默认 2000 页；开启高内存选项（`dbhighmem`）后是 20000 页，并设 `temp_store=MEMORY`。
- 查询用 `prepare_cached` 缓存。
- 缩略图存在单独的 SQLite 缓存库里（`Slim/Utils/ArtworkCache.pm`）。

**用户反馈的问题**：GitHub 上与大曲库扫描性能直接相关的问题，没有找到。Changelog7 里有一条：“修复开启高内存选项时，大曲库扫描内存不足崩溃”。

## 四、最值得借鉴的做法

1. **目录级指纹跳过**：Navidrome 把目录 mtime、文件清单和每个文件的大小、mtime 一起哈希，没变的目录连库都不查。gonic 和 Lyrion 都要逐个文件检查。
2. **读标签和写库分开**：可以并发读标签（Navidrome 默认 5 个 worker；gonic 在事务外读），写库只用单个写入者，每个目录或每 N 条提交一次（Navidrome 按目录，Lyrion 每 50 条）。
3. **汇总推迟到收尾集中算**：只给受影响的专辑打标记，最后统一按全部曲目重算，有差异才写回。艺人统计、全文检索、封面都放到最后或交给后台队列。
4. **缺失先标记、不删除，再按 PID 配对识别移动**，这样能保住播放和收藏记录。删除另设开关控制。
5. **差异计算交给 SQL 集合操作**：Lyrion 先把磁盘快照写进表，再用三张临时表算出删除、新增、改动，分页处理以免挡住 WAL checkpoint。
6. **SQLite 设置**：都开 WAL、加长 busy_timeout；扫描时调大 checkpoint 阈值和缓存；大量 ID 分批查询，避免超出 SQLite 参数上限（Navidrome #4781，gonic 用 999 一批）。
7. **扫描放进独立进程**（Navidrome、Lyrion 都这样），防止内存泄漏拖垮主服务；监视事件去抖 5 到 15 秒，并合并到目录级。
