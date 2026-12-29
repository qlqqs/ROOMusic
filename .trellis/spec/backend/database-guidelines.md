# Database Guidelines

本主题分成几份，章节编号沿用拆分前的：

| 文件 | 内容 |
|---|---|
| 本文件 | 数据库归属、查询、事务、连接与反例 |
| [迁移](./database-migration-guidelines.md) | 迁移执行器、回退 SQL 规则，以及各次迁移的说明 |

## Core 0 Database Contract

PostgreSQL 18 is the only required business authority for Core 0. The current
[Compose file](../../../compose.dev.yaml) provides it locally and contains no other
service. Application startup, sessions, scanning, search, and the user-visible
Core 0 loop must not depend on Redis or Meilisearch.

当前实现使用 `database/sql` + `pgx/v5`，迁移通过 `embed.FS` 发现并按版本排序；
未引入 ORM、query generator 或外部迁移工具。启动时执行器在单个事务中取得固定
的 `pg_advisory_xact_lock`（key 为 `0x524f4f4d55534943`，即字符串
`ROOMUSIC` 的稳定命名空间），按 `schema_migrations` 跳过已完成版本，并在
`name`/`checksum` 列保存文件名和原始字节的 lowercase SHA-256。锁是事务级的，
提交、回滚、连接断开或上下文取消都会释放。

## Ownership And Access

Each capability owns its tables, queries, row mappings, and migrations. Another
capability accesses that data through a published application contract or
consumer-owned port, never by importing SQL or querying private tables.

直接写表由 `TestTableOwnership`（`backend/internal/app/table_ownership_test.go`，不连数据库）核对，它从迁移和 Go 源码找出每张表由哪些能力写：

- 一张表出现新的写入方时测试失败。先考虑由负责这张表的能力提供写入函数；确实要在同一事务里直接写，才在 `sharedTables` 登记负责方和这个写入方的理由。
- 表名靠拼接得到的写语句，测试看不出写的是哪张表，在 `dynamicTableWrites` 写明写到哪些表，这些表照样核对归属。优先改成写死表名。
- 名单里已经不成立的条目同样失败，随手删掉。

Planned table families should make ownership visible, for example identity
users/sessions, library roots/scan runs/source observations, catalog release
graph entities, and operations change sets/journal events. Exact names are fixed
by the first reviewed migration, not by this documentation example.

Repository methods return domain or application values, not database row structs.
SQL nullability, driver types, and JSON representation stop at the adapter.

### 管家只读账号的屏蔽清单（2026-12-07）

- 新增凭据类列（密码、令牌、密文、密钥、签名等）或私人正文列（对话、记忆、工具输入输出），必须登记到 `backend/internal/platform/postgres/steward_reader.go` 的 `maskedColumns`，并在迁移里建或更新 `<表>_masked` 视图（屏蔽列换成 `<列>_present` 布尔列）；列名像凭据但不是凭据的，登记到 `steward_reader_integration_test.go` 的放行表并写理由。
- 给屏蔽表加列时同步改 `_masked` 视图；其他视图不得引用屏蔽列；不得新建 `SECURITY DEFINER` 函数。合同测试 `TestPostgreSQLStewardReader` 会发现遗漏。

## Query Rules

- Use explicit columns. Avoid `SELECT *` in application queries and scans.
- Bind every value as a parameter. Dynamic sort/filter choices come from a
  server-owned allowlist, never string concatenation.
- Pass `context.Context` through queries and honor cancellation.
- Bound list and search queries with stable ordering and explicit pagination.
- Avoid N+1 access for Release -> Medium -> Track views; use a bounded query plan
  or batch by IDs, then assemble the typed projection at one owner.
- PostgreSQL basic search is the Core 0 implementation. A future Meilisearch
  adapter is a rebuildable projection and cannot become the write authority.
- Keep query performance observable and add indexes from measured access
  patterns. Do not index every candidate field preemptively.
