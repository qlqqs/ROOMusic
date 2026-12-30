# 数据库规范：迁移

> 从[Database Guidelines](./database-guidelines.md)拆出，章节编号不变。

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
| `0196_large_table_maintenance` | 17 张大表设置 autovacuum 比例（清理、分析 0.02，插入 0.05）；删除与唯一约束前导列重复的 `catalog_search_values_release_idx` | `RESET` 表参数，重建该索引 |
| `0198_analysis_read_scope` | 扫描时长改由函数 `catalog_scanned_duration_seconds` 定义，`track_analyses` 的插入、更新只在扫描时长改变时推进 `merge`；增加两张分析表的状态覆盖索引（按 240 万行推算：`track_analyses` 约 310–400 MB、20–60 秒，`track_embeddings` 约 470 MB、25–70 秒） | 恢复 0187 的触发器与 0123 的视图，删除两个函数与两个索引 |
| `0199_curation_lookup_indexes` | 增加四个部分索引：待复核的修正范围（取代 `correction_scope_verify`）、查询出错与冲突行的重试时间、艺人资料行的所属发行、确认不对应的操作（按 20 万张推算合计约 1–2 分钟） | 删除四个索引，重建 `correction_scope_verify` |
| `0200_play_history_track_stats` | 新建播放记录按用户与曲目的汇总表及两个索引，`play_history` 上三个语句级触发器维护，一条语句回填（200 万条记录约 5–15 秒） | 删除三个触发器、函数与表，播放记录不变 |
| `0201_drop_scan_artwork_scope_index` | 删除 0168 建的封面范围部分索引：去重已改在内存里做，没有查询使用它 | 按 0168 的定义重建（暂存表平时为空，不耗时） |
| `0202_scan_progress_precision` | 将扫描进度列改为 `progress_ppm`，已有值乘 100，范围为 0 至 1,000,000 | 恢复 `progress_bp` 与原约束，向下取整舍去新增的两位小数 |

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

### 大库规则（2026-12-28 起）

按 20 万张专辑、约 240 万首曲目的库衡量每条迁移。

1. 迁移里不调用随曲库线性增长的全库计算函数。全库计算做成后台分页任务，迁移只登记请求，写法见 0181 的 `catalog_refresh_attention_page()`。
2. `tracks`、`catalog_field_layers`、`track_observations`、`catalog_search_values`、`library_parse_cache` 不加 STORED 生成列，它会在升级时重写整表。
3. 给大表新增索引的任务，在设计里写明 20 万张专辑时的建索引代价（行数、索引大小、升级停顿时间）。
4. 对已有表执行 `ALTER TABLE` 的迁移和回退先写 `SET CONSTRAINTS ALL IMMEDIATE;`：待执行的迁移共用一个事务，前面留下的延迟外键检查会让 `ALTER TABLE` 报“pending trigger events”。

### M5 ⑤迁移与解析缓存

0026集中创建艺人身份/名字/事实/意图/派生/证据/候选及operations artist目标关联，0027创建personal拥有的typed艺人收藏。沿用catalog_projection_state新增artists能力，发行代次标记用于短批续跑；发布前同事务调用个人owner刷新解析。迁移不重写已发布0001–0025，艺人不物理删除；人工意图操作FK延迟检查，扫描不得写它们。接口与验证见[艺人合同](./artist-contracts.md)。

0028增加artist_profiles.applied_generation（默认0）及后台清单artist类型；0不伪造完成，新代次必须由真实派生事务写marker。已有完整ready投影内容不变，无需因marker增加而重新规范化；进行中build补齐身份清单，发布只做有索引的缺口判断。在线写者不能以“补缺”为由把无关全库工作放进CATP临界区。

0029仅新增`artist_effective_backfill_idx(artist_id,name_id,track_id,release_id)`。依据完整规模同SQL有无索引计划，支持热门身份计票及逐个不同名字遍历；不改旧迁移、Version或ready，不在DDL预填派生。迁移fresh/rerun仍由统一执行器检验。索引磁盘/WAL/写放大及完整批提交耗时必须一起记录；不能因cost下降不再触发JIT就把写事务关闭JIT当等价实现。

0030仅新增有效署名的`(artist_id,track_id) INCLUDE(release_id,role)`与`(artist_id,release_id) INCLUDE(track_id,role)`部分覆盖索引（对应来源非NULL），服务前台热门艺人命中说明的分支定位。不改既有迁移、事实、代次或发布状态；I9已接受回填性能，不为本轮新索引重启回填验收。

