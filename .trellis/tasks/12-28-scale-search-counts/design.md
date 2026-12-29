# 筛选计数有界：技术设计

路径省略 `backend/internal/catalog/`。行号以快照 0197dae7 为准。

## 边界

- 只改网页列表（发行列表、专辑页、歌曲页、播放全部）与管家 `list_albums` 的计数和带词取页；网页 `/search`、Subsonic、管家 `where` 条件查询不变。
- 规范化搜索（`plan.mode == "normalized"`）与旧搜索（`legacy`）都要覆盖：旧搜索的歌曲候选写法在 `search_sql.go:67-71`，同样有 `OR` 两个相关 `EXISTS` 的问题。
- 不加迁移、不加索引。需要的索引都已存在：`releases_created_idx (created_at DESC, id)`（0193）、`releases_group_created_id_index (group_id, created_at, id)`（0024）、`catalog_search_release_group_idx (group_id, id)`（0025）。

## R1 歌曲候选与计数

### 候选谓词

`trackHitPredicate`（`search_probe_sql.go:151-152`）与 `search_sql.go:67-71` 改为两个不相关的集合判断：

```sql
(t.id IN (SELECT track_id FROM hit_subjects WHERE track_id IS NOT NULL)
 OR m.release_id IN (SELECT release_id FROM hit_subjects WHERE release_id IS NOT NULL))
```

不相关的 `IN` 会变成哈希子计划，每行判断是常数代价；相关 `EXISTS` 用 `OR` 连接时每行都要扫一遍命中集合。语义相同：`hit_subjects` 的两列各自为空时不参与比较，与 `EXISTS (… WHERE h.track_id=t.id)` 一致。用到这个谓词的地方（歌曲页按加入时间、按艺人排序、随机顺序，`library_tracks.go:107-160`）都随之受益。

### 计数从命中传播

精确计数与有界计数的歌曲候选都改为从命中出发：

```sql
matching_tracks AS (
 SELECT t.id FROM hit_subjects h JOIN tracks t ON t.id=h.track_id
 WHERE h.track_id IS NOT NULL AND t.source_status='present'
 UNION
 SELECT t.id FROM hit_subjects h JOIN media m ON m.release_id=h.release_id JOIN tracks t ON t.medium_id=m.id
 WHERE h.release_id IS NOT NULL AND t.source_status='present'
)
```

- 精确计数：`SELECT count(*) FROM matching_tracks`。代价与命中规模成正比，不再从 240 万曲目出发。
- 有界计数的稀疏路径：同一集合取前 1001 个（`LIMIT 1001` 放在去重之后）。密集路径（原始命中超过阈值）仍走 `denseCountCandidatesSQL` 逐实体探测，它找满 1001 个就停。
- 与原写法的等价条件：原写法要求 `tracks JOIN media`，即曲目有介质；传播写法里曲目命中一路没有连 `media`。实现时核对 `tracks.medium_id` 非空且有外键（是的话两者等价）；否则在曲目命中一路补上 `JOIN media`。

写法只是建议。实现代理在小样本上用 `EXPLAIN (ANALYZE, BUFFERS)` 比较改前改后，选计划稳定的写法，并在报告里贴出关键计划行。

## R2 有界计数与接口

### 后端

- `search_lists.go:27`（发行列表）、`:78`（专辑页，含加入时间排序）、`library_tracks.go:90`（歌曲页）改用 `countSQL(true, attention)` / `countSearch(ctx, plan, true)`，再经 `boundedSearchTotal` 得到 `Total` 与 `TotalRelation`。
- 播放全部（`LoadLibraryQueue`）仍要精确总数：`libraryTrackPage` 增加一个参数区分两种用途，队列走精确计数（R1 的传播写法），列表走有界计数。
- `ReleasePage`、`ReleaseGroupPage`、`LibraryTrackPage` 各加 `TotalRelation string` 与 `HasMore bool`。不带筛选词时 `TotalRelation="eq"`，`HasMore = page*pageSize < total`。
- `HasMore`：带筛选词时取页多取一行（`limit+1`），取到就为真并去掉多余的一行。四条取页路径都要覆盖：分层取页（`searchPageFiltered` 已经返回 has_more，直接用）、歌曲页按标题（`libraryRankedTrackIDs`）、按加入时间与按艺人（`libraryTrackIDs` 的两路合并）、专辑页加入时间排序（R3）。
- 早停：`library_tracks.go:93` 现在 `offset >= total` 就直接返回空页。`TotalRelation="gte"` 时总数只是下界，不能据此早停，改为照常取页。`eq` 时保留早停。
- HTTP：`catalog/httpapi/handlers.go:170`、`groups.go:45`、`library_tracks.go:45` 的 `pagination` 加 `total_relation` 与 `has_more`。播放全部的响应不变。
- 管家 `list_albums`（`stewardtools/tools.go:103-112`）：`pagination(p, total)` 改为同时带上 `total_relation` 与 `has_more`（`where` 分支 `FilterReleaseGroups` 的总数仍精确，给 `eq` 与按总数算的 `has_more`）。工具说明在“按标题排序。”之后加一句，原文如下：

  > 带 q 时 total_relation=gte 表示总数是下界，应按 has_more 翻页。

### 前端

