# 全库重做合同

设置 › 曲库 › 全库处理里的全部重新修正、全部重新查询、全部重新判断与全库重扫。需求见任务 `11-28-full-redo`；对「人工改过的不动」的例外见 [ADR 0011](../../../docs/architecture/adr/0011-library-redo-forced-revert.md)。整理链的其余合同见[自动整理合同](./curation-contracts.md)。

## 1. 共同规则

- 迁移 `0132_curation_redo`：两个 `redo_requested_at`、待定项 `rejudge` 类与 `decision_operation_id`、`curation_redo_runs`。回退把 `kept` 改回 `undetermined`、删除 `rejudge` 项。
- 接口都在 `/api/v1/admin/curation` 下，管理员、同源，写入带 UUID `Idempotency-Key`；收据按管理员与键区分，同键不同命令或参数为 `409 idempotency_conflict`，重放返回首次结果。
- 重做的工作排在平时新进来的工作之后，共用每日 token 上限。
- 全库重扫进行中，三个独立的全部重做返回 `409 redo_running`（`details.run` 为进行中的运行）。
- 管家工具：`get_redo_preview`、`redo_all_corrections`、`requery_all_releases`、`redo_unsettled_judgements`（入参 enum 只有 `unsettled`）。全部重判与全库重扫的开始、停止不登记，原因写在 `steward/apitools/exclusions.go`。

## 2. 全部重新修正

- `POST /corrections/redo`（无请求体）→ `{count}`：`status='done' AND run_id IS NULL` 的范围打 `redo_requested_at`、attempts 清零；搁置的回到 waiting；清除修正暂停。
- 领取：waiting 先于重做范围；领取重做范围只写 run_id 与领取时间，状态保持 `done`，旧值继续生效，「需要关注」不清空。
- 重做轮首轮也只看本地材料，每格填本地出处支持的修正或占位符 `无`。占位格 与旧修正冲突时，在同一次格式修复消息中附旧值和依据追问。`keep` 经本轮核对后沿用，`scan` 撤回到扫描值；缺少有效决定时按 `keep`。已撤销或被人工覆盖的值不参与追问。
- 写回：在现有整轮写回事务里清标记；本轮的值、出处与署名拆分和上一轮完全相同时回滚候选写入、保留原操作归属，只保存核对结果。依据变了仍按整轮替换。
- 失败：保持 `done` 与旧值，按 5 秒、10 秒退避；第三次失败清标记并写 `last_error`。调度器重启时恢复在途重做项。
- 进度 `correction.redo_waiting`：打了标记、还没重做完的范围数。

## 3. 全部重新查询

- `POST /requery {"scope":"all"}` → `{count}`；独立入口只接受 `all`。原有 `POST /recheck`（重新查询没定的）不变，单独使用时仍是最高优先级。
- 范围：可见、可整理的发行，包括已确定的程序匹配。不重查：人工选定、人工驳回（`curation_active_match_dismissals`）、管家写的对应、靠模型线索找到的（`found_via_hint`）、模型认定的匹配。
- 标记：`manual_requested_at = redo_requested_at = stamp`，队列排名 5（新工作 1–4 之后）；已匹配的写 `result.full_requery`。
- 路由：跳过已有对应的捷径从头匹配，再与旧结果比：同发行或同组只刷新检查时间；同组别的版本走现有换版；别的发行组时保留旧对应与已匹配结论，冲突列表写 `requery_disagrees`（两个候选），同一分歧只更新同一行；取证失败保留旧对应并记错误，标记留着重试。写入前再核对人工决定与批次标记。
- 计数：`RequeryCounts{unsettled, all, excluded}`，`all + excluded` 等于可见可整理发行数，重叠的排除原因只计一次。

## 4. 全部重新判断

