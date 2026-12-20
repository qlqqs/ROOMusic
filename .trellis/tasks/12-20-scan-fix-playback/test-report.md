# scan-fix-playback 测试报告

测试代理：按新行为改写既有测试，补验收项用例，重录受影响的样本。没有提交 Git，没有改 frontend/。

## 1. 改动文件清单

### 新增测试

- `backend/internal/ptp/relink_test.go`：R6。`relink` 只丢弃被删网卡上的对端，保留网卡上的对端（指针与 grandmaster）不变；网卡换 IP 时报错并清空；新网卡加入时取空闲端口号。
- `backend/internal/ptp/relink_serve_test.go`：R6。`serve` 收到网卡变化后不退出。用回环随机端口构造 wire，全程保留网卡上的对端一直在已发布的表里，被删网卡上的对端随后消失，并有 `ptp.interfaces.changed` 日志。
- `backend/internal/devices/airplay/sender_clock_test.go`：L3。共 4 个用例：
  - 连续两次时钟检查失败仍继续，第三次才结束；
  - 单设备失去时钟后在锁外重建：重建期间 `TimingProtocol`、`FramesSent` 立即返回，`SendAt` 等新会话就绪，之后改用 NTP；
  - 重建中 `Close` 不等重建完成；
  - 重建失败时以 `errPTPUnavailable` 结束。
- `backend/internal/platform/imagefit/fit_test.go`：R12b。共 4 个用例：
  - 等到名额才开始解码；
  - 等待名额时上下文结束会返回；
  - 同时最多解码 1 张；
  - 超过 16Mi 像素在读取像素数据前拒绝，4096² 仍允许。
- `backend/internal/library/browse_image_budget_test.go`、`backend/internal/curation/release_artwork_budget_test.go`、`backend/internal/subsonic/httpapi/browse_cover_budget_test.go`：R12b。三个调用方遇到超预算图片时返回各自的错误；Subsonic 还验证不写缓存。
- `backend/internal/playback/render/drift_history_test.go`：L6。插删 5 万块、运行中切换速率、查询偶尔回退半个窗口，逐次与全量历史的结果对比；检查点数不超过 126 个。
- `backend/internal/app/wait_closed_test.go`：L4。后台任务已结束，即使停机期限已过，五个 `Wait*` 都返回 nil；任务未结束时仍返回 `context.Canceled`。
- `backend/internal/app/subsonic_direct_integration_test.go`：D7 与来源校验迁到 Subsonic 直放。`stream`、`download` 遇到以下情况都返回 Subsonic 70：
  - 文件消失；
  - 链接逃出根目录；
  - 大小或修改时间变了；
  - 容器与格式不符；
  - 目录停用。

  响应不带路径、ETag、`Accept-Ranges` 或 `Content-Range`；目录恢复后能下载完整文件。
- `backend/internal/playback/render_source_integration_test.go`：D7。`OpenForRender` 的失败分类与检查顺序：
  - `not_found`：未知曲目、missing；
  - `unsupported_format`：没有解码器、未记录编码；
  - `source_unavailable`：文件消失、链接逃逸；
  - `source_changed`：大小、修改时间或容器不符；
  - `root_disabled` 先于格式和文件检查，missing 曲目仍报 `not_found`；
  - 目录恢复后能打开；错误文本不含路径。

### 修改的既有测试

