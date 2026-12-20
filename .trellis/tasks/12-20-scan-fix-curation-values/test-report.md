# scan-fix-curation-values 测试报告

测试代理：Claude Opus 5.5（high）。工作目录 `scan-curation-values`，分支 `fix/scan-curation-values`。未提交 Git，未派生子代理。

## 1. 改动文件

### 新增测试

| 文件 | 说明 |
|---|---|
| `backend/internal/curation/bounded_text_test.go` | R10：`BoundedIndex`、`ContainsBounded` 表驱动单测；九个片段字段经 `CheckFillFields` 的引文与真实标签核对；`validLocalText`、`web_name` 用的 `quotedNameKey` 正例与负例 |
| `backend/internal/curation/description_model_candidates_test.go` | R10：`TestDescriptionPageMatches` 补两条，`Air` 只在 `fairytale` 里不通过，作为整词出现时通过 |
| `backend/internal/curation/program/model_hints_test.go` | R10：新增 `TestHasLocalIdentifierWordBoundary`，`US` 只在 `BONUS` 里、`1999` 只在 `VICL-61999` 里时不算本地出现 |
| `backend/internal/app/curation_unverified_carry_integration_test.go` | R9：`TestPostgreSQLModelUnverifiedReviewSurvivesScopeReplacement`，四个场景 |
| `backend/internal/app/curation_correction_redo_failure_integration_test.go` | L8：`TestPostgreSQLCorrectionRedoKeepsDoneOnOutputLimitAndRejection` |

### D23 删除

| 文件 | 说明 |
|---|---|
| `backend/internal/curation/stewardtools/correct.go` | 删除 `AutoCorrectRelease`。删除后文件已空，整个文件删除 |
| `backend/internal/app/curation_model_tools_integration_test.go` | 删除 `TestPostgreSQLCurationToolsAutoCorrectRelease`，以及随之无用的 `strings` 导入 |

### D26 实现缺陷修复（单列见第 2 节）

| 文件 | 说明 |
|---|---|
| `backend/migrations/0192_unverified_review_carry.sql`（新增） | 以 0177 的 `catalog_refresh_attention` 为底，CREATE OR REPLACE，只在末尾加待核实问题核对行的改写 |
| `backend/migrations/0192_unverified_review_carry.down.sql`（新增） | 逐字恢复 0177 的函数定义 |
| `backend/internal/catalog/governance/issue_unverified.go` | 删除 `CarryCorrectionReviews`，文件回到基线原样 |
| `backend/internal/curation/correction_write.go` | 删除 `storeCheckedCorrection` 里对它的调用 |
| `backend/internal/platform/postgres/migrations_rollback_integration_test.go` | `rollbackFixtures` 补 192：在旧数据上整库刷新一次关注项，确认新函数体能执行 |
| `backend/internal/app/testdata/api-samples/diagnostics/admin.json` | 用样本用例重录：`migration_version` 191→192 |
| `backend/internal/app/testdata/api-samples/inbox/{open-report,report-opened,report-fix,report-closed}.json` | 用样本用例重录：诊断文本中的 `migration_version` 191→192 |
| `backend/internal/app/testdata/api-samples/system/backup-restore-preview-newer-version.json` | 用样本用例重录：`version` 192→193 |
| `.trellis/spec/backend/curation-contracts.md` | 改写的位置改为在关注项刷新函数里完成（迁移 0192），并写明原因 |
| `.trellis/spec/backend/issue-review-contracts.md` | 同上 |

## 2. 各验收项的用例与取舍

### R10 片段核对的词边界

- **`TestBoundedIndex`（23 条）** 覆盖以下情形：
  - 四个反例；
  - 空子串；
  - 带连字符和带空格的完整目录号；
  - 值在开头、结尾、即全文；
  - 括号标点作边界；
  - 先在词内出现、后又完整出现；
  - 数字紧邻字母；
  - 中文、日文、韩文不要求边界；
  - 拉丁值紧邻汉字；
  - 西里尔字母相邻（实现选的超集行为）；
  - 拉丁值紧邻西里尔字母。
