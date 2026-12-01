# 示例曲目源（扁平目录）

包标识为 `track-flat-demo`。ABI 1 的 `describe` 声明 `track_search`，搜索经 `upstream_fetch` 请求清单中的 `main` 上游。

## 构建与打包

从仓库根目录运行以下命令。示例目录是独立 Go 模块，使用 Go 1.25.10 构建 WASI reactor。

```bash
mkdir -p temp/track-flat-demo
(cd backend/plugins/examples/track-flat-demo && GOOS=wasip1 GOARCH=wasm mise exec -- go build -buildmode=c-shared -o ../../../../temp/track-flat-demo/plugin.wasm .)
cp backend/plugins/examples/track-flat-demo/manifest.json temp/track-flat-demo/
(cd temp/track-flat-demo && python3 -m zipfile -c track-flat-demo.zip manifest.json plugin.wasm)
```

## 查询与验收

运行 `make mock-upstream`，为开发后端设置 `ROOMUSIC_UPSTREAM_MOCK_URL=http://127.0.0.1:18090`。在支持 `track_search` 的 ROOMusic 实例中预检、安装 `temp/track-flat-demo/track-flat-demo.zip` 并启用此源。只支持既有四项能力的宿主会在预检时拒绝该包。

mock 路径为 `/plugins/track-flat-demo/main/search`。插件把 `title`、`artist`、`album`、`duration_seconds`、`limit` 分别映射到 `song`、`performer`、`record`、`seconds`、`take`。艺人和专辑可传空串，时长可传 0，`limit` 缺省为 10。

用宿主曲目搜索入口向 `plugin:track-flat-demo` 发出查询。

```json
{"title":"潮汐信箱","artist":"纸屿","duration_seconds":180,"limit":10}
```

按上游顺序返回 `42`（《潮线以北》第 3 首）和 `31`（《十年选集》第 8 首）。时长只提供 `duration_seconds: 180`。上游提供是否还有结果的标志，`total` 为本次返回条数，`total_known` 为 `false`。把 `limit` 改为 1 时仅返回 `42`，且 `complete` 为 `false`。按专辑筛选可以只查《十年选集》。空白标题返回码为 1，`/_mock/requests?service=plugins` 中不会出现本次查询的记录。

公开 ABI 与管理接口见[插件开发说明](../../../../docs/plugins.md)。