- `backend/internal/ptp/network_test.go`：改名为 `TestPTPRunKeepsPortsOpenAfterLANAddressChange`。网卡变化后 5 个扫描周期内不应出现 `ptp.ready` 或 `ptp.unavailable`，即引擎没有重启。
- `backend/internal/devices/airplay/sender_test.go`：夹具把 `ECONNRESET` 视为正常结束，因为发送端取消握手时会直接断开。
- `backend/internal/dsp/internal/fft/fft_real_test.go`：L5。新增 `TestRealTransformsReuseThePlanBuffer`：复用计划与新计划逐位相同，`RealForward` 和 `RealInverse` 零分配。后续追加 `TestComplexOnlyPlansDoNotAllocateTheRealBuffer`，见第 4 节。
- `backend/internal/dsp/internal/fft/fft.go`（后续追加）：`work` 缓冲改为首次实数变换时分配，见第 4 节。
- `backend/internal/zones/commands_test.go`、`backend/internal/zones/httpapi/input_test.go`：D8。`import` 命令在服务层校验和 HTTP 层都返回 `invalid_input`。
- `backend/internal/app/routes_test.go`：D7。路由表删掉 `POST /api/v1/me/plays`。新增 `TestRemovedDirectDeliveryRoutesAreRejected`：GET `playback`、GET/HEAD `audio` 返回 404，POST `me/plays` 返回 405。
- `backend/internal/app/listening_api_integration_test.go`：`postPlay` 和 `requirePlayRecorded` 换成 `recordPlay`，经 `listening.Service.Record` 记一次播放。顺序用例 `TestPostgreSQLListeningRequestsAreCheckedInOrder` 改名为 `TestPostgreSQLListeningRequestsCheckOriginThenSession`，只保留 DELETE 和 GET 的来源与会话检查。删除两段 POST 断言（请求体 `user_id`、停用成员 POST 返回 401）。重扫用例里的 `play_too_short` 和 `not_found` 改为直接断言服务层的 `ErrPlayTooShort` 和 `ErrTrackNotFound`。
- `corrections_api_integration_test.go`、`history_api_integration_test.go`、`history_samples_integration_test.go`、`scrobbling_samples_integration_test.go`、`track_field_reads_integration_test.go`：实现报告漏列了这几处 `postPlay` 调用方，统一改用 `recordPlay`。scrobble 入队由数据库触发器完成，换成服务调用后行为不变。
- `backend/internal/app/playback_api_integration_test.go`：只保留格式表相关用例。新增 `TestPostgreSQLPlaybackFormatsRequireLogin`：匿名、会话撤销、成员停用都返回 401。`RoutesRejectOtherMethods` 只测 formats。删除的用例见第 2 节。
- `backend/internal/app/playback_stream_integration_test.go`：停机切断的三个用例（原 `TestPostgreSQLPlaybackStreamIsAbortedOnShutdown`、`...StreamCompletesWithoutShutdown`、`...RealConnectionIsClosedOnShutdown`）从旧 `/audio` 移到 Subsonic 原文件直放（`format=raw`）：停机切断、无停机时完整送达、真实连接在停机后 2 秒内断开。删除“客户端断开不记为服务端中止”的用例，见第 2 节。
- `backend/internal/app/fnos_folders_integration_test.go`：`assertAudio` 改为通过 `playback.Service.OpenSource` 读回完整内容；撤销授权后期望 `ErrSourceUnavailable`。
- `backend/internal/app/root_removal_integration_test.go`：`TestPostgreSQLRootRemovalLoadedPlaybackQueue` 用 `enqueue` 装 4 条队列，再直接写库把当前项设为 A 的第一条、进度 3 秒。不用 `play_tracks` 的原因见第 2 节。
- `backend/internal/app/steward_config_c9_test.go`：夹具的播放服务按生产方式装配渲染解码能力（只声明 FLAC）。ALAC 的 `source_check` 从 `not_directly_playable` 改为 `unsupported_format`，与 `steward-config-contracts.md` 一致。
- `backend/internal/app/catalog_scale_{benchmark,load,diagnostics,acceptance,acceptance_unit}_test.go`：删除规模基准里的 audio 探针、`audio` 验收项和对应的诊断映射，原因见第 2 节。
- `backend/internal/app/subsonic_{jukebox_playback,library,stream_devices}_integration_test.go`：Subsonic 夹具补 `Lifecycle: t.Context()`。
- `backend/internal/steward/apitools/tools_test.go`：合成路由里已删除的 `GET /api/v1/tracks/{id}/audio` 换成仍在排除表里的 `GET /api/v1/admin/diagnostics/ptp`。
- `backend/internal/playback/service_integration_test.go`：测试名与辅助函数里的 Prepare 改为 OpenSource。`ieee_float`、`wav_extensible`、`alac` 现在被 OpenSource 接受，从 `ErrNotDirectlyPlayable` 列表移出，改为期望格式检查通过、打开文件时报 `ErrSourceUnavailable`。
- `backend/internal/app/api_samples_integration_test.go`：
  - 在歌词样本旁边录 `errors/not-found-track`；
  - 修复实现代理写的播放记录插入，见“实现缺陷”。
