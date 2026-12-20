# scan-fix-playback 实现报告

工作目录 `scan-playback`，分支 `fix/scan-playback`（基线 `fix/scan-20261220`）。未提交、未推送、未写新测试。

## 1. 改动文件

后端代码：

- `backend/internal/ptp/network.go`：R6，`relink` 增量增删组播成员，读包协程只带网卡号
- `backend/internal/ptp/clock.go`：R6，删除 `errLinksChanged`，引擎内 `relink` 并只丢弃失效网卡上的对端
- `backend/internal/ptp/service.go`：R6，删除重开时发布空表的分支
- `backend/internal/devices/airplay/sender.go`：R6 时钟检查宽限 3 次；L3 `awaitMedia` 与重建状态字段
- `backend/internal/devices/airplay/clock.go`：L3 单台失去 PTP 改为锁外后台重建 NTP（`rebuildWithNTP`），与编组路径共用 `installNTP`；删除 `replaceWithNTP`
- `backend/internal/platform/imagefit/fit.go`：R12b，进程级解码名额 1、像素预算降到 16Mi、`Decode(ctx, r, cfg, use)`
- `backend/internal/library/browse_image.go`、`browse_file.go`：R12b 调用方接入（传 ctx）
- `backend/internal/curation/release_artwork.go`：R12b 调用方接入（`decodeCover(ctx, data, use)`）
- `backend/internal/subsonic/httpapi/browse_cover.go`：R12b 调用方接入
- `backend/internal/subsonic/httpapi/browse.go`：L4，`Browse.Lifecycle`
- `backend/internal/subsonic/httpapi/audio.go`：L4，直放改用 `playback.NewLifecycleReader`
- `backend/internal/app/app.go`：L4 装配 `Lifecycle`；`waitClosed` 修 select 竞态；`playbackapi.New` 去掉 lifecycle 参数（D7）
- `backend/internal/dsp/internal/fft/fft.go`：L5，`Plan.work` 复用实数变换临时缓冲
- `backend/internal/playback/render/drift_frames.go`：L6，检查点按查询低水位裁剪
- `backend/internal/playback/httpapi/handlers.go`：D7，只剩 `GET /api/v1/playback/formats`
- `backend/internal/playback/httpapi/handlers_test.go`：删除（只测已删的 `logAborted`）
- `backend/internal/playback/byte_range.go`、`byte_range_test.go`：删除（只服务旧 audio 接口）
- `backend/internal/playback/service.go`：D7，删除 `Prepare` 与 `deliveryFormat`，`OpenSource` 注释写明检查顺序
- `backend/internal/playback/formats.go`、`render_formats.go`：D7 注释更新
- `backend/internal/playback/stewardtools/tools.go`：D7，`get_track_audio` 改用 `OpenForRender`
- `backend/internal/listening/httpapi/handlers.go`：D7，删除 `POST /api/v1/me/plays`
- `backend/internal/steward/apitools/routes.json`：D7，用 `ROOMUSIC_UPDATE_API_ROUTES=1` 重新生成（删 15 行）
- `backend/internal/zones/import.go`：D8，删除
- `backend/internal/zones/types.go`：D8，删 `ImportEntry`、`Command.Entries/CurrentEntryID/History`、`ZoneEvent.Restored/Dropped`、`CommandResult.Imported`
- `backend/internal/zones/commands.go`、`validation.go`、`httpapi/input.go`：D8，删 import 分支、解析与校验
- `backend/internal/zones/dto_clone.go`、`managed_commands.go`、`service.go`：D8，删 `cloneZoneEvent`（事件不再含指针字段，直接 `cloneValue`）
- `backend/internal/zones/store.go`、`store_read.go`：D19，删 `PersistedZone.ImportedAt` 与 `imported_at` 列读写（列保留）
- 死代码：`devices/cast/registry.go`（`NewRegistry`）、`devices/mdns/query.go`（`Lookup`，`LookupMatch` 注释合并原说明）、`dsp/sdm/sdm.go`（`Latency`）、`dspsettings/opra/embedded.go`（`SourceNotice`、`LicenseText`）、`zones/queue/state.go`（`PlayModes`）

