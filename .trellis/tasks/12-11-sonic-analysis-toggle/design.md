# 设计：声音分析开关、暂停与同时分析首数

## 1. 状态与判定

声音分析的有效状态由两层决定，只在一处计算：

| 层 | 来源 | 何时确定 |
|---|---|---|
| 部署是否支持 | `ROOMUSIC_SONIC_ANALYSIS`（`on`/`off`）、响度工作者存在、启动自检通过 | 启动时，运行中不变 |
| 管理员开关 | `audio_analysis_settings.sonic_enabled` | 启动时读入内存，设置写入后更新 |

对外状态 `sonic_status`：

| 值 | 条件 | 设置页 |
|---|---|---|
| `enabled` | 支持且开关开 | 开关开，下方进度 |
| `disabled` | 支持且开关关 | 开关关 |
| `deployment_off` | `ROOMUSIC_SONIC_ANALYSIS=off` | 开关停用，说明环境变量 |
| `unavailable` | 工作者缺失或自检失败 | 开关停用，说明组件不可用、可查诊断 |

依赖功能只在 `enabled` 时可用。

同时分析首数：有效值 = `audio_analysis_settings.workers`，为空时取 `config.Server.AnalysisWorkers`（环境变量，未设为 1）。响度工作者不可用时首数控件停用。

## 2. 运行时设置对象

- `playback` 包新增进程内的分析设置对象（读写锁或原子值，加变化通知通道），持有 `sonicSupported`、`sonicEnabled`、`sonicPaused`、`workers`、`workersFromEnv`。暂停不影响 `similar` 可用性。app 在自检后创建并从数据库载入；数据库写入提交后由设置服务更新它并通知。
- `similar.Service` 改为接收一个 `func() bool` 可用性判断（替代“优先调度函数非空即可用”）。`Available()` 只看它；所有依赖方（相似、多种子相似、每日推荐、管家选曲、自动续播的选曲）自动跟随。依赖方向以 `TestPackageDependencyDirections` 为准，`similar` 不导入 `playback`。
- 自动续播：部署支持时总是装配 `zoneAutoplay`，选曲遇到 `ErrUnavailable` 已返回空（`app.go` `zoneAutoplay.tracks`）。
- 启动自检：`ROOMUSIC_SONIC_ANALYSIS=on` 时无论开关状态都做一次（1 秒正弦，限时 30 秒），用来区分 `disabled` 与 `unavailable`。

## 3. 工作者

- `Run` 启动 16 个（上限）执行协程；调度循环以 `len(inflight) < 当前首数` 决定能否派发。调大立即多派；调小时在途曲目跑完，不再补位，直到降到新值以下。
- `nextCandidate` 每次按开关决定是否带 `Model`/`TagsVersion` 过滤；缓存候选页记录它所用的模式，模式变化时丢弃缓存页、清除 `exhausted` 与重试期限。
- 设置变化时唤醒调度循环（复用 `priorityWake` 或同类通道），开启后不必等到下一次扫描或重试时间。
- 暂停（开关开且 `sonicPaused`）：批量候选不带向量过滤（只做响度）；播放区队列（`upcoming`）与显式优先（`Prioritize`，来自相似请求）的候选仍带向量过滤、照常做声音分析。
- 每首的声音分析用可单独取消的子上下文登记在工作者里（记下是否来自优先来源）。暂停时取消非优先来源的在途声音分析；关闭开关时取消全部在途声音分析。被取消的结果不写库、不记失败、不打失败日志，调度把它当作未完成（不进入数据库退避），继续或重新开启后重新挑到。响度部分已完成的照常保存。
- `processCandidate` 在开始向量分析前再查一次开关与暂停。
- 进度：`sonic.state` 在开关关闭时为 `unavailable`；暂停且没有优先曲目在做声音分析时为 `paused`。顶层计数：开关开（含暂停）时仍按合并口径；顶层 `state` 在没有任何分析在运行、响度已无候选而声音因暂停剩余时为 `paused`。前端按新增的 `paused` 取值停止轮询并显示“已暂停”。

- 剩余时间：`sonic.remaining_seconds`（整数或 null）。`sonic.state=running` 时，取当前模型的 `track_embeddings` 中 `analyzed_at` 在最近 60 分钟内的行数 c（成功与失败都算）；c ≥ 10 时速度 = c / (now − 这些行里最早的 analyzed_at)，剩余 = (total − sonic.analyzed − sonic.failed) / 速度，向上取整到秒；其他情况为 null。与进度计数同一次查询或同一事务读取。

## 4. 数据与迁移

迁移 0182：

