# 播放记录汇总表

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。依据：`temp/scale-review-20261228/reports/subsonic-personal.md`“播放历史页、首页‘最近播放’、`getAlbumList2 type=frequent` 每次都聚合该用户的全部播放记录”一条与 backlog P9。

## 目标

播放记录多的用户（几十万条、十万首不同曲目）打开首页“最近播放”、历史页翻页、Subsonic“常听”时，读取量随“要显示多少”增长，不再每次聚合全部播放记录。返回内容、次序与总数不变。

## 现状（快照 0197dae7，路径省略 `backend/internal/`）

- `listening/history.go:60-67` `historySQL`：`latestTrackPlaysSQL`（`recent.go:110-111`，`DISTINCT ON (track_id)` 全部记录）外层按 `played_at DESC, track_id ASC` 排序取 `LIMIT/OFFSET`，另算 `count(DISTINCT track_id)` 和每首的播放次数。单人 50 万条、10 万首时每页两遍全量索引扫描，约 0.3–1 s。
- `listening/recent.go:115-139` `lastPlays`：同样先 `DISTINCT ON` 全部记录再排序取一批（游标为最后播放时间加曲目 ID）。
- `listening/albums.go:33-51` `frequentAlbumIDs`：`plays` CTE 对全部记录计数后再联接曲目事实。
- 写入方：`listening/service.go:111` 插入、`service.go:154` 清空本人历史、`history.go:123` 删除一首的全部记录、`catalog/ingest/remove_root_references.go:19` 移除音乐根时删除；`play_history.track_id` 不级联删除（0016 注释）。

## 要求

### R1 汇总表

- 新表 `play_history_track_stats(user_id, track_id, play_count, last_played_at, PRIMARY KEY (user_id, track_id))`，索引 `(user_id, last_played_at DESC, track_id)`。`user_id` 随用户级联删除；`track_id` 与 `play_history` 一致，不级联。
- `play_history` 上用语句级触发器加转换表维护（插入、删除、更新三种，写法同 0177、0179）：插入时累加次数、取较大的最后播放时间；删除时按剩余记录重算受影响的 (user_id, track_id)（只重算转换表里出现的组，剩余为 0 时删除汇总行）；更新（改 `track_id`、`played_at`、`user_id` 的少见情况）按新旧两边各重算。
- 汇总值的定义与现在的读取完全相同：次数为该用户该曲目的记录数，最后播放时间为最大的 `played_at`；若现读取带有过滤条件（实现时核对），汇总按同样条件计算。
- 回填在迁移里一条 `INSERT … SELECT … GROUP BY` 完成（理由见 LS-A1）；迁移注释写明 200 万条记录时的耗时估计。
- 归属：表登记到 `listening` 包（`TestTableOwnership`）。

### R2 读取改读汇总表

- `historySQL`、`lastPlays`、`frequentAlbumIDs` 改读汇总表：历史页按索引取页、总数为该用户汇总行数、每首次数直接读出；`lastPlays` 沿索引按游标读；`frequent` 的计数改读汇总表。次序、并列时的先后、总数与改前逐条相同。

### 迁移

- 一条迁移，编号取基线最新号加一（合入集成分支时按顺序重排），附 `.down.sql`（删触发器、函数、表）。开头 `SET CONSTRAINTS ALL IMMEDIATE;`。

## 主代理决定

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| LS-A1 | 回填放在迁移里一次完成，不做后台分页任务 | 播放记录随收听增长、不随曲库线性增长，大库规则第 1 条针对的是全库计算；200 万条记录的分组插入在几秒内完成；后台任务要在回填完成前保留旧的读取路径，两套读法并存得不偿失 |
| LS-A2 | 汇总表用触发器维护，不由写入方显式更新 | 写入方分散在三个包里（含移除音乐根），触发器能覆盖全部写法，与 0177、0179 一致 |


## 主代理决定（实现后）

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| LS-A3 | 汇总表的归属写在 `listening-contracts.md` 与目录结构说明里，不登记进 `TestTableOwnership` | 门禁只统计 Go 代码里的写语句，只由触发器写的表登记了反而报错 |
| LS-A4 | 接受多一个 `track_id` 索引、外键在回填之后加 | 删除曲目时要按 `track_id` 核对外键，与 0177 同理；外键后加是一次联接核对，不逐行检查 |
| LS-A5 | 更新触发器对新的一组用累加、对旧的一组重算 | 结果与两边都重算相同；新组还没有汇总行时，不会与并发插入互相覆盖 |
| LS-A6 | 接受清空历史多花约 0.4–0.5 秒（每 20 万条） | 清空是少见操作；换来历史页、最近播放、常听不再聚合全部记录 |
| LS-A7 | 主代理补改 `subsonic-endpoints-contracts.md` 的 `frequent` 读法与 `directory-structure.md` 的归属 | 实现代理受改动范围限制没有改，原文已与代码不符 |

## 验收

- 集成：
  - 一致性：随机插入、删除一首、清空本人、移除音乐根、并发插入同一首之后，汇总表与按 `play_history` 现算的分组结果逐行相同。
  - 历史页、最近播放（含翻到第二批）、Subsonic `getAlbumList2 type=frequent` 的结果与改前逐条相同（同一夹具，参照查询写在测试里），含同一时刻播放的并列曲目。
  - 迁移升级时回填正确；回退、再升级；`rollbackFixtures` 与写死迁移号的样本按 agent-guide 处理。
  - `EXPLAIN`（小样本）：历史页不再出现对 `play_history` 的全量扫描。
- 规范：`listening-contracts.md`（汇总表、触发器、读取方式）、`database-migration-guidelines.md`（迁移清单一行）、表归属。

## 不做

- 不改播放计次规则、历史页与接口的形状、前端。
