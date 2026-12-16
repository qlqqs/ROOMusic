# 技术设计：响度分析三挡

## 1. 数据

迁移 `0188_loudness_mode`：

```sql
ALTER TABLE audio_analysis_settings
  ADD COLUMN loudness_mode TEXT NOT NULL DEFAULT 'library'
  CHECK (loudness_mode IN ('library', 'playback', 'off'));
```

down 删除该列。默认 `library` 即现有行为，已有实例升级后不变。

| 值 | 含义 |
|---|---|
| `library` | 全库分析（现状） |
| `playback` | 只分析要播的：播放队列即将播放的曲目与 `Prioritize` 显式列表 |
| `off` | 不做新的响度分析 |

## 2. 设置（`backend/internal/playback/analysis_settings.go`）

- `AudioAnalysisSettings` 增加 `LoudnessMode string \`json:"loudness_mode"\``；`AnalysisSettingsUpdate` 增加 `LoudnessMode *string`。
- `Load`、`Update` 的 SQL 读写该列；补丁全空仍为 `ErrAnalysisSettingsInput`，值不在三挡内也是该错误。
- `LoudnessAvailable=false` 时改 `loudness_mode` 返回 `ErrLoudnessUnavailable`（与改 `workers` 相同）。
- 挡位变化时递增 `modeVersion`（工作者据此丢弃已缓存的后台候选页与重试时间）并关闭 `changed` 唤醒工作者；`onModeChange`（取消向量任务）与 `onAvailabilityChange` 仍只在声音状态变化时调用。

接口 `GET/PUT /api/v1/admin/audio-analysis/settings` 响应增加 `loudness_mode`，PUT 接受 `loudness_mode` 字符串；400 提示文案补上挡位。

## 3. 工作者（`analysis_worker.go`、`catalog/track_analysis.go`）

- `AnalysisCandidateFilter` 增加 `Loudness bool`。`ListAnalysisCandidates` 中 `needs_loudness` 改为 `$N::boolean AND (现有条件)`；`NextAnalysisRetry` 同样只在需要时计入响度失败。
- `nextCandidate` 按挡位设置：
  - 队列与显式优先候选：`Loudness = mode != off`；
  - 全库后台候选：`Loudness = mode == library`；
  - 后台既不要响度也不要向量（`Model==""`）时直接返回 `idle`，不查库。
- `processCandidate` 不变：只按候选上的 `NeedsLoudness`、`NeedsEmbedding` 做事，声音分析因此与挡位独立。
- 已有结果不删，`LoadTrackAnalysis` 与渲染链不改。

## 4. 进度（`LoadQueueProgress`）

| 情况 | 顶层计数 | 顶层 `state` | 响度队列计数的 `state` |
|---|---|---|---|
| `library` | 现状（声音开启时合并） | 现状 | 工作者状态 |
| 非 `library`，声音开启 | 声音单项计数 | 声音的 `state`（含 `paused`） | `off` |
| 非 `library`，声音不可用或关闭 | 响度单项计数 | `off` | `off` |
| 部署不可用 | 现状 | `unavailable` | `unavailable` |

`analysisStates` 增加 `off`。`sonic.state` 不变。

## 5. 后台页队列（`background_queues.go`）

`analysisQueue` 对响度行：`state=off` 时 `block("disabled", reason)`，`reason` 为 `loudness_playback` 或 `loudness_off`（由设置挡位决定，`LoadQueueProgress` 已持有设置）。前端 `background-queues-section.tsx` 分别显示“只分析要播的”“已关闭”。

## 6. 前端

- `decoders.ts`：设置增加 `loudness_mode`（三值），补丁类型增加；进度 `analysisStates` 增加 `off`。
- `analysis-summary.tsx`：`state=off` 显示“已关闭”；其余逻辑不变（声音开启时后端已只给声音计数）。
- `audio-analysis-settings.tsx`：设置组改名“音频分析”，依次为“响度分析”挡位、“声音分析”开关与暂停、“线程数”。响度挡位用三段式选择；说明写明三挡的影响（均衡、静音跳过、波形、Subsonic 增益）。部署不可用时禁用并显示现有不可用提示。界面定稿前出预览给用户看。
- 页头“全部暂停”只管自动整理与声音分析，不变。

## 7. 管家与文档

- `stewardtools/tools.go` 的 `get_analysis_progress` 说明补一句：响度不是全库分析时顶层只算声音，`state=off` 表示两项都没有全库分析。
- 规范 `.trellis/spec/backend/audio-analysis-contracts.md` §3、§6 更新表结构、挡位、进度口径与错误表。

## 8. 兼容与回滚

- 新列有默认值，旧二进制读写不受影响（只按列名读写）；回滚时 down 迁移删列即可，行为回到全库分析。
- 接口只加字段，旧前端忽略未知字段；新前端依赖 `loudness_mode` 与 `off`，随同一版本发布。
