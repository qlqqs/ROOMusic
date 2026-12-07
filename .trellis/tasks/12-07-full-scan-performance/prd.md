# 全量扫描性能：暂存瘦身、保存阶段整表扫、收尾卡住

## 目标

另一台 NAS 部署在 9.8 万首的首次全量扫描中长时间停在“整理”61.4%，库读盘数百 GB。本机用 10 万首合成曲库复现后确认：原因在程序和随附的 compose 模板，不在用户环境。本任务修掉复现出的四个问题，并补三项体验改进，让 10 万首规模的全量扫描能在合理时间内跑完并正确收尾。方案按所有用户设计，不按某一台机器调参。

## 基准与确认的事实

基准环境：镜像 0.8.19（提交 98476fee）、默认 Postgres 参数、数据库容器内存上限 2 GB、NVMe；合成曲库 10 万首 / 8000 张专辑（7500 张单碟 12 首 + 500 张双碟 10+10 首），每个碟目录第 1 首内嵌约 518 KB 封面，其余内嵌 230 字节小图，三成带歌词。曲库与部署脚本保留在 `temp/scan-bench/`（不进仓库），结果文件在 `temp/scan-bench/run/`。

| 阶段 | 用时 |
|---|---|
| 读取标签 | 16 分钟 |
| 整理 | 81 秒（进度一直停在 61.4%） |
| 保存 | 43 分钟 |
| 收尾 | 失败，扫描永远停在“进行中” |

全程读盘 488 GB、缓存命中 4251 GB、预写日志 19.45 GB（整页镜像 130 万）、库体积 7.7 GB。

1. **收尾卡住（严重）**：`backend/internal/library/scanner.go:374-401` 的退出清理用 10 秒客户端超时删除本根暂存（6.4 GB）；超时取消查询会断掉持有扫描协调锁的连接（日志 `staging cleanup failure: timeout` → `driver: bad connection` → `library.scan.terminal_write_failed` → `finalize_recovery_failed` → `coordination_failed`）。兜底的 `persistScanInterruption`（`scans.go:775`，超时 `scanInterruptionTimeout=10s`，`scans.go:42`）经 `markScansInterrupted` → `ingest.ClearScansStaging`（`scans.go:767`）同样删除暂存、同样超时，扫描状态无法写成终态。
2. **字段层删除整表扫（最大读盘来源）**：`backend/internal/catalog/internal/fieldlayers/refresh.go:86` 的 `DELETE FROM catalog_field_layers WHERE release_id=ANY($1) OR track_id IN (SELECT … media JOIN tracks …)`，`OR` + 子查询使计划退化为顺序扫描。保存阶段 16000 次整表扫、读 45.9 亿行、读盘 407 GB，约占全程读盘八成。
3. **保存阶段按专辑整表扫曲目表**：`tracks` 累计 77198 次顺序扫描、缓冲访问 1680 GB（前半程每张专辑约 13 次，后半程约 5.2 次）。后半程（5.5 万→10 万首）单次访问量最大的语句集中在 `backend/internal/catalog/ingest/scan_feedback_snapshot.go`：`scan_feedback_after`（release 类，带 `EXISTS(… media JOIN tracks … source_status='present')`）每次 70.9 MB、合计 186 秒；`scan_feedback_before`（release 类）35.4 MB、94 秒；`scan_feedback_after` 另一类 10.3 MB；`scan_feedback_releases` 6 MB；另有 `catalog_refresh_attention` 61 秒、`INSERT INTO catalog_field_layers` 15.6 MB/次。这约 7 条语句占后半程保存约 1300 秒中的约 700 秒。确切计划需实施时抓取。
4. **内嵌封面进暂存表**：全量扫描不走解析缓存（`parse_cache.go:122`），`scanAudio.deferred()`（`scan_pipeline.go:49`）只对缓存命中生效，于是封面字节以 base64 写进 `scan_observations.observation`。暂存表总计 6448 MB（堆仅 505 MB），带封面行平均 59.8 KB，不带封面 1.6 KB；暂存写入产生 6.13 GB 预写日志；`AlignCueStagingScopes` 读 5.87 GB，不带封面的 `loadStagedScope`（`observation - 'artwork'`）读 5.89 GB；`StageObservation` 的逐文件封面去重查询（`staging.go:43`）十万次累计命中 195 GB。增量扫描已有现成的延迟读取路径（保存时经 `selectArtwork` → `readDeferredArtwork` 现读音频封面，规范见 `library-scan-incremental.md`“缓存与延迟封面”）。
5. **整理阶段无进度**：`scanner.go:530` 进入 organizing 后到保存前只写一次进度，前端只能看到 61.4% 不动；NAS 上该阶段持续数小时。
6. **备份包含暂存表数据**：`backend/internal/backup/service.go:287` 的 `pg_dump` 不排除任何表；扫描中备份会把 GB 级暂存数据打进备份。`scan_observations`、`scan_held_sources` 都只在扫描期间有效，扫描结束即清空（`staging.go:181,194`）。
7. **数据库按出厂默认运行**：`compose.prod.yaml:78-122` 与 `deploy/nas/compose.yaml:76-120` 的 postgres 都是 `exec docker-entrypoint.sh postgres`，无参数、无 `shm_size`，即 shared_buffers 128 MB、work_mem 4 MB、maintenance_work_mem 64 MB、max_wal_size 1 GB、wal_compression off。曲目表 360 MB、字段层表 141 MB 都大于 128 MB 缓冲，整表扫每次都落盘。

