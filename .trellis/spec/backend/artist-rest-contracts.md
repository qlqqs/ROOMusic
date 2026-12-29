# 艺人合同：接口与治理

> 从[艺人身份、浏览与别名合同（M5 ⑤）](./artist-contracts.md)拆出，章节编号不变。

### REST

所有GET先鉴权与参数校验。`GET /artists`：q≤200字节，initial=A–Z/kana/#，role九项白名单（release_artist、album_artist及下列七种曲目角色），sort=name/album_count，分页1/50、最大100。只列有present参与且未重定向的身份。`role=album_artist`匹配发行级release_artist或album_artist任一；`role=release_artist`仍只匹配本身，DTO同词表。名字按首字母分组、有效名列表键的 C 顺序、ID；专辑数排序不分组。列表键由 catalog_list_sort_key 去标点、折叠变音和大小写、压空白，并把词首英文 The 移到末尾。artist_profiles.list_sort_key 供列表与首字母使用，sort_key 仍供搜索。改名或撤销时刷新两键。首字母采用固定Unicode17 Unihan kMandarin首音表，不扩为拼音搜索。

`ArtistSummary={id,name,initial_group,album_count,track_count,roles,available,image}`，数字为全角色去重可见group/present轨数，role筛选只筛身份。发行级署名的曲目参与取其全部轨。`roles` 由九项角色各做一次 present 存在性判断，非空即 `available=true`，与图片一样始终现读，不能由去重轨集合反推。两项计数的来源按入口分：

