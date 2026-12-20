# 播放格式表与来源安全打开合同

## 0. 现状

- 播放由服务端播放区统一处理：客户端只取服务端渲染流，协议见[播放区协议](./playback-zone-contracts.md)。
- **旧直出接口已删除**（2026-12-20）：`GET /api/v1/tracks/{id}/playback`、`GET|HEAD /api/v1/tracks/{id}/audio` 与 `POST /api/v1/me/plays`
  只为升级时仍开着的旧标签页保留过一段时间，现已连同错误码 `not_directly_playable`、`range_not_satisfiable`、`play_too_short` 的接口样本一起删除。
  播放记录由播放区与 Subsonic 在服务端写入（见[播放历史合同](./listening-contracts.md)）。
- **派生缓存已退役**：`playback/derivation`、预检的 202 等待与 `derivation_*` 错误码已删除，`ROOMUSIC_MEDIA_CACHE_MAX_MIB` 不再读取（仍设置也只是被忽略）。
  启动时若 `<ROOMUSIC_DATA_DIR>/media-cache` 存在就整个删除一次（先核对它与音乐根互不包含），日志 `playback.derivation.cache_removed{bytes}`。
  配置与清理细节见[服务端渲染合同](./playback-render-contracts.md) §11。
- **`GET /api/v1/playback/formats` 是可渲染格式表**：服务端渲染能解码的（来源类别、编码）组合，包括直放六项、原派生各项、浮点 WAV、`wav_extensible` 与 `cue_virtual`；
  只发布 ffmpeg 自检有对应解码器的项，渲染器不可用时为空表。直放六项是 `delivery: original` 与原 MIME，其余是 `delivery: derived`、`audio/flac`、`codecs: null`
  （含义是“服务端处理后交付”）。前端只用它判断“能不能放”，与设备无关。表的构成见[服务端渲染合同](./playback-render-contracts.md)。

## 1. 范围

核心包 `backend/internal/playback` 消费 catalog、library 的公开合同，不含 HTTP、私有表查询或对音乐目录的写入。
`playback/httpapi` 只发布格式表与后台音频分析的设置、进度接口。
来源核对与安全打开（§3）被渲染来源 `OpenForRender`、Subsonic 的原文件交付 `OpenSource` 与管家工具 `get_track_audio` 共用。
M2a 的设计边界见[ADR 0004](../../../docs/architecture/adr/0004-media-delivery.md)。

## 2. 签名

- `GET /api/v1/playback/formats`：可渲染格式表（§0）。所有请求先执行 `Guard.Authenticate`。
- `catalog.Store.LoadTrackSource(ctx, trackID)`：公开曲目来源合同；非 `present` 与不存在统一为 `catalog.ErrTrackNotFound`。
- `library.LoadRootLocation(ctx, querier, rootID)`：返回登记根目录与启用状态。
- `playback.NewService(database, reservedPaths, options...)`：`WithRenderDecoders(...)` 装配已自检的解码器清单，启用 `RenderFormats` 与 `OpenForRender`；不传时格式表为空。
- `playback.Service.OpenForRender(ctx, trackID)`：渲染入口，返回 `RenderSource`；错误是 `*playback.RenderError`，`FailureReason()` 为
  `not_found|root_disabled|unsupported_format|source_unavailable|source_changed|transient`。
- `playback.Service.OpenSource(ctx, trackID)`：完整原文件，返回 `Prepared{TrackID, Format, File, Size, ETag}`，调用方负责关闭文件；CUE 虚拟轨与不在直放、渲染表中的组合为 `ErrNotDirectlyPlayable`。
- `playback.NewLifecycleReader(file io.ReadSeeker, lifecycle context.Context) *playback.LifecycleReader`：可定位读取器，
  只因应用生命周期结束而中止读取；Subsonic 直发原文件经它交给 `http.ServeContent`。

格式表 JSON 为 `{ "items": [{ "source_kind": string, "codec": string, "delivery": "original"|"derived", "mime_type": string, "codecs": string|null }] }`（样本 `api-samples/playback/formats.json`）。

直放表：FLAC、MP3、16 bit PCM WAV、AAC-LC/MP4、Ogg Vorbis、Ogg Opus，都经真实 Chromium 解码验证。

## 3. 安全打开

1. 曲目可见且来源 `present`；读取登记 root，先检查启用状态与格式表。
2. `library.ValidatePath` 核对登记目录仍符合登记规则且规范路径未变。
3. `os.OpenRoot` 后以 `O_RDONLY|O_NONBLOCK` 打开相对路径；对已打开的句柄 `Stat`，必须是普通文件。
4. 大小与修改时间（截到微秒）严格等于扫描记录，任一记录缺失也拒绝；再用 `ReadAt` 核对容器头。
   MP4 允许 `ftyp` 前有其他顶层 atom（最多检查 8 个）；APE 是可选 ID3v2 前缀后的 `MAC `（标签头与标签体合计最多 16 MiB，含页脚标志时再跳过 10 字节），
   WavPack 偏移 0 为 `wvpk`，AIFF 为 `FORM` 加 `AIFF`/`AIFC`；不凭扩展名判断类型。
5. 原文件始终只读，句柄用完即关。严格核对不是防止保留大小/mtime 的恶意原地改写的完整内容快照证明。

`Prepared.ETag` 为 `SHA-256(track_id|content_fingerprint|size|mtime_ns)` 前 32 个十六进制字符。
根停用禁止新的播放请求，但已入库专辑仍可浏览；已建立的传输不因此切断。

## 4. 停机中止

应用生命周期结束时，`LifecycleReader` 返回上下文错误且不交付该次字节；`ServeContent` 停止写出，响应长度不足使 `net/http` 关闭连接，
HTTP 关停不必等满期限。读取前后都检查生命周期，不强制打断底层阻塞读取；底层返回后若已取消则丢弃该次字节。
头已经发出后只切断连接，绝不在音频尾部追加 JSON。渲染流随渲染会话一起以应用生命周期为界。

## 5. 必需测试

- `go test ./internal/playback/... -run 'TestLifecycle'`：`TestLifecycleReaderAbortsAndStaysAbortedOnShutdown` 与
  `TestLifecycleReaderDiscardsBytesWhenShutdownOccursDuringRead` 证明取消后读取返回错误、不再交付字节。格式/容器、ETag、安全打开与素材测试在能力包内。
- `TestPostgreSQLAPIResponseSamples` 守住格式表样本；前端 decoder 读取同一批样本。
- 浏览器端到端只走播放区（`./scripts/playback-e2e.sh`，见[播放区协议](./playback-zone-contracts.md)）。
