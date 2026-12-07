## 增量扫描现状：遍历、范围、缺失对账与跳过约束（只读调查）

下文路径均相对 `backend`。

### 1. 增量扫描怎样遍历一个根

**整树遍历两次。**
- 计数阶段先遍历一遍：`internal/library/scan_progress.go:272`。
- 正式扫描再遍历一遍：`internal/library/scanner.go:430`。根不带 `directories` 时用 `filepath.WalkDir`（`internal/library/scan_scope.go:66-67`）。
- 每个目录都会读取解析缓存的预取数据：`cache.enterDirectory`，`scanner.go:457-466`。

**只对音频和 `.cue` 取文件状态。**
- 不是这两类扩展名的文件直接返回，不取状态：`scanner.go:474-476`。
- 音频和 `.cue` 会调用 `os.Stat`：`scanner.go:489`。符号链接会先解析：`EvalSymlinks`，`scanner.go:483-487`。

**扫描时读取的文件，以及它们影响什么：**

| 文件 | 读取方式 | 影响 |
|---|---|---|
| 音频 | 解析缓存未命中才解析标签（`scan_pipeline.go:228`）。内嵌封面不进入暂存行：凡有 `ArtworkMIME` 的都标为延迟读取，并清空封面字节（`scan_pipeline.go:50`、`285-288`）。 | 暂存观察 |
| CUE | 每轮都重新解析，没有缓存（`scan_pipeline.go:167`）。它引用的父音频走解析缓存（`scan_pipeline.go:138-153`）。 | 暂存观察（虚拟轨） |
| `.lrc` | 每个音频目录都列一次目录（`sidecar_lyrics.go:32`）。有对应歌词的音频每轮都读歌词内容（`sidecar_lyrics.go:76-91`、`scanner.go:509-511`），读完在缓存之后合入观察（`scan_pipeline.go:281-283`）。 | 暂存观察，进而影响候选元数据签名 |

**保存阶段才读取的文件（只影响候选）：**
- **文件夹封面**：在专辑目录、各曲目目录和封面子目录中列目录。签名只用文件元信息（`candidate_signature.go:69-76`、`scanner.go:1441-1565`），真正保存时才读图片内容（`scanner.go:1301-1310`）。
- **附件**（pdf 和图片）：列专辑目录及封面子目录（`attachments.go:34-63`）。真正写入时才读取图片尺寸（`attachments.go:89-110`）。
- **抓轨日志 `.log`**：签名对来源目录中的 `.log` 只取文件状态（`candidate_signature.go:77-101`）。读取内容判定日志签名发生在跳过判断之后（`scanner.go:999`）。

### 2. 整理范围（organization_scope）与候选键

**整理范围怎样从路径得出**（`internal/catalog/ingest/scope.go:10-21`）：
- 所在目录是碟目录（CD1、Disc 2、bonus 等）：范围是 `disc-parent:<父目录>`。识别规则见 `organizer.go:374-388`。
- 文件在根目录下：有专辑证据时是 `root-album:<专辑哈希>`，否则是 `root-source:<路径>`。
- 其他情况：`directory:<目录>`。

**暂存之后还有三次合并：**
- **碟目录**：父目录自身的 `directory:<父>` 行并入 `disc-parent:<父>`（`staging.go:235-243`）。所以 `Album/` 与 `Album/CD1`、`Album/CD2` 是同一个范围。
- **CUE**：被 sheet 引用的父音频行，被改到 sheet 所在的范围（`staging.go:220-233`）。父音频可以在别的目录。
- **模型归组**：按 `local_model_groupings` 改成 `model:<key>`，可以跨 `directories[]` 里的多个目录（`staging.go:245-266`）。这一步还会读取 `release_merges` 和 `operations`。

**候选键**是 `root:v2:kind:scope:partition`（`organizer.go:1100-1103`）。一个范围在整理后可以产生多个候选（`scanner.go:956`），包括同目录拆分、散曲、版本组等。

