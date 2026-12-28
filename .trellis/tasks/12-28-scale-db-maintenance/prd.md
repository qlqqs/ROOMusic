# 数据库维护与参数

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。

## 目标

20 万张专辑时，数据库不因锁表、内存参数、死元组积累和只增不减的工作表变慢或启动失败。只改参数、存储设置、清理和冗余索引，不改任何查询结果。

## 要求

### R1 内置库锁表调到 2048

- 位置：`backend/internal/platform/postgres/embedded/process.go:118-131`（`maxLocksPerTransaction = "512"` 与注释）。
- 现状：0125、0128、0134、0137、0139、0162 这几个旧迁移在同一迁移事务里逐个发行取 advisory 锁。512 的名义槽位约 6.96 万（实测 11 万成功、12 万失败），从 v0.8.17 及更早版本直接升级、发行数超过约 6.5 万时报 53200，整个升级事务回滚，每次启动都重来。
- 改法：常量改为 `"2048"`（名义槽位约 27.8 万，覆盖 20 万发行加关系锁）；改注释里的数字和代价（共享内存比 512 多约 80 MB）。
- 同步：`.trellis/spec/backend/deployment-environment-contracts.md:67` 的数字；`deploy/production/README.md:177` 两容器说明补一句“6 万个发行以上调到 2048”。`compose.test.yaml` 的 CI 测试库保持 512 不动。

### R2 内置库内存与日志参数

- 位置：`backend/internal/platform/config/embedded.go:65-68`（默认值）、`process.go:125-131`（`-c` 参数）。
- 改法：
  1. `shared_buffers` 环境变量为空或未设时按内存自动取值：可用内存取 `/proc/meminfo` 的 `MemTotal` 与 cgroup 内存上限（v2 `/sys/fs/cgroup/memory.max`，没有则 v1 `/sys/fs/cgroup/memory/memory.limit_in_bytes`；`max` 或大于 `MemTotal` 视为无上限）中的较小者，取其八分之一，限在 256MB–2GB，按 MB 取整。读不到内存信息时用 512MB。环境变量有值时照旧用环境变量。可用内存的探测放进独立的小包（例如 `backend/internal/platform/sysmem`），之后进程内存上限等也要复用它。
  2. `max_wal_size` 默认 2GB 改 4GB（只占磁盘，减少大批写入时的强制检查点）。
  3. 固定加 `-c default_toast_compression=lz4`（内置库已用 `wal_compression=lz4`，二进制带 lz4）。
- 部署文件要让自动取值真正生效：`compose.prod.yaml`、`deploy/nas/compose.yaml` 的 `ROOMUSIC_PG_SHARED_BUFFERS` 默认改为空（`${ROOMUSIC_PG_SHARED_BUFFERS:-}` / `""`），`ROOMUSIC_PG_MAX_WAL_SIZE` 默认改 `4GB`；`deploy/fnos/cmd/common:15-16` 去掉 `ROOMUSIC_PG_SHARED_BUFFERS=512MB`，`MAX_WAL_SIZE` 改 4GB。同步 `scripts/check-production-compose.sh` 的默认值断言、`.env.prod.example` 注释、`deploy/production/README.md:85-88` 参数表、`.trellis/spec/backend/deployment-environment-contracts.md` 与 `deployment-fnos-contracts.md` 里的默认值说明。
- 两容器的 `deploy/production/compose.external-db.yaml` 不动（已预告废弃）。

### R3 大表自动清理阈值

- 现状：所有建表迁移都没有表级 `autovacuum_*` 参数；默认 0.2 的比例意味着 2400 万行的表要攒约 480 万死元组才清理，期间表和索引膨胀，统计信息滞后上百万行。
- 改法：新迁移（临时编号 0196，合入集成分支时按顺序重排）对下列表设存储参数 `autovacuum_vacuum_scale_factor=0.02, autovacuum_analyze_scale_factor=0.02, autovacuum_vacuum_insert_scale_factor=0.05`：`tracks`、`track_observations`、`catalog_field_layers`、`catalog_search_values`、`track_external_values`、`artist_credits`、`artist_effective_credits`、`track_credits`、`track_identifiers`、`track_file_ids`、`artist_tag_evidence`、`external_links`、`catalog_projection_subject_state`、`catalog_projection_work`、`library_parse_cache`、`scan_catalog_changes`、`operations`。实现前逐个确认表名存在；不存在的表不写。
- 回退：`.down.sql` 用 `ALTER TABLE … RESET (…)` 还原。
- 这是存储参数，不是优化器参数；在 `database-guidelines.md` 写明允许按表设置 autovacuum 阈值，优化器参数仍禁止调。

