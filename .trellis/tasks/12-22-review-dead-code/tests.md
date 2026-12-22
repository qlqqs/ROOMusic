# 用例处理表

每个删掉或改写的用例都写明理由。

## 后端

按 `design.md` 的块列出，路径省略 `backend/internal/`；块 7 到 9 是收尾，8 和 9 对应设计里“补清的残留”和“最后清掉的几处”。

| 块 | 测试 | 文件 | 处理 | 原因 |
|---|---|---|---|---|
| 1 | TestJudgeVersionJSON | curation/model_judge_test.go | 删 | 测模型答案的版本字段解码，答案入口 SubmitJudge 已删 |
| 1 | TestJudgeHintLimits | curation/model_judge_test.go | 删 | 测 JudgeAnswer.ValidHints 线索上限，函数已删 |
| 1 | TestCurationModelRulesReadyKindOrder | curation/model/curation_model_rules_test.go | 改 | 现行派单顺序；去掉已删的 select 科目，其余顺序断言不变 |
| 1 | TestModelLayerAllows | curation/model/layer_conditions_test.go | 改 | 现行开关判据；去掉已删的 select 科目，其余科目逐一断言不变 |
| 1 | TestJudgeShortAlbumNameHint | curation/program/model_hints_test.go | 删 | 测 lookupHint 名字线索查证，函数已删 |
| 1 | TestJudgeIdentifierRequiresExactLocalOccurrence | 同上 | 删 | 测 lookupHint 编号线索须出现在本地，函数已删 |
| 1 | TestJudgeHintsKeepAmbiguousCandidates | 同上 | 删 | 测 lookupHint 版本线索筛候选，函数已删 |
| 1 | TestJudgeHintUsesOnlyOfferedArtistAndProgramTypes | 同上 | 删 | 测 lookupHint 艺人编号与专辑类型线索，函数已删 |
| 1 | TestJudgeLooseTrackUsesRecordingAndDuration | 同上 | 删 | 测 lookupHint 散曲录音线索，函数已删 |
| 1 | TestJudgeSameGroupEditionsMatchGroupLikeProgram | 同上 | 删 | 后半测 lookupHint；前半“同组两版直接认组”由 TestProgramAlbumGroupSummary（program_group_rules_test.go）覆盖 |
| 1 | TestJudgeReleaseUUIDChecksLocalAlbum | 同上 | 删 | 测 lookupHint 发行编号线索，函数已删 |
| 1 | TestHasLocalIdentifierWordBoundary | 同上 | 删 | hasLocalIdentifier 只服务于模型线索（lookupHint 与版本线索），已删 |
| 1 | TestPostgreSQLJudgeHTTPBudget | curation/program/model_hints_integration_test.go | 删 | 测 runJudge 的十五次出站额度；程序搜索的同类额度（短重试、跳转、缓存不计）由 TestAlbumGroupBudget341FirstFifteen 覆盖。judgeMusicBrainz 测试适配器移到 release_group_budget_test.go |
| 1 | TestPostgreSQLProgramDismissedConflictRecheck/迟到的模型判定 | curation/program/match_dismissal_integration_test.go | 改 | 去掉对已删 SubmitJudge 的拒绝断言；子用例改名“旧识别待定项结清”，仍断言忽略冲突后旧识别待定项结清为 superseded（现行 match_dismissal.go） |
| 1 | TestPostgreSQLSampledModelMatchRecheck 的“候选无快照”“候选复用工作状态快照” | curation/program/match_selected_album_integration_test.go | 删子用例 | 测已删的 selectionEvidence 候选核对 |
| 1 | TestPostgreSQLSelectedCatalogNumberAlbumAndRestoreConflict | curation/program/match_selection_integration_test.go | 改 | checkHintCandidate 去掉已无调用方使用的 mode、method、rf 参数；断言不变 |
| 1 | TestPostgreSQLJudgeBatchCommitsEachValidReply | app/curation_judge_contract_integration_test.go | 删 | 测识别判断答案的逐项解析与 SubmitJudge 落库 |
| 1 | TestPostgreSQLJudgeClaimCannotWriteRetaggedAudiobook | 同上 | 删 | 测 SubmitJudge 对重扫为有声书的拒绝与 SelectionItems |
| 1 | TestPostgreSQLJudgeInvalidResponsesStopAfterThree | 同上 | 删 | 测 runJudge 路线（retry.step=model_hints、judge 游标）的无效响应重试；程序查询的无效响应停止由 full_requery、queue_fingerprint、model_upgrade 等集成用例覆盖 |
| 1 | TestPostgreSQLCurationStaleJudgeBatchRound2 | 同上 | 改 | 现行 RefreshStaleSubmissions：去掉已删的 SubmitJudge 调用，工具调用记录改为 submit_verification；删去已删分支（识别项登记程序重查）的断言，改为断言发行文件摘要不变；漏答项计空答、过期项立即重排的断言不变 |
| 1 | TestPostgreSQLLiveGapsReviewedEditions | app/curation_live_gaps_match_integration_test.go | 改+删子用例 | “提交说明”只保留“后台不开放 resolve_release_match”检查，改为单测 TestLiveGapsNoLegacyMatchTool；“三首曲目无法区分同组版本”测模型线索认组，删；程序认组由 TestAlbumGroupBudget341FirstFifteen、TestProgramAlbumGroupSummary 覆盖 |
| 1 | TestPostgreSQLLiveGapsSourceRetry、TestPostgreSQLLiveGapsTransientSource | app/curation_live_gaps_queue_integration_test.go | 改 | 测程序读发行详情时的来源退避与短重试（现行）。原用模型判断让程序读详情，改为给曲目写入 mb_release 标签走 tag_id；去掉 judge 游标断言，其余断言不变 |
| 1 | TestPostgreSQL整理第一档连续限流只推迟缺详情的项 | app/curation_selection_backoff_integration_test.go | 改 | 同上，改为 tag_id 触发详情读取，断言不变 |
| 1 | TestPostgreSQL整理第二档查到候选外编号直接写入 | app/curation_model_fallback_integration_test.go | 删 | 测模型名字线索查到候选外编号 |
| 1 | TestPostgreSQL整理相同曲数的时长反证不能写入 | 同上 | 删 | 测模型选定候选后的程序核对；程序路线的时长反证由 match 规则单测覆盖 |
| 1 | TestPostgreSQLCurationModelResolveMatchProgramChain | app/curation_model_review_integration_test.go | 删 | 测 SubmitJudge 到 runJudge 的整条链 |
| 1 | TestPostgreSQL整理模型提交同组多版按本地标识选版 | app/curation_model_editions_integration_test.go（整文件） | 删 | 测模型线索认组与按条码选版；程序路线由 match_shared_barcode_test、program_group_rules_test 覆盖 |
| 1 | TestPostgreSQL整理匹配地区版保留本地条码/管家点名 | app/curation_round2_match_integration_test.go | 删子用例 | 用 SubmitJudge 点名候选；同用例的人工选择子用例仍覆盖写入指定版本 |
| 1 | TestPostgreSQLCurationModelRulesTrimCandidates | app/curation_model_scheduler_integration_test.go | 改名并改写 | 改名 TestPostgreSQLCurationModelRulesSkipLegacyMatchItems；旧识别项不被调度改用现行 PeekModelKind（全部科目）断言，候选不被裁剪、无模型请求的断言不变 |
| 1 | metricsPendingStage、模型样本应答 | app/curation_metrics_model_integration_test.go | 改 | 测试替身去掉已删的 select 提示与识别判断应答分支 |
| 1 | TestSelectionActionsWithVersionYears | app/curation_model_selection_test.go | 删 | 测识别判断答案的版本年份解码 |
| 1 | Test整理由模型选择时严格限定已发送的候选 | 同上 | 改写 | 改名 Test整理结构化答复只对本批核对项逐行生效；用核对项验证现行解析：围栏、缺答、重复决定、未知字段、JSON 重复字段、JSON 外文字，另断言旧识别项不生成动作 |
| 1 | TestCurationModelRulesUndeterminedRequiresReason | 同上 | 改 | 用核对项验证理由必填（现行 selectionActions），断言强度不变 |
| 2 | TestPostgreSQLSampledRecordingNamesParity/管家独立复核 | curation/program/match_selected_album_integration_test.go | 删子用例 | 测已删的 Plan 复核；“点名”子用例（现行 PreviewExternal/SelectExternal）保留 |
| 2 | TestPostgreSQLSampledModelMatchRecheck | 同上 | 改 | 测库里已有的模型发行组对应在手动重查、规则升级重查后保留（历史数据现行行为）。Plan 已删，改用同文件测试辅助 legacyModelPlan（readMatch+supplementGroup+planMatch）造计划后经现存 Apply 落库；断言不变 |
| 2 | TestPostgreSQLSampledModelMatchJointCredit | 同上 | 改 | 同上，用 legacyModelPlan 造计划；三个子用例与断言不变 |
| 2 | TestCheckModelEditionsSharedBarcode | curation/program/match_shared_barcode_test.go | 删 | 测已删的 checkModelEditions；程序路线的共享条码由同文件另两个用例覆盖 |
| 2 | TestPostgreSQL模型提交部分吻合补读异组 | curation/program/model_partial_integration_test.go（整文件） | 删 | 测模型提交后经 checkModelEditions 补读异组 |
| 2 | pending_shelved_test 的 declined_exception 子用例 | curation/program/pending_shelved_test.go | 删子用例 | 测拒绝 resolve_release_match 例外后压制候选；该拒绝分支已删，HTTP 也只放行艺人身份 |
| 2 | 页投影结清旧识别项用例末尾的 Plan 预览断言 | curation/program/pending_refresh_integration_test.go | 删断言 | 只核对已删的 Plan 能生成预览；结清、重新入队断言保留 |
| 2 | TestPostgreSQLCurationModelPlan、TestPostgreSQLCurationModelApply、TestPostgreSQLCurationModelRecording | app/curation_model_matcher_integration_test.go | 删 | 测模型选候选的 Plan→Apply 整条链（model_matched 结清） |
| 2 | TestPostgreSQLCurationReleaseMergeProposed/model | app/curation_release_merge_discovery_integration_test.go | 删子用例 | 模型匹配后发现合并；program 子用例（tag_id 后发现合并）保留，断言不变 |
| 3 | TestArtistMediaInputValidatesCitationAndBioBoundaries、TestArtistMediaRegistryCitationTitleLimit | curation/stewardtools/artist_web_search_test.go（整文件） | 删 | 测未注册的 submit_artist_media 工具输入校验 |
| 3 | TestPostgreSQLArtistWebSearchHistoricalMediaValidation | app/artist_web_search_media_integration_test.go | 改 | 删去已删 MediaConfirmationPreparer 的输入校验段；保留“历史素材建议经 HTTP 采纳返回 404 且不写操作”的断言 |
| 3 | TestPostgreSQLArtistBioSuggestionLanguage | 同上 | 删 | 测已删的 AcceptArtistMedia |
| 3 | TestPostgreSQLArtistWebSearchUnverifiedMediaSource | 同上 | 删 | 测已删的 MediaConfirmationPreparer 拒绝私网图片 |
| 5 | TestPostgreSQLCurationPendingLifecycle | app/curation_model_pending_integration_test.go | 改 | 已删 RetryClaimedReview 的调用与其状态断言；改为直接写入旧版重审计数与时间，保留 RecoverInProgress 清零后回到 waiting_model 的断言 |
| 6 | TestLocalAssistChecks 的“文字”“编码”“署名”子用例 | curation/local_submit_test.go | 删子用例，用例改名 TestLocalGroupingChecks | 测已删的 checkedTargets；“归组”子用例（现行 checkGrouping）保留 |
| 6 | TestValidLocalTextWordBoundary | curation/bounded_text_test.go | 删 | 测已删的 validLocalText |
| 6 | TestPostgreSQLFieldProjectionMissingLegacyTrigger | app/field_projection_paths_integration_test.go | 改 | MarkMissingSources 改为现行 MarkMissingSourcesWithFeedback（反馈传 nil），断言不变 |
| 6 | TestPostgreSQL…/同位异名成为署名候选修改 | app/curation_artist_links_integration_test.go | 改 | OpenArtistCreditProposals 改为直接查 curation_artist_credit_proposals 的 open 行，断言不变 |
| 6 | b3Changes 辅助 | app/curation_b3_keys_integration_test.go | 改 | LoadProgramChanges 改为现行 LoadProgramProjectionChanges（只用到 Sources 时间） |
| 6 | TestPostgreSQLCurationExceptionStore | app/curation_model_exception_integration_test.go | 改 | ListExceptions 改为直接查库核对 open/all 筛选与排序；已删函数自身的分页断言随之去掉 |
| 6 | metricSuggestions 辅助 | app/curation_metrics_outcomes_integration_test.go | 改 | 改为查库取 open 例外 ID 后逐个用现行 Exception 读取 |
| 6 | TestPersonalPlaylistStatistics | personal/projection_test.go | 删 | 测已删的 accumulatePlaylist；现行统计在 playlist_statistics.go，另有用例 |
| 6 | TestCatalogSortKey | catalog/classical/catalog_test.go | 删 | 测已删的 CatalogSortKey |
| 6 | TestPostgreSQLStewardBackgroundAvailabilityAndStart | steward/httpapi/background_integration_test.go | 改名 TestPostgreSQLStewardBackgroundStart | 去掉已删 BackgroundAvailability 的断言；StartBackground 对 not_configured、key_needs_reentry 的拒绝和成功运行断言不变 |
| 6 | TestPostgreSQLStewardAllowlistCRUD | steward/runtime/store_integration_test.go | 改 | 去掉已删 IsEgressAllowed 的查询；改为断言名单里只有规范化后的 synthetic.invalid:1234（补了端口断言） |
| 6 | TestPostgreSQLStewardHTTPAllowlistNormalization | steward/httpapi/regressions_integration_test.go | 改 | IsEgressAllowed 改为读 ListAllowlist，核对规范化主机只在所加端口出现 |
| 6 | TestPostgreSQLStewardStore…（外人写工具结果） | steward/runtime/store_integration_test.go | 改 | FinishToolCall 改为现行 FinishToolCallMessage，仍断言 ErrNotFound |
| 6 | TestPostgreSQLCurationStaleJudgeBatchRound2 | app/curation_judge_contract_integration_test.go | 改 | 记失败工具调用改用 FinishToolCallMessage |
| 6 | TestPostgreSQLSimilar…（标签） | app/similar_integration_test.go | 改 | TrackTags 改为现行 TagMatches：Overture 两个分数，未装标签曲目不出现；505 个键由同用例 TagCounts 覆盖 |
| 6 | TestAnalysisWorkerSonic…（旧行重分析） | playback/analysis_worker_sonic_integration_test.go | 改 | TrackTags 改为 TagMatches 读首个标签分数；重分析前无分数、之后为 128/255；505 个键的计数不再在此核对 |
| 6 | lifecycle_test 四处 | playback/lifecycle_test.go | 改 | 去掉已删 Aborted 的断言，读取返回值与错误断言不变 |
| 6 | replayMatch、completeSearchSnapshot | curation/program/match_snapshot_replay_test.go（新文件） | 移动 | 原样移入测试文件，三个调用它的用例文件不变 |
| 1 | TestCurationModelRulesTrimLegacyCandidates | curation/model/curation_model_rules_test.go | 删 | 测已删的 SelectCandidate 候选裁剪分支（连同只给它用的 candidateBudgetLauncher）|
| 2 | RunShelvedPendingCases 与外部入口 TestPostgreSQLCurationShelvedReopensOnNewCandidates | curation/program/pending_shelved_test.go、pending_shelved_integration_test.go（删） | 改 | 外部包入口只为注入已删的例外拒绝；去掉 decline 参数后，RunShelvedPendingCases 直接改名为包内同名用例，删外部文件；其余子用例不变 |
| 7 | TestPostgreSQLNameTypoExceptionAcceptDecline | app/curation_name_typo_integration_test.go | 删 | 测经解析器采纳和拒绝 submit_verification 名字错字建议，该能力在 b9211b01 已删，此后用例必失败 |
| 7 | TestPostgreSQLCurationToolsPending | app/curation_model_tools_integration_test.go | 改 | submit_judge 已删：移到“不得在注册表中”名单，可见范围只核对 shelve_pending_item |
| 7 | TestPostgreSQLCurationModelMergeReleases | app/curation_release_merge_model_integration_test.go | 改 | 精确工具名单去掉已删的 submit_judge |
| 7 | TestPostgreSQLSelectedCatalogNumberAlbumAndRestoreConflict | curation/program/match_selection_integration_test.go | 改 | checkHintCandidate 改名 checkGroupCandidate，JudgeGroup{} 改为 ""，断言不变 |
| 8 | TestPostgreSQL整理第二档按本地艺人打包 | app/curation_model_fallback_integration_test.go | 改名 TestPostgreSQL整理领取不含旧识别项，改写 | 原以已删的 `select` 种类领取；改为按全部种类（`""`）领取，仍断言旧识别项不被领取、不占会话 |
| 8 | TestPostgreSQLCurationScaleExplain | curation/program/curation_scale_explain_integration_test.go | 改 | 预览种类去掉 `select` 及对它的放行条件，其余种类仍要求有项 |
| 8 | TestPostgreSQLSelectedCatalogNumberAlbumAndRestoreConflict | curation/program/match_selection_integration_test.go | 改 | `checkGroupCandidate` 改为直接收读全的发行，传 `Candidates[0].Release`（原本就是读全的），断言不变 |
| 8 | TestPostgreSQLSampledModelMatchRecheck、TestPostgreSQLSampledModelMatchJointCredit | curation/program/match_selected_album_integration_test.go | 改 | `readMatch` 去掉快照参数；辅助 `legacyModelPlan` 改为按旧写法自行组装带声纹快照的发行组计划，造出历史模型对应，断言不变 |
| 8 | TestPostgreSQLCurationPendingUpsert | curation/program/pending_refresh_integration_test.go | 改 | `ReviewRetries` 字段已删：夹具不再写 `review_retries`，期望值去掉该字段 |
| 8 | TestPostgreSQLCurationNoResultRuleUpgradeRound2 | 同上 | 改 | 同上，去掉 `review_retries` 夹具和断言，其余清零断言不变 |
| 8 | TestPostgreSQLCurationModelRestartRecovery | app/curation_model_usage_integration_test.go | 改 | 同上 |
| 8 | TestPostgreSQLCurationModelReviewUnavailableBackoff、TestPostgreSQLCurationModelReviewProviderCooldown | app/curation_model_review_integration_test.go | 改 | 去掉对 `ReviewRetries` 的断言，退避时间与次数断言不变 |
| 8 | TestPostgreSQLCurationPendingLifecycle | app/curation_model_pending_integration_test.go | 改 | 去掉 `ReviewRetries` 断言；夹具只写旧版重审留下的下次时间，仍断言 `RecoverInProgress` 后清除 |
| 9 | TestAlbumGroupFallback341ShapeAndCompleteness/没有形态相符版_继续放宽查询 | curation/program/release_group_search_test.go | 改 | 去掉已删的 `Route` 断言；“走完放宽查询”仍由查询共 4 次、末次不带曲数确认，状态与冲突的断言不变 |
| 9 | TestB3MatchWithoutFingerprint/搜索无结果 | curation/program/b3_fingerprint_test.go | 改 | 期望值去掉已删的 `Route`，其余字段仍整体比较 |
| 9 | TestAlbumISRCUnrelatedCandidates | curation/program/match_isrc_test.go | 改 | 去掉 `Route` 为空的断言；对应、曲目写入、结论冲突为空的断言不变 |
| 9 | TestProgramAlbumGroupSummary、TestProgramAlbumGroupAlignment | curation/program/program_group_rules_test.go | 改 | 组级结论断言去掉 `Route` 为空，其余断言不变 |
| 9 | TestQuotedNameKeyWordBoundary | curation/bounded_text_test.go | 删 | 测已删的 `quotedNameKey`；词边界规则由同文件的 TestBoundedIndex 覆盖 |
| 9 | TestPostgreSQLJudgeDifferentChoicesOnlyOneCommits；辅助 applyJudgedArtistMerge（TestPostgreSQLJudgeSameArtistMergeAndRevert、TestPostgreSQLForcedRevert、TestPostgreSQLRejudgeSamePreservesManualNegativePair 共用） | app/curation_judge_contract_integration_test.go | 改 | `VerificationPlan` 去掉不再使用的输入参数，断言不变 |
| 9 | TestPostgreSQLNameTypoWithTitleFeaturedArtist | app/curation_name_typo_integration_test.go | 改 | 同上 |