- **`TestCheckFillFieldsSubstringBoundary`** 走 `CheckFillFields` 的完整核对路径：
  - 四个反例都得到 `value_not_in_quote`；
  - 正常命中都通过：方括号年份、空格分隔的地区、开头的版本与厂牌、带连字符或空格的目录号、中文流派、紧邻假名的日文版本、紧邻汉字的地区；
  - 另有一条：真实标签只在词内含有建议值，得到 `real_tag_replacement`；
  - 同时断言 `GenreKey` 保留目录号里的连字符。
- **各路径的负例或正例**：
  - `TestValidLocalTextWordBoundary`：`validLocalText` 拒绝 `Wal`、`Live`、`Lit Sky Wal` 这类词内片段；
  - `TestHasLocalIdentifierWordBoundary`：`hasLocalIdentifier`；
  - `TestQuotedNameKeyWordBoundary`：`web_name` 的判断式 `ContainsBounded(quotedNameKey(引文), quotedNameKey(名字))`。所有格 `Daft Punk's` 与 `AC/DC` 仍通过，`Air`/`Airbag`、`Emi`/`Emika` 不通过；
  - `TestDescriptionPageMatches`：新增两条。
- **web_name 测的是判断式本身。** `verificationPlan` 的 web_name 分支前面要先有外部链接、外部值等数据库条件，仓库里没有任何用例覆盖 web_name（`grep -rln web_name --include=*_test.go` 为空）。所以单测直接测这个判断式，没有为它另建数据库夹具。
- **改动前失败、改动后通过，已实测。**
  - 做法：临时把 `boundedAt` 改成恒真，相当于原来的 `strings.Contains`。
  - 失败的用例：四个反例、真实标签、`validLocalText` 三条、`quotedNameKey` 两条负例、`DescriptionPageMatches` 词内一条、`hasLocalIdentifier` 两条。
  - 恢复后全部通过，临时改动已还原。
  - `TestBoundedIndex` 测的是新函数，改动前编译不过，不单独计。

### R9 已核实的待核实值在整轮替换后不回退

用例共同的前半段：写入待核实专辑名（引文不存在），接着经 HTTP 核实，再整轮替换。替换后先模拟识别结束、重新投影关注项（`PendingArtworkFixture` + `CompleteAttentionFixture`），然后断言。四个场景：

| 场景 | 替换方式 | 断言 |
|---|---|---|
| 模型重跑换引文 | 重排范围、模型给同值、换一段不存在的引文 | 新操作的值行 `NOT unverified`；问题待处理 0、已核对 1 |
| 模型重跑改值 | 同上，值换成别的 | 新值行 `unverified`；问题待处理 1、已核对 0 |
| 本地复核 | 核实前把值行依据里的拒绝原因改成旧核对器的写法，`verify_version=6` 后跑 `ReverifyCorrections` | 依据变了，所以按整轮替换写入新操作；断言同第一行 |
| 复核重建缺席格 | 第二轮模型不答专辑格（结果里缺席），`verify_version=6` 后复核，从历史值行重建 | 断言同第一行 |

- 每个场景都断言当前操作已经不是首轮操作，确认真的发生了整轮替换。
- **“本地复核”不用 `sourceChanged`。** 带 `sourceChanged` 的复核遇到任何未接受的检查都会 `resetChangedCorrection`，范围回到 waiting，不发生整轮替换。待核实值本身就是未接受的检查，所以“本地复核”走的是版本升级复核（`sourceChanged=false`）。
- **为什么要模拟旧核对器的拒绝原因。** 值和依据完全相同时，复核会走 `errUnchangedCorrection` 保留原操作，改动前也不会回退。所以用旧拒绝原因制造依据差异。
- **改动前后对比。**
  - 基线代码：同值替换以 `unverified=true` 写入；“复核重建缺席格”会丢掉已核实的值。
  - 实现代理的版本：“复核重建缺席格”值行正确，但问题重新打开。这就是下面这处缺陷。

