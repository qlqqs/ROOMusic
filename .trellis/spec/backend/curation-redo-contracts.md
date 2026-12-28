# 全库重做合同

设置 › 曲库 › 全库处理里的全部重新修正、全部重新查询、全部重新判断与全库重扫。需求见任务 `11-28-full-redo`；对「人工改过的不动」的例外见 [ADR 0011](../../../docs/architecture/adr/0011-library-redo-forced-revert.md)；插件重查、全新重做与重判排除人定结论见 [ADR 0013](../../../docs/architecture/adr/0013-library-fresh-redo.md)（任务 `12-04-full-redo-fresh`）。整理链的其余合同见[自动整理合同](./curation-contracts.md)。

## 1. 共同规则

- 迁移 `0132_curation_redo`：两个 `redo_requested_at`、待定项 `rejudge` 类与 `decision_operation_id`、`curation_redo_runs`。回退把 `kept` 改回 `undetermined`、删除 `rejudge` 项。
- 迁移 `0155_fresh_redo`：`curation_redo_runs` 加 `backup_name`、`reset`，阶段约束加 `backup`、`reset`。回退把进行中的全新重做置 `failed`，删除已结束运行里的 `backup`、`reset` 阶段。
- 迁移 `0156_prune_swept_operations` 使用最近一次已提交的 `reset.swept_through` 清理旧操作。没有清扫记录时不删除数据。回退仅移除清理函数；逐条操作只能从清扫前的整库备份恢复。
- 接口都在 `/api/v1/admin/curation` 下，管理员、同源，写入带 UUID `Idempotency-Key`；收据按管理员与键区分，同键不同命令或参数为 `409 idempotency_conflict`，重放返回首次结果。
- 重做的工作排在平时新进来的工作之后，共用每日 token 上限。
- 全库重扫进行中，三个独立的全部重做返回 `409 redo_running`（`details.run` 为进行中的运行）。
- 写入闸门 `operations.GuardRedoWrite`（`RunInTx` 与清除已忽略标记调用）：程序写入只在 `backup`、`reset` 阶段返回 `409 redo_running`；人工与管家写入（`origin` 为空、非整理来源、人工确认、人工审定或 `provider='steward'`）在 `redo_settled` 运行期间都返回 `409 redo_running`。`keep_settled` 期间人工写入照常。全新重做自己的撤销（`WithFreshRedo`）与强制撤销不受挡。
- 管家工具：`get_redo_preview`、`redo_all_corrections`、`requery_all_releases`、`redo_unsettled_judgements`（入参 enum 只有 `unsettled`）。全部重判与全库重扫的开始、停止不登记，原因写在 `steward/apitools/exclusions.go`。

## 2. 全部重新修正

- `POST /corrections/redo`（无请求体）→ `{count}`：`status='done' AND run_id IS NULL` 的范围打 `redo_requested_at`、attempts 清零；搁置的回到 waiting；清除修正暂停。
- 领取：waiting 先于重做范围；领取重做范围只写 run_id 与领取时间，状态保持 `done`，旧值继续生效，「需要关注」不清空。
- 重做轮首轮也只看本地材料，每格填本地出处支持的修正或占位符 `无`。占位格 与旧修正冲突时，在同一次格式修复消息中附旧值和依据追问。`keep` 经本轮核对后沿用，`scan` 撤回到扫描值；缺少有效决定时按 `keep`。已撤销或被人工覆盖的值不参与追问。
- 写回：在现有整轮写回事务里清标记；本轮的值、出处与署名拆分和上一轮完全相同时回滚候选写入、保留原操作归属，只保存核对结果。依据变了仍按整轮替换。
- 失败：保持 `done` 与旧值，按 5 秒、10 秒退避；第三次失败清标记并写 `last_error`。回复截断（`output_limit`）和单项被拒（`request_rejected`）重试也不会变，不退避，立即清标记并写 `last_error`，范围仍是 `done`，不改成搁置。之后调高输出上限时，`last_error=output_limit` 的已完成范围重新打上重做标记。调度器重启时恢复在途重做项。
- 重做还没问到时文字变了，标记保留：范围仍是 `done`，先由本地复核旧答案，复核完才能领取。全部沿用时仍等重做；有新格子或丢掉过答案时转为 `waiting`、标记置空，由等待队列问，阶段剩余数照样计入。
- 进度 `correction.redo_waiting`：打了标记、还没重做完的范围数。

## 3. 全部重新查询

