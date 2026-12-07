# 外部项目扫描设计调研

我查了四个项目，并补查了 Roon。Jellyfin、beets、Funkwhale 读的是源码：浅克隆在 `temp/research-scan-refs/`，提交分别是 jellyfin `b872d73`、beets `34723d8`、funkwhale `04cd2ec`。Plex 和 Roon 只有官方文档和论坛帖。support.plex.tv 对抓取返回 403，所以 Plex 设置项的原话来自搜索摘要，不是我打开页面读到的。项目文件没有改动。

## 1. Jellyfin

**扫描阶段**（入口 `Emby.Server.Implementations/Library/LibraryManager.cs` 的 `PerformLibraryValidation`）
1. 校验顶层库目录（`ValidateTopLibraryFolders`）。
2. `RootFolder.ValidateChildren(recursive)` 逐个目录递归，占进度的前 96%。
3. 依次运行各个 `ILibraryPostScanTask`（`RunPostScanTasks`），占最后 4%。

- 每个目录的处理在 `MediaBrowser.Controller/Entities/Folder.cs` 的 `ValidateChildrenInternal2`：先把目录完整枚举完，再用解析器（ItemResolver）把文件变成条目，和数据库里已有的子项按 Id 比对，然后分成新增、变化、删除三类。
- 新增条目整目录一次批量写入（`LibraryManager.CreateItems`），变化的条目逐个写库（`UpdateToRepositoryAsync`）。

**跳过未变文件**
- 按单个文件比 mtime。`MediaBrowser.Providers/MediaInfo/ProbeProvider.cs` 的 `HasChanged` 判断文件修改时间和库内 `DateModified` 是否相差超过 1 秒（`BaseItemExtensions.HasChanged`）。
- 媒体信息缺失时也会重新探测。
- 不比文件大小，也不算哈希。
- 读标签用 ATL 库加 ffprobe（`AudioFileProber.cs`）。

**并发**
- 扫描的并发度由 `LimitedConcurrencyLibraryScheduler` 控制。配置项 `LibraryScanFanoutConcurrency` 默认 0，表示 CPU 核数减 3；核数不超过 3 时串行。
- 另有 `LibraryMetadataRefreshConcurrency`（元数据刷新并发数）。
- 数据库从 10.11 起改用 EF Core 加 SQLite。

**条目身份与缺失文件**
- 条目 Id 等于 MD5(类型全名 + 路径)，见 `LibraryManager.GetNewItemIdInternal`。所以文件移动或改名等于删掉旧条目、新建一个。
- 缺失的文件在本轮扫描里直接 `DeleteItem`，没有“标记缺失”状态，也没有宽限期。
- 保护措施只有两条：
  - 库目录不可访问时，保留原有子项（`IsLibraryFolderAccessible`）。
  - 枚举目录时出现 I/O 异常，直接返回、不删任何东西。注释原话：“must not look like removed files”。

**专辑分组**
- 按目录分。`Resolvers/Audio/MusicAlbumResolver.cs` 把含音乐的目录认作专辑，并识别光盘子目录（`discSubfolderCount`）。
- 艺人和流派是扫描后的汇总步骤：`Validators/ArtistsValidator.cs` 用 `GetAllArtistNames` 从标签收集名字、建立或刷新艺人条目，再批量删除已经没有歌曲的艺人。`GenresValidator`、`MusicGenresValidator` 同理。

**文件监控**
- 每个库可单独开 `EnableRealtimeMonitor`。
- 防抖在 `IO/FileRefresher.cs`：每来一个变更就把计时器重置为 `LibraryMonitorDelay`（默认 60 秒）。到时后把受影响的路径向上找到最近的、仍然存在的库条目，只对它调用 `ChangedExternally()`，也就是局部扫描。

