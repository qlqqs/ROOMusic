# 浏览缓存后台重建

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。

## 目标

20 万张专辑时，扫描和自动整理进行中，Subsonic 客户端全库同步、网页专辑页和首页“最近新增”不再每个请求等几秒到几十秒；全库同步的总成本与曲目数成线性而不是平方。

## 现状（快照 0197dae7，路径省略 `backend/internal/`）

- `catalog/browse_library.go:41-129` `browseLibrary`：`catalog` 修订号一变，就在持有 `cache.mu` 的请求里整份重建（20 万代表版本、每个一次艺人 `LATERAL` 与曲目 `array_agg`，Go 端解析 240 万个 UUID 字符串），估 5–20 s、约 0.28 GB，新旧两份并存；其他请求排队。扫描、整理、检索投影实时更新期间修订号几乎每秒推进，几乎每个请求都重建。调用方：`browse_albums.go:71-77,152-160`、`browse_tracks.go:27-52`、`browse_search.go:120-126`。
- `catalog/browse_search.go:120-156` `syncSongIDs`/`trackIDsByTitle`：`search3` 空查询按 `LIMIT/OFFSET` 翻 240 万首（4800 页，第 k 页走约 500k 行，每行一次 `OFFSET 0` 强制逐行的 `EXISTS`），每页还把 20 万个代表版本 UUID 作为数组参数传入；末页约 10 s，全程数小时。
- `catalog/browse_artists.go:11-70`、`artists_reads.go:121-133`、`artists_summary_sql.go:7-36`：`getArtists`/`getIndexes` 每次为约 5 万专辑艺人现算计数、角色和图片，无缓存，估 15–60 s；`subsonic/httpapi/browse.go:96-117`、`legacy.go:24-77` 调用。
- `catalog/browse_tracks.go:27-42` `SongsByGenre`：把一个流派的全部代表版本作为数组传入，经 `track_effective` 展开全部曲目后再 `LIMIT/OFFSET`；大流派每页展开几十万首。
- `catalog/search_lists.go:54-57` → `groups.go:58-119` `listReleaseGroupsLegacy`：网页专辑页不带筛选词时每页对 20 万组重算代表版本、排序键和总数（第 1 页与第 3000 页同价），估 3–6 s。
- `catalog/recent_additions.go:26-44` `ListRecentlyAddedReleaseGroups`：首页“最近新增”对全部发行做窗口计算后取 8 个，估 2–3 s。

## 要求

### R1 浏览缓存后台重建

- 已有缓存且修订号落后时：触发后台单飞重建（不持请求的锁、不用请求的事务，用根 `Store` 的连接池另开只读快照）；请求进入时定一个 1 s 的截止时间，排定的重建按上次耗时估计能在截止前完成就等它（完成后仍落后会再等一轮，直到截止），估计赶不上就立即用旧缓存返回。
- 没有缓存（进程启动后首次）时同步构建，同时到达的请求共用一次构建。
- 两次重建的间隔至少 max(250 ms, 上次重建耗时的 2 倍)；重建失败记告警、保留旧缓存，间隔后重试。
- 重建不超出应用生命周期（停机时取消）。

### R2 缓存紧凑存放

- 曲目 ID、代表版本 ID 不再存成字符串切片：例如全部曲目放一个共享的 16 字节数组，各发行只记区间；对外接口边界再转字符串。240 万首时缓存目标约 60 MB 以内（现约 0.28 GB）。
- 现有各种排序（标题、最新、艺人、年份、流派、随机）结果不变。

### R3 search3 空查询从缓存取

- 缓存按需（同一缓存代次内首次用到时）生成“同步曲目顺序”：与现 `trackIDsByTitle` 相同的顺序——有投影的代表版本在场曲目按 `left(search_title,128) COLLATE "C"`、`search_title COLLATE "C"`、`subject_id`，其后接没有投影的按曲目 ID。
- `syncSongIDs` 直接按偏移切片，不再查数据库翻页，不再传 20 万元素数组。
- 带词搜索（`browseSearchIDs`）不在本任务范围。

### R4 getArtists / getIndexes 缓存

- 不含个人状态的 `[]BrowseArtist` 按 `ArtistIndexRevision` 缓存，沿用 R1 的后台重建与等待规则。
- 个人状态（收藏、评分）按用户一次读出该用户全部艺人收藏和评分（各有 1 万上限），在内存里按 ID 对齐，不再按 50 个一批开事务。
- `getIndexes` 的摘要只在缓存重建时计算一次。