### R4 清理旧投影构建的工作行

- 位置：`backend/internal/catalog/maintenance/discover.go:32`、`publish.go:79`、`artist_batch.go:51`、`artist_profiles.go:27` 只插入；唯一的删除在 `catalog/ingest/remove_root_references.go:39`（移除根目录时）。
- 现状：检索投影、艺人投影每次全量构建插入约 260 万行 `catalog_projection_work`，新构建开始后旧 `build_id` 的行和对应 `catalog_projection_phases` 行永远不删，每次约 0.4–0.5 GB，只增不减，还会进备份。
- 改法：后台维护在空闲时分批删除不属于任何当前构建（`catalog_projection_state` 各能力行的 `build_id`）的工作行，每批有上限（例如 1 万行一个事务），删完一个旧构建的工作行后再删它的阶段行。没有旧行时只做走主键索引的存在判断，不扫全表。当前构建的行一律不动（`live_updated` 统计依赖它们）。
- 已有库里积累的旧行由同一个后台清理逐步删掉，不另写数据迁移。

### R5 删掉检索值表上的冗余索引

- 位置：`backend/migrations/0025_catalog_search.sql:87`（`catalog_search_values_release_idx ON catalog_search_values(release_id)`）。
- 现状：唯一约束 `(release_id,track_id,field,role,position)` 已以 `release_id` 开头，按发行查找和外键级联删除都能用它；单列索引另存约一千万条曲目行的 NULL，每次写入多维护一个索引。
- 改法：同一迁移里 `DROP INDEX IF EXISTS catalog_search_values_release_idx;`，回退重建。实现时用 `EXPLAIN` 确认按 `release_id = ANY(...)` 删除、查询仍走唯一约束索引。

### R6 写进迁移规范的大库规则

- `.trellis/spec/backend/database-migration-guidelines.md` 新增一节：
  1. 迁移里不调用随曲库线性增长的全库计算函数；全库计算做成后台分页任务（0181 `catalog_refresh_attention_page` 的写法），迁移只登记。
  2. 大表（`tracks`、`catalog_field_layers`、`track_observations`、`catalog_search_values`、`library_parse_cache`）不加 STORED 生成列，避免升级时重写整表。
  3. 新增大表索引的任务要在设计里写明 20 万张时的建索引代价。

## 核实中否掉的项

- `track_observations_track_field_index (track_id,field_name,observed_at DESC)` 不删：`track_observations_current_uq` 是 `WHERE field_name IS NOT NULL` 的部分索引，`tracks` 删除时的外键级联和只按 `track_id` 的查找都要靠这个完整索引。

## 验收

- 单测：内存自动取值（MemTotal、cgroup v2/v1 上限、`max`、读不到、上下限截断、环境变量优先）；启动参数包含 `max_locks_per_transaction=2048`、`default_toast_compression=lz4` 与新的 `max_wal_size` 默认值。
- 集成：新迁移往返（`TestPostgreSQLMigrationRollbackRoundTrip`）；迁移后上述表的 `reloptions` 含三个参数；旧构建清理——造两个旧构建和一个当前构建的工作行与阶段行，后台清理分批删光旧构建、当前构建一行不少，没有旧行时不报错。
- `scripts/check-production-compose.sh` 通过；飞牛包测试（`scripts/tests/test_fnos_package.py` 里涉及环境变量的用例）通过。
- 迁移号样本按临时编号同步（诊断、inbox 四个报告、newer-version 为当前号加一）。

## 不做

- 不删 `catalog_field_layers_track_short_display`（要大库上的 `idx_scan` 证据，归 field-layers-diff 子任务评估）。
- 不调 `work_mem`、`maintenance_work_mem`、`effective_cache_size`、`random_page_cost` 等。
- 不改备份范围（排除派生表会让恢复后检索为空或首扫重读全部标签，另议）。
- 不给 `tracks` 设 fillfactor（整根目录的观察时间改写归 scan-incremental 去掉）。

## 规划决定

- 路线：父任务 D7，用户授权主代理自定。选定者：主代理。
- 选定结果：按本 prd 的 R1–R6 实施，否掉 `track_observations` 索引删除。
- 理由：都是参数、存储设置、清理与冗余索引，不改查询结果；核实中发现的反例已排除。
