# 目录批量摘要合同

从 Catalog REST 合同的第2节原样拆出，维护历史、收藏与歌单的公共读取端口；HTTP、权限与其余读取仍见[Catalog REST 合同](./catalog-rest-contracts.md)。

## 字段显示与标记

迁移 0123 建立 `catalog_field_layers`。发行行的 `track_id` 为空，每条曲目行同时记录所属发行。每个对象、字段、层和来源的组合唯一，每个对象和字段最多一条 `shown` 行。发行和曲目的有效视图将显示行转换成原有的 SQL 列类型。摘要的 `album_title` 读取对应显示行，v1 兼容字段 `group_title` 固定为 null。发行和曲目的 `corrected_fields` 取当前显示的人工字段，`auto_fields` 取当前显示的模型、外部、程序字段。

## 公共签名与边界

- 播放历史（阶段 P / M5）只经 catalog 的三个公开读取函数使用目录：`Store.LoadTrackDuration`（present 曲目的时长，未知为 0）与
  `Store.LoadTrackPlacements`（present 曲目的标题、组与所在发行摘要，摘要与列表同一个投影），以及 M5 的
  `Store.LoadTrackSummaries(ctx, trackIDs) (map[string]TrackSummary, error)`（**含 missing** 的标题、艺人、present、时长、当前组/发行与安全音频事实），不读 catalog 私有表。
  新函数无效 UUID 跳过、小写去重，空输入不查库，最多 1,000 个不同有效 ID，超限错误，不存在者无键；旧 Placements 仍仅返回 present，不改概览语义。
  `TrackSummary` 为 `TrackID,Title,Artist,GroupID string; Present bool; DurationSeconds *float64; Release ReleaseSummary; Source TrackAudioFacts`；
  `TrackAudioFacts` 为 `SourceKind string; Codec *string; BitDepth,SampleRate,Channels,Bitrate *int`，wire 名称见[播放历史合同](./listening-contracts.md)。
  时长未知/非正/非有限为 null，codec 空白为 null，音频整数未知/非正为 null；source_kind 非空，不返回路径、root ID、指纹或文件时间。
  曲目与按不同发行物化的摘要 CTE 同一语句快照，每发行只算一次摘要，复用有效值来源和封面安全投影；不查文件系统。
  `BatchSummaryCountsCTE` 仅聚合本批去重发行的 present 介质数与曲目数。批量及单发行摘要的 `attention_count` 读取同一发行在 `catalog_attention_reviews` 中尚未核对的条目数。整理中的发行计零，组计数为可见成员之和。具体规则见[元数据问题与核对合同](./issue-review-contracts.md)。
  **缺失摘要例外**：历史保留 missing 曲目的当前发行/组和上次扫描事实，即使该发行全部 missing、present 计数为 0；只在此批量函数不加发行可见性谓词，
  不扩大列表/详情可见性（详情仍可能 404）。缺少历史引用对象或安全投影失败时 listening 整体 503，不静默丢项。