- `POST /requery {"scope":"all"}` → `{count}`；独立入口只接受 `all`。原有 `POST /recheck`（重新查询没定的）不变，单独使用时仍是最高优先级。
- 范围：可见、可整理的发行，包括已确定的程序匹配。不重查：人工选定、人工驳回（`curation_active_match_dismissals`）、管家写的对应、靠模型线索找到的（`found_via_hint`）、模型认定的匹配。
- 标记：`manual_requested_at = redo_requested_at = stamp`，队列排名 5（新工作 1–4 之后）；已匹配的写 `result.full_requery`。
- 路由：跳过已有对应的捷径从头匹配，再与旧结果比：同发行或同组只刷新检查时间；同组别的版本走现有换版；别的发行组时保留旧对应与已匹配结论，冲突列表写 `requery_disagrees`（两个候选），同一分歧只更新同一行；取证失败保留旧对应并记错误，标记留着重试。写入前再核对人工决定与批次标记。
- 识别插件（`subject='plugin_release'`）同口径入队：范围是启用插件的未匹配、冲突、查询出错与程序得出的插件匹配；排除人工或管家点名的插件匹配、整张忽略覆盖的来源。工作写 `result.requery_sources`（本轮要重查的插件）与 `full_requery`。插件落到别的发行时同上，保留旧匹配并记 `requery_disagrees`。来源先后不变：同一发行的 MB 重做工作没完成前插件工作等待（MB 停用时不等），MB 已匹配的发行插件不做名字检索。
- MB 停用但有启用的识别插件时，查询仍可用；本轮中途停用 MB 时清掉 MB 的标记，插件工作继续。
- 计数：`RequeryCounts{unsettled, all, excluded}` 按发行去重，同一发行同时有 MB 与插件工作只算一次；`unsettled` 与“重新查询”登记的发行一致，已被任一来源认出的发行不因插件没定下来而计入；`all + excluded` 等于可见可整理发行数，重叠的排除原因只计一次。

## 4. 全部重新判断

- `POST /judgements/redo {"mode":"unsettled"|"all"}` → `{count, reopened, rejudged}`。
- 结论 `kept`：名字核对与专辑并入的「保持不改」从此单独存为 `kept`（被守卫挡下的 keep 与拿不准仍是 `undetermined`）；在「已处理」判定中与 `undetermined` 等价。
- 方式一 `unsettled`：kind 为 `verify_name`、`verify_artist_credit`、`verify_artist_merge`、`release_merge`、`local_cleanup` 中搁置的与 `resolved/undetermined`（不含 `kept`）；每个问题只取最新一条；`local_cleanup` 只取当前规则版本；放回时 `evidence.redo` 记 `run`、`prior_status`、`prior_resolution`，同类队列中排在新工作之后。
- 方式二 `all`：
  - 搁置、`undetermined`、`kept` 照方式一原地重开；`different` 原地重开带 `evidence.rejudge=true`（豁免否定对过滤；新结论 same 时同事务删否定对再执行）。
  - `model_verified`（名字、艺人对应、艺人合并）与模型做的 `release_auto_merge` 逐条建影子项 `kind='rejudge'`，evidence `{of, of_kind, prior_verdict, operation_id, snapshot, requested_by, redo_run}`，排在模型队列最后；原操作被撤销后不再领取。
  - 人定的（`suggestion_recorded`、`user_selected`、人工确认的异常、`artist_web_generation`，以及有未撤销人工核对决定 `curation_verification_decisions` 的 `kept`、`different`）不选；人工写的否定对（`model='manual'`）在新结论 same 时也不删；`decision_operation_id` 为空的计 untraceable，不入队。
  - 影子结论相同或拿不准 → `rejudge_unchanged`，不产生新操作。结论变了 → 以影子项派生的键调用 `Reverter.RevertForced`，再执行新结论（身份 different 写否定对；名字 keep、并入 keep 靠撤销写的抑制）。结果存 `evidence.outcome`：`rejudge_replaced`、`rejudge_replaced_forced`、`rejudge_superseded`、`rejudge_failed`（`resolution='rejudge_failed'`，错误码在 `error_code`、`error_detail`）；被删的人工对应写 `removed_links`。原项更新为 `kept` 或 `different`。
  - 从此 `verificationWrite.finish` 与并入结案写 `decision_operation_id`；领取 `verify_*` 与 `release_merge` 时存 `evidence.decision_snapshot`。历史并入用 `ReadMergedReleaseEvidence(opID)` 重建题面，嵌套并入改写来源时 `rejudge_failed:merge_chain`。
  - 答案先落库（`evidence.verdict`）再执行；有答案无结果的影子项由程序队列启动与轮询时重放。