## 前端

路径省略 `frontend/src/`。

| 测试 | 处理 | 原因 |
|---|---|---|
| features/library/components/scan-progress.test.tsx | 移到 features/library/scan-progress.test.ts，直接测换算函数 | 只测已删的 `ScanProgress` 组件；可见进度与读屏语义由 app/scan-feedback.test.tsx、shared/ui/meter.test.tsx 覆盖 |
| features/library/diagnostic-kinds.test.ts | 改 | 改用现行的 `diagnosticKindLabel(kind) !== kind` 判断每种诊断都有名称 |
| features/curation/curation.test.ts | 删 `queueText` 用例与 `conflictReasonText` 断言 | 两个函数只服务于已删的队列说明和冲突页 |
| features/governance/claim-text.test.ts | 删 `holdsText` 一组 | 函数已删 |
| features/auth/account-rules.test.ts | `utf8ByteLength` 一组移到 shared/lib/bytes.test.ts | 函数移到共用目录，断言不变 |
| features/catalog/format.test.ts | 删署名一组 | 测已删的署名拼接函数，现行署名由 artist-summary 的用例覆盖 |
| features/catalog/labels.test.ts | 删可信度与归组方式 | 两张名称表随冲突页删除 |
| features/steward/run/reduce.test.ts | 删两条只测 `summarizeSteps` 的；其余用例的 `executed` 断言保留 | 函数已删 |
| features/curation/components/correction-entry.tsx 的失效显示 | 没有用例 | 页面只请求仍生效的修正，这段显示走不到 |
| test/api-contract.test.ts | 改 | 冲突、未匹配、分类、插件识别、候选等 12 个样本移进 `unconsumedContracts`（后端接口仍在，页面不再读取）；`candidate-accept`、`candidate-decline` 改用 `decodeIdentityDecision`；删两条只测冲突页解码的用例 |
| test/ 下的测试替身 | 改 | 去掉冲突、未匹配、分类、例外四类数据和对应路由；`seedMatches` 直接写 `curation.matchResults` |
| e2e/artist-web-search.spec.ts | 改 | 不再用已删的 `seedException`，断言不变 |