### 迁移 0065 的曲目有效值视图

`track_effective` 按 `tracks` 的实际列序逐列投影，标题与艺人按人工、自动、扫描的顺序取值。`tracks` 增删、更名、改类型或调整列顺序时，须在同一迁移及其回退脚本中重建该视图，核对两者在 `information_schema.columns` 中的列名、类型与顺序。扫描继续写基础表。0065 回退会删除两个曲目字段层、对应操作与撤销、相关标记、例外和署名事实，回退后必须完整重扫以重建投影。

## 扫描归组迁移

`0100_scan_grouping` 归扫描发行层所有。releases.scan_version_terms 保存扫描版本词；release_attachments 以发行和根内相对路径为键。tracks.sort_position 与 track_effective 的同名列记录内部次序，tracks.position 的 0 表示未知。artist_profiles.list_sort_key 由有效展示名生成，迁移通过现有艺人投影换代刷新旧行。降级先恢复旧曲位，再删列、附属表和排序函数；需要精确恢复分组及人工归属时使用迁移前备份。合入时迁移号按当时最大号顺延。

## 程序识别规则 105

0102_curation_program_match 增加工作行的物理文件摘要、按发行及来源保存的识别结论、可撤销的实名拆分明细，登记 unmatched、conflict 与普通未匹配到期索引。历史查询时间不可考时用 NULL。downgrade 删除这些新证据，恢复旧分类与扫描署名，已有并入与自动年份可用治理操作撤销。

迁移 `0106_curation_model_judge` 保存识别判断与名字核对的数据。识别判断的额外查询额度与组下标保存在发行工作行。当前来源候选快照和用户选择属于逐来源结论。名字快照外键绑定有效外部对应，撤销时级联删除。不同艺人的否定结论按无序规范名字对持久化。

## 本地辅助的持久化

`local_credit_parts` 按操作、目标、角色和原署名引用存放原串、分段、连接词。`local_model_groupings` 按根与目录键保存唯一有效的归组操作、来源摘要和完整分配；文件重叠的两份按更新的一份生效（见[扫描归组](./library-scan-grouping.md#本地辅助的归组记录)）。两表到 operations 的外键在提交时校验，使业务行和操作记录能由同一事务发布。

## 扫描规则与替换残留（0107）

规则升级登记与扫描执行共用 `scan_runs`，部分唯一索引限制待执行的升级任务。成功的全库终态与调度表的两项规则版本一起提交。回退将升级记录映射为定时扫描，再删除版本、等待标记和报告计数。

成功扫描收尾只清理本次覆盖范围内同一来源已有 present 曲目的无用户数据 missing 行，继而清理因此为空的发行与组。曲目和发行上的人工状态、认领涉及的状态、非整理操作（含 `operations_release_targets`）以及组上的个人数据均受保护。删除时按发行、组、曲目锁定并复核保护条件；自动值和待定项由外键清理，无目标外键的工作状态及外部对应显式清理。问题列表与批量摘要通过 `LEFT JOIN replaced_missing_sources` 按曲目 ID 排除已替换来源。批量摘要按本批发行连接后再聚合，逐轨在计数过滤条件内查找同源曲目会重复扫描 `tracks`。历史曲目的来源身份已腾空时仍可用根和路径判断；CUE 虚拟路径含轨位置。

## 发行确认重试（0195）

`0195_curation_confirmation_retry.sql` 给 `releases` 增加可空的 `curation_retry_at timestamptz` 和 `curation_confirm_failures smallint NOT NULL DEFAULT 0`。升级时仅对未确认且已领取当前变化窗口的发行把重试时间设为 `now()`，仍按[稳定确认规则](./curation-contracts.md#42-队列取项稳定确认和中断恢复)核对静默时间和根状态。回退删除两列，保留原有窗口、签名和确认状态。

## 单次最多回复（0185）

`curation_settings.max_output_tokens` 为 `bigint NULL`，CHECK 1–10¹²，NULL 表示不限；存量行升级后为 NULL，行为不变。回退删除此列。列名含 `token`，已在管家只读查询的放行规则中登记。

## 模型预算与用户思考强度（0110）

`curation_settings.max_request_tokens` 的默认值由 128000 改为 272000。升级同时更新值为 128000 的行，回退将默认和存量的 272000 改回 128000。其他自定值保留。`steward_user_settings.reasoning_effort` 为 `text NOT NULL DEFAULT 'medium'`，CHECK 只接受 `low`、`medium`、`high`，回退删除此列。
