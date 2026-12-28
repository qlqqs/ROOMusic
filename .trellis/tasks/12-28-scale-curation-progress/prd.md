# 整理进度与列表

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。

## 目标

20 万张专辑、几百万条整理工作状态时，打开后台队列页、整理进度页、未匹配与冲突列表不再让数据库长期占满一到两个核；整理主循环里的小查询都走索引；外部来源文件缓存的每日清理不再把几十 GB 文件全部读一遍。只改读法和缓存，不改任何整理结论和排序。

## 现状（快照 0197dae7，路径省略 `backend/internal/`）

- `app/background_queues.go:36-97`：后台队列接口每次请求都执行 `QueueProgress`（`curation/program/queue_progress.go:196-228`，对每个科目跑一遍 `queueCandidates` 计数，`queue_query.go:29-71`）、`RedoModelStatus`、`ModelQueueCounts`、`ArtistWebQueue` 和分析进度，没有缓存也没有单飞；前端 `features/background/hooks/use-background-queues.ts` 定时轮询；管家工具 `get_background_queues` 走同一路径。首轮整理期间歌词、声纹各有约 240 万条待做行，每次计数都要全部连接视图后再数。
- `curation/progress.go:78-144` `readProgress`：对全部可见发行聚合匹配结果并完整计数修正范围；`curation/httpapi/handlers.go:39` 只缓存 5 秒。
- 主循环里没有对应索引的查询：`curation/correction_reverify.go:21,55`（非 done 行 `verify_version=0` 分支）、`program/queue_progress.go:86-105`（`nextDelay` 的 `query_error` 分支）、`program/queue_worker.go:555-566`（`wakeSourceWaits` 第二条 UPDATE）、`program/queue_changes.go:104`（`subject='artist_media' AND queue_release_id=ANY($1)` 不带 `needs_work`，部分索引用不上）。
- `curation/unmatched.go:17`、`curation/match_results.go:305`：未匹配、冲突列表先把全部行连同 `m.*`、候选、`result#>'{match_snapshot,pages}'` 整列 JSONB 展开，再计数和 OFFSET；`curation/release_dismissal.go:18` 按 `operation_type` 过滤 `operations`，没有可用索引。
- `sources/cache.go:153-181` `clean`：启动时和每 24 小时把来源缓存目录下每个文件整份读出并 JSON 解码，只为看 `expires_at`；`lookup`（`:58-78`）在持有来源锁时读文件，同一来源的缓存查询互相排队。

## 要求

### R1 后台队列与整理进度共用短时缓存

- 后台队列接口与管家工具 `get_background_queues` 共用一份结果缓存：30 秒内复用，同时到达的请求单飞合并。
- 整理进度（`readProgress` 及其调用方）缓存从 5 秒放宽到 30 秒并加单飞。
- 手动触发的操作（开始、暂停、重做、手动重查）提交后让对应缓存立即失效，保证用户点完按钮看到的是新状态。
- 计数口径不变。

### R2 主循环查询补索引

- 对上面四处查询逐条用 `EXPLAIN`（小样本测试库）确认现在是顺序扫描或用不上部分索引，再补最小的部分索引或在查询里补上能让现有部分索引生效的条件（例如 `queue_changes.go:104` 加 `needs_work` 前要确认语义不变；语义会变就加索引）。
- 新索引放一条迁移（编号取基线最新号加一，合入集成分支时按顺序重排），附 `.down.sql`；工作状态表约 350–550 万行，索引要是部分索引，写明 20 万张时的建索引代价估计。

### R3 未匹配、冲突列表先取键再分页

- 计数与 OFFSET 只在键和排序列上做；`m.*`、候选、快照页等重列只为当前页的行读取。返回内容、顺序、总数不变。
- 给 `operations` 加 `(target_id) WHERE operation_type='curation_match_dismissal'` 这类部分索引（以实际查询为准），并入 R2 的迁移。

### R4 来源文件缓存清理只读头部

- `clean` 不再整份读文件：只读文件开头一小段，流式解码到 `expires_at` 为止（`entry` 的字段顺序里 `body` 在最后，现有文件都适用）；读不出 `expires_at` 的文件照旧整份读一次判断。
- `lookup` 先在锁内查失败表，释放锁后再读文件（写入是改名替换，读不加锁也只会读到完整的旧文件或新文件）。

## 验收

- 单测：后台队列缓存——30 秒内第二次请求不再查询；并发请求只算一次；手动操作后失效。整理进度缓存同理。
- 单测：`clean` 对新旧格式文件、损坏文件、未过期与已过期文件的判断与改前一致；`lookup` 并发读不再串行（可用计时或锁探针）。
- 集成：未匹配、冲突列表分页、总数与改前一致的对照用例（含筛选、排序、越过末页）；新迁移往返；迁移号样本同步。
- R2 每条查询在报告里附改前改后的计划摘要（小样本即可）。
- 规范：`curation-admin-contracts.md`、`curation-match-results-contracts.md` 中进度、列表读法的描述；`sources-contracts.md` 中缓存清理的描述。

## 不做

- 不改 `external_snapshots` 的保留（要先厘清引用关系，另议）。
- 不改全部重做的阶段与轮询（ADR 0011、0013 的设计，另议）。
- 不改领取顺序、投影触发（归 `12-28-scale-curation-queue`）。

## 规划决定

- 路线：父任务 D7，用户授权主代理自定。选定者：主代理。
- 选定结果：按 R1–R4 实施。
- 理由：都只改读法与缓存；进度数字最多晚 30 秒，手动操作后立即失效，用户看不出差别。

## 主代理决定（实现后）

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| CP-A1 | 两份缓存的键加一个轻量标记：整理设置、开启者的管家设置（模型是否配好）、来源与插件、扫描开始与结束的更新时间；标记一变就重建。计数、预计时间、每日上限、模型暂停等运行时状态仍可晚 30 秒 | 实现初稿只在整理管理接口写入后失效，配好模型、装卸插件、开始扫描之后的最多 30 秒里仍显示旧状态；这些是用户自己刚做的操作，要立即看到。用标记而不是在各模块接失效通知，省去跨模块的装配 |
| CP-A2 | 接受：来源缓存里正文损坏、头部完整的文件按过期时间处理，过期即删 | 原来整份解码失败只记日志并保留，坏文件永远留着；查询一直把它当未命中，删除不影响结果 |
| CP-A3 | 接受：0199 的四个部分索引在 20 万张时建索引约 1–2 分钟（推算） | 迁移在升级时一次性执行；发版说明里写明大曲库升级要多等几分钟 |