- `features/catalog/api/decoders.ts:82-86`：新增有界分页解码器（`total_relation: "eq" | "gte"`、`has_more: boolean`，两者必需），专辑页与歌曲页的列表解码器改用它；`paginationDecoder` 其余用处不变。歌曲列表在 `api/songs/decoders.ts` 复用它。
- 数量文字：`albumTotal`、`songTotal`（`features/catalog/messages.ts:131,227,353,448`）的数字参数改为接收已经格式化好的数量文字，或新增带 `relation` 的写法；`gte` 时显示“找到 1,000+ 张专辑”“Found 1,000+ albums”。英文复数在 `gte` 时用复数。数量格式化复用 `resultTotalText` 的规则（建议把它挪到 `shared/lib` 供两处共用，避免 catalog 依赖 search）。
- 分页：`total_relation=gte` 时 `Pagination` 传 `hasMore` 不传 `pageCount`；`eq` 时与现在相同。
- 越过末页：`gte` 且本页 `items` 为空时，显示“此页没有结果。返回第一页”（复用 search 的两条文字，或在 catalog 的文案里各加一份，按 i18n 规范决定），不调用 `useClampedPage`；`eq` 时仍按总数夹页。
- 空结果：`total === 0` 只在 `eq` 时成立，现有的空状态判断不变。

## R3 筛选加入时间排序

两路都先用原始命中探测选路（与 `normalizedCountSQL` 用同一个 `count_probe`）。最终 SQL 用 `UNION ALL` 拼两路、各带探测条件，与计数的写法一致，保证同一快照、一条语句。

### 稀疏路

```sql
matched_groups AS (SELECT DISTINCT r.group_id FROM matching_releases mr JOIN releases r ON r.id=mr.release_id),
group_added AS (
 SELECT g.group_id, min(releases.created_at) AS added_at
 FROM matched_groups g JOIN releases ON releases.group_id=g.group_id
 WHERE <ReleaseVisiblePredicate>
 GROUP BY g.group_id
)
SELECT group_id, added_at FROM group_added [WHERE attention…]
ORDER BY added_at DESC, group_id DESC LIMIT offset+limit+1
```

`matching_releases` 与计数的稀疏路径相同（`search_probe_sql.go:171-176`）。命中组必须至少有一个可见成员，`group_added` 只统计可见成员，与 `releaseGroupRankedCTE` 的 `MIN(created_at) OVER (PARTITION BY group_id)` 一致。

### 密集路

```sql
SELECT r.group_id, r.created_at AS added_at
FROM releases r                                   -- 沿 releases_created_idx 倒序
WHERE <r 可见>
  AND r.id = (SELECT o.id FROM releases o           -- 沿 releases_group_created_id_index 正序
              WHERE o.group_id=r.group_id AND <o 可见>
              ORDER BY o.created_at, o.id LIMIT 1)
  AND <组 r.group_id 完整匹配>                      -- normalizedEntityMatchSQL("r.group_id", …)
  [AND attention…]
ORDER BY r.created_at DESC, r.group_id DESC
LIMIT offset+limit+1
```

- 一个组只在它最早的可见成员处产出一次，产出的时间就是组的加入时间，所以按发行倒序走就是按组的加入时间倒序。
- 打平：同一 `created_at` 的多个组要按组 ID 降序。`releases_created_idx` 在同一时间内按发行 ID 升序，不是组 ID；用 `ORDER BY r.created_at DESC, r.group_id DESC` 让 PostgreSQL 做增量排序（只对同一时间的一小段排序），仍能在凑满后停下。实现时用 `EXPLAIN` 确认是 `Incremental Sort` 上接索引扫描而不是全量排序。
- 原来的 `ReleaseVisiblePredicate` 每次算可见都要连介质与曲目；密集路里外层与子查询都要判断可见。用 `searchReleaseVisiblePredicate`（`search_probe_sql.go:47-51`，按发行关联的 `EXISTS`）的写法。

### 取摘要

两路都只得出一页组 ID 与 `added_at`。组摘要（代表版本、`release_count`、封面）用已有的 `loadSearchGroups(ids)`（`search_complete.go:46-71`）读取：它对给定的组用与 `releaseGroupRankedCTE` 相同的窗口（只算可见成员）和相同的 `releaseGroupSummaryProjection`，摘要与改前一致。返回前按两路得出的顺序排列。

## R4 阈值常量

- `rawHitProbeLimit` 改为 65536；`rawHitProbeSQL` 的 `LIMIT 4097` 改为 `rawHitProbeLimit+1`；`search_probe_sql.go:118,141,163`、`search_tiers_sql.go:33,72,82` 的字面量 4096 都改为引用常量（用 `strconv.Itoa(rawHitProbeLimit)` 拼进 SQL）。
- 稀疏路径物化的原始命中最多 65536 行（每行两个 UUID），内存可以忽略；探测本身最多读 65537 个命中，比密集路径扫全部实体便宜得多。
- 规范 `search-contracts.md:113` 写着“原始命中≤4,096”，改为引用常量的说法与新值。

## 兼容

- 接口新增两个字段，旧前端忽略它们；新前端要求这两个字段，前后端同一版本发布，不考虑新前端接旧后端。
- 管家 `list_albums` 的输出多两个字段，说明多一句；不影响已有调用。
- 不改任何持久数据。回滚只需回退代码。

## 风险

- R3 密集路在“词很冷、却超过探测阈值”时仍要走很多发行才凑满一页，最坏与现在相当（现在是全量窗口函数加排序）。不再优化，记入报告。
- 有界计数后，专辑页筛选时不再显示精确总数（SC-A1）。