- `Store.PresentTrackAudio(ctx, trackID) (TrackAudioFacts, error)` 供 Subsonic 播放流的每个分段请求使用：按主键读一行，与 `LoadTrackSummaries` 共用曲目来源、在场判定与音频列常量（`track_summary.go`），音频事实的校验也同一处；来源类型为空先报错，不存在或不在场返回 `ErrTrackNotFound`，不读发行摘要。测试 `TestPostgreSQLPresentTrackAudio`（与 `LoadTrackSummaries` 的 `Source` 相同）。
- 收藏与歌单（M5）的新增公开批量读取位于 `personal_reads.go`、`track_collection_stats.go`，消费者不联表 catalog 私表：
  - `Store.LoadTrackCollectionStats(ctx context.Context, trackIDs []string) (TrackCollectionStats, error)`：至多 10,000 个不同有效 UUID；与 facts 相同地跳过无效 ID、小写去重，空输入不查库，超限先失败。返回 `MatchedCount,MissingCount,UnknownDurationCount int64; KnownDurationSeconds float64`，不存在身份不计入匹配数，调用方与强引用数核对并 fail closed。missing 保留上次正有限时长；NULL/非正/NaN/±Inf 计未知，累计溢出报错。仅对所请求 tracks 做一条计数/时长聚合，依靠既有强 FK 保证目录身份完整，不加载逐曲行、发行摘要或封面；支持 `NewStore(tx)` 共享调用方快照，无跨请求缓存。使用 PostgreSQL DOUBLE PRECISION 聚合，数值等价测试对小数采用容差，不承诺与逐项 Go 累加逐位相同。
  - `Store.LoadTrackFacts(ctx context.Context, trackIDs []string) (map[string]TrackFact, error)`：至多 10,000 个不同有效 UUID；
    `TrackFact` 为 `TrackID,ReleaseID,GroupID string; Present bool; DurationSeconds *float64`，含 missing，读取当前发行/组。
    时长 NULL、非正、NaN、正负无穷均为 nil；不计算完整发行摘要，不读取封面、路径或存储身份。
  - `Store.LoadReleaseGroupSummaries(ctx context.Context, groupIDs []string) (map[string]PersonalReleaseGroupSummary, error)`：至多 1,000 个不同有效 UUID；
    包装为 `GroupID string; Available bool; ReleaseCount int; Representative *ReleaseSummary`。存在但无可见成员的组仍有键，
    对应 `false / 0 / nil`；真正不存在者无键。此包装不改变既有 `ReleaseGroupSummary.Representative` 非空合同，也不开放不可见发行详情。
  - 上述 facts 与 group 两者均沿既有批量摘要约定跳过无效 UUID、小写去重；HTTP/消费端仍必须自行拒绝非法用户输入。空输入返回非 nil 空 map、不查库，超限在查询前报错。
    每次各一条 SQL、同一语句快照，支持 `NewStore(tx)` 参加调用者的事务；不自行开启事务，不逐轨/逐组查详情，返回前关闭 rows 并检查迭代错误。
  - 组的候选排名只针对请求组，复用 `ReleaseVisiblePredicate`、`ReleaseGroupMemberOrder`，只给可见代表计算
    `BatchSummaryProjection`，由 `ReleaseSummaryColumns` 校验有效值与安全封面。`ReleaseCount` 是完整可见成员数，不套组详情的 100 成员截断。
    不可用组不泄露隐藏成员或坏封面；可见代表封面损坏则整批失败，不返回部分结果。查询执行失败保留 `ErrQuery` 与原始错误链；上层负责安全错误信封。

## 专辑显示名与发行信息

发行摘要的 `title` 为当前有效的完整版本名，`album_title` 为必填的专辑显示名。人工指定的显示名或标题原样显示。其余发行从 `title` 末尾依次处理以下两段，每段最多一次。

1. 末尾横线后的 Single 或 EP 与显示的 `album_types` 中任一值相符时，去掉该后缀。横线接受 `-`、`–`、`—`，忽略大小写和横线两侧空白。
2. 末尾成对的 `()`、`（）`、`[]` 或 `［］` 内文与显示的 `edition` 相符时，去掉整段。比较时去首尾空白、折叠连续空白并忽略大小写。去掉后只剩空白或标点则用完整版本名。

`release_effective.album_types` 依次取人工修改、模型从真实标签（含旧编码读法）抄出的类型、模型从目录名或文件名抄出的类型、文件本身的类型标签、MusicBrainz 等外部发行组类型。同类模型引文以当前有效的最新记录为准。人工明确置空时视图返回空数组。介质 `media_type` 当前优先取模型值，其次取扫描值，模型值沿用扫描目录的归一规则（如 Vinyl → vinyl、WEB-DL → web）。`source_type` 单独取来源标签或扫描判断。

`edition` 和 `album_types` 先取 `release_effective` 的显示值。当前发行属于已完成且有效的模型修正范围时，只按这两个字段判断；模型完成检查但无需写入的范围也在内。其余发行缺少显示字段时，依次从上述类型后缀补 Single 或 EP，再从末尾括注补版本说明。程序接受英文版本词 Edition、Version、Ver.、Remaster、Remastered、Deluxe、Anniversary、Expanded、Instrumental、Acoustic、Live、Remix、Remixes、Clean、Explicit、Bonus Track、Bonus Tracks、Unplugged，以及中日文词尾「版」「バージョン」。英文按词边界匹配，可与中日文相邻。没有适用值时 `edition` 返回 null，`album_types` 返回空数组。

程序兜底随发行取值表一起重算。摘要优先读取显示行，升级回填期间尚无显示行的发行使用有效的完整标题。发行列表、入口代表及版本列表、详情、搜索结果、艺人和个人读取、曲目所属发行、管家工具共用该摘要。搜索继续使用完整版本名，剥去末尾片段所得的显示名也能按子串命中。

## M5 艺人引用

发行摘要的 `artist`、`album_artist` 分别按两个角色的链接顺序用 ` / ` 连接各身份的有效主名 `ArtistRef.name`。曲目摘要按原署名替换名字，保留连接词；扫描字段存成斜杠串时，读取对应的原始艺人标签还原连接词和顺序。艺人引用按身份去重，未能完整匹配的文字以这些主名连接。该角色没有链接时保留有效原文。列表、概览、搜索、收藏、详情和 Subsonic 共用此读取结果。元数据核对页的列表与详情页头使用 `ReleaseSummaryColumns.MetadataSummary`，文字取有效字段原文；核对项与候选值取自核对依据。