测试与样本（只做编译修复与样本生成调整）：

- `backend/internal/playback/formats_test.go`：SA4006 死存储改为 `_ = append(...)`
- `backend/internal/playback/service_integration_test.go`：编译修复，`service.Prepare(` 机械替换为 `service.OpenSource(`（签名与错误集合相同）
- `backend/internal/zones/control_integration_test.go`：删除 `TestPostgreSQLZonesControlImport`（被测命令已删除）
- `backend/internal/zones/store_integration_test.go`：编译修复，去掉 `ImportedAt` 的赋值与断言
- `backend/internal/app/audio_analysis_progress_samples_integration_test.go`：编译修复，`playbackapi.New` 新签名
- `backend/internal/app/api_samples_integration_test.go`：`recordPlaybackSamples` 只录 `playback/formats`；`recordListeningSamples` 删除两条 POST，改为直接插入一条 `play_history` 后再录 `listening/recent-releases`
- `backend/internal/app/zones_api_samples_integration_test.go`：删 import 两条命令与 `zone-queue-restored`；转移前改用无名的 `play_tracks` → `pause` → `seek 2` 代替导入，`claim-playing` 用该当前项
- 删除样本（`backend/internal/app/testdata/api-samples/` 下）：`tracks/playback.json`、`errors/not-directly-playable.json`、`errors/not-found-track.json`、`errors/root-disabled.json`、`errors/source-changed.json`、`errors/source-unavailable.json`、`errors/range-not-satisfiable.json`、`errors/play-too-short.json`、`listening/play-recorded.json`、`playback-zones/requests/import.json`、`playback-zones/requests/import-unchanged.json`、`playback-zones/responses/import.json`、`playback-zones/responses/import-unchanged.json`、`playback-zones/events/zone-queue-restored.json`

规范与文档：

- `.trellis/spec/backend/upnp-device-contracts.md`：PTP 增量增删组播成员；时钟检查 3 次宽限
- `.trellis/spec/backend/airplay-device-contracts.md`：对时 3 次宽限、单台锁外重建 NTP
- `.trellis/spec/backend/subsonic-contracts.md`：§4.3 imagefit 名额与预算；§4.6 直放走 LifecycleReader
- `.trellis/spec/backend/slimproto-device-contracts.md`：漂移检查点裁剪
- `.trellis/spec/backend/playback-contracts.md`：重写为“播放格式表与来源安全打开合同”
- `.trellis/spec/backend/listening-contracts.md`：删除 POST 合同、错误行、前端上报器描述与对应测试项，记录 2026-12-20 删除
- `.trellis/spec/backend/core0-runtime-contracts.md`、`directory-structure.md`、`index.md`、`playback-render-contracts.md`：旧直出与 POST 引用更新
- `.trellis/spec/backend/steward-config-contracts.md`：`get_track_audio` 的 `format`、`source_check` 取值与来源
- `.trellis/spec/backend/playback-zone-contracts.md`、`playback-zone-service-contracts.md`：删除 import 命令、`imported`、`queue_restored` 与导入测试项
- `docs/architecture/adr/0004-media-delivery.md`：状态节加一条，说明旧直出接口已删除

## 2. 各需求的做法与取舍

### R6 PTP 网卡变化

- `wire.relink(interfaces)` 在引擎循环内执行：
  - 网卡消失或 IP 变化时退出组播并删除；
  - 新网卡加入组播，端口号用最小未用号；
  - 剩余网卡为空时返回错误（与原先开不起来的行为一致）。
- 读包协程不再读 `w.links`，只按 LAN IP 与时钟号过滤，把 `IfIndex` 放进 `arrival`；引擎循环按 `e.links[ifIndex]` 取网卡，避免与 relink 并发读写。
- `engine.relink` 只丢弃 `p.link` 已不是当前网卡的对端；未变网卡的对端与同步状态保留，不发布空表。
- 删除 `errLinksChanged` 及 service 里“重开时发布空表”的分支。
- 网卡识别仍只看 UP、MULTICAST 与私网 IPv4，不按名字猜虚拟网卡。
- AirPlay 心跳：时钟检查失败计入 `clockFailures`，连续 `heartbeatTolerance = 3` 次才调 `clockLost`，与 RTSP 心跳共用同一常量；成功或 `Resume` 时清零。