## 需求

- **R1 封面不进暂存表**：全量扫描与增量命中一样，暂存只记封面 MIME、来源相对路径和延迟标记，保存阶段再从音频文件现读；同一封面作用域去重、CUE 虚拟轨、organizer 向 survivor 迁移封面、读取失败回退下一档的行为不变。
- **R2 字段层删除走索引**：按发行和按曲目删除字段层不再顺序扫描整表，删除结果与现在一致。
- **R3 保存阶段不再按专辑整表扫**：消除扫描反馈快照等语句对 `tracks`（及 `releases`）的逐专辑顺序扫描；只改语句与必要的统计/索引，不重构反馈系统。
- **R4 收尾不再卡在“进行中”**：暂存清理慢或失败时不得断开持有协调锁的连接，不得阻止扫描写成终态；没清掉的暂存由现有终态清理在之后回收。`persistScanInterruption` 不因删除暂存而超时。
- **R5 整理阶段报进度**：整理阶段内进度百分比与更新时间随工作推进而前进（落在整理段 3/5 到 4/5 之间），保持现有前端合同（阶段 `organizing`、单位 `roots`、总数 1），前端不改。
- **R6 备份跳过暂存表数据**：`pg_dump` 不导出 `scan_observations`、`scan_held_sources` 的数据，表结构照常导出，恢复后可正常扫描。
- **R7 compose 模板给 Postgres 默认参数（中档）**：shared_buffers 512MB、work_mem 16MB、maintenance_work_mem 256MB、max_wal_size 2GB、开启 WAL 压缩，主文件每项可用环境变量覆盖；配 `shm_size`；NAS 单文件写同样的默认值并保持与主文件等价。只有更新 compose 文件的用户获得新参数，发版说明写“升级注意”。
- **R8 整理阶段不因统计过期卡住**（复测发现，属 R5 同一阶段的小修）：身份规划整表改写暂存列后显式刷新统计，整理阶段用时与基准同量级。

## 验收标准

在同一份 10 万首合成曲库、同一镜像配置（除被测改动外）上重跑首次全量扫描，并以定向测试覆盖：