- `backend/internal/app/zones_api_samples_integration_test.go`：替代 import 的准备步骤前补一条 `set_mode sequential`，见“实现缺陷”。

### 修改的实现文件

- `backend/internal/zones/httpapi/input.go`：删掉 import 分支移除后不再使用的 `nullable` 变量和对应的 append。属于清理，行为不变。

### 重录的样本（`backend/internal/app/testdata/api-samples/`）

- `errors/not-found-track.json`：恢复，改由歌词接口录制，内容与旧样本逐字节相同，git 显示没有变化。
- `listening/recent-releases*.json`：重录后没有变化。
- `playback-zones/` 下 11 个已修改样本只有 `revision`、`seq` 以及流地址里的序号整体加 3，其余字段不变。原因：原来的两条 import 命令（其中一条是空操作）换成了 `set_mode`、`play_tracks`、`pause`、`seek` 四条命令。涉及的样本：
  - `events/`：`zone-all-failed`、`zone-failures-stopped`、`zone-track-failed`；
  - `requests/`：`stream`、`errors/stream-gone`；
  - `responses/`：`claim-fixed`、`claim-replacement`、`play-empty-format`、`play-failures`、`transfer`。
- 删除的样本与实现报告的清单一致，共 13 个；`not-found-track` 已恢复，不在其中。

## 2. 需求改法与取舍

### 验收项用例（每项都在改动前的代码上确认过失败）

改动前的代码由 `git archive HEAD backend` 导出到 `temp/scan-playback-test/baseline`，新用例复制进去运行。

| 项 | 用例 | 改动前 | 改动后 |
|---|---|---|---|
| R6 | `TestPTPServeKeepsPeersAcrossLinkChanges` | 失败：“网卡变化后引擎退出：PTP 局域网网卡已变化” | 通过 |
| L3 | `TestAirPlayClockCheckToleratesTwoConsecutiveFailures` | 失败：收到 TEARDOWN，期望 OPTIONS | 通过 |
| L3 | `TestAirPlaySoloClockLossRebuildsOutsideSenderLock`、`...CloseDoesNotWaitForRebuild` | 失败：`clockLost` 持锁等待 NTP 重建 | 通过 |
| R12b | imagefit 名额与预算用例、三个调用方的预算用例 | 不能编译：旧代码没有名额，`Decode` 签名不同 | 通过 |
| L4 | `TestShutdownWaitsReportFinishedWorkersEvenAfterTheDeadline` | 失败：`WaitForZones` 返回 context canceled | 通过 |
| L5 | `TestRealTransformsReuseThePlanBuffer` | 失败：`RealForward` 每次分配 1 次 | 通过 |
| L6 | `TestDriftCheckpointsStayBoundedWithoutChangingAdjustments` | 失败：检查点 49,991 个，上限 126 | 通过 |
| D7 | `TestRemovedDirectDeliveryRoutesAreRejected` | 失败：旧接口返回 401/403 | 通过 |
| D8 | `TestImportCommandFailsValidation`、`TestImportCommandIsRejected` | 失败：校验返回 nil；HTTP 越过字段校验，到服务层返回 503 | 通过 |

L5 另做了一次性比对：新旧卷积器对同一输入的输出 SHA 相同，都是 `0c8e48a6…0582`，共 1,141,282 个样本。比对用的测试文件只放在 `temp/`，没有进仓库。

