# Subsonic 兼容接口合同：各接口

> 从[Subsonic 兼容接口合同](./subsonic-contracts.md)拆出，章节编号不变。

## 4. 协议外壳与接口

- 路由：mux 只注册 `/rest/`，按去掉 `.view` 后缀的接口名分发；GET 与 POST 表单（体积上限 64 KiB）都接受。
- 外壳：`status`、`version="1.16.1"`、`type="roomusic"`、`serverVersion=<构建版本>`、`openSubsonic=true`。
  - XML 命名空间 `http://subsonic.org/restapi`；
  - JSON 顶层 `{"subsonic-response":{...}}`；
  - `f` 为空或 `xml`、`json`，其他值（含 `jsonp`）返回错误 0。
- 已实现接口：

| 接口 | 响应 |
| --- | --- |
| `ping` | 空外壳 |
| `getLicense` | `license{valid=true}` |
| `getOpenSubsonicExtensions` | 只列已实现的扩展，都是 v1：`formPost`、`songLyrics`、`transcodeOffset`、`indexBasedQueue`、`apiKeyAuthentication` |
| `getMusicFolders` | 一个虚拟文件夹 `id=1`、`name="ROOMusic"` |
| `getUser` | 只能查本人；`streamRole`、`downloadRole`、`jukeboxRole` 为 true，`folder=[1]` |
| `setRating` | `id` 是曲目、专辑组或艺人（`personal.SetRatingByID` 判断类型）；`rating=0` 清除，1–5 设置。缺参数或非整数 → 10，整数越界 → 0，ID 不存在 → 70，失败都不写入。与网页端评分是同一份数据，见[评分合同](./rating-contracts.md) |

### 4.1 浏览与搜索

专辑的 `name`、`sortName` 和歌曲的 `album` 使用所属发行摘要的 `album_title`。按专辑名称排序时使用代表发行的同一显示名。

专辑的 `artist`、`displayArtist` 与歌曲的 `displayAlbumArtist` 共用代表发行摘要文字，有链接时各艺人的有效主名按身份去重后以 ` / ` 连接，按专辑艺人字段的有效值回退。歌曲的 `artist`、`displayArtist` 取曲目摘要中的主名显示串，保留可匹配的原连接词；`artists[]` 与 `albumArtists[]` 也使用有效主名。歌词精确匹配仍使用此前的曲目字段文字，路径推断使用原有的主名匹配。

ID 直接用 ROOMusic 的 UUID：歌曲是曲目 ID，专辑是专辑组 ID，艺人是艺人 ID。歌曲的 `parent` 与 `albumId` 都是专辑组 ID。`coverArt` 是 `al-<组 ID>` 或 `ar-<艺人 ID>`，歌单是 `pl-<歌单 ID>`。不可用（全部曲目缺失）的专辑不出现在任何列表里。

