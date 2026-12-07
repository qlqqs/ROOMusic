# 设计：全量扫描性能

原则：扫描系统已稳定，只做定点修改；每项改动沿用仓库已有的写法，不新增迁移、不改 REST 合同、不改前端。

## R1 封面不进暂存表

- 现状：`scanAudio.deferred()`（`backend/internal/library/scan_pipeline.go:49`）为 `audio.cached && MIME 非空`；全量扫描不查缓存（`parse_cache.go:122`），封面字节随 `buildPhysicalSourceObservation` 进 observation，再以 base64 写入 `scan_observations`。
- 改法：`deferred()` 去掉 `cached` 条件，只要解析出封面 MIME 就走延迟读取；物理轨（`scan_pipeline.go:285`）与 CUE 虚拟轨（`scan_pipeline.go:449`）两处在置 `ArtworkDeferred=true` 时清空 `Artwork` 字节。`ArtworkRelativePath` 照旧由观察构建填写（CUE 虚拟轨指向父音频）。
- 不变的部分：`StageObservation` 的作用域去重（`staging.go:38-56`）已把 `artwork_deferred` 视为封面；organizer survivor 迁移（`organizer.go:875-895`）复制 deferred 与来源路径；保存时 `selectArtwork` → `readDeferredArtwork`（`scanner.go:1265,1337`）经路径校验和 mtime 校验现读，失败记 `artwork_unreadable` 后回退下一首内嵌或文件夹封面；第 1 档精确文件夹封面命中时不现读。
- 代价：每个需要内嵌封面的候选在保存时多读一次音频头（每专辑通常一次）；读取期间文件被改会得到 `ErrSourceChanged`，`selectArtwork` 提前返回、本候选按现有规则不提交（`scanner.go:1299`），等下次扫描重读；普通读取失败才回退下一档封面。与增量扫描行为一致。
- 其他调用 `StageObservation` 且自带封面字节的路径（若有）不改。
- 规范：`library-scan-incremental.md`“缓存与延迟封面”把“缓存命中且 MIME 非空时置 deferred”改为“解析出封面 MIME 即置 deferred，暂存不带封面字节（全量与增量相同）”；`library-scan-pipeline.md` 暂存说明同步。

## R2 字段层删除走索引

- 现状：`backend/internal/catalog/internal/fieldlayers/refresh.go:86` 单条 `DELETE … WHERE release_id=ANY($1) OR track_id IN (子查询)`，EXPLAIN 为 `Seq Scan on catalog_field_layers` + hashed SubPlan。
- 改法：拆成两条各自可走索引的删除（同一事务内先按 `release_id=ANY($1)`，再按 `track_id IN (本批发行的曲目)`），删除的行集合与原语句相同（第二条覆盖曲目已换到本批发行、层行仍挂旧 `release_id` 的情况）。两列都已有索引，不需要迁移：唯一约束 `(release_id,track_id,field,layer,source)` 以 `release_id` 开头，`catalog_field_layers_track(track_id) WHERE track_id IS NOT NULL`（`backend/migrations/0123_catalog_field_layers.sql:39-45`）。
- 后半程同表的 `INSERT INTO catalog_field_layers` 15.6 MB/次随实施时的计划抓取一并核对，若同样是整表扫则同法处理，否则不动。

## R3 保存阶段不再按专辑整表扫

- 范围：`backend/internal/catalog/ingest/scan_feedback_snapshot.go` 的 `scan_feedback_releases`、`scan_feedback_before`、`scan_feedback_after` 写入语句，`lockFeedbackGraph` 的 EXISTS，以及 `catalog_refresh_attention` 中经抓取确认仍在逐专辑整表扫 `tracks`/`releases` 的语句。
- 方法：先抓计划，再定改法。实施时在基准实例打开 `auto_explain.log_min_duration=100ms`、`log_analyze`、`log_buffers`，取得上述语句在 5 万首以上规模时的真实计划。
- 预期改法（按计划结论择一或组合）：
  1. 临时表（`ON COMMIT DROP`，从不 ANALYZE）填充后执行 `ANALYZE`，让规划器知道它们只有几十行，选用 `tracks_release_index(medium_id, position)` 等索引的嵌套循环；
  2. 把 `EXISTS(SELECT 1 FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=r.id AND t.source_status='present')` 改写为先限定本候选的发行/介质集合再探测曲目的写法；
  3. 确有必要时才加索引（迁移），并在实施报告里给出计划对比。
- 不重构反馈快照的数据结构与对外报告。

## R4 收尾不再卡在“进行中”

失败链：退出清理（`scanner.go:388-401`）用 10 秒客户端超时在持锁连接上删暂存，超时即断连接；`persistScanInterruption`（`scans.go:775`）在同一事务里写终态并删暂存（`markScansInterrupted` → `ClearScansStaging`，`scans.go:767`），删暂存超时导致终态写入整体回滚。

改法：

1. **退出清理改用服务端语句预算**：在持锁连接上开事务，`SET LOCAL statement_timeout` 后执行 `ClearStagedObservations`，客户端期限略长于服务端预算，确保超时由服务端取消语句、连接保持可用。沿用 `scan_progress.go` `writeProgress` 的写法与注释。预算取 2 分钟（R1 之后 10 万首暂存约 0.2 GB，正常删除为秒级）。超时或失败时维持现有合同（`library-scan-pipeline.md:68`）：root 记为不完整并写 `staging_write_failure` 诊断，然后照常进入收尾写终态。
2. **写终态与删暂存分开**：`markScansInterrupted` 只改 `scan_runs` 状态并返回被中断的扫描；`persistScanInterruption` 与启动恢复（`process_restarted`）在终态事务提交之后再尽力清理这些扫描的暂存，失败只记 WARN，不影响返回值。
3. **遗留暂存回收**：新扫描在取得协调锁后、遍历前，清理所有非 `running` 扫描遗留的暂存行（复用 `ClearScansStaging`，以 `scan_runs.status <> 'running'` 选出有遗留行的扫描），同样走服务端预算；失败只记 WARN，不阻断本次扫描（本次扫描的同扫描重试清理 `scanner.go:381` 仍按原合同失败即中止）。

