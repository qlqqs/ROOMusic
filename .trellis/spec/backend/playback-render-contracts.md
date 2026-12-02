# 服务端渲染合同（P-c、G-2、D-2、P-e、P-g）

## 1. 范围

`playback/render` 实现 `zones.Renderer`，通过消费方端口 `TrackSource` 获取已经安全打开的文件和分析结果；不导入 playback、catalog，不连接数据库。`render/ffmpeg` 是标准库叶子包。app 是唯一装配根。

G-2 在同一 PCM 入口接入无缝、交叉淡化、就绪超时与静音间隔，长流与 HLS 共用；D-2 / P-e 提供抖动出口、Headroom、削波指示与完整信号路径。P-g 放行 CUE 虚拟分轨，来源与截取合同见 §10。P-d 删除了 M2b 的派生缓存，配置、启动与旧缓存清理见 §11。

## 2. 签名

- `ffmpeg.Open(ctx, path) (*Tool, error)`：定位、版本、解码/编码清单、soxr 探测及内嵌 ALAC → PCM → FLAC → PCM 自检。
- `Tool.Reserve(ctx, n) (*Reservation, error)` 原子预留多个名额；`Reservation.Start(ctx, StartOptions)`、`Tool.Start(ctx, StartOptions)` 返回 `*Process`。
- `Process` 实现 Read/Write/Wait/Close，另有 CloseInput、Stdout。Source 经 fd 3 借用，所有者仍须关闭原句柄。自然结束先 CloseInput、读到 EOF、Wait，最后必须 Close。
- `render.New(Options{FFmpeg, Sources, Clock, NewTicker, Logger}) *Renderer`；实现 zones 两个端口；`Renderer.Close()` 等待资源回收。
- `Tool.TryReserve(n) (*Reservation, error)`：不等待，名额不够立即返回错误；Subsonic 单曲渲染用它，“服务器忙”时不排队。
- `Renderer.RenderTrack(ctx, zones.TrackRender{UserID, TrackID, Settings, Codec, BitRate, StartSeconds}) (io.ReadCloser, zones.StreamFormat, error)`：实现 `zones.SingleTrackRenderer`，见 §14。`render.HasProcessing(zones.ZoneSettings) bool` 判断设置里有没有任何处理（直发原文件的前提）。
- `TrackSource.Prepare(ctx, userID, trackID) (Track, error)`；Track 包含源格式、IsFloat、文件、时长、发行、首尾静音、曲目/专辑增益。`CueStartFrame/CueEndFrame` 以源 PCM 帧计，用于 CUE 截取，不是数据库的 CUE 75 Hz 索引。
- `playback.WithRenderDecoders(RenderDecoders)`、`Service.RenderFormats() []Format`、`Service.OpenForRender(ctx, trackID) (*RenderSource, error)`；RenderDecoders 只含 HasDecoder。
- `app.OpenRenderer(ctx, settings, logger) (*ffmpeg.Tool, error)`；`app.WithRenderer(tool)` 注入工具，由 app 组合 playback 和 catalog 公开合同。

## 3. 生命周期与数据合同

