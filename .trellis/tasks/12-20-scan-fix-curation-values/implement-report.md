# scan-fix-curation-values 实现报告

实现代理：Claude Opus 5.5（high）。工作目录 `scan-curation-values`，分支 `fix/scan-curation-values`。未提交 Git，未写新测试。

## 1. 改动文件

### 后端代码

| 文件 | 说明 |
|---|---|
| `backend/internal/curation/bounded_text.go`（新增） | R10 共用边界函数 `BoundedIndex`、`ContainsBounded`，内部 `boundedAt`、`wordRune` |
| `backend/internal/curation/fill_verify.go` | 9 个片段字段的引文核对、真实标签核对、别名括注前姓名的左边界，三处都改用边界函数 |
| `backend/internal/curation/local_submit.go` | `validLocalText`（本地文字修正）改用 `ContainsBounded` |
| `backend/internal/curation/description_model_candidates.go` | `DescriptionPageMatches` 整段匹配改用 `ContainsBounded` |
| `backend/internal/curation/verification.go` | `web_name` 网页引文核对改用 `ContainsBounded` 和新键 `quotedNameKey`；删除死代码 `artistIdentityStatements`、`webArtistIdentity`、`libraryArtistEvidence` 及随之无用的 `regexp` 导入 |
| `backend/internal/curation/program/model_hints.go` | `hasLocalIdentifier`（模型版本线索、编号的本地出现核对）改用 `curation.ContainsBounded` |
| `backend/internal/curation/stewardtools/media_evidence.go` | `artistPageEvidence`（管家艺人出处页）改用 `curation.BoundedIndex` 定位姓名 |
| `backend/internal/curation/correction_write.go` | R9：写入值行时继承同值的已核实状态；整轮替换刷新后调用 `governance.CarryCorrectionReviews` |
| `backend/internal/curation/correction_reverify.go` | R9：`rebuildCorrectionSlot` 中带 `review_basis` 的值（含已核实的）一律按依据带入 |
| `backend/internal/catalog/governance/issue_unverified.go` | R9：新增 `CarryCorrectionReviews`，把核对行改到当前依据 |
| `backend/internal/curation/correction_scopes.go` | L8：`FailCorrection` 中，已完成范围遇到 `output_limit`、`request_rejected` 时保持 `done` |
| `backend/internal/curation/settings.go` | L8：调高输出上限时，给重做中因 `output_limit` 放弃的已完成范围重新打重做标记 |
| `backend/internal/curation/redo_stages.go` | 静态检查：`judgement` 分支改成 `switch`，语义不变 |
| `backend/internal/curation/correction_revert.go` | 静态检查：删除被无条件覆盖的 `execute` 返回值 |
| `backend/internal/curation/program/name_verification.go` | 静态检查：`pairs := m.Pairs` 改为 `var pairs []TrackPair` |
| `backend/internal/curation/stewardtools/tools.go` | 删除 `adapter.read/plan/preview/resolve` |
| `backend/internal/curation/stewardtools/correct.go` | 删除 `AutoCorrectTrack`，`autoCorrect` 并入 `AutoCorrectRelease`，同时去掉已无用的 track 分支 |
| `backend/internal/curation/stewardtools/patrol.go` | 删除 `localTextSchema` |
| `backend/internal/catalog/fields.go` | 删除 `CorrectableFieldNames`、`IsReleaseListField`、`LoadTrackCorrectionIntents`、`LoadTrackAutoValues` |
| `backend/internal/catalog/curation_artist_credits.go` | 删除 `RefreshRoleCredits` |
| `backend/internal/catalog/governance/artist_state.go` | 删除 `RefreshTrackFields` 及随之无用的 `searchindex` 导入 |
| `backend/internal/catalog/governance/revert.go` | 删除 `DescribeReleaseEdits` |
| `backend/internal/catalog/track_analysis.go` | 删除 `nullFloatPointer` |
| `backend/internal/catalog/classical/catalog.go` | 删除 `catalogEither`、`catalogNever` |
| `backend/cmd/roomusic-smoke/smoke.go` | 删除 `sortedCopy`。operations 包测试里有同名函数，是独立定义，不受影响 |

