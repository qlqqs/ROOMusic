# 设计：曲目文件建立时间

## 数据

- 迁移 0189：`tracks.source_created_at TIMESTAMPTZ NULL`、`scan_observations.source_created_at TIMESTAMPTZ NULL`，配 `.down.sql` 删列。只加可空列，不改约束，回滚测试不需要新夹具。
- 列名和 `source_size`、`source_modified_at` 并列，表示源文件的建立时间，和行的创建时间无关。
- `track_effective` 视图不加这一列，接口不返回。

## 读取

- `internal/library` 新增一个函数，输入路径和 `os.FileInfo`，用 `unix.Statx(AT_FDCWD, path, 0, STATX_BTIME)` 读建立时间（跟随符号链接，和 `os.Stat` 一致）。返回的 mask 带 `STATX_BTIME` 时用 btime，否则用 `info.ModTime()`。statx 调用失败也用修改时间，不让扫描失败。结果转 UTC 并截到微秒，和 `source_modified_at` 的处理一致。
- 在 `scan_pipeline.go:324`（实体文件）和 `:496`（CUE 虚拟曲目，用所属音频文件）给 `SourceObservation` 填 `SourceCreatedAt`，与 `SourceModifiedAt` 同处赋值。解析缓存命中时同样要读。
- `SourceObservation.SourceCreatedAt time.Time`，标 `json:"-"`，和现有两个字段一样走暂存表的列。

## 写入

- 暂存：`staging.go` 的 INSERT 与 ON CONFLICT 更新带上新列，零值写 NULL；`loadStagedScope` 读回。
- `persist_track.go`：`trackPlan` 读 `o.source_created_at`，`trackRow` 加 JSON 键 `source_created_at`。
  - 新行 INSERT：写入。
  - 已有行 UPDATE：新列不放进共用的 `trackScanColumns` 元组，单独写 `source_created_at=COALESCE(t.source_created_at,n.source_created_at)`，已有值不覆盖。
- 标签回写的 `rebase`（`internal/tagwriteback/rebase.go:60`）不动这一列。
- 首次写入后不再变化的场景：同路径改标签或内容就地更新、标签回写替换文件、同根目录内移动后沿用原行。跨根目录移动、内容变化且旧行有用户数据时新建行，取新文件的时间。

## 升级补齐

- `ingest.GroupingVersion` 13 → 14，注释说明这次是曲目增加文件建立时间。启动时 `registerUpgradeScan` 登记升级扫描；目录签名摘要变化会整树遍历，候选签名变化会让所有候选重写。解析缓存仍然命中，不重新解析音频。
- `CandidateUnchanged`（`candidate_state.go:44`）的条件加 `t.source_created_at IS NOT NULL`，曲目缺这一列时不跳过。扫描后这一列总有值（读不到 btime 就用修改时间），不会永远跳不过。
- 补齐时，已被 ROOMusic 回写过标签的文件读到的是回写那天的建立时间，PRD 已列为不做。
- 缺失状态的曲目读不到文件，保持 NULL，重新出现时再补上。

## 排序

- `library_tracks.go` 的 `added_at_desc` 分支：
  `ORDER BY COALESCE(t.source_created_at, r.created_at) DESC,` + `releaseTrackOrder`
  - 严格按每个文件的时间；时间相同时按专辑曲序。
  - 升级扫描完成前，没有值的曲目退回原来的发行入库时间，排序不会在过渡期内全乱。
- 列表、“播放全部”和随机以外的队列都走 `libraryTrackIDs`，一处改动同时生效。带关键词搜索时用同一个排序表达式。
- 是否加索引：先看 `EXPLAIN`。现在的分支同样是整表排序，没有专门的索引；如果分页查询在合成的十万曲目数据上明显变慢，再加 `(source_created_at DESC)` 的部分索引，放进同一个迁移。

## 不改

- 前端：排序项仍叫“最近新增”，参数仍是 `added_at_desc`，界面不显示文件时间。
- 专辑页、概览、管家 `list_albums` 的 `added_at`。
