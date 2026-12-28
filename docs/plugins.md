# 数据源插件开发

数据源插件在自己的工程中把上游格式转换成 ROOMusic 的公开字段。宿主按来源查询曲目、专辑候选与曲表。自动整理使用封面、歌词、艺人图片、艺人简介和专辑介绍时，默认先尝试内置来源，再按安装顺序询问启用的插件。每次调用都会创建实例，插件通过宿主访问管理员确认的上游。[示例歌词源](../backend/plugins/examples/lyrics-demo/README.md)

## 清单与打包

zip 根目录放两个普通文件 `manifest.json` 和 `plugin.wasm`。压缩包、解压内容总量各限 32 MiB，清单限 64 KiB。以下清单声明一个通过请求头接收密钥的上游。

```json
{
  "id": "lyrics-store",
  "name": "歌词资料库",
  "author": "资料库维护者",
  "version": "1.0.0",
  "abi": 1,
  "upstreams": [
    {"id":"main","base_url":"https://lyrics.example.org/api","min_interval_ms":1000}
  ],
  "keys": [
    {"name":"api_key","optional":false,"upstream":"main","inject":{"in":"header","name":"X-Api-Key"}}
  ]
}
```

插件标识匹配 `[a-z0-9-]{3,40}`，上游标识匹配 `[a-z0-9-]{1,40}`，密钥名称匹配 `[a-z_]{1,32}`。每个标识在对应列表内唯一。`base_url` 是 HTTP(S) 基础地址，可带目录前缀。请求间隔以毫秒计，允许 0 至 86400000。`inject.in` 支持 `header` 和 `query`。密钥值由管理员在设置 › 插件里填写。

用仓库固定的 Go 工具链构建 WASI reactor，导出函数使用 `//go:wasmexport`。在示例目录内构建时，使用 `GOOS=wasip1 GOARCH=wasm mise exec -- go build -buildmode=c-shared -o plugin.wasm .`。打包命令为 `python3 -m zipfile -c plugin.zip manifest.json plugin.wasm`。

