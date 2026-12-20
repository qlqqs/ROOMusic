# 实现报告：scan-fix-model-runtime

实现代理：Claude Opus 5.5（high）。工作目录 `scan-model-runtime`，分支 `fix/scan-model-runtime`。未提交 Git。

## 1. 改动文件

| 文件 | 说明 |
| --- | --- |
| `backend/internal/curation/model/correction.go` | R1：被拒批次拆单项、单项搁置、连续十项转 configuration；L10 修正批次占用日额度；daily_limit 延期改为整批全部延期 |
| `backend/internal/curation/model/day_budget.go`（新） | L10：进程内日额度占用账本（预留、结算、释放、领取闸门） |
| `backend/internal/curation/model/scheduler.go` | Launcher.CorrectionText 新签名；会话路径 DailyOutputBudget 改为预留、Usage 改为结算；领取闸门；进程内冷却上限 10 分钟改 3 分钟（L11） |
| `backend/internal/curation/model/status.go` | L11：RetryModel 探测前清除进程内冷却与退避 |
| `backend/internal/curation/model_failures.go` | 导出 `RejectionKey`、`FailureStreakLimit`、`RejectionStreakFailure`，待定项与修正范围共用同一“相同拒绝”判定和暂停文字 |
| `backend/internal/curation/correction_scopes.go` | **越界的最小改动（R1 必需）**：`FailCorrection` 对 `request_rejected` 与 `output_limit` 一样立即搁置、不重试 |
| `backend/internal/curation/settings.go` | L7：调高或取消日上限时，放回延到下一个额度日零点的待定项和修正范围 |
| `backend/internal/steward/httpapi/fill_trial.go` | R8：`FillTrialMessages` 按读流步骤用 `provider.BackgroundRetry` 短重试；`RemainingDay` 改为每次出站前调用的 `DailyOutput` 回调；L6：额度压低的上限截断返回 `daily_limit`；`FillTrialText` 去掉 day 参数 |
| `backend/internal/steward/httpapi/probe.go` | L9：探测改为“无锁读 → 事务外网络请求 → 短事务写入”；全实例并发上限 2 |
| `backend/internal/steward/httpapi/handlers.go` | L9：`Handlers` 增加 `probes` 信号量（`golang.org/x/sync/semaphore`，go.mod 已有该模块） |
| `backend/internal/app/fill_trial.go` | R8：只读试填去掉自己的三次重试循环；`fillCallError` 只返回码；`CorrectionText` 新签名，把此前各次用量并入 day 回调 |
| `backend/internal/app/fill_trial_repair.go` | 逐项修复改用 `DailyOutput` 回调；余量为零时不发送（行为同旧版） |
| `.trellis/spec/backend/curation-contracts.md` | 5.1 表格、额度预留、L6/L7、相同拒绝判定、进程内冷却 3 分钟与手动重试、修正范围被拒、设置 PUT、试填报告 |
| `.trellis/spec/backend/steward-runtime-contracts.md` | 探测流程（4.3 节与取消表）、FillTrialMessages 共用 BackgroundRetry |
| 测试文件（只为编译） | `fill_blank_integration_test.go`、`fill_trial_repair_integration_test.go`、`fill_trial_repair_test.go`（加 `fixedDay` 辅助）、`fill_trial_status_test.go`、`fill_trial_test.go`、`steward/httpapi/fill_trial_integration_test.go`、`curation/model` 两个测试替身：签名跟随改动，语义保持 |

ADR 0009 未改：代码改为与 ADR 一致（见 L11）。

## 2. 各需求的改法与取舍

### R1 修正批次 400 停摆

- `correctionBatch` 不再把 `request_rejected` 改成 `configuration`，交给 `rejectCorrections`：
  - 多项：逐项调用 `correctionBatch` 单项重发（不是对半拆）。
  - 单项仍被拒：`FailCorrection(..., "request_rejected")`，范围直接 `shelved`、`last_error='request_rejected'`，不重试。其余项照常完成。
  - 计数：`curation.RejectionKey`（HTTP 状态 + 错误码；错误码缺失或为 `error`、`invalid_request_error` 时用去掉请求编号的原文），与待定项的规则同一处定义。连续 10 个不同范围同一键 → `SetModelFailure(RejectionStreakFailure(f))`，`pause_kind=configuration`，文字与待定项相同。
- 取舍：
  - 计数放在调度器进程内（`Scheduler.rejectionSeries/rejected`）。`curation_model_state.streak_items` 是 uuid[]，修正范围的键是目录键，放不进去；不新增表或迁移。代价是进程重启后从零计。
  - 有范围成功写入或换了拒绝键时清零。
  - 规范只写“整批 HTTP 400 拆单项”。修正路径对任何 `request_rejected` 整批都拆单项（含 413/422 等），避免一次拒绝搁置整批八个目录。
- 防循环：被拒的范围都已 `shelved`，手动重试后不会再先领到它们；第十项触发暂停时，同批未发的项释放回 `waiting`，下次领取的是未试过的项。

### R8 修正请求短重试