规范：`library-scan-pipeline.md`（清理时机与预算）、`library-scan-contracts.md:105`（两个清理函数的调用时机）、`scan-coordination-contracts.md`（终态写入不依赖暂存删除）同步。

## R5 整理阶段报进度

- 现状：`scanner.go:530` 写 `phase("organizing")`（`fraction(3,5)`）后，CUE/碟/模型作用域对齐与 `planRootIdentities`（`identity_plan.go:59` → `ingest.PlanStagedRoot`）全程不写进度，直到 `fraction(4,5)`。
- 改法：`ingest.PlanOptions` 增加可选回调 `Progress func(done, total int)`（`catalog/ingest` 不依赖 library 的进度类型）。`PlanStagedRoot` 在每个规划步骤完成后回调；指纹计算（`resolveFingerprints`）按批次回调已处理数，作为整理段里最耗时、可计数的部分。library 侧把回调映射为 `feedback.fraction(3*total+done, 5*total)` 风格的单调进度并 `flush(ctx,false)`（沿用现有节流）；三个对齐步骤之间也各推进一步。
- 合同不变：阶段 `organizing`、单位 `roots`、`completed/total` 维持 0/1，只有 `percent_bp` 与 `updated_at` 前进；`frontend/src/features/library/api/decoders.ts:156` 不改。

## R6 备份跳过暂存表数据

- `backend/internal/backup/service.go:287` 的 `pg_dump` 参数加 `--exclude-table-data=public.scan_observations --exclude-table-data=public.scan_held_sources`。表结构、约束、索引照常导出；恢复后两表为空。
- 恢复正确性：恢复流程会让恢复前处于 `running` 的扫描在启动恢复中转为未完成（现有 `process_restarted` 路径），不会读到缺失的暂存行。
- 规范：`deployment-environment-contracts.md:57`、`core0-runtime-contracts.md:139`、`backup-management-contracts.md` 的 pg_dump 参数说明同步。

## R7 Postgres 默认参数（中档）

- `compose.prod.yaml` postgres：
  - 自定义入口脚本最后一行改为带参数启动，参数来自容器环境变量，变量在 compose `environment` 中以 `${ROOMUSIC_PG_SHARED_BUFFERS:-512MB}` 形式给默认值并允许 `.env` 覆盖：
    `shared_buffers=512MB`、`work_mem=16MB`、`maintenance_work_mem=256MB`、`max_wal_size=2GB`、`wal_compression=on`（Postgres 18 取 `lz4` 或 `on`，实施时以镜像实际支持为准）。
  - 加 `shm_size: 256mb`（Docker 默认 64 MB，并行查询的动态共享内存在 `/dev/shm`）。
- `deploy/nas/compose.yaml`：写同样的环境变量与默认值（NAS 单文件无变量插值，直接写值），`scripts/check-production-compose.sh` 的等价比较保持通过；在该脚本的 jq 断言里加入新参数默认值与覆盖值校验。
- `.env.prod.example` 加注释示例；`deploy/production/README.md`、`docs/install-nas.md` 说明内存小于 2 GB 的机器可下调 `ROOMUSIC_PG_SHARED_BUFFERS`。
- 兼容：老用户不更新 compose 时行为不变（仍为出厂默认）；更新后首次启动生效，无数据迁移。发版说明写“升级注意”（更新 compose 文件后 `docker compose up -d`）。
- `compose.dev.yaml`、`compose.test.yaml`、`deploy/smoke/compose.yaml` 不改（测试库已有自己的参数），镜像一致性检查不受影响。
- 规范：`deployment-environment-contracts.md` 记录新变量与默认值。

## R8 身份规划后刷新暂存统计（复测发现）

- 第二次 10 万首基准在整理阶段卡住 13 分钟以上：`pairVanishedTracks` 的歧义键查询按读标签阶段留下的统计规划（候选键等列全空，估计约 1 行），选了逐行重跑消失子查询的嵌套循环；自动分析在语句开始 7 秒后才跑。统计更新后同一语句为 Hash Semi Join。0.8.19 基准碰巧没撞上，NAS“卡在整理 61.4%”与此吻合。
- 改法：`ingest.PlanStagedRoot` 在写候选键、写曲目身份、配对或暂缓三步之后各执行一次 `ANALYZE scan_observations`（`analyzeScanObservations`），R5 进度总量不变。每次不到 1 秒。
- 不写单测：统计刷新时间在测试中不稳定，以 10 万首复测验证整理阶段用时。

## 风险与回退

- R1 是行为面最大的一项（保存时多一次文件读）：回退点为 `deferred()` 一行与两处字节清空。
- R3 的改法依赖实测计划；若抓取显示主要成本来自 R2 已修部分以外的结构性问题，停下汇报，不扩大重构。
- R7 只影响更新 compose 的用户；回退为删除参数。
- R8 回退为删除三处 `analyzeScanObservations` 调用。
- 各项相互独立，可逐项回退；不涉及数据迁移（R2/R3 若确需索引迁移，down 迁移删除该索引）。
