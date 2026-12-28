# 增量扫描（④）

从[目录与扫描流程合同](./library-scan-contracts.md)拆出：§3 的增量扫描（存储与观察、缓存与延迟封面、版本号与升版本规则、借用指纹与完整重扫、候选签名与跳过）；章节编号沿用原合同。

### 增量扫描（④）

解析缓存省去未变文件的解析；候选签名与状态判定省去未变候选的写入、封面读取和抓轨日志内容读取。两者分别判断，不依赖彼此命中；完整重扫绕过两种跳过但仍更新缓存与候选状态。不增加开关。

#### 存储与观察

[写入文件标签](./tag-writeback-contracts.md)后，扫描必须按目录加载基线。物理快照匹配时，清单与候选签名沿用原大小和时间。重新解析时须先核对登记，匹配才将受影响的字段换回原观察，不符则标记 `superseded` 并移除基线。仅批量调整物理快照时可在事务内开启 `roomusic.tag_writeback_rebase`，改基后必须关闭，普通扫描不得跳过刷新触发器。

- `0041_incremental_scan.sql`（合入编号，接 main 的 0040）增加 `library_parse_cache`、`scan_candidate_states` 和 `scan_runs.scan_mode`；下行删除两表与列。均不回填缓存，不迁移曲目或 Release 身份，不增加环境变量。
- `library` 拥有 `library_parse_cache`：主键 `(root_id, relative_path)`，路径使用 `ingest.NormalizedPath`；列为 `directory/source_size/source_modified_at/parser_version/observation/seen_scan_id/updated_at`，目录索引 `(root_id,directory)`；根外键级联删除。
- `catalog/ingest` 拥有 `scan_candidate_states`：主键 `(root_id,candidate_key)`，列 `release_id/signature/updated_at`，签名约束为 64 位小写十六进制。`release_id` **不加外键**，避免 KEY SHARE 与发行/组锁顺序交叉。
- `SourceObservation.ArtworkRelativePath string`（`artwork_relative_path,omitempty`）记录根内真实封面来源文件：物理/CUE 观察构建时填写，organizer 向 survivor 迁移内嵌封面时与 `ArtworkDeferred` 一起复制，延迟读取使用该路径而非 survivor 自身路径；仅属内部观察合同、不进入 REST，字段按字母序排列（2026-11-08 用户批准补充）。
- `SourceObservation.ArtworkScope string`（`artwork_scope,omitempty`）是内嵌封面暂存去重键，由 `EncodeObservation` 写入：注册根内无专辑的散曲为 `path:<规范化相对路径>`，其余为 `dir:<观察目录>\x00<专辑证据>\x00<格式键>`（碟目录取碟目录本身；格式键与 `splitContinuousFormats` 共用 `observationFormat`，取小写 `Codec`，空则取相对路径扩展名小写去点），整体以 JSON 字符串编码存放，避免 NUL 进入 jsonb；organizer 向 survivor 迁移封面时同时复制。仅属内部观察合同，不进 REST（2026-11-15）。
- `SourceObservation` 增加 `ArtworkDeferred bool`（`artwork_deferred,omitempty`）和 `ParserVersion string`（`parser_version,omitempty`），与现有字段按字母序排列。物理轨记录本文件解析器版本，CUE 虚拟轨记录父音频版本；CUE 虚拟轨本身不进入解析缓存。

#### 缓存与延迟封面