| 接口 | 读取 | 要点 |
| --- | --- | --- |
| `getArtists` | `catalog.BrowseArtists` | 只列专辑艺人，按网页端艺人列表的首字母分组（`InitialGroup`）；目录部分取自[浏览缓存](#411-浏览缓存)，本人的评分与收藏每次经 `personal.ArtistStates` 一次读出、按 ID 对齐；艺人投影重建中返回空索引 |
| `getArtist` | `BrowseArtistAlbums` | 该艺人作为专辑艺人的可用专辑 |
| `getAlbum` | `BrowseAlbumTracks` | 默认版本的全部碟，按（碟、序号）排序；只有碟有标题时给 `discTitles` |
| `getSong` | `LoadBrowseTracks` | 缺失曲目 → 70 |
| `getAlbumList2` | 见下表 | `size` 默认 10、上限 500；`offset` 只计可用专辑 |
| `search3` | `BrowseSearch` | `query` 必填，`""` 与空串都表示全部；三栏各自 `*Count`（默认 20、上限 500）和 `*Offset`。沿用网页端搜索的规范化、别名与 legacy 匹配。带词时专辑栏与歌曲栏只认各组当前可见代表版本本身的命中，其他版本的命中不算；与网页搜索一样逐层取页，只算到 `offset+count`，同一等级内按规范化标题、ID 排，见[搜索合同](./search-contracts.md#已实装的查询策略内部细节)。投影重建期间（legacy）整体排序，同级按 `lower(标题)`。艺人投影未就绪时艺人栏为空，不报错。空查询的专辑栏与歌曲栏按偏移切浏览缓存里的顺序，不在数据库里翻页 |
| `getRandomSongs` | `RandomTracks` | `size`、`genre`、`fromYear`、`toYear`；只取在场曲目 |
| `getSimilarSongs` | `similar.Service.Query`、`LoadBrowseTracks` | 起点为歌曲、专辑组或艺人 UUID。 `count` 默认 50、上限 500，歌曲起点从结果排除。响应 `similarSongs.song` |
| `getSimilarSongs2` | 同上 | 起点为艺人 UUID，数量同上，响应 `similarSongs2.song`。两个接口在起点待分析、分析不可用或找不到起点时均返回空歌曲列表，待分析时提升起点曲目优先级。见[声音相似曲目合同](./sonic-similarity-contracts.md) |
| `getGenres` | `ListGenres` | 专辑数与歌曲数按有效流派统计 |
| `getArtistInfo2`、`getAlbumInfo2` | 艺人简介与 MusicBrainz ID、专辑 MusicBrainz ID 与介绍 `notes` | 没有资料时返回空对象，不报错。认证后按账号 `users.locale` 选择简介和介绍，NULL 取中文，缺失回退另一语言。`getAlbumInfo`/`getAlbumInfo2` 收到组 id，`notes` 依次按语言、组内可见版本的代表顺序、来源等级选一份。其他版本的首选语言优先于代表版本的另一语言。XML 与 JSON 都用纯文本 `notes` |

| `getAlbumList2 type` | 顺序 |
| --- | --- |
| `alphabeticalByName` / `alphabeticalByArtist` | 标题排序键 / 有效专辑艺人排序键 |
| `newest` | 加入时间新到旧 |
| `random` | 每次请求取新种子，同一请求内稳定 |
| `byYear` | `fromYear`、`toYear` 必填，`fromYear>toYear` 时倒序 |
| `byGenre` | `genre` 必填，按代表版本的流派过滤 |
| `starred` | 收藏时间新到旧（`personal`） |
| `recent` / `frequent` | 最近播放 / 播放次数（`listening.AlbumIDs`）。`recent` 沿 `play_history_user_recent_idx(user_id,played_at DESC,id DESC)` 每批 500 条倒序读取，组首次出现时的时间即组内最后播放时间，凑够 offset+size 个组并读完同一时刻的记录即停；`frequent` 读汇总表 `play_history_track_stats` 的每首次数与最后播放时间，连到组聚合，排序与分页在库内完成（2026-12-29，迁移 0200）；`recent` 的读法见迁移 0193（2026-12-20） |
| `highest` | `personal.HighestRatedAlbums`：评分降序，同分按评分时间新到旧，再按组 ID；按批读取，不可用专辑不占位置 |
| 其他值或缺 `type` | 10 |

#### 4.1.1 浏览缓存

`catalog.Store` 在进程内缓存全库的浏览顺序（`browse_library.go`）、艺人计数与顺序（`artists_library.go`）和专辑艺人索引（`browse_artists.go`），网页专辑页、最近新增和管家的 `list_albums` 共用同一份（`app` 只建一个带缓存的 `Store`）。

- **内容**：每组代表版本的 ID、加入时间、年份和在场曲目，以及标题、最新、艺人、年份、流派各种顺序和流派计数。UUID 存 16 字节，曲目 ID 全库只存一份，各顺序只存下标，发布后只读。
- **艺人缓存**：每位有在场曲目的艺人的专辑数、曲目数、在场角色（按位）和首字母，以及默认、专辑数两种顺序，每位约 40 字节。艺人列表、`search3` 空查询的艺人栏和专辑艺人索引从它取成员与次序，建议框和搜索页艺人栏只取计数。
  只放 `catalog` 覆盖的内容；重定向属于 `indexes`，由请求在自己的快照里排除，收藏、评分和操作记录不会触发重算。
  只取计数的读取遇到首次构建超过 1 秒时改为现算页内艺人，不等构建完成。
- **版本**：浏览顺序和艺人缓存按 `catalog_read_versions.catalog`。艺人索引按“所用艺人缓存的 `catalog` 修订号 + `indexes`”，艺人缓存是最新时等于 `ArtistIndexRevision`；艺人缓存落后时索引也报告落后的修订号，缓存更新后随之重建。
- **重建**（`platform/revisioncache`，参数在 `browse_cache.go`）：修订号落后时在后台重建，同一时刻只有一次，另开只读快照。两次重建至少间隔 250 毫秒，也不少于上次耗时的两倍，间隔内的触发排到间隔结束时执行。
  请求从进入起总共最多等 1 秒：等到的重建若开始于这次写入之前，会再排一次接着等；按排定时间加上次耗时估计赶不上，就立即返回当前缓存。因此小曲库写入后立即读取能拿到新数据，只有重建较慢的大曲库才会用旧缓存。
  重建失败记 Warn `event=catalog_browse_cache_rebuild_failed`，保留旧缓存，间隔后由仍在等待或之后到达的请求重试；停机时取消。首次构建由同时到达的请求共用，失败返回给这些请求。
- **滞后**：目录写入期间列表的成员、顺序和总数最多滞后一个重建周期；条目摘要、评分和收藏始终现读，缓存之后已不可见的专辑和曲目略去。小曲库的测试写入后可以直接读取。
- **连接**：先取缓存、再打开请求自己的只读快照。占着连接等重建，会在并发请求占满连接池时让重建拿不到连接。
- **整库计数**：概览统计（`Store.CatalogStats`，按 `catalog+indexes`）与在场曲目数（`Store.PresentTrackCount`，按 `catalog`，扫描状态和网页歌曲页不带筛选词的总数共用）各占一份缓存，等待上限、重建间隔与失败处理同上。大曲库写入期间返回的数字最多滞后一个重建周期。
- **同步曲目顺序**：`search3` 空查询的歌曲先列有搜索投影的（`search_title` 的 C 顺序、曲目 ID），再列没有投影的（曲目 ID）。每代缓存首次用到时生成；上一代用过的，重建时一并生成。同一代内各页一致，换代后接着翻的页可能与之前重叠或遗漏，由客户端下次同步补齐。

### 4.2 本人评分

除 `getArtists`、`getIndexes` 外，同一响应里的歌曲、专辑、艺人共用一次 `personal.LookupRatings`，按 ID 取回结果（它会去重并统一小写，不能按位置对齐），超过上限时分批（曲目 `personal.TrackLimit`，专辑、艺人各 1,000）。艺人按解析后的锚点取最新评分，规则见[评分合同](./rating-contracts.md)。`search3` 读评分时遇到艺人投影重建（`ErrArtistCatalogPreparing`），只给专辑和歌曲带评分，艺人栏返回空。

### 4.3 封面 `getCoverArt`

- `id` 按前缀找资源：`al-` 专辑封面；`ar-` 艺人图，没有时回退到该艺人一张专辑的封面；`pl-` 本人歌单前四个不同的组（按条目顺序，只看在场曲目）里第一张封面，经 `personal.PlaylistCover` 按窗口读取，找到即停，不算歌单统计。找不到 → 70，客户端显示自己的占位图。
- `size` 归到五档：0（原图，不缩放）、64、128、256、512、1024（大于 512 一律 1024）。
- 缩放用 `golang.org/x/image/draw` 的 CatmullRom。输出 JPEG（质量 85），原图是带透明的 PNG 时输出 PNG。能读 JPEG、PNG、GIF、WebP。
- 解码与缩放走 `platform/imagefit.Decode`：原图像素总数超过 4096×4096 时直接失败，不解码；全进程按像素数分配名额，规则见[运行合同](./core0-runtime-contracts.md#图片解码名额)，等待名额时请求取消立即返回。
- 分档、生成与缓存在 `catalog/artwork`（`Store.Thumbnail`），与网页封面接口共用：同一数据目录在进程内只有一个 `Store`，同一键并发只缩放一次（singleflight），发起的请求中途取消时其余等待者重新生成。
- 缓存在 `<数据目录>/cache/subsonic-art/<资源 ID 前两位>/<资源 ID>-<档位>.jpg|png`，先写临时文件再改名。资源 ID 由内容寻址，内容变了键就变，缓存不需要失效。
- 清理：`Store.Discard` 删原图时一并删掉各档缩略图。`Store.RunThumbnailSweep` 随目录后台维护运行，每天检查、每周清扫一次（上次完成时间是缓存目录里 `.swept` 的修改时间），删除原图已不存在的缩略图、崩溃留下的临时文件和根下旧的平铺文件；只看文件系统，不查库，停机时中断、下次重来。
- 响应头：`ETag` 是 `<资源ID>-<档位>`，命中 `If-None-Match` 返回 304；`Cache-Control: private, max-age=31536000, immutable`。

### 4.4 点唱机 `jukeboxControl`

目标播放区：`subsonic_jukebox_settings` 里选过、且仍属本人的播放区；否则取本人可见播放区里 `last_played_at` 最近的（编组成员自己的播放区不参加）；都没有时返回错误 0“没有可控制的播放区”。所有写操作经 `zones.Service`，与网页端 HTTP 处理器同一组命令，网页端经事件流实时看到。

| `action` | 播放区操作 |
| --- | --- |
| `get` / `status` | 读状态；`get` 另带 `jukeboxPlaylist.entry[]`（歌曲，经 `ratedEntities`；重复曲目各占一位，扫描后缺失的曲目用队列里已有的摘要，下标与网页队列一致） |
| `set` | `replace_queue`（空 `id` 列表时 `clear_queue`），暂停在第一首 |
| `add` | `enqueue` |
| `clear` / `remove index` | `clear_queue` / 下标换算成 `entry_id` 后 `remove_entry` |
| `skip index offset` | `play_entry` 加 `StartPositionSeconds`；省略 `offset` 时从 0 |
| `start` / `stop` | `play` / `pause` |
| `shuffle` | `shuffle_queue` |
| `setGain gain` | 0–1；编组时 `SetGroupVolume`（保留组内比例），否则 `SetVolume`（保留静音状态） |

- 状态字段：`currentIndex`（没有当前项为 -1）、`playing`（播放意图，加载与缓冲中也是 true）、`gain`、`position`（只在实际 `playing` 时按服务端时钟外推，没有当前项为 0）。
- 下标换算：先读队列，按队列版本核对顺序。写入带 `ExpectedRevision`，冲突时重读、重新换算，再写一次；仍冲突返回 0，不留部分写入。
- 局域网设备的认领沿用 `devices` 的规则：本人要有有效的网页会话（浏览器可以关着）。

### 4.5 收藏、歌单与歌词

浏览、歌单、点唱机输出的实体都经 `ratedEntities`：同一次只读事务里批量读评分和收藏时间（`LookupBrowseState`），填进 `PersonalState{Rating, StarredAt}`，输出 `userRating` 与 `starred`。`getStarred2` 的评分和收藏时间随收藏一起读出，两者共用 `appendRated` 的映射。

| 接口 | 映射 | 要点 |
| --- | --- | --- |
| `star` / `unstar` | `personal.SetFavorites` | `id`、`albumId`、`artistId` 都可重复，至少给一个（否则 10）。先校验全部 ID，有一个不存在整体 70、不写入。整批在一个事务里，实际有变化时收藏 revision 只加一次；重复 star 保留原收藏时间。艺人按收藏的锚点规则：star 保留第一条等价请求的锚点，unstar 去掉本人的全部等价锚点 |
| `getStarred2` | `personal.FavoriteCollection` | 一个只读快照读出三种收藏的全部条目和评分，目录摘要每批 1,000 条，不分页、不计数。次序与网页端“收藏”一致：保留不可用的专辑、艺人与缺失曲目；不可用专辑的 `name`、`sortName` 是收藏时保存的标题，标题为空时与网页端用同一句占位文字；艺人的收藏时间取等价锚点里最新的 |
| `getPlaylists` | `personal.AllPlaylists` | 一个只读快照读出全部歌单，时长每批 200 个歌单聚合一次，不读封面组摘要，次序同网页端列表。只列本人的；`username` 是别人时 50 |
| `getPlaylist` | `PlaylistTracks`、`personal.LoadBrowseTracks` | 已缺失的曲目只输出安全摘要，不带文件信息；别人的或不存在 70；`coverArt` 为 `pl-<歌单 ID>` |
| `createPlaylist` | `Execute` | 没有 `playlistId`：新建，每个请求一个新的随机幂等键（协议没有幂等语义，同名同曲目再建是另一个歌单）。有 `playlistId`：读出当前歌单后 `replace_items` 整体替换 |
| `updatePlaylist` | `Execute` | `name` 改名，`songIndexToRemove`（按原顺序的零基下标）删除后再追加 `songIdToAdd`；改名与曲目变化合为一次 revision。`public`、`comment` 接受但忽略，歌单始终私有 |
| `deletePlaylist` | `Execute` | 读取 `id`，缺失或为空返回 10，UUID 非法、别人的或不存在返回 70，系统歌单返回 50 |
| `getLyricsBySongId` | `catalog.LoadTrackLyrics` | 返回 `lyricsList.structuredLyrics[]`：`lang`（`[lang:]`/`[la:]` 标签，没有时 `und`）、`synced`、`line[{start?, value}]`；纯文本行省略 `start`，同步首行的 0 毫秒保留；没有歌词时空列表 |
| `getLyrics` | `catalog.MatchTrackForLyrics` | 按现有曲目搜索的顺序取标题与艺人规范化后完全一致的第一首，返回可显示行用换行连接的纯文本；匹配不上返回空 `lyrics`。先只查搜索的原值相同、去标点相同两层（`searchPlan.exactTiers`，走 md5 索引，匹配全部字段，等级与次序同完整搜索），没有结果再查完整的包含匹配；标题的搜索键不含标点时，同名曲目必在前两层，不再退回。给了标题时，SQL 先按去掉空格的 `search_title` 筛掉不可能同名的曲目 |

歌单写入一律“读当前歌单 → 在内存里算出新曲目列表 → 带 revision 的命令”，修改类请求的幂等键由用户 ID 加命令内容（含 revision）算出。`revision_conflict` 时重读、重算一次，仍冲突返回 0，不留部分写入。

`getPlaylists` 和 `getPlaylist` 的每日推荐歌单带 `readonly=true` 与 `validUntil`（下一个实例本地午夜，RFC 3339，含时区偏移）。JSON 使用同名字段，XML 使用歌单元素属性，普通歌单省略两项。系统歌单按账号语言显示“每日推荐”或“Daily Mix”，无账号语言时用中文。`createPlaylist` 和 `updatePlaylist` 的有效请求若带系统歌单的 `playlistId`，返回协议错误 50（`Forbidden`）。见[每日推荐与 AI 歌单合同](./recommendation-contracts.md)。

### 4.6 播放流与听歌记录

- **客户端设备**：鉴权成功后，`/rest/` 的每个请求都按（用户、客户端名 `c`）登记或取回一台 `subsonic` 设备（`zones.EnsureClientDevice`，规则见 `playback-zone-contracts.md`），把它的播放区放进请求上下文。`stream` 用它的设置，并刷新 `last_seen_at`。

`stream`、`download` 的每个请求（含每个 Range 分段）用 `catalog.PresentTrackAudio` 判断曲目是否在场、能否直发，不读曲目摘要；在场条件与 `LoadTrackSummaries` 共用同一处定义。

`stream` 按顺序取第一个满足的情况：

| 情况 | 输出 |
| --- | --- |
| `format=raw` | 原文件（`playback.OpenSource`）；CUE 分轨用关闭全部处理的设置渲染成 FLAC |
| 直发：设备没有任何处理（`render.HasProcessing` 为假）、源是 FLAC/MP3/AAC(M4A)/Ogg Vorbis/Opus/WAV 且不是 CUE、没有 `timeOffset`、`format` 为空或与源相同、`maxBitRate` 为空或不低于源码率 | 原文件，`http.ServeContent`：支持 Range，强 ETag 用内容指纹；读取经 `playback.LifecycleReader`，应用停机后不再交付字节，HTTP 关停不必等满期限 |
| 其余 | `RenderTrack`：`format` 取 `mp3`/`opus`/`aac`/`flac`；没给时有 `maxBitRate` 或设备音质为有损用 Opus，否则 FLAC。`timeOffset` 秒数作起点。响应带实际 MIME、`Accept-Ranges: none`，先刷出响应头再分块写出 |

- `download`：始终原文件；CUE 分轨同 `format=raw`。
- 两者都发 `Cache-Control: private, no-store`、`X-Content-Type-Options: nosniff`。`estimateContentLength` 忽略。
- 错误：曲目缺失或目录停用 70；`format` 不认识 10；渲染名额用尽 0“服务器忙”（不排队，在写响应头之前返回）；渲染途中客户端断开时中止响应。
- `scrobble`：`submission=true`（默认）经 `listening.RecordTrackAt` 计入听歌记录，播放时长取目录里的曲目时长，客户端给的 `time`（毫秒）作播放时间；幂等键为用户、曲目与 `time` 字符串的 SHA-256，按 UUIDv8 写入，没给 `time` 时按服务器整秒算。重复或并发提交只记一次。`submission=false` 只更新“正在播放”。
- `getNowPlaying`：“正在播放”只存在进程内，按用户覆盖，10 分钟后过期，所有用户都能看到；歌曲经 `ratedEntities`，带请求者本人的评分与收藏。

### 4.7 播放队列、旧版与按文件夹浏览、流派与扫描

| 接口 | 合同 |
| --- | --- |
| `savePlayQueue`、`savePlayQueueByIndex` | 写进调用方 `c` 对应设备的播放区。每项一个 `id`，空值忽略；非空队列必须给 `current`（在列表内）或从 0 开始的 `currentIndex`。下标越界、清空时仍给下标返回 10。`position` 单位毫秒，省略或为空时为 0。没有 `id` 时清空这台客户端的队列。曲目序列与已存的相同时不替换队列（条目 ID 不变），只更新当前项、位置和保存时间。只记状态，播放留在客户端。 |
| `getPlayQueue`、`getPlayQueueByIndex` | `zones.LatestQueue` 在本人所有设备（网页、手机、其他客户端）的非空队列里，按位置保存时间和最近播放时间取最新的一个。返回 `playQueue` 或 `playQueueByIndex`：`username`、`changedBy`（设备名）、`changed`、毫秒 `position`、有序 `entry`；ByIndex 用下标，可区分重复曲目。没有队列时返回空的 `playQueue`，没有当前项。 |
| `getIndexes`、`getMusicDirectory` | 虚拟文件夹 1。根索引按艺人首字母分组，带 `ignoredArticles` 与毫秒 `lastModified`，`ifModifiedSince` 命中时返回空成功外壳。`lastModified` 只在可见内容（含本人评分与收藏）变化时推进：目录部分的摘要每份艺人索引只算一次，再加上本人有状态的艺人；记下的是所返回索引自己的修订号，返回过旧索引的客户端下次仍会重新比对。艺人目录的子项是专辑（`isDir=true`、`title`、`parent`）；专辑目录的子项是歌曲，`parent` 为专辑组 ID。ID 与 ID3 接口互通，可直接用于 `stream`、`star`、`getAlbum`。 |
| `getStarred`、`getAlbumList`、`search2` | 复用 ID3 版的查询与分页，外层换成 `starred`、`albumList`、`searchResult2`，专辑按目录子项输出。`star`/`unstar` 的 `id` 可以是曲目、专辑组或艺人的 UUID。 |
| `getArtistInfo`、`getAlbumInfo` | 外层 `artistInfo`、`albumInfo`。前者接受艺人、专辑、曲目 ID，后者接受专辑或曲目 ID，换算到对应实体后与 ID3 版一致。 |
| `getSongsByGenre` | 必填 `genre`；`count` 默认 10、上限 500，`offset` 默认 0，`musicFolderId` 只认 1。按代表发行的流派选在场曲目，顺序稳定；先用浏览缓存的曲目数算出这一页落在哪几个发行，只查这几个发行的曲序。返回 `songsByGenre.song`。 |
| `getScanStatus`、`startScan` | `scanStatus.scanning` 表示是否在扫描，`count` 是在场曲目数，取自[浏览缓存](#411-浏览缓存)的计数；正在扫描时修订号一直变，另经 `shortcache` 合并成每 5 秒至多取一次。所有成员可读；只有管理员能触发，与网页端“扫描”是同一个手动增量扫描，正在扫描时返回当前状态；普通成员 50。 |

协议依据：[indexBasedQueue](https://opensubsonic.netlify.app/docs/extensions/indexbasedqueue/)、[savePlayQueueByIndex](https://opensubsonic.netlify.app/docs/endpoints/saveplayqueuebyindex/)。