**大库问题与修复**
- 10.11.0 升级后，一位用户的扫描从 2 分 30 秒变成 30 分钟：[#15070](https://github.com/jellyfin/jellyfin/issues/15070)。另有用户扫描卡死、日志满是 `database is locked`：[#15057](https://github.com/jellyfin/jellyfin/issues/15057)。两个都已关闭，我没有核实各自的修复内容。
- 后续合并的修复 PR：
  - [#17762](https://github.com/jellyfin/jellyfin/pull/17762)：变更通知批次在大扫描中一直不关闭，导致整棵条目树留在内存。改为窗口从第一个变更算起、上限 2000 条。
  - [#17884](https://github.com/jellyfin/jellyfin/pull/17884)：目录的子树扫完就释放子项缓存，峰值内存从 5.78 GB 大幅下降。
  - [#18645](https://github.com/jellyfin/jellyfin/pull/18645)：单批超过 3.3 万条时报 SQLite “too many SQL variables”，改为把整个列表作为一个参数绑定。
  - [#18004](https://github.com/jellyfin/jellyfin/pull/18004)：演职人员信息没变就不扫描、不写库。
- 论坛另有一位用户反映 MusicBrainz 插件限速拖慢扫描，单人报告，未核实：https://forum.jellyfin.org/t-long-library-scans-musicbrainz-rate-limit-change?pid=25193

## 2. beets

**流水线**（`beets/importer/session.py` 的 `run`，各阶段在 `beets/importer/stages.py`）
1. `read_tasks`（读标签发生在这一步）或 `query_tasks`。
2. 可选 `group_albums`。
3. `lookup_candidates` 加 `user_query`（自动打标签时）或 `import_asis`。
4. 插件阶段。
5. `manipulate_files`。

**并发**
- `beets/util/pipeline.py` 是基于生成器的流水线，每个阶段一个线程，阶段之间用有界队列连接（导入时 `QUEUE_SIZE=128`）。
- 一个阶段可以传入多个协程来并行，但导入流水线里没有用到。
- 配置项 `threaded` 默认开。官方说明是让不同专辑的拷贝和 MusicBrainz 查询重叠进行（`docs/reference/config.rst`）。

**数据库写入**
- `beets/dbcore/db.py` 用一把全局 `_db_lock`，保证同一时间只有一个 SQLite 事务。
- 每个导入任务（一张专辑）在一个事务里写入（`ImportTask.add`，`with lib.transaction()`）。

**跳过未变**
- 导入时按目录跳过：`incremental` 模式把导入过的目录元组记进状态文件 `taghistory`；`tagprogress` 用于中断后续传。
- `beet update`（`beets/ui/commands/update.py`）按单个文件比 mtime（`current_mtime() <= item.mtime` 就跳过）。mtime 变了但标签没变时，也会写回新的 mtime，下次不再检查。

**缺失与移动**
- `beet update` 发现文件不存在就直接 `item.remove`，没有宽限期。
- 没有移动识别。条目以数据库自增 id 和 path 为准，由 beets 自己移动的文件会更新 path。
- 没有文件系统监控。

**专辑分组**
- 默认按目录分：`tasks.py` 的 `albums_in_dir`，用 disc/cd 等正则把多碟子目录合并。
- `group_albums` 改为按标签 (albumartist 或 artist, album) 分组。
- 查重键 `duplicate_keys` 可配置，含 `mb_albumid`。
- 专辑字段在 update 结束后，从受影响专辑的第一首歌回写，属于批末汇总。封面靠插件阶段处理。

**性能问题**
- items 表缺 `album_id` 索引，加上后查询约快 4 倍：[#5809](https://github.com/beetbox/beets/issues/5809)。现在 `models.py` 已有 `idx_item_album_id`。
- 1 万首歌时常用操作就很慢，瓶颈在模型对象构建：[#2388](https://github.com/beetbox/beets/issues/2388)。
- 库放在 sshfs 挂载上时导入极慢：[#5751](https://github.com/beetbox/beets/issues/5751)。

## 3. Plex（只有文档和论坛）

- **扫描与刷新分开**：“Scan Library Files”只处理文件的增、删、移动，元数据刷新是另一项操作：https://support.plex.tv/articles/200289306-scanning-vs-refreshing-a-library/
- **跳过粒度**：官方没有说明。论坛帖显示扫描器按目录比对路径、大小和 mtime，目录内文件数不一致就整目录重扫（“database had 388 files, can't skip”）：https://forums.plex.tv/t/pms-scanner-question/38330 。同名同大小的替换文件可能漏检：https://forums.plex.tv/t/unable-to-detect-a-replaced-file/709783
- **缺失文件**：条目进回收站、标为 Unavailable，清空回收站才真正删除；也可以开“每次扫描后自动清空”：https://support.plex.tv/articles/200289326-emptying-library-trash/
- **文件监控**：“Run a partial scan when changes are detected”只扫变化的目录（https://support.plex.tv/articles/200289526-library/ ，原话来自搜索摘要）。Linux 上依赖 inotify，论坛建议调高 `max_user_watches`（社区说法）：https://forums.plex.tv/t/linux-tips/276247/9
- **延后的分析**：声学分析（sonic analysis）和响度分析可以在入库时做，也可以排进夜间维护窗口，积压的分几晚做完：https://support.plex.tv/articles/sonic-analysis-music/
- **专辑分组**：官方要求一张专辑一个目录、标签准确。论坛反映嵌入的 MusicBrainz ID 并不能稳定决定匹配结果：https://forums.plex.tv/t/plex-music-scanner-matching-with-embedded-musicbrainz-tags/865310
- **移动识别**：没有找到。
- **大库**：
  - 18.5 万首加载约 3.5 天：https://forums.plex.tv/t/how-to-setup-large-music-library-185-000-tracks-and-access-via-plexamp-very-slow/618477?page=2
  - 1.30.1 新增“Database Cache Size”，默认 40 MB，此前 SQLite 缓存约 2 MB：https://forums.plex.tv/t/database-cache-size-mb-optimal-setting-for-large-library/852506
  - 极大的平铺目录会让扫描器卡住：https://forums.plex.tv/t/plex-music-library-scanning-slowly-or-not-at-all/679920

## 4. Funkwhale

**导入流程**
- `api/funkwhale_api/music/management/commands/import_files.py` 遍历目录，每 1000 个文件一批（`--batch-size`）。
- 每批先查库：`filter_matching` 用一条 `source__in` 查询筛掉已导入的路径，所以跳过粒度是路径。
- 每个文件建一个 Upload，再调用 Celery 任务 `music.process_upload`（`tasks.py`）。`--async` 时用 `.delay` 并发执行，否则同步执行。
- `process_upload` 的步骤：读标签（mutagen）、校验、在一个事务（`transaction.atomic`）里取得或创建艺人、专辑、曲目，然后写 Upload。
- 封面在当场补：专辑没有封面时调用 `populate_album_cover`。
- 权限反范式表在当场写：`TrackActor.create_entries`，批量写入时 `bulk_create batch_size=5000`。
- 网页触发的 `music.fs_import` 任务最终调用同一个命令（同步、原地导入）。

**变化检测**
- `--update` 对每个已有的原地导入文件重算校验和：sha256，只读文件开头 100 KB（`common/utils.py get_file_hash`，`HASHING_CHUNK_SIZE`）。
- 文件不存在时直接 `upload.delete()`。
- 孤立的曲目、专辑、艺人由 `--prune` 在最后统一清理（`prune_library`）。

**文件监控**
- `--watch` 用 watchdog。
- 防抖：事件按路径去重，静默 2 秒后才处理（`process_load_queue`，`flush_delay = 2`）。
- 事件处理：
  - moved：只改 `source`，保留曲目身份。
  - deleted：删 Upload，并标记需要 prune。
  - modified/created：先比校验和，再更新元数据或新导入。
- 官方文档：https://docs.funkwhale.audio/administrator/import.html

**专辑分组**
- 按标签分：有专辑 MBID 时按 MBID 匹配，否则按标题（不分大小写）加艺人署名匹配（`get_or_create_album_artist_credit_and_album`）。

**大库问题**：没有找到具体的问题单或论坛帖。

## 5. Roon（只有文档和社区帖）

- **文件监控**：本地盘实时监控；网络共享不能可靠收到通知，所以有“Automatic Re-scan Interval”，默认 4 小时：https://help.roonlabs.com/portal/en/kb/articles/faq-what-s-a-watched-folder
- **后台工作窗口**：元数据更新和网络共享重扫放在“Background Work”窗口里，默认凌晨 1 点到 5 点：https://help.roonlabs.com/portal/en/kb/articles/what-is-background-wo
- **音频分析**：后台进行，可以限速，未分析的歌曲在播放时按需分析：https://help.roonlabs.com/portal/en/kb/articles/audio-analysis
- **缺失文件**：先变为不可用，用户手动执行“Clean Up Library”才遗忘：https://help.roonlabs.com/portal/en/kb/articles/clean-up-library
- **移动识别**：官方没有说明。社区说法是按音频内容识别，改名不影响：https://community.roonlabs.com/t/changing-the-location-of-music-files-any-hints/4707/4
- **大库**：20 万首算“很大”；有报告 25 GB 的数据库占用约 24 GB 内存：https://community.roonlabs.com/t/memory-requirements-for-large-libraries-plus-an-observation-on-restore/258808

## 跨项目可复用做法

1. **按单个文件比 mtime 跳过**：Jellyfin 容差 1 秒，beets 是“没变就跳过、只有 mtime 变也回写”。Plex 据论坛另加目录级的文件数比对，可以整目录跳过。全文件哈希只用于确认移动或改动，Funkwhale 只哈希开头 100 KB。
2. **删除之前先确认看得见**：目录枚举失败或库根不可访问时不删除（Jellyfin）；先标记缺失、再由人或定时任务清理（Plex 回收站、Roon Clean Up）。
3. **汇总放到扫描之后**：艺人、流派的汇总以及孤立实体清理，都在扫描完成后批量做（Jellyfin 后置任务、Funkwhale prune、beets 批末回写专辑）。耗时的分析排进维护窗口（Plex、Roon）。
4. **写库**：要么像 beets 那样一把全局锁、每张专辑一个事务，要么按目录批量插入（Jellyfin）。批量查询要避免一个列表元素绑定一个参数（Jellyfin #18645）。
5. **控制内存**：变更通知按固定窗口加条数上限分批（Jellyfin #17762）；目录子树扫完立即释放缓存（#17884）。
6. **防抖与局部扫描**：按路径去重，加静默窗口（Funkwhale 2 秒，Jellyfin 60 秒），再上溯到最近的、仍然存在的目录，只扫那一处。网络盘退回到定时重扫。
7. **跨移动保持身份**：路径哈希做 Id 无法跨移动（Jellyfin）。能保持身份的做法：处理 moved 事件（Funkwhale），或按内容识别（Roon，社区说法）。