- 只读试填和模型修正都经过 `httpapi.FillTrialMessages`。它现在按读流步骤调用 `provider.BackgroundRetry`，与管家会话后台主调用（`runtime.readStep`）用同一个策略函数：只重试 `temporary`，含首次最多 5 次，10 秒内发起，遵守 `Retry-After`（以及 recoveryStream 带回的恢复时刻）。
- 重试用尽才把 `temporary` 交回调度器，进入 `SetModelFailure` 的全局暂停。各次尝试的 usage 合计返回。
- `provider.SingleAttempt` 仍保留：会话、探测都在用，它让 HTTP 层不做另一套重试。
- `app/fill_trial.go`：
  - 试填 `batch` 去掉自己的三次循环（递增 300ms），一次调用内已含重试；
  - `fillCallError` 不再返回 retry/after（已无调用方）。
  - 原 640 行“丢弃 retry 与 after”的问题随之消失：重试在下层完成，`backgroundFailure` 原样带出 `RetryDelay`。

### L10 在途预留 + L6 上限来源

- 新文件 `day_budget.go`：调度器内存账本 `dayBudget{holds map[*dayHold]int64}`。
  - 修正批次和会话各有一个 `dayHold`；同一持有者依次发请求，新预留替换旧的。
  - `reserveDay(n)`：在账本锁内读 `TodayUsage`，计算 可用 = 日上限 − 已记账 − 其他在途预留 − n。
  - 可用量按“运行中的工作包数 − 已有预留数”均分，作为本次回复上限；预留 = n + 回复上限。
  - `settleDay`：在同一把锁内记账（`RecordItemUsage` / `AddModelUsage`）并删除预留，读和结算不会漏算或重算。
- 余量不足时：
  - 有其他在途预留：`hold.waiting=true`。本项放回，不延到次日；`dispatchFor` 用 `dayHeld` 闸门，在途预留占满余量时不领新项，等结算后的 Wake。
  - 没有在途预留：按旧逻辑延到次日。
- 修正路径的 n 包括本批此前各次请求尚未记账的用量（首轮 + 逐项修复 + 重试），由 `CorrectionText` 和 `FillTrialMessages` 逐层累加。
- L6：`FillTrialMessages` 记下本次回复上限是否由日余量压低（比 `max_output_tokens` 小或未设）。
  - 压低的截断返回 `ModelUnavailable{daily_limit}`：多项先对半拆，单项延到 `NextBudgetDay`，不记 `output_limit`。
  - 配置值造成的截断仍是 `output_limit`，搁置。
  - 顺带修了旧代码：daily_limit 分支在循环里 `return`，只延期了第一项；现在整批一起延期。
- 取舍：
  - 不落库。整理和手动艺人联网只由本进程调度器发出，崩溃后不会留下虚占的用量；不加迁移。
  - 均分会让临近日上限时单次回复上限变小。被均分压低的截断也算额度不足，延到次日（或调高额度时放回）。余量充足时均分值远大于实际回复，没有影响。
  - 会话路径的截断由 runtime 处理（不在范围），这里只改预留与结算。

### L7 调高日额度后恢复

- `UpdateModelSettings`：`daily_token_limit` 调高或取消时，在同一事务内把 `next_attempt_at = NextBudgetDay(now)` 的待定项（`waiting_model/waiting_route`）和修正范围（`run_id IS NULL`）改为 `NULL`。
- 额度延期一律写下一个额度日零点，按这个时刻识别；其他延期（来源恢复、空答 5/10 秒）不会恰好落在零点。处理器保存后已有 `h.model.Wake()`。

### L9 探测持锁

- `probe`：
  1. `GetUserSettings` 无锁读，合并、取密钥；
  2. 取信号量（全实例 2 个，等待时不占数据库连接，请求取消即退出）；
  3. 事务外预检和 `provider.Probe`；
  4. 失败直接返回错误信封和报告，不写库（同旧版）；
  5. 成功时 `UpdateUserSettings` 短事务锁行，按最新设置重新合并补丁。若端点、协议、模型、密钥密文与探测前快照相同，写入探测结果、清空 overrides、写协议；否则只保存提交的字段，不写探测结果。
- 取舍：只限并发，不做 singleflight 合并。不同用户、密钥的探测不能共享结果，限并发已满足“不占满连接池”。探测期间设置被他处改动时不新增错误码（避免动接口样本），只是不保存过期的报告。
- `cancelRuns` 改为比较事务内重新锁定的快照。

### L11 冷却时长

- 历史：
  - `95b33a73`（2026-11-26 10:03）把冷却从“10 分钟起、最长 6 小时”改为“5 秒起、最长 10 分钟”。提交说明写“参照 sub2api”，没有说明为何取 10 分钟。
  - ADR 0009 在同日 16:23 才创建，逐条经用户确认写“最长 3 分钟”。
  - 结论：ADR 是后定的决定，代码没有在 ADR 之后有意改长，按 ADR 改代码。