### R9 的实现缺陷与修法（D26）

- **现象。** `governance.CarryCorrectionReviews` 在修正写入事务里改核对行，读的是 `catalog_attention_reviews`。整轮替换使识别证据变化时，`requeueCorrectionChanges` 会把发行重新排进识别；识别没结束时发行不算 ready，`catalog_refresh_attention` 不刷新它的关注项。所以 Carry 看到的是旧关注项。识别结束、关注项按新依据刷新后，没有人再改核对行，问题重新打开。
- **触发条件。** “复核重建缺席格”一定会触发：值回到显示，证据就变了。同值重跑时，同一轮里只要别的字段改变了证据，也会触发。
- **修法（协调者决定 D26）。**
  - 新增迁移 **0192_unverified_review_carry**，在 `catalog_refresh_attention` 末尾，即关注项插入或更新之后，做同样的改写：依据里的 `value_ids` 都已核实、且有旧核对行、问题尚未算作已核对时，把 `release_issue_reviews.basis` 改为当前依据。
  - 以 0177 的定义为底，只加了这一句；down 迁移逐字恢复 0177。
  - 已确认 0181 及之后的迁移没有再定义这个函数，`release_issue_reviews` 上也没有会回调刷新的触发器。
  - 删除了 Go 里的 `CarryCorrectionReviews` 及其调用。
- **迁移号与样本。**
  - 0192 是当前最大号；协调者说明数据库子任务会用 0193，这里没有动别的迁移号。
  - 样本用 `ROOMUSIC_UPDATE_API_SAMPLES=1` 跑样本用例重录，`git diff` 核对只有迁移号变化：
    - `diagnostics/admin.json` 的 `migration_version` 为 192；
    - inbox 四个报告的诊断文本为 192；
    - `backup-restore-preview-newer-version.json` 为 193。
- **新出现的取舍。** 改写挂在刷新函数里，适用于所有让依据变化的情形，不只限于模型修正整轮替换。比如人工改了同字段的其他层，导致 `layers`、`shown` 变化：只要依据中的值行都已核实，问题仍算已核对，不再重新打开。
  - 这与“核实状态以值行为准”一致，也覆盖了实现报告第 4 节最后一条遗留。
  - 取消核实会先把值行改回待核实，所以取消后不会被改写回已核对。

### L8 全部重新修正中的 output_limit 与单项被拒

`TestPostgreSQLCorrectionRedoKeepsDoneOnOutputLimitAndRejection` 的流程：

1. 两个范围先手动完成，各由一个操作持有专辑名。
2. 用 `RetryCorrections(all)` 打上重做标记。
3. 接通模型、设 `max_output_tokens=4096` 并启用调度器。
4. 两个范围先合批请求，回复截断后拆成单项：第一个单项再次截断（`output_limit`），第二个单项收到 400（`request_rejected`）。

断言：

- 两个范围都是 `done`，`last_error` 为相应原因，`redo_requested_at`、`next_attempt_at` 为空，`operation_id` 仍是旧操作，显示仍是旧值。
- 一小时后也没有可领取的范围。
- 调高到 8192 后：截断的范围重新带上 `redo_requested_at`，`last_error` 清空，`attempts=0`，并被调度器重新领取；被拒的范围保持 `request_rejected`，没有重做标记。

改动前：`FailCorrection` 会把已完成范围改成 `shelved`，调高上限的语句也只重开 `shelved` 的范围。所以第一组断言（`status='done'`）在改动前失败。

### 静态检查三处，语义不变

