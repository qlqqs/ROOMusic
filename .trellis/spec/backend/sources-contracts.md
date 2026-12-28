# 外部源合同

本主题分成几份，章节编号沿用拆分前的：

| 文件 | 内容 |
|---|---|
| 本文件 | 1–5 范围、包、声明、身份与限速缓存，9 发给外部的数据，10 测试，第三方插件外部源 |
| [各适配器](./sources-adapters-contracts.md) | 6 MusicBrainz，7 Cover Art Archive，8 LRCLIB，8a AcoustID，8b 艺人资料来源，8c 专辑介绍来源 |

## 1. 范围与触发

M7 子任务 B1（2026-11）把向外部音乐数据源发请求这件事从管家里分出来：出站客户端迁到平台层，新增外部源的共用部分
（`backend/internal/sources`）与第一个适配器 MusicBrainz（`backend/internal/sources/musicbrainz`）。管家的两个音乐资料工具与
后台自动整理共用同一个适配器实例。子任务 B2 加了封面与歌词两种能力、请求器的重定向与取字节，以及 Cover Art Archive、LRCLIB 两个适配器
（见[各适配器](./sources-adapters-contracts.md)）。后台调用方是[自动整理的程序层](./curation-identification-contracts.md)。

新增或修改以下内容时必须阅读并更新本文件：`backend/internal/platform/egress`、`backend/internal/sources` 及其子包、新的外部源、
能力接口、限速、缓存、重试、重定向、外部源的日志。各源的开关、闸门、外部对应与外部封面歌词的存储在自动整理合同的[第 7.1 节](./curation-admin-contracts.md#71-表和源闸门)与[第 3.2 节](./curation-write-contracts.md#32-对应封面和歌词)；
管家工具的输出在[管家联网合同](./steward-web-contracts.md)；标签里的外部标识在[扫描标签合同](./library-scan-tags.md)。

决策依据：[ADR 0006](../../../docs/architecture/adr/0006-auto-curation-and-sources.md) 第 6、8、10 节。

## 2. 包与依赖

| 包 | 职责 | 允许的内部依赖 |
| --- | --- | --- |
| `platform/egress` | 出站 HTTP 客户端与地址策略（原 `steward/egress`，行为不变） | 无 |
| `sources` | 声明、能力接口与中立类型、调用身份、限速器、文件缓存、带重试的 JSON 请求、日志 | `platform/egress`、`platform/buildinfo` |
| `sources/musicbrainz` | 实体级读取与查询、三种能力的实现、disc ID | `sources`、`platform/uuid` |
| `sources/coverartarchive` | 图片清单、选主封面、下载图片字节 | `sources`、`sources/musicbrainz`（只取它的声明，用来共用限速器）、`platform/uuid` |
| `sources/lrclib` | 歌词的精确查询与候选搜索 | `sources` |

导入 `sources` 及其子包的有 `curation`（闸门）、`steward/web`（MusicBrainz 与 Cover Art Archive）与 `app`（装配）。

`sources` 及其子包**不依赖** `curation`、`steward`、`catalog` 与数据库：它们只管怎样向外部问。“现在能不能问”由 `curation.Sources`
（闸门）决定。新增一个源就是在 `sources/` 下加一个子包并在 `app` 里注册，不改调用方。

程序整理通过 `curation.Sources.Order(ctx, capability)` 获取封面、歌词和艺人资料的取用先后。`identification` 是整理侧的先后分组，MusicBrainz 默认首位、可与插件一样移动，它的位置只影响外部字段的显示先后；插件由 `album_search`、`track_search` 或 `file_id_lookup` 声明加入。先后列表独立于闸门状态，适配器在使用时仍核对来源许可。存储、管理接口和识别字段的取值规则见[自动整理合同](./curation-artist-contracts.md#63-外部来源先后)。

艺人资料的五个子包及其请求见[第 8b 节](./sources-adapters-contracts.md#8b-艺人资料的来源)。它们依赖 `sources`，其中按 MBID 请求的 Wikidata、Fanart.tv 与 TheAudioDB 还依赖 `platform/uuid`。

## 3. 声明与能力

```go
type Declaration struct {
    ID             string        // 内置源 ^[a-z0-9._-]{1,64}$，插件为 plugin:<id>；与操作记录 origin.provider 是同一个标识
    Name           string
    Capabilities   []Capability  // release_lookup | recording_lookup | artist_lookup | cover_art | lyrics | fingerprint_lookup | artist_image | artist_bio | album_description
    DefaultEnabled bool
    OptionalKeys   []string      // Keys 中可以缺省的密钥名
    MinInterval    time.Duration // 全实例两次出站的最小间隔
    Keys           []string      // 需要管理员填写的密钥名（有序）；各源名称与是否必填见对应来源小节
}
```

发行、录音、艺人、封面和歌词的窄接口为`ReleaseFinder`（按 ID、条码、厂牌编号、光盘目录、标题艺人曲目数）、`RecordingFinder`（按 ID、ISRC、标题艺人时长）、
`ArtistFinder`（按 ID、名字）、`CoverFinder`（`Covers` 读图片清单、`FrontCover` 选出主封面并下载）、`LyricsFinder`（`LyricsFor` 精确查询、
`SearchLyrics` 候选）。程序层只面向这些接口与中立类型（`Release`、`Track`、`Recording`、`Artist`、`Credit`、`DiscTOC`、`DiscMatch`、
`CoverTarget`、`CoverImage`、`CoverFile`、`LyricsQuery`、`Lyrics`）。

- `Release.Complete` 为真表示来自按 ID 读取，带曲目表；查找与搜索的结果只有每张碟的 `TrackCount`，要曲目表得再按 ID 读取。
- `DiscMatch.Exact` 为真表示 disc ID 命中；为假是按时长的模糊结果（至多 25 条，不知道是否被截断）。两者的可靠程度差别很大，不能混用。
- 搜索的 `score` 不进入中立类型：它只是一次结果内的相对排名。
- 条码与 ISRC 在外部都不唯一，返回的是列表。
- `CoverImage.ReleaseID` 是图片实际所属的外部发行（release group 的清单由它指明来源，合并过的发行由它得到新 ID），清单没给时为空；
  `ID` 是源里的图片编号，规范成十进制数字串，不是数字时为空（这一项仍然返回，只是不能下载）。
- `sources` 不校验图片内容：它只保证字节数不超过上限、来自放行的主机。格式与宽高由落库的一方（`catalog/artwork`）校验。
- `Lyrics` 原样转达外部的记录：同步与纯文本两份文本、纯音乐标志、记录自己的标题、艺人、专辑与时长。取舍（时长筛选、写法差异）不在适配器里。
- 指纹识别（B3）：`FingerprintFinder.LookupFingerprint(ctx, Fingerprint{Value, DurationSeconds})` 返回 `[]FingerprintMatch{ID, Score, Recordings}`；
  `FingerprintRecording` 带 `ID`、`Title`、`LengthMS`、`Artists`、`ReleaseIDs` 与 `Releases`（`FingerprintRelease{ID, Title, Date, Country, Artists, TrackCount, MediumCount}`，
  后两项外部没给时为 0）。录音可能是外部已合并掉的旧 ID，调用方要用 MusicBrainz 按 ID 读回正式数据再判定。
- 密钥错误：`*InvalidKeyError{Name}`，`errors.Is(err, ErrInvalidKey)` 成立；`Name` 指出是哪一把（闸门只把那一把标为无效）。

## 4. 调用的两种身份

没有标记的调用是**对话**（管家工具）；`sources.WithBackground(ctx, permit)` 标成**后台**。`permit` 是放行回调，
在调用开始时、读缓存之前、每次出站之前（排队之后、每次重试之前）各调用一次，返回错误时这次调用以该错误结束，不出站。

| | 对话 | 后台 |
| --- | --- | --- |
| 限速排队 | 优先；排队超过 10 秒返回 `ErrRateLimited` | 让对话先走；一直等到轮到或 ctx 结束 |
| 503、429 | 请求内短重试，用尽返回 `ErrUnavailable` | 相同短重试，用尽返回 `ErrTryLater` 并携带恢复时刻 |
| 暂时网络错误 | `ErrUnavailable`。管家查询 MusicBrainz 首次快速断线时，在当前请求内补发一次 | 原有指数退避加抖动，单次至多 60 秒，最多重试 4 次；队列连续两次失败进入来源冷却 |
| 其他非 200（404 除外）、响应结构不对、地址策略拒绝 | `ErrUnavailable` | `ErrTryLater`，不重试 |
| 单次请求时限 | 管家查询 MusicBrainz 45 秒，其他 `GetJSON` 20 秒，`GetBytes` 60 秒 | `GetJSON` 20 秒，`GetBytes` 60 秒 |
| 响应读取上限 | `GetJSON` 2 MiB | `GetJSON` 8 MiB，`GetBytes` 由调用方给 |
| 失败的进程内记忆 | 不读不写，每次都真实尝试 | 普通后台请求用尽后记 5 秒，遇到更晚的上游恢复时刻则记到该时刻；队列使用共享来源冷却 |

503、429 含首次最多尝试 5 次。等待从 300 ms 起翻倍，上限 3 秒，重试总预算 10 秒。有效的 `Retry-After`（秒数或 HTTP 日期）优先，等待超出剩余预算时交回调用方。每次重发都重新取得来源许可，遵守 ctx 取消。模型线索每项最多 15 次实际首发，预算在请求构造完成、准备出站时扣除。缓存命中、429/503 的短重试和 HTTP 跳转不再扣项级预算；每一跳仍检查来源开关。队列连续失败从 5 秒起翻倍，最长 3 分钟，以较晚的上游恢复时刻为准。出站成功（包括有效空结果与 404）清零，缓存命中保留来源状态。单独设了 `QueueSource` 的 `Requester`（插件上游）只开窗口，由插件层按整次调用用 `QueueRecovered` 宣布恢复。`QueuePolicy.Works` 重发来源最近一次成功的请求，用来分清是来源还是单项的问题，规则见[整理合同](./curation-contracts.md#43-来源退避单项失败和进度字段)。

哨兵错误：`ErrNotFound`、`ErrRateLimited`、`ErrUnavailable`、`ErrTryLater`、`ErrInvalidQuery`、`ErrInvalidResponse`（识别收到无效响应）、`ErrInvalidKey`（B3，不重试、不缓存、不记失败记忆）。

发行识别与声纹预查将 200 响应的解析或必需字段错误返回为 `ErrInvalidResponse`。AcoustID 业务错误按[第 8a 节](./sources-adapters-contracts.md#8a-acoustid-适配器子任务-b3)分类；无效密钥跳过声纹步骤。

**哪些算“没匹配上”**：只有 `ErrNotFound` 与成功返回的空结果。后台调用不会得到 `ErrUnavailable`；断网、外部繁忙是
`ErrTryLater`，调用方不得把它记成一次失败的尝试。ctx 取消与放行回调的拒绝原样返回，不记入任何缓存。

## 5. 限速、缓存与请求

- **限速器**：默认每个源一个，按 `Declaration.ID` 取，进程内全局；同一进程里构造几个适配器实例都共用它。一个许可串行放行，
  失败后仍按声明的固定间隔发送。同源许可优先级为界面交互、普通识别、本地齐全的低优先识别、艺人资料。两次出站的间隔不小于 `MinInterval`（从发出时起算）；有对话在等时后台不取许可；重试的等待不占许可。
  `sources.NewLimiter(interval, now, after)` 供测试注入时钟。
- **缓存**：`<数据目录>/sources/cache/<源 ID>/<键的前两位>/<键>.json`，键是 `GET ` 加规范化 URL 的 SHA-256。
  文件内容 `{stored_at, expires_at, status, body}`，只存两种结果：200 且结构可用（30 天；空结果 1 天）与 404（1 天）。
  **写入发生在适配器确认结构可用之后**。数据目录为空字符串时不缓存（管家包自己构造的默认实例与部分测试装配）。
  命中缓存不占限速许可。启动时与之后每 24 小时清理过期文件。`body` 固定写在最后，清理只解码到 `expires_at`，读不出时才整份读；删除前在来源锁内再核对一次。
  来源锁只保护失败记忆、写入和删除，查询读文件时不持锁（写入是改名替换，读到的总是完整文件）。读写失败只记日志，按未命中处理。
  这些文件可以随时删除，不进备份；有结果的缓存有效期内，对话读不到外部更新的编辑。
- **请求**：默认用 `platform/egress` 的 `PublicOnly`；`Accept: application/json`（`GetBytes` 由调用方给）；
  实例代理不可用或认证失败时，按暂时网络错误进入既有退避。路由、密码和诊断约定见[全局出站代理合同](./outbound-proxy-contracts.md)。
  User-Agent 为 `ROOMusic/<构建版本或 dev> ( <buildinfo.ProjectURL> )`，不含实例信息。
  客户端工厂的形状是 `func(egress.Options) (*http.Client, error)`，每次出站调用一次并在用完后关闭空闲连接。
- **重定向**：默认不跟随。`Options.MaxRedirects > 0` 时跟随，`Options.AllowRedirect(目标地址)` 决定每一跳是否放行。每一跳之前依次检查：
  egress 自带的协议与次数；目标是 `https`（上一跳本身是 `http` 时允许 `http`，测试用）；不带用户名密码；端口为空、443、与最初请求同主机同端口，或精确匹配配置的 mock 主机和有效端口；`AllowRedirect` 返回真；
  后台的放行回调。任何一项不满足，这次调用以所属身份的失败哨兵结束（同时 `errors.Is(err, egress.ErrDenied)` 成立），**不重试、不记失败记忆**。
  每一跳带 `Accept` 与 `User-Agent`，维基媒体请求还保留 `Accept-Encoding` 和设置过的 `Accept-Language`；当前出站策略对每一跳照常生效；整条跳转链占一个限速许可；缓存键是最初请求的地址；
  日志里的域名是最初请求的域名。包装 `CheckRedirect` 时复制工厂返回的客户端，不原地修改。
  MusicBrainz 只跟随一跳，限配置的 MusicBrainz 地址（用于条目合并后的 301，见[适配器合同第 6 节](./sources-adapters-contracts.md#6-musicbrainz-适配器)）；其他源的跳转规则不变。
- **`GetBytes(ctx, address, accept, maxBytes)`**：取二进制响应，不读写响应缓存；限速、调用身份、放行回调、重试、错误与失败记忆的规则与 `GetJSON` 相同
  （失败记忆同样要求有数据目录）。`Content-Length` 或实际读到的字节超过 `maxBytes` 按“响应结构不对”处理。404 是 `ErrNotFound`。
- **`PostForm(ctx, address, cacheInput, form, decode)`**（B3）：POST、`application/x-www-form-urlencoded`、`Content-Encoding: gzip`；
  `form` 在每次出站前（含每次重试）调用一次重新取表单（密钥在这里读，换了密钥的重试用新值），请求体每次重新压缩。
  缓存键是 `POST ` 加规范化 URL、NUL、`cacheInput`：`cacheInput` 只含决定结果的参数（AcoustID 是时长与指纹，**不含密钥**）。
  `decode(status, body)` 收到包括非 200 在内的响应，返回 `(empty, retry, err)`：`err == nil` 才写缓存（有效期规则同 `GetJSON`）；`retry` 为真按后台的重试规则退避；
  其余错误原样返回。GET 的缓存键不变（`GET ` 加规范化 URL），已有缓存文件继续有效。
- **日志**：出站结束记 `sources.request.finished`（源、域名、耗时、HTTP 状态或固定错误码、第几次尝试）；缓存命中记
  `sources.cache.hit`（源）；缓存读写失败记 `sources.cache.error`。**不记**查询词、URL 路径与查询串、响应内容。

## 9. 发给外部的数据

| 源 | 发出的内容 |
| --- | --- |
| MusicBrainz | 外部 ID、条码、厂牌与编号、ISRC、标题与艺人的查询词、曲目数、发行年份、由各轨时长推出的光盘目录 |
| Cover Art Archive | 外部 ID |
| Wikidata | MusicBrainz 艺人 MBID 或 Wikidata 条目 ID |
| Wikimedia Commons | Commons 文件名、960 宽度档及文件缩略图地址 |
| Wikipedia | 语言与条目标题 |
| Fanart.tv | MusicBrainz 艺人 MBID、项目密钥及已填写的个人密钥、所选头像地址 |
| TheAudioDB | MusicBrainz 艺人 MBID、管理员填写的 API 密钥及所选头像地址 |
| LRCLIB | 曲目标题、艺人、专辑名、时长 |
| AcoustID | 由音频本地算出的声学指纹、整首时长，以及应用密钥（发布镜像里是 ROOMusic 内置的，标识这个应用；没有内置的构建是管理员填入的）与管理员填入的用户密钥（标识管理员在 AcoustID 的账号） |

不发送音频、文件路径与实例标识。外部返回的内容一律是不可信文本，进入模型之前按管家的规则加来源标记。

## 10. 必需测试与断言点

| 断言点 | 位置 |
| --- | --- |
| 限速：间隔、对话优先、对话排队超时、后台等待 | `backend/internal/sources` 的限速器用例 |
| 缓存：三种有效期、不落盘的失败、目录为空、目录不可写、结构不对的 200 | `backend/internal/sources/musicbrainz/request_policy_test.go` |
| 重试与错误：`Retry-After`、退避、上限、按调用入口处理断线 | 同上及 `backend/internal/sources/music_read_test.go` |
| 重定向：放行；主机、协议降级、端口、带凭据、次数各自被拒且不重试；每跳的请求头；一条链一个许可；两跳之间放行回调拒绝 | `backend/internal/sources` 与 `sources/coverartarchive` 的用例 |
| `GetBytes`：404、超限、重试、不写响应缓存、失败记忆 | 同上 |
| Cover Art Archive：清单解析、两种目标、选图、四档回退、PDF、两个限速器各自计数、默认装配与 MusicBrainz 共用同一个限速器 | `backend/internal/sources/coverartarchive` |
| LRCLIB：两种请求的参数、字段映射、纯音乐、404、429 的重试 | `backend/internal/sources/lrclib` |
| AcoustID：六项表单与 gzip、间隔、各错误码的分类、两把密钥各自无效、不缓存密钥错误、缓存键不含密钥、映射与去重 | `backend/internal/sources/acoustid`（见自动整理合同 16.7） |
| `PostForm`：经 AcoustID 的用例覆盖（重试、非 200 的分类、缓存）；GET 缓存键不变由现有 MusicBrainz 缓存用例覆盖 | `backend/internal/sources/acoustid`、`sources/musicbrainz` |
| 十个能力方法的请求形式与解析；disc ID 的基准值 | `backend/internal/sources/musicbrainz` |
| 管家工具的输出与错误码不变 | `backend/internal/steward/web` 现有用例 |
| 闸门、源开关接口、外部对应的存储、外部封面与歌词的写入与撤销 | 见自动整理合同的[第 7.1 节](./curation-admin-contracts.md#71-表和源闸门)与[第 3.2 节](./curation-write-contracts.md#32-对应封面和歌词) |
| 包依赖方向 | `TestPackageDependencyDirections` |

自动化测试一律用本地的受控服务，不请求真实的外部源；限速、缓存与重试的等待用注入的时钟。

## 外部接口 mock

`ROOMUSIC_UPSTREAM_MOCK_URL` 由组合根读取。设置后，MusicBrainz、CAA、LRCLIB、AcoustID 的基础地址分别追加
`/musicbrainz/ws/2`、`/coverartarchive`、`/lrclib`、`/acoustid`，Tavily 使用 `/tavily/search`。
艺人资料另加 `/wikidata`、`/commons`、`/wikipedia`、`/fanarttv`、`/theaudiodb` 五个前缀，Wikipedia 前缀后接语言段。
这些客户端使用 `PublicOrAllowlist`，额外放行项只有配置地址的主机名（忽略大小写）和有效端口（HTTP 默认 80，HTTPS 默认 443）。
CAA 的清单和图片重定向也接受此主机与端口，清单仍须跳到以 `/index.json` 结尾的地址。其他地址按原来的公网与重定向规则检查。
未配置时沿用各服务的官方地址和 `PublicOnly`。管家的模型端点、SearXNG 和网页读取各自沿用原策略。

## 第三方插件外部源

安装的插件声明为 `plugin:<id>`，默认关，声明能力取自经校验的 describe，密钥名称、上游地址、最小请求间隔来自清单。四种媒体查询能力沿用本包接口。插件宿主的 GET 在 Requester 中使用 4 MiB 响应上限、按 Accept 区分的二进制缓存与真实出站前的密钥注入。启用 mock 后按插件和上游标识拼接替换路径。见[插件合同](plugin-contracts.md)。

## 程序识别规则 108

程序识别按[自动整理合同第 2.2 节](./curation-identification-contracts.md#22-查询顺序)的顺序分开查询。目录号和厂牌应命中同一条厂牌记录；按艺人编号的最终查询接收单独 arid。发行名字查询每页 100 条，曲数和年份条件分别用 `tracks` 和 `date`，后续页传 `offset`。每次请求都走来源许可、限速和响应缓存，结果保留上游总数、偏移、返回条数、曲数和碟数。组首发日期只需读 release-group 实体。

来源设置或密钥使来源恢复可用时，设置事务按工作结果中的来源 ID 和步骤重新排队。仅可靠声纹识别的发行在首次入队前也记录 AcoustID 声纹步骤。AcoustID 兼容已有的声纹不可用结果。来源全部停用的队列在进度接口返回停用原因，缺密钥可指明密钥名。字段见[自动整理合同](./curation-contracts.md)。
