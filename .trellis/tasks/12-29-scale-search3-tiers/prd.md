# search3 带词搜索分层取页

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。依据：`12-28-scale-search-counts` 的 SC-A2、父任务 A12、`temp/scale-review-20261228/backlog.md` C12。依赖：search-counts（探测阈值常量）与 browse-cache 已合入集成分支。

## 目标

20 万张专辑时，Subsonic 客户端用 `search3` 搜常见词、短词，不再每次把全部命中物化、给每个命中组选代表、再整体排序后取 20 条；改成与网页搜索相同的逐层取页，只算到 `offset+count` 为止。专辑栏与歌曲栏的成员、等级与改前相同；同一等级内的并列次序改按规范化标题（S3-A1）。

## 现状（集成分支 239469cd，路径省略 `backend/internal/catalog/`）

- `browse_search.go:98-142` `browseSearchIDs`：`hits`（全部原始命中）→ `subjects`（按来源取最小等级）→ `matches` → `matched_groups` → `representatives`（每个命中组用 `LATERAL` 选当前可见代表）→ `representative_hits`。
  - 专辑按 `min(match_rank)`、`lower(代表版本 releases.title) COLLATE "C"`、组 ID 排序。
  - 歌曲按 `min(match_rank)`、`lower(track_effective.title) COLLATE "C"`、曲目 ID 排序。
  - 最后整体 `LIMIT/OFFSET`。没有探测，也没有分层。热门词、短词在 20 万张时原始命中有几十万到几百万行，每次请求（默认 `count=20`，翻页也一样）都要全部物化、去重、排序。
- 语义只认代表版本本身的命中：
  - 专辑：组的当前可见代表版本有发行级命中，或代表版本上有命中的在场曲目。
  - 歌曲：代表版本上的在场曲目，自身命中或所在发行（即代表版本）命中。
  - 非代表成员上的命中不算。客户端打开专辑看到的是代表版本的曲目，搜到其他版本的歌曲会对不上。
- 网页搜索的分层取页：`search_tiers_sql.go:15-83` `rankedStageSQL`，`search_probe_sql.go:63-118` `orderedEntitiesSQL` 与 `orderedTierSQL`，`search_ranked_sql.go:12-28` `normalizedPageCTE`。
  - 六层逐层取前 `offset+limit`。每层先读至多 `rawHitProbeLimit+1` 条原始命中，据此选稀疏路或密集路。
  - 稀疏路从 GIN 命中出发。密集路沿 `catalog_projection_title_order_idx` 按规范化标题有序走，逐个实体做完整匹配，凑够就停。
  - 成员语义是“任一可见成员命中”（专辑）和“全部在场曲目”（歌曲）。同层按 `search_title COLLATE "C"`、实体 ID 排序（`search-contracts.md:105`）。
- legacy 模式（搜索投影未就绪，`state.SearchMode != "normalized"`）的 `hits` 是 ILIKE 现扫，只在投影重建期间出现。

## 要求

### R1 分层 SQL 加“只认代表版本”的开关

- `searchPlan` 加一个开关，只由 `search3` 打开。打开时 `rankedStageSQL` 与密集路的 `orderedEntitiesSQL`、`orderedTierSQL` 只认代表版本本身在本层的命中：
  - 专辑：组的当前可见代表版本有本层的发行级命中，或代表版本上有本层命中的在场曲目。代表版本沿用 `ReleaseGroupMemberOrder` 与可见性规则。
  - 歌曲：曲目在场，所在发行是本组的当前可见代表版本，且曲目自身或所在发行有本层命中。
- 稀疏路的代表版本按命中组各算一次（与现在的写法相同），不按曲目逐个算。密集路沿规范化标题索引走时逐个判断是否为代表，凑满本层所需就停。
- 开关关闭时生成的 SQL 与改前逐字相同。网页搜索、建议框、计数和三个列表都不受影响。

### R2 search3 规范化模式改用分层取页

- `browseSearchIDs` 在规范化模式下用 `normalizedPageCTE` 取一页 ID，次序为 `match_rank`、规范化标题 `COLLATE "C"`、实体 ID；别名照旧经 `withArtistAliases` 接入。
- 删掉规范化模式下的整体物化写法，legacy 模式保留现在的写法与 `lower(title)` 次序。
- 每页的成员与等级与改前相同；同一等级内按规范化标题排（S3-A1）。
- 三栏的分页参数、上限、空查询、艺人栏都不变。

## 主代理决定

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| S3-A1 | `search3` 带词搜索在同一等级内按规范化标题（`search_title`，与网页搜索相同）排，不再按 `lower(原标题)` | 密集路要沿有序索引走，只有规范化标题有索引。`lower(原标题)` 没有索引，歌曲标题又来自 `track_effective` 的有效值，建不了索引，不改次序就只能整体排序。成员与等级不变，只有同一等级里规范化前后次序不同的标题（全角、拉丁变音、繁简、片假名）会换位置，也让 `search3` 与网页搜索次序一致。按 D7 由主代理决定，交付时汇报（父任务 A24） |
| S3-A2 | legacy 模式不改 | 只在搜索投影重建期间出现；现扫 ILIKE 本来就要扫全表 |
| S3-A3 | 不为 `search3` 新增索引或迁移 | 复用 `catalog_projection_title_order_idx` 与现有命中索引 |