- `POST /judgements/redo {"mode":"unsettled"|"all"}` → `{count, reopened, rejudged}`。
- 结论 `kept`：名字核对与专辑并入的「保持不改」从此单独存为 `kept`（被守卫挡下的 keep 与拿不准仍是 `undetermined`）；在「已处理」判定中与 `undetermined` 等价。
- 方式一 `unsettled`：kind 为 `verify_name`、`verify_artist_credit`、`verify_artist_merge`、`release_merge`、`local_cleanup` 中搁置的与 `resolved/undetermined`（不含 `kept`）；每个问题只取最新一条；`local_cleanup` 只取当前规则版本；放回时 `evidence.redo` 记 `run`、`prior_status`、`prior_resolution`，同类队列中排在新工作之后。
- 方式二 `all`：
  - 搁置、`undetermined`、`kept` 照方式一原地重开；`different` 原地重开带 `evidence.rejudge=true`（豁免否定对过滤；新结论 same 时同事务删否定对再执行）。
  - `model_verified`（名字、艺人对应、艺人合并）与模型做的 `release_auto_merge` 逐条建影子项 `kind='rejudge'`，evidence `{of, of_kind, prior_verdict, operation_id, snapshot, requested_by, redo_run}`，排在模型队列最后；原操作被撤销后不再领取。
  - 人定的（`suggestion_recorded`、`user_selected`、人工确认的异常、`artist_web_generation`）不选；`decision_operation_id` 为空的计 untraceable，不入队。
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

- `POST /redo-runs {"mode":"keep_settled"|"redo_settled"}` → `202 {run}`；已有运行 `409 redo_running`；已有普通扫描 `409 scan_running`。启动在同一事务里经 library 端口开始全量扫描并插入运行。
- 阶段 scan → corrections → query → judgement，上一阶段完成才开始下一阶段：
  - scan：扫描成功且程序整理跑完一轮；失败、取消或不完整 → 运行 `failed` 并写原因，后续不执行。
  - corrections：同第 2 节，以阶段时间戳打标，没有剩余即完成。
  - query：`keep_settled` 用 unsettled，`redo_settled` 用 all；没有带本阶段时间戳的工作状态即完成。
  - judgement：`keep_settled` 方式一，`redo_settled` 方式二；本运行放回与影子项都结束即完成。
- 没配模型或需人工解除的模型暂停：corrections、judgement 跳过并记入 `skipped`；MusicBrainz 停用：query 跳过。每日上限、上游额度或临时故障时阶段等待，`reason` 写原因，恢复后继续。
- `RedoRunner` 随应用启动，每 5 秒或被唤醒时锁运行行推进；重启后从数据库恢复。
- `POST /redo-runs/{id}/cancel` → `{run}`：扫描阶段同时取消扫描；清除本运行的标记；放回且仍等待的项恢复原状态与结论；等待中的影子项 `resolved/canceled`；在途工作照常写回，不再被重复排队。重复取消返回已保存的终态。
- `RedoRun`：`id, mode, state(running|succeeded|failed|canceled), stage(scan|corrections|query|judgement|done), stage_index(0 起，完成为 4), stages:[{name, state(pending|running|done|skipped), remaining|null}], reason, skipped, started_at, finished_at`。进行中的 `reason` 是这一步在等什么。
- `GET /redo/preview` → `{corrections:{scopes}, query:{unsettled, all, excluded, available, reason}, judgement:{unsettled, all, by_kind, untraceable}, model:{available, reason}, run}`；`run` 只在运行中有值。
- `GET /progress` 的 `redo_run`：进行中的优先，否则最近一次终态，没有过为 null。

## 7. 测试锚点

- 迁移：`TestPostgreSQLMigrationRollbackRoundTrip`（132）、`TestPostgreSQLCurationRedoMigration`。
- `TestPostgreSQLCorrectionRedo`、`TestPostgreSQLRequeryAll`、`TestPostgreSQLJudgeNameKeep`、`TestPostgreSQLCurationRedoUnsettled`、`TestPostgreSQLRejudge`、`TestPostgreSQLForcedRevert`、`TestPostgreSQLRedoRun`。
- 接口样本：`curation/redo-*.json`、`curation/progress-redo.json`、`errors/redo-running.json`、`errors/redo-scan-running.json`。
