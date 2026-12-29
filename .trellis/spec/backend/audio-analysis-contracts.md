# 后台音频分析合同

2026-11-08 起（迁移 0033）。后端用 ffmpeg 在后台逐首慢速分析资料库里的曲目，得到 EBU R128 积分响度、响度范围、真峰值、采样峰值、波形与首尾静音点，
供前端的音量均衡（按 Roon）、交叉渐变与波形进度条使用。设计与取舍见任务设计（本机归档 `.trellis/tasks/archive/2026-11/11-08-player-overview-analysis/design.md`），
前端用法见[播放与个人状态](../frontend/playback-and-personal-state.md)。

## 1. 包与依赖方向

| 包 | 职责 |
| --- | --- |
| `playback/analysis` | 叶子包：定位并自检 ffmpeg、跑一首的分析、由 PCM 算波形与首尾点；不读数据库、不导入任何内部包、不用 `net/http`。常量 `Version`（分析器版本，当前 2）、`TargetLUFS = −14`、`PeakMarginDB = 0.5` |
| `catalog`（`track_analysis.go`） | 拥有表 `track_analyses`：`ListAnalysisCandidates`、`SaveTrackAnalysis`、`LoadTrackAnalysis`（含增益计算）、`AnalysisProgress`；读 `library_roots.status` 判断目录启用（与 `governance/claim_read.go` 同一先例） |
| `catalog`（`track_embedding.go`） | 拥有表 `track_embeddings`，经 `SaveTrackEmbedding` 写入。候选与进度在 `track_analysis.go` 中统一查询 |
| `playback/sonic` | 纯 Go 梅尔特征、切片、向量平均、声音标签键与半精度编解码，供后端和独立命令共用 |
| `playback`（`analysis_worker.go`） | `AnalysisWorker` 调度循环、安全打开源文件、`AnalysisProgressProvider`；消费 catalog、library 公开合同与 `playback/analysis` |
| `catalog/httpapi` | `GET /api/v1/tracks/{id}/analysis`；**不导入** `playback/analysis`，分析器版本由 `app` 经 `catalogapi.WithAnalysisVersion(analysis.Version)` 注入 |
| `playback/httpapi` | `GET /api/v1/audio-analysis/progress`（`Options.AnalysisProgress`） |
| `app` | `OpenAnalysis` 探测、`WithAnalysis` 装配、启动 goroutine、`WaitForAnalysis`；“扫描是否在运行”端口由 `library.Service.ActiveScan` 装配 |

依赖规则由 `internal/app/dependency_rules_test.go` 守住：`playback/analysis` 无内部依赖，`playback` 允许导入它。

## 2. 表与“待分析”判定

`track_analyses`：主键 `track_id`（外键 `tracks`，级联删除），每首一行，**不存 pending 行**。列：`analyzer_version`；输入快照
`content_fingerprint`、`source_size`、`source_modified_at`、`cue_index_frames`、`cue_end_frames`；`status`（`done`/`failed`）；
`integrated_lufs`、`true_peak_dbtp`（`REAL`，可空）；0036 增加 `loudness_range_lu`（`REAL`，可空，非负）与 `sample_peak_dbfs`（`REAL`，可空）；`duration_ms`、`leading_silence_ms`（开头静音结束点）、`trailing_silence_ms`（结尾静音开始点，自曲目开头计）；
`waveform`（`BYTEA`，1–1000 字节）；`failure_category`（`source_unavailable|source_changed|ffmpeg_exit|parse|timeout`）；`attempts`；`analyzed_at`。
约束：`done` 必有波形与时长、无失败类别；`failed` 必有失败类别、无波形。0033 的 down 迁移只删表。

五项快照与 `tracks` 当前值逐项相同（`IS NOT DISTINCT FROM`）是共同前提，区分两种口径：