L4 的 Subsonic 直放停机用例没有在改动前的代码上跑：旧代码的 `Browse` 没有 `Lifecycle` 字段，夹具无法编译。停机后 Wait 的回归由上表的单测证明。

### 删除的用例和理由

- `playback_api_integration_test.go`：
  - `TestPostgreSQLPlaybackAudioStreamsTheOriginalFileWithProtectedHeaders`、`TestPostgreSQLPlaybackAudioRejectsUnusableRangesWithAJSON416`、`TestPostgreSQLPlaybackPreflightDescribesTheOriginalRepresentation`：只测已删除的 `/audio`、`/playback` 接口。新行为下没有对应接口，Range 与 416 也不再由本项目的 HTTP 接口提供。
  - `TestPostgreSQLPlaybackChecksRunInTheDocumentedOrder`：检查顺序已迁到两处，分别是服务层的 `TestPostgreSQLOpenForRenderReportsFailuresInTheDocumentedOrder`（OpenForRender）和 `TestPostgreSQLPlaybackOpenSourceChecksTrackThenRootThenFormat`（OpenSource）；Subsonic 入口的拒绝情况由 `TestPostgreSQLSubsonicDirectStreamRejectsUnusableSources` 覆盖。
  - `TestPostgreSQLPlaybackAudioRequiresLoginAndRevealsNothingWithoutIt`：只保留 formats 的部分，改写为 `TestPostgreSQLPlaybackFormatsRequireLogin`。
- `playback_stream_integration_test.go`：`TestPostgreSQLPlaybackStreamDoesNotLogAClientDisconnectAsAServerAbort` 删除。它断言的 `playback.stream.aborted` 日志由已删除的 `/audio` 处理器写出，Subsonic 直放没有这个事件。原有的停机中止日志断言也随之删除，其余停机行为都保留。
- `listening_api_integration_test.go`：POST `/api/v1/me/plays` 的请求体、幂等键和门槛检查都随接口删除。门槛与未知曲目改由服务层错误覆盖。

### 其他取舍

- **规模基准的 audio 探针删除。** 现存等价入口只有 Subsonic 直放，需要启用 Subsonic 并发放客户端凭据；而基准用户是直接插库建的，接上的成本和噪声都不值得。播放区本身没有 HTTP 拉流探针，`audio` 验收项因此一起删除。
- **根目录移除用例不用 `play_tracks`。** 实际运行时 `play_tracks` 返回 409 `zone_offline`：开始播放要求设备在线且装配了渲染器，旧的 import 不要求。用例要验证的是移除流程对已加载队列的处理，而 `RemoveTrackEntries` 从库里读当前项与进度，所以采用派活说明给出的第二种做法：用 `enqueue` 装队列后直接写库。
- **C9 的取值改为 `unsupported_format`。** 夹具原来不装配解码器，按新实现 `OpenForRender` 会拒绝所有格式，连 `verified` 都拿不到。改为与生产装配一致：只声明 FLAC，让 ALAC 落到 `unsupported_format`。

### not-found-track 样本（协调员要求单列）

- 先核实接口行为：`catalog/httpapi/handlers.go` 的 `trackLyrics` 对未知 UUID 返回 404 `not_found`，消息“曲目不存在。”。既有用例 `lyrics_api_integration_test.go:41` 也断言 404 `not_found`。
- 在 `recordLyricsSamples` 末尾录 `GET /api/v1/tracks/<随机 UUID>/lyrics`。重录后文件与旧样本逐字节相同，git diff 为空。
- 其余 6 个错误样本照旧删除：`root-disabled`、`not-directly-playable`、`source-unavailable`、`source-changed`、`play-too-short`、`range-not-satisfiable`。

### 实现缺陷（单列）

