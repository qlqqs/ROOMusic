# 后台分析调度与进度省读：设计

路径省略 `backend/internal/`，迁移在 `backend/migrations/`。

## R1 候选大页

现状（`playback/analysis_worker.go:317-341`）：`w.page` 非空且分析器版本不变就复用；扫描进行中丢页；页用完才读扫描标记并重查 100 首。

改后：

- 页大小改为包内常量 `backgroundPageSize = 2000`，测试可调。
- 记下取页时的筛选条件（响度开关、模型、标签版本，即 `AnalysisCandidateFilter` 里决定候选集合的字段），与当前不同就丢页。
- 扫描标记（`catalog.ChangedScanTimeSQL`）在有页时也要核对，但每分钟最多读一次：记 `markerCheckedAt`，过了一分钟再读，与取页时的标记不同就丢页重查。页用完时照旧读标记，`exhausted` 的判断不变。
- 派发前复核：从页里取下一批（不超过工作位数）时，用现有 `Only` 路径（`ListAnalysisCandidates(ctx, version, n, filter{Only: ids})`）按主键确认仍需分析；已不需要或已缺失的直接从页里去掉，不派发、不计失败、不进入退避。复核与取页用同一个分析器版本。
- 先后规则只在一次取页的快照里成立，与改前每 100 首刷新一次相比，只是刷新时机变了；页内次序不变。

## R2 合并修订号只随显示时长变化

现状：0179 给 `track_analyses` 建了插入、更新、删除、清空四个语句级触发器，函数 `catalog_queue_read_change('merge')` 只要转换表非空就登记；0187 给更新触发器加了 `WHEN (current_setting('roomusic.tag_writeback_rebase', true) IS DISTINCT FROM 'on')`。提交时 `catalog_publish_read_change` 取全局咨询锁 `(1380209201, 1)` 分配新修订号，所以每保存一首分析结果都要在提交时排一次全局锁，并让以 `merge` 为键的缓存（合并巡检、队列投影、整理进度、收件箱）全部失效。

前提调查（实现第一步，写进报告）：grep `merge` 修订号的全部消费方（`catalog_read_versions`、`ReadRevision`、`"merge"` 等），逐个列出它们经哪些视图或表读到 `track_analyses` 的哪些列。已知合并比较经 `track_display_durations` 读（`catalog/comparison.go:81`）。只有全部消费方都只经显示时长读取时，才按下面改；有消费方读别的列，就把那些列也纳入“变化才推进”的比较。

显示时长的单一定义：

- 0036 的扫描时长表达式（现在是 0123 改名后的 `track_scanned_durations` 视图）读 `tracks` 的 `duration_seconds`、`content_fingerprint`、`source_size`、`source_modified_at`、`cue_index_frames`、`cue_end_frames`，以及 `track_analyses` 的 `status`、`duration_ms` 和同名的五个来源列。
- 新建 `catalog_scanned_duration_seconds(...)`：`LANGUAGE sql IMMUTABLE PARALLEL SAFE`，不设 `STRICT`，参数全部用标量（不用整行类型），函数体是单个表达式，让规划器内联。`track_scanned_durations` 用 `CREATE OR REPLACE VIEW` 改为调用它，列名、类型和结果都不变。用小样本 `EXPLAIN VERBOSE` 确认视图展开后没有函数调用。
- `track_display_durations`（0123，按字段层覆盖）不改。

触发器：

- 插入：`REFERENCING NEW TABLE`，新行与 `tracks` 连接，比较“用新行算的扫描时长”和“没有分析结果时的扫描时长”（即 `tracks.duration_seconds`），任一首不同（`IS DISTINCT FROM`）才登记 `merge`。
- 更新：`REFERENCING OLD TABLE ... NEW TABLE`，按 `track_id` 对齐新旧行，与 `tracks` 连接，新旧扫描时长任一首不同才登记；保留 0187 的 `WHEN` 改基跳过。改 `track_id` 的更新按“旧曲目失去结果、新曲目得到结果”两边各比一次（实际代码不改 `track_id`，按主键对齐即可，但不能因此漏推进）。
- 删除、清空：不变。
- 只比扫描时长、不看字段层覆盖：覆盖存在时多推进一次无害，少推进才会出错。
- 其他表的触发器与 `catalog_queue_read_change` 本身不改。

## R3 进度省读

- `playback/analysis_worker.go:246-251` 每 100 首直接查一次进度，改为每 1000 首记一次，并经 `AnalysisProgressCache`。
- `catalog/track_analysis.go` 进度缓存 TTL 30 s → 120 s（父任务 A14）。
- 迁移加 `CREATE INDEX track_embeddings_model_analyzed_at_idx ON track_embeddings (model, analyzed_at)`；剩余时间子查询的条件写成能用上它的形式（`model = $1 AND analyzed_at >= $2`），小样本 `EXPLAIN` 确认。20 万张约 240 万行，按 `(text, timestamptz)` 估约 100 MB、普通盘上建索引约 10–30 s，写进迁移注释。

## R4 波形移出主表

- `ALTER TABLE track_analyses ALTER COLUMN waveform SET STORAGE EXTERNAL`，`ALTER TABLE track_analyses SET (toast_tuple_target = 256)`。两者都只改目录，不重写表；之后新写或更新的行按新参数存放，旧行不动。
- 读波形的接口结果不变。
- 已有的行不改写（迁移不做整表改写，见迁移规范“大库规则”）；全库分析要跑几个月，大库的大部分结果会在迁移之后写入，自然按新参数存放。
- 分析结果用 `INSERT ... ON CONFLICT DO UPDATE` 写入时，插入与更新两个语句级触发器都会触发，转换表分别只含插入的行和更新的行，R2 的两个触发器各管各的。

## 迁移

- 一条迁移，临时编号 0199，开头 `SET CONSTRAINTS ALL IMMEDIATE;`。内容：显示时长函数、视图改调函数、`track_analyses` 插入与更新触发器替换、`track_embeddings` 索引、波形存储参数。
- `.down.sql`：恢复 0179/0187 的原触发器（含 0187 的 `WHEN`）、视图恢复原表达式、删函数、删索引、恢复 `waveform` 的 `STORAGE EXTENDED`（`bytea` 的默认），`RESET (toast_tuple_target)`。
- `rollbackFixtures` 与写死迁移号的样本由测试代理按 agent-guide 处理。

## 兼容与回退

- 不改接口形状、分析结果和前端；页大小回到 100、触发器换回原样即恢复原行为。