- **可用结果**：快照相同且 `status='done'`，不限制分析器版本。用于分析接口、专辑增益和显示时长；已有 v1 成功结果在重算前仍返回 `done`，两个新字段为 null。
- **当前版本结果**：快照相同且 `analyzer_version` 等于当前版本（2），包含成功与失败。用于候选判定及进度计数；旧版本失败返回 `pending`，由新版本重试。
- 新曲目没有行；内容、大小、修改时间或 CUE 区间变化让旧行不可用，读取返回 `pending`。升级只让结果不再属于当前版本，不让成功结果立即失效；不删除旧行。
- [写入文件标签与恢复](./tag-writeback-contracts.md)核对副本音频指纹不变后，必须在发布事务内将原五项快照均匹配的 `track_analyses`、`track_embeddings` 和 `track_acoustic_fingerprints` 随曲目更新大小和修改时间。已有结果不得仅因标签变化重算，旧快照不匹配的行不得改基。
- 改名或移动（按指纹重绑定，曲目 ID 不变）结果继续可用；CUE 虚拟轨的指纹、大小、修改时间是父文件的，靠起止帧区分各轨。
- 候选共同前提是 `tracks.source_status='present'`、目录 `active`、扫描记录有大小与修改时间。响度缺项指没有当前版本结果，或当前版本结果为可重试的失败。
- 两项共用重试判定。快照和版本或模型匹配的失败，须同时满足 `attempts < 3` 且 `analyzed_at < NOW() - INTERVAL '24 hours'` 才可重试。
- 写入是 UPSERT；同一快照与版本再次失败 `attempts + 1`，否则重置为 1。快照取自选中那一刻，分析期间曲目被改写则写入的行与当前值不符，下一轮自然重排，不加锁。

### 声音向量与标签表（0171、0173）

| 列 | 约束与含义 |
| --- | --- |
| `track_id` | 主键，引用 `tracks(id)`，级联删除 |
| `model` | 当前为 `discogs-effnet-bsdynamic-1`（`sonic.Model`）。模型变更后旧行失去当前结果资格 |
| `content_fingerprint`、`source_size`、`source_modified_at`、`cue_index_frames`、`cue_end_frames` | 五项输入快照，与曲目逐项按 `IS NOT DISTINCT FROM` 匹配 |
| `status`、`embedding` | `done` 行必须有 1280 个小端 IEEE 754 binary16（float16），共 2560 字节的 `BYTEA`，且失败类别为空。 `failed` 行的向量为空且须有失败类别 |
| `tags_version`、`tags` | 0173 新增可空 `SMALLINT` 与 `BYTEA`。当前 `sonic.TagsVersion=1`，键与顺序由 `sonic.TagKeys()` 定义。`done` 且版本非空时须有 505 个小端 binary16 分数（1010 字节），`failed` 的标签数据为空 |
| `failure_category` | 表允许 `source_unavailable`、`source_changed`、`ffmpeg_exit`、`parse`、`timeout`、`embed_exit`、`embed_output`。向量执行器用 `embed_exit` 标记推理程序启动或退出失败，用 `embed_output` 标记输出长度不符、非有限分数或标签概率超出 `[0,1]` |
| `attempts`、`analyzed_at` | 次数为正，初始为 1，UPSERT 时更新时间。同快照同模型连续失败累加，其余写入重置为 1 |

启用声音分析时，无匹配快照与当前模型的行、成功行的标签版本缺失或过期、或存在可重试失败，均为待分析。响度与声音分析分别写表，声音向量和标签同一行更新。升级后，旧标签版本的成功行仍提供向量，直到被新结果替换。若重分析失败并写入 `failed`，该曲目暂时失去向量，后续按同模型与快照的重试规则处理。0173 下行删除标签列与约束，保留向量表，0171 下行删除整表。相似和标签读取见[声音相似曲目合同](./sonic-similarity-contracts.md)。

### 显示时长视图（0036）

`track_display_durations(track_id, duration_seconds)` 由 `tracks` 左联 `track_analyses`。扫描时长为 S，解码时长 D = `duration_ms / 1000.0`；
只有可用结果且 `duration_ms > 0` 时，S 未知（NULL、≤ 0、NaN、无穷）或 `ABS(D-S) > max(1 秒, 1% × D)` 才取 D，否则保持 S。
阈值只在 SQL 函数 `catalog_scanned_duration_seconds` 定义（0198），视图与读取版本触发器都调用它；读取代码不重复判断，不写回扫描拥有的 `tracks.duration_seconds`。相差恰好阈值时保留扫描时长。
函数参数全用标量、不设 `STRICT`、函数体是单个表达式，规划器才能展开它；改动后用 `EXPLAIN VERBOSE` 确认视图里没有函数调用。0123 起该视图名为 `track_scanned_durations`，`track_display_durations` 在它之上按字段层覆盖。
CUE 的分析时长本来就是 `-ss/-t` 解码的片段时长，末轨解码到父文件结尾，逐轨使用同一规则。

