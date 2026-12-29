# 后台分析调度与进度省读

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。依据：`temp/scale-review-20261228/reports/runtime-bg.md` 与 backlog R1、R4、R6、R12（X3、C18）。

## 目标

全库响度与声音分析要跑几个月；这期间不再每派 100 首就整读三张 240 万行的表，不再因为每次保存响度就让合并巡检、队列投影、收件箱缓存失效，进度显示不再每半分钟做一次全库聚合。分析结果（哪些曲目被分析、结果内容）与改前相同。

## 现状（快照 0197dae7，路径省略 `backend/internal/`）

- `playback/analysis_worker.go:317-341` `backgroundCandidates`：页用完才重查，每页 100 首（`:329`）；`catalog/track_analysis.go:91-144` `ListAnalysisCandidates` 把 `tracks`、`media`、`library_roots` 与 `track_analyses`、`track_embeddings` 整体连接，按 `(两项都缺 DESC, has_loudness, 是否 CUE, release_id, disc, position, id)` 排序取前 N，没有索引能直接给出这个顺序。页只在版本变化或扫描进行中（`:301-303`）时丢弃。
- `migrations/0179_read_background.sql:81`：`track_analyses` 的插入、更新语句级触发器推进 `merge` 读取修订号（0187 只在改基时跳过更新）。合并比较经显示时长读分析结果（`catalog/comparison.go:81`，`track_display_durations`，0036、0123），只有解码时长与扫描时长相差超过阈值时显示时长才变。受影响的消费方：`curation/release_merge_discovery.go:273-299`、`curation/program/queue_projection.go:373-382`、`curation/progress.go:146-168`、`inbox/inbox.go:77-82`。
- `catalog/track_analysis.go:210-277`：进度缓存 30 s；`AnalysisProgress` 全库连接聚合；剩余时间子查询按 `analyzed_at` 过滤 `track_embeddings`，`(model, analyzed_at)` 上没有索引。`playback/analysis_worker.go:246-251` 每处理 100 首绕过缓存直接查一次。
- `migrations/0033_track_analyses.sql`：`waveform BYTEA` 最多 1000 字节，低于 TOAST 阈值，内联在主表（约 2.6 GB）。

## 要求

### R1 候选大页

- 后台候选每页 2000 首。
- 页在下列情况丢弃重查：分析器版本变化（现有）、候选筛选条件变化（响度开关、模型、标签版本）、扫描进行中（现有）、扫描标记（`catalog.ChangedScanTimeSQL`）变化。扫描标记每分钟最多读一次。
- 派发前按主键复核：从页里取下一批（不超过工作位数）时，先用现有的 `Only` 路径（`ListAnalysisCandidates` 带 `filter.Only`）确认它们仍需分析，已不需要或已缺失的跳过。
- 同一快照里的先后规则不变；只是快照刷新的时机从“每 100 首”变为“页用完、扫描标记变化或筛选条件变化时”。

### R2 合并修订号只随显示时长变化

- 先用 grep 列出 `merge` 读取修订号的全部消费方及它们读到的 `track_analyses` 列，写进报告。若只经显示时长读取，`track_analyses` 的插入、更新触发器改为：只有本语句让某首曲目的显示时长变化时才推进 `merge`（与改前比较 `OLD` 与 `NEW`；插入时与“没有分析结果”时的显示时长比较）。删除与清空仍按现在推进。若还有消费方读别的列，这些列变化时也照常推进。
- 显示时长的表达式只定义一处（SQL 函数），`track_display_durations` 视图与触发器都调用它；视图结果不变。
- 用语句级触发器加转换表写（与 0177、0179 同类），不用逐行触发器；0187 的改基跳过保留。

### R3 进度省读

- 工作者的进度日志改为每 1000 首记一次，并走 `AnalysisProgressCache`。
- 进度缓存 30 s 改为 120 s（父任务 A14），状态仍现算。前端轮询间隔不改。
- 迁移加索引 `track_embeddings (model, analyzed_at)`，剩余时间子查询用上它（小样本 `EXPLAIN` 确认）。

### R4 波形移出主表

- 迁移：`ALTER TABLE track_analyses ALTER COLUMN waveform SET STORAGE EXTERNAL`，并设 `toast_tuple_target = 256`。不重写表，不回填；之后新写和更新的行自然移出。`LoadTrackAnalysis` 读波形的结果不变。

### 迁移

- 一条迁移，临时编号 0199（合入集成分支时按顺序重排），附 `.down.sql`（恢复原触发器、删索引、恢复存储参数）。开头 `SET CONSTRAINTS ALL IMMEDIATE;`。写明 20 万张时建索引的代价（约 240 万行，按 `(text, timestamptz)` 估索引大小与耗时）。

## 主代理决定

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| AQ-A1 | 默认工作位仍为 1，单趟解码与常驻推理进程不做（父任务 A13） | 改默认会改变 NAS 的 CPU 占用；设置页已能调；后两项改动面大 |
| AQ-A2 | 进度计数最多滞后 2 分钟（父任务 A14） | 分析要跑几个月；状态仍现算 |
| AQ-A3 | R4 不用 `toast_tuple_target`，改为 `track_analyses` 覆盖索引 `track_analyses_state_idx`，首列 `analyzed_at` | 行约 1 KB，低于约 2 KB 的 TOAST 阈值，调参数无效（实测）；覆盖索引让取候选、进度与重试期限不读带波形的主表。首列 `analyzed_at` 与写入顺序一致，分析进行中（未清理）也走 Index Only Scan；首列 `track_id` 时规划器退回顺序扫描。代价：240 万行约 310–400 MB，升级时建索引约 20–60 秒 |
| AQ-A4 | `track_embeddings` 的 `(model, analyzed_at)` 索引换成覆盖索引 `track_embeddings_state_idx`，键只用 `analyzed_at`，`model` 放进 `INCLUDE`；只留这一个 | 声音开启时候选与进度原要整读约 2.9 GB 的向量主表。键 `(model, analyzed_at)` 加 `INCLUDE` 时分析进行中只有 8/18 次走 Index Only Scan（多列键的顺序相关性被打折），单列键 32/32 次；剩余时间查询不变差。代价：240 万行约 470 MB（普通索引约 140 MB），建索引约 25–70 秒 |

## 验收

- 单测：页失效的各条件（版本、筛选、扫描进行中、扫描标记变化、每分钟最多读一次标记）；派发前复核跳过已不需要的曲目；进度日志每 1000 首一次。
- 集成：
  - 同一合成曲库，用大页与原来 100 首一页各跑一遍调度（可以用测试里可调的页大小），处理的曲目集合与结果相同；中途扫描删掉页里的曲目时不撞外键、不进入一分钟退避。
  - 合并修订号：保存一首显示时长不变的响度结果不推进 `merge`；显示时长改变（解码时长与扫描时长差超过阈值）时推进；删除分析结果推进；改基时不推进（0187）；`track_display_durations` 视图在改前改后的结果逐行相同。
  - 剩余时间子查询用上新索引（小样本 `EXPLAIN`）。
  - 迁移升级、回退、再升级；`rollbackFixtures` 与写死迁移号的样本按 agent-guide 处理。
- 规范：`audio-analysis-contracts.md`（候选页、复核、进度缓存）、`database-migration-guidelines.md`（新迁移一行）、读取修订号的规范里 `track_analyses` 的推进条件（实现时 grep `catalog_read_versions` 所在规范）。

## 不做

- 不改分析算法、结果格式、默认工作位、前端轮询间隔与进度接口的形状。
