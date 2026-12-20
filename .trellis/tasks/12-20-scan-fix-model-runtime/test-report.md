# 测试报告：scan-fix-model-runtime

测试代理：Claude Opus 5.5（high）。工作目录 `scan-model-runtime`，分支 `fix/scan-model-runtime`。未提交 Git。

## 1. 改动文件

### 新增测试

| 文件 | 说明 |
| --- | --- |
| `backend/internal/curation/model/provider_backoff_test.go` | L11：进程内冷却 5 秒起翻倍、封顶 3 分钟；手动重试在探测前清除冷却与退避 |
| `backend/internal/app/fill_trial_runtime_test.go` | R8：429（遵守 Retry-After）、503、流内错误帧在请求内短重试，普通 400 不重试；修正批次 429 后重试成功。L6：截断按上限来源分类（五种情形）；修正批次额度压低的截断记 `daily_limit` |
| `backend/internal/app/curation_model_runtime_integration_test.go` | R1 两条（单项搁置其余完成；连续十项转 configuration、手动重试不回到同一批），R8、L6、L7、L10 各一条，报告第 5 节第 2 条的来源重试计数复现 |
| `backend/internal/steward/httpapi/probe_concurrency_integration_test.go` | L9：三个用户同时探测，上游同时最多 2 个；等待上游期间数据库连接占用为 0，设置行可 `FOR UPDATE NOWAIT` |

### 改动的既有测试

| 文件 | 说明 |
| --- | --- |
| `backend/internal/app/fill_trial_test.go` | `TestFillCallErrorClassification` 删掉 retry、after 两列，补“普通拒绝”“日额度不足”两行 |
| `backend/internal/app/fill_trial_repair_test.go` | `newFillCacheEndpoint` 改为调用新的 `newFillScriptEndpoint`（可脚本化状态码与 Retry-After），原用法不变 |
| `backend/internal/app/curation_correction_scheduler_integration_test.go` | `TestPostgreSQLCorrectionSchedulerSSEFailureSetsTemporaryPause`：流内错误帧现在先短重试，喂满五次失败再断言暂停，并断言请求数为 5 |

### 修改的实现（实现缺陷，单列见第 2 节）

| 文件 | 说明 |
| --- | --- |
| `backend/internal/steward/httpapi/fill_trial.go` | L6：截断只在“回复写满了额度压低的上限”时算 `daily_limit`；新增 `quotaTruncated` |
| `backend/internal/curation/model/day_budget.go`、`correction.go`、`scheduler.go` | L10：日余量按尚未占用的并发槽位均分，不再按正在运行的工作包均分；`reserveDay` 增加 `slots` 参数 |
| `.trellis/spec/backend/curation-contracts.md` | 同步上述两处规则 |

## 2. 各需求的测试与取舍

各验收项的用例，以及“改动前失败、改动后通过”的确认方式：

| 验收项 | 用例 | 改动前失败的确认 |
| --- | --- | --- |
| R1 | `TestPostgreSQLCorrectionSchedulerIsolatesRejectedScope`、`TestPostgreSQLCorrectionSchedulerRejectionStreakPausesOnce` | HEAD 代码实跑（见第 3 节） |
| R8 | `TestFillTrialMessagesRetriesTemporaryFailures`、`TestCorrectionTextRetriesRateLimit`、`TestPostgreSQLCorrectionSchedulerRetriesRateLimitInRequest` | 单元：临时关掉重试后失败；集成：HEAD 代码实跑 |
| L6 | `TestFillTrialMessagesTruncationBySource`、`TestCorrectionTextQuotaCappedTruncationIsDailyLimit`、`TestPostgreSQLCorrectionSchedulerDefersQuotaTruncation` | 同上 |
| L7 | `TestPostgreSQLCurationSettingsRaiseReleasesBudgetDeferrals` | HEAD 代码实跑 |
| L9 | `TestPostgreSQLStewardHTTPProbeOutsideTransactionAndLimited` | HEAD 代码实跑 |
| L10 | `TestPostgreSQLCurationModelConcurrentDailyReservation` | HEAD 代码实跑 |
| L11 | `TestProviderBackoffCapsAtThreeMinutes`、`TestRetryModelClearsProviderCooldown` | 临时改回 10 分钟、去掉清除后失败 |

HEAD 对照的做法：`git archive HEAD` 导出到 `temp/` 下，放入新集成测试文件（`curation.FailureStreakLimit` 换成 10），在导出目录跑同一组定向用例。没有动 Git 元数据。

### 实现缺陷一：L6 默认设置下截断永远不会记 `output_limit`

- 现象：实现按“日余量算出的上限比 `max_output_tokens` 小或未设”判定额度压低。日上限默认 1000 万、`max_output_tokens` 默认空，于是任何截断都被归为 `daily_limit`，单个范围延到次日；次日再截断再延期，`output_limit` 搁置实际不再发生。
- 用例：既有的 `TestPostgreSQLCorrectionSchedulerShelvesSingleOutputLimit` 因此超时失败；新单元用例“日余量充足时模型自身截断”也失败。
- 修法：额度压低的截断还要求上游报告的回复用量写满了这个上限（`output_tokens >= 上限`）。上游没报回复用量时，只有配置了更大的 `max_output_tokens` 才算额度压低；没配置时按 `output_limit`。规范第 482 行一并改了。

### 实现缺陷二：L10 预留让并发退化成一

