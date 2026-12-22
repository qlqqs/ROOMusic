# Database Guidelines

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
- 本地整理范围（`curation.loadLocalScopes`）在种子目录和直属非根父目录内迭代求连通。目录按在库曲目查索引，专辑标签与首轨艺人按预存键的摘要查找并核对全文。边界内脏发行和未就绪发行由 `catalog.LoadLocalScopeReleases` 读取输入，统一用 `localScopeKeys` 现算；只给相连发行加载完整证据。修改键规则、`localAlbumArtist` 或模型层核实条件时，同步核对轻量查询和迁移 0186 的触发器输入（曲目、媒体、发行、专辑观测、字段层，以及 `curation_review_values` 的修正值和范围基表），更新规则版本，并在 `TestPostgreSQLLocalScopeConnectedEvidence` 中对照现算结果。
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
三层互不读写对方的表与版本号，见[自动整理合同](./curation-contracts.md)。0058 的回退是有损的，回退之后要做一次完整重扫（该合同第 2 节）。
迁移 0120 按来源拆出外部值表，显示顺序为人工、模型、扫描、外部，写入与撤销的归属见[自动整理合同](./curation-contracts.md#31-自动字段层)。

迁移 0059、0060（M7 B1）只新增表：`track_identifiers` 归扫描所有（标签里的外部标识，落库时按候选比较并写入差异，见[扫描标签合同](./library-scan-tags.md)）；
`curation_source_settings` 与 `external_links` 归自动整理所有（扫描不写）。回退脚本直接删表：标识可由重扫重建。

迁移 0061（M7 子任务 B2）加 `release_external_artworks` 与 `track_external_lyrics`，同样归自动整理所有、扫描不写；读取时本地的封面与歌词优先。
`<DATA_DIR>/artwork/` 里的文件由 `release_artworks` 与 `release_external_artworks` 两张表共同引用，删文件前要数两张表并持有存储键的锁
（见[自动整理合同](./curation-contracts.md)第 14.3 节）。回退有损：先解开 `steward_plan_items.operation_id` 对这两类操作的引用，再删标记、表与操作记录。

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

### 扫描保存路径的逐条语句不得带暂存表非索引子查询

扫描保存按曲目或按候选执行的语句，凡引用 `scan_observations`，必须走它的现有索引（主键、`(scan_run_id,root_id,relative_path)`、`(scan_run_id,root_id,organization_scope,relative_path)`、`(scan_run_id,root_id,fingerprint_path)`、`(scan_run_id,root_id,candidate_key)`）。按 `planned_track_id`、`planned_release_id` 等无索引列关联时，暂存表一大，子计划的估算成本就超过 `jit_above_cost`，即使子计划实际不执行，每次执行也要编译 JIT。10 万首曲库再全量扫描时，腾位语句因此平均 5.86 ms × 约 10 万次（合计 586 秒），删空碟语句 10.99 ms × 约 8000 次；首次扫描同一语句约 0.01 ms。写入路径通过以下方式限制扫描范围：

- 候选内先按来源身份唯一索引一次查出需要腾位的持有者，只有存在冲突时才执行带暂存表判断的更新。必须先为全部目标腾位，再写新建和沿用的曲目，以支持同一候选内互换文件名。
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

## Migrations

- Put ordered migration files in `backend/migrations/`.
- Every schema change is an explicit, reviewable migration; application startup
  must not infer schema from structs.
- Never edit a migration after it has been shared or applied outside a disposable
  local database. Add a corrective migration.
- Make additions backward-compatible across the intended deployment transition
  when feasible. Split destructive changes into expand, backfill, switch, and
  contract steps.
- A migration claiming to be reversible must actually restore the prior schema
  and data contract. Otherwise document restore/forward-fix requirements instead
  of writing a destructive fake down migration.
- Select and document the migration command/tool with the first migration. V0's
  historical tool choice is not automatically inherited.

### ROOMusic 执行器合同

#### 1. 范围 / 触发

- 触发条件：启动边界新增或改变 PostgreSQL schema 迁移、迁移追踪字段、并发锁或
  回滚语义时，必须同时更新本合同和对应集成测试。
- 所有权：`backend/internal/platform/postgres/migrate.go` 负责发现、计划、执行和记录；
  `backend/migrations/` 是唯一 SQL 来源。

#### 2. 签名（命令 / 数据库）

- `postgres.Open(ctx, url, options...)` 调用 `applyMigrations` 作为启动入口；选项 `WithMigrationBackups`（迁移前备份）、
  `WithLogger`、`WithMigrationFS`（测试注入迁移集合）；测试也可直接调用 `applyMigrationsFromFS`。
- `schema_migrations` 至少包含 `version BIGINT PRIMARY KEY`、
  `applied_at TIMESTAMPTZ`、`name TEXT` 和 `checksum TEXT`；迁移 0008 负责追加
  后两列。`down_sql TEXT`、`down_checksum TEXT` 由执行器在迁移前备份成功后 `ADD COLUMN IF NOT EXISTS`，不对应迁移文件。
- 事务必须在执行 SQL、读取 tracking 表和写入元数据时使用同一个
  `*sql.Tx`，锁 key 固定为 `0x524f4f4d55534943`。

#### 3. 合同（输入 / 输出 / 边界）

- 输入是 `embed.FS` 中原始迁移字节；文件名为 `NNNN_name.sql`，版本从 1 连续；
  校验和是原始字节的 lowercase SHA-256。版本 ≥ 31 必须有同名 `NNNN_name.down.sql`，0001–0030 不得有；
  回退文件首行为 `-- roomusic:irreversible <理由>` 时表示不可回退（理由必填，其后不得有 SQL）。
- 启动顺序：取锁 → 只读探测与读取历史 → 计划（升级 / 降级 / 不变）→ 有变化且库已存在时迁移前备份 → 补回退列 →
  降级（倒序执行库里保存的回退 SQL 并删行）或升级 → 记录元数据 → 提交。备份前事务只允许持有迁移 advisory lock
  和不高于 `AccessShareLock` 的表锁，任何 DDL（含加回退列、执行 0001、执行 0008）都在备份成功之后。
- 降级执行的是**库里保存的**回退 SQL；当前程序文件中的回退副本与库不同时只记 `platform.migration.rollback_differs` 警告。
- 成功输出是每个发布版本恰好一行 `version/name/checksum/applied_at`；重复启动
  不重放 SQL，也不改写既有 `applied_at`。
- tracking 表探测故意使用未限定的 `to_regclass('schema_migrations')`，使探测和
  迁移 SQL 遵循同一个 PostgreSQL `search_path`（不能拼接未转义的 schema 名）。
- 事务提交前必须重新读取并校验 tracking 表；迁移 SQL 写入的未知版本、重复行或
  名称/校验和漂移一律失败。迁移文件不得包含 `COMMIT`、`ROLLBACK` 或依赖事务外
  执行的语句。

以下迁移记录推荐数据与关注项刷新的升级和降级边界。

| 迁移 | 上行 | 下行 |
| --- | --- | --- |
| `0173_track_embedding_tags` | 在 `track_embeddings` 增加可空 `tags`、`tags_version` 及编码长度约束 | 移除新增列与约束，保留旧向量表 |
| `0174_play_skips` | 增加 `play_skips` 及用户时间索引 | 删除跳过表与记录 |
| `0175_daily_mix` | 增加 `recommendation_settings`（默认关闭）、`daily_mixes` 与 `personal_playlists.system_kind` 及其唯一索引 | 删除系统歌单及其条目、类别索引与列，删除每日结果和设置表，保留普通歌单 |
| `0176_attention_lock_buckets` | 关注项刷新按发行编号散列，同一 schema 内按桶号升序取事务锁，最多 1024 把 | 恢复 0162 逐发行取锁的函数定义 |
| `0177_catalog_query_indexes` | 补齐操作子表、曲目引用等外键索引与查询索引；修正值视图直接输出发行编号；`track_effective` 不聚合歌词；六个关注项来源改为语句级触发器 | 删除新增索引，恢复 0176 的视图、触发器与刷新函数 |
| `0178_queue_projection_indexes` | 增加人工请求队列、操作回溯（无批次与非程序批次）与已完成扫描时间的部分索引 | 删除这四个索引 |
| `0179_read_background` | 加入读取版本与提交发布触发器、队列分类版本、合并巡检记录、待办运行标识及索引 | 删除本版派生数据、版本机制与索引，保留业务记录 |
| `0180_scan_directories` | 目录函数 `scan_path_directory`/`scan_track_directory`/`scan_same_directory`，曲目音频、sheet、扫描目录与缺失目录的 md5 摘要部分索引，`scan_track_paths`、`scan_replaced_tracks` 视图（替代者须已绑定身份） | 删除新增函数、索引与视图，恢复 0179 的两个视图和音频目录索引 |
| `0181_attention_refresh` | 关注项全库刷新请求代次与进度表、`catalog_refresh_attention_page()`；模型设置语句级触发器只递增代次，停用旧 BEFORE 触发器 | 补齐未完成的刷新，恢复原触发器，删除两表与分页函数 |

0177 起六个关注项来源表改用语句级触发器：每张表的 BEFORE 语句触发器在 `roomusic.attention_<表 oid>` 事务设置里计数加一，AFTER 语句触发器从转换表取受影响的发行编号并减一，计数未归零时把编号暂存到 `roomusic.attention_<表 oid>_ids`。最后一个 AFTER 合并去重后调用一次 `catalog_refresh_attention`，因此 UPSERT 拆成的插入与更新、级联写入都只刷新一次。0176 的散列桶锁仍在刷新函数内按桶号升序取得。

模型和启用者设置改变时，语句级触发器只递增 `catalog_attention_refresh_requests.generation`。目录来源排序维护循环每次另开一个事务调用 `catalog_refresh_attention_page()`。后台以 `SKIP LOCKED` 锁定独立的进度行，每页按发行 UUID 升序刷新最多 500 张，提交时保存代次和游标。设置写者可在一页执行期间登记新代次，下一页从头开始。读取继续使用已提交的关注项。

往返由 `backend/internal/platform/postgres/migrations_rollback_integration_test.go` 覆盖。字段和用途见[后台音频分析合同](./audio-analysis-contracts.md)、[播放历史合同](./listening-contracts.md)与[每日推荐与 AI 歌单合同](./recommendation-contracts.md)。

#### 4. 校验与错误矩阵

| 条件 | 执行器行为 |
| --- | --- |
| 文件名非法、版本重复或有缺口 | 在开启事务前返回错误 |
| 已记录名称/校验和与当前文件不符 | 带版本上下文返回错误并回滚 |
| tracking 表含未发布版本（包括迁移期间新增） | fail closed 并回滚 |
| 旧库只有可信的 1/6/7 记录 | 将 2--5 一次性基线，不重放旧 SQL |
| advisory lock 等待被取消、SQL/记录/提交失败 | 回滚全部 DDL 和记录，启动不 ready |
| 版本 ≥ 31 缺回退文件、0001–0030 有回退文件、回退文件无对应正向迁移、不可回退标记缺理由 | 在开启事务前返回错误 |
| 迁移前备份失败 | `ErrPreMigrationBackup`，不执行任何 DDL |
| 库里有未知的更新版本：不连续、缺回退 SQL 或标记不可回退 | `SchemaAheadError`（错误文本保留 `unknown version N`），不改库，日志 `downgrade_refused` |
| 回退 SQL 执行失败 | `RollbackFailedError`，整体回滚，日志 `downgrade_failed` 附迁移前备份 |

#### 5. 良好 / 基线 / 错误案例

- 良好：全新库一次事务执行 0001--0008，记录 1--8 的文件名和哈希；第二次启动
  只校验记录。
- 基线：旧执行器留下 1、6、7，且业务表已存在；只补 2--5 元数据并执行新增迁移。
- 错误：手工插入版本 99、篡改哈希，或在迁移 SQL 中插入版本 99；执行器拒绝提交，
  不尝试猜测或修复损坏 schema。

#### 6. 必需测试（断言点）

- 无数据库单元测试：版本发现、连续性、重复/非法文件名和原始字节哈希。
- PostgreSQL 18 集成测试：fresh、rerun 时间戳稳定、旧 1/6/7 基线、0008 已提交
  但缺行、漂移/未知版本、迁移期间新增未知版本、事务回滚、并发锁和锁等待取消；
  断言失败后 schema/记录不存在且同一连接可重试。

#### 7. 错误 vs 正确

错误：迁移 SQL 执行后只遍历当前发布版本并 upsert tracking 行，忽略表中额外的
  版本。

正确：在提交前重新读取完整 tracking 表，先验证每一行属于当前发布集合且元数据
  一致，再为缺失的发布版本补记记录。

### 回退 SQL 规则（迁移作者，2026-11-06 起）

1. 每个新迁移同时提交 `.down.sql`；确实无法回退时写 `-- roomusic:irreversible <理由>`，并在任务设计里说明降级时用哪份备份恢复。
2. 回退要把结构和旧版本依赖的数据合同恢复到升级前：删掉新建的表、列、索引、约束、视图、函数、触发器、类型和种子行，恢复被删除或改窄前的约束。
   新表、新列里的数据随回退丢弃，这是降级的预期代价。
3. 新增取值的回退先清理新取值：放宽 CHECK、新增枚举值、新增 `operations.type` 等，回退先 DELETE 或 UPDATE 使用新取值的行，再恢复更窄的约束；
   往返测试缺少对应的 `rollbackFixtures[v]` 会失败。
4. 回退 SQL 与正向 SQL 同在一个事务：不得包含 `COMMIT`、`ROLLBACK`、`CONCURRENTLY`、`ALTER TYPE … ADD VALUE`、`VACUUM` 等事务外语句；不得删除扩展等数据库级共享对象。
5. 恢复唯一性约束前，若新版本允许的重复数据会让重建失败，回退先合并或删除重复行；做不到就标记不可回退。
6. `.sql` 与 `.down.sql` 一旦进入任何 `vX.Y.Z` 标签都不得修改；回退写错时在之后的版本加修正迁移，并在发布说明写明从受影响版本降级要用备份。
7. `/data` 目录格式变化要版本化：封面（`<DATA_DIR>/artwork/`）与外部源的响应缓存（`<DATA_DIR>/sources/cache/`）换新的版本子目录或新文件名，
   不原地改写旧版本会读的文件。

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

### M5 ⑤迁移与解析缓存

0026集中创建艺人身份/名字/事实/意图/派生/证据/候选及operations artist目标关联，0027创建personal拥有的typed艺人收藏。沿用catalog_projection_state新增artists能力，发行代次标记用于短批续跑；发布前同事务调用个人owner刷新解析。迁移不重写已发布0001–0025，艺人不物理删除；人工意图操作FK延迟检查，扫描不得写它们。接口与验证见[艺人合同](./artist-contracts.md)。

0028增加artist_profiles.applied_generation（默认0）及后台清单artist类型；0不伪造完成，新代次必须由真实派生事务写marker。已有完整ready投影内容不变，无需因marker增加而重新规范化；进行中build补齐身份清单，发布只做有索引的缺口判断。在线写者不能以“补缺”为由把无关全库工作放进CATP临界区。

0029仅新增`artist_effective_backfill_idx(artist_id,name_id,track_id,release_id)`。依据完整规模同SQL有无索引计划，支持热门身份计票及逐个不同名字遍历；不改旧迁移、Version或ready，不在DDL预填派生。迁移fresh/rerun仍由统一执行器检验。索引磁盘/WAL/写放大及完整批提交耗时必须一起记录；不能因cost下降不再触发JIT就把写事务关闭JIT当等价实现。

0030仅新增有效署名的`(artist_id,track_id) INCLUDE(release_id,role)`与`(artist_id,release_id) INCLUDE(track_id,role)`部分覆盖索引（对应来源非NULL），服务前台热门艺人命中说明的分支定位。不改既有迁移、事实、代次或发布状态；I9已接受回填性能，不为本轮新索引重启回填验收。

### I8：纯派生回填批的局部异步提交许可

仅单worker回填**应用批**可选择在该`*sql.Tx`内执行`SET LOCAL synchronous_commit = off`；选择前必须逐项审计写集：只含可从既存权威重建的派生投影及其自身进度/完成代次，二者仍原子提交。崩溃恢复可重做未持久化批，不允许投影和进度分开提交。该许可不是全局默认，也不是必须采用。

M3、扫描、用户写入、治理意图、个人数据、扫描事实和稳定身份权威沿用同步提交。扫描仅适用下述例外。发布事务若刷新收藏也不符合条件。不能仅因函数叫backfill就放行，例如艺人Refresh可能建立身份/名字键并恢复tracks.artist，不可将整条事务视作纯投影。写事务同样继承应用连接的 JIT 设置，不调整 planner 开关或执行业务 ANALYZE。

采用者必须集成测试：同一连接/PID原设置在批事务内变为off，COMMIT后恢复原值；ROLLBACK/取消也恢复，设置失败短路且不提交进度；M3/扫描/用户写者没有此设置。必须记录实际采用范围和未采用理由，不得仅靠mock断言SQL字符串。错误示例：连接池初始化关闭同步提交，或对包含个人解析刷新/扫描事实的事务一概关闭；正确示例：明确纯搜索派生应用批中局部设置并与进度原子提交，用户业务事务仍用默认持久性。

**扫描保存批例外（2026-12-07，qlqq 批准）**：`ingest.BeginCandidateBatch` 的批事务内 `SET LOCAL synchronous_commit = off`。预写日志按顺序落盘，之后任何同步提交（终态、人工写入）落盘时，之前的异步批也已落盘，所以不会有持久化的行引用丢失的批；崩溃最多丢最后约 3×`wal_writer_delay` 内提交的批，这些批的候选状态与目录签名尚未发布（终态事务同步提交），下次扫描按未见文件重写。集成测试 `TestPostgreSQLScanBatchSynchronousCommitScope` 用默认值为 `on` 的连接池核对批内 `off`、批外恢复。

**扫描读取阶段逐文件写入例外（2026-12-08）**。`library.stageFileObservation` 和 `parseCache.write` 共用 `library.withAsyncCommit`。该函数开启短事务，先执行 `SET LOCAL synchronous_commit = off`，写入后提交。暂存的封面查重 `EXISTS` 与 upsert 共用同一事务。`scan_observations` 为 `UNLOGGED`，但新增观察时的外键检查会锁定持久表 `scan_runs` 与 `library_roots` 的父行并写 WAL，所以仍需异步提交。中断扫描恢复时清除暂存。解析缓存可从源文件重建，命中时核对文件大小、修改时间和解析器版本。断电最多丢失最近约 3 倍 `wal_writer_delay` 窗口内提交的缓存行，下次扫描重新解析。

任一步失败均回滚可用的事务。暂存失败交给 `pipeline.stage` 按原流程处理，缓存失败记录 `cache.warn("write")`，缓存提交成功才计数并更新内存。`flushSeen` 和 `cleanup` 沿用同步提交。集成测试使用默认值为 `on` 的连接池，核对逐文件暂存与解析缓存 upsert 的事务内为 `off`，并核对同一连接在提交或回滚并回池后重新借用时恢复为 `on`。

**扫描非终态进度例外（2026-12-08）**。`scanFeedback.writeProgress` 复用 `library.withAsyncCommit`，只更新运行中的扫描展示快照，范围包括计数、读标签、整理、保存和写入终态前的最后一次快照。按既有频率刷新，提交后即可见。崩溃可能丢失最近的展示进度，恢复流程会把中断扫描标为未完成。终态、扫描中断记录、诊断、目录签名发布、缺失对账、人工与管家写入继续同步提交。集成测试为扫描连接设置默认值 `on`，用触发器核对非终态进度事务内为 `off`、终态及上述关键写入为 `on`，并核对同一连接提交或回滚后恢复为 `on`。

### 串行回填的计划取证

复用连接的SQL不能只凭新连接一次EXPLAIN判定性能。M5艺人回填曾在第6次从custom转generic后，对热门署名逐条查询tracks，JIT仍为0；必须分清计划切换与JIT成本。诊断先完成未受EXPLAIN扰动的真实串行批，再读取同连接`pg_prepared_statements`计数并对实际prepared语句和实际参数取计划；独立连接回放作对照，保留SQL/SHA/参数及完整提交耗时。原始参数仅允许合成隔离夹具的显式诊断落仓外，不能新增业务原文日志。

按数据密度选等价SQL可以优化，但策略探测上限不能变成业务输出上限。至少覆盖阈值末项改变结果及跨阈值回落，并同时测稀疏/热门/missing：减少热门随机读取可能给稀疏批新增固定扫描成本。计划节点、COMMIT、选批和批间等待分别计时，不拿进程总墙钟误当某阶段时间；所有正式分位数仍取完整提交分布。

### 迁移 0065 的曲目有效值视图

`track_effective` 按 `tracks` 的实际列序逐列投影，标题与艺人按人工、自动、扫描的顺序取值。`tracks` 增删、更名、改类型或调整列顺序时，须在同一迁移及其回退脚本中重建该视图，核对两者在 `information_schema.columns` 中的列名、类型与顺序。扫描继续写基础表。0065 回退会删除两个曲目字段层、对应操作与撤销、相关标记、例外和署名事实，回退后必须完整重扫以重建投影。

## 扫描归组迁移

`0100_scan_grouping` 归扫描发行层所有。releases.scan_version_terms 保存扫描版本词；release_attachments 以发行和根内相对路径为键。tracks.sort_position 与 track_effective 的同名列记录内部次序，tracks.position 的 0 表示未知。artist_profiles.list_sort_key 由有效展示名生成，迁移通过现有艺人投影换代刷新旧行。降级先恢复旧曲位，再删列、附属表和排序函数；需要精确恢复分组及人工归属时使用迁移前备份。合入时迁移号按当时最大号顺延。

## 程序识别规则 105

0102_curation_program_match 增加工作行的物理文件摘要、按发行及来源保存的识别结论、可撤销的实名拆分明细，登记 unmatched、conflict 与普通未匹配到期索引。历史查询时间不可考时用 NULL。downgrade 删除这些新证据，恢复旧分类与扫描署名，已有并入与自动年份可用治理操作撤销。

迁移 `0106_curation_model_judge` 保存识别判断与名字核对的数据。识别判断的额外查询额度与组下标保存在发行工作行。当前来源候选快照和用户选择属于逐来源结论。名字快照外键绑定有效外部对应，撤销时级联删除。不同艺人的否定结论按无序规范名字对持久化。

## 本地辅助的持久化

`local_credit_parts` 按操作、目标、角色和原署名引用存放原串、分段、连接词。`local_model_groupings` 按根与目录键保存唯一有效的归组操作、来源摘要和完整分配。两表到 operations 的外键在提交时校验，使业务行和操作记录能由同一事务发布。

## 扫描规则与替换残留（0107）

规则升级登记与扫描执行共用 `scan_runs`，部分唯一索引限制待执行的升级任务。成功的全库终态与调度表的两项规则版本一起提交。回退将升级记录映射为定时扫描，再删除版本、等待标记和报告计数。

成功扫描收尾只清理本次覆盖范围内同一来源已有 present 曲目的无用户数据 missing 行，继而清理因此为空的发行与组。曲目和发行上的人工状态、认领涉及的状态、非整理操作（含 `operations_release_targets`）以及组上的个人数据均受保护。删除时按发行、组、曲目锁定并复核保护条件；自动值和待定项由外键清理，无目标外键的工作状态及外部对应显式清理。问题列表与批量摘要通过 `LEFT JOIN replaced_missing_sources` 按曲目 ID 排除已替换来源。批量摘要按本批发行连接后再聚合，逐轨在计数过滤条件内查找同源曲目会重复扫描 `tracks`。历史曲目的来源身份已腾空时仍可用根和路径判断；CUE 虚拟路径含轨位置。

## 单次最多回复（0185）

`curation_settings.max_output_tokens` 为 `bigint NULL`，CHECK 1–10¹²，NULL 表示不限；存量行升级后为 NULL，行为不变。回退删除此列。列名含 `token`，已在管家只读查询的放行规则中登记。

## 模型预算与用户思考强度（0110）

`curation_settings.max_request_tokens` 的默认值由 128000 改为 272000。升级同时更新值为 128000 的行，回退将默认和存量的 272000 改回 128000。其他自定值保留。`steward_user_settings.reasoning_effort` 为 `text NOT NULL DEFAULT 'medium'`，CHECK 只接受 `low`、`medium`、`high`，回退删除此列。
