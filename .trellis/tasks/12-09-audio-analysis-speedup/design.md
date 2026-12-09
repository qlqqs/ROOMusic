# 设计：音频分析提速与播放优先

## 1. 边界与依赖

| 包 | 改动 |
| --- | --- |
| `catalog`（`track_analysis.go`） | 候选查询加两个可选条件：只取给定曲目（按给定顺序）与排除给定曲目；判定条件不变，仍是唯一一处 |
| `zones` | 新增只读方法 `(*Service).UpcomingTrackIDs(perZone int) []string`：所有正在播放的播放区的当前曲目及其后若干首 |
| `playback`（`analysis_worker.go`） | 去掉固定休息；调度改为"一个取候选的协程 + N 个分析协程"；每取一首先查优先曲目；扫描中只做优先曲目 |
| `platform/config` | 新增 `ROOMUSIC_AUDIO_ANALYSIS_WORKERS`，整数 1–16，默认 1，非法值配置加载失败 |
| `app` | 装配：把 `zonesService.UpcomingTrackIDs` 作为函数端口传给工作者；并发数进运行时诊断 `analysis_workers` |
| 前端 `player/hooks/use-track-analysis.ts` | pending 时 5 秒重读，单曲最多 24 次（约 2 分钟），之后回到 5 分钟过期 |

`playback` 不导入 `zones`：优先曲目由 `app` 以 `func() []string` 注入，与现有 `activeScan` 端口同一形式；依赖方向规则不需要新边。
`zones` 在 `app` 中先于工作者创建（`app.go` 264 行 vs 484 行），可以直接取方法值。

## 2. 优先曲目来源（zones）

- 遍历 `users → zones`，只看 `intent == "play"` 且 `persisted.Queue.CurrentEntryID != ""` 的播放区。
- 每区取当前条目，加上其后最多 `perZone − 1` 个条目的曲目 ID：
  - 顺序：当前之后的条目；循环全部：到队尾后回到队首，不重复；单曲循环：只取当前；随机：`Bag` 中的条目（按 `Bag` 顺序，取不到确切下一首也可接受）。
- 结果去重、保持播放区遍历顺序；`perZone` 由工作者传 10。
- 只读：按现有锁顺序取 `userRuntime.mu` 读锁与 `zoneRuntime.mu`，不调用任何可能回调或阻塞的方法；不持锁返回副本。

## 3. 候选查询（catalog）

`ListAnalysisCandidates(ctx, version, limit)` 改为接收选项：

```go
type AnalysisCandidateFilter struct {
    Only    []string // 非空时只取这些曲目，按数组顺序排序（array_position）
    Exclude []string // 排除正在分析的曲目
}
```

- `WHERE` 判定（present、目录 active、有大小与修改时间、无当前版本结果或可重试失败）原样复用，不复制第二份。
- `Only` 非空时 `ORDER BY array_position($only, t.id::text)`，否则保持现有顺序。
- `Exclude` 用 `NOT (t.id = ANY($exclude))`。

## 4. 工作者调度

```
dispatcher 协程                                   runner × N
  loop:                                            for c := range work:
    priority := upcoming()                           result := analyze(c)
    scanning := activeScan()                          save(result)
    c := 优先候选(Only=priority, Exclude=inflight)    done <- c.TrackID
    if 无 && !scanning: c := 普通候选(Exclude=inflight)
    if 无: 按原状态等待（扫描 30 秒 / 空闲 1 分钟 / 失败 1 分钟），可被 done 唤醒
    inflight += c; work <- c（阻塞直到有空闲 runner）
```

- 每次只给空闲 runner 派一首，所以优先曲目在"任意一个 runner 空出来时"就被选中，不会被已取出的 20 首批次挡住；普通候选可按批取出缓存，但派发前重新查一次优先曲目。
- 去掉 `max(2 秒, 耗时)` 的休息；ffmpeg 的 nice 19、空闲 IO 类与单首 `-threads 1` 不变。
- 扫描进行中：只派优先曲目，状态仍报告 `waiting_for_scan`（没有优先曲目时）；有优先曲目在分析时报告 `running`。
- 状态：任一 runner 在分析为 `running`；否则按 dispatcher 最近一次等待原因为 `waiting_for_scan` / `idle`。
- 准备来源或保存时遇到数据库错误：与现在一样整体等 1 分钟（dispatcher 暂停派发），已在跑的 runner 跑完各自那一首。
- 取消：关闭派发，runner 中的 ffmpeg 随 context 取消被杀，`Run` 等所有 runner 退出后返回，`WaitForAnalysis` 语义不变。
- 进度日志：总完成数每满 100 首记一次，与现在相同。

## 5. 配置与诊断

- `config.Server.AnalysisWorkers int`；`configuredAnalysisWorkers()` 与 `configuredScanWorkers()` 同一写法，范围 1–16，默认 1。
- 运行时诊断 `runtime` 加 `analysis_workers`；诊断与收件箱样本（`testdata/api-samples/diagnostics/*`、`inbox/*`）重录。
- 部署说明（`deploy/production/README.md` 音频分析段）加一行环境变量说明。

## 6. 兼容与回滚

- 不改表、不改分析命令、不升 `analysis.Version`，已有结果全部继续有效。
- 回滚即回退代码；环境变量未设置时行为为"单工作者、无休息、播放优先"。

## 7. 取舍

- 优先来源用拉取而非在队列各修改点推送通知：只加一个只读方法，不碰命令路径；代价是每派一首多一次内存遍历，量级可忽略。
- 当前曲目开播时已读过分析的渲染不回填均衡：要回填需在渲染中途改增益，超出本任务。
- 扫描中只做优先曲目：用户已选"照样分析"，量受队列长度限制（每区 10 首）。