- 缓存值为 `parser.AudioObservation` 去掉 `Artwork` 字节后的 JSON，保留 `ArtworkMIME`；超过 1 MiB 不缓存。缓存只保存解析器原始输出，不能把 organizer 或 CUE 覆盖后的观察写回缓存。
- 增量命中必须同时满足 root/规范相对路径、文件大小、mtime 截到微秒和缓存版本一致，且观察里的曲号、碟号、总数都在 32 位整数内（`AudioObservation.NumbersOutOfRange`）；旧解析器存下的超范围值只让这个文件重新解析，不升 `CommonVersion`。成功解析使用真实格式的 `parser.CacheVersion`；稳定读取后的未知格式存 `c<CommonVersion>.unknown3` 及空 JSON 对象。判型规则放宽时只升这个后缀，旧的未知格式项在下次扫描时重新判型，成功解析的缓存照常命中（`.unknown3` 起于 2026-12-07 的 MP3 首帧搜索）。全零文件头导致的 `incomplete_file` 撤回旧缓存，下轮即使大小、mtime 都相同也重新解析。未知格式命中直接报告 unsupported_format 并保住旧来源。不做整秒降精度、Unicode 身份合并或内存目录树缓存。
- `ParseCueDocument(path, duration CueDurationReader, containmentRoot ...string)` 的父音频时长由调用方注入（`CueDurationReader func(string) (float64,error)`，直接解析实现为 `parser.AudioDuration`）：scanner 使用同一解析缓存，未命中才解析、计入 `files_parsed` 并写缓存；parser 其他调用方显式传入直接解析的默认实现，不保留旧签名包装，CUE sheet 每轮解析和末轨区间语义不变（2026-11-08 用户批准补充）。
- 物理文件通过过滤、安全校验和 Stat 后才查缓存；CUE sheet 每次重新解析以保留诊断，父音频复用同一缓存。进入目录查询 `LIMIT 2001`，内存至多保留 2000 条；溢出部分及跨目录 CUE 父文件逐条查询。
- 缓存只保存 parser 原始观察，不保存 organizer 推断结果；命中后仍经槽位按序构造并暂存观察，排空后执行 CUE 对齐、碟父目录范围对齐和 organizer。文件名的轨号、碟号与标题清理每轮重新判定，不因解析缓存冻结；附属目录封面候选在保存阶段按当前过滤规则列举，只有候选需要重写时才读取封面。
- 解析成功或得到稳定的未知格式结果时，在槽位按序应用时攒批，于扫描 holder 上 upsert，写 `seen_scan_id=本次`；尚未写入的条目 `lookup` 也能命中，提交成功才计数。不等待候选提交，因为缓存只取决于源文件与解析器版本。I/O、文件不完整、已识别格式的解析失败、读取中变化均不缓存；两类命中项应用时登记 seen（整树遍历时，签名命中的目录除外），按有界批次更新，目录切换及根排空后刷新。
- 遍历结束、未取消且无 `walk_error` 时清理本根 `seen_scan_id IS DISTINCT FROM 本次` 的缓存项，涵盖过滤、排除、删除和读失败来源；整树增量（回退整根）放过签名命中、且正式遍历时文件摘要仍相同的目录：上次发布签名时已清掉其中不存在的文件。遍历途中变化的目录不放过，未标记的缓存删掉后下轮重新解析。局部清理按 `(root_id,directory)` 索引取行；取消或目录读失败不清理。缓存读写/清理失败只记 WARN `library.scan.parse_cache_failed`，按未命中处理，不改变扫描完整性，不额外重试或引入替代存储。
- 解析出封面 MIME 时（全量与增量、缓存命中与否相同，2026-12-07 起），物理轨与 CUE 虚拟轨观察置 `ArtworkDeferred=true` 并清空 `Artwork` 字节，暂存 JSON 不带封面；10 万首全量扫描时带封面的暂存行曾平均 60 KB、暂存表 6.4 GB。`ObservationStager` 在同一 `organization_scope` 且同一 `artwork_scope` 内去重，把 `artwork` 或 `artwork_deferred` 都算封面，后来者同时清除字节、MIME 与 deferred；因此同目录不同专辑、同一多碟专辑的各物理碟目录各按格式保留一份，同目录同专辑的不同格式版本各保留一份，无专辑证据的根目录文件，以及无专辑证据且标题与曲目艺人均来自标签的子目录物理文件，各按路径保留内嵌封面。`EmbeddedArtworks()` 按碟序/曲序列出全部有字节或 deferred 的观察，`EmbeddedArtwork()` 返回其首个。
- 保存候选封面时，deferred 观察经路径安全校验后现读音频取封面；读取失败记 `artwork_unreadable` 后继续下一首内嵌、再下一档文件夹封面；第 1 档精确名命中时不读 deferred（`artwork_deferred_loads` 只统计实际现读次数）。受管封面存储/绑定/清理失败仍阻断完整成功。候选被跳过时不触发 deferred 读取。

#### 版本号与升版本规则