- 进度 `model.rejudge:{waiting, unchanged, replaced, superseded, failed}`。

## 5. 强制撤销

- 上下文标记 `operations.WithForcedRevert`，只由 `Reverter.RevertForced(ctx, actor, key, operationID)` 设置，任何 HTTP 处理器都不设置；返回 `operations.ForcedRevertResult{Forced, Superseded, RemovedLinks}`，与撤销同事务提交，同操作者同键重放得到同一撤销操作。

| 结果 | 强制时 |
| --- | --- |
| 模型改的字段 | 只还原仍由该操作持有的槽位；全部失效时 `Superseded`；两种情况都写抑制 |
| 艺人对应、外部对应 | 仍是模型那条就撤销；已被人工换掉时人工那条也删并写入 `RemovedLinks`；被另一自动操作换掉时 `Superseded` 并保留 |
| 艺人合并 | 跳过修订号检查，按 `before` 恢复被并入艺人的重定向与覆盖，保留存活艺人后来的改名与对应；失败码 `artist_missing`、`artist_redirect_changed`、`later_artist_split`、`artist_mapping_changed` |
| 专辑并入 | 只越过「之后有分组调整」；失败码 `later_claim`、`later_merge`、`source_has_media`、`source_revision_changed`、`merge_changed`；收藏与评分增量恢复，并入后新加的保留 |

- 非强制路径行为不变：被挡住的仍返回 `revert_conflict`。

## 6. 全库重扫

- `POST /redo-runs {"mode":"keep_settled"|"redo_settled"}` → `202 {run}`；已有运行 `409 redo_running`；已有普通扫描 `409 scan_running`；`redo_settled` 时备份目录不可用 `409 backup_unavailable`（`message` 为原因）。`keep_settled` 在同一事务里经 library 端口开始全量扫描并插入运行；`redo_settled` 先只插入运行并经 `ReserveFreshRedo` 预留下一次扫描，预留期间普通扫描返回 `ErrRedoRunning`，到 scan 阶段再开始全量扫描。
- `keep_settled` 阶段 scan → corrections → query → judgement；`redo_settled`（全新重做）前面多 backup → reset。上一阶段完成才开始下一阶段：
  - backup：以 `pre_redo` 来源做整库备份，文件名写 `backup_name`；失败 → 运行 `failed`，不做任何撤销。从这份备份恢复时，运行置 `canceled`。
  - reset：进入时把截止时间写入 `stage_stamp`。截止前、未被撤销、类型不是 `revert` 的操作按 `(created_at, id)` 倒序每批 50 条，在 `WithFreshRedo(ctx, runID)` 下撤销：跳过「之后有修改」与修订号检查，不写已忽略标记，撤销操作的 `batch_id` 为运行 ID。游标 `reset.cursor_time/cursor_id` 与本批同事务提交，重启后接着做。单条失败用保存点回滚，按 `{type, code}` 计入 `reset.failed`；`artist_split`、`model_correction_withdrawal` 不单独撤销，计为 `not_revertible`。有结构改动的批次前后快照专辑级、艺人级收藏与评分，按曲目归属搬到拆回后的条目（一个拆成多个时每个都带上）。
  - reset 收尾在同一事务内还原扫描时的分组和介质、删除剩余整理数据，并删除 `created_at <= stage_stamp` 的全部操作及指向它们的撤销记录，包括本次重做写下的撤销。管家计划项保留，旧操作引用置空。宽松匹配撤销回执保留页面与游标偏移，清空对应的旧操作编号。按发行重算显示值，移除已用完的 reset 游标，写入 `reset.swept_through`。清扫事务提交前中断时，已提交批次的操作记录仍在。
  - 运行保留撤销成功数与分类型失败数；未归类的 `operation_failed` 另记 Warn，含运行编号、操作编号、操作类型和原始错误。逐条审计查阅重做前的整库备份。
  - 工作状态重置为待做并 `generation+1`。本地分组待定项与修正复核的键在做过清扫后加上最近一次清扫运行 ID 的命名空间（没做过时键不变）。
  - scan：扫描成功，或只有局部失败（`error_message='scan_partial'`，见[扫描完整性](./library-scan-pipeline.md)），且程序整理跑完一轮；失败、取消或其他不完整 → 运行 `failed` 并写原因，后续不执行。个别文件读不了或存不进去时扫描仍算成功。
  - corrections：同第 2 节，以阶段时间戳打标，没有剩余即完成。
  - query：`keep_settled` 用 unsettled（含没定下来的插件来源）；`redo_settled` 用 all，MB 与插件全部从头匹配，旧结论已清除，不记冲突。没有带本阶段时间戳的 `release`、`plugin_release` 工作状态即完成。
  - judgement：`keep_settled` 方式一；`redo_settled` 不重判（旧结论已清除），等运行开始后新产生的待定项都结束即完成。
  - 三步的剩余数只等能处理的项：未确认、也不会自己确认的发行（`ingest.ConfirmationStalledSQL`，以本步骤时间戳为界）不计入，含这类发行的修正范围、目标或成员含这类发行的待定项，以及 MusicBrainz 停用期间的 `verify_name`（`verifyNameSourceReadySQL`，与模型派发同一条件）也不计，已在处理中的照算。计入会让步骤永远结束不了。这些项保留标记，之后由日常队列处理。扫描刚结束、还在等 60 秒和确认扫描的发行照算剩余。
