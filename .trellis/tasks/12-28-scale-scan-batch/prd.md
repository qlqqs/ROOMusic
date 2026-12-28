# 扫描写入批量化

父任务：`12-28-scale-200k`。依据：`temp/scale-review-20261228/reports/scan-io.md`（主仓库，只读）的 H2、H5、M5、M6、L1–L3，待办编号 S2、S5、S12、S13、S14、S16、S17、S18。

## 目标

扫描写库时减少数据库往返和整表改写，让 240 万首的首次导入、换代重扫不再被逐条写入拖住；扫描结果（曲库内容、归组、报告计数、诊断）与改前完全一致。

## 要求

- R1 暂存写入批量化（S2）：`library/scanner.go` 的 `stageFileObservation` 与 `catalog/ingest/staging.go` 的 `StageObservation` 现在每个文件一个事务（BEGIN、`SET LOCAL synchronous_commit`、可选 EXISTS、INSERT、COMMIT）。改为攒一批（几百条）用一条语句写入、一个事务提交。
  - “同一封面范围（`organization_scope` + `artwork_scope`）只保留第一份内嵌封面（含延迟读取）”的规则不变：改用内存里的已暂存集合判断，并与 `DiscardChangedFile`、`DiscardStagedSheet`、`holdCueParents` 等删除暂存行的路径保持同步（删了行就从集合里去掉）。
  - 之后读取暂存表的步骤（规划、CUE 处理、丢弃、收尾清理）开始前，先把缓冲里的观察写入。
  - 单个文件暂存被拒（`staging_write_failure`，例如载荷超限）的语义不变：整批写失败时退回逐条写入，只让出错的那一条按原分类失败。
- R2 解析缓存写入批量化（S2）：`library/parse_cache.go` 的 `write` 改为按批写入；`cache.entries` 的内存登记、`parseCacheWrites` 统计、失败只记告警的语义不变。
- R3 扫描汇总不整表改写（S5）：`catalog/ingest/scan_feedback.go` 的 `SummarizeScanChanges` 不再用一条 UPDATE 改全部变化行再计数。改为在插入或更新变化行时就写好分类，或者计数时直接按原 CASE 条件算；先核对 `scan_feedback_changes.go:53` 等所有读写 `classification` 的地方，保证报告的分类、计数和明细与改前一致。目标是首次导入几百万条变化行时，汇总仍能在报告保存点的 500ms 限时内完成。
- R4 平铺目录的附件读取复用（S12）：同一个整理范围（同一目录）里，`discoverCandidateRipLogEvidence`、`attachments.go` 的目录列表与图片解码结果在范围内缓存复用，范围结束后丢弃。读到的内容与改前一致。
- R5 后台搜索补建批量化（S13）：`catalog/maintenance/batch.go` 逐个主体调 `searchindex.Apply`，改用 `searchindex` 里已有的按块刷新写法（`refreshSubjectChunk` 一类），保留“同代、同版本已完成就跳过”的判断和 `Written` 计数的含义；艺人补算里逐发行的估算查询改为按批查询。
- R6 缺失投影分块（S14）：`scan_feedback_missing.go:93-101` 一次刷新全部受影响发行，改为在同一事务内按块调用，语义不变。
- R7 指纹按页写入（S16）：`catalog/ingest/identity_plan.go` 的 `applyFingerprint` 每个文件一条 UPDATE，改为一页结果用一条 `UPDATE … FROM unnest(...)` 写入；失败计数、诊断与写入次序的语义不变。
- R8 腾位查询合并（S17）：`persist_track.go:192-225` 的 `vacateSourceIdentities` 对每个持有者做一次关联子查询，改为一次取出再判断。
- R9 附件一次插入（S18）：`persist.go:88-92` 逐行 INSERT 改为一条语句。

## 不做

- 不改识别、归组、身份匹配规则，不改范围划分和 10,000 条的范围上限。
- 不加迁移、不加暂存表索引（规范“扫描保存路径”一节）。
- 不动增量收尾、文件监视、移除根目录（另有子任务或暂缓）。

## 验收

- 已有的扫描集成用例全部通过（`internal/library`、`internal/catalog/ingest` 里与暂存、解析缓存、指纹、附件、扫描报告、后台补建相关的用例；CI 跑全部）。
- 新增用例：
  - 暂存批量与逐条写入得到相同的暂存行，包括同一封面范围只留第一份内嵌封面、丢弃后再暂存同一范围、批中一条超限被拒而其余写入。
  - 一次扫描的暂存事务数远少于文件数（例如 300 个文件不超过个位数次提交），用计数的执行器或 `pg_stat_xact` 一类方法断言。
  - 汇总：几千条变化行的扫描，报告分类计数与按原 CASE 逐行算的结果一致；汇总不再执行全表 UPDATE。
  - 后台补建批量后，搜索结果、`Written` 计数与逐个处理一致。
  - 指纹按页写入后，暂存行的指纹与逐条写入一致，失败的文件照样被扣下并记诊断。
- 改动包整包单测、依赖门禁通过。
