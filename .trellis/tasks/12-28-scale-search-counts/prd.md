# 筛选计数有界

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。

## 目标

20 万张专辑时，专辑页、歌曲页的筛选框每次输入停顿不再触发秒级到分钟级的精确计数；歌曲页不再对任何词都整表扫 240 万曲目；“筛选词 + 按加入时间排序”不再对全部组算窗口函数再排序；作曲家名这类原始命中多、涉及实体少的词不再逐个扫完全部实体。

## 现状（快照 0197dae7，路径省略 `backend/internal/catalog/`）

- `search_lists.go:27,78`、`library_tracks.go:90`：发行列表、专辑页、歌曲页带筛选词时用精确计数（`countSQL(false)` / `countSearch(..., false)`）。精确计数的 `hit_subjects AS MATERIALIZED`（`search_probe_sql.go:158-163`）没有上限：单字走短片段 GIN 命中几百万行，`the`、`love` 走三元组 GIN 几十万到上百万行。前端输入停顿 250 ms 就发请求（`frontend/src/shared/ui/filter-field.tsx:33`），单字也发。
- 歌曲的候选（`search_probe_sql.go:151-152` `trackHitPredicate`、`:167-169`；`search_sql.go:67-71` 旧搜索同样写法）是 `tracks JOIN media WHERE present AND (EXISTS(hit_subjects 按曲目) OR EXISTS(hit_subjects 按发行))`。两个相关 `EXISTS` 用 `OR` 连接，既不能改成半连接也不能用哈希子计划，哪怕只命中 3 行也顺序扫 240 万曲目，并对每行扫一遍命中集合。歌曲页按加入时间、按艺人排序的取页（`library_tracks.go:116-160`）用同一个谓词。
- `search_added_at.go:11-34`：专辑页“筛选词 + 按加入时间排序”对全部 20 万组的可见成员算窗口函数（`groups.go:35-48` `releaseGroupRankedCTE`：组的加入时间是可见成员里最早的 `created_at`），再逐组做完整匹配、排序、取页。
- `search_probe_sql.go:12` `rawHitProbeLimit = 4096` 是绝对数：原始命中超过它就改走“逐实体探测找满 1001 个才停”；作曲家名这类词原始命中几万、涉及的组只有几百，凑不满 1001，于是扫完全部 20 万组（`denseCountCandidatesSQL` `:110-124`；分层取页 `orderedTierSQL` `:89-107` 同理）。4096 在 `search_probe_sql.go:15,118,141,163`、`search_tiers_sql.go:33,72,82` 写成字面量。
- 网页 `/search` 已经用有界计数（最多 1001，`boundedSearchTotal` 返回 `total=1000`、`total_relation=gte`，前端显示“1,000+”、按 `has_more` 翻页，`frontend/src/features/search/api/decoders.ts:98-115`、`components/result-section.tsx:15-20,98-103`）。
- 管家工具 `list_albums`（`stewardtools/tools.go:103-112`）调 `ListReleaseGroups`，`pagination` 只有 `page/page_size/total`；`search_library` 已说明 `total_relation=gte` 的含义。
- 歌曲页“播放全部”（`LoadLibraryQueue`，`library_tracks.go:44-67`）用同一计数得出 `total` 与 `truncated`，一次取 10,000 首。

## 要求

### R1 歌曲命中按集合判断、计数从命中传播

- 歌曲候选谓词改成按集合判断（两个不相关的 `IN (SELECT …)`，或等价的半连接写法），让 PostgreSQL 用哈希判断而不是对每行扫命中集合。规范化搜索与旧搜索两处都改。结果不变。
- 歌曲计数（有界与精确两种）改为从命中传播：曲目命中直接取，发行命中经介质展开到在场曲目，合并去重后计数（与专辑栏已有的 `matching_releases` 写法同一思路），不再从 240 万曲目出发逐行判断。结果不变。

### R2 三个列表的筛选计数有界

- 发行列表 `GET /api/v1/releases`、专辑页 `GET /api/v1/release-groups`（含 `sort=added_at_desc`）、歌曲页 `GET /api/v1/library/tracks` 带筛选词时改用 `/search` 已有的有界计数（`countSQL(true)`，最多探测到第 1001 个，经 `boundedSearchTotal` 得到 `total` 与 `total_relation`）。不带筛选词的总数不变（由浏览缓存或计数缓存提供，见 browse-cache、catalog-queries 子任务）。
- 接口：三个列表的 `pagination` 都增加 `total_relation`（`eq`/`gte`）和 `has_more`，不带筛选词时 `total_relation=eq`。`has_more` 由取页多取一行得出，不由总数推算。超过末页时返回空 `items`，`total` 与 `total_relation` 照常。同步接口样本与前端解码器。
- 播放全部（`/api/v1/library/tracks/queue`）保持精确总数与 `truncated` 的含义，计数走 R1 的传播写法。
- 管家 `list_albums` 的 `pagination` 透传 `total_relation` 与 `has_more`，工具说明照 `search_library` 的写法补一句（原文见 design.md）。
- 前端：专辑页、歌曲页在 `total_relation=gte` 时数量显示“1,000+”（复用 `resultTotalText` 的写法，如“找到 1,000+ 张专辑”），分页控件改用 `hasMore`（共用 `Pagination` 已支持）；越过末页时与搜索结果页一样提示“此页没有结果”并给出回到第一页的链接，不再用 `useClampedPage` 按总数夹页。`total_relation=eq` 时显示与夹页行为与现在相同。