- 工具实例内所有编码/解码共享 `3 × GOMAXPROCS` 名额，原子获取最多等 5 秒；进程 Wait 后归还，Reservation.Close 归还未用名额。生产只装配一个工具。
- 子进程自成进程组，取消杀整组，WaitDelay 为 2 秒。解码起始与实际阻塞读取各 10 秒超时；环满背压不计入停滞。首次读取可仅有 1 字节，消费方必须累计完整 PCM 帧。stdout EOF 后另用注入计时器最多等待退出 10 秒，超时取消并回收进程；WaitDelay 不能单独约束仍在运行的进程。
- 每首 10 秒原始字节环，33% 或 EOF 就绪；按帧拆为 planar float64，再选择并施加电平化，清空区域后进入共享链。整数未改动样本使用 Exact/SourceBits，经 `Chain.Quantize` 决定逐位直通。
- 量子为来源段采样率/5，通常最多领先播放头 20 秒；编码器输入与 Body 的管道传递背压。处理速度不计预缓冲、领先限制和编码输出等待。
- 所有长流（`Delivery != "hls"`）共用编码字节下限，涵盖 FLAC、Opus、AAC 和 WAV；FLAC 仍保留默认编码帧长、压缩级别 5 与逐包冲刷。`waitToRender` 仅在领先达到 20 秒且“已编码但尚未播放”的字节达到 64 KiB 时等待；不足 64 KiB 的高压缩内容可以继续渲染到字节下限或真实 EOF，避免数字静音与客户端 32 KiB 读取互相等待。非 HLS 编码输出在写入交付管道之前原子累计；ffmpeg 使用现有输出协程，WAV 的流头和 PCM 直接写出也经过同一计数出口；`waitToRender` 把累计值按块采样到最新已提交 PCM 块的末帧，同帧合并，EOF 补采尾部输出。这是块级近似：异步滞后的输出归入后续采样块，可能较晚扣除，不解析编码帧。`Observe` 和现有派发时钟随播放头推进修剪检查点，仅保留已播累计基线和未播放检查点；回退回报不复活已删除历史。已交给浏览器但尚未播放的字节仍计入，不按 `Body.Read` 扣减。64 KiB 是继续渲染的字节下限，不是字节缓存硬上限；每次最多多放行一个现有量子。HLS 仍保持原来的 20 秒领先限制，不参与该字节计数与下限判断。不新增协程、定时器，不修改 PCM 或增加噪声/抖动，不为普通音乐统一缩短 FLAC 帧长。回归 `TestRenderSilentFLACStartsWithinRenderWindow` 验证无播放头推进时可读取至少 32 KiB、完整静音 PCM 长度与 MD5 不变；非静音 16/24 位沿用 `TestRenderSession`。
- Negotiate 按设备偏好过滤可产出的编码，再选期望档位，无匹配档位时降到另一档。`StreamFormat.MaxSampleRate/MaxBitDepth/MaxChannels` 随值携带设备上限，标记 `json:"-"`；不能用渲染器全局可变缓存存最近一次协商能力。
- Open 确定不可变的具体格式：采样率由 `src.Choose` 按策略及编码/设备上限确定，声道不超过能力（第一批 FLAC/Opus/AAC 使用最多八声道标准布局，WAV 保留能力上限）；透明整数源保持 16/24 位，其余按 24 位或设备上限；Opus 为 48 kHz，AAC 保留符合设备上限的 44.1/48 kHz 来源率，否则按 C2 兼容回退选择。变率由链 ② SRC 完成，降混由其后的链 ③ 矩阵节点完成；关闭时在 Tail 纯选择声道。
- Cursor.Next 只在会话协程调用，不能在 Open 同步调用。Observe、NextChanged、会话 Close 不等待 Cursor 或子进程回收，允许持 zones 锁调用；渲染器 Close 在区锁释放后等待。
- 首曲准备失败时，由异步流程发 track_failed、跳过失败条目；找到成功曲后用 format_boundary 交给接续会话，不能在 Open 返回后更改 Format。
- time、track_started、track_failed、stream_ended 和带分段的 signal 按流帧号到播放头才派发；格式边界、重建与处理速度立即派发。time 按 200 ms 网格补齐，回退不重发，播放头不超过已写编码器的帧数。初始条目不发 track_started；未完成渲染时 time 不派发已写区间的右端点，防止同帧换轨尚未登记。尾部 time 先于 stream_ended。
- 边界一经宣布不可撤销为同流拼接；NextChanged 重选只重复宣布接续流，无后继则要求重建，避免控制面残留旧 next_stream。分段路径由内部 `segment_signal` 按曲目起点登记，到播放头时转换为 `signal`。每次对外发完整路径快照，速度与削波变化不能覆盖 `quality`、`steps`。
- Events 容量 64，满则等待，取消可解除等待；自然 EOF 后仍保留播放头派发，编码错误则停止派发、Body 以错误结束。显式 Close 后 Body 为 EOF。

## 4. 校验与错误