发行详情、批量曲目摘要、个人曲目事实、版本总时长、曲目集合统计和 `LoadTrackDuration` 均联此视图，只换时长来源，JSON 形状不变。
播放器进度和拖动仍用浏览器 `audio.duration`；无 Xing 头的 VBR MP3 可能与列表不同，不做前端时间轴换算。
0036 只加两个可空列和视图，不改写数据；down 先删视图再删两列，0033 的 down 才删整表。

### 读取版本 `merge`（0198）

合并巡检、整理队列投影、整理分类、收件箱与播放区队列曲目摘要（`zones/summaries.go`）的缓存以 `catalog_read_versions.merge_inputs` 为键，它们只经上面两个视图读取分析结果。`track_analyses` 的插入、更新只在本语句让某首曲目的扫描时长改变时推进 `merge`：更新按曲目比较前后两行，插入与“没有分析结果”比较，不看字段层。删除、清空照常推进，标签改基不推进。
以 `merge` 为键的读取要用到响度、波形等其他列时，先把那些列加进触发器函数 `catalog_queue_analysis_read_change` 的比较，否则缓存不会失效。

## 3. 工作者

- 一个派发协程加 16 个执行协程，派发按当前有效首数 N（见[运行时设置](#运行时设置)）限制在途曲目数；调大立即多派，调小时在途曲目做完、不再补位。每个执行协程一次一首，同一曲目不会同时分析两次；两首之间没有固定休息（2026-12-09 起）。
- 响度和声音独立选取。响度 `library` 分析全库，`playback` 只分析播放队列与显式优先曲目，`off` 不派新响度任务。换挡允许在途曲目做完，已有结果继续用于均衡、静音跳过、波形和 Subsonic 增益。
- 声音开启时优先候选带 `Model`，未暂停时全库候选也带。响度挡位、声音开关或暂停变化时递增 `modeVersion`，唤醒派发并清空缓存候选页、`exhausted` 和重试期限。仅换响度挡位不取消向量任务，也不唤醒每日推荐。
- 每首的向量分析用可单独取消的子上下文登记。暂停时取消非优先来源的在途向量分析，关闭开关时取消全部；被取消的不写库、不记失败、不进数据库退避，之后重新挑到。开始向量分析前再核对一次开关与暂停。
- 优先曲目：每派一首之前，经 app 注入的 `upcoming func() []string`（`zones.(*Service).UpcomingTrackIDs(10)`）取所有正在播放的播放区的当前曲目及其后最多 9 首
  （顺序取后续、循环全部回绕不重复、单曲循环只取当前、随机按 `Bag` 顺序；跨区去重），其中仍待分析的按队列顺序先派。`playback` 不导入 `zones`。
- 显式优先队列由 `AnalysisWorker.Prioritize(trackIDs ...string)` 接收相似查询的起点，位于播放队列优先级之后、全库之前。内存中忽略空 ID、按加入次序去重，最多保留 50 首，满时移除最早加入项。新请求唤醒派发，分析完成或显式查询判定已无候选时移除对应 ID。
- `ListAnalysisCandidates(ctx, version, limit, filter)` 与 `NextAnalysisRetry(ctx, version, filter)` 共用 `AnalysisCandidateFilter`。仅 `Loudness=true` 时选响度缺项并计算响度重试，`Model` 非空时按模型和 `TagsVersion` 选声音缺项。全库两项都不派时直接 `idle`，不查扫描状态或全库候选。
- `Only` 按传入顺序取候选，`Exclude` 排除在途曲目。全库先派两项都缺的，再按有无可用响度（无者优先）、是否 CUE 虚拟轨（非 CUE 优先）、`release_id, disc_number, position, id` 排序。
- 全库候选每次取一页 2000 首（`backgroundPageSize`），取一页要整体读曲目与两张分析表。先后次序在一次取页的快照内成立。分析器版本、分析设置（`modeVersion`）或扫描标记（`ChangedScanTimeSQL`）变化、扫描进行中都丢弃余下的页；手里有页时扫描标记每分钟最多读一次，页用完时必读。
- `ListAnalysisCandidates`、`NextAnalysisRetry` 与 `AnalysisProgress` 经覆盖索引 `track_analyses_state_idx`、`track_embeddings_state_idx`（0198）读分析状态，不读带波形、标签的主表；剩余时间估算也用后者。各索引的列要与这三条查询从该表读到的列保持一致，多读一列就会退回整表扫描。
- 两个索引的键都只用 `analyzed_at`，其余列放 `INCLUDE`：它与主表写入顺序一致，分析进行中回主表核对可见性时是顺序读。换成 `track_id`，或键多于一列（如 `(model, analyzed_at)`，规划器会低估顺序一致性），分析进行中就会放弃索引。按 240 万行推算，向量表的索引约 470 MB，建索引约 25–70 秒。
- 每次派发全库曲目前，页首不超过工作位数的一批用 `Only` 按主键复核，派发复核读到的快照。已分析或已缺失的从页里去掉，不派发、不记失败、不进入退避。
- 每次只执行本首所缺的分析。两项均缺时先做响度，再重新安全打开来源做向量。两项共用 CUE 起止定位、DSD 解码路径和同一个并发槽位。
- 派发前查“扫描在运行”：在运行时只派优先曲目，没有优先曲目进入 `waiting_for_scan`，每 30 秒再查（正在跑的让它跑完）。
- 没有候选进入 `idle`，等 1 分钟再查（新扫描的曲目最迟 1 分钟后开始）；任一首分析完成会提前唤醒派发。数据库或读取扫描状态失败：记日志，派发暂停 1 分钟，已在跑的各自跑完。
- 单首失败写入 `failed` 行，不阻塞后续曲目；准备来源时遇到数据库错误不写行，同上暂停 1 分钟。
- 状态：任一分析协程在跑为 `running`，否则按派发最近一次等待原因为 `waiting_for_scan` 或 `idle`。
- 安全打开：读登记目录，未启用或不存在记 `source_unavailable`；`library.ValidatePath` 核对路径仍符合曲库登记规则；`os.OpenRoot` + `O_RDONLY|O_NONBLOCK`，必须是普通文件；
  大小与修改时间（截到微秒）等于扫描记录，否则 `source_changed`。CUE 虚拟轨打开 `cue_parent_relative_path`。不重算指纹；普通 DSD 与 CUE 父音频从安全句柄嗅探并复用内置转换，具体见 [DSD 合同](./dsd-contracts.md)。
- 进程：自成进程组（取消时 SIGKILL 整组，`WaitDelay` 2 秒），环境只给 `LC_ALL=C`；启动后 `setpriority` nice 19，Linux 上 `ioprio_set` 空闲 IO 类（失败忽略）；单首超时 10 分钟（`timeout`）。
- 生命周期：父 context 是应用生命周期；`main` 在 HTTP 停止、扫描结束之后 `WaitForAnalysis`，取消即杀进程组。

| 事件 | 字段与时机 |
| --- | --- |
| `playback.analysis.ready`、`playback.analysis.unavailable` | 响度启动检查，分别带 `ffmpeg_version` 或 `reason`（`disabled`、`not_found`、`version_failed`、`selftest_failed`、`unsupported_platform`） |
| `playback.sonic.unavailable` | 向量关闭、工作者不可用或自检失败时记一条，`reason` 为 `disabled`、`worker_unavailable`、分析失败类别或 `selftest_failed` |
| `playback.analysis.failed`、`playback.sonic.failed` | 单首响度或向量失败行写入后，带 `track_id`、`category` |
| `playback.analysis.progress` | 每处理 1000 首且进度读取成功时记录响度单项 `analyzed`、`total` 和 `sonic_analyzed`、`sonic_failed`、`sonic_total` |
| `playback.analysis.scan_state_failed`、`playback.analysis.catalog_failed`、`playback.analysis.save_failed` | 扫描状态、目录读取或写入失败，派发进入数据库退避。有涉及的曲目时，单首读写事件带 `track_id` |
| `playback.analysis.shutdown_timeout` | 关闭等待超时 |

## 4. ffmpeg 命令与自检

```text
ffmpeg -nostdin -hide_banner -nostats -loglevel info -threads 1 -protocol_whitelist file,pipe
       [-ss <index/75> [-t <(end-index)/75>]]          # 仅 CUE 虚拟轨；最后一轨没有 -t
       -i file:/dev/fd/3                               # 源句柄作为 fd 3；自检用 pipe:0
       -filter_complex "[0:a:0]asplit=2[l][w];[l]ebur128=peak=sample+true:framelog=quiet,anullsink;[w]aresample=8000,aformat=sample_fmts=s16:channel_layouts=mono[pcm]"
       -map "[pcm]" -f s16le pipe:1
```

- stdout 的 8 kHz 单声道 PCM 按 10 ms（80 个样本）取窗口峰值。波形分 `min(1000, 窗口数)` 段，每段取最大值，量化为 `round(峰值/32768×255)`。
  第一个与最后一个峰值大于 33（约 −60 dBFS）的窗口给出 `leading_silence_ms = 序号×10`、`trailing_silence_ms = (序号+1)×10`，全静音两者为 NULL；`duration_ms = 窗口数×10`。
- stderr 保留 64 KiB 尾部；同一次调用解析 `Integrated loudness: I: … LUFS`、`Loudness range: LRA: … LU`、`Sample peak: Peak: … dBFS` 和 `True peak: Peak: … dBFS`。
  真峰值和采样峰值分别匹配各自段落，不混用。积分响度 `-inf` 或 I ≤ −70 时 I 和 LRA 均为 NULL；峰值 `-inf` 记 NULL。
  缺少 LRA 或采样峰值段时对应字段为 NULL，不算失败；缺少积分响度或真峰值摘要、或没有 PCM 时记 `parse`。不增加解码遍数。
- 开关：`ROOMUSIC_AUDIO_ANALYSIS` 为 `on`（默认）/`off`，其他值配置加载失败；ffmpeg 路径复用 `ROOMUSIC_FFMPEG_PATH`（空则查 `PATH`）。
- `app.OpenAnalysis`：关闭时记 `unavailable reason=disabled`；否则定位、`-version`（5 秒）、自检（30 秒）：经 stdin 喂内存生成的 WAV（0.5 秒静音 + 1 秒 1 kHz −20 dBFS 正弦），
  要求 I 在 −23.3 ± 1.5 LUFS、开头静音 500 ± 30 ms，且能解析 LRA（不判数值）。任一步失败只记一条 `unavailable` 并不启动工作者，应用照常运行。

### 声音向量执行与启动检查

`ROOMUSIC_SONIC_ANALYSIS` 默认 `on`，可设为 `off`；`on` 时无论管理员开关如何，启动都做一次声音自检，用来区分 `disabled` 与 `unavailable`。 `ROOMUSIC_EMBED_PATH` 指向接受下表标准输入和输出约定的可执行入口，后端无参调用，默认 `/usr/local/bin/roomusic-embed`。配置校验和部署传值见[部署环境合同](./deployment-environment-contracts.md)。
响度执行器和数据库都可用时，`app.openSonicAnalysis` 才执行声音自检。自检限时 30 秒，以 ffmpeg 生成 1 秒 440 Hz 正弦走实际管道，检查退出结果、7140 字节输出、浮点值有限性和标签分数范围。声音分析关闭或自检失败时，已可用的响度端继续运行。

| 环节 | 合同 |
| --- | --- |
| `backend/internal/playback/analysis/sonic.go` | 每首启动 ffmpeg 和推理程序。ffmpeg 选首条音轨，输出 16 kHz 单声道 `f32le` 到推理程序的标准输入。复用 §3 的进程组、低优先级与单首限时 |
| `backend/cmd/roomusic-embed` | 原始命令 `roomusic-embed --model <path> --heads <directory>` 接收上述小端 float32 PCM。以 `-tags onnxruntime` 和 cgo 构建，`--version` 输出 ONNX Runtime 版本、主模型和分类头的 SHA-256 |
| 梅尔特征 | `sonic/mel.go` 使用 512 样本 Hann 窗、256 样本帧移、96 个 Slaney 梅尔带及 `log10(1 + 10000·x)`。首帧以样本 0 为中心，边缘补零，残缺的 float32 样本报错 |
| 切片与推理 | `sonic/patch.go` 每片 128 帧，步长 62。整首不足一片时补零到一片（含空输入），已有完整切片时丢弃残尾。ONNX Runtime 1.32.0 单线程逐片推理，张量 `melspectrogram` 形状为 `[1,128,96]`，`embeddings` 形状为 `[1,1280]` |
| 输出 | 各片向量及标签分数逐维取算术平均。stdout 依次为 1280 个向量值和 505 个标签分数，均为小端 float32，共 7140 字节。标签版本 1 依次为 EffNet `activations` 的 400 个流派、配套分类头的 9 个二分类正类（含 `instrumental`、`danceability`）、56 个情绪主题、40 个乐器。命令失败退出 1 并在 stderr 写一行。后端校验后编码为小端 binary16，按最近偶数舍入 |
| 生产镜像 | `deploy/production/Dockerfile` 按摘要从 GHCR 模型镜像 `ghcr.io/qlqqs/roomusic-models` 复制主模型与 11 个分类头。模型镜像由 `deploy/models/Dockerfile` 按 Essentia 官方校验和构建、`models.yml` 手动发布，换模型时改它并更新生产 Dockerfile 的摘要；发版与 CI 不访问 Essentia 官网。包装脚本经架构对应的 glibc 加载器设置 `--library-path`，补上默认 `--model` 与 `--heads` 并转交参数。amd64、arm64 均用此入口。模型镜像里的目录被 `ADD --chmod=0644` 带成 0644，embed 阶段复制后统一为目录 0755、文件 0644，非 root 的 `PUID:PGID` 才进得了 `heads/`。构建时在 `USER 1000:1000` 之后以 5 秒 440 Hz 正弦检查输出，按运行身份验证 |

标签供每日推荐与管家选曲使用，曲库流派及公开曲目摘要维持各自的字段合同。

## 5. 增益公式（按 Roon）

- 曲目：`track_gain = min(−14 − I, −0.5 − TP)`，用存储精度计算后保留一位小数；可为正（提升安静曲目），提升会让真峰值超过 −0.5 dBTP 时减到正好不超过。
  I 或 TP 为 NULL 时 `track_gain_db` 为 null（前端按“响度未知”处理）。不用压限器或软削波。
- 留 0.5 dB：ebur128 的 4 倍过采样真峰值对接近奈奎斯特频率的内容可能低估约 0.5 dB，有损解码与浏览器重采样也会让样本间峰值略高于测量值。
- 专辑（同一 `release_id` 的 present 曲目）：每首必须有可用结果，或当前版本的不再重试失败，否则 `album` 是 null；**不再重试的失败与近乎静音的曲目跳过，不阻塞专辑增益**。
  `L_album = 10·log10(Σ dᵢ·10^(Iᵢ/10) / Σ dᵢ)`（dᵢ = `duration_ms`），`peak_album = max(TPᵢ)`，`album_gain = min(−14 − L_album, −0.5 − peak_album)`；
  没有一首可计入时为 null。增益在读取时计算、不落库，调整目标常量不必升分析器版本。

## 6. 接口

通则：先 `Guard.Authenticate`（401 `unauthorized`）；JSON `Cache-Control: no-store`，不加 ETag，前端由 Query 缓存；错误信封沿用平台合同。

**`GET /api/v1/tracks/{id}/analysis`**（所有登录用户）：400 `invalid_id`（非 UUID）→ 404 `not_found`（不存在或非 present）→ 503 `database_unavailable` → 200。

```json
{ "track_id": "…", "status": "done",
  "analysis": { "integrated_lufs": -21.8, "loudness_range_lu": 6.3, "true_peak_dbtp": -21.1, "sample_peak_dbfs": -21.3, "track_gain_db": 7.8, "duration_ms": 3000,
                "leading_silence_ms": 0, "trailing_silence_ms": 3000, "waveform": { "points": 300, "peaks": "<base64>" } },
  "album": { "release_id": "…", "gain_db": 7.8, "peak_dbtp": -21.1 } }
```

| `status` | 含义 | `analysis` / `album` |
| --- | --- | --- |
| `done` | 快照相同的任意版本成功结果 | 对象；LUFS、响度范围、两种峰值、增益、首尾点可为 null；`album` 按第 5 节可为 null |
| `pending` | 没有行、快照不符、旧版本失败，或当前版本失败后仍可重试 | 都是 null |
| `failed` | 当前版本暂不符合重试判定（已到 3 次，或仍在 24 小时冷却内） | 都是 null；不暴露失败类别 |

响度范围（LU）和分贝值一位小数；`waveform.peaks` 是标准 base64，解码长度等于 `points`（1–1000）。

**`GET /api/v1/audio-analysis/progress`**（所有登录用户）返回 200 和 `{total, analyzed, failed, state, sonic: {total, analyzed, failed, state, remaining_seconds}}`，查询失败返回 503 `database_unavailable`。由 `backend/internal/playback/analysis_worker.go` 的 `LoadProgress` 提供，两个口径用同一次目录查询。计数经进程内共享的 `catalog.AnalysisProgressCache`：参数相同时 2 分钟内复用上次的全库聚合，并发读取等同一次查询；状态（`state`、`sonic.state`）每次按当前设置计算，所以“相似曲目”等入口的显示判定不滞后，只有计数最多滞后 2 分钟。分析工作者的进度日志与接口共用工作者持有的同一份缓存。

| 字段 | 统计口径 |
| --- | --- |
| 两层 `total` | 同一批曲目，须 present、目录 active、有扫描大小与修改时间 |
| 顶层，`library` | 声音关闭或不可用时只计响度。声音开启（含暂停）时两项均完成才计 `analyzed`，两项都已结束且至少一项终态失败才计 `failed` |
| 顶层，`playback` 或 `off` | 声音开启时取 `sonic` 单项计数与状态（含 `paused`）。声音关闭或不可用时保留响度单项计数，`state=off` |
| 顶层，部署不可用 | 按响度单项计数，`state=unavailable`，优先于挡位判断 |
| `sonic.analyzed`、`sonic.failed` | 声音分析的单项完成与失败计数。当前模型的成功行须同时有当前 `tags_version` 才计完成。失败按当前模型和失败重试判定计数。功能不可用时仍返回已存结果对应的计数 |
| `library` 顶层 `state` | 工作者状态 `running`、`waiting_for_scan`、`idle`。声音暂停、没有分析在运行、响度已全部结束而向量仍有剩余时为 `paused` |
| `sonic.state` | 声音开启时取工作者状态，暂停且没有优先曲目在做向量分析时为 `paused`。声音关闭或不可用时为 `unavailable` |
| `sonic.remaining_seconds` | 预计剩余整数秒。声音分析为 `running` 时，统计当前模型最近 60 分钟写入的成功与失败行（索引 `track_embeddings_state_idx`）。至少 10 行时，用剩余曲目数乘以最早一行距今的秒数，除以行数，向上取整。其他情况返回 `null` |

`LoadQueueProgress` 另返响度单项计数。部署不可用时为 `unavailable`，`library` 取工作者状态，其他挡位为 `off`。后台页将 `off` 映射为 `disabled`，按同一份设置中的 `playback`、`off` 分别给出 `loudness_playback`、`loudness_off`。

完成和失败都要求快照相同且版本／模型为当前值。每项的计数意义上的终态失败是 `failed` 且当前不可重试，包含已达 3 次和仍在 24 小时冷却期的失败。冷却结束后，未达 3 次的行重回待办口径。

### 运行时设置

2026-12-11 起，声音分析开关、暂停与同时分析首数存单行表 `audio_analysis_settings`（迁移 0182：`sonic_enabled` 默认 false，迁移时曲库已有曲目置 true；`sonic_paused` 默认 false；`workers` 可空，1–16）。
迁移 0188 增加 `loudness_mode TEXT NOT NULL DEFAULT 'library'`，CHECK 仅允许 `library`、`playback`、`off`。新建与升级均默认全库分析，下行只删该列。三挡共用 `workers`。
`playback.AnalysisSettings` 在启动自检后载入，写请求串行，数据库提交后发布新状态并唤醒工作者；`sonic_status` 变化时唤醒每日推荐调度。

| `sonic_status` | 条件 |
| --- | --- |
| `deployment_off` | `ROOMUSIC_SONIC_ANALYSIS=off` |
| `unavailable` | 响度工作者缺失或声音自检失败 |
| `enabled` / `disabled` | 部署支持时按 `sonic_enabled` |

`similar.Service` 由 app 注入 `AnalysisSettings.SonicAvailable`（`sonic_status=enabled`），相似、多种子相似、每日推荐、管家按声音选曲与自动续播都据此判断；暂停不影响可用性。有效首数为 `workers`，为空时取 `ROOMUSIC_AUDIO_ANALYSIS_WORKERS`。

**`GET/PUT /api/v1/admin/audio-analysis/settings`**（管理员，PUT 要求同源，`Cache-Control: no-store`）返回 `{sonic_status, sonic_paused, workers, loudness_available, loudness_mode}`。PUT 至少指定 `sonic_enabled`、`sonic_paused`（布尔）、`workers`（1–16 整数）、`loudness_mode`（字符串）中的一项，如 `{"loudness_mode":"playback"}`。

| 情况 | 结果 |
| --- | --- |
| 未知键、`null`、类型错误 | 400 `invalid_json` |
| 空对象、`workers` 越界、`loudness_mode` 不在三挡内 | 400 `invalid_input` |
| 状态为 `deployment_off`/`unavailable` 时开启 | 409 `sonic_unavailable` |
| 开关关闭（或同一请求关闭）时设 `sonic_paused` | 409 `sonic_disabled` |
| `loudness_available=false` 时改 `workers` 或 `loudness_mode` | 409 `loudness_unavailable` |
| 写库失败 | 503 `database_unavailable` |

开关状态改变时清除暂停，同一请求给了 `sonic_paused` 时以请求为准。两个路由在管家接口工具排除表中。关闭声音分析不改 `daily_mix_enabled`，见[每日推荐合同](./recommendation-contracts.md)。

## 7. 样本与测试

- 响度挡位须验证重载保持、非法值与部署不可用、换挡后候选和重试期限失效、优先与全库派发、关闭响度时声音照常分析，以及顶层进度和队列原因。
- 样本：`internal/app/testdata/api-samples/tracks/analysis-{done,pending,failed}.json`、`audio-analysis/progress.json`，由 `TestPostgreSQLAPIResponseSamples` 守住，前端 decoder 与 E2E 桩读同一批。
- 单元（不需要 ffmpeg 与数据库）：`go test ./internal/playback/analysis/`（窗口峰值、首尾点、波形、摘要解析）。
- 真实 ffmpeg：`ROOMUSIC_TEST_FFMPEG=<固定版本> go test ./internal/playback/analysis/ -run TestFFmpeg`。
- 隔离数据库：`go test ./internal/app/ -run 'TestPostgreSQL(Analysis|APIResponseSamples)' -count=1`（待分析判定与失败冷却、两个接口、曲目与专辑增益）；
  `go test ./internal/playback/ -run TestAnalysisWorker -count=1`（扫描让路、失败不阻塞、取消退出）；迁移上下行在 `internal/platform/postgres/migrations_rollback_integration_test.go`。

- ⑨ 单元补充：LRA、采样峰值、缺段与静音空值；真实 ffmpeg 用例核对两个新字段。
- ⑨ 隔离库补充：v1 成功仍为 done、新字段为 null；旧失败为 pending；无结果优先；阈值内、阈值边界、超阈值、未知时长及快照不符；CUE 片段与 `LoadTrackDuration` 同源；0036 上下行与 API 样本。
- 向量夹具位于 `backend/internal/playback/sonic/testdata/{signal,mel,embedding}.f32`。`tags_test.go` 锁定版本 1 的 505 个键顺序和半精度标签约束。`backend/cmd/roomusic-embed/main_integration_test.go` 检查 7140 字节输出、夹具向量的余弦 ≥ 0.999 及 505 个分数的逐片推理对照。
- `backend/internal/playback/analysis_worker_sonic_integration_test.go` 覆盖缺项调度、显式优先队列、模型与快照失效、冷却、标签版本重分析和合并计数。迁移往返检查 0173 上行保留旧向量、下行仅移除标签列。进度样本位于 `backend/internal/app/testdata/api-samples/audio-analysis/progress.json`。

## 8. 正确、基准与错误案例

- 正确：扫描 80 秒、可用解码 100 秒，显示 100 秒；扫描 100.5 秒、解码 100 秒，保持 100.5 秒。
- 基准：升级到 v2 后，快照相同的 v1 成功行仍提供波形与增益，LRA、采样峰值为 null；进度不把它计入当前版本完成数。
- 错误：因版本变化隐藏已有成功结果，或把显示时长写回 `tracks`；正确做法是分开可用性与版本进度，经唯一视图读校正时长。
- 两项都做全库分析时，一项已结束而另一项待办的曲目只计入 `total`。相加两项完成数会提前报告完成。仅声音做全库分析时，声音完成就计入 `analyzed`，无需等待响度。
