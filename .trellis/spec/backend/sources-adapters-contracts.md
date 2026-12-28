# 外部源合同：各适配器

> 从[外部源合同](./sources-contracts.md)拆出，章节编号不变。

## 6. MusicBrainz 适配器

声明：`{ID:"musicbrainz", Name:"MusicBrainz", 三种能力, DefaultEnabled:true, MinInterval:1.1s}`。
发行投影的 `TotalTracks` 取发行层的 `track-count`，旧缓存缺省的零值表示未知。
基础地址 `https://musicbrainz.org/ws/2`，所有请求带 `fmt=json`。

| 方法 | 请求 |
| --- | --- |
| `ReleaseByID` | `/release/<id>`，`inc=recordings isrcs artist-credits labels release-groups media discids` |
| `ReleasesByBarcode` | `/release?query=barcode:<12 位> OR barcode:0<12 位>`，`limit=25`；输入先去掉非数字，13 位且以 0 开头时去掉前导 0；其他长度只查原值 |
| `ReleasesByCatalog` | `/release?query=catno:"…"`，厂牌非空时加 `AND label:"…"`；`limit=25` |
| `ReleasesByDisc` | `/discid/<本地算出的 disc ID>?toc=…&cdstubs=no`，`inc=artist-credits labels release-groups`；顶层有 `id` 是精确命中，有 `release-count` 是模糊命中；404 为空结果 |
| `SearchReleases` | `/release?query=release:"…" AND artist:"…" AND tracks:<n>`，空的条件不出现；`limit=10` |
| `RecordingByID` | `/recording/<id>`，`inc=artist-credits isrcs releases` |
| `RecordingsByISRC` | `/isrc/<ISRC>`，`inc=artist-credits releases`；输入规范化成 12 位大写，格式不对 `ErrInvalidQuery`；404 为空结果 |
| `SearchRecordings` | `/recording?query=recording:"…" AND artist:"…"`，有时长时加按结构容差反推的毫秒区间 `dur:[下界 TO 上界]`；`limit=10` |
| `ArtistLinks` | `/artist/<id>`，`inc=url-rels`，从 wikidata、wikipedia 关系投影 Q 号与中文、英文条目标题 |
| `ArtistByID` | `/artist/<id>`，`inc=aliases` |
| `SearchArtists` | `/artist?query=artist:"…"`，`limit=10` |

- 录音名字查询和程序结构核对共用 `sources.MatchDurationToleranceSeconds`（5 秒）和 `sources.MatchDurationToleranceFraction`（外部时长的 2%），取较大值。查询从本地时长反推区间，边界向外取整到毫秒。
- 查询词放进引号前转义 Lucene 的特殊字符。没有任何条件的查询返回 `ErrInvalidQuery`，不出站。
- MBID 只校验 36 位的 UUID 外形并转小写（真实数据里有版本位为 3 的），不合法返回 `ErrInvalidQuery`。
- `DiscID(DiscTOC)` 是纯函数：首轨号 1、末轨号、lead-out、99 个轨偏移（不足补 0）按大写十六进制拼接后做 SHA-1，
  Base64 并把 `+ / =` 换成 `. _ -`。TOC 的偏移单位是 CD 帧（1/75 秒），含 150 帧 lead-in；1 到 99 轨、偏移严格递增、lead-out 大于最后一轨。
- 实体级接口 `Lookup(entity, mbid, inc)` 与 `Search(entity, query, limit)` 返回 `Entity`（外部响应里用得上的字段的并集），
  只给管家的两个工具用：它们是 MusicBrainz 专用工具，自由查询串与 include 列表表达不成中立的能力。