| 条件 | 结果 |
| --- | --- |
| 来源不存在或非 present | not_found |
| 目录停用 | root_disabled |
| 非可渲染组合或缺少对应解码器 | unsupported_format |
| 安全打开失败、文件非普通文件或逃逸 | source_unavailable |
| 扫描大小/修改时间/容器不符，或 CUE 父路径/区间记录不完整 | source_changed |
| 解码启动失败、超时、空样本、非零退出 | decode_failed |
| 数据库/取消等非曲目错误 | transient，不冒充曲目失败 |
| 获取进程名额超时 | ErrBusy |
| 无可协商格式 | ErrNoStreamFormat |

`RenderError` 与 `SourceError` 提供 FailureReason/Unwrap；只暴露安全分类。ffmpeg 的 stderr 有界保存在 ProcessError.Stderr，普通日志不得输出它。WAV 要核对实际 PCM 子类型、有效位深、布局和解码器；扩展浮点 WAV 必须用 IsFloat 区分，不能只看扫描 Codec。

## 5. 正常、基准、失败示例

正常：两首同格式整数 FLAC 在关闭电平化时拼入一条 FLAC，量化不加抖动。基准：第二台设备协商 96 kHz/16 bit，不会改变第一台已协商的 192 kHz/24 bit 上限。失败：首曲被删除，通过事件跳过，不能在持区锁的 Open 中调用 Cursor 而死锁。

## 6. 必需测试

独立测试 agent 覆盖 design.md §11 与 design-delivery.md §2：16/24 位 PCM MD5、33% 起播、事件补格与自然/异常结束、定位、背压超时排除、协商矩阵、NextChanged 与格式边界、Close 并发。来源用合成文件与假 TrackSource，不需要数据库。

注入点：`render.Options.Clock/NewTicker` 控制播放头与派发；`ffmpeg.OpenWithOptions` 的 NewTimer 控制 5/10 秒等待；TrackSource 错误实现 FailureReason；假 Cursor 控制顺序。真实进程素材用固定 ffmpeg，安全打开与 app 数据读取另做最小数据库测试，不在 P-c 实现自查里启动数据库。

## 7. 错误与正确做法

错误：同步 Open → Cursor.Next；会话 Close 等待持区锁的 Cursor；拿读取 Body 的速度当播放头；以 source.BitDepth 为 0 推断所有源都是整数；只 Wait 不 Close 进程。

正确：会话协程取下一首，非阻塞取消与同步资源回收分开；Observe 驱动播放头；源整数/浮点分类与量化精度分开；在所有结束路径 Close 进程和源文件。生产 ffmpeg 不可用时保留 nil Renderer，不用测试假渲染器顶替。

## 8. 量化出口与信号监测（D-2 / P-e）

- 无损出口每块按 `Exact && 0 < SourceBits && SourceBits <= bits` 判定直通；其余走 TPDF。流尾冲刷同样量化，FLAC、WAV 与 HLS ALAC 共用字节出口，不再另写取整逻辑。
- 链 ① 使用 `settings.headroom` 装配；即使 0 dB，启用后也清除 `Exact`。电平化恰为 0 dB 时沿用 `leveling.Apply` 保留 `Exact` 的合同，不为实际直通的曲目虚报抖动。
- 信号按来源、电平化、共享链步骤（含 ② SRC、③ 降混及 Tail 声道选择）、抖动、编码的实际顺序计算。质量取最差档，降位深的抖动标兼容转换；交叉淡化窗口的临时抖动不展示。无损 HLS ALAC 编码与 FLAC/WAV 同属 `lossless`。SRC 接入后，Opus 固定 48 kHz 的实际转换也由唯一的 `sample_rate` 步骤表达，标兼容转换。
- 量化器始终返回钳位数；仅开启 `clip_indicator` 时登记块起点的内部 `clip`。有损出口仅在此开关开启时统计 `abs(sample) > 1`，仍把浮点交给编码器，不额外钳位。
- 派发器独占信号状态：播放头到达 `clip` 时亮起，独立的 250 ms 时钟复评，最后一次削波满 450 ms 后熄灭；关闭开关时省略 `clipping`。实时更新保留正在播放的曲目路径，不采用尚未听到的下一段路径。
- 处理速度沿用累计音频时长/处理墙钟时长，量化到 0.1，值改变且距上次上报至少 1 秒才更新；预缓冲、领先上限、编码器背压和事件队列等待均不计。速度通过派发器合入当前路径后发出。