### R3 筛选加入时间排序按探测分两路

- `search_added_at.go`：与计数相同，先用原始命中探测选路。
  - 稀疏（探测确认原始命中不超过阈值）：从命中传播出命中组，只为这些组算加入时间（可见成员最早的 `created_at`），排序取页。
  - 密集：沿 `releases_created_idx`（`created_at DESC, id`）倒序走发行，只在该发行是本组“最早的可见成员”时产出这个组（用 `releases_group_created_id_index` 判断组里没有更早的可见成员，同一时间按 ID 取第一个），逐组做完整匹配，凑满 `offset+limit+1` 就停。
- 两路的排序与打平规则都与现在相同：`added_at` 降序、组 ID 降序；返回的组摘要（代表版本、`release_count`、`added_at`）与现在相同。结果不变。

### R4 稀疏阈值随规模放大

- `rawHitProbeLimit` 改为 65536，所有写成字面量 4096/4097 的地方改为引用这个常量（分层探测 `tierN_probe` 用同一个值）。两条路径都是精确语义，只是换执行方式。结果不变。

## 主代理决定

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| SC-A1 | 发行列表、专辑页、歌曲页带筛选词时总数超过 1000 显示“1,000+”，按“下一页”翻；播放全部仍给精确数 | 与已有的搜索结果页一致；精确总数在 20 万张时每次输入要秒级到分钟级，而 1000 条以后用户只会改词。播放全部是一次性操作，要据此判断是否截断 |
| SC-A2 | Subsonic `search3` 带词搜索复用分层取页（原 R5）拆成后续子任务，等 browse-cache 合入后再做 | search3 只认代表版本本身命中，网页搜索是任一成员命中，复用要给共用的分层 SQL 加开关，牵动网页搜索；browse-cache 同时改 `browse_search.go` |


## 主代理决定（实现后）

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| SC-A4 | 接受歌曲页带词按“最近新增”“艺人”排序拆成稀疏、密集两路（超出 design 字面） | 只把条件换成 `t.id IN (命中集合)` 时规划器从排序索引出发、逐行重扫命中集合，1 万命中的词要 7.4 秒；两路结果与改前相同 |
| SC-A5 | 接受原始命中几万、仍在阈值内的词，专辑按加入时间排序比改前慢（约 190→265 ms） | 这是 R4 提高阈值的代价；换来的是作曲家名这类词不再扫完全库 |
| SC-A6 | 管家聊天里列表数量为下界时写成“1,000+ 张”，主代理改了 `toolCountOf` 与 `unitCount`（前端） | 与 R2 的列表数量文字同一类问题；不改的话超过 1,000 时会写成“1000 张” |
| SC-A7 | 专辑加入时间密集路在大表上是否选 `releases_created_idx`、外部数据库默认 `work_mem` 下的哈希，列入交付遗留，不跑规模实测 | 用户要求不做 20 万规模实测；小样本上计划正确、结果一致 |

## 验收

- 集成：
  - R1——稀疏词、发行命中展开、曲目命中、两者重叠时，歌曲页计数、播放全部的总数与三种排序的取页和改前一致；小样本 `EXPLAIN` 里歌曲候选不再出现对命中集合的逐行子计划，计数不再从 `tracks` 顺序扫描出发。
  - R2——命中超过 1000 时三个列表返回 `total=1000`、`total_relation=gte`，翻页按 `has_more`；不足时 `eq` 且总数精确；超过末页返回空页；不带筛选词时字段齐全且总数不变；管家 `list_albums` 透传两个字段。
  - R3——稀疏与密集两路的结果都与改前逐项一致（含同一加入时间打平、组内有不可见成员、组的最早成员不可见、带 `attention=required`）。
  - R4——原始命中介于 4096 与 65536 之间的词，计数与分层取页结果和改前一致；稀疏路径的计划形状不变。
- 接口样本与前端：改了样本后跑 `cd frontend && npx vitest run src/test/api-contract.test.ts`；专辑页、歌曲页在 `gte` 时的数量显示、按 `has_more` 翻页、越过末页的提示有组件测试；`eq` 时的夹页行为保持。
- 规范：`search-contracts.md`（第 105、113 行“旧两路由仍精确 count”“无 q 保留原序及精确总数”两句改写，阈值改为常量的说明）、`catalog-rest-contracts.md`（三个列表的 `pagination`）、`steward-tool-contracts.md`（`list_albums`）；前端规范里列表总数与分页的描述。

## 不做

- 不改搜索的匹配规则、分层定义与网页 `/search` 的行为。
- 不改管家条件查询 `where`（等 governance-ops 审查后另定）。
- 不改不带筛选词的列表（browse-cache、catalog-queries 子任务）。
- 不改 Subsonic `search3`（见 SC-A2）。

## 规划决定

- 路线：父任务 D7，用户授权主代理自定。选定者：主代理。
- 选定结果：按 R1–R4 实施，SC-A1 接受有界计数；原 R5 按 SC-A2 拆出。
- 理由：R1、R3、R4 结果不变；R2 与已上线的搜索结果页一致；拆出 R5 避免与 browse-cache 同改一个文件，也让本任务只动网页列表。

## 主代理决定（派活前）

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| SC-A3 | 专辑页、歌曲页的“1,000+”与按 `has_more` 翻页不先出预览稿，合入前截图写进最终报告 | 用户授权主代理自定；两处照搬搜索结果页已有的数量文字、分页和越过末页提示，不是新界面 |