- `providerBackoffLimit = 3 * time.Minute`；与持久化暂停的 180 秒一致。
- `RetryModel` 在能重试时先清 `providerUntil/providerBackoff/activeBackoff` 再探测。

## 3. 验证（本轮实际运行，均在 backend/ 下用 `mise exec --`）

| 命令 | 结果 |
| --- | --- |
| `gofmt -l` 改动和新增的 Go 文件 | 无输出，通过 |
| `go build ./...` | 通过 |
| `go vet ./internal/app/ ./internal/curation/... ./internal/steward/httpapi/ ./internal/steward/provider/` | 通过 |
| `go test ./internal/curation/ ./internal/curation/model/ ./internal/steward/httpapi/ ./internal/steward/provider/ -count=1` | 全部 ok（未设 `ROOMUSIC_TEST_DATABASE_URL`，集成用例跳过） |
| `go test ./internal/app/ -count=1` | ok（同上，集成用例跳过） |
| `go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1` | ok |

没有跑任何 PostgreSQL 集成用例，也没有写新测试。

## 4. 交给测试代理

### 因有意行为变化可能失败的既有用例（我未改，也未运行）

- `TestPostgreSQLCorrectionSchedulerSSEFailureSetsTemporaryPause`（`internal/app/curation_correction_scheduler_integration_test.go`）：流内错误帧属于 `temporary`，现在会先短重试最多 5 次、10 秒内。只喂一次失败的模拟上游会收到重发请求，原断言“一次失败即暂停、恢复时间 +5 秒”需改为喂满重试或改用不重试的错误。
- `TestPostgreSQLCorrectionSchedulerProviderFailuresAndBudget`：429/503 带 `Retry-After: 10`，BackgroundRetry 的等待需在 10 秒预算内，预计仍不重试、行为不变；如出现额外请求，按上条处理。
- `TestFillCallErrorClassification`（`internal/app/fill_trial_test.go`）：我只做编译修复，表里 `retry`、`after` 两列已不再断言，可以删掉。
- 只读试填相关：`TestPostgreSQLFillTrialSplitsInputBudget`、`fill_trial_test.go:462` 一带断言 `report.Attempts` 数量的用例。临时错误不再按三次尝试分别记录，一次调用合并为一条。
- 管家探测：`TestPostgreSQLStewardHTTPProbe*`、`TestPostgreSQLStewardHTTPSettingsChangesClearProbe`、`TestPostgreSQLC8NativeRuntimeGateAndProbeInvalidation`。预期行为不变，需实跑确认。

### 验收项建议的用例

- R1：模拟上游对整批（≥2 项）返回普通 400，核对四点：
  1. 逐项重发；
  2. 被拒项 `status='shelved' AND last_error='request_rejected'`，其余 `done`；
  3. 第十个不同范围同键拒绝后 `pause_kind='configuration'`，`reason_detail` 为“模型连续拒绝了十项相同类型的请求：…”；
  4. 手动重试后不再领到已搁置的范围。
- R8：上游先回 429（`Retry-After: 1`）再成功，核对修正完成，`curation_model_state.pause_kind` 一直为空。
- L6：`daily_token_limit` 设为略大于输入，上游以 `finish_reason=length` 截断，核对 `next_attempt_at` 为次日零点、`status='waiting'`、`last_error` 不是 `output_limit`。配置 `max_output_tokens` 更小时截断，仍记 `output_limit` 搁置。
- L7：上面延期后 PUT 调高 `daily_token_limit`，核对 `next_attempt_at` 变为 NULL 并被立即领取。
- L10：两个范围并发（`model_concurrency=2`），日余量只够一份的输入加回复。核对两次出站的 `max_tokens` 之和加输入不超过余量，或第二个不发、等第一个结算后再发。
- L9：用阻塞的模拟端点做探测，期间查 `pg_stat_activity`，`steward_user_settings` 上没有 `idle in transaction`；同时发 3 个探测，第 3 个要等前两个之一结束才连上游。
- L11：单元测试 `pauseProvider` 连续翻倍封顶 3 分钟；`RetryModel` 后 `providerUntil` 为零。

## 5. 遗留与范围外发现（未动）

- 会话路径（`steward/runtime/run.go:513`）遇 `FinishOutputLimit` 统一停为 `token_limit`，之后按空答计次，不区分上限来源。L6 只覆盖修正路径；会话路径要区分，需改 runtime（不在本任务范围）。
- `ReleaseModelItems` 在 `nextAttemptAt` 非空且有 `claim_source_recovery_at` 时会给 `source_retry_count` 加一。额度延期也走这条路径，可能误加来源重试计数（`pending_items.go:228`）。
- 前端：修正范围的新错误码 `request_rejected` 在元数据页“搁置原因”里没有中英文案，会原样显示码（`release-issues-detail.tsx` 的 `correctionErrors`）。需要前端子任务补一条。
- `fillCallError` 仍把未单列的 5xx（如 501）在试填报告里归为 `temporary`，但 `BackgroundRetry` 只重试 `BackgroundClass()=="temporary"`（500/502/503/504/529），所以这些状态码不会被短重试。与会话路径一致，未改。