- 读取带 ID3v2 的 FLAC 时，`parser.CommonVersion` 从 7 升到 8。旧的未知格式键 `c7.unknown` 也会失效，使带 ID3v2 的 FLAC 在下次扫描重新判型。缓存以路径、大小、微秒 mtime 定位，按观察内真实格式核对解析版本。旧观察缺少格式或版本不匹配时重新读取。命中时无需打开文件头。升级后的第一次扫描重读一次，实际读取量随格式和缓存而异。
- 跨格式键表和发行扫描字段使 `parser.CommonVersion` 从 9 升为 10。下一次规则升级扫描重新解析全部格式的标签并重写候选；已有曲目的音频分析与声纹继续按音频来源判断有效性。
- M4A 的独立版本为 3（当前 `c10.f3`），其余格式为 1（`c10.f1`）。新增厂牌标签映射后，下次扫描重新读取 M4A 标签。只有 `alac` 读取 sample entry 的 `samplesize`，有效 ALAC cookie 的位深优先。AAC 的 `mp4a` 和 `enca` 位深为 0，写入数据库为 NULL。
- `AudioObservation` 字段、类型、含义或共用解析规则（兜底、分隔、多值、歌词、日期以及 parser 内编号推断）改变，升 `CommonVersion`，使所有格式重新解析；只改某格式读取，升该格式版本；新增格式只加版本 1，不使其他格式失效。
- `ingest.GroupingVersion=14`。版本 14 为补齐曲目的文件建立时间（`tracks.source_created_at`）令全部候选重写，解析缓存照常命中；版本 13 重新计算严格多碟的逐碟 MCN 决定。覆盖同样观察所产生的 Release 图，包括 organizer、folder_metadata、抓轨证据、字段决定、归组证据、署名/艺人、流派、作品、搜索投影字段与封面选择。只改这些规则时仅升归组版本，使所有候选重写并继续使用有效的解析缓存。
  - 2026-11-29 的封面、艺人、目录介质与逐碟字段规则从 11 升到 12。升级触发全库增量扫描，重新解析 CUE，音频继续命中解析缓存。
  - 2026-11-25 清空 `same_dir_split` 无专辑标签候选的推断专辑名，与 AAC 位深改动同批，从 4 升到 5。
  - 2026-11-24 子目录零散单曲按路径归组并保留各自的内嵌封面，从 3 升到 4。
  - 2026-11-26 混放归组、真实曲号与附属文件从 7 升到 8。仅升级这批规则时解析缓存仍可命中，候选重写一次。
  - 2026-11-15 第 4 档收窄为纯 Box，从 2 升到 3。此前文件夹优先分档与内嵌去重键变化从 1 升到 2。
- ④ 合入之后的合入核对：O ②/③ 升 `GroupingVersion`（同批合入合计加一）；T ⑥ 升 `CommonVersion` 与 `GroupingVersion`；T ⑦/⑧ 按格式或共用解析改动升解析器版本，并升归组版本；T ⑬ 搜索独立回填不升；M ⑩ 新格式加 1，共用解析变化另升 `CommonVersion`，CUE 回退扩展名表无须另升；M ⑨ MP3 时长规则升 `.mp3` 版本，分析器自有版本另行维护。④ 之前已合入的规则不追补版本。本次⑦仅补 parser 入口与人员表文本形态，未改同样观察的写入规则，`GroupingVersion` 保持 1；候选元数据摘要已包含 Credits（含 detail/source）、艺人证据，成员签名也包含 `ParserVersion`，无需再升候选签名或分组版本。

#### 借用指纹与完整重扫

- `PlanOptions.Mode` 传入模式；仅 `WalkComplete` 且增量模式，才在 `resolveFingerprints` 计算前借用指纹。旧侧为本根 present、已知指纹/大小/mtime、未被任何本轮暂存 `matched_track_id` 引用且未被保住的文件；CUE 取 `COALESCE(cue_parent_relative_path,relative_path)`。
- 新侧为保留、未暂缓、未匹配且无指纹、`fingerprint_path` 非空的暂存观察；按文件名、大小、mtime 配对，两侧各恰好一个不同文件路径才借用。CUE 多轨按父文件去重计数，并将借得指纹用于该父文件的暂存行。文件名改变或任一侧有多个路径，照常计算；不使用目录名或标签推测身份。
- 借用不代替曲目配对：后续仍要求指纹与 CUE 区间两侧唯一，沿用原 UUID 与 Release 严格过半规则。`RootPlan.FingerprintsBorrowed` 汇入 `library.scan.identity_resolved` 的计数，不记录路径。
- `full` 绕过解析缓存读取、候选跳过和指纹借用，仍将成功解析和稳定的未知格式结果写缓存；保留既有的“同来源身份且 size/mtime 未变则复用已存指纹”。扫描仍走同一协调锁、身份规划、反馈与 missing 流程。HTTP 空请求体或空对象 `{}` 默认增量；可选请求体的严格校验与所有角色 `ScanDTO.mode` 见[扫描协调合同](./scan-coordination-contracts.md)。
- 每根结束 INFO `library.scan.incremental_summary`：`scan_run_id/library_root_id/mode/files_parsed/parse_cache_hits/parse_cache_writes/candidates_written/candidates_skipped/artwork_deferred_loads`。只记标识、模式与计数；`candidates_skipped` 只在未变判定命中且 touch 成功后加一，解析缓存命中本身不算候选跳过。