**结论：**
- 一个候选可以跨多个目录：多碟、CUE 跨目录、模型归组都会这样。
- 封面目录包括专辑锚点目录和每首曲目所在目录（`persist.go:333-345`），还包括封面子目录。
- 一个目录可以分属多个范围：根目录可按专辑拆成多个 `root-album:`；CUE 父音频会被移出自己目录的范围。
- 模型归组的 `directories[]` 之间能否重叠：未找到约束。

### 3. 缺失判定与移动配对

**缺失对账**：只有整次扫描状态为 `succeeded` 时才执行（`scanner.go:117-119`、`301-312`）。
- 被标记为缺失的条件：`tracks.source_status='present'`，属于本次扫描的根，`observed_at < scan_runs.started_at`，并且按 coverage 过滤目录（`scan_feedback_missing.go:17-19`）。
- 目录取值是 `trackDirectorySQL`。CUE 虚拟轨取 sheet 所在目录（`scope.go:45`）。
- 曲目的 `observed_at` 只有四处会刷新：
  - 写入曲目：`persist_track.go:98`、`persist_track.go:103`
  - 候选未变化时：`TouchTracks`，`candidate_state.go:74-80`
  - 被保住的来源：`TouchHeldSources`，`held_sources.go:36-44`
  - 注意：暂存行写入时的 `observed_at` 是 `scan_observations` 表的列，不是曲目的。
- 走 coverage 过滤的还有：替代来源清理（`replaced_sources.go:89-95`）、整理确认（`confirmation_scan.go:47-50`，以 `observed_at>=started_at` 为依据）。

**移动配对**（`identity_plan.go:142-150`）：
- 只有 `WalkComplete`、且没有指纹失败和范围失败时，才调用 `pairVanishedTracks`；否则调用 `withholdSuspiciousScopes`。
- 「消失曲目」= 本根中仍为 present、带指纹、在 `Directories` 范围内、未被保住、且本轮没有任何暂存行规划到它的曲目（`identity_plan.go:452-462`）。
- 「新来源」= 暂存行中 `planned_track_id IS NULL` 且有指纹的行（`identity_plan.go:463-469`）。
- 按 (指纹, CUE 起点, CUE 终点) 配对，两侧都恰好一条才沿用原曲目（`identity_plan.go:478-492`）。
- 借用指纹 `borrowFingerprints` 也把同样的未使用曲目当作旧文件（`identity_plan.go:246-279`）。

**如果直接跳过目录、不做别的处理，会出现以下错误：**
- **误标缺失**：跳过目录里的曲目不会被写入或刷新，`observed_at` 早于本轮开始，会被标为 missing。除非像 `TouchTracks` 那样批量刷新，或者把这些目录排除出 coverage。
- **误当消失**：跳过目录里的曲目没有暂存行，会进入「消失」集合。别处出现一份内容相同的副本时，会被一对一配对并「抢走」原曲目身份（`identity_plan.go:478-492`）。在遍历不完整的扫描里，含该副本的范围会被暂缓（`identity_plan.go:520-557`）。指纹也会被误借（`identity_plan.go:250-256`）。
- **候选状态被删**：`CleanupCandidateStates` 删除本轮暂存中没有出现的候选键（`candidate_state.go:94-101`），只在整根扫描时调用（`scanner.go:619-623`）。跳过的范围会丢失签名。
- **解析缓存被删**：`cache.cleanup` 删除 `seen_scan_id` 不是本轮的缓存行（`parse_cache.go:213-217`），只在整根扫描时调用（`scanner.go:546-548`）。跳过的目录要么要刷新 seen，要么不能做这次清理。
- **合并步骤缺行**：碟目录、CUE、模型归组三次合并都依赖同一范围的所有行都已暂存。跳过一半会改变整理结果；模型归组会因为找不到 assignment 中的路径而整份失效（`staging.go:249-250`）。

### 4. 现有的按目录扫描（监听器）

