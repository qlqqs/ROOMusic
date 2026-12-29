# 增量收尾不整表改写

父任务：`12-28-scale-200k`。依据：`temp/scale-review-20261228/reports/scan-io.md`（主仓库，只读）的 H1、M2、M3、M4、L4、L6，`reports/db-schema.md` 的第一条（触发器转换表与修订号），待办编号 S1、S8、S9、S10、S20、S21、D1。

## 目标

20 万张的曲库没有改动时，每天的整库增量扫描（以及降级轮询）只做与目录数成正比的轻量工作：不再逐首改写 240 万首曲目，不再为 20 万个发行重算确认签名。局部扫描（监视触发）只读涉及目录的曲目。扫描结果与改前完全一致。

## 现状

- `library/scan_dir_states.go:453-489` 的 `observeSkippedDirectories` 在收尾事务里对签名命中（跳过）的目录执行 `UPDATE tracks SET observed_at=now()`，范围是整根在场曲目；`tracks` 上有十来个索引，页面写满后做不成 HOT 更新。
- 随后 `ingest.FinishScanConfirmation`（`confirmation.go`、`confirmation_scan.go:49,92`）按 `observed_at >= 扫描开始时间` 判断发行是否本轮全部看到，对整根全部发行重算确认。
- `tracks.observed_at` 的读者：`scan_feedback_missing.go:35`（缺失对账）、`confirmation_scan.go:49,92`、`governance/claim_read.go:30`（认领的“最后看到”时间）、`governance/issue_read.go:690`（问题核对列出的曲目时间）。写入者另有 `candidate_state.go:79`、`held_sources.go:42`、`persist_track.go:239,252`。
- `identity_plan.go:256,432` 的局部扫描条件写成 `($3::text[] IS NULL OR TrackDirectorySQL=ANY($3))`，用不上 0180 的 `tracks_scan_directory_idx`（按 `md5(目录)`）。
- `scan_dir_states.go:205-233`、`scan_scope.go:196` 用 `curation_scan_files` 视图对整根做 DISTINCT 求目录集合。

## 要求

- R1 目录级观察（S1）：跳过的目录不再逐首改写曲目，改为在目录状态上记录本轮观察（例如 `library_directory_states` 加一列 `observed_at` 或 `observed_scan_id`；用一条集合语句更新跳过的目录）。所有读 `tracks.observed_at` 的地方改为读“有效观察时间”＝曲目自身时间与所在目录观察时间中较晚者，读法只定义一处（SQL 片段或视图），结果与改前一致：
  - 缺失对账、确认、认领“最后看到”、问题核对曲目时间，在改前改后同一序列的扫描下得到相同结果。
  - 目录状态的删除、重建、根目录停用与恢复时，目录观察时间的去向要与原来曲目时间的去向一致（例如目录不再存在时不能让其中的曲目显得“刚看到过”）。
- R2 确认只算变化的发行（S1、S9）：整根增量收尾时，曲目全部位于跳过目录、上一轮已确认、确认输入没变的发行不重新计算；局部扫描的确认只看覆盖目录里的发行（走目录索引），不按 `observed_at` 扫整根。确认结果（哪些发行被确认、确认签名）与改前一致，CUE 和跨目录多碟要特别对照。
- R3 局部扫描走目录索引（S8）：`identity_plan.go` 的两处条件在有目录列表时改成能用 `tracks_scan_directory_idx` 的写法（按 `md5(目录)` 匹配再核对全文，或 `scan_same_directory`），没有目录列表时保持整根语义。
- R4 目录集合取自目录状态（S10）：目录增删检测与删除子树查询不再对 `curation_scan_files` 视图整根 DISTINCT；改为对曲目的目录表达式直接取（覆盖音频、CUE 父目录、CUE 表三种路径），或用目录状态里上一轮的目录集合，结果与改前一致。
- R5 （S21）整树遍历时，签名命中的目录不再逐行重写解析缓存的“已看过”标记；清理时按目录判断，结果与改前一致（被删文件的缓存照样清掉）。
- R6 （S20）目录清单离开目录时就算出最终摘要，不为每个目录同时保留两个哈希状态；签名值不变。
- R7 只改观察时间的写入不推进读取修订号（数据库审查 db-schema 第一条）：`candidate_state.go:75` 的 `TouchTracks`（每个保存批对没变化的候选执行）、`held_sources.go:42`，以及 R1 之后仍逐首写 `observed_at` 的地方，在事务里设一个局部开关（仿 0187 的 `roomusic.tag_writeback_rebase`），让 `tracks` 上的 `catalog_read_update` 与 `local_scope_tracks_update` 触发器跳过。否则扫描期间每个保存批都会推进 `catalog` 修订号，让 Subsonic 全库浏览缓存反复失效重建。注意：读过的目录（没跳过）里的曲目仍要逐首写观察时间，不能改成目录级，否则目录里消失的文件不会被标为缺失。
- 迁移：允许加一个迁移（用集成分支当前的下一个空号，现为 0197；合入时如有冲突再重排），只加列、索引或改触发器，不重写大表；回退 SQL 恢复原状。
- 同步规范：`library-scan-incremental.md`、`curation-contracts.md` 第 4.2 节（稳定确认）里与观察时间、确认有关的描述。

## 不做

- 不改识别、归组、身份规则；不改签名的定义和跳过判断。
- 不改监视与轮询（另有子任务）。

## 验收

- 已有的增量扫描、确认、缺失对账、认领、问题核对相关用例全部通过（CI 跑全部集成用例）。
- 新增对照用例：同一合成曲库依次做首次扫描、无改动整根增量、局部改动、删目录、恢复目录、CUE 改动，每一步后比较“有效观察时间”、缺失状态、确认结果与按原写法计算的结果一致（原写法可在测试里用 SQL 模拟逐首更新得到期望值）。
- 新增用例：无改动的整根增量收尾不更新任何 `tracks` 行（比较 `xmin` 或更新计数）。
- 新增用例：只有未变化候选的保存批不推进 `catalog` 读取修订号。
- 新增用例：局部扫描的消失曲目查询在有目录列表时用上目录索引（小样本 `EXPLAIN`，配合 `enable_seqscan=off` 只在测试里用来确认索引可用）。
- 改动包整包单测、依赖门禁、迁移回退往返用例与写死迁移号的样本通过。
