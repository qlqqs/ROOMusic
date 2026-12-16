# 响度分析三挡开关

## Goal

响度分析目前只要服务能运行就一直分析全库，管理员无法关闭。改为三挡：全库分析、只分析要播的、关闭，让不需要全库响度的实例省下 CPU 和磁盘读取；设置页与概览“音频分析”状态跟着挡位显示，不再在“没开分析”时显示分析进度。

## 现状（已核实）

- 概览“音频分析”一行读 `/analysis-progress` 顶层计数；声音分析未开时只算响度（`backend/internal/playback/analysis_worker.go:574-577`，`frontend/src/features/library/components/analysis-summary.tsx`）。
- 响度分析没有运行时开关：`LoudnessAvailable` 只取决于部署（`ROOMUSIC_AUDIO_ANALYSIS` 与 ffmpeg 自检，`backend/internal/app/app.go:245`、`backend/internal/app/analysis.go:17`）。
- 设置存在单行表 `audio_analysis_settings`（迁移 0182：`sonic_enabled`、`sonic_paused`、`workers`），由 `backend/internal/playback/analysis_settings.go` 读写，接口 `backend/internal/playback/httpapi/analysis_settings.go`（PUT 补丁）。
- 工作者按候选逐首处理，同一首先做响度再做声音（`analysis_worker.go:351-372`）；候选来源依次为播放队列即将播放的曲目、显式优先列表（`Prioritize`，最多 50 首）、全库后台候选（`analysis_worker.go:257-303`）。候选查询 `ListAnalysisCandidates` 以 `needs_loudness OR needs_embedding` 选曲（`backend/internal/catalog/track_analysis.go:89-142`）。
- 声音分析不依赖响度结果（`processEmbedding` 独立读源文件，`analysis_worker.go:414-439`）。
- 响度结果的用途：播放音量均衡（`render/plan.go:51`、`render/signal.go:60`、`render/decoder.go:103`、`render/decoder_dsd.go:47`）、首尾静音跳过（`render/transition.go:29-44`）、播放栏与全屏播放器波形（`player/components/waveform-seek.tsx`）、Subsonic ReplayGain（`catalog/browse_tracks.go:119`）、管家只读工具（`stewardtools/tools.go:45`）。均衡只用分析结果，不读文件自带 ReplayGain 标签。
- 线程数（`workers`）对响度和声音共用，UI 放在“声音分析”设置组（`frontend/src/features/library/components/audio-analysis-settings.tsx:68`）。
- 后台页队列有“响度”行，状态来自 `LoadQueueProgress` 的独立响度计数（`backend/internal/app/background_queues.go:80-84,178-195`）。

## Requirements

- R1 管理员可把响度分析设为三挡之一：
  - 全库分析：现有行为，后台逐首分析全库，播放队列优先。
  - 只分析要播的：后台不再逐首分析全库；播放队列即将播放的曲目与显式优先列表仍做响度分析。
  - 关闭：任何曲目都不做新的响度分析。
- R2 挡位持久化在 `audio_analysis_settings`，默认“全库分析”（新实例与已有实例升级后都是），重启后保持；切换立即生效，正在分析的那一首可以做完。
- R3 已有的响度结果在任何挡位下都保留并照常用于均衡、静音跳过、波形与 Subsonic 增益。
- R4 声音分析与挡位独立：响度为“关闭”或“只分析要播的”时，声音分析开启仍正常跑全库，只做声音这一项。
- R5 线程数在三挡下都生效，设置页把它与两项分析放在同一组，说明不再只挂在声音分析下。
- R6 部署层不可用（`ROOMUSIC_AUDIO_ANALYSIS=off` 或 ffmpeg 自检失败）时挡位不可改，沿用现有“不可用”提示。
- R7 概览“音频分析”一行：响度不是全库分析时只算声音分析进度；声音也不跑全库时显示“已关闭”。后台页“响度”队列在非全库挡位显示“只分析要播的”或“已关闭”。
- R8 设置接口新增字段，前端解码器、管家只读进度说明、诊断样本同步更新。

## Acceptance Criteria

- [ ] 设为“关闭”后，新入库曲目不产生 `track_analyses` 行；播放这些曲目不触发响度分析。
- [ ] 设为“只分析要播的”后，全库后台不再取响度候选；把未分析曲目加入播放队列后，它得到响度结果。
- [ ] 设为“全库分析”后恢复现有行为。
- [ ] 响度非全库挡位下开启声音分析，声音分析照常推进，候选只做声音。
- [ ] 切换挡位后重启服务，挡位保持。
- [ ] 已有响度结果在三挡下都用于播放均衡与波形。
- [ ] 部署不可用时设置页挡位禁用，接口返回 409 `loudness_unavailable`。
- [ ] 响度非全库且声音开启时，概览“音频分析”显示声音分析进度；两项都不跑全库时显示“已关闭”。
- [ ] 后台页“响度”队列在“只分析要播的”“关闭”下分别显示对应状态。
- [ ] 设置页“音频分析”组含响度挡位、声音分析、线程数，界面预览经用户确认。

## Out of Scope

- 用文件自带 ReplayGain 标签替代分析结果做均衡。
- 管家修改音频分析设置的工具。
- 删除已有响度结果。

## Key Decisions

- 关闭范围做成三挡（用户选“做成可选挡位”）。
- 默认挡位：全库分析（用户选择）。
- 概览显示：只算声音，都不跑显示“已关闭”（用户选择）。

## Decision Record

- 路线：人工选择；选择人：用户（2026-12-16 回复“确认”批准规划汇总）。