#### 候选签名与跳过

- `library.candidateSignature(root, candidate) (string,error)` 计算 SHA-256 小写十六进制。行类型为 `g/k/d/f/m/s/a/l`，同一行字段以 NUL 分隔；输入固定为：
  1. `ingest.GroupingVersion` 与 `CandidateIdentity(root.ID,candidate.Anchor)`；
  - `f` 行在成员之前，记录本逻辑专辑目录全部附属图片和 PDF 的相对路径、大小及微秒 UTC mtime。未命中时才读图头，在发行写入事务中整集替换。成功列举为空则清除旧集；列举或读取失败记 `attachment_unreadable`、保留旧集，本次不记成功签名。
  2. 按相对路径字节序排列的成员：路径、大小、微秒 UTC mtime、`ParserVersion`；`LoadStagedScope` 从暂存专用列还原大小与时间，不能从不含这两项的 JSON 得到零值；
  3. 成员引用的 CUE sheet 去重排序后的相对路径、Lstat 大小与微秒 UTC mtime；
  4. 共用 `listFolderArtworkCandidates` 分档列出的全部封面候选（歧义候选为空）相对路径、Lstat 大小与微秒 UTC mtime；
  5. `candidateSourceDirectories()` 各目录内按名字字节序排列的普通 `.log`：目录、名字、Lstat 大小与微秒 UTC mtime；扩展名不区分大小写，不读日志内容，不含符号链接或其它非普通文件。