### L3 锁外重建 NTP

- `clockLost` 的单台分支调用 `rebuildWithNTP`。锁内只做三件事：`media = nil`、`rebuilding = true`、建 `rebuilt` 通道。
- 后台协程在锁外完成以下步骤，超时 12 秒，`s.done` 关闭时取消：
  - 关旧媒体；
  - 打开 NTP 媒体；
  - 设编组延迟；
  - 调 `installNTP`。
- `installNTP` 与编组路径（原 `installGroupClock`）共用，锁内只交换结果。它会再查一次 `s.check()`，发送器已关闭时返回错误，不装新媒体。
- 写入方：`SendAt`、`writePart`、`Drain`、`Pause`、`BeginGroup` 先调 `awaitMedia(ctx)`。媒体为空且正在重建时，在锁外等待 `rebuilt`、`done` 或 ctx。
- `Close` 不等重建，靠 `done` 让后台协程退出。
- 重建失败：清 `rebuilding`，并照旧调 `finish(err,false)`。
- `RebuildGroupClock` 在分离时把 `cfg.PTP` 置空，避免重建后仍引用编组的 PTP 配置。

### R12b 图片解码并发上限与峰值

- 进程级名额 `slots = make(chan struct{}, 1)`：全进程同一时刻只解码和缩放一张图。名额覆盖解码、缩放与编码（`use` 回调返回后释放）。等待名额时 ctx 结束就返回 ctx 错误。
- 像素预算从 64Mi 降到 16Mi（4096²）。
- 单次峰值核算：
  - 最坏情况是渐进式 CMYK JPEG：系数块每通道每像素 4 B，再加成图 4 B，约 20 B/px，16Mi px 约 320 MiB；
  - 16 位隔行 PNG 约 16 B/px；
  - 按 1024 长边缩放时，`x/image/draw` 的临时缓冲是“目标宽 × 源高 × 32 B”，约 128 MiB；
  - 合计约 448 MiB，名额 1，所以“上限 × 单次峰值”约 448 MiB，低于 512 MiB。
- 原来 64Mi 预算下单张可达约 1.3 GiB。
- 调用方（grep `imagefit.` 找全）：
  - `library/browse_image.go`（浏览文件的图片）；
  - `subsonic/httpapi/browse_cover.go`（getCoverArt 缩放）；
  - `curation/release_artwork.go`（外部封面预览与两处校验）。
- 超预算或解码失败统一为 `imagefit.ErrUndecodable`。各调用方的现有行为不变：
  - library 返回 `ErrInvalidLibraryFile`；
  - curation 返回 `invalid_input`（`invalidArtworkImage()`）；
  - Subsonic 按原逻辑返回通用错误。
  - 预算下调后，4096² 以上、64Mi 以下的图片也会走这条路径。
- 新影响：curation 在 `operations.Run` 事务内校验封面时，现在可能排队等待名额。名额只有 1 个，最长等一张大图的解码时间。

### L4 Subsonic 直放停机

- `Browse.Lifecycle` 由 app 传入应用生命周期。直放改用 `http.ServeContent(..., playback.NewLifecycleReader(opened.File, h.browse.Lifecycle))`，停机时下一次 Read 即返回取消，不再等满 10 秒。
- select 竞态修在 `app.go` 的 `waitClosed(ctx, done)`：先非阻塞检查 done，再 select。
- 以下五个等待都改用它：
  - `WaitForZones`
  - `WaitForCatalogMaintenance`
  - `WaitForAnalysis`
  - `WaitForCurationProgram`（四个通道逐个等）
  - `WaitForScanScheduler`
- 这些在 prd 范围之外，但属于 L4 要求的“修正这个 select 竞态”。
- 注意：`Browse.Lifecycle` 为 nil 时，直放读取会 nil 解引用。生产装配已传入，测试夹具需补，见第 4 节。

### L5 FFT 临时缓冲