- 没配模型或需人工解除的模型暂停：corrections、judgement 跳过并记入 `skipped`；MusicBrainz 停用：query 跳过。每日上限、上游额度或临时故障时阶段等待，`reason` 写原因，恢复后继续。
- `RedoRunner` 随应用启动，每 5 秒或被唤醒时锁运行行推进；重启后从数据库恢复。
- `POST /redo-runs/{id}/cancel` → `{run}`：backup 阶段立即写终态；reset 阶段已提交的批次不回退，关闭本运行的批次；扫描阶段同时取消扫描；清除本运行的标记；放回且仍等待的项恢复原状态与结论；等待中的影子项 `resolved/canceled`；在途工作照常写回，不再被重复排队。重复取消返回已保存的终态。
- `RedoRun`：`id, mode, state(running|succeeded|failed|canceled), stage(backup|reset|scan|corrections|query|judgement|done), stage_index(0 起，完成为阶段数), stages:[{name, state(pending|running|done|skipped), remaining|null}], reason, skipped, started_at, finished_at, backup_name|null, reset:{reverted, failed:[{type, code, count}]}|null`。`keep_settled` 四个阶段、`reset` 为 null；`redo_settled` 六个阶段。reset 阶段的 `remaining` 是剩余待撤销操作数。进行中的 `reason` 是这一步在等什么。
- `GET /redo/preview` → `{reset:{operations}, backup:{available, reason}, corrections:{scopes}, query:{unsettled, all, excluded, available, reason}, judgement:{unsettled, all, by_kind, untraceable}, model:{available, reason}, run}`；`reset.operations` 是未撤销的非 `revert` 操作数；`run` 只在运行中有值。
- `GET /progress` 的 `redo_run`：进行中的优先，否则最近一次终态，没有过为 null。

## 7. 测试锚点

- 迁移：`TestPostgreSQLMigrationRollbackRoundTrip`（132、155）、`TestPostgreSQLCurationRedoMigration`。
- `TestPostgreSQLCorrectionRedo`、`TestPostgreSQLRequeryAll`、`TestPostgreSQLJudgeNameKeep`、`TestPostgreSQLCurationRedoUnsettled`、`TestPostgreSQLRejudge`、`TestPostgreSQLForcedRevert`、`TestPostgreSQLRedoRun`。
- 插件重查：`TestPostgreSQLRequeryAllPlugins`、`TestPostgreSQLRequeryAllPluginsKeepSettled`；重判排除人定结论：`TestPostgreSQLRejudgePreservesManualDecisions`、`TestPostgreSQLRejudgeSamePreservesManualNegativePair`。
- 全新重做：`TestPostgreSQLFreshRedoMatchesInitialImport`（与同一批文件首次添加的整理结果逐项相同、个人数据保留、清扫后程序写入不撞旧回执）、`TestPostgreSQLFreshRedoBackupFailure`、`TestPostgreSQLFreshRedoResetCheckpoint`、`TestPostgreSQLFreshRedoWriteGate`。
- 接口样本：`curation/redo-*.json`（含 `redo-preview-reset-failures`）、`curation/progress-redo.json`、`errors/redo-running.json`、`errors/redo-scan-running.json`。
- 重做用例的阶段推进用程序时钟（`newProgramClock`、`redoStageFixture.programClock`）逐轮放行：先等推进器报告等待的阶段或原因，再 `advance`。不要让扫描、整理、重查共用一个墙钟期限，也不要把首轮整理时钟设在扫描终态之后，否则推进器可能抢在测试驱动前消费重查。CI 分片并行时两种写法都失败过，扫描提速后更容易触发。