## 9. G-2 换轨与淡化

实现与验收依据：gapless-crossfade 设计 §1–§6（本机归档 `.trellis/tasks/archive/2026-11/11-08-gapless-crossfade/design.md`）。策略在 `player`，不进入编码器、交付层或共享链。

- 预取时依次判断源格式边界、交叉淡化、`gapless`、`gap`。源格式不同比较扫描采样率、位深、声道数与样本类型；第一批布局按声道数默认值。格式边界立即发布，旧流读到曲尾，不发布 `stream_ended`。
- 曲尾用循环补足当前量子，覆盖极短曲目，不设任意换轨次数上限。下一首 33% 预缓冲或终态就绪；曲尾重新准备、进程名额和预缓冲共用最多 5 秒的可取消等待，通过 `Options.NewTicker(5*time.Second)` 注入，超时立即发布 `format_boundary{reason: "not_ready"}`。等待不计处理速度。
- 准备失败及空解码按曲尾帧号（不含之后已输出的间隔静音）登记 `track_failed`，通过 `Cursor.Next(失败条目)` 重取，连续五首停止并结束流。只有确认新曲目有 PCM 才清零失败计数，不能由仍在播放的旧曲目清零。
- 淡化只对不同发行、双方有效时长均大于窗口三倍且未过截断点的曲目生效。截断点向下对齐八帧，来源先电平化，再用 `dsp/fade.Mix` 跨量子混音，窗口 `Exact=false`；新分段和 `track_started: crossfade` 在窗口首帧登记。
- 到淡化截断点下一首未就绪时，复用曲尾机制进行最多 5 秒的可取消预缓冲等待（由 `Options.NewTicker` 注入，不计处理速度），就绪后照常淡化，超时则放弃本次淡化、旧曲目继续到真实结尾并走现有普通换轨逻辑（若下一首已跳过开头静音，真实曲尾从 0 重新准备，避免漏掉曲首）。
- `gapless=false` 且不淡化时插入半秒精确零，静音之后登记 `track_started: gap`。纯静音块保留 `Exact=true`、`SourceBits=1`，防止量化器把未知位深当作需要抖动。
- `NextChanged` 未预取时无事；预取未进入链时关闭旧来源并立即重取重判；已经宣布边界时只更新接续流；已编码但未播放的换轨要求 `rebuild_needed`。`NextChanged` 从原子快照锁存通知时的换轨状态，不因渲染协程处理前播放头推进而漏掉重建；仍不等待会话锁。编码结束后不能恢复追加 PCM；无后继的已宣布边界沿用重建语义。

测试由独立测试 agent 补充设计 §6 的逐位拼接、边界、条件表、五秒超时、间隔与队列变化。实现自查只运行 `go build ./...`、`go vet ./internal/playback/render/...`、固定 ffmpeg 下的 `go test ./internal/playback/render/... -count=1`，不把既有测试通过视作新增场景已经覆盖。


## 10. P-g CUE 虚拟分轨

依据：dsp-pipeline 的 prd.md P12、design.md §4.1 / §4.2 / §10.1、implement.md P-g。