- `Plan` 持有 `work []complex128`（n/2），在 `New` 时分配，`RealForward`/`RealInverse` 复用。算法与运算顺序不变，输出逐样本相同。
- 文档写明：同一 Plan 的 Real* 方法不能并发调用。现有卷积器每个实例各自持有 plan，满足这个条件。

### L6 漂移检查点

- `adjustmentAt` 记录查询低水位 `floor = max(floor, output - span)`，其中 `span` 为 `maxBlock`，缺省 96000。
- `nextBlock` 在追加前丢弃 `output ≤ floor` 的检查点，保留最后一个作为插值左端。
- 查询只会落在 `[floor, …)`，补偿结果不变；检查点数量受 span 与块长约束。

### D7 删除旧直出接口

- 删除的接口：
  - `GET /api/v1/tracks/{id}/playback`
  - `GET|HEAD /api/v1/tracks/{id}/audio`
  - `POST /api/v1/me/plays`
- 同时删除只服务这三个接口的代码：handler、DTO、Range 解析 `byte_range.go`、`logAborted`、`ifRangeMatches`。
- `Prepare` 的取舍：删接口后只剩管家工具 `get_track_audio` 在用。我把它改为 `OpenForRender`，即播放区真正使用的入口，然后删除了 `Prepare` 与 `deliveryFormat`。理由：
  - 管家要回答的是“这首能不能放”，现行答案就是能否渲染；
  - 旧直出表比渲染表窄，继续用它会把 CUE、ALAC 等报成不可直出。
- 改动后 `source_check` 取 `RenderError.FailureReason()`，取值为 `verified|unsupported_format|root_disabled|source_changed|source_unavailable`，原来的 `not_directly_playable` 不再出现。
- `format` 去掉 `mime_type`，只剩 `source_kind`、`codec`。
- `OpenSource`（Subsonic 原文件交付）与 `LifecycleReader` 保留。
- `listening.Service.Record` 保留，播放区经 `zonePlayRecorder` 使用。
- 路由清单 `routes.json` 已重新生成。`steward/apitools/exclusions.go` 中没有这三个接口，不用改。

### D8 / D19 播放区 import

- 删除以下部分：
  - 命令解析与校验；
  - `planImport`（`zones/import.go`）；
  - `Imported` 结果字段；
  - `queue_restored` 事件；
  - `ZoneEvent.Restored/Dropped`；
  - `PersistedZone.ImportedAt` 及其 SQL 读写（UPDATE 参数从 25 个减到 24 个）。
- `playback_zones.imported_at` 列保留，由数据库子任务的迁移删除；该列可为 NULL（0043），不写入不影响现有行。
- `settings_peq*` 中的 `"import"`（PEQ 来源）未动。

### 死代码

- 已删除：
  - `cast.NewRegistry`（生产用 `NewRegistryWithLogger`）；
  - `mdns.Lookup`；
  - `sdm.Modulator.Latency`（sdm 只被 dsttest 使用，chain 的 Latency 接口探测不会碰到它）；
  - `opra.SourceNotice`、`opra.LicenseText`；
  - `queue.PlayModes`；
  - `formats_test.go:105` 的死存储。
- opra 署名不依赖这两个函数：`//go:embed data/*` 仍把 `SOURCE.md`、`LICENSE` 打进二进制，`THIRD-PARTY-NOTICES.md:45` 有登记，代码里没有其他引用。
- **未删除，调用方确实存在**：
  - `dsp/internal/refdata.Dir`：`dsp/src/refcompare_test.go` 与 `dsp/dsd/refcompare_test.go`（`//go:build refcompare`）在用。扫描报告没带构建标签，所以误报为死代码。
  - `playback/sonic/patch.go:47/55` 的 `EmbeddingMean.Add/Mean`：`cmd/roomusic-embed/main.go`（`//go:build onnxruntime && cgo`）在用，同样是构建标签导致的误报。

## 3. 实际运行的命令（在 `backend/`，都经 `mise exec --`）