- 扫描多条待处理项时，筛选、连接、排序和分区使用 `curation_pending_items` 的存储生成列，避免逐行解压 `evidence` 提取小键。生成列按用途命名，例如 `rejudge_operation_id`、`member_release_ids` 和 `local_directory_key`。多表查询用表别名限定生成列。
- 本地整理范围（`curation.readLocalScopeData`）在种子目录和直属非根父目录内迭代求连通。修正范围（`loadCorrectionScopes`）不沿 `artist/` 键连通，也不加载只经艺人键相连的发行；键的写法与索引不变。目录按在库曲目查索引，专辑标签与首轨艺人按预存键的摘要查找并核对全文。边界内脏发行和未就绪发行由 `catalog.LoadLocalScopeReleases` 读取输入，统一用 `localScopeKeys` 现算；只给相连发行加载完整证据。修改键规则、`localAlbumArtist` 或模型层核实条件时，同步核对轻量查询和迁移 0186 的触发器输入（曲目、媒体、发行、专辑观测、字段层，以及 `curation_review_values` 的修正值和范围基表），更新规则版本，并在 `TestPostgreSQLLocalScopeConnectedEvidence` 中对照现算结果。
- uuid 列与 JSON 里取出的编号比较时，把 JSON 一侧转成 uuid（`e.id=(p.evidence->>'x')::uuid`、`e.id=m.id::uuid`），不要把列转成文字（`e.id::text=...`）。列一转文字就用不上主键，规划器会在每个外层行上重建整个集合；对视图（如 `curation_eligible_releases`）比较时，代价是每行整表扫曲目。同理，逐项判断“小集合是否都在全量集合里”写成按编号的 `NOT EXISTS`，不写 `EXCEPT` 全量集合。2026-12-09 自动整理队列查询因此在 2.4 万艺人、9.8 万曲目的库上超过 6 分钟（任务 12-09-curation-db-cpu）。

## Transactions, Revision, And Idempotency

Application use cases define transaction boundaries; individual repositories do
not silently begin and commit independent transactions inside one business
operation.

Directory add, disable, and restore must atomically persist:

1. the resource state and incremented revision;
2. the Change Set state;
3. the Operation Journal event; and
4. the idempotency result or conflict evidence.

Use compare-and-update semantics such as:

```sql
UPDATE library_roots
SET status = $1, revision = revision + 1, updated_at = $2
WHERE id = $3 AND revision = $4;
```

Zero affected rows maps to a classified revision conflict, not an unconditional
retry. An idempotency key is scoped to its operation/actor context and tied to a
canonical request fingerprint. Repeating the same request returns the recorded
result; reusing the key for different input returns a conflict.

指纹必须包含路由中的目标身份（目录停用/恢复为小写 root ID），不能只含请求体。同一幂等键的
请求先在事务内取得该键的事务级 advisory lock，再查记录（READ COMMITTED，使加锁后的查询能看到
前一个持锁事务已提交的记录），因此并发重试只执行一次，其余请求回放已存结果。当前实现见
`backend/internal/library/httpapi/root_operations.go` 的 `beginRootOperation`。

M3 起，发行字段修正、人工归组与撤销（M4 起还有默认版本的设定与问题的核对）使用共同的 `operations.Run`（`backend/internal/operations`）：它自己开启 READ COMMITTED 事务，
取得“操作者 + 幂等键”的事务级 advisory lock（`pg_advisory_xact_lock(int, int)`，类别 `OPER`，与迁移锁、扫描锁、目录操作锁 `ROOT` 互不共用键空间），
查记录并重放或报同键异义，在同一事务里调用拥有业务表的包提供的执行器，再写操作记录，一起提交；业务行引用操作记录的外键是
`DEFERRABLE INITIALLY DEFERRED`（记录在执行器之后才插入）。被拒绝与失败的尝试不写记录。**READ COMMITTED 下带连接的 `SELECT … FOR UPDATE`
等锁之后只重检被锁的行，连接进来的其他行仍取自语句开始时的快照：需要“锁住之后读到别人刚提交的变化”时，锁行与读取分成两条语句。**
规则与测试见[治理合同](./governance-contracts.md)；目录操作与成员管理仍用各自的流程。