- `catalog.TrackSource` 增加 `CueParentRelativePath *string`、`CueIndexFrames/CueEndFrames *int32`，沿用 `TrackAnalysisCandidate` 的来源字段与单位。扫描器直接保存 parser 的 75 Hz 索引，没有换成样本帧；大小、修改时间、编码与音频参数取自父音频。
- `cue_virtual` 只在渲染表放行已支持的父音频编码，并仍按解码器能力过滤，交付类型为 `derived`。旧直出表不变；未知父编码仍拒绝。信号路径 `source` 使用父音频的 `Codec`，不把 CUE 当作编码。
- 分析工作者与播放入口共用 `sourceAudioPath` 和 `openScannedSource`。渲染仍按来源 present → 目录启用 → 格式表 → 登记根路径校验 → 安全打开父文件 → 大小/微秒修改时间 → 容器的顺序核对；CUE 父路径缺失返回 `source_changed`，不尝试打开虚拟路径。分析保留自身的错误分类，不新增播放格式限制。
- 渲染来源边界把起、止索引**分别**换算为 `int64(index) * int64(sampleRate) / 75`，区间为 `[start,end)`。非整除采样率向下对齐到源样本边界；不得改为对持续时间取整后加到起点。比如 32 kHz 的索引 1、2 分别为样本 426、853，中间段长 427 帧；前轨终点与后轨起点始终相同。缺少起点、负起点、倒置区间或缺少采样率返回 `source_changed`；结束索引为 nil 则一直解到父音频 EOF。
- `render/decoder.go` 复用 `pcmRange`；CUE 使用输入侧 `-copyts -ss <coarseSeconds> -noaccurate_seek` 粗定位，保留实际解码块的源绝对时间戳。滤镜依次为 `asettb=1/<源采样率>`、`atrim=start_pts=<start>[:end_pts=<end>]`、`asetpts=PTS-STARTPTS`，不在解码器内重采样，变率交给共享链 ②。`start_pts/end_pts` 因时间基为一个源样本而直接使用绝对样本位置，不从粗定位落点重新计数；不使用 `-start_at_zero` 或在截取前重置 PTS。
- 粗定位为 `max(0, start / sampleRate - 1)` 整秒，即通常向前留 1–2 秒，靠近文件开头时取 0。此余量不是容器块长度的上限：FFmpeg 7.1.1 输入 seek 的最大时间戳就是请求落点，解复用器向前找可解码块，因此长块由容器索引自身处理。例如 APE extra-high 的 294912 样本块在 44.1 kHz 下约 6.69 秒，不必再人为预解码整张专辑或额外退回一个最大块。整数秒避免微秒换算触及精确切点；`-noaccurate_seek` 不让输入侧另做精确丢弃，真实起止统一由绝对 PTS 截取。没有从头解码的回退分支。
- CUE 内 seek 先把曲内秒数四舍五入为样本帧，加到 CUE 起点，再走同一粗定位和绝对样本截取路径。结束索引为 nil 时不设置 `end_pts`，读取父文件 EOF；普通曲目保持原输入侧 `-ss`。
- 相对 design.md §4.2 的差异：CUE 的输入侧 `-ss` 只负责提前到达附近，不承担样本精确定位；用绝对 PTS 截取替代按输出字节数截断，并让重采样器自然冲刷。取消此前从文件开头解码的实现，避免靠后分轨的预解码时间随整轨位置增长；现有 5 秒换轨等待与 10 秒读取超时不变。
- G-2 的源格式比较、同发行不淡化、整数精确量化直接复用，不增加 CUE 专用换轨路径。关闭处理且输出格式不变时，相邻无损整数轨的源样本连续，保持 `Exact`。
- 必需验收已由以下用例覆盖（2026-11-09，固定 ffmpeg）：
  - `TestRenderCUEAdjacentTracksBitExact`：临时合成 WavPack 44.1 kHz/16 bit、FLAC 32 kHz/24 bit 整轨；非零起点和靠后共享切点触发粗定位，后一轨无结束索引读到 EOF。关闭处理、仅开无缝，完整渲染并解码后的 PCM 长度与 MD5 等于整轨对应区间，同时核对无缝换轨事件的切点。
  - `TestRenderCUEOffsetTrackPositionAndSeek`：非零起点单轨及非整样本秒数的曲内定位，核对 PCM、曲内位置事件、实际时长与流尾、信号路径 `source` 的父音频编码。
  - `TestPostgreSQLRenderCUEFramesShareBoundary`：通过真实 `OpenForRender` 核对 32 kHz 下 75 Hz 索引 751、752 分别换算为 320426、320853 样本；前轨长 427 帧，与后轨共享边界，后轨结束帧保持 nil。渲染用例用假 `TrackSource`，仅此来源边界用例需要隔离数据库。
  - `TestRenderCUEMissingParentIsSourceChanged`：父路径为 nil 或空串均返回 `source_changed`，保留 `ErrSourceChanged` 错误链。父文件变更与逃逸继续复用已有通用测试，不重复增加 CUE 用例。

### P-g 粗定位的临时验证（2026-11-09）

