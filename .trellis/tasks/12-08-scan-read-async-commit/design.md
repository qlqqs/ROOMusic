# 设计

## 一、读取阶段与暂存（工作包 A）

### 迁移 0168_scan_staging_unlogged

```sql
ALTER TABLE scan_observations SET UNLOGGED;
CREATE INDEX scan_observations_artwork_scope_idx ON scan_observations
    (scan_run_id, root_id, organization_scope, md5(observation->>'artwork_scope'))
    WHERE (observation ? 'artwork' OR observation ? 'artwork_deferred');
```

- 部分索引只包含已暂存内嵌封面或延迟读取内嵌封面的行，用 `md5` 摘要作为封面范围的定长索引键。`ingest.StageObservation` 的 EXISTS 查询按相同表达式和条件查找，再核对完整的 `artwork_scope`，避免摘要碰撞造成误命中。
- down 迁移：先删索引，再 `SET LOGGED`。
- `SET UNLOGGED` 会重写整张表。正常情况下，没有扫描在跑时暂存表是空的，迁移成本可以忽略。
- 外键：`scan_observations` 引用 `scan_runs`、`library_roots`，不被别的表引用。PostgreSQL 允许不写日志的表引用写日志的表。实现时先确认没有反向引用。
- 其他与暂存同生命周期的表（`scan_held_sources` 等）写入量很小，不改。

### 解析缓存异步提交

```go
// parseCache.write
tx, err := cache.executor.BeginTx(ctx, nil)
// SET LOCAL synchronous_commit = off → INSERT … ON CONFLICT → Commit
```

- 失败路径（Begin、SET、INSERT、Commit 任一步出错）都按现有的 `cache.warn("write")` 处理并回滚，不计数。
- `flushSeen` 与 `cleanup` 不改。

### 目录签名发布

先在 S1 规模的数据上用 `EXPLAIN (ANALYZE, BUFFERS)` 取得执行计划，确认是什么慢：JIT、逐行顺序扫描，还是 jsonb 展开的行数估计。再选修法：

- 改为 `unnest($3::text[], $4::text[])` 两个数组，按主键 `(root_id, directory)` 连接；
- 或者分页写入。

修好后的语句在同一数据规模下不超过 1 秒。

## 二、保存阶段按候选合并写入（工作包 B）

### 结构

`persistCandidate` 的逐碟、逐曲目循环拆成三步：

1. **规划**（纯 Go，不碰数据库）：按碟、按位置遍历候选，生成每首歌的行数据。包括曲目列、观察值、编号（带 ordinal）、文件 ID（带 ordinal）、署名（拆分后带 position）、艺人标签证据。`splitKnownCredits` 需要查已知艺人名，就在规划前一次查出本候选涉及的全部名字（沿用现有的 `creditNames` 缓存语义），不要每首歌各查一次。
2. **腾位**：一条语句按本候选全部来源身份查出被别的曲目持有的身份，只对确有持有者的曲目执行带暂存子查询的更新。语义同现在的 `vacateSourceIdentity`。
3. **写入**：
   - 曲目：新建的一条 `INSERT … SELECT FROM jsonb_to_recordset`，沿用的一条 `UPDATE … FROM jsonb_to_recordset`，核对受影响行数等于沿用数（相当于现在的 `errPlannedTrackMissing`）。新曲目的 UUID 仍在 Go 里生成，保证 `trackIDs` 顺序和现在一致。
   - 子表（`track_observations`、`track_identifiers`、`track_file_ids`、`track_credits`、`artist_tag_evidence`）按差异写入，每张表两条语句：
     - `DELETE … WHERE track_id = ANY($ids) AND NOT EXISTS (新集合中有完全相同的行)`
     - `INSERT … SELECT 新集合 WHERE NOT EXISTS (表中已有完全相同的行)`
     - 比较时按业务列判断是否“完全相同”，可空列用 `IS NOT DISTINCT FROM`。
     - 有唯一约束的表（例如 `(track_id, kind, ordinal)`）：同一个 ordinal 换了值时，要先删旧行再插新行。上面的先删后插顺序已经满足。
   - `track_observations` 的 `scan_run_id`、`observed_at`：实现前先 grep 全部读取方。如果没有代码把它们当作“最近一次扫描”使用，内容不变的行就保留原值；如果有，就对内容不变的行只 `UPDATE` 这两列。结论写进规范。

### 不变的部分

- `loadTrackPlans`、`protectLateReplacements`、`feedback.beginCandidate`、`previousTrackReleases`、`persistRelease`、附件、合并目标、`persistMedium`、碟清理、`LayoutMergedMedia`、字段决定、发行署名、分组依据、`feedback.includeWritten`、返回的 `Changes` 的语义都不变。
- `persistMedium` 每碟一次，次数本来就少，可以保持逐碟调用。

### 风险点

- **语句顺序**：现在是“腾位 → 写曲目”逐首交替。改成先统一腾位、再统一写曲目以后，必须保证同一候选内互换文件名的两首歌不会撞上 `source_identity` 唯一约束。测试必须覆盖这种情况（现有的 `scan_replaced_missing` 和互换类用例）。
- **jsonb 往返**：数值、时间（微秒截断）、空字符串与 NULL 的区分，要与现在逐参数传值时完全一致。
- **候选保存点**：单个候选失败时仍然只回滚它自己的保存点，`CandidateBatch.Persist` 不改。

## 三、测量

沿用 `temp/archive/2026-12-07/scan-save-profile/bench/`（run100k.sh、run2.sh、scan.sh、digest.sh、report.py 等），复制到 `temp/scan-read-async/bench/` 后改路径，不改归档原件。新增 pprof 采集：保存阶段开始后抓 60 秒 CPU profile（应用需开启 pprof 端点或用现有诊断接口，测量时确认）。