### R5 按流派取歌不展开整个流派

- 用缓存里各代表版本的在场曲目数算出请求窗口 `[offset, offset+limit)` 覆盖哪几个发行，只对这些发行执行现有的有序查询（`m.position,m.id,COALESCE(t.sort_position,t.position),t.id`），在本地截取。结果与现在一致。

### R6 网页专辑页与最近新增改用缓存

- `ListReleaseGroups` 不带筛选词、不带 `attention=required` 时：从缓存取顺序与总数，页内 48 个组再用现有的组摘要读法补齐。顺序必须与 `releaseGroupOrder` 一致——标题排序为（`catalog_list_sort_key(代表版本 title)`、`catalog_list_sort_key(代表版本 artist)`、代表版本 ID）按字节比较；加入时间排序为（`added_at` 降序、组 ID 降序）。缓存重建时一并取出这两个排序键（与 Subsonic 用的 `AlbumTitleProjection`、艺人档案排序键不是同一个，另存，不改 Subsonic 的顺序）。
- `ListRecentlyAddedReleaseGroups`：取缓存“最新”顺序的前 8 个组，再补摘要。
- `attention=required` 和带筛选词的列表照旧走 SQL。

## 主代理决定

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| B-A1 | 父任务 A4 的滞后规则扩展到网页专辑页与“最近新增”：写入期间最多滞后一个重建周期；请求最多等 1 s，小曲库几乎总能等到新缓存 | 与 Subsonic 共用同一份缓存才能去掉每页整库重算；小曲库重建只要几十毫秒，用户感受不到滞后；20 万张时滞后十几秒，换来每页从数秒降到毫秒 |
| B-A2 | search3 空查询的顺序按缓存代次固定：同一代次内各页一致，缓存换代后接着翻的页可能与旧代次有重叠或遗漏 | 现在按偏移翻页在并发写入时同样会有重叠或遗漏；客户端同步本来就按“下次再同步”收敛 |
| B-A3 | 重建间隔下限由 1 s 改为 250 ms，等待改为“请求截止时间内赶得上就等，完成后仍落后再等一轮”（审阅时改定） | 原规则的间隔下限与等待上限都是 1 s，刚重建完就写库再读时排定的重建必然落在等待期外，小曲库也会拿到旧数据（`TestPostgreSQLSubsonicIndexesIfModifiedSince` 因此失败）；改后小曲库写后立即读最多等约 250 ms 拿到新数据，只有重建耗时超过约 330 ms 的大曲库才可能用旧缓存 |
| B-A4 | 紧凑存放实测每首 23.2 字节，加同步顺序 27.2 字节；240 万首约 56 MB、带同步顺序约 65 MB，略超 60 MB 的目标，接受 | 再压要把曲目事实拆成更多列式数组，读路径变复杂；超出部分只在有客户端用 search3 同步时出现 |

## 验收

- 单测：后台重建——已有缓存时请求不持锁等待超过 1 s；修订号未变不重建；间隔下限生效；重建失败保留旧缓存；同时到达的首次请求只构建一次。
- 单测：紧凑存放后各排序（标题、最新、艺人、年份、流派、随机同种子）与改前输出逐项一致的对照用例。
- 集成：`search3` 空查询多页拼接与改前 SQL 的结果一致（含没有投影的尾部）；`getSongsByGenre` 跨发行边界的窗口与改前一致；网页专辑页两种排序、翻页、总数与 `listReleaseGroupsLegacy` 一致（含同名专辑打平）；“最近新增”与改前一致；`getArtists`/`getIndexes` 与改前一致，个人状态正确。
- 现有用例：`TestSubsonicBrowseScale` 与 `backend/internal/app` 下 Subsonic、目录列表相关用例通过。
- 规范：`subsonic-endpoints-contracts.md`、`subsonic-contracts.md` 里浏览缓存的描述；`catalog-rest-contracts.md` 里专辑列表与最近新增的读法说明。

## 不做

- 不改带筛选词的专辑、歌曲搜索与计数（归 search-counts 子任务）。
- 不改网页艺人列表与艺人专辑数排序（归 artist-counts 子任务）。
- 不改 `/api/v1/releases` 无筛选词列表（前端未调用）。

## 规划决定

- 路线：父任务 D7，用户授权主代理自定。选定者：主代理。
- 选定结果：按 R1–R6 实施；B-A1、B-A2 接受缓存滞后。
- 理由：同一份缓存同时解决 Subsonic 同步与网页专辑页的整库重算，结果只在写入期间短暂滞后。