- 固定 `ROOMUSIC_TEST_FFMPEG=/home/qlqq/.cache/roomusic/ffmpeg-11a44711684c/ffmpeg`（7.1.1）。WAV、FLAC、ALAC、AIFF、WavPack × 32/44.1/96 kHz × 16/24 bit 共 30 组，原近零切点及实际触发粗定位的非零切点均逐字节相等；同时核对相邻区间拼接、无结束帧到 EOF、非整样本秒数的曲内 seek。全部使用临时合成素材，未新增仓库测试。
- 性能素材为 70 分钟、44.1 kHz/16 bit 双声道的合成正弦加噪声 WAV，编码为 APE 3990、extra-high（4000），每压缩块 294912 样本。目标起点为第 60 分钟。新命令另外核对了该位置的相邻区间、曲内 seek 以及接近整轨结尾的无结束帧截取，均逐字节等于 WAV 对应区间。
- 测量口径为打开源文件至固定 ffmpeg 输出首个完整 32 KiB PCM 块，包含子进程启动，不包含 catalog 查询和进程名额等待。改前/改后交替各运行三次，不清除系统文件缓存；直接运行解码命令，不套生产 10 秒超时，以便测出旧命令的真实等待时间（生产旧路径会先超时）。预缓冲列表示读出 3.3 秒 PCM，而不是数据库/API 端到端耗时。

| 命令 | 首块 PCM 三次耗时（秒） | 首块中位数（秒） | 3.3 秒 PCM 中位数（秒） |
| --- | --- | --- | --- |
| 改前：从头解码，`start_sample/end_sample` | 28.860 / 28.522 / 29.043 | 28.860 | 28.886 |
| 改后：粗定位、绝对 PTS 截取 | 0.03145 / 0.03166 / 0.02941 | 0.03145 | 0.05665 |

性能测量输出的 PCM 同时与原 WAV 核对；这组数字只代表本机与该合成 APE，不承诺所有容器或设备的延迟上限。新增 CUE 渲染回归见本节验收用例；以上性能测量不属于仓库自动化测试。

## 11. 配置、启动与派生退役（P-d）

- `ROOMUSIC_FFMPEG_PATH`：ffmpeg 的绝对路径，空时在 `PATH` 中查找，相对路径使配置加载失败。项目不分发 ffmpeg；推荐 `scripts/ffmpeg-pinned.sh` 取出按摘要固定的静态 ffmpeg 7.1.1
  （缓存在 `${XDG_CACHE_HOME:-$HOME/.cache}/roomusic/ffmpeg-<摘要前 12 位>/ffmpeg` 并打印路径），测试（`ROOMUSIC_TEST_FFMPEG`）、CI 与推荐部署用同一个构建；升级须同步脚本里的摘要并重新核对素材与测试。
- `app.OpenRenderer` 在 `app.New` 之前调用 `ffmpeg.Open`（§2）。失败记一条 `playback.render.unavailable{reason}`（`unsupported_host|not_found|version_failed|soxr_failed|selftest_failed`，不含路径与 stderr），
  应用照常启动：格式表为空，起播类命令得 zones 的 `503 renderer_unavailable`。成功记 `playback.render.ready{ffmpeg_version, encoders, soxr}`。
- 可渲染格式表（`playback.RenderFormats`）= 直出六项 + `m4a/alac`、`ape_apev2/ape`、`wavpack_apev2/wavpack`、`wavpack_apev2/wavpack_hybrid`、`aiff_id3/aiff`、浮点 WAV、`wav_extensible` + `cue_virtual` 的各父编码；
  每项只在 ffmpeg 解码器清单里有对应解码器时发布。对外形状见[播放格式表与旧直出接口合同](./playback-contracts.md) §0。
- 派生退役：`playback/derivation`、预检 202 与 `derivation_*` 错误码已删除；`ROOMUSIC_MEDIA_CACHE_MAX_MIB` 不再读取（仍设置时忽略）。
  `app.RemoveLegacyMediaCache` 在启动早期删除 `<ROOMUSIC_DATA_DIR>/media-cache`：目录不存在不操作；删除前要求它在数据目录内且与所有已登记的音乐根互不包含，否则记 `platform.config.invalid` 并退出；
  删除后记 `playback.derivation.cache_removed{bytes}`（只计普通文件，不跟随符号链接）。