| 位置 | 覆盖用例（本轮已跑并通过） |
|---|---|
| `redo_stages.go` judgement 分支 | `TestPostgreSQLRedoRun`（keep_settled、redo_settled 两种）、`TestPostgreSQLFreshRedoResetCheckpoint`（Reset 分支）、`TestPostgreSQLCurationRedoUnsettled` |
| `correction_revert.go` 执行器 | `TestPostgreSQLCorrectionManagement`、`TestPostgreSQLBatchCorrectionRevertPagination`、`TestPostgreSQLModelUnverifiedReviewActions`（撤回待核实修正） |
| `program/name_verification.go` | `internal/curation/program` 整包单测（`name_verification_test.go` 等） |

### D23 删除与死代码复查

- 删除后跑 `mise exec -- go run golang.org/x/tools/cmd/deadcode@latest -test ./...`，只剩实现报告已列出的 9 个不在范围内的函数（cast、mdns、dsp、opra、sonic、queue），没有新出现的。
- 跑 `staticcheck -checks U1000`，覆盖 `./internal/curation/... ./internal/app/...`，输出为空。
- 原测试用到的 `setChange`、`clearChange`、`textOwner`、`modelClaim`、`selectItem`、`bindItem`、`modelSource` 仍有其他调用方，保留。
- 规范里没有提到这个工具。`correct_release` 指的是 catalog 管家工具，与它无关。

### 既有用例

报告第 4 节列出的既有用例全部按改动后的代码通过，不需要按新语义改。

## 3. 验证（本轮实际运行，均在 backend/ 下用 `mise exec --`）

集成测试都经 `sg docker -c` 调用 `./scripts/test-integration.sh`，用 `ROOMUSIC_TEST_RUN` 收窄。本机用户不在 docker 组，按开发文档用 `sg docker`。

| 命令 | 结果 |
|---|---|
| `go test ./internal/curation -run 'TestBoundedIndex\|TestCheckFillFieldsSubstringBoundary\|TestValidLocalTextWordBoundary\|TestQuotedNameKeyWordBoundary\|TestDescriptionPageMatches' -count=1` | 通过；临时把 `boundedAt` 改成恒真时按预期失败，已还原 |
| `go test ./internal/curation/program -run 'TestHasLocalIdentifierWordBoundary\|TestJudgeIdentifierRequiresExactLocalOccurrence' -count=1` | 通过；恒真时按预期失败 |
| `go test ./internal/curation ./internal/curation/program ./internal/curation/stewardtools -count=1` | 通过 |
| `go test ./internal/curation ./internal/catalog/governance ./internal/platform/postgres -count=1`（删 Go 函数后） | 通过 |
| `go test ./internal/plugins -count=1`（runtimetest 夹具改动的使用方） | 通过 |
| `go test ./internal/app -run '^TestScaleAcceptanceBatchLogAndFirstFailure$' -count=1` | 通过 |
| `go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`（改动前后各一次） | 通过 |
| `go build ./...`、`go vet`（curation、governance、platform/postgres、app、program）、`gofmt -l` | 通过，无输出 |
| `staticcheck -checks U1000,SA4006,SA1019 ./internal/curation/... ./internal/catalog/... ./internal/app/...` | 输出为空 |
| `deadcode -test ./...` | 只剩 9 个范围外函数，见第 4 节 |
| 集成 A：两个新用例（改动 D26 之前） | L8 通过；R9 三个场景通过，“复核重建缺席格”失败（`待处理 1、已核对 0，期望 0、1`），由此发现 D26 缺陷 |
| 集成 B：第 4 节既有用例等 72 个（正则见 `temp/existing-regex.txt`） | 71 通过；1 跳过：`TestPostgreSQLCurationScaleExplain` 要 `ROOMUSIC_CURATION_EXPLAIN=1`，属规模诊断，未扩大 |
| 集成 C：D26 之后 45 个，带 `ROOMUSIC_UPDATE_API_SAMPLES=1`（正则见 `temp/migration-regex.txt`） | 43 通过；2 跳过：`TestPostgreSQLCatalogIndexesExplain`、`TestPostgreSQLScanLockExplain`，同样要 `ROOMUSIC_CURATION_EXPLAIN=1` |
| `cd frontend && npm ci && npx vitest run src/test/api-contract.test.ts` | 1194 通过，1 跳过（文件内原有） |