### 测试文件（只删死代码、修静态检查，未加新测试）

| 文件 | 说明 |
|---|---|
| `internal/app/artist_samples_integration_test.go` | 删除 `artistSamples.rebuild` |
| `internal/app/artist_web_search_mock_integration_test.go` | 删除 `requireWebSearchMedia` 及随之无用的 `catalog` 导入 |
| `internal/app/curation_model_decision_integration_test.go` | 删除 `schedulerFixture.proposeException` |
| `internal/app/curation_model_fallback_integration_test.go` | 删除 `requireNoEvidenceSuggestion` |
| `internal/app/curation_model_runtime_integration_test.go` | 删除 `correctionDigests` |
| `internal/app/curation_model_scheduler_integration_test.go` | 删除 `schedulerRequest.selectCandidate`（唯一调用方是已删的 `proposeException`） |
| `internal/app/catalog_scale_acceptance_unit_test.go` | SA4006：第一次 `batchReports` 的 `phases` 改为 `_` |
| `internal/app/curation_model_review_integration_test.go` | SA4006：`matchFixture` 返回的 `item` 改为 `_`，下一行改用 `:=` |
| `internal/steward/httpapi/review_c7_integration_test.go` | SA4006：删除 `original := f.api.runner`，在真正赋值处声明 |
| `internal/plugins/runtime/runtimetest/fixture.go` | SA1019：`filepath.Join(runtime.GOROOT(),"bin","go")` 改为从 PATH 找 `"go"`，删除 `runtime` 导入 |
| `internal/app/plugins_integration_test.go` | SA1019：同上 |

### 规范

| 文件 | 说明 |
|---|---|
| `.trellis/spec/backend/curation-contracts.md` | R10 边界规则及适用的路径；R9 核实状态只记在值行上、继承与核对行改写；复核重建对带依据值的处理；L8 交叉引用重做合同；调高输出上限会重新打重做标记；缓存键改为 `curation-correction-v2` |
| `.trellis/spec/backend/curation-redo-contracts.md` | 第 2 节“失败”：写明 `output_limit`、`request_rejected` 的处理 |
| `.trellis/spec/backend/issue-review-contracts.md` | 核实 `model_unverified` 一条补上“整轮替换后继承” |
| `.trellis/spec/backend/steward-runtime-contracts.md` | `merge_artists`、`rename_artist`、`ignore_artist_candidate` 的可撤销列改为“是”；缓存键改为 `curation-correction-v2` |

## 2. 各需求的改法与取舍

### R10 片段核对的词边界

**规范化核对。** 先读了各个规范化函数，看标点和空白规范化后还在不在：

- `GenreKey` = `NormalizeValue`（折叠空白）→ NFKC → case fold。标点和空格都还在。
  - `VICL-61999` 变成 `vicl-61999`，连字符还在。
  - 可以直接在键上判断边界：“1999”左邻是“6”，被拒。
- `localTextKey`：标点改成空格。分隔符保留，直接可用。
- `normalizedName` = `Loose(Text())`：删掉标点但不补空格。
  - `Daft Punk's` 会变成 `daft punks`，所有格把边界挡住。
  - 所以 `web_name` 改用新键 `quotedNameKey` = `SearchLoose(Text())`：标点改作分隔，斜杠和句点按缩写规则删掉（AC/DC、S.H.E）。
  - 只用于这一处的包含判断。其余比较仍用 `normalizedName`。
- `DescriptionText`：删掉标点和全部空格。
  - 拉丁名几乎总是贴着别的字母，整段匹配会失败。
  - 失败后转入已有的 `DescriptionWords` 按词匹配兜底，不再出现词内子串误中。
  - 中日韩名字不检查边界，行为不变。