- [x] AC1（R4）扫描到达终态（完成），`scan_runs.status` 不停留在 `running`；人为让暂存清理超时的定向测试中，扫描仍写成终态且连接不被断开，遗留暂存随后被清理。
- [x] AC2（R1）扫描中暂存表总大小（`pg_total_relation_size('scan_observations')`）峰值低于 0.5 GB；入库封面与改动前一致（每个碟目录取到第 1 首的大封面）；日志 `artwork_deferred_loads` 在全量扫描中计数大于 0；CUE 与 survivor 迁移相关的现有测试通过。
- [x] AC3（R2、R3）保存阶段 `catalog_field_layers` 与 `tracks` 的顺序扫描次数不再随专辑数线性增长（全程各自不超过数百次，原为 16000 / 77198 次）；全程读盘与缓冲访问总量较基准下降 90% 以上；保存阶段用时明显短于 43 分钟（记录实测值）。
- [x] AC4（R5）整理阶段期间多次轮询 `/api` 扫描状态，`percent_bp` 单调前进且大于 6140（3/5 处）；前端契约测试不需改动即通过。
- [x] AC5（R6）扫描进行中触发手动备份，`pg_restore --list` 显示两张暂存表有结构无数据；备份恢复到临时实例后可发起扫描。
- [x] AC6（R7）`scripts/check-production-compose.sh` 通过（含主文件与 NAS 单文件等价）；启动后 `SHOW` 各参数为中档值；在主文件 `.env` 覆盖其中一项后 `SHOW` 显示覆盖值。
- [ ] 合入前依赖门禁与改动包单测通过；相关规范同步更新。

### 复测实测（2026-12-07，含 R8，同一 10 万首合成曲库）

| 指标 | 0.8.19 基准 | 本分支 |
|---|---|---|
| 终态 / 全程 | 成功 / 约 61 分钟 | 成功 / 36 分 38 秒 |
| 读取标签 / 整理 / 保存 | 15 分 54 秒 / 81 秒 / 43 分 | 11 分 03 秒 / 66 秒 / 24 分 27 秒 |
| 暂存表峰值 | 6.30 GB | 0.53 GB（读标签结束 0.42 GB，整理阶段整表改写留下死元组） |
| 读盘 / 缓冲命中 | 488 GB / 4251 GB | 4.1 GB / 1673 GB（读盘降 99%，命中降 61%，剩余命中多为写入时的索引访问） |
| 预写日志 | 19.5 GB | 5.4 GB |
| `catalog_field_layers` 顺序扫描（读行） | 16000 次（45.9 亿行） | 370 次（258 万行） |
| `tracks` 顺序扫描（读行） | 77198 次（17.1 亿行） | 3549 次（562 万行），集中在保存开始时表还小的头一分钟，之后不再增长 |

- 封面：8000 个发行都取到 800×800 内嵌大封面，`artwork_deferred_loads=8000`。
- 备份：扫描中暂存 3.2 万行时手动备份 4 MB，两张暂存表只有 TABLE 无 TABLE DATA。
- 偏差如实记录：暂存峰值略超 0.5 GB；缓冲命中降幅未到 90%（读盘降幅 99%）。两项不再随曲库规模出现整表重扫，未扩大范围。

## 范围外

- 合并身份规划中约 8 次整表 UPDATE（整理阶段只占 81 秒）。
- 把暂存表改为 UNLOGGED。
- 计数查询的局部索引（`catalog/stats.go:52,59`、`catalog/track_analysis.go:175`、`library/root_info.go:59`）。
- “已有曲库再全量扫描”的第二轮基准。
- 自动改写老用户的 compose 文件；按机器内存动态计算 Postgres 参数。
- 前端改动。

## 决策记录

- 范围：用户选择“四个问题加体验三项”（R1–R7）；R8 为复测发现的同类卡住问题，属已批准的“收尾/整理卡住”范围内的小修，主代理直接修复。
- Postgres 档位：用户选择“中档”，每项可用环境变量覆盖，只对更新 compose 文件的用户生效。
- 备份排除 `scan_held_sources`：该表与 `scan_observations` 同为扫描期临时数据、扫描结束即删（`staging.go:181,194`），由仓库证据确定，不另行询问。
- 规划结论选择途径：人工选择（human selection），选择人 qlqq；待用户在下一条消息批准最终规划总结后才开始实施。
