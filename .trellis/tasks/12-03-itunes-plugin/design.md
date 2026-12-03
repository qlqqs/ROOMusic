# 设计：iTunes 示例插件

主体见父任务 [design.md](../12-03-plugin-source-curation/design.md) 第 7 节。接口参数、限速与字段以实施时的 Apple 官方文档为准，本文只写映射与边界。

## 工程

- **位置**：`backend/plugins/examples/itunes/`，独立 Go 模块。构建、打包方式与现有示例相同：WASI reactor 加 `//go:wasmexport`，打包成 zip。
- **清单**：标识 `itunes-demo`，`abi: 1`，没有密钥。
- **上游**：

| 上游 | 地址 | 请求间隔 |
|---|---|---|
| 接口 | `https://itunes.apple.com/` | 3000 毫秒 |
| 图片 | `https://is1-ssl.mzstatic.com/image/thumb/` … `https://is5-ssl.mzstatic.com/image/thumb/` | 0 |

## 映射

| 能力 | 请求 | 映射 |
|---|---|---|
| `album_search` | `search?term=<专辑名 艺人>&media=music&entity=album&country=<商店>&limit=<n>` | `collectionId` → `external_id`；`collectionName` → `title`；`artistName` → `artists`；`trackCount` → `total_tracks`；`releaseDate` → `release_date`；`primaryGenreName` → `release.genres`；`collectionViewUrl` → `source_url`；`artworkUrl100` 换成大图尺寸 → `cover_url` |
| `album_tracks` | `lookup?id=<collectionId>&entity=song&country=<商店>&limit=200` | 首条为专辑，其余为曲目。曲目按 `discNumber` 分碟，`trackNumber` 为碟内位置，`trackTimeMillis` 为时长，`trackId` 为曲目编号；碟数取 `discCount`。一页给全，`complete` 为真 |
| `track_search` | `search?term=<曲名 艺人>&media=music&entity=song&country=<商店>` | 每条候选带所在专辑的编号与位置 |
| `cover_art` | 有 `album_id` 时 `lookup?id=<album_id>` | 回显 `album_id`、专辑名、艺人；没有 `album_id` 时按专辑名与艺人搜索，回显匹配到的专辑名与艺人 |

- **商店记录**：插件在 `raw` 里记下用了哪个商店，`album_tracks` 读同一个商店。
  - 插件专辑编号写成 `<商店>:<collectionId>`，编号本身就带商店，不需要宿主保存额外状态。
- **大图尺寸**：把 `100x100bb` 换成 `1200x1200bb`。下载交给宿主，地址落在声明的图片上游前缀内。
- **返回码**：
  - 无结果返回 1；
  - HTTP 429、403 或 5xx 返回 2（稍后再试）；
  - 解析失败用 `SetError` 报错。

## 测试数据

- 模拟上游（`backend/internal/upstreammock`）加 iTunes 形状的合成响应：单碟、双碟、无结果、限流。
- 曲名、艺人都用虚构值，不用真实目录或真实接口的响应。