- 结构校验：按 ID 读取的结果必须有 `id`；带曲目表读取发行时每张碟必须有 `tracks`，只有声明曲数为 0 的碟（下载卡、没有曲表的视频碟）可以不给；光盘接口另要求碟位置、声明曲数和每首的位置、曲目与录音编号。列表结果的每一项必须有 `id`。不满足的 200 不进缓存。
- **编号合并**：条目合并后，按旧编号查询返回 301 到新编号。客户端只跟随一跳，且目标须与配置的基础地址同协议、同主机、同有效端口、路径在基础路径之下。缓存按最初请求的地址保存，命中时没有跳转信息，所以只看正文：正文编号与请求不同，但是合法 UUID，就视为已合并；不是合法 UUID 仍是坏响应。发行、录音、艺人（包括 `Lookup` 的其他实体）沿用请求的编号（小写），发行快照按请求的编号保存；发行组返回正文里的现用编号，调用方拿它和发行里嵌套的组编号比较。正文里嵌套的编号总是现用编号。调用方不再比较返回编号与请求编号。
- `ReleaseFieldValues` 由调用方传入“厂牌或目录号是占位写法”的判断（`catalog/metadata.MissingLabelValue`：`none`、`[none]`、`n/a`、`[no label]`、`no label`，不分大小写），本包不依赖 `catalog`。
- **没有对真实服务核实的两点**（父任务收尾的真实试用里核对）：条码的 `OR` 写法；`/isrc/` 的返回结构（按服务端源码写）。

## 7. Cover Art Archive 适配器（子任务 B2）

声明：`{ID:"coverartarchive", Name:"Cover Art Archive", [cover_art], DefaultEnabled:true, MinInterval:1s}`。基础地址 `https://coverartarchive.org`。
它的每个端点都是三跳：`coverartarchive.org` 307 → `archive.org` 302 → `*.archive.org` 200（第三跳的主机名不固定）。

适配器有两个请求器：

| 用途 | 限速器 | 重定向的放行范围 | 缓存 |
| --- | --- | --- | --- |
| 清单 | **MusicBrainz 的限速器**（`sources.DefaultLimiter(musicbrainz.Declaration())`；`Options.ManifestLimiter` 可注入） | 至多 5 跳；主机是 `coverartarchive.org`、`archive.org` 或 `*.archive.org`，且路径以 `/index.json` 结尾 | 200 存 30 天，404 存 1 天 |
| 图片 | 本源自己的限速器（`Options.Limiter` 可注入） | 至多 5 跳；主机同上，路径不限 | 不缓存响应；有数据目录时使用失败记忆 |

- `Covers(target)`：`GET <base>/<release|release-group>/<mbid>/`。MBID 校验 UUID 外形并转小写（大写会被服务拒绝），不合法 `ErrInvalidQuery`。
  结构校验只有一条：顶层 `images` 是数组。`id` 接受数字或字符串；`ReleaseID` 取顶层 `release` 地址的最后一段；`thumbnails` 是 null 时保持 nil。
  404 是空切片，不是错误。
- `FrontCover(target)`：用 `sources.FrontImage` 选（程序层下载前查标记也用它，保证选的是同一张）——只在 `ID` 非空的项里选，`front` 为真的第一张，没有则类型含 `Front` 的第一张，都没有 `ErrNotFound`。
  清单没给 `ReleaseID` 时：目标是 release 就用目标的 ID，目标是 release group 则 `ErrNotFound`。
- 下载地址**由适配器自己拼**，不用清单里的地址（旧清单里是 `http://`）：`<base>/release/<ReleaseID>/<ID>-1200`，404 依次试 `-500`、`-250`、
  不带后缀的原图。每一档上限 16 MiB（与 `catalog/artwork` 的上限相同）。原图的 `Content-Type` 是 `application/pdf` 或内容以 `%PDF` 开头时视为没有。
  四档都 404 是 `ErrNotFound`；非 404 的失败原样返回，不再试下一档。缩略图恒为 JPEG；1200 档可能尚未生成。