| 命令 | 结果 |
| --- | --- |
| `gofmt -l` 全部改动的 .go 文件 | 无输出 |
| `go build ./...` | 通过 |
| `go vet` 改动包（app、curation、devices/airplay、cast、mdns、dsp/internal/fft、dsp/sdm、dspsettings/opra、library、listening/httpapi、platform/imagefit、playback、playback/httpapi、playback/render、playback/stewardtools、ptp、subsonic/httpapi、zones、zones/httpapi、zones/queue、steward/apitools） | 通过 |
| `go vet ./...`（只为确认删除导出符号后各包测试仍能编译，不跑测试） | 通过 |
| `go test <上述改动包，不含 app> -count=1` | 全部 ok（imagefit、playback/httpapi、stewardtools、subsonic/httpapi 无测试文件） |
| `go test ./internal/app -run '^TestPackageDependencyDirections$\|^TestStewardAPIRouteCoverage$' -count=1` | 通过 |
| `ROOMUSIC_UPDATE_API_ROUTES=1 go test ./internal/app -run '^TestStewardAPIRouteCoverage$'` | 通过，并重新生成 routes.json |
| `go test ./internal/app -run '^TestRoutesResolveToRegisteredPatterns$' -count=1` | **失败**（预期行为变化，见下） |

说明：

- 前面几步单独跑过 `ptp`、`devices/airplay`、`dsp/...`、`playback/render -run Drift`，都通过。
- 上表的改动包单测是最终状态下重新跑的。
- 没有运行任何 PostgreSQL 集成测试，也没有重新录制样本。
- ptp 的网络测试在本机可能被生产实例占着 319/320 而跳过，没有确认。

## 4. 需要测试代理处理的既有测试（预期行为变化，我没有改）

- `internal/app/routes_test.go:77` `TestRoutesResolveToRegisteredPatterns`：`POST /api/v1/me/plays` 行要删除。已实测失败。
- `internal/ptp/network_test.go:16` `TestPTPRunReopensBothPortsAfterLANAddressChange`：原本等第二次 `ptp.ready`（整体重开），现在改为增量增删，不会重开。需要改成断言“端口与对端保留，日志 `ptp.interfaces.changed`”。
- Subsonic 夹具构造 `subsonicapi.Browse` 时没传 `Lifecycle`，直放会 nil 解引用，需要补 `Lifecycle: t.Context()`：
  - `app/subsonic_stream_devices_integration_test.go:124`
  - `app/subsonic_jukebox_playback_integration_test.go:40`
  - `app/subsonic_library_integration_test.go:159`（以及同文件其他构造处）
- `app/playback_api_integration_test.go` 中只测旧接口的用例要删除或改写：
  - `TestPostgreSQLPlaybackAudioRequiresLoginAndRevealsNothingWithoutIt`
  - `TestPostgreSQLPlaybackAudioStreamsTheOriginalFileWithProtectedHeaders`
  - `TestPostgreSQLPlaybackAudioRejectsUnusableRangesWithAJSON416`
  - `TestPostgreSQLPlaybackChecksRunInTheDocumentedOrder`
  - `TestPostgreSQLPlaybackPreflightDescribesTheOriginalRepresentation`
  - `TestPostgreSQLPlaybackRoutesRejectOtherMethods`（旧路由部分）
- `app/listening_api_integration_test.go`：`postPlay` 及使用它的四个用例要改为经 `listening.Service.Record` 或直接插表，或者删除：
  - `TestPostgreSQLListeningRequestsAreCheckedInOrder`
  - `TestPostgreSQLListeningHistoryIsPrivateEvenFromAdministrators`
  - `TestPostgreSQLListeningResponseShapesAndDisabledMembers`
  - `TestPostgreSQLListeningFollowsTracksThroughRescans`
