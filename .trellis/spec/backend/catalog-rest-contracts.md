# Catalog REST 合同

## 1. 范围与触发

本合同适用于发行版本列表、详情、按组只读读取、封面资源读取和曲目歌词读取。新增或修改 Release 摘要字段、可见性、
搜索、筛选、分页、按组投影或封面投影时必须同步阅读并更新本文件。Catalog 是读取 owner；扫描器仍
负责写入 Release Graph 与 `release_artworks`，音乐源保持只读。M3 起读取到的发行值是**有效值**（扫描值叠加管理员的修正，见第 3 节
“有效值投影”）；修正、人工归组、撤销与操作记录的接口见[受治理操作合同](./governance-contracts.md)。M4 起代表版本可以是管理员指定的默认版本，
另有版本对比的只读接口，见[默认版本与版本对比合同](./default-version-contracts.md)。

M5 ④新增规范化搜索与在线投影：完整规则见[搜索合同](./search-contracts.md)。搜索发布后旧两列表有 q 默认按相关性排序，组列表显式加入时间排序仍保留；未发布沿用 ILIKE，无 q 原排序不变。

## 2. 接口与数据签名

- `GET /api/v1/catalog/status`、`GET /api/v1/search/suggestions`、`GET /api/v1/search`：专辑/曲目/艺人三栏，状态、Match、安全曲目摘要和 1000/gte 专用分页见[搜索合同](./search-contracts.md)。
- `GET /api/v1/releases?q=<string>&attention=required&page=<int>&page_size=<int>`
- `GET /api/v1/releases/{id}` 的 `description` 为 `{text,lang,source,source_url,license,license_url,citations}` 或 null。仅看该版本，先按请求语言选，再按手动、许可来源、插件、网页搜索的顺序选取。首选语言缺失时返回另一语言。
- 管理员 `GET /api/v1/releases/{id}/description?lang=zh|en` 返回 `{"description":对象或null}`，精确读取，不回退。`lang` 缺失或无效返回 400 `invalid_input`，成员返回 403，版本不存在或不可见返回 404。写入与标错见[自动整理合同](./curation-artist-contracts.md#64-专辑介绍01900191)。
- `GET /api/v1/releases/{id}/evidence`：仅管理员。
- `GET /api/v1/release-groups?q=<string>&attention=required&page=<int>&page_size=<int>&sort=title|added_at_desc`
- `GET /api/v1/release-groups/recently-added`：所有登录成员，固定最近八张，无查询参数，返回 `{items:[组摘要]}`。
- `GET /api/v1/release-groups/{id}`
- `GET /api/v1/release-groups/{id}/comparison`：版本对比（M4，所有登录成员），响应与规则见[默认版本与版本对比合同](./default-version-contracts.md)第 6 节。
- `GET /api/v1/artworks/{resource_id}?size=64|128|256|512|1024`：认证后读取受管封面，`size` 是缩略图最长边的档位，省略时返回原图；响应带 `ETag`，支持 `If-None-Match` 的 `304`（见第 3 节）。
- `GET /api/v1/tracks/{id}/lyrics`：认证后读取曲目的内嵌歌词（所有登录成员；非 UUID 400、不存在或非 `present` 404；没有歌词是 200 加 `lyrics: null`）。
  它与发行接口同属 catalog 的只读投影，提取、保存、解析规则与响应形状见[内嵌歌词合同](./lyrics-contracts.md)。
- `GET /api/v1/tracks?q=<string>&sort=title|added_at_desc|artist&page=<int>&page_size=<int>`：歌曲页（2026-12-17，所有登录成员）。返回 `{items:[TrackSummary], pagination}`（分页字段见第 3 节“列表分页”），同一首歌的各版本各占一行，只列 `present` 曲目；`q` 沿用全局搜索的解析与命中规则（含版本说明），有 `q` 且排序为 `title` 时按相关度。没有 `q` 时 `total` 在打开快照之前从[按修订号的缓存](./subsonic-endpoints-contracts.md#411-浏览缓存)取得，写入期间可能滞后；播放队列的 `total` 用来判断截断，仍在快照内现算，带 `q` 时也精确。`title` 走标题投影索引；`added_at_desc` 取 `COALESCE(t.source_created_at, r.created_at) DESC`（文件建立时间，缺值退回所在发行的 `created_at`），同值按发行与曲序；`artist` 取曲目第一位艺人的归一值，缺投影时退回有效艺人文本，同值再按发行与曲序。这两种排序键跨表，无 `q` 时查询拆成两路各取前 offset+limit 行再合并排序取页（2026-12-20，迁移 0193）：加入时间按有无文件建立时间分走 `tracks_present_created_idx` 与 `releases_created_idx`；艺人按有无首位艺人投影分走 `catalog_search_track_artist_order_idx`（归一值前 128 字，C 排序规则下与按全文排序等价）与缺投影曲目的反连接。带 `q` 时的两路见[搜索合同](./search-contracts.md#已实装的查询策略内部细节)。非法 `q` 400 `invalid_query`，非法排序 400 `invalid_sort`，数据库不可用 503。
- `GET /api/v1/tracks/queue?q&sort&order=list|random&seed=<uuid>`：歌曲页“播放全部 / 随机播放”。筛选与排序同列表；返回 `{order,seed,items,total,returned,limit:10000,truncated}`，`random` 按 `md5(seed:id)` 排序、同种子结果稳定，`list` 的 `seed` 为 `null`。参数校验与艺人队列共用（`parseTrackQueue`）。两条路由注册在 `/tracks/{id}` 之前。10 万曲目规模下各排序首页与第 1000 页的列表查询各不超过 500ms（`TestPostgreSQLLibraryTracksExplain`）。
- 历史、收藏与歌单消费的批量安全摘要、上限、缺失语义和同快照约定见[目录批量摘要合同](./catalog-summary-contracts.md)。
- 管理员写接口（M3，合同见[受治理操作合同](./governance-contracts.md)）：`GET|PATCH /api/v1/releases/{id}/corrections`、
  `POST /api/v1/releases/{id}/group`、`GET /api/v1/operations`、`POST /api/v1/operations/{id}/revert`；M4 增加
  `POST /api/v1/release-groups/{id}/default`（设定或清除默认版本，见[默认版本合同](./default-version-contracts.md)）。
- Release 摘要包含 `id`、标题/艺人、nullable 年份/来源/介质、Medium/Track/attention
  计数，以及 `artwork: null | {resource_id,mime,width,height}`。
- `artwork` 是在既有 Release 摘要上追加的向后兼容（additive）字段；真实音频播放仍
  明确延期，不属于当前 Catalog REST 合同。
- ReleaseGroup 摘要：`{id, release_count, attention_count, added_at, representative}`，`representative`
  是代表版本的完整 Release 摘要（含封面）。组详情在摘要上加 `releases`（成员 Release 摘要数组）、`revision`（专辑的人工修改版本号，M4）
  与 `default_release_id`（生效中的默认版本，M4；失效或没有设定时为 `null`，非空时等于 `releases[0].id`）；组摘要（列表）没有这两个字段。
  两个接口都只读；人工归组由治理合同的 `POST /releases/{id}/group` 提供，默认版本由 `POST /release-groups/{id}/default` 提供。
- 发行详情的 `revision` 是人工修改版本。发行详情、其中的曲目、独立曲目详情和版本对比里的每个版本必传 `field_layers`，键为统一字段名，值为 `{"layer":"scan"}` 或 `{"layer":"external","source":"musicbrainz"}`。只列取值表中的显示行，空对象编码为 `{}`。层名为 `manual | model | scan | external | program`，外部层必带来源名，历史未知来源为空字符串。
- 发行流派（`genre`）和版本说明（`edition`）的外部值照常保存，有效候选在取值表中标为 `valid=true, shown=false`。只有外部值时，`field_layers` 省略该字段；从标题推断出版本说明时，显示程序层。
- `album_title` 实际剥掉版本或类型后缀时才产生程序候选。未改写时沿用完整标题的显示层与来源，管理员依据的 `description` 为“与完整原名相同”。与已选显示名相同的程序候选省略。
- `GET /api/v1/tracks/{id}` 对所有登录成员返回与发行详情内相同的曲目对象。非 UUID 返回 400，未登录返回 401，缺失曲目或已不可见返回 404。曲目必带 `works` 数组，每个作品为 `{title, mbid?, credits:[{role,name,mbid?}]}`。角色署名仍用 `credits` 返回，本地有扫描署名时保留工种和顺序，本地无署名时显示有效外部关系。角色拆分行保留为取值依据。
- 发行详情另带 `release_date`、`first_release_date`、`country`，无显示值时为 JSON null。日期字符串保留原有年、月、日精度。包装、语言文字、碟格式、碟 ID、发行状态及 ISRC 等字段有显示行时同样进入来源投影。
- 发行详情的 `musicbrainz_names` 只列仍绑定有效对应、且 `musicbrainz_value` 与 `effective_value` 字符串不同的名称项。采用后相同的项从该数组移除，数组为空时返回 `[]`。仅管理员获得 `can_adopt: true`。单项与整组采用见[自动整理合同](./curation-match-results-contracts.md#采用-musicbrainz-写法)。
- 发行详情必带 `provenance` 数组，一项为 `{field, track_id?, value, layer, source?, overridden:[{layer, source?, value, valid, reason?}]}`。先列发行，随后按详情曲序列现存曲目，同一对象按字段名排序。每项对应一个显示行，`overridden` 按物化层序、来源名排序，包含其他有效或无效行，没有时为 `[]`。人工清空编码为 JSON null，列表、角色、作品和封面保留字段表的 JSON 编码。取值、来源和本页曲目在同一只读快照内读取。
- `reason` 取物化依据中记录的 `withdrawn`、`scope_invalid`、`stale` 或 `invalid_value`。占位文字及低可信扫描行降到外部层之后时仍可能有效，此时 `valid:true`，`reason` 为 `placeholder` 或 `low_trust_source`。公开来历只返回层和值。
- 管理员 `GET /api/v1/releases/{id}/evidence` 返回 `{release_id,fields:[{field,track_id?,layer,source?,value,valid,shown,reason?,evidence}],grouping,truncated}`，逐字段逐层列出已存依据，包括仅有无效行的字段。归组依据仍为 `{candidate_kind,rule_id,source_refs,reason_codes}` 或 null，`truncated` 标记归组引用或原因经过过滤、截断。普通成员访问返回 403。
  - 人工层 `evidence.operation_id` 指向写入操作。
  - 模型层的 `model`、`sources` 给出模型名与原引文数组，数组项沿用修正记录的 `quote, file_id?, path?, directory_id?, directory?, cue?, tag?, segment?, cue_segment?, occurrence_index?, encoding?`。历史无出处的模型行为 `sources:[]`。
  - 扫描层输出已有的 `source_kind, field_key, directory, path, rule_id, candidates, confidence, inferred, observed_value, reason, tags`。发行决定提供规则、候选和可信度，曲目观察提供字段键与来源。署名保留原标签时，`tags` 列出 `{path,tag,quote}`。
  - 外部层用 `source` 区分来源。原始快照提供 `snapshot_id,external_id,fetched_at`，封面和歌词可只保存外部 ID。程序层给出 `rule_id,description,inputs:[{field,layer,value}]`，其中包含推导使用的完整原值。
  - 缺少的依据键和空的扫描原因省略，空依据为 `{}`。路径、引文、规则和候选细节限管理员证据接口。页内字段的前后态取值以公开来历为准。
- Release 详情与版本对比的 `genres` 为有序文本数组，无流派为 `[]`；不再返回单值 `genre`。修正字段键仍为 `genre`，见[多流派合同](./genre-contracts.md)。
- Release 摘要、详情和版本对比的 `album_types` 返回最多 13 项的规范有序数组，无值为 `[]`。
  来源投影统一使用 `album_types`。
- Release 详情的 `edition`、`label`、`barcode` 为 nullable string；每条 Track 的
  `credits` 项为 `{role,name,detail,artist_refs}`，`role` 按固定顺序允许
  `lyricist | composer | arranger | conductor | performer | producer`。
  `detail` 必传，为 null 或非空且≤256字节的文本；已知细分键为小写ASCII/下划线，未知工种或歌词细分保留原写法。
  同角色按 detail（空在前）再按名字排序；发行级 `ReleaseDetail.credits[]` 同样必传 detail 且恒为null，发行级角色仍按原合同。
  `source` 只用于后端存储，不加到 REST credits。每轨最多 100 条、单个 Release 最多
  10,000 条 Track credits，超限后端 fail closed，前端 decoder 同样拒绝。

- `ReleaseTrack.work` 必传，为 `null` 或 `{index,title,movement}`：仅 `work_index` 非空时返回对象；`index` 为正整数，`title` 非空且≤4096字节，`movement` 为 null 或非空且≤4096字节的文本。`ReleaseTrackWork` 不返回作品编号、乐章号或来源；其它 `TrackSummary` 不增加 work。
- 同一发行内相邻同 index 表示同一作品；前端仅在同一介质内分组，乐章名为 null 时仍用曲目标题。单轨标签作品虽可搜索，未形成组时也返回 `work:null`；迁移前的曲目在重扫前全部为 null。

前后端须同批发布：艺人/曲目筛选及搜索解码器严格枚举需同步增加 lyricist、arranger，credits 的 detail 不允许省略；作品 work 同样不可省略，搜索 match.field 同批增加 work_title/work_catalog。

扫描判为合辑的发行返回 `artist="群星"`、`album_artist=null`、`artist_refs=[]`、`album_artist_refs=[]`，发行艺人显示纯文字，曲目艺人照常。

## 3. 请求与响应合同

- 列表只返回至少含一个 `present` Track 的 Release；默认 `page=1`、`page_size=50`，
  `page_size` 最大 100；搜索词最多 200 字节，`attention` 只允许 `required`。
- 列表与详情复用同一 Release 摘要投影。封面按 `release_id` 主键一次 `LEFT JOIN`，
  禁止在列表 handler 中逐 Release 查询详情或封面。
- 没有封面关系时必须显式返回 `"artwork": null`，不能省略字段或隐藏 Release。
- 有封面时只返回最长 255 字节的安全 basename `resource_id`、白名单 MIME 和 PostgreSQL
  正整数宽高；不返回图片字节、`content_hash`、`source_type`、受管目录或音乐源路径。
- MIME 只允许 `image/jpeg | image/png | image/gif | image/webp`。资源字节仍通过认证的
  artwork endpoint 返回。

### 发行列表、详情与 evidence 权限

- 发行列表只返回至少含一个 `present` Track 的 Release，支持严格 allowlist 的
  `attention=required`。详情返回有界 Medium/Track、credits、音频/CUE facts 和
  公开字段来历。扫描候选、模型引文及安全相对来源只由管理员
  evidence 端点返回，普通用户必须得到 403。
- 恢复 catalog 时，摘要 `artwork` 仍需严格解码（白名单 MIME、正整数宽高、有界
  basename resource ID），封面只按 `/api/v1/artworks/{resource_id}` 同源鉴权读取。
  选中详情和筛选的 URL 责任见 [状态规范](../frontend/state-management.md)，具体新路由
  形式尚待批准。M1 不恢复演示队列或模拟计时器；未实现的播放动作隐藏或明确禁用，
  不以“演示模式”标记替代真实能力边界。

专辑及艺人页内有序曲表按介质号、内部 sort_position、轨 ID 排列，旧行以 position 排。position 只返回曲号，0 表示未知。平票字段的 evidence 保留候选值及 tied_candidates 原因。

### 曲目显示时长（0036）

发行详情、曲目列表与批量摘要、个人曲目事实的 `duration_seconds` 统一读取 `track_display_durations`，版本总时长与曲目集合统计也使用此来源。
字段名、可空性、JSON 形状和可见性不变；扫描时长未知或与可用解码时长差异超过阈值时给出解码时长，其余保持扫描值。
可用性、CUE 片段与唯一阈值定义见[后台音频分析合同](./audio-analysis-contracts.md#显示时长视图0036)；不在各读取点另算阈值，也不写回 `tracks`。
播放上报门槛的 `LoadTrackDuration` 同源；播放器进度与拖动仍跟浏览器，不据列表时长换算时间轴。

### 封面响应与缓存（F3）

- 200 响应：`Content-Type` 为所返回图片的 MIME，`Cache-Control: private, no-cache`，`ETag` 不带 `size` 时是 `"<resource_id>"`，
  带 `size` 时是 `"<resource_id>-<档位>"`。资源 ID 是内容 SHA-256 加扩展名，同一个 ID 的字节永不改变，所以它本身就是强校验值。
- 处理顺序固定：未登录 `401` → `size` 不是档位本身或重复给出 `400 invalid_size` → `artwork.Lookup` 只查记录并校验存储键（不存在或不安全 `404`）
  → `If-None-Match` 命中则 `304`，同一个 `ETag`、没有响应体、**不读文件** → 读原图或缩略图，返回 `200`。所以未登录时即使 `If-None-Match` 匹配也不是 304，
  不存在的资源即使带着看似匹配的标签也是 404；删除文件之后，带匹配标签的请求仍是 304，没有标签的请求才发现文件不见了（`404`）。
- 304 快路径：`artwork.Store` 在进程内有界地记住 `Lookup` 确认过的资源（约 6 万项），标签匹配且记得时不再查库；会话校验照旧。
  `Discard` 删除封面时删掉对应项，查库期间有删除发生时这次结果不记。
- 缩略图由 `artwork.Store` 生成并缓存，与 Subsonic 共用（见 [Subsonic 合同](./subsonic-endpoints-contracts.md#43-封面-getcoverart)），原图不大于该档时返回原图。
  网页经 `Store.Display` 取图：GIF、带透明的 WebP、EXIF 方向不是正向的 JPEG，以及超出解码预算或解码不了的图仍返回原图，
  因为缩略图不带动画与方向、除 PNG 外不带透明，换成缩略图会与原图看起来不同。
- `If-None-Match` 按 RFC 9110 的弱比较：忽略 `W/` 前缀，逐个比较逗号分隔的标签，`*` 命中任何存在的资源，无法解析的值视为不命中并按
  正常的 `200` 处理。标签不匹配时返回完整响应。
- 存储键只接受字母、数字、点、下划线与连字符，非空、不超过 255 字节、不是 `.` 或 `..`（`artwork.safeStorageKey`）：既不会逃出数据目录，
  也不会破坏作为 `ETag` 写进响应头的引号语法。不满足的记录按“不安全”处理，返回 `404` 而不回显路径。
- 选择 `private, no-cache`：每次显示前带凭据重新验证，退出登录后验证得到 `401`，旧响应不再被使用；未变时代价只是一次查库加一个 304。
  不用 `no-store`（每次整张重新下载），也不用 `max-age`（退出后一段时间内仍可从浏览器缓存直接读到）。依据与局限见
  [运行合同](./core0-runtime-contracts.md)的“HTTP 缓存”。

### 有效值投影（M3）

- 所有读取（列表、详情、搜索、排序、分页、按组读取、代表版本规则、最近播放的曲目位置）的发行来源是视图 `release_effective`
  （常量 `releasesql.ReleaseSource`，别名仍叫 `releases`）：标题、专辑艺人、年份、流派、厂牌、编号、版本说明、条码在有修正时取修正值（设空为空），
  没有修正而有自动值时取自动值（M7 A，见[自动整理合同第 3.1 节](./curation-write-contracts.md#31-自动字段层)），展示艺人 `artist` 跟随专辑艺人的修正与自动值。
  扫描与身份规划读写 `releases` 本表。**没有修正也没有自动值时与扫描值逐项一致。**
- `attention_count` 读取同一发行尚未被有效核对压下的结构化关注条目数。整理中的发行计零；字段、归组、缺失的判定与解决条件见[元数据问题与核对合同](./issue-review-contracts.md)。
  完整规则与视图定义见[受治理操作合同](./governance-contracts.md)第 5 节。
- 不可见的旧版本（没有 present 曲目）仍是列表、详情与按组读取的 `404`；M4 第三项起管理员可经 `GET /api/v1/release-claims` 看到其中留有人工修改的，并把修改认领给可见版本（[认领合同](./claim-contracts.md)）。

### 按组读取（阶段 I，只读）

- **共同参数与错误码**与 `/releases` 相同，组另有独立的 `sort` 白名单：`page`、`page_size`（默认 1/50，最大 100）、`q`（最多 200 字节）、
  `attention=required`，错误码 `invalid_pagination`、`invalid_query`、`invalid_attention`；详情的非 UUID 为
  `400 invalid_id`。响应是 `{items:[组摘要], pagination}`。
- **列表分页**：`/releases`、`/release-groups`、`/tracks` 的 `pagination` 都是 `{page,page_size,total,total_relation,has_more}`。不带 `q` 时 `total` 精确、`total_relation=eq`。
  带 `q` 时最多数到第 1,001 个：不超过 1,000 为精确值与 `eq`，超过为 `total=1000`、`gte`，此时 `total` 是下界，翻页只看 `has_more`（取页多取一行得出）。超过末页返回空 `items`，其余字段照常。
- **可见性**：成员 Release 的可见条件与 `/releases` 相同（至少一条 `present` 曲目）。组至少有一个可见成员才出现；
  `release_count` 只数可见成员；只有不可见成员的组、不存在的组，详情返回 `404 not_found`。
- **代表版本**：管理员指定的默认版本（M4）排在最前，但只在它是这个组的可见成员时生效，否则静默失效、回到自动规则；其余是可见成员中年份最早者
  （没有年份排最后），其次创建最早，最后 ID 最小。规则是常量 `releasesql.ReleaseGroupMemberOrder`，生效与失效的细节见[默认版本合同](./default-version-contracts.md)第 3 节。
  组详情的 `releases` 与版本对比按同一规则排序，最多 100 条，`release_count` 仍是完整数量；`representative` 与 `releases[0]` 相同。
  **没有设定默认版本时，代表版本、顺序与接口样本和 M3 逐项一致。**
- **搜索**：任一可见成员命中 `/releases` 的搜索条件（同一个 SQL 谓词），组即命中；只命中不可见成员的不算。
- **attention**：`attention_count` 是全部可见成员 attention 之和（不可见成员不计）；`attention=required` 取其大于 0 的组，
  与代表版本自己的 `attention_count` 无关。
- **无 q 的排序（以及新搜索未发布时的旧 q 回退）**：省略或 `sort=title` 取代表版本的有效 title、artist 的 `catalog_list_sort_key`（C 顺序）、ID，与 `/releases` 一致；
  `sort=added_at_desc` 取 `added_at DESC, group_id DESC`。空值、未知值、重复 `sort` 参数均为 `400 invalid_sort`。
  `/releases` 不增加此排序能力。新搜索已发布且带 q 时，默认/标题入口按搜索相关性排序；显式 `sort=added_at_desc` 保留加入时间倒序，匹配仍使用完整规范化搜索。
  标题浏览下没有人工归组时每组恰好一个版本，
  此时 `/release-groups` 与 `/releases` 的总数、顺序与代表版本逐项对应，`release_count` 为 1，
  `attention_count` 等于该版本的 `attention_count`。
- **读法**：不带 q、也不带 `attention=required` 时，顺序与 `total` 取自进程内的[浏览缓存](./subsonic-endpoints-contracts.md#411-浏览缓存)，只为页内的组查摘要；目录写入期间最多滞后一个重建周期，
  缓存之后已不可见的组从页内略去。带 q 或 `attention=required` 的列表按当前目录查询。两条读法的排序键必须相同：`releaseGroupOrder` 与 `browseLibrary` 的 `byWebTitle`、`newest` 一起改。
- 摘要投影、封面 `LEFT JOIN` 与搜索谓词复用 `/releases` 的同一批 SQL 常量，不逐组查询。

### 最近新增与扫描新增项（M5 扫描反馈）

- `added_at` 在组摘要、组详情、最近新增与报告当前卡片中均为 RFC 3339 时间，取**当前组内所有可见发行**的最早 `created_at`，
  不是组创建时间或代表版本创建时间；先计算窗口 `MIN`，再筛选搜索，命中较新成员不会改写组加入时间。
- 可见性继续复用 `ReleaseVisiblePredicate`，不额外按 root 是否禁用过滤；默认版本仍只控制代表版本。
  归组、认领、撤销或最早成员不可见可改变加入时间；恢复旧成员采用原创建时间，不当作新加入。
- 最近新增固定 `added_at DESC, group_id DESC LIMIT 8`，取浏览缓存最新顺序的前八组再补摘要；空列表必须是 `[]`，不可见组不返回。
  任何查询参数（包括 sort/limit/page/page_size/q/attention）均为 `400 invalid_query`；认证先于参数检查。
  读取失败为 `503 database_unavailable`，不能假装成空列表。写入期间的滞后同组列表。
- `catalog.NewStore(queryer).ListScanAddedAlbums(ctx, scanID, page, pageSize)` 是 library 管理员报告的公开读取入口。
  返回 `ScanAddedAlbumPage{Items,Total}`；页大小 1–100，页码正数，检查 offset 溢出。
  历史来源是 `scan_added_releases`，按 `added_at DESC, release_id DESC` 分页，total 按历史关联计数，不因当前状态过滤或归组去重。
  `group_id_at_creation/title_at_creation/artist_at_creation` 映射为 DTO 的 `group_id_at_scan/title_at_scan/artist_at_scan`。
  每项同时返回冻结的 `added_at/release_id`；当前发行可见时批量补 `current_group_id` 和 `album`（共用组摘要投影），
  当前发行不可见或已不存在时这两项均为 null，即使它所属组仍有其他可见发行，也不提供误导的播放卡片。
- `governance.NewStore(queryer).LoadClaimHintsBatch(ctx, releaseIDs)` 批量补管理员专属的 `claim_hints: [{id,title}]`。
  最多 100 个输入 ID，非法 UUID 报错，小写去重，空输入不查库；不存在、不可见或无提示的目标返回非 nil 空切片。
  同一条集合 SQL 按目标分区、每个目标最多三条；复用待认领谓词、旧路径集合和最后观察时间排序，路径命中或同目录任一成立即可，
  不受正向推荐五条上限限制。认领后提示消失，撤销后按当前条件恢复；读取故障传回调用方安全 503，不冒充没有提示。
- library 在鉴权之后开启**短、只读 REPEATABLE READ**，报告表、上述两种 Store 共享同一个 Queryer，最后统一提交；
  这些读取入口不另开事务，不读取文件。library 负责扫描状态/报告可用性与最终 DTO 的分页及提示组合，catalog 不读扫描私有状态。

## 4. 校验与错误矩阵

| 条件 | 行为 |
| --- | --- |
| 未认证 | `401 unauthorized` |
| 分页、搜索或 attention 非法 | 对应稳定 `400` 错误码 |
| Release 不存在或仅含 `missing` Track | 详情返回 `404 not_found` |
| ReleaseGroup 不存在，或没有任何可见成员 | 组详情与版本对比返回 `404 not_found` |
| 组详情或版本对比的 ID 不是 UUID | `400 invalid_id` |
| 版本对比的读取失败 | `503 database_unavailable` |
| 组列表 sort 空值、未知或重复 | `400 invalid_sort` |
| 最近新增带任意查询参数 | `400 invalid_query` |
| 最近新增查询或投影失败 | `503 database_unavailable` |
| 组列表的读取失败 | `503 database_unavailable`（查询无法执行）或 `503 database_error`，不回显 SQL |
| 本地（`release_artworks`）与外部（`release_external_artworks`）都没有封面 | 列表与详情返回显式 `artwork: null`；有本地的用本地的，否则用外部的（M7 B2，见[自动整理合同第 3.2 节](./curation-write-contracts.md#32-对应封面和歌词)），`artwork` 对象不带来源 |
| 封面四列完整且合法 | 列表与详情返回相同 artwork 对象 |
| 封面列部分为空，ID 超过 255 字节或含路径分隔符/点目录/控制字符，MIME 或尺寸非法 | fail closed 为既有 `503` 安全错误 envelope；不得回显存储值、SQL 或路径 |
| artwork 资源不存在、记录不安全或文件不可读 | `404 not_found`，不返回主机路径；带 `If-None-Match` 也不是 304（数据库读取错误同样归为 404，既有合同） |
| artwork 未认证 | `401`；即使 `If-None-Match` 匹配也不是 304 |
| artwork 的 `If-None-Match` 命中当前资源 | `304`，同一个 `ETag`，没有响应体，不读文件 |
| artwork 的 `If-None-Match` 不匹配或无法解析 | `200` 完整响应，带当前 `ETag` |

## 5–7. 案例、必需测试与示例

正确/基准/错误案例（第 5 节）、必需测试与断言点（第 6 节）、错误与正确示例（第 7 节）见[Catalog REST 验证与示例](./catalog-rest-verification.md)，节号不变。

## 8. M5 艺人增量

艺人列表/详情/名字/专辑/角色曲目/队列、原署名 refs 与整理期状态见[艺人合同](./artist-contracts.md)。`ArtistRef={artist_id,name,display_name}`；ReleaseSummary 增加 `artist_refs/album_artist_refs`，TrackSummary/ReleaseTrack/ReleaseCredit 增加 `artist_refs`，数组必传、每项最多100；未就绪为 `[]`，旧文本与播放能力不变。

艺人专辑列表支持 `participation=any`、`participation=appears_on` 和 `q`，省略 `participation` 时按专辑艺人筛选。见[艺人专辑读取合同](./artist-rest-contracts.md#rest)。

I1/I2/I4/I6 还包括管理员 merged-sources、成员 POST tracks/summaries 和艺人列表的 album_artist 筛选并集。见[艺人合同](./artist-contracts.md#8-实施裁决-i1--i4管理员恢复来源与成员批量摘要)。