**目录集合怎样产生：**
- 监听事件记下目录，以及它的专辑父目录、封面子目录的上级目录（`scan_watch.go:114-122`）。
- 移动事件按 cookie 合并批次，删除事件记 `removedTrees`（`scan_watch.go:123-150`）。
- `startWatchBatches` 生成目标目录集合（`scan_watch.go:261-288`）。溢出时退回整根扫描（`scan_watch.go:279-281`）。
- 注意：定时轮询 `startRootPoll` 走的是整根增量扫描（`scan_watch.go:246-259`）。

**目录集合怎样扩展**（`expandDirectories`，`scan_scope.go:114-189`）：
- 碟目录补上父目录，父目录下所有碟子目录也加进来（`scan_scope.go:146-169`）。
- 加入 CUE 的 sheet 目录与父音频目录（双向），按 `tracks` 中已有引用查（`scan_scope.go:170-172`）。
- 加入同一模型归组的其他目录（`scan_scope.go:172`）。
- `removedTrees` 用 `curation_scan_files` 找回原有目录（`scan_scope.go:121-133`）。

**被限制到子集的部分：**
- **遍历**：只列每个目录的直属文件，不递归；另加上传的散文件（`scan_scope.go:65-111`）。
- **身份规划**：借用指纹和消失集合只取 `Directories` 内的曲目（`identity_plan.go:253`、`457`）。由于暂存行只有子集，`withholdSuspiciousScopes` 实际上也只在子集里起作用。
- **缺失、替代清理、整理确认**：用 coverage JSON 限定（`scan_progress.go:74-83`、`scanner.go:308`、`curation_observations.go:117-138`）。
- **只在整根扫描时执行的步骤**：空根保护（`scanner.go:537`）、解析缓存清理（`scanner.go:546`）、候选状态清理（`scanner.go:619`）、记入 `completedWholeRoots` 和刷新 `watch_baseline_at`（`scanner.go:186-187`、`319-327`）。

**仍然作用于整个根的部分：**
- 按来源身份匹配：对全部 `tracks`（`identity_plan.go:118-123`）。
- 三次合并 SQL 都按整根暂存表执行（`staging.go:220-266`）。
- `allocateReleases` 关联全部 `tracks`（`identity_plan.go:559-588`）。
- `TouchHeldSources`（`held_sources.go:36-44`）。
- `HoldIncompleteDirectories` 会再次调用 `expandDirectories`（`scanner.go:573-577`）。
- 计数遍历同样只走子集，因为它也用 `root.walk`。

### 5. 现有「未变化」快速路径依赖的输入

**解析缓存**（`parse_cache.go:121-144`）：
- 键是 `(root_id, relative_path)`。
- 命中条件：大小一致；修改时间截断到微秒后一致；`parser_version` 等于 `CacheVersion(格式, fileIDKeys)`。
- `CacheVersion` 由 `CommonVersion` 11、各格式版本和 fileIDKeys 的 sha 组成（`parser/version.go:11-42`）。
- 未知格式有单独的版本标记（`parse_cache.go:21`）。
- 全量扫描完全不用缓存（`parse_cache.go:68`、`122`）。

**候选签名**（`candidate_signature.go:24-104`），包含：
- 整理规则版本 `GroupingVersion` 13（`ingest/version.go:5`）和候选键。
- 候选元数据签名：整个候选的 JSON，去掉封面字节、延迟标记和 JoinGroupID（`candidate_state.go:13-34`）。歌词、模型归组字段、CUE 信息都包含在里面。
- 附件：路径、大小、修改时间。
- 成员：路径、大小、修改时间、parser_version。
- CUE sheet 的文件状态。
- 文件夹封面候选的文件状态。
- 来源目录中 `.log` 的文件状态。

**判定可跳过的数据库条件**（`candidate_state.go:38-52`）：
- 签名相同。
- 每个已规划、未暂缓的成员都满足：`planned=matched`，内容未变，发行未变，曲目仍为 present，媒体发行与记录一致，大小和修改时间已存，需要指纹时指纹已存。