上述 ReleaseSummary 增加 `artist_refs/album_artist_refs`，TrackSummary 增加 `artist_refs`；均为必传数组。形状与就绪/快照规则见[艺人合同](./artist-contracts.md)。`releasesql.BatchSummaryArtistRefsCTE` 与 `SelectedTrackArtistRefsCTE` 仅聚合本次ID集合，同一SQL检查代次并加载有效关联，不能按字符串猜身份。各数组最多100项，读101项用于检测超限，超限或profile损坏整批失败。


## 成员批量摘要HTTP入口（I4）

`POST /api/v1/tracks/summaries`：同源校验沿POST读接口，已登录成员可调用（不要求管理员）。请求必须为`{track_ids:[UUID...]}`，逐项拒绝非法UUID；小写去重后1–1000个，空/null/超限/错误形状为400 `invalid_input`，JSON语法错误为400 `invalid_json`。响应`{items:[TrackSummary]}`保持首次输入顺序，未知ID省略，missing保留并标记`present=false`；不暴露路径、root、指纹等私有事实。HTTP只校验和重排，直接复用`LoadTrackSummaries`，不复制SQL或逐发行读详情。artist_refs在未ready时仍为空数组，不把艺人整理误报为摘要不可用；真正查询失败为503 `database_unavailable`。

回归覆盖同源/跨源/缺Origin、401、普通成员成功、0/1000/1001个去重ID、重复大小写及顺序、未知/missing、refs、坏投影安全失败。样本由真实app handler生成到`testdata/api-samples/artists/adjudication/`，不是手写DTO。

## 资料库统计接口（2026-11-08）

