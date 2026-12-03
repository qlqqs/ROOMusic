# 示例曲目源（专辑档案）

包标识为 `track-nested-demo`。ABI 1 的 `describe` 声明 `track_search`、`album_search` 和 `album_tracks`，查询经 `upstream_fetch` 请求清单中的 `main` 上游。

## 构建与打包

从仓库根目录运行以下命令。示例目录是独立 Go 模块，使用 Go 1.25.10 构建 WASI reactor。

```bash
mkdir -p temp/track-nested-demo
(cd backend/plugins/examples/track-nested-demo && GOOS=wasip1 GOARCH=wasm mise exec -- go build -buildmode=c-shared -o ../../../../temp/track-nested-demo/plugin.wasm .)
cp backend/plugins/examples/track-nested-demo/manifest.json temp/track-nested-demo/
(cd temp/track-nested-demo && python3 -m zipfile -c track-nested-demo.zip manifest.json plugin.wasm)
```

## 查询与验收

运行 `make mock-upstream`，为开发后端设置 `ROOMUSIC_UPSTREAM_MOCK_URL=http://127.0.0.1:18090`。在支持 `album_search` 和 `album_tracks` 的 ROOMusic 实例中预检、安装 `temp/track-nested-demo/track-nested-demo.zip` 并启用此源。较早的宿主会在预检时拒绝该包。

mock 路径为 `/plugins/track-nested-demo/main/albums/search`。插件把 `title`、`artist`、`album`、`duration_seconds`、`limit` 分别映射到 `name`、`credited`、`release`、`duration_s`、`page_size`。档案按专辑分组，插件按上游顺序将每个专辑内的命中曲目转为候选。条数限制按曲目计算。

用宿主曲目搜索入口向 `plugin:track-nested-demo` 发出查询。

```json
{"title":"潮汐信箱","artist":"纸屿","duration_seconds":180,"limit":10}
```

按上游顺序返回 `42`（《潮线以北》第 3 首）和 `87`（《十年选集》第 8 首）。条目 `42` 的发行曲目时长为 `180427` ms、录音时长为 `182040` ms、发行日期精确到 `2024-06`，两家厂牌目录号分别为 `HA-001`、`EC-17`，且 `release.compilation` 为 `false`。条目 `87` 指向同一录音，其余资料按该版档案填写。

`limit` 缺省为 10。改为 1 时仅返回 `42`，结果为 `total: 2`、`total_known: true`、`complete: false`。按专辑筛选可以只查《十年选集》。空白标题返回码为 1，`/_mock/requests?service=plugins` 中不会出现本次查询的记录。

用 `album_search` 查询 `{"title":"潮线以北","artist":"纸屿","track_count":12}`，模拟上游在 `albums/by-name` 返回编号 `album-12`。用 `album_tracks` 查询 `{"album_id":"album-12"}`，上游 `albums/tracks` 逐页返回两碟共 12 首。首页返回第一碟和游标 `6`，用该游标读取第二碟时返回 `complete:true`。《十年选集》只提供档案中的一行，曲表返回 `complete:false` 和空游标。

公开 ABI 与管理接口见[插件开发说明](../../../../docs/plugins.md)。
