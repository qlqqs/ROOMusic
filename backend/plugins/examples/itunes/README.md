# iTunes 示例音乐源

`itunes-demo` 是使用 Apple iTunes Search API 的 ABI 1 示例插件，提供 `file_id_lookup`、`album_search`、`album_tracks`、`track_search` 和 `cover_art`。插件无需密钥，需单独构建和安装，ROOMusic 镜像不内置此包。

## 构建与安装

从仓库根目录运行以下命令，使用项目固定的 Go 工具链构建 WASI reactor。zip 的根目录包含 `manifest.json` 与 `plugin.wasm`。

```bash
mkdir -p temp/itunes-demo
(cd backend/plugins/examples/itunes && GOOS=wasip1 GOARCH=wasm mise exec -- go build -buildmode=c-shared -o ../../../../temp/itunes-demo/plugin.wasm .)
cp backend/plugins/examples/itunes/manifest.json temp/itunes-demo/
(cd temp/itunes-demo && python3 -m zipfile -c itunes-demo.zip manifest.json plugin.wasm)
```

以管理员身份打开插件设置，上传 `temp/itunes-demo/itunes-demo.zip`。查看预检显示的能力和上游地址，确认安装后在外部来源中启用。最低 ROOMusic 版本为含文件编号支持的版本。安装接口见[插件开发说明](../../../../docs/plugins.md#管理接口)。

## 接口与限速

`file_id_lookup` 接收 m4a 的 `plID`，依次向 tw、jp、us 请求 `lookup?id=<值>&entity=album&country=<商店>`。在首个命中商店返回 `<商店>:<collectionId>`；全部查空或编号含非数字字符时返回成功的空候选列表。

- Apple 的[搜索参数](https://performance-partners.apple.com/search-api#searching)列出 URL 编码的 `term`、两字母商店代码 `country`、`media=music`、`entity=album` 或 `entity=song`，以及 1 至 200 的 `limit`。插件把标题与艺人拼成查询词。含假名查 `jp`，含汉字且无假名先查 `tw`，无匹配时查 `jp`，其余查 `us`。实测 `cn` 商店未提供音乐目录结果，搜索 Taylor Swift、Adele、周杰伦均返回 0 条。`tw` 商店用简体词可命中繁体结果，也能查到米津玄師等日本艺人。
- [按编号查询](https://performance-partners.apple.com/search-api#lookup)支持 `lookup?id=...` 和按 `entity=song` 请求曲目。插件的专辑编号为 `<商店>:<collectionId>`，搜索候选也在 `raw.store` 记录商店。读取曲表和按编号找封面时沿用编号中的商店。曲表一次取至多 200 首，返回的碟数和曲数齐全时标记为完整。
- [结果字段与歌曲样例](https://performance-partners.apple.com/search-api#understand)给出了专辑与曲目编号、艺人、来源页、曲数、碟号、曲号、流派、毫秒时长和 `artworkUrl100`。上游有 `releaseDate` 时保留日期部分。版权行不填作厂牌。插件不提供条码和歌词。
- `cover_art` 返回实际命中的专辑编号、专辑名和艺人。插件把声明的 `is1-ssl.mzstatic.com` 至 `is5-ssl.mzstatic.com` 图片地址中的 `100x100bb` 换成 `1200x1200bb`，由宿主取图。Apple 的 Search API 文档只说明原始缩略图尺寸，未承诺这一大图地址格式。
- Apple 公布的限制为每分钟约 20 次，数值可能变更。清单为搜索、曲表与封面编号查询共用的接口上游声明 3000 毫秒的最短请求间隔，由宿主执行。没有匹配返回 `1`，HTTP 429、403、5xx 或宿主取数失败返回 `2`，解析失败通过 `SetError` 报告。 [Apple 限速说明](https://performance-partners.apple.com/search-api#notes)

## Apple 使用条款

Apple 将专辑封面和试听片段列为宣传素材。条款要求素材只出现在推广对应内容的页面，放在 Apple 批准、直接链接到该内容商店页面的下载徽章旁，且不得用于独立娱乐或推广其他商品与服务。对歌曲或音乐视频试听还要求标注素材由 iTunes 提供、只流式播放，不下载、保存、缓存或与视频同步。本插件不请求试听。普通曲库封面展示不属于 Apple 在此处列明的宣传用途，使用真实封面须具备相应授权。 [Apple Search API 条款](https://performance-partners.apple.com/search-api#legal)

## 合成数据试用

运行 `make mock-upstream`，给开发后端设置 `ROOMUSIC_UPSTREAM_MOCK_URL=http://127.0.0.1:18090`，然后安装启用示例包。

| 能力 | 输入 | 合成结果 |
| --- | --- | --- |
| `file_id_lookup` | `{"key":"plID","value":"910001"}` | 只在 tw 找到，返回 `tw:910001` |
| `file_id_lookup` | `{"key":"plID","value":"999999"}` | 三个商店均查空，返回空列表 |
| `album_search` | `{"title":"云尺手记","artist":"雾线邮差"}` | `tw:910001`，单碟两首 |
| `album_search` | `{"title":"折霧年表","artist":"霧線郵差"}` | `tw` 无结果，再在 `jp` 找到 `jp:910002` |
| `album_tracks` | `{"album_id":"jp:910002"}` | 两碟各两首，第二碟第一首时长 `238691` 毫秒 |
| `track_search` | `{"title":"倒置航標","artist":"霧線郵差"}` | 曲目 `920005`，位于 `jp:910002` 的第二碟第一首 |
| `cover_art` | `{"album_id":"jp:910002"}` | 大图地址与实际专辑编号、专辑名和艺人 |

模拟接口路由为 `/plugins/itunes-demo/main/search` 和 `/plugins/itunes-demo/main/lookup`。将 `/_mock/scenarios/plugins` 的情景设为 `not_found` 可返回空结果，设为 `rate_limited` 可返回 HTTP 429。通过 `/_mock/requests?service=plugins` 查看请求路径和状态码。