识别文件标签的插件可以声明 `"file_ids":[{"key":"plID","formats":["m4a"],"scope":"album"}]`。每个插件最多声明 8 条，每条给出原始键名（最多 64 字节）、至少一种格式和专辑范围。声明此字段的非空列表时，必须同时提供 `file_id_lookup` 和 `album_tracks`。最低 ROOMusic 版本为**含文件编号支持的版本**，旧宿主会在预检时拒收。[声明结构与支持的扩展名](plugins/file-id-lookup.schema.json#/$defs/file_ids)

## ABI 1

清单的 `abi` 必须为 `1`。每个导出函数的签名为 `() -> i32`，通过 Extism PDK 读写 UTF-8 JSON。0 表示成功，1 表示没有匹配，2 表示稍后再试。其他退出码、`SetError` 或结构无效的成功输出都会返回 `invalid_source_response`。单次调用限 10 秒，只计插件执行和等待上游响应的时间，不计排队和上游限速的等待；超时单独报告。成功输出最多 256 KiB。

上游返回 200、内容却要求稍后再试时，应返回 2，ROOMusic 会逐步加长对该插件的等待。插件返回 2 或超时后，ROOMusic 可能立即用最近一次成功的输入再调用一次，用来分清是插件暂时不可用，还是只有这一项有问题。返回 2 时，这次用到的上游响应不留在缓存里，下次会重新请求。

| 导出函数 | 输入字段 | 成功输出字段 |
| --- | --- | --- |
| `describe` | `{}` | `{"capabilities":["lyrics","artist_bio"]}`，与实际能力导出一致 |
| `cover_art` | `kind` 为 `release` 或 `release_group`，以及 `mbid,title,artist`，可选 `album_id` | `url`，可选 `mime` 和回显 `title,artist,album_id` |
| `lyrics` | `title,artist,album,duration_seconds`，时长为整数，可选 `track_id,lyrics_id` | `kind,text,source_url,external_id`，种类为 `synced` 或 `plain`，可选回显 `title,artist,duration_seconds,track_id` |
| `artist_image` | `mbid,name,wikidata`，未知条目号为空 | `url,source_url,external_id`，可选 `author,license,license_url` |
| `artist_bio` | `mbid,name,lang`，宿主分别请求 `zh` 和 `en` | `text,lang,source_url,external_id`，可选 `license,license_url` |
| `album_description` | `release_group_mbid,release_mbid,album_id,title,artist,lang`，宿主分别请求 `zh` 和 `en` | `text,lang,source_url,external_id`，可选 `license,license_url`，没有发行组 MBID 时还须回显 `title,artist` |
| `track_search` | `title`，可选 `artist,album,duration_seconds,limit` | `total,items`，可选 `total_known,complete` |
| `album_search` | `title`，可选 `artist,track_count,limit` | `total,items`，可选 `total_known,complete` |
| `file_id_lookup` | `key,value`，均为字符串 | 同专辑候选，`items` 可为空 |
| `album_tracks` | `album_id`，可选 `cursor,limit` | `album_id,total_discs,total_tracks,complete,source_url,media`，可选 `next_cursor,artwork` |

`artist_bio` 和 `album_description` 每次只返回请求语言的正文，`lang` 必须与输入相同。宿主按语言分别比较来源等级，两种语言都有结果时两份都保存。某种语言已有手写或许可来源的正文时，只需查询另一种语言。两份共用同一 `external_id` 时，标错只撤下指定语言，但以后两种语言都会屏蔽该来源条目。

`artist_image` 和 `artist_bio` 也会按名字调用。此时 `mbid` 是空字符串，`name` 为本地艺人名，图片查询的 `wikidata` 同样为空。插件可用名字查询自身目录，无法确认时返回 1。

提供至少一种能力。`external_id` 标识来源中的稳定条目。插件返回的条目、专辑、艺人和录音等编号最长 128 个字符，按 Unicode 码点计。整理采纳插件资料时，用编号关联撤销和抑制。URL 使用 HTTP(S)，最长 2048 字节。图片下载地址须属于已声明的上游基础路径，宿主下载并校验图片。简介经宿主去 HTML、取首段并限制为 4000 字。歌词文本最多 64 KiB、2000 行，同步歌词使用 LRC 时间戳。

### 查询专辑介绍

在 `describe.capabilities` 中声明 `album_description` 并导出同名函数。宿主按专辑版本查询，`release_group_mbid` 和 `release_mbid` 分别是 MusicBrainz 发行组和发行编号，`album_id` 是本插件已认出的专辑编号。未知编号传空字符串。`artist` 优先取专辑艺人，缺失时用发行的艺人名。默认在内置来源和插件两组中各先查 `zh`、再查 `en`。管理员调整先后时，宿主按指定顺序逐个来源先查中文再查英文。

当 `release_group_mbid` 为空时，即使已有 `release_mbid` 或 `album_id`，成功输出也必须包含实际命中条目的 `title` 和 `artist`。宿主按封面回显的规则规范化繁简、大小写、标点和空白，两个字段都与本地一致才采纳。无法确认时返回 1。有发行组 MBID 时可省略这两个字段。

输出不得含 NUL。`source_url` 是原页面的 HTTP(S) 地址，最长 2048 字节。宿主去掉 HTML 和 `[1]` 这类数字脚注，取首个非空段落，最多保留 4000 个 Unicode 码点。清理后没有正文的响应无效。

### 扩展支持的版本

`album_search`、`album_tracks`、封面与歌词的可选编号和回显字段由下一个发布版本开始支持，ABI 仍为 `1`。

| 组合 | 行为 |
| --- | --- |
| 旧插件、新宿主 | 原有能力照常可用，未返回的回显字段保持缺失。启用资料核对后，这类资料按未核对处理。 |
| 新插件、旧宿主 | 声明新能力的包会在预检时被拒绝。只实现原有能力的包可以通过预检，返回新回显字段时旧宿主会拒绝该次输出。 |
| 新插件、新宿主 | 从同一插件取得的编号可传回该插件。`album_id` 定位具体专辑版次，`track_id` 定位曲目，`lyrics_id` 取自 `lyric_refs[].external_id`。 |

回显填写实际命中的条目资料。回显的歌词时长以秒为单位，可以带小数。插件需能处理省略编号的查询。请求带编号时，宽松解析输入的旧插件会忽略新增键。

### 按文件编号查询专辑

宿主传入例如 `{"key":"plID","value":"910001"}`。整数标签已经转为十进制文本，文本已去首尾空白，原值至多 256 字节。插件负责解释编号及选择商店。成功时返回与 `album_search` 相同的专辑候选，最多 50 条；查无结果可返回 `{"total":0,"items":[]}`。某条格式有误只丢该条。宿主用候选的 `external_id` 调用 `album_tracks` 核对整张曲表。[输入与输出结构](plugins/file-id-lookup.schema.json)

### 按名称查询曲目

在 `describe.capabilities` 中声明 `track_search` 并导出同名函数。宿主向选定的已启用插件发送一次查询。例如 `{"title":"潮汐信箱","artist":"纸屿","limit":10}`。标题为空或全为空白时，插件直接返回 1，出站请求数为零。`duration_seconds` 使用整数秒，0 表示未知。`limit` 缺省为 10，可指定 1 至 50。示例工程分别演示从一行曲目和从一张专辑中取得候选，各自附带编译、打包和查询命令。[扁平曲目目录](../backend/plugins/examples/track-flat-demo/README.md) · [按专辑嵌套的档案](../backend/plugins/examples/track-nested-demo/README.md)
 · [iTunes 示例音乐源](../backend/plugins/examples/itunes/README.md)

本版宿主把候选返回给调用方，供后续自动整理接入。每条候选对应具体发行中的一个曲目位置。以下是只有必填资料的成功响应。

```json
{
  "total": 1,
  "items": [
    {
      "external_id": "42",
      "title": "潮汐信箱",
      "artists": ["纸屿"],
      "source_url": "https://catalog.example.org/tracks/42"
    }
  ]
}
```

成功时插件返回的 `items` 有 1 至 `limit` 条。`total` 填来源报告的命中数，未知时填本次返回条数。`total_known` 标明来源是否给了总数，`complete` 标明本次是否已经给出全部命中。没有命中返回 1，暂时不可用返回 2。宿主保留候选的顺序及重复项，并附上实际来源 `plugin:<id>`。两个插件可以各有一条 `42`。同一录音分别收录在原专辑和精选集时，插件给两个版内条目各自的稳定标识。

可选资料缺失就留空，JSON 中可直接省略字段。可选字符串、计数和数组也可分别用空串、0 和空数组表示缺值。可选布尔值未知时省略，来源给出的 `false` 照常填写。具名 ABI 字段不接受 `null`。以下字段按上游实际给出的单位、顺序和精度填写。[完整字段定义](plugins/track-search.schema.json) · [两个版次的完整样例](plugins/track-search.example.json)

| 资料 | 填写位置 |
| --- | --- |
| 版内曲目 | `title,artists,artist_ids,album,album_id,album_artists`。若提供艺人编号，和署名按下标对应，缺一个编号就在该位置填空串。 |
| 位置与时间 | `disc_number,track_number` 从 1 起，`track_number_text` 可保留黑胶印刷号。整版总曲数用 `total_tracks`，每碟曲数用 `release.media[].track_count`。曲目时长用 `duration_seconds` 或 `duration_ms`，录音时长另在 `recording.duration_ms`。 |
| 版次与录音 | `year,release_date` 是当前版次的发行时间，日期可只给年或年月，如 `2024-06`。`release` 带地区、载体、条码和厂牌，厂牌和目录号成对放入 `labels[]`。`release.group` 是发行组，`recording` 是录音。 |
| 人员、作品与编号 | 详细署名用 `artist_credits,album_artist_credits,role_credits`，作品用 `works[]`。公共编号在对应实体的 `identifiers[]` 中写成 `{"scheme":"musicbrainz","value":"…"}` 等形式，AcoustID 条目标识随录音，光盘标识随碟，ISRC 用 `isrc` 或 `isrcs[]`。 |
| 分类、别名与出处 | 单值流派用 `genre`，多值用 `genres[]`。别名可用 `aliases[]` 或带语言的 `localized_aliases[]`。图片、歌词引用与单项出处在 `artwork[],lyric_refs[],evidence[]`。`cover_url` 和图片下载地址须在已声明的上游基础路径内，搜索只返回地址。 |

署名顺序沿用来源，`name` 是这次实际使用的名字，`join_phrase` 属于前一位署名者并保留空格。角色使用 `composer`、`lyricist`、`arranger`、`conductor`、`performer`、`producer` 等值，可在 `detail` 填乐器或具体工种。译名和语言使用 BCP 47（如 `zh-Hans`），书写系统使用 ISO 15924（如 `Hans`）。每个 `evidence[].paths[]` 是相对于当前候选的 JSON Pointer，例如 `/release/labels/0/catalog_number`。

具体发行、录音、发行组、作品和艺人各自持有来源内的编号，以及已知的公共编号。MusicBrainz 各类实体编号都用 `scheme: "musicbrainz"`，由所在对象区分指向。AcoustID 条目标识使用 `scheme: "acoustid"`，艺人对应的 Wikidata 条目使用 `scheme: "wikidata"`。编号值按原字符串传递，保留条码和目录号的前导零。多碟发行可用 `release.media[]` 返回每碟的摘要，`media_complete` 表示是否给齐了这些摘要。

响应及嵌套对象只接受字段定义中列出的键。插件可在候选的 `raw` 对象中附带上游自定义字段，按编码字节最多 8 KiB。宿主将它作为本次调用的不透明附件，不用于判断、日志或模型输入。

曲目和专辑搜索会逐条丢弃格式不合格的候选，保留上游报告的 `total`、`total_known` 和 `complete`。顶层格式错误或返回条数超出限制时，整次调用失败。

### 按名称查询专辑

`album_search` 按具体版次返回摘要。`title` 为空或全是空白时返回 1，出站请求数为零。`artist` 可省略，`track_count` 为 0 或省略表示未知，`limit` 缺省为 10，可指定 1 至 50。每条至少返回 `external_id,title,artists,source_url`，可选署名、版次、发行日期和图片字段复用曲目候选的定义。宿主附上实际插件来源，并保留合格条目的顺序。[字段定义](plugins/album-search.schema.json) · [成功响应样例](plugins/album-search.example.json)

### 按编号读取曲表

`album_tracks` 接收同一插件提供的具体专辑编号。首页省略 `cursor`，`limit` 缺省为 200，表示单页曲目行数。响应的 `album_id` 与输入一致。`total_discs` 和 `total_tracks` 给出整版数量，每碟的 `track_count` 给出该碟总行数，允许一碟分在多页返回。`position` 是从 1 起的碟号，同页碟号唯一。`track_number` 是从 1 起的碟内位置，在同一碟内唯一，印刷曲号另填 `track_number_text`。每行携带标题、版内曲目编号和至少一项署名，可附时长、录音、ISRC、作品及歌词引用。

有下一页时返回 `next_cursor`。仅在读全时返回 `complete:true`，末页可省略游标。宿主最多读取四页，最后一页确认读全且合并后的碟数和曲数都与声明一致时，才用于整版结构判定。任何曲目行格式错误都使该页作废。返回行数与声明曲数不符的页仍可读取，宿主据合并结果判断读全情况。[字段定义](plugins/album-tracks.schema.json) · [成功响应样例](plugins/album-tracks.example.json)

## 宿主函数

两个函数均从 `extism:host/user` 导入。参数指向通过 PDK 分配的 Extism 内存，调用方释放自己分配的输入以及收到的返回块。

- `upstream_fetch(i64) -> i64` 接收一个 JSON 对象，例如 `{"upstream":"main","method":"GET","path":"songs","query":{"title":"潮汐信箱"},"accept":"application/json"}`。只支持 GET。相对路径追加到上游基础目录，查询参数使用字符串映射。可省略方法、查询和 Accept。预检期间仅能查询自身能力。
- 成功出站返回 `{"status":200,"headers":{"content-type":"application/json"},"body_base64":"e30="}`。原始响应体上限为 4 MiB。请求器按上游排队、重试和缓存，并逐次注入密钥。仅回传 Content-Type。宿主失败返回含 `error` 的 JSON，例如 `{"error":"unknown_upstream"}`。插件先检查错误和状态，再解码响应体。
- `log(i64,i64)` 的参数为日志级别和 UTF-8 消息的内存偏移，例如 `info` 与 `已找到歌词`。单次最多 50 条，消息限 1024 字节，日志带插件标识。

## 管理接口

以下路径要求管理员会话，写请求遵循同源校验。接口使用示例见[响应样本](../backend/internal/app/testdata/api-samples/plugins)。

| 方法与路径 | 请求 | 响应 |
| --- | --- | --- |
| `POST /api/v1/admin/plugins/preview` | 原始 zip 或 multipart 的 `file` 字段 | 200，含 `manifest,capabilities,sha256,preview_token` |
| `POST /api/v1/admin/plugins` | `{"preview_token":"预检返回值"}` | 201，已安装的插件，默认 `enabled:false` |
| `GET /api/v1/admin/plugins` | 无 | 200，`{"items":[…]}`，按安装时间排序 |
| `PUT /api/v1/admin/curation/sources/plugin:<id>` | `{"enabled":true}` | 200，源状态、能力、密钥配置状态 |
| `PUT /api/v1/admin/curation/sources/plugin:<id>/keys/<name>` | JSON 对象，`key` 为管理员输入的密钥 | 200，源状态 |
| `DELETE /api/v1/admin/plugins/<id>` | 无 | 204 |

插件列表中的 `dropped_items` 形如 `{"count":1,"first_reason":"/items/1/release_date 字段无效"}`。它记录最近一次成功解码的搜索所丢弃的条目数及第一条原因。没有丢弃时省略该字段，进程重启后重新统计。

预检令牌 15 分钟有效，成功确认后消耗。相同标识的包经确认后替换旧版，开关恢复为关闭，并清除旧密钥。安装目录为数据目录下的 `plugins/<id>/`。启动及每次调用前校验清单和模块，文件变化后停用并返回 `disabled_reason:"hash_changed"`。启动时发现安装记录的清单或能力列表无效，停用该插件并返回 `disabled_reason:"invalid_manifest"`。重新上传和确认后可再次启用。删除插件后，管理员仍可按来源 `plugin:<id>` 撤销其整理记录。
