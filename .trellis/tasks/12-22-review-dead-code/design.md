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

- 组内候选核对：`curation/program/match_search_groups.go` 的现行路径在用，改名见下一节。
- 注入点：`app.With*`、`backup.With*`、`postgres.WithMigrationFS`、`discoverFolderArtworkWithReader`。
- 假设备：`devices/lan` 的 `ValidStreamURI`、`NewStreamClient`；`devices/mdns` 的 `Advertise`、`asksAbout`。
- 被多处测试用的短包装：`Writer.SetSettings`、`SetPaused`、`ReadyCorrections`、`ClaimPendingItems`、`ClaimModelKind`、`CreateException`、`MatchConflicts`、`CheckFillFields`、`MatchWithFingerprint`、`governance.WriteLayerValue`、`ListArtistCandidates` 一组、`LoadReleaseCredits`、`LoadIssueBasisToken`、`library` 的 `scanRoot` 与解析包装、`runtime.SaveUserSettings`、`web.SearchMusic`、`zones.LoadUser` 等。
- 历史数据：`method=model`、`found_via_hint` 的读取；`ReopenNoResultItems`、`resolveLegacyMatchItems` 等结清旧待办的 SQL；迁移文件。

## 后端：与计划的出入

- 旧识别判断的文件和名字一起收掉：`model_hints.go` 并入 `match_search_groups.go`（`checkHintCandidate` 改名 `checkGroupCandidate`，直接收艺人编号，`JudgeGroup` 与 `matchesHint` 不再需要），`errJudgeBudget`、`errIncompleteHint` 改名 `errRequestLimit`、`errIncompleteResult`，`curation/model_judge.go` 剩下的内容改名 `artist_negative_pairs.go`。
- `ModelMatcher.Plan` 整个删除：采纳只剩艺人身份以后它没有调用方。
- `MergeReleases` 去掉人工采纳用的四个字段；后台工具名单与审查里 `resolve_release_match`、`submit_artist_media`、`search_music_metadata`、`get_music_metadata` 的分支一并删除。
- 接口行为不变：采纳与拒绝的接口在删除前就只放行艺人身份（`Writer.CheckArtistCandidate`），其他工具留下的旧建议仍返回 404。

没删的，及理由：

| 保留 | 理由 |
|---|---|
| `zones.Service.SetOutputState` | 约 30 处夹具用它直接设输出状态；换成 `ClaimOutput`、`ReleaseOutput` 会改变接管与恢复的语义 |
| `sources.QueuePolicy.HasFailure` | 短重试用例要在退避到期后断言失败已清除，现行读法看不出区别 |
| `dsp/chain.Chain.InputFormat` | 渲染用例核对输入格式 |
| `releaseReviewState.Judge`（原始 JSON） | 旧工作行可能带着这个游标，要再处理一次才清掉 |

删完后重跑不动点脚本，剩 58 个、436 行，除上表外都属于下面三类，不删：

- 注入点：`app.With*`、`backup.With*`、`WithMigrationFS`、`Registry.RegisterLayer`、`discoverFolderArtworkWithReader`。
- 假设备：`ValidStreamURI`、`NewStreamClient`、`Advertise`、`asksAbout`。
- 测试直接调用、内部只转调现行入口的短包装。「后端：留」没点名的有：
  - `catalog`：`Rows.LocalFirst`、`Rows.RoleCreditParts`、`listArtistCandidates` 与 `ListIgnoredArtistCandidates`、`continuousAlbum`、`HoldSource`、`OrganizedCandidate.EmbeddedArtwork`、`searchindex` 的 `RefreshRelease` 与 `RefreshTrack`；
  - `curation`：`planArtistLinks`、`Worker.queueCounts`、`Writer.ReadMergedReleaseEvidence`；
  - `library`：`candidateSignature`、`persistStagedCandidates`，`parser` 的 `parseCue`、`ParseCueDocument`、`AudioDuration`、`oggAudioFingerprint`、`parseM4AAtoms`；
  - `dspsettings/irload` 的 `ParseZIP`。

独立审查后补清的残留：

- `curation/pending_items.go` 领取语句里 `select` 的条件；`curation/program` 的 `checkGroupCandidate` 走不到的读取分支、`readMatch` 恒为空的 `snapshot` 参数。
- `curation/model/exceptions.go` 采纳时走不到的 `open` 分支；`curation/model_exceptions.go` 的 `submit_verification` 分支；`curation/verification.go` 恒为假的 `manual`；`PendingItem.ReviewRetries`。
- `curation/stewardtools/media_evidence.go` 只剩艺人身份在用，改名并去掉没人用的返回值；假上游里已删除的 `submit_artist_media` 场景。
- 前端：`RecoveryAction` 的“重新查询”分支、插件停用原因的重复写法、几条没人用的文案。

最后清掉的几处依赖一个再也不会出现的取值，函数级检查找不到：

- `MatchResult.Route`：`concludeMatch` 最后总把它清空，`savePending` 登记识别待定项的后半段走不到。删掉字段和赋值；`savePending` 改名 `resolveLegacyMatchItems`，只结清历史识别项。
- `FinishFactualSuggestions`：写 `unverified_facts` 的代码早已删除，连同只为它存在的条件一起删。
- 名字纠正的网页引文：要求待定项的 `route` 为 `web`，没有代码再写这个值，整批答复也不收引文。
- `modelKindSQL` 的 `select` 分类：模型从不领取旧识别项，计进“模型判断”的剩余数只会一直不归零。去掉后这个数只含会处理的项。

后续候选（本轮不做，都要先确认旧数据、加迁移或改评分口径）：

- `curation_pending_items.route` 列、`waiting_route` 状态和 `UpsertPendingItem` 的 `Route` 入参：只剩历史数据，去掉要加迁移。
- `ModelMatcher.Apply` 的模型来源分支、`AnnotatePendingEvidence` 的识别项分支、`localPlan.Targets`。
- `actionableSuggestion`：只剩艺人身份能采纳，但回归评分把 `can_accept` 当作“建议是否正确”的信号。

## 前端：删

按 `temp/code-review-20261222/agent-frontend.md` 的“可删”一节，标 † 的先确认没有新引用。`decodeIssuePage`、`decodeClaimPage` 被 `e2e/real` 使用，留。

## 注意

- 接口与存库格式不变。被删的管家工具已不对外提供，工具目录样本若因此变化，先停下来报告。
- 游标结构去掉 `judge` 字段后，库里旧 JSON 的多余字段照常能读。