- **限速的取法**：MusicBrainz 相邻请求至少间隔 1.1 秒，封面清单使用 Cover Art Archive 的限速器。图片的第一跳也经过 MetaBrainz 的网关，所以对这个网关合计每秒 2 次；
  Cover Art Archive 的文档写明目前没有限速规则，这一点是明确接受的。
- 管家的 `get_music_metadata` 带 `cover-art` 时调用同一个适配器的 `Covers`（见[管家联网合同](./steward-web-contracts.md)）。
- 没有对真实服务核实的：合并过的发行、缺失的缩略图、archive.org 一侧的限流返回码（父任务收尾的真实试用里核对）。

## 8. LRCLIB 适配器（子任务 B2）

声明：`{ID:"lrclib", Name:"LRCLIB", [lyrics], DefaultEnabled:true, MinInterval:1s}`（文档的上限是带应用标识的 User-Agent 每分钟约 90 次）。
基础地址 `https://lrclib.net`，不跟随重定向。

| 方法 | 请求 | 说明 |
| --- | --- | --- |
| `LyricsFor` | `/api/get?track_name=&artist_name=`，专辑非空加 `album_name`，时长在 1–3600 秒内加 `duration` | 标题或艺人为空 `ErrInvalidQuery`；404 是 `ErrNotFound`（缓存 1 天）；结构校验：有数字 `id` |
| `SearchLyrics` | `/api/search?track_name=`，艺人、专辑非空时加 `artist_name`、`album_name` | 标题为空 `ErrInvalidQuery`；至多 20 条；结构校验：顶层是数组、每项有 `id` |

- 外部的精确查询是“规范化后全等”加时长 ±2 秒：只处理 ASCII 标点与大小写，简繁体、全角标点、专辑名的写法差异都会导致查不到。
  怎样放宽（去掉专辑、改用搜索再按时长筛选）由调用方决定，不在适配器里。
- 纯音乐的记录 `Instrumental` 为真，两份歌词都是空串。

## 8a. AcoustID 适配器（子任务 B3）

声明：`{ID:"acoustid", Name:"AcoustID", [fingerprint_lookup], DefaultEnabled:true, MinInterval:334ms, Keys:[user]}`；没有内置应用密钥的构建为 `Keys:[application, user]`。
条款：每秒不超过 3 次；仅限非商业免费；每个应用注册自己的应用密钥；2027-01-01 起在 acoustid.org 注册的应用查询还必须带用户密钥（上游 2026-11-19 公告）。
按上游推荐的做法（ADR 0006 决策记录“AcoustID 内置应用密钥”）：ROOMusic 作为一个应用注册，发布镜像内置这个应用的密钥，管理员只填自己的用户密钥。基础地址 `https://api.acoustid.org`，不跟随重定向。

- **内置应用密钥**：未初始化的包级 `var bundledClientKey string`，由链接参数 `-X …/sources/acoustid.bundledClientKey=` 注入（见[部署环境合同](./deployment-environment-contracts.md)）；
  仓库与测试构建里为空，即“没有内置”。有内置时表单的 `client` 用它，不读管理员的应用密钥；库里早先存的 `application` 一行保留、不读不显示，
  `DELETE …/keys/application` 返回 404，换回没有内置的构建时照旧生效。
- **内置密钥被拒**（有内置时码 4、17）：管理员无法修复。客户端在本进程内记下（`BundledKeyRejected()`），只在第一次记 error 级日志
  `sources.acoustid.bundled_key_rejected`（不含密钥），这次仍返回 `InvalidKeyError{Name:"application"}`；闸门不标任何一把（`application` 不在声明里），
  源随之以 `bundled_key_rejected` 不生效，直到换上新镜像重启。

- 请求：`PostForm` 到 `/v2/lookup`，表单恰好六项：`client`（应用密钥）、`user`（用户密钥）、`duration`（整首时长，整数秒）、`fingerprint`、
  `meta=recordings releases`、`format=json`。`Options.Keys(ctx)` 每次出站前取声明里的密钥。