## 主代理决定（实现后）

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| S3-A4 | 接受罕见词变慢：2,000 张样本上规划多约 20 ms、执行多约 4 ms，总计仍在 30 ms 以内 | 网页搜索用的是同一套六层语句，代价相同；换来的是常见词、短词不再物化全部命中（样本上密集路 59→11 ms，20 万张时差距是数量级的） |
| S3-A5 | 接受 `library_tracks.go` 一并改为调用共用的 `normalizedPageIDs` | 歌曲页与 search3 的取页语句相同，不抽出来就有两份；导出核对歌曲页的语句逐字不变 |
| S3-A6 | “开关关闭时 SQL 逐字相同”只做一次性核对，不把改前语句的快照提交进仓库 | 约 1,600 条语句的逐字快照会让以后每次正当改搜索 SQL 都要重录；行为由现有对照用例与本任务的新用例守住。实现代理已核对（888 组、1,590 条，不同的只有规范化模式 `browseSearchIDs` 的 24 组），测试代理用同一导出程序复核 |
| S3-A7 | 让实现代理删掉 `searchPlan.pageSQL` 末尾执行不到的规范化分支和只为它服务的变量 | 开头已对规范化模式返回；生成的 SQL 不变，由导出核对确认 |
| S3-A8 | 密集词的命中只落在很少几个实体上时，密集路仍可能走完整张标题索引，与网页搜索相同，不在本任务处理，列入交付遗留 | 要解决得为每层估计命中实体的分布，属于分层取页本身的改进，不是 search3 特有 |
| S3-A9 | 接受“代表全缺后换代表”只用发布前就已缺失的静态夹具，不测运行中把曲目标为缺失的过程；入口用 `Store.BrowseSearch`，不另加 Subsonic 处理函数的用例 | 换代表由浏览读取时的可见性判断决定，与曲目何时变为缺失无关；Subsonic 处理函数只转发参数，既有 `SubsonicBrowseSearchPagination` 等用例已覆盖 |
| S3-A10 | 主代理在 `search-contracts.md` 的代表版本开关一条后补验证用例名 | 规则与对照、执行计划两条用例放在一处 |

## 验收

- 集成：
  - 对照：同一夹具下，`search3` 专辑栏与歌曲栏每一页的 ID 序列与参照写法逐项相同。参照用改前 `browseSearchIDs` 的 SQL（写进测试），只把两处 `lower(title) COLLATE "C"` 换成同一对象的 `COALESCE(search_title,'') COLLATE "C"`。另用未改的参照比较足够大的一页上的（ID、等级）集合，证明成员与等级与改前相同。
  - 夹具与场景：
    - 多版本组：只有非代表成员命中；代表版本有发行级命中；代表版本上有曲目命中；代表版本的曲目全部缺失后换代表。
    - 缺失曲目、别名命中、六个等级都有命中。
    - 同级标题并列，含规范化前后次序不同的标题。
    - 稀疏与密集两路。密集路用超过 `rawHitProbeLimit` 的原始命中，或在测试里调低 `rawHitProbeLimitSQL`。
    - 深页与越过末页，`count` 取 1 与 500。
  - 开关关闭时，网页搜索、计数、三个列表生成的 SQL 与改前逐字相同（各 kind、`attention`、别名开关都要覆盖）。改前的 SQL 在改前提交上导出，实现代理与测试代理各核对一次，不提交快照（S3-A6）。
  - `EXPLAIN`（小样本，可调低阈值）：密集词不再物化全部原始命中，各层探测至多读 `rawHitProbeLimit+1` 行，取页沿标题索引。稀疏词的代表版本按命中组各算一次。
  - 现有 `search3`、网页搜索、Subsonic 样本相关用例通过。
- 规范：`subsonic-endpoints-contracts.md` 的 `search3` 一行（只认代表版本、分层取页、同级次序）；`search-contracts.md`（分层 SQL 的代表版本开关）。

## 不做

- 不改网页搜索、建议框、计数与三个列表的语义和 SQL。
- 不改 legacy 模式。
- 不改 `search3` 艺人栏（见 `12-28-scale-artist-counts`）。

## 规划决定

- 路线：父任务 D7，用户授权主代理自定。选定者：主代理。
- 选定结果：按 R1、R2 实施，接受 S3-A1。
- 理由：分层取页已在网页搜索上验证过，复用它只需要一个开关；成员与等级不变，唯一可见的变化是同级并列次序，且与网页搜索一致。