`GET /api/v1/catalog/stats`，注册在 `catalog/httpapi`，所有登录用户只读：401 `unauthorized` → 503 `database_unavailable` → 200；`Cache-Control: no-store`。
接口与诊断都经 `Store.CatalogStats` 读取，按修订号 `catalog+indexes` 缓存，规则见 [Subsonic 接口合同 §4.1.1](./subsonic-endpoints-contracts.md#411-浏览缓存)。重建时 `readCatalogStats` 在一个只读可重复读快照里用一条语句算出四个数，口径与各列表页一致：

| 字段 | 口径 |
| --- | --- |
| `albums` | 有 present 曲目的发行所在的组数，与 `GET /release-groups` 不带筛选的 `pagination.total` 相同 |
| `tracks` | present 曲目数：跨版本不去重，CUE 虚拟轨也算（present 曲目所在发行必然可见） |
| `artists` | 有 present 参与（曲目署名，或可见发行的发行级署名）且未重定向的艺人数，与 `GET /artists` 不带筛选的 `total` 相同 |
| `composers` | 同上，只计 `role='composer'` 的署名，等于 `/artists?role=composer` 的总数 |

艺人数据未就绪（`artistgraph.Ready` 为假）时 `artists`、`composers` 为 null，不报错。样本 `internal/app/testdata/api-samples/catalog/stats.json` 与 `stats-artists-preparing.json`；
测试 `go test ./internal/app/ -run 'TestPostgreSQL(CatalogStats|APIResponseSamples)' -count=1`（四个数与对应列表总数相等、艺人未就绪为 null）。

## 曲库计数接口（2026-12-09）

`GET /api/v1/catalog/totals`，注册在 `catalog/httpapi`，所有登录用户只读：401 `unauthorized` → 503 `database_unavailable` → 200。响应 `{total,attention}`：`total` 是可见发行所在的专辑组数，`attention` 是其中至少一个发行有未核对关注项的组数。实现 `Store.LibraryTotals` 用一条聚合语句读完两个数；处理器经 `shortcache` 合并并发请求，成功结果保留 5 秒。概览页用它一次取得两项计数，不再分别请求两个列表的分页总数。

## 字段分层推导

`catalog/fieldresolve.Resolve(object, inputs)` 处理一次发行或一首曲目。字段表由 `NewRegistry` 建立，列出统一键、对象、合同 JSON 种类、比较方法、可显示和可人工修改标记、层序与原有字段名。公共视图 `catalog_layer_values` 的十列依次对应 `Candidate` 的 `ReleaseID, TrackID, Field, Layer, Source, Value, Evidence, ScanBasis, OperationID, ValidContext`。加载器按对象分组，把扫描依据按统一字段名交给 `Object.ScanBasis`。模型的 `valid_context` 含 `scope_valid`、`withdrawn` 和递增修正记录号 `sequence`，`evidence` 用修正记录的出处数组，非空 `tag` 标识标签引文。

迁移 0127 建立 `release_scan_values(release_id,field,value)`。每次保存发行在候选事务内按字段决定整体替换六项扫描值，缺项与平票无值时清除旧行。地区、发行日期和首发日期以 JSON 字符串进入 `catalog_layer_values` 的发行扫描分支，关联决定作为依据。发行状态、语言与文字只存扫描事实。日期保留 `YYYY`、`YYYY-MM` 或 `YYYY-MM-DD` 精度。取值表版本为 8。回退恢复原视图并移除新增扫描值。

默认层序为人工、模型、扫描、外部、程序。发行标题和专辑艺人、曲目标题和艺人的扫描名若为占位文字，或其当前原文来自低可信来源，外部层排在该扫描行之前。扫描行仍然有效；出处的 `fallback_reason` 分别记作 `placeholder`、`low_trust_source`。

所有日期字段（含发行日期和首发日期）共用精度规则。扫描日期只有年或年月时，取同字段按来源名排序的第一条有效外部日期。该日期以“扫描值加连字符”开头时，扫描行排到外部层之后，仍然有效，出处记 `fallback_reason: "less_precise"`。例如扫描值为 `2014-01` 时，首个有效外部值 `2014-01-19` 可补足日；若首个值为 `2014-02-19`，即使后续来源为 `2014-01-19`，也保留扫描值。人工和模型仍按声明层序优先。

明确写入的人工 JSON null 占据人工层。带快照编号的外部字段在具体版本对应有效期间参与取值，保留外部日期的原始精度。其余模型和外部候选的已存依据为 SQL NULL 或缺失时跳过过期判断，已记录的依据（含 JSON null）须与当前扫描依据相符。迁移 0131 起，范围修正的 `scope_valid` 要求目录键、源摘要、操作编号都与当前范围相同，且发行仍在成员中。普通字段、流派列表和角色署名拆分共用此条件，撤回另由 `withdrawn_by` 标记。范围换轮后，旧轮次的字段退出显示；本轮无写入时，该范围所有模型候选均失效。同字段同层先取有效值，模型再按标签引文、最新记录择优。结果保留有效和失效候选的层、来源、操作、值、出处及层序（从 1 开始）。外部每个来源各保留一行，同层按来源名升序择首个有效值。没有候选的层无需物化空行。

`Rows.Display(field)` 读标了 `Shown` 的行，`Rows.LocalFirst(field)` 按该字段的层序读人工、模型、扫描中的首个有效值。模型提供的 `alias` 供识别读取。角色署名的显示行保存扫描文字，`Rows.RoleCreditParts()` 读人工、模型、程序中的第一份有效拆分。程序默认按通用姓名规则拆分，`Object.ProtectedRoleName` 可提供本批已知的完整姓名。歌词和封面按人工、扫描、外部取值。介质取人工、模型、扫描。

类型、版本说明、专辑显示名均调用 `metadata.AlbumDisplay`。类型与版本说明先取已有显示值；发行没有已完成的有效修正范围时，程序可以补当前缺项。显示名优先取人工改名，其余按实际显示的类型与版本说明去掉后缀。人工清空类型或版本说明也会影响剥取结果。

比较显示值与外部值调用 `Registry.Field(objectType, field)` 返回声明上的 `Equal`。日期按双方共有精度比较；流派和 ISRC 按集合比较；碟片格式按碟序比较。人名和标题按统一宽度的名字键比较，编号保留前导零。比较不改写原始行。扩展时在自己的注册表中用 `RegisterLayer` 登记有效条件或同层择优，用 `RegisterField` 添加或替换声明；推导字段排在依赖字段之后。

`internal/fieldlayers.RefreshReleases` 在调用者的写事务中取得目录写锁，再按编号升序锁定本批发行行，随后读取公共视图、调用推导并替换发行和所属曲目的全部行。可重复读事务的快照可能早于取得目录写锁，插入时快照外的冲突以 `40001` 返回并由调用方重试，插入行数与待写入行数不符时返回取值行重复错误。扫描原值作为当前依据，保留数组、数字和 JSON null。归组操作先登记操作记录，再重算新旧入口的成员。需要同步下游的写入路径由 `internal/projections.Refresh` 依次刷新取值表、受影响的艺人和搜索对象。取值表版本参与搜索及艺人投影版本，搜索和艺人各自的发行回填阶段在写下游投影前重算字段。
