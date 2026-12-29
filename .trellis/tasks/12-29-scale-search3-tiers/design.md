# search3 带词搜索分层取页：设计

## 边界

- 只动 `backend/internal/catalog/` 的搜索 SQL 生成（`search_sql.go` 的 `searchPlan`、`search_tiers_sql.go`、`search_probe_sql.go`、`search_ranked_sql.go`）和 `browse_search.go` 的 `browseSearchIDs`。
- 开关是 `searchPlan` 上的一个布尔字段（下称 `representativeOnly`，名字由实现定），默认关闭，只在 `browseSearchIDs` 的规范化模式下打开。开关关闭时不能改动任何一段生成的文字：新增的片段只在开关打开时拼接。
- 不新增包、表、索引、迁移，不改接口形状。

## 各处改法

层名用 `tierN` 表示 `rankedStageSQL(rank)` 生成的各个 CTE。

### 专辑，稀疏路

- 现在：`tierN_entities` 是命中发行（可见）与命中在场曲目所在发行的组，`tierN_representatives` 对这些组按 `ReleaseGroupMemberOrder` 选当前可见代表，`tierN_sparse_page` 按代表版本的规范化标题排序。
- 打开开关后：代表版本照旧按命中组各算一次，再只保留本身被命中的代表，即代表版本 ID 属于本层的“命中发行”。“命中发行”指发行级命中的发行，加上在场命中曲目所在的发行。可以加一个 CTE 算这份集合，也可以在 `tierN_representatives` 上加 `EXISTS`，由实现按计划选择。
- 只认代表的成员是网页语义的子集（代表版本可见，命中代表就满足“任一可见成员命中”），所以在网页的候选组上再过滤即可，不必另起一路。

### 专辑，密集路

- 现在：`orderedEntitiesSQL` 沿发行规范化标题走，只保留各组的当前代表（`placement`），产出组 ID；`orderedTierSQL` 用 `normalizedEntityMatchSQL` 检查全组成员。
- 打开开关后：走法不变，但要把代表版本的发行 ID 一起带出来，匹配只查这一个发行：发行级命中，或它的在场曲目命中。代表版本已经可见，不用再查可见性。

### 歌曲，稀疏路

- 现在：`tierN_entities` 是命中的在场曲目，加上命中发行的全部在场曲目（去掉已直接命中的）。
- 打开开关后：候选曲目要连同所在发行一起算，再只保留所在发行是本组当前可见代表的曲目。代表版本按候选发行涉及的组各算一次，不按曲目逐个算。发行级命中只展开代表版本的曲目。

### 歌曲，密集路

- 现在：`orderedEntitiesSQL` 沿曲目规范化标题走，`orderedTierSQL` 的 `placement` 取在场曲目所在发行，再用 `normalizedEntityMatchSQL(曲目, 所在发行)` 匹配。
- 打开开关后：`placement` 再判断所在发行是否为本组当前可见代表（与专辑密集路 `placement` 相同的子查询），不是就跳过。匹配仍查曲目自身与所在发行。

### 取页与别名

- `browseSearchIDs` 规范化模式：`plan.normalizedPageCTE(false)`，接 `SELECT entity_id::text FROM page ORDER BY match_rank,sort_title COLLATE "C",entity_id`，再经 `plan.withArtistAliases`。参数沿用 `plan.args` 后接 `page.Limit`、`page.Offset`，对应分层 SQL 里写死的 `$14`、`$15`。
- legacy 模式保留现在的整段 SQL。
- `normalizedPageCTE` 的 `page` 已按 `match_rank, sort_title, entity_id` 排序并截取。外层再写一次 `ORDER BY`，保证返回次序。

## 等价性

- 分层按“每个实体取最小等级”工作：上一层的页没满时包含该层全部实体，下一层排除它们；上一层满了，下一层就不用算。只认代表的集合在每层上照样成立，所以成员与等级与改前的 `min(match_rank)` 相同。
- 唯一的差别是同级并列的次序：改前按 `lower(原标题)`，改后按同一对象的规范化标题（S3-A1）。代表版本的规范化标题来自 `title_values`（`catalog_projection_subject_state.search_title`，当前代次），与网页搜索相同。
- 实现时核对 `track_effective` 与 `tracks` 是否一一对应。改前歌曲经 `JOIN track_effective` 排序，若这个视图会滤掉某些在场曲目，新写法要保持同样的过滤。

## 代价

- 密集词：每层一次有界探测，加上沿标题索引走到凑够 `offset+count` 为止，再加每个被访问实体的代表判断（按主键与 `releases(group_id,…)` 索引）。不再物化全部原始命中。
- 稀疏词：与网页搜索相同，命中物化不超过 `rawHitProbeLimit` 行，代表版本按命中组各算一次。
- 深页的代价随 `offset` 线性增长，与网页搜索相同。

## 回滚

- R1、R2 一起回退：`browseSearchIDs` 换回旧 SQL，开关字段与它拼接的片段删除即可，没有数据或结构变化。