- 映射：只接受 `status=ok`；去掉没有录音的结果；录音按 ID 去重，取最高分；发行带回曲目数与碟数。
- 错误：HTTP 429 或码 14、HTTP 503 或码 13、码 5 → 退避重试，用尽 `ErrTryLater`；码 3、8 → `ErrInvalidQuery`（识别按该发行的错误计次）；
  码 4、17 → `InvalidKeyError{Name:"application"}`（有内置时另见上文）；码 6 → `InvalidKeyError{Name:"user"}`；其余 → `ErrTryLater`。
- 密钥状态的回写（`unchecked`→`valid`、某一把→`invalid`）由闸门做，见[自动整理合同第 7.1 节](./curation-admin-contracts.md#71-表和源闸门)；缓存命中不验证密钥。

## 8b. 艺人资料的来源

`ArtistLinkFinder.ArtistLinks(ctx, links)` 补全 `ArtistLinks` 中的 MBID、WikidataID、CommonsFile、WikipediaZH 和 WikipediaEN。两个 Wikipedia 字段存条目标题。程序层调用 `ArtistImageFinder.ArtistImage(ctx, links)` 取得图片字节、条目 ID 与署名，调用 `ArtistBioFinder.ArtistBio(ctx, links, lang)` 取得纯文本、条目 ID、语言与署名。署名含来源、原页面链接，以及来源给出的作者、许可、许可链接。

| 来源 | GET 请求 | 能力 | 最小间隔 |
| --- | --- | --- | --- |
| Wikidata | `/w/api.php`，按 P434 搜索，按 Q 号读取艺人身份或 P18、中英文 sitelinks | `artist_lookup` | 1 秒 |
| Wikimedia Commons | `/w/api.php`，`prop=imageinfo&iiurlwidth=960`，再下载返回的缩略图 | `artist_image` | 1 秒 |
| Wikipedia | `https://{zh,en}.wikipedia.org/api/rest_v1/page/summary/<标题>` | `artist_bio` | 1 秒 |
| Fanart.tv | `/v3/music/<MBID>`，再下载头像 | `artist_image` | 1 秒 |
| TheAudioDB | `/api/v1/json/<密钥>/artist-mb.php?i=<MBID>`，取图时再下载头像 | `artist_image`、`artist_bio` | 2 秒 |

### Wikidata

无 Q 号时用 `list=search` 和 `srsearch=haswbstatement:P434=<MBID>`，唯一匹配才继续。按 Q 号用 `action=wbgetentities&props=claims|sitelinks&sitefilter=zhwiki|enwiki` 查询。P18 跳过 deprecated，优先 preferred，再取第一张普通照片。使用与维基百科、Commons 相同的维基媒体策略，每个来源同时最多一个请求，带项目 User-Agent 和 `Accept-Encoding: gzip`。429 和 503 遵循[第 4 节](./sources-contracts.md#4-调用的两种身份)的短重试预算与 Retry-After。

按 Q 号预览身份使用 `action=wbgetentities`，`ids` 只传一个符合 `^Q[1-9][0-9]{0,11}$` 的 Q 号，`props=labels|aliases|descriptions|claims`，`languages=zh|en|mul|zh-hans|zh-cn|zh-hant|zh-tw|ja`。名称和描述分别按请求语言顺序选第一个非空值，其他名称和别名参与本地比较。没有名称时，Wikidata 预览显示 Q 号，MusicBrainz 预览显示 MBID。读取声明中未弃用的 P31（实体类型）和 P434（MusicBrainz 艺人 MBID）。唯一的 P434 可作为同时写入的 MusicBrainz 对应。艺人姓名的一致性在本地比较，请求只外发条目 ID、语言及字段选择。开发 mock 支持同一组字段，Q900005 提供无 P434 且有 Commons 图片与中文维基百科条目的合成样本。

### Wikimedia Commons

`titles=File:<文件名>`、`iiprop=url|size|mime|extmetadata`、`formatversion=2`。许可取 LicenseShortName，为空时跳过下载。作者从 Artist、Attribution、Credit 依次选取并清理 HTML，页面链接取文件描述页，许可链接取 LicenseUrl。只下载查询返回的 960 宽度档。下载地址与各次跳转在本源主机、upload.wikimedia.org、thumb.wikimedia.org 和配置的 mock 主机范围内检查，最大 16 MiB。

### Wikipedia

中文请求和它的跳转都带 `Accept-Language: zh-cn`。两种语言各自只可跳到同语言的官方主机或配置的 mock 主机。导语取 extract，消歧义页跳过。记录页面链接、语言和 CC BY-SA 4.0 许可链接。简介清理 HTML、数字脚注与多余空白，取首个非空导语段，最多 4000 个 Unicode 码点。

### Fanart.tv

选择 artistthumb 中 likes 最大的一张，同票取第一张。保留图片 ID 与艺人原页面链接。API 请求头 api-key 是管理员填写的 project，缺省时读取发布时链接参数 `-X …/sources/fanarttv.bundledProjectKey=` 注入的项目密钥。client-key 来自可选的 personal。仓库 secret `fanarttv_project` 可选，发布缺少它会打印警告。管理员与构建均无项目密钥时为 `key_missing`。图片下载与重定向限于 webservice.fanart.tv、assets.fanart.tv 和配置的 mock 主机。图片请求与跳转不带密钥头。

内置项目密钥被拒绝时，进程记录 `bundled_key_rejected`。管理员填写项目密钥后，闸门改用所填密钥的状态。

### TheAudioDB

管理员填写 api_key 后可用。出站前读取密钥并放入 URL 路径，缓存键使用未填密钥的地址。图片取 strArtistThumb，用地址的 SHA-256 标识图片，简介取 strBiographyCN 或 strBiography，使用艺人条目 ID 标识同一来源条目。两种资料的来源链接均使用艺人原页面。下载与重定向限于 theaudiodb.com、www.theaudiodb.com、r2.theaudiodb.com 和配置的 mock 主机。

## 8c. 专辑介绍的来源（0190）

能力 `album_description`（`sources.ReleaseDescriptionLookup`），默认先后为维基百科、TheAudioDB，之后是声明该能力的插件。只有带 MusicBrainz 发行组 MBID 的发行版本查询内置来源；没有发行组的版本只问插件。

- `ReleaseLinkFinder.ReleaseLinks(ctx, links)`：MusicBrainz 用 `release-group/<MBID>?inc=url-rels` 取 wikidata 与 wikipedia 两种关系（与艺人共用 `urlRelLinks` 解析）；Wikidata 没有 Q 号时用 `haswbstatement:P436=<发行组>` 搜索，要求恰好一条，并复核 P436 确实含该 MBID，给出 Q 号时同样复核，再取 zhwiki、enwiki 的 sitelinks。只在维基百科启用时查链接，同一发行组的查询走缓存。
- `ReleaseDescriptionFinder.ReleaseDescription(ctx, links, lang)` 返回与艺人简介相同的 `{ID,Text,Lang,Attribution}`：
  - 维基百科与艺人共用 `summary(lang, title, expectQID)`：跳过消歧页，返回语言须等于请求语言；有 Q 号时 `wikibase_item` 须相同（防止跳到艺人或单曲条目），没有时标题规范化后须相同。
  - TheAudioDB 请求 `/api/v1/json/<密钥>/album-mb.php?i=<发行组 MBID>`，要求 `strMusicBrainzID` 一致；中文取 `strDescriptionCN`，英文取 `strDescription`；条目 ID 为 `idAlbum`，来源链接 `https://www.theaudiodb.com/album/<idAlbum>`，没有许可。`prepare()` 对艺人与专辑两种文件名通用地插入密钥。
- 文本一律经过 `BioText`：首个非空段、去数字脚注、最多 4000 个码点。
