# 设计

## 后台重建（R1、R4 共用）

```
type revisionCache[T] struct {
  mu        sync.Mutex
  value     T; revision int64; ok bool
  building  chan struct{}   // 非空表示有重建在跑，完成时关闭
  lastStart, lastFinish time.Time; lastCost time.Duration
}

get(ctx, rev, build):
  命中 rev → 返回
  没有值 → 单飞同步构建（共用 building），返回
  落后 → 截止 = 进入时刻 + 1s；无重建在跑或排队时排一次，开始时间不早于 lastFinish + max(250ms, 2×lastCost)
         排定开始 + lastCost 晚于截止 → 立即返回旧值
         否则等 building 结束（截止或 ctx 结束时返回旧值）→ 回到开头再判断（完成的快照早于写入时会再等一轮）
```

- 后台重建用根 `Store`（连接池）自开只读快照，不用请求所在快照的事务；缓存结构挂在根 `Store` 上，快照 `Store` 只持有指针（现 `browseRead` 已经这样传 `browseCache`）。
- 修订号的读取放在锁外。
- 停机：重建用的上下文来自 `Store` 的生命周期（没有就新增一个可取消的根上下文，在关闭时取消）。

## 紧凑存放（R2）

```
type browseLibrary struct {
  trackIDs   [][16]byte          // 全部代表版本的在场曲目，按发行在 albums 中的顺序、发行内按曲目 ID
  albums     []browseRelease     // 每项记 trackStart, trackCount（区间）而不是 []string
  ...其余排序视图存发行下标 []int32 而不是指针切片
  webTitleKey, webArtistKey     // R6：每个代表版本的两个网页排序键
  syncOrder  [][16]byte          // R3：按需生成，sync.Once
}
```

- 接口边界（`albumPage`、`randomTracks`、`syncSongIDs`）再转字符串。
- 随机曲目用的 `allTracks` 顺序必须与现在相同（按发行标题顺序、发行内曲目 ID），否则同一种子结果会变。

## search3 同步顺序（R3）

一条查询取有投影的在场曲目（`catalog_projection_subject_state` 的曲目行连 `tracks`、`media`）及其 `release_id`，按现顺序排序，在 Go 里用代表版本集合过滤；再取没有投影的在场曲目按 ID 排序，同样过滤。生成后挂在当前缓存代次上。

## 网页专辑页（R6）

- 页内摘要沿用带筛选词路径或 `listReleaseGroupsLegacy` 末段使用的组摘要投影（按组 ID 批量），返回顺序按缓存顺序重排。
- 偏移越过末页：返回空列表与总数，与现在一致。

## 兼容与回退

无迁移、无接口变化；回到旧版本即可。