- 现象：预留按 `len(s.active) - 已有预留数` 均分。第一个请求预留时往往只有它在运行，就把全部余量占为回复上限；后领取的项预留不到，被放回，并被 `dayHeld` 挡住不再领取。默认有 1000 万日上限，所以默认设置下并发实际为一。
- 用例：既有的 `TestPostgreSQLCurationModelConcurrentDailyLimits` 第二项收不到请求，超时失败。
- 修法：按尚未占用的并发槽位均分：`余量 / max(1, model_concurrency − 在途预留数)`。`correctionBatch` 用 `live.Concurrency`，会话路径在 `BeforeRequest` 里和日上限一起取。
- 取舍：只剩一项时，它的回复上限也只有余量的 1/并发数（原方案下它能拿到全部余量）。余量充足时没有影响；临近日上限时，这一项可能因上限偏小被截断而延到次日（或调高额度时放回）。换来的是并发不再退化成串行。要不要改成“按实际待领取项数和空闲槽位取小”，请协调者定夺；我没有做。

### 报告第 5 节第 2 条：额度延期是否误加 `source_retry_count`

- 用例 `TestPostgreSQLBudgetReleaseSourceRetryCount`：
  - 同次领取没有来源失败：额度延期释放后计数仍为 0；
  - 同次领取有来源失败：计数加一，`claim_source_recovery_at` 清空。
- 结论：不算误加，也不是本任务引入的。
  - 只有本次领取确实记过来源失败（`claim_source_recovery_at` 非空）才加一；如果不走额度延期、改走来源恢复释放，同样加一。额度延期只是抢先处理，计数次数一样。
  - 这条释放路径（`budgetRetryAt` 经 `ReleaseClaimed` 释放）在 HEAD 已存在，本任务没有改。本任务新增的“等在途结算”路径用 `nil` 释放，不改计数。
- 未修改实现。

### 其他发现（未动）

- L7 的释放按 `next_attempt_at = NextBudgetDay(time.Now())` 识别，用的是服务器时钟；调度器延期用的是注入的 `options.Now`。生产两者相同，没有影响；测试里调度器用固定假时钟，所以 L7 用例直接按服务器时钟写入延期时刻，没有走“调度器延期 → 调高额度”的完整链路。L6 的延期由另一个用例覆盖。

## 3. 验证（均在 backend/ 下用 `mise exec --`；集成用 `sg docker -c` 跑 `scripts/test-integration.sh`，按 `ROOMUSIC_TEST_RUN` 收窄，用 `go test -list` 核对过不是空集）

本轮实际运行：

| 命令 | 结果 |
| --- | --- |
| `gofmt -l internal/app internal/steward/httpapi internal/curation` | 无输出，通过 |
| `go build ./...`；`go vet ./internal/app/ ./internal/steward/httpapi/ ./internal/curation/model/` | 通过 |
| `go test ./internal/curation/model/ ./internal/steward/httpapi/ ./internal/app/ -count=1`（两处实现修复之后） | 全部 ok |
| `go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1` | ok |
| 集成第 1 轮：报告第 4 节列出的既有用例，加上涉及日额度和拒绝计数的既有用例，共 28 个（修正调度 8、试填 4、探测与 C8 6、日额度会话 5、`RulesFailureStreak`、艺人联网共享额度、联网与单项额度、`StopConditions`、简介日额度） | 25 通过，3 失败：`SSEFailureSetsTemporaryPause`（有意变化，已改测试）、`ShelvesSingleOutputLimit`（实现缺陷一）、`ConcurrentDailyLimits`（实现缺陷二） |
| 集成第 2 轮：8 个新增集成用例，加上第 1 轮失败的 3 个（修复后） | 11 个全部通过 |
| 集成第 3 轮：在 `git archive HEAD` 导出的改动前代码上跑 8 个新增集成用例 | 7 个验收用例全部失败，原因与需求一致（拆单项、429、截断延期都收不到预期请求或超时；L7 未放回；L10 预留 400000 超过 200000；L9 同时 3 个、占 3 个连接、行锁 55P03）。来源重试复现用例通过，与第 2 节结论一致 |
| 集成第 4 轮：受两处实现修复影响的既有用例 `CorrectionSchedulerSplitAndIsolate`、`整理自查的摘要计入当天总额度`、`CurationModelStopConditions`、`BackgroundQueuesAPISamples`、`ArtistWebSearchMissingUsage` | 5 个全部通过 |
| 单元用例改动前失败的确认：临时关掉重试、关掉额度压低分类、把冷却上限改回 10 分钟、去掉手动重试清冷却，跑新增单元用例，然后恢复原文件 | 相关用例全部失败，恢复后通过 |

沿用实现代理的结果、本轮没有重跑的：`go test ./internal/curation/`、`./internal/steward/provider/` 单元测试（我没改这两个包）。

没有运行：
- `-race`：本机没有 gcc，交给 CI。
- 接口样本和前端契约测试：没有改接口样本、管家路由或工具目录。
- 整包集成测试。

## 4. 遗留与范围外发现

- 实现缺陷二的修法让“只剩一项”时回复上限变成余量的 1/并发数，临近日上限时可能多延期一次。是否改成按待领取项数取小，请协调者定夺。
- 实现报告第 5 节第 1、3、4 条（会话路径截断不分上限来源、前端缺 `request_rejected` 文案、501 等不重试）没有动，仍需对应子任务处理。
- L7 释放用服务器时钟识别延期时刻，与调度器的注入时钟不是同一来源。生产没有影响，测试只能分段覆盖（见第 2 节“其他发现”）。
- 新增集成用例 `RejectionStreakPausesOnce` 发 12 次请求加一次探测，`RetriesRateLimitInRequest` 等待一次 1 秒的 Retry-After。两者在本机分别约 4 秒、6 秒。