- `internal/playback/service_integration_test.go`：调用已从 `Prepare` 机械改为 `OpenSource`。`TestPostgreSQLPlaybackPrepareChecksTrackThenRootThenFormat` 的格式循环可能失败：`OpenSource` 也接受渲染表格式，例如 `ieee_float`、`wav_extensible`，会走到打开文件这一步，错误变成 `ErrSourceUnavailable`。用例名中的 `Prepare` 也该改名。
- `app/steward_config_c9_test.go:968` `TestPostgreSQLC9TrackAudioFactsAndPrivacy`：期望 `not_directly_playable` 要改为 `OpenForRender` 下的取值（多半是 `unsupported_format`，取决于夹具装配的解码器）。如有断言 `format.mime_type`，也要删除。
- `app/root_removal_integration_test.go:572` `TestPostgreSQLRootRemovalLoadedPlaybackQueue`：用 `import` 命令装队列，现在会返回 400。需要改用 `play_tracks` 或直接写库。
- `app/catalog_scale_diagnostics_test.go:556`：`"audio"` 类型映射到已删除的 `GET /api/v1/tracks/{id}/audio`，规模诊断请求它会返回 404。
- 需要重新录制的样本：
  - `listening/recent-releases`：生成器改为插表，内容应与原来一致，但没有实跑；
  - 播放区样本：转移前的准备步骤改了，`responses/transfer` 及其后的样本可能有细微差异；
  - 如有样本覆盖清单，删掉的样本要同步。
- `internal/playback/lifecycle_test.go` 仍测 `Aborted()`。`Aborted` 现在只有测试在用，保留没删。

## 5. 前端引用清单（前端不改，交给前端子任务）

`frontend/src/test/api-contract.test.ts` 中仍登记着、但样本已删除的条目：

- `"tracks/playback"`（约 540 行）
- `"listening/play-recorded"`（934 行，`decodeRecordedPlay`）
- `"errors/root-disabled"`（1333）
- `"errors/not-directly-playable"`（1334）
- `"errors/source-unavailable"`（1335）
- `"errors/source-changed"`（1336）
- `"errors/not-found-track"`（1337）
- `"errors/play-too-short"`（1338）
- `"errors/range-not-satisfiable"`（1339）
- `"playback-zones/responses/import-unchanged"`、`"playback-zones/responses/import"`（249–250）
- `"playback-zones/events/zone-queue-restored"`（1478）
- `"playback-zones/requests/import-unchanged"`、`"playback-zones/requests/import"`（1556–1557），以及 1489 行的注释

D7 相关的前端符号：

- `frontend/src/features/listening/api/decoders.ts:85/93`：`decodeRecordedPlay`、`RecordedPlayDTO`（`recordedPlayDecoder`）
- `frontend/src/features/listening/api/decoders.test.ts:5-23`：`describe("decodeRecordedPlay")`
- `frontend/src/test/api-contract.test.ts:118`：导入 `decodeRecordedPlay`
- `endpoints.ts` 已没有 POST 上报函数，`createPlayReporter`、`listen-tracker` 也已不存在。前端只剩 `DELETE /api/v1/me/plays` 和 GET 系列。
- 本工作区里没有找到对 `/tracks/{id}/playback`、`/tracks/{id}/audio` 的前端调用。

D8 相关（前端分支说已删除；本工作区仍在，供核对）：

- `frontend/src/features/player/zones/model.ts:72`、`decoders.ts:206-208`（`queue_restored`）
- `frontend/src/features/player/components/player-feedback.tsx:25`（`m.queueRestored`）
- `frontend/src/test/fake-zones.ts:194`

前端规范：

- `.trellis/spec/frontend/player-design-guidelines.md:198`：`queue_restored` 文案
- `.trellis/spec/frontend/playback-and-personal-state.md`：计次上报相关描述

## 6. 遗留与范围外发现

- 同类 select 竞态没修，属范围外：`library.WaitForScans`、`backup.Service.Wait` 也是 ctx 过期后 select 已关闭通道的写法，建议后续一起改用 `waitClosed` 的模式。
- `internal/listening/service.go` 中 `Recorded` 的注释“也是记录接口的响应”已过时，属范围外。
- curation 中封面超预算的报错文案仍是原文；预算下调后可能值得提到尺寸上限。我没改，留作建议。
- `ErrNotDirectlyPlayable` 现在只由 `OpenSource` 产生，`render_source.go:51` 仍把它当作不可渲染处理，行为正确。
- 管家 token 校准数据 `steward/provider/testdata/token_calibration.json:65` 仍有 `playback-zones/responses/import-unchanged.json` 一行。它是静态快照，不读样本文件，测试固定 302 行，所以没动。
- `internal/ptp` 不在 prd“允许改”的目录列表里，但 R6 的位置就在它（prd 写作 `playback/ptp/`）；`capability_linux.go` 没动。
