# 艺人计数与可见性缓存

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。依据：`temp/scale-review-20261228/reports/catalog-read.md`“网页艺人列表按‘专辑数’排序”“艺人列表每页两次全量判断 15 万艺人”两条，backlog C10、C14，以及 browse-cache 的范围外发现（`search3` 空查询的艺人栏）。

## 目标

20 万张专辑、约 15 万艺人时，艺人页（默认排序、按专辑数排序、带筛选词）翻页、艺人卡片和建议框里的计数，不再每页对全部艺人现算可见性和曲目并集；“群星”这类大艺人出现时不再每次展开几十万曲目。列表内容、次序、总数和各计数不变。

## 现状（快照 0197dae7，路径省略 `backend/internal/catalog/`）

- `artists_reads.go:126-180`：`selectedArtistsCTE` 对全部艺人判断可见性（每个艺人 2–3 次探测，15 万艺人约 0.3–0.6 s），`artistListCount` 计数一次、取页再算一次；`sort == "album_count"` 时再对全部可见艺人套 `artistCountsCTE`，物化约 700 万 (艺人, 曲目) 对，估 15–30 s 每页。
- `artists_summary_sql.go:7-36`：`artistSummarySQL` 对页内每个艺人跑 `artistCountsCTE`（专辑数 = 在场曲目所属的不同专辑组数，曲目数 = 去重后的在场曲目数；曲目级与发行级署名取并集）。合辑艺人作为 1–2 万张合辑的专辑艺人时一次 0.5–1 s，建议框每按一次键就算一次。
- `search_artists.go:44-54` 建议框与搜索页艺人栏同样逐个算计数；`browse_search.go` 的 `search3` 空查询艺人栏每页对全部艺人判断可见性（browse-cache 范围外发现）。
- 读取修订号的域（0179）：`artist_effective_credits`、`artist_profiles`、`tracks`、`media`、`releases` 属 `catalog`；`artists`、`artist_overrides`、收藏、评分、操作记录属 `indexes`。

## 要求

### R1 全部艺人的计数与可见性按修订号在后台算一份

- 用 `platform/revisioncache` 的 `Cache[T]`（浏览缓存与待认领集合都用它，等待规则以 `subsonic-endpoints-contracts.md` §4.1.1 为准）缓存：每个艺人的专辑数、曲目数、是否可见，以及默认排序、按专辑数排序两种顺序（存下标或紧凑 ID，不存字符串切片）。一次构建用一条或少数几条整库聚合语句，算法与 `artistCountsCTE`、`selectedArtistsCTE` 的口径逐项相同。
- 缓存键只用重计算所读表所属的域（`catalog`）。读 `indexes` 域的轻量条件（例如 `artist_overrides` 的重定向）不进这份缓存，在请求时判断或放进按 `indexes` 修订号的小缓存，免得成员收藏、评分、操作记录让整份计数重建。实现时核对两条 CTE 实际读到的表，结论写进报告。
- 15 万艺人时缓存约 10 MB 以内，报告里给出估算。

### R2 艺人列表改用缓存

- 默认排序与按专辑数排序：顺序、翻页、总数从缓存取，页内摘要按 ID 批量读。带筛选词：先用 `artist_search_names` 的现有索引选出候选艺人（与 `searchArtistsOffset` 相同的写法），再按缓存判断可见性并排序取页；总数与改前相同。

### R3 艺人摘要的计数读缓存

- `artistSummarySQL` 及建议框、搜索页艺人栏不再逐个跑 `artistCountsCTE`，专辑数与曲目数从缓存取；角色列表与图片的读取不变。

### R4 search3 空查询艺人栏

- `browse_search.go` 空查询的艺人栏按缓存的可见性与顺序取页，不再每页判断全部艺人。

## 主代理决定

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| AC-A1 | 用进程内缓存，不在 `artist_profiles` 落盘计数列 | 落盘要改艺人投影的全部写入方并加迁移；缓存复用 browse-cache 已验证的后台重建与等待规则，写入期间最多滞后一个重建周期，与 A4、A9 一致 |
| AC-A2 | 计数缓存只按 `catalog` 修订号失效 | 成员收藏、评分、操作记录推进 `indexes`，不改变计数；按 `indexes` 失效会让每次收藏都触发一次整库聚合 |

## 验收

- 单测：缓存键只含 `catalog`；两种顺序与 SQL 结果一致（合成数据）；内存估算。
- 集成：
  - 同一夹具（含合辑艺人、只有作曲署名的艺人、重定向艺人、全部曲目不在场的艺人、同名排序键并列）下，艺人列表三种情况（默认、按专辑数、带筛选词，各含翻页与越过末页）、艺人摘要、建议框、`search3` 空查询艺人栏的结果与改前逐条相同（参照查询写在测试里）。
  - 写后读：改一首曲目的署名或在场状态后，下一次请求（小曲库）拿到新计数；成员收藏一个艺人不触发计数重建（构建次数断言）。
  - 现有艺人列表、艺人摘要、建议框相关用例通过。
- 规范：`artist-rest-contracts.md`（列表与摘要的读取方式）、`subsonic-endpoints-contracts.md` §4.1.1（缓存清单加一项）、`search-contracts.md`（建议框艺人计数）。

## 不做

- 不改计数口径、角色与图片规则、接口形状与前端。
- 建议框 `matching_names` 对单字物化大量名字的问题不在本任务内（另记）。