1. **`recordListeningSamples` 插入播放记录时 `user_id` 为空串**（`api_samples_integration_test.go`）：样本管理员是登录得来的 `integrationTestUser{token}`，没有 `id`。实跑报 `invalid input syntax for type uuid: ""`，样本用例失败。已改为按用户名 `curator` 查出 ID 再插入。
2. **播放区样本替代 import 的步骤漏了模式**（`zones_api_samples_integration_test.go`）：旧 import 同时把模式设为 sequential。替代步骤没有这一步，模式沿用前面的 `repeat_all`，导致转移及其后样本的 `mode` 变成 `repeat_all`、`has_next` 变成 true。已补 `set_mode sequential`，现在这些样本只有序号变化。
3. 实现代码本身没有发现缺陷。只做了一处清理：`zones/httpapi/input.go` 的无用变量。

## 3. 实际运行的验证

以下都是本轮实际运行的。Go 命令在 `backend/` 下通过 `mise exec --` 运行；集成测试通过 `sg docker -c` 访问 Docker。

### 单测（新代码）

- `go test ./internal/ptp -run 'Relink|Serve|RunKeeps'`：通过。`TestPTPRunKeepsPortsOpenAfterLANAddressChange` 因本机绑定 319 端口返回 EACCES 而跳过，交给 CI。
- `go test ./internal/devices/airplay -run 'ClockCheck|SoloClockLoss' -count=3`：通过。
- imagefit、library、curation、subsonic/httpapi 的名额与预算用例：通过。
- `go test ./internal/dsp/internal/fft`（整包）：通过。
- `go test ./internal/playback/render -run Drift`：通过。
- `go test ./internal/zones ./internal/zones/httpapi -run 'Import|MoveEntry' -count=1`：通过。
- `go test ./internal/steward/apitools ./internal/zones/... -count=1`：通过。
- `go test ./internal/app -run '^(TestScaleAcceptance.*|TestRemovedDirectDeliveryRoutesAreRejected|TestShutdownWaitsReportFinishedWorkersEvenAfterTheDeadline)$' -count=1`：通过，共 15 个。

### 改动前的代码（基线副本）

- 上表各用例在基线上失败，失败信息与表中一致。
- D8 两个用例：失败，分别是 `commands_test.go:94` 校验返回 nil，`input_test.go:149` 返回 503 `database_unavailable`。

### 门禁

- `go test ./internal/app -run '^(TestStewardAPIRouteCoverage|TestRoutesResolveToRegisteredPatterns|TestPackageDependencyDirections)$' -count=1`：通过。
- `gofmt -l internal/`：无输出。
- `go vet ./...`：通过，用来确认整树测试代码都能编译。

### 样本重录（更新模式，只跑对应用例）

- `ROOMUSIC_UPDATE_API_SAMPLES=1 ROOMUSIC_TEST_RUN='^(TestPostgreSQLAPIResponseSamples)$' ./scripts/test-integration.sh`：
  - 第一次失败，即实现缺陷 1；
  - 修复后通过，共重写 333 个样本。
- `ROOMUSIC_UPDATE_API_SAMPLES=1 ROOMUSIC_TEST_RUN='^(TestPostgreSQLZonesAPIResponseSamples)$' ./scripts/test-integration.sh`：
  - 第一次通过，但发现模式变化，即实现缺陷 2；
  - 补 `set_mode` 后重录通过，共 175 个样本。

### 定向集成测试（校验模式）

命令为 `ROOMUSIC_TEST_RUN='^(...)$' ./scripts/test-integration.sh`，共 26 个顶层用例。完整列表在 `temp/scan-playback-test/integration-run.txt`。

- 第一轮：25 个通过，`TestPostgreSQLRootRemovalLoadedPlaybackQueue` 失败（409 `zone_offline`）。
- 改写后单独重跑这个用例：通过。

通过的用例：