集成 B 包括：

- R9 相关：`TestPostgreSQLModelUnverifiedReviewActions`、`TestPostgreSQLCorrectionSlotReverifyMissingArtist`、`TestPostgreSQLCorrectionReverify*` 七个、`TestPostgreSQLCorrectionRedo`、`TestPostgreSQLFillCellsCombinedRepair`、`TestPostgreSQLFillTrialCorrectionRepair*`、`TestPostgreSQLLocalScopeIndex*`；
- R10 相关：`TestPostgreSQLLocalAssist*`、`TestPostgreSQLCurationArtistLinks*`、`TestPostgreSQLCurationExternalLinkArtistRevertSuppresses`、`TestPostgreSQLProgramSplitArtistCreditLifecycle`、`TestPostgreSQLAttention*`、`TestPostgreSQLClaimCoverage*`；
- L8 相关：`TestPostgreSQLCorrectionSettingsReopenShelvedScopes`、`TestPostgreSQLCorrectionSchedulerShelvesSingleOutputLimit`、`TestPostgreSQLCorrectionSchedulerIsolatesRejectedScope`；
- 静态检查三处的覆盖用例；
- 实现代理改过的测试文件里的用例：`TestPostgreSQLCurationToolsPending`、`TestPostgreSQLCurationModelResolveMatchProgramChain`、`TestPostgreSQLStewardHTTPC7SnapshotBinding`、`TestPostgreSQLPluginItunes`。

集成 C 包括：

- 三个 APISamples 用例（Diagnostics、System、Inbox）；
- `TestPostgreSQLMigrationRollbackRoundTrip`；
- `grep -rln 'migrations.Files.ReadFile'` 找出的 16 个重放旧迁移的用例；
- R9 新用例四个场景，以及 `TestPostgreSQLModelUnverifiedReviewActions`、`TestPostgreSQLCorrectionReverifySavedAnswers`、`TestPostgreSQLCorrectionSlotReverifyMissingArtist`；
- `TestPostgreSQLAttention*`。

集成 B 启动时，D26 的改动还没写完。B 里与关注项、核对行有关的用例都在 C 里按最终代码重跑过。

`-race` 未跑：本机没有 gcc，交给 CI。

## 4. 遗留与范围外发现

- deadcode 仍报出 9 个范围外的不可达函数，与实现报告一致，没有动：
  - `devices/cast.NewRegistry`；
  - `devices/mdns.Lookup`；
  - `dsp/internal/refdata.Dir`；
  - `dsp/sdm.Modulator.Latency`；
  - `dspsettings/opra.SourceNotice`、`LicenseText`；
  - `playback/sonic.EmbeddingMean.Add`、`Mean`；
  - `zones/queue.PlayModes`。
- 三个规模诊断用例要设 `ROOMUSIC_CURATION_EXPLAIN=1` 才跑，这次没有扩大去跑：`TestPostgreSQLCurationScaleExplain`、`TestPostgreSQLCatalogIndexesExplain`、`TestPostgreSQLScanLockExplain`。
- web_name 分支目前没有集成用例，本轮只单测了判断式。
- 合入时要注意：迁移 0192 占号，其他子任务若也加迁移，要按协调者的分配错开，并同步三处样本的迁移号。
- 临时文件在 `temp/`（已忽略）：`run-it.sh`、`existing-regex.txt`、`migration-regex.txt`、集成日志 `it-*.log`、`deadcode-after.txt`、`npm-ci.log`。`frontend/node_modules` 是 `npm ci` 装的，已被忽略。