- `media_evidence` 在 `strings.ToLower` 后的原文上找，分隔符保留。
- `hasLocalIdentifier` 用原文，分隔符保留。

**边界规则。**

- 写法：命中段首字符若是“需要边界的字符”，左邻也不能是这类字符；尾字符同理。在所有出现位置里，找到任一处满足就算命中。
- “需要边界的字符”：字母或数字，但 Han、Hiragana、Katakana、Hangul 除外。
- 取舍：PRD 写的是“拉丁字母和数字”。我取“除中日韩以外的字母和数字”，是它的超集。
  - 西里尔、希腊等文字同样用空格分词。
  - 原来别名分支用的是 `unicode.IsLetter || IsDigit`，对这些文字已经要求边界；照 PRD 字面改，会放宽别名分支。
  - 对拉丁字母和中日韩字符，两种写法结果相同。

**别名分支行为变化。** 原来别名分支要求姓名前一个字符不是任何字母。现在统一用 `boundedAt` 后：

- 姓名首字或前一个字是中日韩字符时，不再要求边界。
- 姓名首字是标点时，不再检查。

这是统一规则带来的有意变化。

**同类路径逐一列出。**

改了的：

1. `fill_verify.go` 的引文片段核对（9 个字段）；
2. `fill_verify.go` 的真实标签片段核对（`real_tag_replacement`）；
3. `fill_verify.go` 别名括注前姓名的左边界；
4. `local_submit.go` 的 `validLocalText`；
5. `verification.go` 的 `web_name`；
6. `description_model_candidates.go` 的 `DescriptionPageMatches`；
7. `program/model_hints.go` 的 `hasLocalIdentifier`（规则 116 版本线索、编号线索）；
8. `stewardtools/media_evidence.go` 的 `artistPageEvidence`。

有意不改的：

- `program/model_hints.go:446`：版本词与外部发行标题加消歧义的包含判断。
- `program/match_differences.go:169`：`containsTerm`。
- `program/match_differences.go:92`：标题互含。
- `program/match_album.go:172`、`match_media.go:32`：介质格式字符串。
- 不改的理由：以上都是识别里拿本地线索去比外部候选、给选版打分，不是“核对证据”。另外 `match_differences` 与 `match_selection` 归其他子任务。
- `fill_verify.go:633/676/750`、`verification.go:308`：引文原样出现在原文或网页中，是逐字定位，不是值的片段核对。
- `fill_verify.go:754`：群星名单判断，结果是拒绝原因，不产生“已核实”。
- 另外两处：`release_artwork.go`（不在本任务范围）和 `artist_link_preview.go` 判断 `://`，与核对证据无关。

**临时核对。** 建了一个临时 `_test.go` 跑过，跑完即删，仓库里没有它。结果：

- 四个反例都不再通过：US/Music、Live/Alive、EMI/Remix、1999/VICL-61999。
- 这些正常命中都通过：
  - `[1999]`、`(US)`、`Live at`、`EMI Music`；
  - 完整目录号 `VICL-61999`、`VICL 61999`；
  - 日文 `ビクター…盤`、`東京事変ライブ`，中文 `流行摇滚`；
  - `日本盤US`、`US盤`。

### R9 已核实的值在整轮替换后不回退

**读写路径。**

| 读写方 | 读哪里 |
|---|---|
| 写入（`writeCorrectionValue`） | `unverified = 有 review_basis` |
| 核实与取消（governance `updateCorrectionReview`） | 只改值行的 `unverified`，并写 `release_issue_reviews` 快照 |
| 显示与识别 | 值行 `unverified`（`curation_review_values`、`catalog_layer_values`、`curation_evidence.go`） |
| 管家列表“已处理” | `catalog_attention_reviews.reviewed` = `release_issue_reviews.basis` 与当前关注项依据整份相等。依据里含 `value_ids`、`source_digest` |
| 重建（`readCorrectionSlots`、`rebuildCorrectionSlot`） | 值行 |
| `previousCorrection`（沿用上一轮、修复轮冲突追问） | 结果 JSON 的 `unverified` 只当作“核对器给出的类别”，复核依据仍从值行取 |