- `d` 行为 `ingest.CandidateMetadataSignature(candidate) (string,error)`：对候选及其全部成员观察 JSON 作 SHA-256，map 键固定排序、切片保留次序。覆盖 `Artist/AlbumArtist/ArtistTagEvidence`、`Compilation`、`Credits{Role,Name,Detail,Source}`、`Work/MovementName/MovementNumber`、`Year/Lyrics/LyricsSource` 以及全部其他公开观察、字段决定、流派与碟轨位置、内部次序及扫描版本词。仅移除封面字节、`ArtworkDeferred` 和只用于新发行的 `JoinGroupID`；封面来源大小/mtime 仍由文件系统签名覆盖，内容指纹与身份由规划及 `CandidateUnchanged` 校验。摘要失败不跳过；复制成员后归一，不修改原候选。
- 外置 `.lrc` 歌词不进解析缓存、不进文件系统签名：每轮扫描都读取并在暂存观察副本上覆盖（[歌词合同](./lyrics-contracts.md) §3a），观察里的 `Lyrics/LyricsSource/Credits` 进入 `d` 行，所以只增删改 `.lrc` 时候选被重写、音频不重新解析（`FilesParsed == 0`），曲目 ID 不变。
- `AssignWorks` 仅在候选写入时运行；签名覆盖其作品标签、标题、流派、碟轨顺序输入。未变跳过只 touch，保留已存作品列；任一输入变化就重写作品列，不额外在跳过路径调用作品写入。
- `listFolderArtworkCandidates(root,candidate) iter.Seq2[folderArtworkCandidate,error]` 是封面名字与档位规则的唯一入口（底层 `listDirectoryArtworkCandidates`）；不做文件安全检查或内容读取。依次列第 1 档原目录精确名 → 第 3 档原目录 front、附属子目录精确名、附属子目录 front、专辑名匹配、发行目录唯一图片 → 第 4 档附属子目录最小编号图片，保留原目录次序、精确名单次序、大小写优先级与 `scanFilter`；歧义候选不产出。签名消费全部条目，包括 `Scans/box - front.png`；`selectArtwork` 惰性消费到首张可用图片即停（第 1 档之后、第 3 档之前插入内嵌封面），仍逐项安全检查/读取/识别，全部失败才返回首错，后续有效图可消解前错。不能复制另一套名单或提前合并错误而改变首错顺序。
- 列举目录失败（不存在除外）、sheet/封面/日志 Lstat 失败时不跳过，也不记录不完整签名；照常走候选写入与原诊断流程。
- `ingest.CandidateUnchanged(ctx,db,scanID,rootID,candidateKey,signature) (trackIDs []string,ok bool,err error)` 只在以下全部成立时命中：状态签名相同；候选非空且全部已规划、未暂缓的暂存行 `planned_track_id=matched_track_id`、两者非空、`NOT content_changed`、`planned_release_id=state.release_id`；所有曲目当前都是 present 且其 Medium 的扫描归属 `COALESCE(m.origin_release_id,m.release_id)` 等于状态 Release；曲目已存 `source_size/source_modified_at/source_created_at` 均非 NULL，且本轮已规划观察的 `content_fingerprint` 非 NULL 时，曲目已存指纹也必须非 NULL（`o.content_fingerprint IS NULL OR t.content_fingerprint IS NOT NULL`）。物理轨和 `cue_virtual` 均适用，后者使用父文件事实；无音频负载的退化文件允许指纹为 NULL，不能按 `source_kind` 整类豁免。任何一项不符都重写，不把部分成员当作整个候选命中；整张并入仅改变显示归属，目标与来源的未变候选均可命中。扫描归属改变后必须重写。缺失事实走正常写入回填，不要求标签重新解析：解析缓存只比对自身保存的文件状态与版本，不依赖 `tracks` 的上述字段。
- 保存入口先做版本组规划，再在增量模式下判断跳过。跳过仅 `TouchTracks(ctx,db,trackIDs)` 在独立短事务里更新 present 曲目的 `observed_at`（不推进读取修订号，见[目录签名跳过](#目录签名跳过2026-12-07)），不改 `source_size/source_modified_at/source_created_at`、决定、证据、署名、搜索投影或封面，不读抓轨日志内容；反馈零变化、保存阶段进度照常推进，不触发音频分析失效。未变候选攒够 2000 首或 256 个候选写一次 touch，保存结束和取消时写出剩余部分；整批失败时逐个候选重写，仍失败的按候选写入失败处理，禁止完整成功与 missing。
- 文件建立时间 `source_created_at`（迁移 0189）：扫描用 `statx` 读 btime，文件系统不提供或读取失败时用修改时间，UTC 截到微秒；CUE 分轨取父音频文件。观察经 `scan_observations.source_created_at` 暂存。新曲目 INSERT 写入，沿用曲目 UPDATE 用 `COALESCE(t.source_created_at,n.source_created_at)`，只补空值不覆盖，不在 `trackScanColumns` 里；标签回写的 rebase 也不改它。原因：外部改标签和 ROOMusic 回写都会换 inode，之后读到的 btime 是改写时间。
- O 线配合：`plannedVersionGroup` 从整批暂存规划（包含被跳过候选）读取已有组 ID，供其它新版本加入；`releaseGroupOf` 仍在新发行写入后为后续版本补组 ID，不搬动已有发行。跳过不进入候选写入与反馈记账，不改曲目归属；根结束沿用 `EmptiedGroupMoves` 的真实归属差异与旧组腾空判据，不因跳过触发收藏转移。
- `RecordCandidateState(ctx,db,rootID,candidateKey,releaseID,signature)` 只在候选及封面成功后 upsert（`artwork_unreadable` 不视为失败）；完整重扫也记录但不判断跳过。状态读取失败只 WARN 后正常写入，记录失败只 WARN、留待下轮；均不重试。安全事件 `library.scan.candidate_state_failed` 只含扫描/root ID 与 `operation=read/record/cleanup`，不输出来源路径或 SQL。
- `CleanupCandidateStates(ctx,db,scanID,rootID)` 用 `NOT EXISTS scan_observations` 删除本次暂存中未见的候选键；调用方在规划完成、根遍历完整且未取消时执行，再清暂存。取消、`walk_error`、空根保护或规划失败不清；清理失败只 WARN，不改变曲目对账。清理不要求本次所有候选写入成功，仍见到的失败候选保留旧状态。

#### 按目录的增量范围

局部增量保留原登记根与相对路径。普通目录扫直属文件，多碟扩至父目录及同级碟，跨目录 CUE 带上已知引用；同根相关目录一起暂存和配对。指纹借用与消失曲目判定只使用本轮实际覆盖的来源，目录条件写成 `scan_same_directory` 半连接以走 `tracks_scan_directory_idx`，不写 `=ANY($n)`。根不可用继续抑制 missing，可访问的根内已删除的子目录可作局部空目录对账。局部扫描保留整根解析缓存及候选状态的清理给后续整根扫描。本次调度改动没有扫描或整理规则版本增量。范围内的子目录读不了时与整根遍历一样，记 `walk_error` 并只保住该目录，其余目录照常处理；登记根本身读不了才失败。

## 正在写入的来源

音频与 CUE 进入解析或缓存匹配前按 mtime 等待 2 分钟。扫描用保住来源的路径跳过负向对账，报告按每根的物理路径去重记录 `files.waiting_for_write`。每根把涉及目录放入一个监听批次，截止时间取最年轻文件的 mtime 加 2 分钟，网络根和等待首次监听基线的根也能补扫。补扫再发现写入时按新的 mtime 续期。静止窗口过后仍无法判型且文件头全为零时，该物理路径也计入等待。身份规划前按目录补扫范围暂缓相关归组，保留旧曲目，后续扫描重新探测。应用集成夹具默认用写入静止时长 0 立即扫描；验证静止窗口的用例使用 2 分钟。

## 目录签名跳过（2026-12-07）

整根增量在解析缓存与候选签名之前再加一层：预遍历算出每个目录的签名，未变目录整棵不读、不暂存、不规划、不保存。实现集中在 `library/scan_dir_states.go`，签名失效集中在 `catalog/ingest/directory_states.go`。

### 1. 范围与触发

- 只用于整根增量（手动增量、定时、版本补扫）。全量扫描不跳过，但结尾记录全部目录签名；监听器按目录扫描走原路径。
- 预遍历取代原计数遍历，同时给出进度分母与空根保护用的音频数。

### 2. 签名与存储

- 迁移 `0166_library_directory_states`：`library_directory_states(root_id uuid FK 级联, directory text, signature text NULL CHECK '^[0-9a-f]{64}:[0-9a-f]{64}$', versions_digest text, scan_run_id uuid, PRIMARY KEY(root_id,directory))`；根目录记为空串。`signature=NULL` 是“本轮正在处理”的占位，或签名已被撤下（此时 `scan_run_id` 为全零 UUID）。
- 迁移 `0197_directory_observed_at` 加可空列 `observed_at timestamptz`：目录最后一次按签名跳过时的观察时间，不回填。同一迁移让 `tracks` 的 `catalog_read_update`、`local_scope_tracks_update` 触发器在事务内 `roomusic.track_observed_only='on'` 时跳过；只有 `ingest.touchObservedAt`（`TouchTracks`、`TouchHeldSources` 共用）打开它，事务里只能有改 `observed_at` 的语句。
- 签名 = 子目录名哈希 `:` 文件哈希；文件哈希覆盖目录内全部未被忽略的普通文件（所有扩展名）的名称、大小、纳秒修改时间，按名称排序。遍历离开目录时算出两段摘要并释放哈希状态，目录清单只留定长摘要。
- `versions_digest`（`directoryVersions`）= `parser.CacheVersions(fileIDKeys)`、fileIDKeys、未知格式缓存版本、`ingest.GroupingVersion`、内置忽略目录、根的忽略项。不一致即整根视为已变。
- 范围用显式枚举 `rootScanScope`：`scanWholeTree`、`scanChangedDirectories`、`scanUnchangedRoot`、`scanSpecifiedDirectories`（监听器），各处按枚举判断，不再从 `directories` 是否为 nil 推导。

### 3. 合同

- 比对：签名不同或新目录 → 已变；表中有、磁盘上没有 → `removedTrees`；已变集合交给 `expandDirectories`（碟父子、CUE 双向、模型归组目录）后按目录扫描。
- 回退整根：显式全量、无有效基线、版本摘要不符、子目录预遍历出错、已变目录占比严格超过 `changedDirectoryPercent`（50%）。
- 记录：根扫描成功的终态事务里发布本轮处理目录的签名；有文件被写入静默期推迟、读不了、移动中、候选清空签名（见[保存批事务](./library-scan-pipeline.md#保存批事务)）的目录不记录，下次仍视为已变。
- 有文件诊断的目录不留签名：`scanPipeline.diagnose` 记下诊断所在目录，`excludeUnstableDirectories` 把它们和等待静默期的目录一样排除。下一轮增量仍进入这些目录（解析缓存命中，不重新打开文件），扫描报告照常列出不支持或解析失败的文件。
- 测试：直接改库模拟升版、或专门断言缓存命中与候选跳过的用例，在重扫前调用 `forgetDirectoryStates` 清掉该根签名；真实升版会改变版本摘要，效果相同。
- 观察：只有整次扫描成功时，跳过的目录才在收尾事务里、缺失对账之后，用每根一条集合 `UPDATE library_directory_states SET observed_at=now()` 记为本轮观察，不改写曲目，并把该根的整理稳定确认范围设为整根（覆盖 JSON 中该根为 `null`，与完整扫描相同；`observeSkippedDirectories`）。不能省：`FinishScanConfirmation` 与“最后一次看到”都依赖它。不能逐目录列出：确认语句对每个成员用 `?` 在该根数组里线性查找，10 万首、约 8000 个跳过目录时收尾确认从 1 秒变成 29 秒。缺失对账的范围不变，仍只含已变目录。局部失败时不调用 `observeSkippedDirectories`，只用 `feedback.coverage` 核对实际覆盖范围，跳过目录不补观察时间。
- 有效观察时间只由 `ingest.TrackObservedAtSQL`（tracks 别名 `t`）定义：present 曲目取自身 `observed_at` 与所在目录状态 `observed_at` 中较晚的，missing 曲目只取自身。转为 missing 的两处（`MarkMissingInDirectories`、`persist_track.go` 来源身份腾位）同时把当时的有效时间写回自身，之后目录再被跳过，缺失曲目不会显得刚看到过。缺失对账、稳定确认、认领列表的 `last_seen_at`、问题核对的曲目时间都读它；新增读者不得直接读 `tracks.observed_at`。读过的目录仍逐首写曲目自身的时间。
- 失效入口 `ingest.InvalidateDirectoryStates(ctx, db, DirectoryStateScope)`，与原写入同一事务，清空签名并让出占位，不删行，目录的观察时间因此保留；正在进行的扫描按自己的编号发布，匹配不到让出的行：按发行 ID（受影响发行曲目所在目录、CUE 父目录、引用这些曲目的 `local_model_groupings` 目录）、按人工改组操作、按整根、或按根内目录。调用方：模型归组写入/撤销、发行合并/撤销、人工改组/撤销、全库重做。忽略设置变化靠版本摘要，不再单独删行。

### 4. 校验与错误

| 情况 | 结果 |
|---|---|
| 无变化 | 不暂存、不规划、不保存；曲目不标缺失；`files.processed=0`，`files.counted` 为预遍历数 |
| 子目录读失败 | 该根回退整根路径 |
| 静默期内的文件 | 所在目录不记签名，下轮重新处理 |
| 合并/改组 | 只撤下受影响目录的签名，其余目录继续跳过 |

### 5. 用例

- Good：10 万首无变化增量只做预遍历、每根一条目录观察时间更新和未定发行的确认。
- Base：改 1% 曲目标签，只处理这些目录及其展开范围。
- Bad：合并后撤下整根签名——下一次增量退回整根，跳过失效。

### 6. 必需测试

`library/scan_directory_states_integration_test.go`（范围、阈值、版本摘要、静默期、失效、改组/撤销精确失效）、`library/scan_incremental_integration_test.go`、`curation/redo_directory_states_integration_test.go`、`platform/postgres/directory_states_migration_integration_test.go`（迁移往返）。

### 7. 错误与正确

错误：跳过未变目录后不记观察——新整理的专辑永远等不到稳定确认；或逐首改写曲目——无变化的增量也要改写整根。正确：收尾事务里按跳过目录集合更新一次目录状态，集合与签名比对同源。