## 12. SRC 后端接入（2026-11-09）

- `renderPlan` 保存 `src.Plan` 与滤波器，不生成核；`sourcePCM` 使用源采样率、源声道与源布局，`outputPCM` 与交付格式同率同声道。需要 SRC 的计划在会话 `run` 开头调用 `buildChain` 生成核，不能在 zones 控制锁内生成最小相位核。
- 顺序为 Headroom → `Spec.Stages` 中的 `chain.Wrap(src.New(...), in, out, step, true)` → 后续用户节点 → 量化。无变率不插节点；DSD 保留策略显式按 `none` 重新规划。输入提交、事件映射及 Drain 沿用骨架两套帧域，不再次补偿延迟。
- 有损交付覆盖用户目标：Opus 固定 48000，AAC/HLS-AAC 保留符合设备上限的 44100/48000 来源率，否则以 `none` 策略按 C2 兼容回退选择，Compatibility 直接使用 Choose 结果；低于 44100 无合法转换目标，Negotiate 阶段就排除该 AAC 能力，不改 Open 错误映射。编码器仅接收最终 PCM，不设 aresample；输出 `-ar` 与输入率相同。解码保持源声道，不设置 `-ac`，只保留 CUE 的绝对 PTS 截取。
- `sample_rate.params = {from_rate:int,to_rate:int,filter:string}`；用户转换为 `enhanced/compat=false`，兼容回退或有损约束转换为 `high/compat=true`；旧 `convert` 不再生成。无转换保持既有 MD5；有损接入验证输出格式、唯一 SRC 步骤、实际编码流采样率和事件时长，不读取 `/proc`。


## 13. 降混后端接入（2026-11-09）

- SRC 后插入 `chain.Wrap(downmix.New(matrix), in, out, step, true)`。矩阵清 Exact；用户节点接续其格式。
- 关闭、mono 设备或未知布局需缩减时，Tail 选择前 N 声道，保留 Exact/SourceBits。已知掩码取低位，未知为 0，mono 用 `0x4`。
- 解码删除 `-ac`；编码声明布局，多声道 WAV 写扩展头掩码。
- 信号 params 见[播放区协议 §7](./playback-zone-signal-contracts.md#7-信号路径与-headroom)；未知布局显示声道数。
- 设置及验证见[合同 §9](./zones-data-contracts.md#9-降混设置文档0046)。

错误：ffmpeg 与链重复混合。正确：仅矩阵或 Tail 缩减，交付格式等于链输出。

## 14. 单曲渲染（Subsonic `stream`，2026-11-25）

- **共用路径**：会话与单曲共用 `prepareSource`、`validateTrack`、`Negotiate`、`concreteFormat`、`prepareTrackPipeline`（装载卷积、构链、预留名额、启动编码与解码）和 `pcmOutput.block`（处理、量化、编码）。会话仍由自己的循环负责输入提交边界、就绪通知、计时、事件和播放头控速，行为与时序不变。
- **单曲**：没有 Cursor、接续、交叉渐变和播放头，不派发事件；直接读同一个解码器，处理带 EOF 的最后一块和处理链尾帧，等编码器结束。背压只来自 HTTP 写出，不按播放进度控速。
- **名额**：装载卷积前先 `TryReserve`；PCM 源的解码与编码一起预留，DSD 只占编码名额。拿不到时返回错误，由 Subsonic 层报 0“服务器忙”。
- **起点**：`StartSeconds` 换成源帧号加到 CUE 起点上，交给解码器起点。
- **格式**：FLAC 保留源采样率与位深；Opus 固定 48 kHz，默认 192 kbps；MP3、AAC 取 44.1 或 48 kHz，默认 256 kbps；给了 `BitRate` 用它。启动时没有 libmp3lame 时 MP3 请求改用 Opus，返回的 `StreamFormat.MimeType` 如实标明。
- **回收**：`Close` 或请求上下文取消都会解除管道阻塞并结束解码与编码进程。