**方案：以值行为准。** 显示、重建本来就读值行，核实操作也只改值行；结果 JSON 只记核对器的结论，本来就不该带人的核实状态。具体改法：

1. **写入继承**（`correction_write.go`）。插入带复核依据的值时，查同一 `directory_key`、同一 release/track/field、同一 value 的最近一条未撤下、带 `review_basis` 的旧值行，沿用它的 `unverified`。
   - 值变了就查不到，仍按待核实写入。
   - 模型重跑、本地复核、沿用上一轮三条路径都走这里。
2. **重建**（`correction_reverify.go`）。原来已核实的值行（`unverified=false` 但有 `review_basis`）会当普通值重新核对。原本就是核对不过的值，所以通常被判为沿用失败，直接省略掉，核实过的值就丢了。
   - 现在带 `review_basis` 的一律按依据带入。
   - 核实状态由第 1 步继承。
3. **管家列表**（`governance.CarryCorrectionReviews`，在 `storeCheckedCorrection` 刷新字段与关注项之后调用）。对这些发行里尚未“已处理”的 `model_unverified` 关注项做判断：
   - 依据中的 `value_ids` 都已核实、且存在旧核对行时，把核对行的 `basis` 改成当前依据；
   - 依据里还有待核实值时不改，问题重新打开，交管家。
4. **三处现在读哪里。**
   - 显示：读值行。
   - 重建：读值行。
   - 管家列表：读核对行。核对行由第 3 步按值行同步，所以与值行一致。

**越界说明。** 第 3 步改了 `catalog/governance/issue_unverified.go`。这个文件在 PRD R9 的“位置”里列出；二选一的另一方案（核实时同步结果 JSON）也必须改它。所以我把它视为 R9 范围内，只加了一个函数，没改原有函数。

**不改结果 JSON 的理由。**

- `model_rejected` 关注项和修正正确率闸门读的是核对结论，不是核实状态。
- 同步写结果 JSON，等于在两处存同一状态，违背“单一来源”。

**有意的行为变化。** 复核重建时，已核实的值不再重新核对：

- 原来重核能通过的，会变成普通已接受值；现在仍按“已核实的待核实值”保留。
- 原来重核不过的，会被丢掉；现在保留。

### L8 全部重新修正时的 output_limit

依据 `curation-redo-contracts.md` 第 2 节“失败”：保持 `done` 与旧值，第三次失败清标记、写 `last_error`。

**改法。** `FailCorrection` 的 status 判断里，`status='done'` 放到最前，已完成范围一律保持 `done`。

- **`output_limit`、`request_rejected` 两种都不重试。** 重试结果也一样，这是 model-runtime 定下的“立即搁置不重试”。对已完成范围来说，等价做法是立即清掉重做标记、写 `last_error`，不退避。
  - 原来的 `redo_requested_at` 与 `next_attempt_at` 两个 CASE 已经对这两种原因清空，没有改。
- **未完成的范围（waiting 或 in_progress）** 遇到这两种原因仍立即 `shelved`，与 model-runtime 一致。
- **其他原因不变。** `request_budget` 与临时错误照旧：已完成范围按 5、10 秒退避，第三次清标记。

**新加的配套改动**（`settings.go`）。

- 原来已完成范围被改成 `shelved/output_limit`，调高输出上限时会被重新打开。现在它保持 `done`，那条重开 SQL 就选不到了。
- 因此同一条 UPDATE 补上：`status='done' AND last_error='output_limit'` 且没有在途领取的范围，重新打上 `redo_requested_at=now()`，并清 `attempts`、`last_error`、`next_attempt_at`，旧值继续生效。
- `request_rejected` 不跟设置挂钩，不重开。

规范同步：

- 重做合同；
- `curation-contracts.md` 中的修正失败处理与设置 PUT 说明。