- 播放历史与 scrobble：
  - `ScrobblingAPISamples`
  - `Listening` 四个：`RequestsCheckOriginThenSession`、`HistoryIsPrivateEvenFromAdministrators`、`ResponseShapesAndDisabledMembers`、`FollowsTracksThroughRescans`
  - `HistoryHTTPIsolationAndDelete`、`HistoryHTTPProjectionFailure`
  - `TrackFieldReads`
  - `CorrectionsSurviveARealRescanAndShowEverywhere`
- 格式表：`PlaybackFormatsRequireLogin`、`PlaybackRoutesRejectOtherMethods`
- Subsonic 直放：
  - 停机三项：`SubsonicDirectStreamIsCutOnShutdown`、`SubsonicDirectStreamCompletesWithoutShutdown`、`SubsonicDirectRealConnectionIsClosedOnShutdown`
  - `SubsonicDirectStreamRejectsUnusableSources`
- 来源与目录：
  - `FnosAuthorizationRevokedAndRestoredHTTP`
  - `RootRemovalLoadedPlaybackQueue`（第二轮）
  - `C9TrackAudioFactsAndPrivacy`
- 播放服务层：
  - `PlaybackOpenSource` 四个：`OpensAScannedFLAC`、`ChecksTrackThenRootThenFormat`、`RejectsUnreadableAndChangedSources`、`ValidatesTheRegisteredRootAgainstTheAllowList`
  - `OpenForRenderReportsFailuresInTheDocumentedOrder`
- 补了 `Lifecycle` 的 Subsonic 夹具，各挑一个代表用例：`SubsonicJukeboxPlaybackAndQueue`、`SubsonicSongsByGenrePagination`、`SubsonicStreamDeviceLifecycle`

### 没有运行的

- `-race`：本机没有 gcc，交给 CI。
- `TestPTPRunKeepsPortsOpenAfterLANAddressChange`：本机 319 端口 EACCES，跳过，交给 CI。
- 实现代理改过的 `zones/control_integration_test.go`、`zones/store_integration_test.go`：只做了编译修复，本轮没有运行。
- Subsonic 三个夹具文件里，除上面的代表用例外的其他用例没有运行。
- 前端契约测试：不在本任务范围。

## 4. 遗留问题与范围外发现

- **前端（不改）**：
  - `frontend/src/test/api-contract.test.ts` 仍登记着已删除的样本，`frontend/src/features/player/api/endpoints.test.ts` 也引用它们；
  - `not-found-track` 已恢复，相关引用不受影响；
  - 其余已删样本的条目需要前端任务同步删除。
- **管家 token 校准数据**：`steward/provider/testdata/token_calibration.json:65` 仍有 `playback-zones/responses/import-unchanged.json` 一行。它是静态快照，没有动。
- **FFT 内存（已修）**：原来 `fft.New` 给每个计划都分配 `work`，`kernel.go` 的 `minimumPhase` 用 n=2^21、只调 `Forward` 和 `Inverse`，会多占约 16 MiB。现改为首次调用 `RealForward` 或 `RealInverse` 时才分配，之后复用；同一计划不得并发调用 Real* 的约束不变，注释已写明。新增 `TestComplexOnlyPlansDoNotAllocateTheRealBuffer`：`New` 只分配 2 次，复数变换后不分配 `work`，任一 Real* 首次调用后分配 N/2 点。该用例在改动前的版本上失败（“New 分配 3 次”）。改后 `go test ./internal/dsp/... -count=1` 通过，L5 的逐位一致与零分配用例照跑通过。
- **L6 边缘情况**：低水位只随查询推进。如果播放中长期没有查询（对端不可比较）而一直插删，检查点仍会增长。
- **Subsonic 封面缩放**：在 singleflight 里用 `r.Context()` 等名额，第一个请求取消会让同组请求一起失败。与原先 `ReadArtwork` 的写法一致，没有改。
- 临时文件在 `temp/scan-playback-test/`（已被 Git 忽略），只保留 L5 比对文件和各轮日志；基线副本已删除。集成测试的容器、网络和卷由脚本自行清理。
