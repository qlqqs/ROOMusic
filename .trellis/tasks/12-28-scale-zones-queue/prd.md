# 播放区队列省读与省写

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。依据：`temp/scale-review-20261228/reports/runtime-bg.md`、`subsonic-personal.md` 与 backlog R3、R10、P11。

## 目标

播放区命令、客户端保存播放队列和位置保存的代价随“改了什么”增长，不再随队列长度（上限 `queue.MaxQueueEntries` = 1 万）增长。队列内容、条目次序、播放行为与各接口返回不变。

## 现状（快照 0197dae7，路径省略 `backend/internal/`）

- `zones/service.go:254-274` `loadSummaries`：按 1000 个一批调用 `catalog.LoadTrackSummaries`，读整条队列的曲目摘要。全包 26 处调用，几乎都传整条队列（`commands.go:94` 每条命令一次，且在 `z.mu` 内；另有 `next_rebuild.go:20`、`outputs.go`、`render_runtime.go`、`output_lifecycle.go`、`devices.go`、`groups.go` 等）。1 万条的队列每条命令、每次换曲都要读 10 批摘要。
- `zones/client_queue.go:16-29` `SaveClientQueue`：Subsonic `savePlayQueue`（`subsonic/httpapi/play_queue.go:15-50`）每次都发 `replace_queue`，`store_entries.go:93` 起 `ReplaceEntries` 先删后插整条队列；客户端在换曲、暂停时频繁调用，队列没变也整队重写、换新条目 ID、推进队列修订号。
- `zones/store.go:141-148` `writeZoneState`：每次写播放区状态都把 `history`、`shuffle_bag` 两个 uuid 数组（各最多 1 万个，进 TOAST）整份写回，只改位置、暂停、设置时也一样。
- `subsonic/httpapi/play_queue.go:53-75` `getPlayQueue`：`LatestQueue`（`client_queue.go:69`）读一遍摘要，`queueSongs`（`jukebox.go:241`）再按 `LoadBrowseTracks` 读一遍；第一遍可由 R1 的复用省掉。
- `catalog.TrackSummary`（`catalog/track_summary.go:27`）不含个人状态；来源有 `track_effective`、`media`、`track_display_durations`（读 `track_analyses`）、发行摘要（封面、`attention_count` 等）。

## 要求

### R1 队列摘要按读取修订号复用

- `zones.Service` 持有一份进程内摘要缓存（曲目 ID → `TrackSummary`），附带建立时的读取修订号。`loadSummaries` 先读一次 `catalog_read_versions`，修订号与缓存相同时只为缓存里没有的 ID 查库；不同时清空后重读。全部 26 处调用不改签名、不改结果。
- 修订号取哪些域：按 0179 的“表 → 域”清单，核对 `loadTrackSummariesSQL` 及其视图读到的全部表，键里放这些表所属的全部域；`track_embeddings`（`sonic`）不进摘要就不放进键，免得分析期间每存一首就清空。结论写进报告。
- 缓存条目上限 5 万首，超过时清空重建；缓存只在 `zones` 包内，不跨用户泄露个人数据（摘要本身不含个人状态）。
- 返回给调用方的摘要与改前逐字段相同（调用方会改动的字段照旧先复制，见 `cloneTrack`）。
- 已删除曲目的“缺失”判断不受影响：删除会推进 `catalog`，缓存随之清空。

### R2 客户端保存同一队列不整队替换

- `SaveClientQueue` 收到的曲目序列与该播放区当前队列的曲目序列完全相同（长度、次序一致，ID 不区分大小写）时，不发 `replace_queue`：条目与条目 ID 不变、队列修订号不变，只更新当前条目（按下标对应到现有条目）、位置、保存时间，播放区修订号照常推进并发布播放区变化。
- 序列不同、清空队列时行为不变。
- `getPlayQueue` 的 `changed`、`changedBy`、`current`、`position` 与改前一致（`changed` 仍来自保存时间）。

### R3 只改位置时不重写历史与随机袋

- `writeZoneState` 只在 `history`、`shuffle_bag` 相对写入前的状态有变化时才写这两列；没变化时 `UPDATE` 不出现这两列，TOAST 里的数组不被重写。其余列与条件不变。

## 主代理决定

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| ZQ-A1 | 客户端保存同一队列时保留原条目 ID、不推进队列修订号（R2） | 队列没变；原写法每次换新条目 ID，网页端会收到一次“整队替换”并重绘，改后只收到播放区变化，更符合实际 |
| ZQ-A2 | 摘要缓存不分用户、不进个人状态，键用读取修订号而不是时间 | 摘要本身不含个人状态；修订号能精确反映目录变化，不引入新的滞后 |
| ZQ-A3 | 修订号键取 `catalog+indexes+merge_inputs+inbox`，不为提高命中率拆域 | 显示时长读 `track_analyses`（`merge`），关注数读收件箱（`inbox`）；去掉会让它们滞后。分析、整理进行中命中率低，此时代价与改前相同再加一条修订号查询；analysis-queue 让多数分析写入不再推进 `merge`，会改善一部分 |
| ZQ-A4 | `UpdateZone` 显式传写入前状态，历史与随机袋只在相对它有变化时写 | 调用方不用自己判断，也不会漏写。提交已生效而调用方收到错误时，库里两列可能比内存新一步，直到两列下次变化；影响只是重启后历史或随机袋差一步 |

## 验收

- 单测：缓存命中时不查库、修订号变化时清空重读、超过上限清空、只查缓存里没有的 ID；`SaveClientQueue` 判定“同一序列”（大小写、长度、次序）；`writeZoneState` 在数组不变时生成的语句不含 `history`、`shuffle_bag`。
- 集成：
  - 1 万条队列连续发 20 条播放控制命令，摘要查询只发生在首条（语句计数或 `pg_stat_statements` 之外的计数手段）；中途改一首曲目的标题（推进 `catalog`）后下一条命令返回新标题；删除一首后缺失判断照旧。
  - Subsonic `savePlayQueue` 同一序列保存两次：`playback_queue_entries` 的行不变（条目 ID、`ctid` 或 `xmin` 不变）、队列修订号不变，`getPlayQueue` 返回新的当前曲目、位置与 `changed`；换一个序列时整队替换，与改前一致。
  - 只改位置时 `playback_zones` 的 `history`、`shuffle_bag` 不被重写（可比对 TOAST 表的 `n_tup_ins` 前后差，或语句记录）。
  - 现有 zones、Subsonic 播放队列相关用例通过。
- 规范：`playback-zone-service-contracts.md`（摘要复用、保存同一队列）、`zones-data-contracts.md`（状态写入的列）、`subsonic-endpoints-contracts.md`（`savePlayQueue` 同一序列不替换）。

## 不做

- 不改队列上限、命令集合、事件格式与前端。
- 不改 `queueSongs` 的 `LoadBrowseTracks`（字段比摘要多，另读一遍是合理的）。