**版本变化**：`scan_schedule` 记录的 parser/grouping 版本与代码不一致时，会登记一次全库增量补扫（`scans.go:738-752`）。整次成功的全库扫描会回写这两个版本（`scanner.go:335`）。

**按范围（scope）的「未变化」签名要与现在等价，至少要包含：**
1. 版本：`CommonVersion`、各格式版本、`GroupingVersion`、fileIDKeys 快照。
2. 该范围涉及的所有目录的目录项集合：音频、`.cue`、`.lrc`、图片和 pdf、`.log`，以及封面子目录的名字和元信息。还要包括碟子目录增删，以及以 `.` 开头的忽略规则、内置忽略目录、根的排除列表（`scan_filter.go:18-39`）。
3. 每个音频和 CUE 的大小与修改时间。跨目录引用的 CUE 父音频也要算进去。
4. 有对应 `.lrc` 的音频，歌词文件的大小与修改时间。现在的签名不直接记 `.lrc` 文件状态，而是靠每轮重读后进入元数据签名。
5. 数据库输入：`local_model_groupings` 以及相关的 `release_merges` / `operations`（会影响范围合并），还有第 5 节里 `CandidateUnchanged` 的成员与发行条件。
6. 写入静默期：文件过新会被推迟处理（`scan_pipeline.go:82-95`）。这个判断与时间有关。

### 6. 增量扫描中一个未变化文件的代价

**遍历阶段：**
- 文件系统：计数遍历 1 次，正式遍历 1 次，取文件状态 1 次；有对应歌词时读 `.lrc` 内容 1 次。
- 解析缓存：每个目录 1 次预取 SELECT（`parse_cache.go:73-74`）。超过 2000 项后改为逐文件 SELECT（`parse_cache.go:107-115`）。seen 按目录或每 2000 条批量 UPDATE（`parse_cache.go:202-210`）。
- 带内嵌封面的文件：每个文件 1 次 `EXISTS` 查询（`staging.go:42-47`）。所有带内嵌封面的文件都标为延迟读取（`scan_pipeline.go:285`），所以缓存命中也会查。
- 暂存：每个文件 1 次 `INSERT … ON CONFLICT`（`staging.go:72-84`）。CUE 是每条虚拟轨 1 次。

**规划阶段：**
- 每个范围 1 次 SELECT，每个候选 1 次 UPDATE `candidate_key`（`identity_plan.go:214-243`）。
- 之后约 10 条集合式 UPDATE 加 3 次 `ANALYZE`（`identity_plan.go:111-180`），开销与行数成正比。
- 未变化文件的指纹直接复用，不读文件（`identity_plan.go:286-292`）。

**保存阶段：**
- 每个范围读 1 次暂存行（含 JSON）并重新整理。
- 每个成员 1 次 `Lstat`（`curation_observations.go:32-50`）。
- 附件列目录。签名需要读多个目录，并对 sheet、封面、日志逐个 `Lstat`。
- 每个候选 1 次 `CandidateUnchanged` 查询，加 1 次 `TouchTracks` UPDATE（`scanner.go:984-997`）。有版本组时每组还有 1 次 `PlannedVersionGroup`。

### 7. 现有按目录存储的状态

- `library_parse_cache.directory` 及索引 `(root_id, directory)`（`migrations/0041_incremental_scan.sql:4`、`:13`）。这是按文件的行，没有目录级的汇总行。
- `scan_candidate_states(root_id, candidate_key)` 存着每个候选的签名（`0041_incremental_scan.sql:14-21`）。键里包含范围，但它是候选级的。
- `local_model_groupings.directories text[]`（`0104_curation_local_assist.sql:12-15`）。
- `releases.relative_directory`（`0003_catalog_observations.sql:22`）。唯一索引在 0010 和 0011 里已经删除。
- `curation_scan_files` 是视图（`0090_curation_observations.sql:7-14`），不能存数据。
- 专门按目录或范围存签名的表：未找到。
