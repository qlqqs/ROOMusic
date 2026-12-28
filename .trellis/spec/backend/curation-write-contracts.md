# 自动整理合同：写入与自动层

> 从[自动整理合同](./curation-contracts.md)拆出，章节编号不变。

## 3. 写入、自动层和外部内容

### 3.1 自动字段层

`release_external_values` 按 `(release_id,field,source)` 保存外部值。字段名使用统一名，专辑类型为 `album_types`。模式、JSON 值、操作、写入级别、扫描依据和快照编号分别存入 `mode/value/operation_id/writer_level/scan_basis/snapshot_id`。文本、年份和列表对应 JSON 字符串、数字和数组。范围修正存入 `curation_correction_values`，缺少目录出处的本地整理及参考值存入 `release_unscoped_model_values`。自动写入与撤销使用发行的 `auto_revision`，人工修正使用 `edit_revision`。

发行和发行组匹配都可写入 MusicBrainz 的主类型和副类型。程序部分覆盖（`partial_subset`、`partial_superset`）可补组类型和首发年份。点名版本时，部分曲表的写入范围见[第 2.6 节](./curation-match-results-contracts.md#26-识别接口与结论读取)。组级候选缺日期或类型时，程序共用一次发行组查询。类型经 `catalog.NormalizeAlbumTypes` 规范化，空列表跳过。外部写入检查同值抑制。显示时，本地类型标签优先于完整的外部类型列表。具体发行的类型与其他发行字段共用快照和扫描依据。只认到组时沿用组类型操作，依据为“MusicBrainz 发行组类型”。

具体发行匹配、人工选版和艺人认定附带的发行对应在有原文时使用 `ReleaseFieldValues` 解析全部字段。只有已解析实体时，按旧规则分步写基本字段、版本字段、类型以及可核对的曲名和艺人，外部值行的 `snapshot_id` 为 SQL NULL。按 MusicBrainz 发行编号选取 `external_snapshots` 中 `fetched_at` 最新、同一时刻 `request` 字典序最小的发行详情。发行行和以发行曲目 MBID 对位的曲目行都记录这一快照编号、各自的字段操作编号和当时的扫描依据。文件摘要、发行对应、录音对应和快照取回时间在写锁内复核。关联操作写入 `operations_match_writes`，对应失效时按持有操作撤下该来源的快照字段。在事务内先重算发行及所属曲目的取值，再刷新艺人和搜索投影。

管理员可携带 UUID 格式的 `Idempotency-Key` 调用 `POST /api/v1/admin/curation/musicbrainz/fields/backfill`。响应的 `count` 是此次登记的发行数，同一请求键重放原计数。现有发行队列处理仍持有具体版本对应、尚未按当前字段规则完成补齐的发行。升级后用新请求键调用一次该入口即可从详情快照补回旧规则作废的字段，包括发行日期。每项调用一次 `ReleaseByID`，由同一 MusicBrainz 客户端执行请求限速并复用 30 天有效响应缓存。字段与完成标记同事务提交。来源暂时不可用时保留请求，上游明确返回未找到时记为 `unavailable`。组级类型回填在同一发行队列按组编号和 `AlbumTypeRuleVersion` 复用 `curation_album_type_groups`，包含上游类型为空的结果。

匹配成功且外部资料含有效年份时保存外部年份。扫描、模型和人工已提供的年份仍可用于显示。

`curation.Writer.Apply` 是进程内写入口。`Source.Kind` 为 `source` 或 `model`，`Provider` 符合 `^[a-z0-9._:-]{1,64}$`，`Basis` 最多 500 字节。请求含 `ReleaseID`、至少一个字段意图、可选 `BatchID`、幂等 `Key`、`RequestID` 和 `ConfirmedBy`。事务先锁幂等键、目录和发行，再核对总开关、开启者和批次，逐字段处理抑制和值相同情况，写自动层并刷新艺人投影、搜索值和操作记录。相同键和内容重放原结果。带 `ExpectedRevision` 的写入遇版本变化返回 `409 revision_conflict`。

治理入口 `governance.WriteLayerValue` 在调用方事务内按对象、字段、层和来源保存值，检查字段抑制，撤销按操作编号删除或恢复同一位置。模型范围修正由整理事务保存原文和出处。外部字段操作类型为 `release_auto_correction`，来源记录为 `origin={source:"curation",provider_kind,provider,basis}`。

`Apply` 的事务锁顺序为幂等键、目录写锁、发行行。事务外读取开启者作为 `Spec.ActorID`，锁内以 `FOR SHARE` 重新读取设置并比较开启者。总开关关闭或开启者失效返回 `409 curation_disabled`，批次不存在或已关闭返回 `409 batch_closed`。每个字段分别过滤 `suppressed` 和 `unchanged`，返回 `Applied{OperationID,Written,Skipped}`。过滤后为空返回 `409 nothing_to_apply`，不产生操作记录。操作前后态同时记录自动值、写入者和当时有效值，重放依赖操作类型、目标、规范化字段意图和 provider 的指纹。

单条自动撤销获取目录写锁和发行行锁，不要求发行可见。原操作写入的每一格都仍指向该操作时，逐格恢复本层同来源的前态和原写入者，自动版本加一并刷新派生投影，否则整条返回 `409 revert_conflict`。撤销响应的 `revision` 读取发行当前人工版本。撤销本身不是可再次撤销的候选，描述中的 `revertible` 由未撤销、非撤销操作和所有格仍归属原操作共同决定。

### 3.2 对应、封面和歌词

`external_links` 保存 MusicBrainz 的发行、发行组、录音和艺人对应。唯一键为 `(source, object_type, object_id)`，移动、重扫和认领不删除对应。扫描清掉曲目或专辑组时，它的对应一起删除；撤销、预览和能否撤销都只看对象仍在的对应，不为清掉的对象写抑制记录，操作记录里的 `links` 保持写入时的原样。对象全部清掉时不可撤销；对象还在而对应已被移除或改写时仍返回 `409 revert_conflict`。生产代码可通过 `Writer.ApplyLinks` 及对应流程写入；`external_links` 还保存 Wikidata 艺人和 `release_group_match`。

`ApplyArtwork` 和 `ApplyLyrics` 只补空缺。封面存 `release_external_artworks`，歌词存 `track_external_lyrics`。本地封面和可显示本地歌词优先，外部内容只在本地缺失时使用。外部内容已有、对应抑制命中或本地已有时返回 `409 nothing_to_apply`。封面数据不超过 16 MiB 且格式为 JPEG、PNG、WebP 或 GIF。歌词规范化后须有可显示行且不超过 64 KiB。封面文件和本地封面使用同一内容寻址目录，并以存储键事务锁保证写入和删除互斥。

两个进程内请求的字段为 `ArtworkRequest{ReleaseID,Data,Source,ExternalID,BatchID,Key,RequestID}` 和 `LyricsRequest{TrackID,Text,Source,ExternalID,BatchID,Key,RequestID}`。返回 `ExternalApplied{OperationID,Skipped}`，`Skipped` 为 `local_present`、`occupied` 或 `suppressed`。艺人图片资料写入另可返回 `license_missing`。封面来源的 `Provider` 允许普通源标识或 `plugin:<id>`，长度和字符按实现校验。歌词操作的目标记录为曲目当时所在的发行。

### 3.3 撤销与不再提出

> 全部重判方式二的强制撤销（`RevertForced`，HTTP 不可达）见[全库重做合同](./curation-redo-contracts.md)第 5 节。

自动字段、对应、封面和歌词均通过治理操作撤销。自动字段只有当当前自动层仍由原操作写入时才整条恢复，否则返回 `409 revert_conflict`。撤销写入 `curation_suppressions`，键由目标、主题和规范化值哈希组成，值的形状见下表。清除抑制后同值可再次写入。按批次或来源撤销在分页前筛选模型修正操作，只有仍持有至少一条未撤回修正值的操作才进入候选。每次最多 100 条，使用 `(created_at,id)` 倒序游标和相同幂等键续做。

| `target_type` | `subject` | `value` |
| --- | --- | --- |
| `release`、`track` | 字段名，`album_type` 记作 `album_types` | `{mode,value}` |
| `release`、`track` | `correction_<字段>`：撤销没有显示字段的模型修正，如别名 | 字符串 |
| `release`、`track` | `credit_parts_<字段>`：撤销署名拆分 | `[各个名字, 名字之间的连接文字]` |
| `release` | `split_credit` | 拆分的署名：`local_text`、`credits` 等 |
| `release`、`release_group_match`、`release_group`、`track`、`artist` | `external_link` | `{source,external_id}` |
| `release` | `artwork` 与 `artwork_source`、`album_description` | 含 `source`、`external_id` 的对象 |
| `track` | `lyrics` 与 `lyrics_source` | 含 `source`、`external_id` 的对象 |
| `artist` | `artist_image`、`artist_bio` | `{source,external_id}` |
| `release` | `group_join` | `{group_id}` |
| `release` | `release_merge` | `{release_id,title}` |
| `artist` | `artist_merge` | `{artist_id,name}` |
| `library_root` | `local_model_grouping` | 数组，每个文件一项，条数不限 |

`release_group_match` 的目标是只认到专辑的那个发行。前端把 `value` 当任意 JSON 收下，按 `subject` 显示：新增一种时在 `governance/labels.ts` 的 `suppressionSubjectName` 补名称，在 `curation/curation-text.ts` 的 `suppressionValueText` 补写法。

### 3.4 曲目字段自动层

`track_external_values` 使用 `(track_id,field,source)` 主键和发行外部值相同的 JSON 编码。曲目无范围本地及参考值进入 `track_unscoped_model_values`。原曲名和艺人整理入口继续校验非空文本和 4096 字节上限。操作类型为 `track_auto_correction`，目标仍为所属发行。

`Writer.ApplyTrack` 核对曲目及所属发行、人工版本和请求中的扫描依据，按幂等键、目录、发行、曲目顺序加锁。相同来源的值、级别和依据均相同时记 `unchanged`，命中抑制记 `suppressed`，全部过滤返回 `409 nothing_to_apply`。写入刷新曲目搜索与艺人署名。撤销时仅复核原操作持有的本层、本来源字段。

程序按配对的录音保存已取得的曲名和曲目艺人，幂等键从代次及曲目标识派生。无候选记 `none`，外部 404 记 `unavailable`，暂时错误保留原状态。曲目艺人变化后重新计算歌词查询摘要。

### 3.5 写入级别与扫描依据作废

写入级别记录资料的来历。程序外部资料为 4，模型从外部获得的资料为 3，模型参考值为 2，模型修正及本地辅助为 1。不同层和不同来源同时保存各自的值。同一层、同一来源的新操作更新自己的字段。具体版本快照字段由对应持有，扫描依据变化时保留原值。其余自动字段的扫描依据变化时，按旧操作归属写 `release_auto_invalidation` 或 `track_auto_invalidation`。撤销作废要复核该位置仍空且扫描依据未再变化，随后恢复原值、来源和操作。作废保留再次提议的资格。

发行和曲目的作废记录中，每个字段的前后态都带 `scan_value`，扫描值为空时为 `null`。

### 3.6 署名拆分、艺人对应和自动合并

`catalog.LoadCurationArtistCredits` 读取人工修正或扫描层的 `release_artist`、`album_artist` 和 `track_artist`。存在 `local_credit_parts` 时读取本地辅助自动层，并返回作曲、演奏和指挥署名；这些值不作为外部识别证据。程序按位置、规范化名字或同位 MusicBrainz MBID 对齐本地和外部署名。数量不等、公共 `Various Artists` 或 `[unknown]` MBID、外部 MBID 重复或同一身份出现多个 MBID 时跳过该组。对需要提交模型判断的同位异名，将本地署名按艺人分隔符切分（含逗号与 `&`）。分成两段以上且某一段与外部署名名、主名或别名规范化后相同的，跳过该位置的身份提案。例如本地 `A & B` 对外部 `A` 跳过，`Simon & Garfunkel` 对 `Simon and Garfunkel` 仍可提出。通过的拆分写 `release_match_credit_parts`，方法为 `split_credit`，每组独立操作并支持撤销。

#### 署名提案与核对项结案

模型调度器每轮在 `MaterializeVerificationItems` 之后、领取之前调用 `Writer.CloseSupersededCreditItems(ctx) (int, error)`。仅清扫 `artist_web_generation IS NULL` 的 `verify_artist_credit` 项，状态限于 `waiting_model`、`waiting_route`、`shelved` 和 `resolved/undetermined`。先用 SQL 筛出已有对应、艺人重定向、提案或来源失效、摘要不一致，以及这位本地艺人与提案 MBID 的对应有忽略记录（撤销过）的项，再逐项在独立事务内用 `FOR UPDATE SKIP LOCKED` 重读。测试须确认锁定中、`in_progress` 和依据有效的项保持原状。

若清扫后、准备模型输入前才建立同一 MBID 的对应，`prepareItem` 遇到 `already_linked` 时继续本轮处理，由 `submit_verification` 在模型提交时复核并结案。

清扫、人工判定和模型提交共用署名依据检查。提案须为 `open`，发行工作状态、提案和核对项的身份摘要须一致，来源对应仍生效，本地署名位置的身份与名字仍和提案相同。满足这些条件后，按本地艺人当前的 MusicBrainz 对应判定，比较 MBID 时忽略大小写；没有对应时再查 `LinkSuppressed`，这对艺人与 MBID 的对应已忽略的按依据失效处理。识别结论保存提案（`SaveArtistCreditProposals`）时同样跳过已忽略的对应，与已判不同的名字对一样不建提案，撤销过“同一艺人”后再加这位艺人的专辑不产生核对项。

| 复核结果 | 待定项与提案 | 后续处理 |
| --- | --- | --- |
| 依据有效且本地艺人没有对应 | 保留待定项与提案 | 仅提案 `evidence` 刷新时，模型按新依据重排一次 |
| 本地艺人已对应提案中的 MBID | `resolved/already_linked`，提案改为 `accepted` | `queueCreditMerges` 排查同名或同 MBID 的其他艺人，生成合并核对项 |
| 本地艺人对应其他 MBID、与该 MBID 的对应已忽略，或提案、摘要、来源、署名任一失效 | `resolved/stale`，仍为 `open` 的提案改为 `stale` | 直接移出待处理 |

两种自动结案均清除搁置、领取和重判标记，保存双语 `decision_reason`，将未决模型例外改为 `superseded`。不改外部对应，不写 `curation_verification_decisions` 或操作记录。`submit_verification` 在预检和实际写入时都要识别已有对应，复核领取会话后返回 `{"status":"already_linked"}` 或 `{"status":"stale"}`，只有前者计入模型答复。测试须覆盖已有相同对应时直接结案，避免重复建立对应导致 `nothing_to_apply`。实际写入返回 `suppressed` 时与依据失效同样复核结案；返回 `nothing_to_apply`（例如撤销过的错字更正）时按拿不准结案，原因附上写入的说明，与预检阶段一致，不计入模型失败。

管理员调用 `POST /api/v1/admin/curation/verifications/{id}/decision`，带 UUID `Idempotency-Key` 和 `{verdict,reason}`。正常判定返回 `{pending_item_id,resolution,operation_id}`。遇到上述两种自动结案，无论提交 `same` 还是 `different`，均返回 HTTP 200 和 `{pending_item_id,resolution}`，省略 `operation_id`。再次提交返回已保存的 `already_linked` 或 `stale`，其他不可判定状态仍返回 `409 item_stale`。回归测试须核对重发结果、列表刷新和顶部提示，自动结案不显示撤销按钮。

#### 艺人自动合并

`Writer.MergeArtists` 只接受 MusicBrainz 程序来源。它锁目录、按 UUID 排序的两方艺人行及两方的对应闭包，双方都必须有未撤销的同一 MBID 对应，闭包内不能有其他 MBID。保留有效署名条数较多者，平局保留 UUID 较小者。无强证据返回 `409 no_strong_evidence`，已重定向返回 `409 artist_redirected`，人工结构返回 `409 manual_structure`，已有合并标记返回 `409 nothing_to_apply`，目标艺人相同返回 `409 same_artist`。撤销自动合并同时恢复身份并写 `subject=artist_merge` 的不再提出标记。

已匹配发行的艺人回填只按已有发行或录音对应执行一次，结果 `artist_links` 为 `done`、`none` 或 `unavailable`。回填复核输入摘要、规则版本和代次，不改变匹配次数。身份对应建立后，艺人资料投影才进入资料队列。

### 3.7 同一外部发行的整张并入

程序在当前 MusicBrainz 发行对应、字段补全和归组完成后，通过 `ObjectsLinkedTo` 找到同一外部发行的其他本地发行。以最小 `(disc_number,position)`、创建时间和 UUID 选目标，双方录音对应集合必须非空且不相交。仅在模型已配置时创建 `release_merge` 待定项，摘要包含双方发行摘要和对应操作标识。多于两张时同一目标按候选顺序排队。挑下一对时，已有同摘要结论的一对跳过：`suggestion_recorded`、`kept`（答不并）和 `undetermined` 都算结论，程序换下的 `superseded` 不算，所以前一对答不并或拿不准后，其余各对照常进入核对。

`Writer.MergeReleases` 只接受 `Source.Kind="model"`，锁目录和双方发行，重新核对待定项摘要、对应佐证、发行可见性和治理令牌。程序也可经 `MergeProgramEdition` 直接写入 `release_auto_merge`。成功写 `release_auto_merge`，保存 `operations_release_targets`、来源、会话和批次，返回 `{operation_id,release_id}`。缺少同一发行对应或录音集合相交返回 `409 no_strong_evidence`，人工结构返回 `409 manual_structure`，待定项变化返回 `409 item_stale`，已并入、形成链或超过大小限制分别返回 `release_merged`、`merge_chain`、`release_too_large`，合并目标变化、超出批次或例外待定项陈旧分别返回 `merge_changed`、`out_of_batch`、`exception_stale`。撤销恢复 `release_merges`、媒体来源和操作快照，并写一个归并抑制标记。程序只做并入，不做移出。

### 3.8 外部资料读取和文件生命周期

器乐版本按当前显示曲名跳过歌词查询，并由曲目证据触发已有整理歌词的撤下。歌词队列用规则版本 102 重新排队仍缺歌词的旧版未命中和不确定项。查询顺序、候选核对和正文判重见[歌词合同](./lyrics-contracts.md#5a-自动整理查询)。

外部封面读取连接 `release_external_artworks`，本地封面存在时不连接外部行。外部歌词仅在本地歌词无法解析出可显示行时读取，读取来源标记为 `online`。搜索、最近添加、播放历史、待处理问题和图片接口共同使用本地优先结果。扫描、重扫、改名、移动和认领不写两张外部表。外部封面文件丢失时读取仍返回外部行，下一次写入可替换该行。

封面写入先 `Store.Describe`，在事务内获取存储键锁并落盘，再插入外部表。事务回滚或执行器失败时 `Discard` 已落盘文件。撤销提交后用 `AfterCommit` 再次统计本地封面、外部封面和艺人图片的引用，只有零引用才删除文件。封面或歌词任一抑制标记被清除时，同一事务删除同目标、同操作且非空的配对标记。歌词操作记录曲目当时所在的发行，曲目迁移后按新发行筛选时不可见。

### 3.9 分层存储和有效读取

人工、模型、扫描、外部按此顺序提供过渡期显示值。人工明确设空有效。范围内多条模型记录优先选有标签引文者，同类取最新。外部值在本地空缺时显示。认领和移动保持各层归属。字段问题由视图 `catalog_attention_reviews` 给出，待处理详情经 `governance` 的 `loadFieldIssues` 逐条读取，`catalog.LoadReleaseCredits` 使用有效专辑艺人。

自动专辑艺人生成 `artist_credits.layer='auto'` 和 `artist_names.origin='auto'` 的事实。有效署名层按 `correction`、`auto`、`scan` 依次选择。自动值为合辑占位艺人时，发行级有效署名为空。管家读取和审查证据读取视图的有效值，管家写工具只写人工层。自动值与操作记录都不影响已有人工撤销的版本判断。

### 3.10 开启者和源闸门

打开总开关的管理员 ID 写在 `curation_settings.enabled_by` 和批次 `actor_id`，不创建系统用户。写入事务用 `FOR SHARE` 锁设置行并以 `identity.IsEnabledAdmin` 检查开启者仍启用。开启者失效或事务外读取的 ID 与锁内不同均返回 `409 curation_disabled`。当前管理员配置没有停用最后一位管理员的入口，因此接口只报告 `enabler_unavailable`，不提供接手流程。

后台源调用都经过 `curation.Sources`。源 `Check` 在事务内读取总开关、开启者和源设置，随后在缓存读取前、排队后和每次出站前再次检查。总开关或开启者失效返回 `curation_disabled`，源开关关闭返回 `source_disabled`。闸门不返回缓存结果，也不调用适配器。管家对话的 MusicBrainz 工具直接持有适配器，不经过后台闸门。
