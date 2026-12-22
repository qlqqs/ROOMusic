# 设计

后端省略 `backend/internal/`，前端省略 `frontend/src/features/`。

## 判断规则

| 情况 | 处理 |
|---|---|
| 生产走不到，或全仓没有引用 | 删 |
| 只剩测试调用，测的就是这段旧逻辑 | 连用例一起删 |
| 只剩测试调用，用例验证的是现行行为 | 删函数，用例改用现行入口 |
| 测试注入点：时钟、外部服务、文件读取的替身 | 留 |
| 不超过 10 行、只转调现行入口、被多处测试用的包装 | 留 |
| 给假设备用的 | 留 |

## 后端：删

**模型识别判断（ADR 0010 规则 111 停用）**

- `curation/model_judge.go`：`SubmitJudge` 及只有它用的类型与函数。
- `curation/program/model_hints.go`：`runJudge`、`lookupHint`、`checkHintCandidates`、`checkHintPartialGroups`。
- `curation/program/model_editions.go`：三个函数，文件删空即删文件。
- `curation/program/model_matcher.go`：`Plan` 里识别项的分支、`optionalText`；`model_verification.go`：`modelRecordingSnapshot`、`selectionEvidence`。
- `curation/program/release_route.go`：`review.Judge` 续跑分支与字段；`u.judge`、`programOnly` 若因此没人设置一并删。
- `curation/model`：`SelectCandidate` 及 `scheduler.go:463`、`item.go:32`、`queue.go`、`status.go` 的分支；`app/curation_model.go:280`、`:383`、`:439`、`:441` 的分支。
- `curation/model_queue.go` 的 `select` 分类、`pending_items.go` 的 `SelectionItems`、`ClaimPreparedSelection` 与只服务它的 SQL 分支。排除旧待办的条件保留。
- `curation/stewardtools/tools.go`：`submit_judge` 工具。
- `curation/source_finders.go`：`ReleaseGroupEditions`。

**模型建议的采纳与拒绝**：`curation/model/exceptions.go` 只留“艺人身份”。参照 `temp/code-review-20261222/sim-exceptions.go.txt`，它是模拟删除后的结果。随之删除 `AcceptArtistMedia`、`SuppressWebMedia`、`FinishArtistMedia`、`AcceptVerification`、`CreateException` 以外没有调用的函数。

**艺人素材提交工具**：`curation/stewardtools/artist_media.go`、`media_confirmation.go`、`media_evidence.go` 里没有注册的部分。

**从未赋值的字段**：`curation/writer.go:50-51` 的 `localSplits`、`local` 及 `:166`、`:183`、`:214`、`:257` 的分支。

**零引用**：`StageFactualSuggestion`、`FinishUnlisted`、`CheckModelCorrection`、`CheckModelTrackCorrection`、`checkModelFields`、`InterruptedSourceItems`、`DeferModelItem`、`RecordRejectedModelTool`、`AdvanceModelItem`、`RetryClaimedReview`、`RelaxedMatches`、`MatchSources`、`MatchFallbackReadiness`、`CredentialStore.FinishPIN`。

**只剩测试的旧逻辑**

| 函数 | 处理 |
|---|---|
| `curation/local_submit.go:107` 起的四个函数 | 删，连同只测它们的用例 |
| `catalog/ingest/persist.go:362` `MarkMissingSources`、`refreshMissingProjections` | 删，唯一用例改用 `MarkMissingSourcesWithFeedback` |
| `curation` 的 `OpenArtistCreditProposals`、`LoadProgramChanges`、`ListExceptions` | 删，用例改查现行接口或直接查库 |
| `personal/projection.go` `accumulatePlaylist` | 删，连同用例 |
| `catalog/classical` `CatalogSortKey` | 删，连同用例 |
| `steward/httpapi/background.go` `BackgroundAvailability`、`backgroundConfig`；`steward/runtime` `IsEgressAllowed`、`FinishToolCall` | 删，用例改用现行入口 |
| `similar/tags.go` `TrackTags`、`playback/lifecycle.go` `Aborted`、`dsp/chain` `InputFormat`、`sources/queue.go` `HasFailure` | 删，用例改用现行读法；改不动就留并写明原因 |
| `curation/program/match_snapshot.go:480` `replayMatch`、`completeSearchSnapshot` | 移进同包的测试文件。它核对“存下的证据足够重现结论”，仍然有用 |
| `zones/devices.go:345` `SetOutputState` | 删，用例改用 `ClaimOutput`、`ReleaseOutput` |

## 后端：留

- `checkHintCandidate`、`matchesHint`、`JudgeGroup`、`errJudgeBudget`：`curation/program/match_search_groups.go` 的现行路径在用。
- 注入点：`app.With*`、`backup.With*`、`postgres.WithMigrationFS`、`discoverFolderArtworkWithReader`。
- 假设备：`devices/lan` 的 `ValidStreamURI`、`NewStreamClient`；`devices/mdns` 的 `Advertise`、`asksAbout`。
- 被多处测试用的短包装：`Writer.SetSettings`、`SetPaused`、`ReadyCorrections`、`ClaimPendingItems`、`ClaimModelKind`、`CreateException`、`MatchConflicts`、`CheckFillFields`、`MatchWithFingerprint`、`governance.WriteLayerValue`、`ListArtistCandidates` 一组、`LoadReleaseCredits`、`LoadIssueBasisToken`、`library` 的 `scanRoot` 与解析包装、`runtime.SaveUserSettings`、`web.SearchMusic`、`zones.LoadUser` 等。
- 历史数据：`method=model`、`found_via_hint` 的读取；`ReopenNoResultItems`、`savePending` 等结清旧待办的 SQL；迁移文件。

## 前端：删

按 `temp/code-review-20261222/agent-frontend.md` 的“可删”一节，标 † 的先确认没有新引用。`decodeIssuePage`、`decodeClaimPage` 被 `e2e/real` 使用，留。

## 注意

- 接口与存库格式不变。被删的管家工具已不对外提供，工具目录样本若因此变化，先停下来报告。
- 游标结构去掉 `judge` 字段后，库里旧 JSON 的多余字段照常能读。