### 静态检查

- **`redo_stages.go`。** 原来 `if row.Reset != nil { break }` 只跳出 switch。改成 `switch { case row.Reset != nil: …}`，空分支表示不排队，并按重做合同注明理由：全新重做的旧结论已清除，不重判。语义不变。
- **`correction_revert.go`。** `revertOperation` 返回的执行器是不带批次的版本，循环里本来就要换成带 `correctionRevertBatch` 的版本，共用一批字段刷新。原意不需要这个返回值，改为 `spec, _, err :=`，在换执行器的地方声明 `execute :=`。不是覆盖写错了。
- **`name_verification.go`。** 两个分支都给 `pairs` 赋值，其余分支直接返回，所以初值从未被读到。改为 `var pairs []TrackPair`。`m.Pairs` 字段在别处仍有写入，没有动。

### 死代码

- **核对工具。** 用了 `mise exec -- go run golang.org/x/tools/cmd/deadcode@latest -test ./...` 和 `honnef.co/go/tools/cmd/staticcheck@latest -checks U1000,SA4006,SA1019`，两个都装得上。每一项删除前又用 `grep -rnw` 确认没有调用方，测试也算在内。
- **清单之外的连带改动。**
  - 删掉 `adapter.plan` 后，`matchInput`、`modelSource` 仍被 `release_merge.go`、`artist_identity.go` 使用，保留。
  - 删掉 `AutoCorrectTrack` 后，`autoCorrect` 的 `track` 参数恒为 false，于是并入 `AutoCorrectRelease`，删掉 track 分支和输入里的 `track_id` 字段。`ParseTrackCorrectionChanges`、`ApplyTrack` 别处仍在用。
- **`app` 测试里的 6 个辅助函数**，由 deadcode `-test` 与 U1000 共同确认：`rebuild`、`requireWebSearchMedia`、`proposeException`、`requireNoEvidenceSuggestion`、`correctionDigests`、`selectCandidate`。
- **结果。** 删除后，对 curation、catalog、app、steward、plugins/runtime、cmd/roomusic-smoke 重跑 staticcheck 的 U1000、SA4006、SA1019，输出为空。

### 契约文档

- **修正缓存键。** 代码 `app/fill_trial.go:24` 是 `curation-correction-v2`。`curation-contracts.md`、`steward-runtime-contracts.md` 两处都改成这个值。
- **可撤销性。** 核对了 `catalog/governance/stewardtools/tools.go:101-104`：`merge_artists`、`rename_artist`、`ignore_artist_candidate` 注册为 `Revertible=true`，描述写着“可以从操作记录撤销”；`artist_revert.go` 实现了合并、改名、忽略候选的撤销。规范表这三行改为“是”。`split_artist` 仍为“否”，与代码一致。

## 3. 验证（本轮实际运行，均在 backend/ 下用 `mise exec --`）

| 命令 | 结果 |
|---|---|
| `gofmt -l <全部改动的 Go 文件>` | 输出为空 |
| `go build ./...` | 通过 |
| `go vet ./cmd/roomusic-smoke ./internal/app ./internal/catalog ./internal/catalog/classical ./internal/catalog/governance ./internal/curation ./internal/curation/program ./internal/curation/stewardtools ./internal/plugins/runtime/runtimetest ./internal/steward/httpapi` | 通过 |
| `go test <同上 10 个包> -count=1` | 全部 ok；runtimetest 没有测试文件 |
| `go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1` | PASS |
| `staticcheck -checks U1000,SA4006,SA1019 <上述目录>` | 改动后输出为空 |
| `deadcode -test ./...` | 改动前用于确认清单，见第 4 节 |
| 临时边界用例加 `TestDescriptionPageMatches`（跑完删除临时文件） | PASS |

没有跑集成测试（TestPostgreSQL*）：按约定，实现代理不连库。

## 4. 交给测试代理与遗留

### 需要测试代理补的用例

