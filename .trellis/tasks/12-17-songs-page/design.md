# 歌曲页技术设计

## 边界

| 层 | 负责 | 位置 |
| --- | --- | --- |
| 后端存储 | 全库 present 曲目的候选集、三种排序、分页、队列 | `backend/internal/catalog/library_tracks.go`（新） |
| 后端 HTTP | 参数校验、鉴权、错误码 | `backend/internal/catalog/httpapi/library_tracks.go`（新），路由在 `handlers.go` 注册 |
| 契约 | 样本、前端契约测试、路由表、管家路由清单 | `internal/app/testdata/api-samples`、`frontend/src/test/api-contract.test.ts`、`internal/app/routes_test.go`、`internal/steward/apitools/routes.json` |
| 前端数据 | 接口、解码、查询 hook、地址参数 | `frontend/src/features/catalog/`（`song-search.ts`、`api/`、`hooks/`） |
| 前端界面 | 列表视图、工具条、窄屏切换 | `features/catalog/components/song-list-view.tsx`、`song-filters.tsx`、`library-switch.tsx` |
| 组合 | 页面、播放全部、行内动作、收藏范围、导航 | `app/routes/songs-page.tsx`、`songs-playback.tsx`，`app/router.tsx`、`app/shell/nav-items.ts`、`tab-bar.tsx` |

catalog 功能目录不导入 player / personal；播放与行内动作由 app 层经插槽组合（与艺人页、搜索页相同）。

## 接口契约

### `GET /api/v1/tracks`

```
q?          string  去首尾空白后 ≤200 UTF-8 字节；非法 UTF-8 / 控制字符 → 400 invalid_query（复用 parseGlobalSearchQuery）
sort?       title | added_at_desc | artist；缺省 title；空、未知、重复 → 400 invalid_sort
page?, page_size?  httpserver.ParsePagination，默认 1/50，最大 100 → 400 invalid_pagination
```

响应 `200 {items: TrackSummary[], pagination: {page, page_size, total}}`，`Cache-Control: no-store`。
顺序：401 → 400 → 查询；`ErrQuery` → 503 database_unavailable，其他 → 503 database_error（同 release-groups）。

### `GET /api/v1/tracks/queue`

```
q?, sort?   同上
order?      list | random；缺省 list；非法 → 400 invalid_queue_order
seed?       order=random 时必填 UUID；出现但非法 → 400 invalid_seed（同 parseArtistQueue）
```

响应 `200 {order, seed, items: TrackSummary[], total, returned, limit: 10000, truncated}`。
路由 `/tracks/queue` 与 `/tracks/{id}` 并存（Go 1.22 mux 字面段优先，同 `/release-groups/recently-added`）。

## 存储层

`ListLibraryTracks(ctx, LibraryTrackParams{Query, Sort, Page, PageSize}) (LibraryTrackPage, error)` 与
`LoadLibraryQueue(ctx, LibraryQueueParams{Query, Sort, Order, Seed}) (LibraryQueue, error)`，都在 `searchSnapshot` 里执行
（只读 RR 快照 + `SET LOCAL jit=off`，带 search_mode 与 generation）。条目统一用 `LoadTrackSummaries` 按 1,000 一批补全，缺项整体失败。

候选集（present 曲目，覆盖所有版本）：

- 无 q：`tracks t JOIN media m … WHERE t.source_status='present'`。present 已隐含发行可见（研究结论）。
- 有 q：`newSearchPlan(q,"tracks",mode,generation)` + `prepareSearchPlan`；用 tracks kind 的匹配关系（`normalizedEntityMatchSQL` / legacy 谓词），
  **不做** `browseSearchIDs` 的代表版本收窄。发行级命中展开到该发行全部 present 曲目；某轨 credit 不传播到兄弟轨（`search-contracts.md:103`）。

排序（全部以 `t.id` 收尾保证稳定）：

| sort | 无 q | 有 q |
| --- | --- | --- |
| title | 走 `catalog_projection_title_order_idx`（subject_kind='track'，`left(search_title,128) COLLATE "C"`）；未投影曲目排在后面按 id（照 `syncSongIDs`） | 相关性：`rank` → 规范化标题 COLLATE C → id（同搜索） |
| added_at_desc | `releases.created_at DESC, r.id, m.position, COALESCE(t.sort_position,t.position), t.id` | 同左，在命中集合内 |
| artist | 规范化曲目艺人 COLLATE C → 规范化专辑标题 → r.id → 碟序 → 曲序 → t.id | 同左，在命中集合内 |

艺人排序的键优先取已有的规范化值（搜索投影或 `catalog_search_values` 的曲目艺人字段，实现时查证）；没有可用投影时才在 `track_effective` 上整体计算。
total：无 q 时单独 `count(*)`；有 q 时用 `countSQL(false,false)` 得精确值（研究确认 tracks kind 不受 1000 上限的专用分页影响；若实测受影响，改为对候选集 count）。

队列：同一候选集与排序取前 10,000；random 用 `ORDER BY md5(seed||':'||t.id), t.id LIMIT 10000`，覆盖全集后再截断。

## 性能门槛

在 `recent_additions_explain_integration_test.go` 同款 10 万曲目 / 1 万发行夹具上，新增 EXPLAIN 测试（`ROOMUSIC_CATALOG_EXPLAIN_OUTPUT` 打开时输出计划）：
- 三种排序 × {第 1 页, 第 1,000 页}，无 q；title 与 artist 各加一个 q。
- 门槛：每条查询执行时间 ≤ 500ms（本机），title 无 q 必须用到投影索引。超过门槛时停下汇报，不擅自加迁移（回到规划，见 PRD Out of Scope）。

## 前端

- `song-search.ts`：`SongSearch = {q?, sort?: "added_at_desc" | "artist", page?}`，`parseSongSearch` 复用 `parseSearchText`、`parsePageParam`。
- `api`：`songPage(search)`、`songQueue({q, sort, order, seed})`，解码复用 TrackSummary 解码器；队列解码照 artist queue。
- `hooks/use-song-page.ts`：`useQuery` + `keepPreviousData`，查询键含 q/sort/page，挂到目录 epoch 失效（同专辑页）。
- `SongListView`：结构照 `AlbumListView`（工具条 + Panel + 数量 + `useClampedPage` + 分页 + 滚回结果顶部）；表格照艺人页的 compound `DataTable`，
  首列多一个 `Cover variant="thumb" size={36}`，专辑列在 edition 非空时加版本标签（金色描边，样式与 `version-nav` 的标签同源，不另造近似值）。
  插槽：`renderTrackActions`、`renderTrackRowsScope`、`renderPlayActions`（页头）。
- `LibrarySwitch`：窄屏专辑/歌曲切换，两段链接（`Link` + aria-current），只在 `<768px` 显示（CSS 媒体查询），专辑页与歌曲页都放。
- 播放：把 `useArtistPlayback` 的“读队列 → 过滤不能播放 → 替换队列 → 提示”抽成共用逻辑，艺人与歌曲共用一处规则；歌曲页结果走 `useToast`（顶部提示），
  艺人页保持现状不改行为。
- 导航：`nav-items.ts` 加 `/songs`；`tab-bar.tsx` 的 `tabAt` 把 `/songs` 归到 albums；`router.tsx` 加 `songsRoute`（validateSearch=parseSongSearch）。
- 文案：`shell/messages.ts`（导航名）、`catalog/messages.ts`（列表）、`routes/messages.ts`（播放提示），中英文。

## 兼容与回滚

- 只新增接口与页面，不改现有接口行为、不加迁移；回滚即还原提交。
- 无兼容处理需要（新功能，无旧客户端依赖）。