**覆盖层模式**：人工修正放在独立的表（`release_corrections`，没有行就是“没有修正”），扫描只写扫描列，读取经视图（`release_effective`）叠加修正，
所以重扫不会覆盖修正是结构保证而不是约定；人工修改版本号 `releases.edit_revision` 只由受控操作递增，扫描从不改它，扫描与人工修改因此互不制造冲突。
迁移 0058（M7 A）在两者之间加了第三层：后台自动整理的值放在 `release_auto_values`，版本号是 `releases.auto_revision`，视图按 人工修正 → 自动层 → 扫描值 取值；
三层互不读写对方的表与版本号，见[自动整理合同](./curation-write-contracts.md#39-分层存储和有效读取)。0058 的回退是有损的，回退之后要做一次完整重扫。
迁移 0120 按来源拆出外部值表，显示顺序为人工、模型、扫描、外部，写入与撤销的归属见[自动整理合同](./curation-write-contracts.md#31-自动字段层)。

迁移 0059、0060（M7 B1）只新增表：`track_identifiers` 归扫描所有（标签里的外部标识，落库时按候选比较并写入差异，见[扫描标签合同](./library-scan-tags.md)）；
`curation_source_settings` 与 `external_links` 归自动整理所有（扫描不写）。回退脚本直接删表：标识可由重扫重建。

迁移 0061（M7 子任务 B2）加 `release_external_artworks` 与 `track_external_lyrics`，同样归自动整理所有、扫描不写；读取时本地的封面与歌词优先。
`<DATA_DIR>/artwork/` 里的文件由 `release_artworks` 与 `release_external_artworks` 两张表共同引用，删文件前要数两张表并持有存储键的锁
（见[自动整理合同第 3.2 节](./curation-write-contracts.md#32-对应封面和歌词)）。回退有损：先解开 `steward_plan_items.operation_id` 对这两类操作的引用，再删标记、表与操作记录。

迁移 0062（M7 子任务 C）加程序层的 `curation_work_states`、`curation_pending_items`、`curation_settings.paused` 与操作类型 `external_link`，都归自动整理所有、扫描不写。
回退有损：解开方案项的引用，删 `external_link`、`group_join` 标记、它建的对应、两张表、`external_link` 操作及其撤销；自动整理做的归组是已有类型，保留。
回退夹具里不要新建 `release_group_change` 操作（回退不删这一类型，快照对不上）。

**迁移 0018（M4，默认版本）**：`release_groups` 增加 `default_release_id`（外键 `ON DELETE SET NULL`，**不约束属于这个组**）与组自己的 `edit_revision`，
并放宽 `operations` 的类型与目标类型约束（约束名不变，先 `DROP` 再 `ADD`）。默认版本不在别处随归组或扫描清除，而是由读取时的排序判断是否生效
（可见且仍在这个组里），所以扫描与归组都不用改组行。加锁顺序与归组一致：先发行行、后组行。规则见[默认版本合同](./default-version-contracts.md)。

**迁移 0019（M4，核对问题）**：新表 `release_issue_reviews`（每个版本每类问题一行，记住核对时的依据），放宽 `operations_type_ck`。核对与修正一样是覆盖层：
扫描从不读写它，依据由读取时比较，依据变了问题就重新计入。核对只锁发行行；撤销时若要写回的前态有核对行（例如撤销“取消核对”），写回的行引用一条更早的操作记录，**先给那条记录加 KEY SHARE 锁、再锁发行行**，
与撤销那条记录的顺序（先 FOR UPDATE 记录、再锁发行行）一致，否则两个撤销交叉时死锁。规则见[核对合同](./issue-review-contracts.md)。

**迁移 0020（M4，认领）**：不新增表，只放宽 `operations_type_ck`（增加 `release_claim`）并建一个部分表达式索引 `operations_claim_source_index`（`after_state #>> '{source,release_id}'`，只含认领与它们的撤销记录），让操作记录能按**来源**发行筛选。认领按“记录 → 发行行（UUID 升序）→ 组行（UUID 升序）”加锁，新版本归入旧版本原来的组，旧版本移进新建的空组（组从不删除）；扫描仍不读写这四类状态。规则见[认领合同](./claim-contracts.md)。

**迁移 0021/0022（M5 P 线，本分支编号）**：独立typed收藏与歌单能力，不借用 `operations.Run`。收藏共用本人集合版本；歌单使用PKEY/PQUO事务锁、间隔键、同事务成功收据与适应撤销。成功收据不随歌单删除，撤销可暂时超过普通10,000首配额；强owner复合外键与引用RESTRICT规则见[本人收藏与歌单合同](./personal-contracts.md)。新增表属于additive迁移，fresh/rerun仍由现有执行器校验，不改既有迁移。

**迁移 0037（②）**：`0037_scan_observation_previous_release.sql` 给 `scan_observations` 增加可空 `previous_release_id UUID`，不加外键或索引；同名 `.down.sql` 删除该暂存列，回退测试版本表含 37。规划保存沿用曲目的原发行，根保存后用于计算被腾空组的专辑收藏转移；已转移收藏不随 down 撤销。合入 main 时已避开 0034 文件过滤、0035 改路径与 0036 响度范围迁移。规则见[扫描流程](./library-scan-pipeline.md)。

Do not hold a database transaction open while walking a library tree or reading
audio tags. Persist scan progress in bounded batches and finalize the scan with
a transaction that applies negative reconciliation only when the outcome is
complete and successful.

## 应用连接与 JIT

应用主连接池和管家只读连接池统一通过 pgx 的 `RuntimeParams["jit"]="off"` 关闭 JIT，业务事务继承连接设置。慢查询仍需用实际规模的执行计划和耗时验证查询形状；禁止调整其他优化器参数、在业务事务执行 `ANALYZE` 或缩小性能夹具。

autovacuum 阈值是存储参数，不在上述禁令内，可以在迁移里按表设置。随曲目数增长的大表使用 `autovacuum_vacuum_scale_factor=0.02`、`autovacuum_analyze_scale_factor=0.02`、`autovacuum_vacuum_insert_scale_factor=0.05`，表清单见迁移 0196；新增同量级的表时在建表迁移里一并设置。

### 扫描保存路径的逐条语句不得带暂存表非索引子查询

扫描保存按曲目或按候选执行的语句，凡引用 `scan_observations`，必须走它的现有索引（主键、`(scan_run_id,root_id,relative_path)`、`(scan_run_id,root_id,organization_scope,relative_path)`、`(scan_run_id,root_id,fingerprint_path)`、`(scan_run_id,root_id,candidate_key)`）。按 `planned_track_id`、`planned_release_id` 等无索引列关联时，暂存表一大，子计划的估算成本就超过 `jit_above_cost`，即使子计划实际不执行，每次执行也要编译 JIT。10 万首曲库再全量扫描时，腾位语句因此平均 5.86 ms × 约 10 万次（合计 586 秒），删空碟语句 10.99 ms × 约 8000 次；首次扫描同一语句约 0.01 ms。写入路径通过以下方式限制扫描范围：

- 候选内先按来源身份唯一索引一次查出需要腾位的持有者，只有存在冲突时才执行更新；仍会沿用的持有者由一次未关联的子查询整组取出，不逐个持有者扫描暂存表。必须先为全部目标腾位，再写新建和沿用的曲目，以支持同一候选内互换文件名。
- 能由规划不变式推出的范围，补上带索引的条件（删空碟语句加 `candidate_key`：`planned_release_id` 只写在获胜候选自己的暂存行上）。
- 不为此新增暂存表索引；新增逐条语句时，用实际规模的 `EXPLAIN` 确认计划走索引、总成本低于 `jit_above_cost`。

## Domain Integrity

- Encode required uniqueness, foreign keys, and lifecycle constraints in
  PostgreSQL as well as domain code where the database can enforce them.
- Use `timestamptz` and UTC instants for persisted time. Presentation timezone
  belongs at the client boundary.
- Store session token hashes only; never store or log the bearer token. Session
  rows include owner, expiry, revocation, and timestamps needed for immediate
  invalidation.
- 曲目 UUID 在同一 root 内随音频内容延续，不随路径改变（阶段 I）：曲目先按当前来源身份（root + 规范化相对路径，
  CUE 另含 sheet、父来源、轨号与起点）匹配；同一来源身份下音频内容指纹变化视为换了内容，新建曲目。改名、移动只在该 root
  遍历完整时，才按指纹（含 CUE 区间）把没有匹配到身份的观察与本轮消失的曲目唯一 1:1 配对、沿用 UUID；歧义、跨 root、
  相似度都不重绑定，遍历不完整或被取消时不重绑定。规则见 [扫描流程](./library-scan-pipeline.md)，测试见[校验矩阵与测试](./library-scan-checks.md)。
- Release UUID 按候选中已有曲目的成员关系延续（严格过半沿用）；`releases.candidate_anchor` 只记录最近一次的位置，
  不参与查找，也不要求唯一。
- Preserve missing sources and derived entities for diagnosis. Core 0 performs
  no automatic physical purge.
- Store provenance for key metadata: current value, source kind, inferred flag,
  scan run, and observation time.
- Store artwork bytes in ROOMusic-managed data storage, not PostgreSQL; persist
  source/hash/MIME/dimensions/storage references.
- Use JSONB only for genuinely variable, versioned evidence or diagnostics.
  Do not hide core identities, relations, revisions, or query-critical fields in
  an untyped JSON document.

## 数据库验证

隔离库、迁移执行器与回退往返的必需测试见[数据库验证](./database-verification.md)。

## Anti-Patterns

- Cross-module joins from arbitrary repositories because all tables share one
  database.
- Long filesystem or network work inside a transaction.
- Last-write-wins updates without an expected revision.
- Redis-backed sessions or Meilisearch-only search in the Core 0 acceptance path.
- Returning raw SQL errors or constraint names to REST clients.
- Treating Operation Journal, scan history, and runtime logs as one table.
- 用 `OR` 把两个可走索引的条件（其中一个是子查询）合进一条 `DELETE`/`UPDATE`：规划器退化为整表顺序扫描 + hashed SubPlan。拆成同一事务内的两条语句（见 `fieldlayers.RefreshReleases`，10 万首时这条语句占全程读盘八成）。查询同理：操作记录按目标、来源筛选（`operations.listFilter`）用 `o.id IN (各路 SELECT … UNION ALL …)` 取 ID 再按主键连回，每路各走自己的索引；30 万条合成记录上计数从整表扫描 171ms 降到 0.5ms（2026-12-20）。
- 全库缺失对账的 ID 临时表填充后须各分析一次，避免按默认行数估计选整表扫。保存批的有界集合用 UUID 数组按主键取快照，复用会话临时表，见 [扫描反馈合同](./scan-feedback-contracts.md)。
- 整表改写规划所依赖的列之后不 `ANALYZE` 就接着查：自动分析有延迟，规划器沿用改写前“该列几乎全空”的统计，把半连接选成逐行重跑子查询的嵌套循环（10 万行 O(n²)，实测整理阶段卡住 13 分钟以上）。`ingest.PlanStagedRoot` 在写候选键、写曲目身份、配对或暂缓之后各执行一次 `ANALYZE scan_observations`（`ingest.AnalyzeScanObservations`），遍历写完暂存、三步对齐之前也执行一次；新增同类批量改写也照此处理。
- 对一批方案或规则逐条写关联子查询，每条都重读整张暂存表或 `tracks`，再用 `IN (a,b)` 连接两列：成本是“方案数 × 曲目数”，且 `IN` 走不了哈希连接。3.8 万首、400 份归组方案要 25 秒（统计过期时 144 秒），线上卡住数小时。改为先展开成集合、一次求出失效的键，两列拆成两个等值连接再 `UNION ALL`；3,192 份方案不到 2 秒（见 `ingest.AlignModelStagingScopes`，规模诊断 `ROOMUSIC_MODEL_GROUPING_ALIGN_SCALE=1`，2026-12-22）。
- 给每轮扫描都会批量改写的列（`tracks.observed_at`）建索引：原本这些更新可走 HOT，加索引后每首曲目每轮都要往 `tracks` 全部索引各插一条并膨胀。扫描收尾查询要按目录或发行走已有索引缩小范围，不按观察时间建索引（12-10 扫描持锁收窄）。
- 在持有 advisory lock 的连接上用客户端 context 超时取消慢语句：pgx 会关闭连接、锁随之丢失。用事务内 `SET LOCAL statement_timeout` 让服务端取消（见 `scan_progress.go writeProgress`、`library.withStagingCleanup`）；要随外部取消中断时，从另一连接 `pg_cancel_backend`（见 `library/scan_interrupt.go`）。

These rules implement the transaction and authority requirements in the
Core 0 PRD（本机归档 `.trellis/tasks/archive/2026-09/08-31-roomusic-core-0-rebuild/prd.md`）.

### 并行测试的统计隔离

同库独立 schema 的测试不得执行不带表名的 `ANALYZE`：它不受 `search_path` 限制，会更新其他测试 schema 的统计。需要夹具统计时使用 `postgrestest.AnalyzeSchema(t, ctx, db, onlyTables...)`：无表名时分析完整当前schema；可选allowlist仅接受当前schema存在的普通表/分区表原始名，全部验证通过后再执行，未知表拒绝且不更新任何统计。表标识符只来自PostgreSQL `format('%I.%I')`，重复表去重。分阶段统计测试用allowlist保留辅助空表reltuples=-1→0断言，不得为规避污染放松断言或改为串行运行。

### I8：纯派生回填批的局部异步提交许可

仅单worker回填**应用批**可选择在该`*sql.Tx`内执行`SET LOCAL synchronous_commit = off`；选择前必须逐项审计写集：只含可从既存权威重建的派生投影及其自身进度/完成代次，二者仍原子提交。崩溃恢复可重做未持久化批，不允许投影和进度分开提交。该许可不是全局默认，也不是必须采用。

M3、扫描、用户写入、治理意图、个人数据、扫描事实和稳定身份权威沿用同步提交。扫描仅适用下述例外。发布事务若刷新收藏也不符合条件。不能仅因函数叫backfill就放行，例如艺人Refresh可能建立身份/名字键并恢复tracks.artist，不可将整条事务视作纯投影。写事务同样继承应用连接的 JIT 设置，不调整 planner 开关或执行业务 ANALYZE。

采用者必须集成测试：同一连接/PID原设置在批事务内变为off，COMMIT后恢复原值；ROLLBACK/取消也恢复，设置失败短路且不提交进度；M3/扫描/用户写者没有此设置。必须记录实际采用范围和未采用理由，不得仅靠mock断言SQL字符串。错误示例：连接池初始化关闭同步提交，或对包含个人解析刷新/扫描事实的事务一概关闭；正确示例：明确纯搜索派生应用批中局部设置并与进度原子提交，用户业务事务仍用默认持久性。

**扫描保存批例外（2026-12-07，qlqq 批准）**：`ingest.BeginCandidateBatch` 的批事务内 `SET LOCAL synchronous_commit = off`。预写日志按顺序落盘，之后任何同步提交（终态、人工写入）落盘时，之前的异步批也已落盘，所以不会有持久化的行引用丢失的批；崩溃最多丢最后约 3×`wal_writer_delay` 内提交的批，这些批的候选状态与目录签名尚未发布（终态事务同步提交），下次扫描按未见文件重写。集成测试 `TestPostgreSQLScanBatchSynchronousCommitScope` 用默认值为 `on` 的连接池核对批内 `off`、批外恢复。

**扫描读取阶段攒批写入例外（2026-12-08，2026-12-28 改为攒批）**。暂存和解析缓存共用 `library.scanWriteBatch`，经 `library.withAsyncCommit` 开启短事务，先执行 `SET LOCAL synchronous_commit = off`，一条语句写入整批后提交。`scan_observations` 为 `UNLOGGED`，但新增观察时的外键检查会锁定持久表 `scan_runs` 与 `library_roots` 的父行并写 WAL，所以仍需异步提交。中断扫描恢复时清除暂存。解析缓存可从源文件重建，命中时核对文件大小、修改时间和解析器版本。断电最多丢失最近约 3 倍 `wal_writer_delay` 窗口内提交的缓存行，下次扫描重新解析。

任一步失败均回滚可用的事务，再按原次序逐条重写。单条暂存失败交给 `pipeline.settleStaged`，单条缓存失败记录 `cache.warn("write")`，缓存提交成功才计数并更新内存。`flushSeen` 和 `cleanup` 沿用同步提交。集成测试使用默认值为 `on` 的连接池，核对暂存与解析缓存 upsert 的事务内为 `off`，并核对同一连接在提交或回滚并回池后重新借用时恢复为 `on`。

**扫描非终态进度例外（2026-12-08）**。`scanFeedback.writeProgress` 复用 `library.withAsyncCommit`，只更新运行中的扫描展示快照，范围包括计数、读标签、整理、保存和写入终态前的最后一次快照。按既有频率刷新，提交后即可见。崩溃可能丢失最近的展示进度，恢复流程会把中断扫描标为未完成。终态、扫描中断记录、诊断、目录签名发布、缺失对账、人工与管家写入继续同步提交。集成测试为扫描连接设置默认值 `on`，用触发器核对非终态进度事务内为 `off`、终态及上述关键写入为 `on`，并核对同一连接提交或回滚后恢复为 `on`。

### 串行回填的计划取证

复用连接的SQL不能只凭新连接一次EXPLAIN判定性能。M5艺人回填曾在第6次从custom转generic后，对热门署名逐条查询tracks，JIT仍为0；必须分清计划切换与JIT成本。诊断先完成未受EXPLAIN扰动的真实串行批，再读取同连接`pg_prepared_statements`计数并对实际prepared语句和实际参数取计划；独立连接回放作对照，保留SQL/SHA/参数及完整提交耗时。原始参数仅允许合成隔离夹具的显式诊断落仓外，不能新增业务原文日志。

按数据密度选等价SQL可以优化，但策略探测上限不能变成业务输出上限。至少覆盖阈值末项改变结果及跨阈值回落，并同时测稀疏/热门/missing：减少热门随机读取可能给稀疏批新增固定扫描成本。计划节点、COMMIT、选批和批间等待分别计时，不拿进程总墙钟误当某阶段时间；所有正式分位数仍取完整提交分布。