- **R10。** `BoundedIndex`、`ContainsBounded` 表驱动单测，至少覆盖：
  - 四个反例；
  - 中日文值；
  - 带连字符和空格的目录号；
  - 值在开头或结尾；
  - 西里尔字母相邻（我选的超集行为）。
- **R10 各路径。** 再挑几条路径各补一个负例：
  - `validLocalText`；
  - `hasLocalIdentifier`（例：地区 `US` 只出现在 `Music` 里）；
  - `web_name`（所有格 `Daft Punk's` 仍应通过）；
  - `DescriptionPageMatches`（`Air` 只出现在 `fairytale` 里不应通过）。
- **R9 集成用例。** 写入待核实值，核实，再按下面三种方式整轮替换，断言值行 `NOT unverified`，且 `/release-issues?category=model_unverified&status=reviewed` 仍把它算作已核对：
  - 模型重跑，值相同但出处或摘要变化；
  - 本地复核（`ReverifyCorrection`，带 `sourceChanged`）；
  - 复核重建缺席格。
  - 再测一次值改变的情形，应回到待核实，问题重新打开。
- **L8 集成用例。** 已完成范围打上重做标记，领取后让模型输出截断（单范围 `length`），以及单项 400 被拒：
  - 断言 `status='done'`、`redo_requested_at IS NULL`、`last_error` 为相应原因、旧操作仍持有值；
  - 再调高 `max_output_tokens`，断言 `output_limit` 的这一行重新带上 `redo_requested_at`。

### 可能因有意行为变化失败的既有用例

我没有连库，无法确认是否真的会失败。下列用例请定向跑：

- **R9 相关。**
  - `TestPostgreSQLModelUnverifiedReviewActions`；
  - `TestPostgreSQLCorrectionSlotReverifyMissingArtist`、`TestPostgreSQLCorrectionReverify*`（`curation_correction_reverify_integration_test.go`）；
  - `TestPostgreSQLCorrectionRedo`；
  - `fill_trial_repair_integration_test.go` 里涉及沿用上一轮的用例；
  - `internal/curation/local_scope_index_integration_test.go`。
  - 若有断言“重跑后又变回待核实”或“已核实值重核后变成普通值”的，属于有意变化，按新语义改。
- **R10 相关。**
  - `curation_local_assist_integration_test.go`、`curation_artist_links_integration_test.go`；
  - 用到 `web_name` 的 governance 测试：`attention_acceptance_integration_test.go`、`claim_objects_integration_test.go`；
  - `curation/program` 下的 scale fixture。
  - 若某个夹具的值只是词内子串（例如年份嵌在目录号里），改为有边界的写法。
- **L8 相关。** `curation_correction_scheduler_integration_test.go` 里设置调高输出上限的用例。现有 `ShelvesSingleOutputLimit` 测的是 waiting 范围，语义没变。

### 不在本范围、没有动的发现

- `deadcode -test ./...` 还报出以下不可达函数，不在本任务清单里：
  - `devices/cast/registry.go:55 NewRegistry`；
  - `devices/mdns/query.go:160 Lookup`；
  - `dsp/internal/refdata/refdata.go:11 Dir`；
  - `dsp/sdm/sdm.go:163 Modulator.Latency`；
  - `dspsettings/opra/embedded.go:53 SourceNotice`、`:58 LicenseText`；
  - `playback/sonic/patch.go:47/55 EmbeddingMean.Add/Mean`；
  - `zones/queue/state.go:21 PlayModes`。
- `stewardtools.AutoCorrectRelease` 现在只被 `app/curation_model_tools_integration_test.go` 调用，生产代码没有注册它。deadcode `-test` 认为它可达，所以按清单保留。是否连同测试一起删，由主代理定。
- `CarryCorrectionReviews` 只在模型修正整轮替换时调用。别的写入也会让依据变化：人工改了同字段的其他层，`layers` 和 `shown` 跟着变。这时已核实问题仍会重新打开。这是本任务之前就有的行为，没有扩大处理。