```sql
CREATE TABLE audio_analysis_settings (
 id SMALLINT PRIMARY KEY CHECK (id=1),
 sonic_enabled BOOLEAN NOT NULL DEFAULT false,
 sonic_paused BOOLEAN NOT NULL DEFAULT false,
 workers SMALLINT CHECK (workers BETWEEN 1 AND 16)
);
INSERT INTO audio_analysis_settings(id, sonic_enabled) VALUES (1, EXISTS (SELECT 1 FROM tracks));
```

down 删除该表。全新安装迁移时 `tracks` 为空 → 关闭；已有曲目的老实例 → 开启（12-11 兼容决定）。老实例原本设了 `ROOMUSIC_SONIC_ANALYSIS=off` 的，仍为 `deployment_off`。`workers` 为空表示“沿用环境变量”，网页保存过一次后写入数值。

## 5. 接口

新增，归 `playback/httpapi`，管理员；PUT 要求同源：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/v1/admin/audio-analysis/settings` | 读取 |
| PUT | `/api/v1/admin/audio-analysis/settings` | JSON 对象，`sonic_enabled`（布尔）、`sonic_paused`（布尔）、`workers`（1–16 整数）可选但至少一个；未知键或类型、范围错误为 400 |

响应 `AudioAnalysisSettings`：

```
{ sonic_status: "enabled"|"disabled"|"deployment_off"|"unavailable",
  sonic_paused: boolean,
  workers: integer,                 // 有效值
  loudness_available: boolean }     // 响度工作者可用；为 false 时首数不可调
```

- 开启声音分析而状态为 `deployment_off`/`unavailable`：409；`sonic_paused` 只在开关开（或同一请求里开启）时可设，否则 409；`sonic_enabled` 由关变开时同时清除暂停（请求同时给了 `sonic_paused` 时以请求为准）；`loudness_available=false` 时改首数：409。错误码与文案按现有错误合同新增。
- 两个接口登记进 `steward/apitools/exclusions.go`（管理员在设置页操作）。响应 `Cache-Control: no-store`。
- 推荐设置接口形状不变；`sonic_available` 继续等于 `sonic_status == "enabled"`。关闭声音分析不改 `daily_mix_enabled`，调度按现有“开启但不可用”规则清理系统歌单、保留每日记录。开启声音分析后唤醒推荐调度（现有 `wake`），让已开启的每日推荐补生成。

## 6. 前端

- 新增 `features/library`（与分析进度同处）的音频分析设置 API、解码器、hook 与组件 `AudioAnalysisSettings`，由 设置 › 推荐 页放在 `RecommendationSettings` 上方。
  - 声音分析行：`Switch`；说明写作用和资源占用（占用较多 CPU；音乐文件越多耗时越长，可能需要几天）；`deployment_off`、`unavailable` 时停用并换成原因。
  - 开启时一行显示声音分析进度，复用 `useAnalysisProgress` 的 `sonic` 计数，有 `remaining_seconds` 时加“预计还需约 N 分钟/小时/天”（不足 1 小时按分钟，不足 48 小时按小时，否则按天，四舍五入且至少 1）；行尾是开始/暂停图标按钮（暂停、继续写进提示和读屏名），暂停时进度写“已暂停”。
  - 概览“资料库状态”的音频分析行认识 `paused`，显示已暂停。
  - 线程数（原称同时分析首数）：1–16 的下拉（沿用组件库已有的数字或步进控件，按 component-catalog 选），说明它同时作用于响度分析，越大越快、CPU 与磁盘占用越高。
- 每日推荐：`sonic_available=false` 时说明改为“需要先开启上方的声音分析”。
- 切换或保存成功后让分析进度、推荐设置查询失效，使相似、自动续播入口随 `useSonicAvailable` 即时显示或隐藏。保存失败用顶部提示，可重试（同 `ScanScheduleControl` 写法）。
- 合入前用 e2e 接口模拟截图各状态给 qlqq 看。

## 7. 文档与合同

- `.trellis/spec/backend/audio-analysis-contracts.md`：运行时设置、工作者并发与模式切换、自检时机、新接口。
- `.trellis/spec/backend/sonic-similarity-contracts.md`、`recommendation-contracts.md`：可用性来源。
- `.trellis/spec/backend/deployment-environment-contracts.md`：`ROOMUSIC_SONIC_ANALYSIS` 新语义；`ROOMUSIC_AUDIO_ANALYSIS_WORKERS` 改为“网页未设置时的初始值（旧用法）”。
- `deploy/production/README.md`、`.env.prod.example`、`.env.dev.example`、`deploy/nas/compose.yaml` 注释（值不改）。

## 8. 回滚

迁移可回退；回退代码后两个环境变量按旧语义生效，数据不受影响。
