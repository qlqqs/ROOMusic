# 目录查询收窄

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。

## 目标

20 万张专辑时，概览统计、扫描状态、歌曲页总数不再每次整库计数；Subsonic 旧版取歌词不再为常见歌名算全部命中；大作曲家页不再把参与集算两遍。结果不变。

## 依赖

在 `12-28-scale-browse-cache` 合入集成分支之后开工，复用“按修订号缓存、后台重建、请求最多等一段时间”的通用缓存（R1），不另写一份。这份缓存已由 governance-claims 移到 `platform/revisioncache`（`Cache[T]`，等待上限与重建间隔由使用方给出）。

## 现状（快照 0197dae7，路径省略 `backend/internal/catalog/`）

- `stats.go:23-55` `ReadCatalogStats`：物化 240 万在场曲目，再与有效署名（估 500 万行以上）两次哈希连接，最后 `count(DISTINCT)`；估 5–10 s，可能落盘。`httpapi/catalog_stats.go:12-32` 写死 `no-store`，没有缓存。概览页每次打开、诊断页都调用。
- `stats.go:57-61` `PresentTrackCount`：Subsonic `getScanStatus`（`subsonic/httpapi/library.go:52-67`）不在扫描时每次 `count(*)` 240 万曲目。
- `library_tracks.go:77-79`：歌曲页不带筛选词时每页 `SELECT count(*) FROM tracks WHERE source_status='present'`。
- `lyrics.go:33-90`：Subsonic `getLyrics(artist,title)` 用包含匹配求出全部命中、排序、拉回 Go，再每 50 首补一次摘要直到找到完全相等的那首；`Intro`、`Track 1` 这类歌名每次 1–5 s。
- `artists_collections.go:13-112`：艺人页专辑列表的计数（`count(*) FROM selected`）和取页各执行一遍完整的 `artistAlbumsSQL` 前缀；大作曲家每次各 0.3–0.5 s。

## 要求

### R1 计数按修订号缓存

- `ReadCatalogStats`、`PresentTrackCount`（扫描状态用）、歌曲页无筛选词的总数，按对应修订号（统计用 `catalog+indexes`，曲目数用 `catalog`）缓存，沿用 browse-cache 的通用缓存规则（后台重建、请求最多等 1 s、重建间隔下限）。
- 概览统计接口的 `Cache-Control: no-store` 保留（浏览器不缓存，服务端缓存）。

### R2 旧版取歌词先查完全相等

- 先只取原值相同、去标点相同两层（走现有 `md5(normalized_value)` 一类的精确索引，`field='track_title'`）的命中，在 Go 里按现有规则比对艺人；两层都没有命中时退回现有的包含匹配路径。返回结果与现在一致（包括规范化差异下的边界情况，以退回路径兜住）。

### R3 艺人页专辑列表一次取页带总数

- 计数与取页合成一条语句（取页加 `count(*) OVER ()`），页越过末尾时再单独计数一次。返回内容、顺序、总数不变。


## 主代理决定（实现后）

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| CR-A1 | 两个计数缓存的等待上限 1 秒、重建间隔 250 毫秒，与浏览缓存相同 | 小曲库写入后立即读得到新值；大曲库的间隔由“上次耗时的两倍”决定（统计约 10–20 秒） |
| CR-A2 | 扫描中的 `getScanStatus` 保留 5 秒 `shortcache`；播放队列的总数仍在快照内现算 | 扫描时修订号一直变，只按修订号缓存会每次重算；队列总数决定 `truncated`，不能用旧值 |
| CR-A3 | 取歌词的前两层匹配全部字段，不限 `track_title` | 原次序按曲目在各字段里的最佳等级排，专辑名、署名完全相同也算第一层；只查标题会选错曲目 |
| CR-A4 | 查询的搜索键不含标点、前两层没有命中时直接返回没有，不再退回包含匹配 | 标题比对键 `textnorm.Text` 就是 `SearchText` 再去掉紧邻标点的空格；搜索键没有标点时，标题键相同的曲目 `track_title` 值必与查询键完全相同，落在第一层。可见差别只在搜索投影落后于当前标题的几秒内：旧写法可能靠包含匹配碰巧找到改名后的曲目 |
| CR-A5 | 候选曲目与投影状态保持左连接，与原写法逐字一致（返工 1） | 实现代理核实：重建期间 `State.Ready()` 要求目标代次等于已发布代次（`catalog/internal/searchindex/state.go:45-49`），搜索走 legacy；曲目处理到新一代时旧代的搜索值一并删除（`batch.go` 的 `writeSubjectChunk`）。内连接实际不会漏曲目，主代理最初给的理由不成立；保留左连接是为了不依赖这两条不变式 |
| CR-A6 | 诊断的统计也走缓存，删掉现算入口；`ListArtistTracks` 照 R3 一并改（返工 1） | 同一类问题一次改完；诊断是统计的另一个调用方 |

## 核实中否掉或暂缓的项

- 歌曲页按艺人排序的“缺投影”分支（`library_tracks.go:141-151`）：这一路还包含本来就没有首位艺人的曲目，不能在投影发布后跳过；要省掉反连接需要在投影里新增排序列，暂缓。
- 歌曲页“随机播放全部”（`library_tracks.go:44-66`）：低频手动操作，2–4 s 可接受；均匀抽样又不扫全表的写法不简单，暂缓。

## 验收

- 单测：R1 缓存命中、修订号变化后重建、并发只算一次。
- 集成：R2——常见歌名、完全相等、只差标点、只差大小写、艺人不符、没有命中各情况与改前结果一致；R3——作曲家与普通艺人、各参与类型、越过末页，与改前一致。
- 规范：`catalog-rest-contracts.md`、`subsonic-endpoints-contracts.md`、`lyrics-contracts.md` 中对应读法的描述。

## 规划决定

- 路线：父任务 D7，用户授权主代理自定。选定者：主代理。
- 选定结果：按 R1–R3 实施，两项暂缓。
- 理由：都只改读法，结果不变；暂缓项投入大、收益低。