| 入口 | 计数来源 |
| --- | --- |
| `GET /artists`、`list_artists`、专辑艺人索引、建议框与搜索页艺人栏、`search3` 艺人栏 | [艺人缓存](./subsonic-endpoints-contracts.md#411-浏览缓存)（`artists_library.go`）；缓存里没有的艺人在同一条摘要语句里现算 |
| `GET /artists/{id}`、`getArtist` | 与各角色计数或专辑列表出自同一份参与明细，写入后立即反映 |
| `LoadArtistSummaries`（收藏、评分列表和治理候选在自己的事务里读取） | `artistCountsCTE` 现算 |

`artistCountsCTE` 是计数口径的唯一定义，缓存用它对全部艺人算一次。它先按身份与来源去重，再按（艺人、发行）合并：发行级参与包含该发行的全部 present 轨，与曲目级计数取较大值就是并集，不物化全部（艺人、曲目）对。

列表的成员、次序、总数和角色、首字母筛选都取自艺人缓存，不在请求里判断全部艺人的可见性。重定向（`artist_overrides`）和 `q` 在请求快照里现查：`q` 按规范键字面包含匹配 `artist_search_names`，有效主名与别名都在其中，走三字或短片段索引。写入期间列表最多滞后一个重建周期，此时已没有 present 参与的艺人从页内略去。

- `GET /artists/{id}`：artist/revision/name_source/names/names_pagination/role_counts/redirect_artist_id；首批20名字；旧重定向ID仍200，保留安全摘要，子路由解析canonical；空身份available=false而不是404。
- `/names` 分页返回 `{id,key_id,name,is_display_name,origin}`。署名行的 `key_id` 是拆分所用的名字键。手动别名行的 `origin="manual"`、`key_id=null`，`id` 是删除接口所用的别名 ID。详情的首批 `names` 采用同一结构。与有效主名文字相等的行标记 `is_display_name=true`。
- `GET /api/v1/artists/{id}/albums` 调用 `ListArtistAlbums`。省略 `participation` 时返回任一可见版本有该艺人有效 `album_artist` 署名的组，响应省略 `roles`。`participation=any` 返回所有角色的 present 参与组，附非空的九项词表 `roles`。`participation=appears_on` 从 `any` 集合排除默认模式的组，沿用 `any` 的 `roles` 和 `credited_release_id`。总数由取页语句的 `count(*) OVER ()` 一并带出，只有越过末页、没有行时才单独计数。
- 三种模式均按组去重，代表版本按全组规则确定。`q` 按组内任一可见版本的有效专辑标题作 ILIKE 字面包含，转义 %/_/~，代表版本、署名版本与排序沿用同一规则。分页默认 50、最大 100。空、未知或重复 `participation` 返回 400 `invalid_artist_participation`，非法或重复 `q` 返回 400 `invalid_query`。
- `/tracks`：track_artist/lyricist/composer/arranger/conductor/performer/producer必填角色，含missing；发行标题、发行ID、碟/轨序、轨ID稳定排序。总数与 `/albums` 一样由取页语句带出，越过末页时才单独计数。
- `/queue`：order=album/random，random要求UUID seed；所有角色轨并集去重，present优先筛选，随机 `md5(seed||':'||track_id)` 全体排序后LIMIT10000，不能先限再随机。完整摘要同快照每1000一批，精确total/missing_total/returned、limit/truncated，格式支持由前端判断。

`ArtistRef={artist_id,name,display_name}`，`name` 与 `display_name` 均为有效主名，每个引用数组按身份保留首次出现的一项。发行的两个艺人字段以 ` / ` 连接对应主名。曲目和角色署名在原文中从长到短匹配姓名并替换，保留连接词，如 `A feat. B`。同一身份的两段原文可以显示为 `X feat. X`，对应链接数组只有一项。有写法匹配不到或曲目艺人来自路径推断时，以 ` / ` 连接主名。空引用数组保留有效字段原文。读取时生效，字段层、核对依据、编辑框与歌词精确匹配沿用各自原有取值。

ReleaseSummary加artist_refs/album_artist_refs，ReleaseTrack/TrackSummary及每条credit加artist_refs，数组必传、最多100。所有共享摘要须在同一SQL/只读快照里判断ready并读取refs；未就绪返回[]，不读半图。`releasesql.ArtistRefsReady`的目标/已发布规范化版本须取`textnorm.Version`，目标/已发布投影版本须取`artistgraph.Version`，不得硬编码协议版本。catalog延迟敏感只读入口复用readWithLocalJITOff，事务后恢复的集成测试不可省。

作词、作曲、编曲、指挥、演奏和制作署名以字段原文定位角色，再将该处 `credit.name` 和 `artist_refs[].name` 换成主名。曲目级引用从同曲目同角色的有效署名取值，发行级引用汇总该发行现存曲目的同角色有效署名。有效姓名必须等于原文，或等于 `metadata.RoleCreditJoins(name, true)` 边界间的连续片段。保留片段内部连接词，例如 `A & B and C` 可匹配 `A & B` 和 `C`，引用按片段在原文中首次匹配的位置排列。原文为 `B, C` 的署名只与对应片段匹配，同轨同角色的另一条署名 `A` 不进入该组引用。发行内同名不同身份分别保留。读取时以同一快照取得原文、就绪状态和有效署名，超过 100 个匹配引用时返回读取错误。

- 管理员 `GET /api/v1/artist-candidates` 支持 `kind=name|same_external|identity`（省略取 `name`），分页默认 50、上限 100。响应含 `items`、`pagination`、`summary={name,same_external,identity}`，三个计数均为待处理数。当前页与计数来自同一只读快照。空、未知或重复类别、非法或重复 `ignored`、新类别搭配 `ignored=true` 返回 400 `invalid_filter`。
- `name` 每项加 `kind="name"`。待处理与已忽略按艺人对分组，每 100 个名字键对一块。已忽略列表按组内最新忽略时间降序，再按证据数降序。已忽略项带 `ignored:{at,operation_id,by}`，取当前分块最近的忽略操作，时间相同取 UUID 升序。`by` 见[待处理合同](./inbox-contracts.md)。已合并的组合隐藏，同组部分忽略可同时出现在两张列表。恢复时向原忽略接口提交 `ignored:false`。
- `same_external` 的每项是 `{kind,key_pairs:[],same_external:{external_id,artists:[ArtistSummary,ArtistSummary],blocked}}`。同一编号下按两个不同的可见规范身份配对，含重定向来源的对应。名字对已有忽略或艺人对已有合并抑制时跳过该对；外部编号、双方 ID 升序分页。只为当前页核对自动合并证据、分开决定、并列署名及范围预算。`blocked` 为 `{code,message}`，码为 `no_strong_evidence`、`manual_structure` 或 `artist_scope_too_large`；目前满足规则时为 null。
- 同一外部艺人复用人工合并和 `POST /artists/{id}/candidate-ignore`。忽略时传当前双方版本号、`other_artist_id`、本项 `external_id`、`key_pairs:[]`、`ignored:true`。执行器在目录锁内重新验证该组合，写入现有 `artist_merge` 艺人对抑制。按该次操作撤销时只移除该操作写入的标记。其他操作已清除标记时无法再撤销。名字候选继续传非空键对。
- `identity` 每项为 `{kind:"identity",key_pairs:[],identity:{...}}`。内层 `kind=resolve_artist_identity` 给出 `exception_id,artist:{id,name},source,external_id,note,citations:[{url,title}]`，选取仍可见的艺人的 open 建议；沿用管理员例外 accept/decline 接口。`kind=verify_artist_credit|verify_artist_merge` 给出 `pending_item_id,state:undetermined|shelved,artists:[{id,name}],release:{id,group_id,title}`。按待定项和当前可见目标读取，按建议创建或待定项更新时间降序、标识降序排列。

### 艺人图片与简介

列表、搜索、收藏、治理候选等返回的 `ArtistSummary` 均有 `image: string | null`，有值时为内容寻址图片资源 ID。使用 `GET /api/v1/artworks/{id}` 读取。详情的 `artist.image` 与顶层 `image.resource` 指向同一张图。

| 详情字段 | 返回值 |
| --- | --- |
| `image` | 缺失时为 null。有图时返回 `{resource, source, source_url, author, license, license_url, citations}`。来源为 `manual`、`fanarttv`、`theaudiodb`、`commons`、`plugin:<id>` 或 `web_search`。 |
| `bio` | 缺失时为 null。有简介时返回 `{text, lang, source, source_url, license, license_url, citations}`。语言为 `zh` 或 `en`。来源为 `manual`、`wikipedia`、`theaudiodb`、`plugin:<id>` 或 `web_search`。 |
| `links` | 固定返回对象 `{musicbrainz, wikidata}`。值分别为艺人 MBID 和 Q 号，缺少对应的来源返回 null。 |

简介先按请求语言选取，家族内没有该语言时回退另一种。图片和同一语言的简介先取家族内的人工资料，再取自动资料。自动资料先按有许可来源、插件、网络搜索降序排列。同级优先取有效身份，再取最近并入方，同一合并时刻按艺人 ID 升序。两种外部对应各自依同样的身份顺序取值。旧 ID 的详情保留自身摘要和 `redirect_artist_id`，资料及对应解析到有效身份。艺人的全部曲目暂时缺失时仍可读取资料。

`citations` 始终是数组。网络搜索资料返回 1 至 5 个 `{url,title}` 网页引用，标题为至多 500 个 UTF-16 码元的纯文本，允许空串。其他来源返回 `[]`。管理员可通过 `GET /api/v1/artists/{id}/web-search` 查看手动查找的 `configured/can_start/can_stop`、队列位置 `queue`、本项用量 `usage` 和待确认候选。单艺人 POST 返回 202，全量队列使用 `/api/v1/admin/curation/artist-web-search`。候选用原有例外 accept/decline 处理，候选引用保留网址并返回空字符串标题，成员请求返回 403。

人工图片的 `source_url`、`author`、`license`、`license_url` 均为 null，人工简介的 `source_url`、`license`、`license_url` 均为 null。自动资料带来源页面链接，署名和许可等可选字段有值时为字符串。拆分艺人时，人工和自动资料以及艺人外部对应都保留在写入时的有效身份上。

### 管理员写入资料与对应

以下接口均以 `/api/v1/artists/{id}/` 为前缀，要求同源管理员会话。四个写接口要求 `Idempotency-Key`，并通过 `expected_revision` 校验有效身份详情的 `revision`。版本变化返回 409 `revision_conflict`。请求的艺人 ID 已被并入时，成功响应的 `artist_id` 为有效身份。四种写入成功返回 HTTP 200 及 `{operation_id, artist_id, revision}`，其中 `revision` 为处理后的人工版本。

| 方法与路径 | 输入 | 用途 |
| --- | --- | --- |
| `PUT image` | multipart 的文本字段 `expected_revision` 为整数，唯一文件字段 `image` 为 JPEG、PNG 或 WebP，最多 16 MiB | 设置或替换人工图片。 |
| `GET bio?lang=zh\|en` | 只取指定语言，按详情的家族排序 | 200 `{"bio":对象或null}`，没有时不回退。语言缺失或无效返回 400 `invalid_input`，成员返回 403，艺人不存在时与详情相同。 |
| `PUT bio` | JSON `{expected_revision, text, lang}`，正文去首尾空白后为 1–4000 个 Unicode 码点，`lang` 为 `zh` 或 `en` | 仅替换指定语言的人工简介，撤销也只恢复该语言的旧快照。 |
| `POST media/reject` | JSON `{expected_revision, field, lang}`，`bio` 必须传 `zh` 或 `en`，`image` 禁止传 `lang`，否则 400 `invalid_input` | 标记该语言当前显示的简介或当前图片不对。回执另带 `layer`，值为 `manual` 或 `auto`。 |
| `POST link-preview` | JSON `{url}`，值为 MusicBrainz 艺人链接、裸 MBID、Wikidata 条目链接或裸 Q 号 | 预览确认所需的条目及名字匹配信息，无需幂等键。 |
| `PUT links` | JSON `{expected_revision, source, external_id}`，`source` 为 `musicbrainz` 或 `wikidata`，`external_id` 为该源条目标识 | 确认该艺人的外部对应。 |

预览成功返回 HTTP 200。对象中的 `source`、`external_id` 和 `name` 为字符串，`description` 为短语或 null，`musicbrainz` 为 MBID 或 null，`wikidata` 为 Q 号或 null，`name_matches` 为布尔值，表示条目名或别名与本地姓名归一化后相同。无效输入返回 400 `invalid_input`，条目不存在返回 404 `not_found`，来源关闭或不可用返回 409 `source_inactive`。

图片文件的格式或尺寸无效返回 400 `invalid_input`，文件超过 16 MiB 或 multipart 请求超过 17 MiB 返回 413 `invalid_input`。

## 4. 治理与错误矩阵

艺人身份操作包括 artist_merge、artist_split、artist_rename、artist_candidate_ignore、artist_alias_add 和 artist_alias_remove；全部接 operations.Run，target_type=artist。双方revision、幂等指纹与scope basis须在CATP后重检；100000轨预算与预览计数均取发行级署名展开全部轨、轨级署名的去重并集（含missing），不能只数非空track_id，改名及其撤销不受此预算限制；重放已有成功回执先于准备态判断。按专辑拆分保存发行快照+既有track覆盖，未来同发行新轨跟随，新入组版本不跟随；restore只恢复当前redirect到本人的旧ID。

- 管理员以 `Idempotency-Key` 请求 `POST /api/v1/artists/{id}/aliases`，正文为 `{expected_revision,name}`。先按 `NormalizeArtistName` 规范输入，与本人或合并来源已有写法相同返回 409 `alias_exists`。其他身份可以有同名别名。
- `DELETE /api/v1/artists/{id}/aliases/{alias_id}` 的正文为 `{expected_revision}`。请求的别名与当前有效主名相同返回 409 `alias_in_use`，别名不属于此身份或 ID 指向文件写法返回 404 `alias_not_found`。
- 增删均在目录锁和艺人行锁内核对版本，成功返回 200 `{operation_id,artist_id,revision,alias_id,name}`，同事务递增艺人版本、刷新搜索并记录 `changes={kind,name}`。工具为 `api_add_artist_alias` 和 `api_remove_artist_alias`。
- `PATCH /api/v1/artists/{id}/name` 沿用 `{expected_revision,mode,name?}`。设定列表外的名字时，在同一个改名操作中添加别名。恢复自动时省略 `name`。响应仍含 `operation_id,artist_id,revision,display_name,name_source`，记录仍使用 `changes={kind:"artist_rename",from:{name,source},to:{name,source}}`。

`operations_artist_targets` 保存主/次艺人目标，GET operations新增artist_id，与release/group取并集再分页。记录显式artist nullable，坏state只使changes=null，不能拖垮整页；旧类型撤销不变。

| 情况 | HTTP/code |
| --- | --- |
| 未登录/普通成员治理 | 401 unauthorized / 403 forbidden |
| 已登录艺人读取、候选、split-preview未ready | 503 artist_catalog_preparing，Retry-After:3 |
| 新治理及艺人收藏写未ready | 409 artist_catalog_not_ready |
| 新显示名空/控制字符/超限 | 400 invalid_artist_name |
| 同ID合并/重定向ID提交 | 409 same_artist / artist_redirected |
| revision / 幂等异义 / scope依据变动 | 409 revision_conflict / idempotency_conflict / artist_scope_changed |
| 超100000轨（改名及其撤销不受此限）、1000名字键、10000显式覆盖 | 409 artist_scope_too_large，整个事务回滚 |
| 无变化/撤销拆分或撤销记录 | 400 no_changes / 409 not_revertible |
| 撤销遇到后续修改或历史状态损坏 / 重复撤销 | 409 revert_conflict / already_reverted |
| 候选`ignored`不是true/false或重复 | 400 invalid_filter |
| 真实依赖失败 | 安全503 database_unavailable，不混淆整理专码 |

### 艺人撤销

`ArtistOperations(g *ArtistGovernance, s ArtistSuppressionWriter)` 注册上述六种操作。合并、改名、增删别名与忽略候选沿用 `POST /api/v1/operations/{id}/revert`。目录就绪即可处理缺失艺人。拆分保持不可撤销，需要时可以重新合并。

- 合并恢复每条名字绑定的原归属和原操作，原来无行的键回到初始路由。按发行或曲目及名字键恢复作用域覆盖，同时恢复来源艺人和被扁平化身份的原重定向及其操作 ID。来源与目标各递增一次版本，在同一事务内刷新署名、艺人资料、搜索名和按原锚点解析的收藏，署名的发行范围见[治理操作的刷新范围](./artist-contracts.md#治理操作的刷新范围)。
- 撤销添加别名时核对写入者与行快照，再删除该行。撤销删除时，原行及同一归属下的同名别名须仍然缺失，恢复其原 ID、归属、写入者与创建时间。两者均受后续生效操作限制。
- 改名撤销时一并移除该操作补建的别名，并恢复原 `display_name` 和 `name_operation_id`，递增版本，只刷新艺人资料。恢复自动名称时显示当前派生名。合并和改名撤销后清除四列意图均空的覆盖行。
- 忽略和恢复提示均可撤销，仅对该操作实际改变的名字键对删除新行或重插带原操作 ID 的忽略行，两位艺人的版本各递增一次。
- 列表与执行器核对写过的意图及写入者，合并还要求目标仍未重定向。按 `operations_artist_targets` 检查全部涉及的身份，只要有按 `(created_at,id)` 排在其后的生效操作就拒绝。排除撤销和已撤销记录。A→B 后又 B→C 时，先撤 B→C 再撤 A→B，两次撤销各自递增版本。
- 撤销记录保存写回前和刷新后重读的快照，两边保留原 `changes` 和原操作类型，按全部涉及艺人可查。来源为 `curation` 的合并撤销在同一事务写 `artist_merge` 标记，目标为两个 ID 中较小者，值为另一位的 `{artist_id,name}`。标记写入失败则全部回滚。

| 必需测试 | 断言 |
| --- | --- |
| `TestPostgreSQLArtistMergeRevertRestoresIntent`、`TestPostgreSQLArtistMergeRevertAfterRescan` | 原有及隐式绑定、发行与曲目作用域、扁平化身份与写入者、署名、主名、搜索名、收藏解析和合并来源逐项恢复；重扫新轨随路由恢复 |
| `TestPostgreSQLArtistMergeRevertChainReverseOrder`、`TestPostgreSQLArtistMergeRevertBlockedByLaterDecision`、`TestPostgreSQLArtistRenameRevertChain`、`TestPostgreSQLArtistCandidateIgnoreRevertMixedPairs` | 倒序撤销、后续决定冲突、原显示名及写入者、仅恢复实际改动的忽略对 |
| `TestPostgreSQLArtistRevertDescribeMatchesExecutor`、`TestPostgreSQLArtistRevertConcurrent`、`TestPostgreSQLArtistRevertCatalogNotReady`、`TestArtistSplitNeverReverts` | 列表和执行一致、并发只生效一次、目录状态和拆分限制 |
| `TestPostgreSQLMigrationRollbackRoundTrip`（0066）、`TestPostgreSQLArtistRevertUsesInsertOrder` | 升级与回退的操作时间默认值；事务开始顺序倒置时仍拦截后续决定 |
| `TestStewardArtistToolRevertibility`、`TestPostgreSQLStewardC6ArtistTools`、`TestPostgreSQLStewardReviewArtistTools`、`TestReviewPolicyRulesMatchSpec` | 管家工具登记、对话审查及艺人证据、操作列表撤销、策略文本同步 |
