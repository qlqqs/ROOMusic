# 设计：插件 ABI 扩展

主体见父任务 [design.md](../12-03-plugin-source-curation/design.md) 第 2 节。本文只补本子任务的实现边界。

## 代码位置

| 内容 | 位置 |
|---|---|
| 能力常量、`AlbumFinder` 接口、`AlbumQuery`、`AlbumSearchResult`、`AlbumTracksPage`、读整张曲表的助手 | `backend/internal/sources/`（新文件 `album_search.go`） |
| 插件适配：调用、解码、逐条丢弃计数 | `backend/internal/plugins/`（新文件 `album_search.go`、`album_tracks.go`） |
| 对象解码复用 | `track_candidate.go` 的发行、碟、署名、录音、作品、封面、歌词引用、出处解码函数 |
| 丢弃计数 | 进程内按插件记录；随插件列表接口输出 `dropped_items`（最近一次的条数与第一条原因），重启清零 |
| 闸门与按能力取用 | `backend/internal/curation/source_finders.go`、`backend/internal/curation/sources.go` |
| 前端能力列表与文字 | `frontend/src/features/curation/api/plugins.ts`、`frontend/src/features/curation/curation-text.ts` |

## 解码规则

- 专辑摘要的必填项：`external_id`、`title`、`artists`、`source_url`。可选字段沿用 `track_search` 的类型与校验。
- `album_tracks` 页头的 `album_id` 须与请求相同。
- 碟 `position` 从 1 起且不重复；曲目行的碟内位置不重复。
- 声明的 `track_count` 与实际行数不符时，这一页照收，由宿主据此把 `Complete` 置为假，不判整页无效。
- 搜索类的逐条丢弃：
  - 单条解码失败，只丢这一条，记原因（第一个出错的字段路径）；
  - 顶层不是对象、缺 `items`、`items` 不是数组或条数超过上限，算整次失败。
- 回显字段：
  - 全部可选；字符串回显沿用名称校验，编号沿用编号校验（字符计数由 S 子任务统一）。
  - 宿主把回显原样交给调用方，不在适配层判对错。

## 读整张曲表的助手

- 签名：`ReadAlbum(ctx, finder AlbumFinder, albumID string, maxPages int) (sources.Release, error)`。
- 逐页读取：
  - 合并碟与曲目，按碟号、碟内位置排序；
  - `Complete` 只在最后一页 `complete` 为真、且各碟行数等于声明曲数时为真；
  - 读满 `maxPages` 仍有游标时，`Complete` 为假，返回已读部分。
- 曲目时长取 `duration_ms`，没有时取 `duration_seconds × 1000`。
- 录音编号、ISRC 原样带上。

## 编译复用（A6）

- 基准：用 `runtimetest` 夹具，连续调用 100 次 `describe`，对比“每次 `NewCompiledPlugin`”与“复用已编译模块、每次只建实例”两种做法。
- 改的话：在 `runtime.Engine` 内按 `插件编号 + wasm 哈希` 缓存 `CompiledPlugin`；`Store` 替换、删除插件或 `verified` 发现哈希变化时调用丢弃。
- 内存上限、超时、宿主函数的设定不变。
