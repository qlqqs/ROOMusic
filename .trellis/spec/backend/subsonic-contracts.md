# Subsonic 兼容接口合同

`backend/internal/subsonic` 让 Symfonium、Feishin 等 Subsonic/OpenSubsonic 客户端用 ROOMusic 的账号连接。本文记录骨架（2026-11-25，迁移 0081）的协议外壳、鉴权、登录密码副本、实例开关与网页端设置接口，以及浏览、搜索与封面（§4.1–4.3）、点唱机（§4.4，迁移 0084）、收藏歌单与歌词（§4.5）、播放流与听歌记录（§4.6，迁移 0085），以及播放队列、旧版与按文件夹浏览、流派取歌与扫描（§4.7）和 API 密钥（§5、§6，迁移 0146）。产品裁决见任务 `.trellis/tasks/11-25-opensubsonic-api/` 与 `12-02-subsonic-gaps`。

## 1. 范围与触发

改动以下任一项时先读本文：`/rest/` 路由与分发、响应外壳与错误码、客户端鉴权、密码副本的写入与删除时机、`identity.PasswordObserver`、实例开关、`/api/v1/me/subsonic*` 与 `/api/v1/admin/subsonic`、`subsonic_endpoint` 日志字段与诊断脱敏。

## 2. 包与签名

| 包 | 职责 | 允许依赖 |
| --- | --- | --- |
| `subsonic/protocol` | 请求解析（`.view` 后缀、GET 与 POST 表单、`f`）、外壳、错误码、XML/JSON 双标签编码 | 标准库，可用 `net/http` |
| `subsonic/auth` | 实例开关、客户端凭据校验、成功校验缓存、密码副本写入、成员 API 密钥 | `identity`、`platform/secret`、`subsonic/protocol` |
| `subsonic` | 目录与个人状态到协议实体的转换：`Song`、`Album`、`Artist(…, PersonalState)`，browse、personal、stream 共用 | `catalog`、`subsonic/protocol` |
| `subsonic/httpapi` | `/rest/` 分发与各接口处理器、网页端设置接口 | `catalog`、`identity`、`listening`、`personal`、`platform/uuid`、`platform/httpserver`、`subsonic`、`subsonic/auth`、`subsonic/protocol` |
| `platform/secret` | 实例密钥与 AES-GCM 加解密，从 `steward/secret` 原样移来，密钥文件仍是 `<数据目录>/steward/instance.key` | 无 |

```go
// identity：在已锁定账号的事务里接收已核对或即将生效的密码。
type PasswordObserver interface {
    ObservePassword(ctx context.Context, tx *sql.Tx, userID, password string) error
}
func CheckLogin(ctx, db, throttle, username, source, dummyInput string, cached func(User, string) bool, verify func(User, string) (bool, error)) (User, string, *Attempt, error)
// identity：改密与重置密码的事务里撤销其他能力保管的长期凭据。
type CredentialRevoker interface {
    RevokeUserCredentials(ctx context.Context, tx *sql.Tx, userID string) error
}
func ConfirmPassword(ctx, db, throttle, userID string, tokenHash []byte, password string, onVerified func(context.Context, *sql.Tx, string, string) error) error

// subsonic/auth
func New(db *sql.DB, secrets *secret.Store, throttle *identity.LoginThrottle, logger *slog.Logger) *Service
func (s *Service) Authenticate(ctx, request protocol.Request, source string) (identity.User, error)
func (s *Service) ObservePassword(ctx, tx, userID, password string) error // 实现 PasswordObserver
func (s *Service) RevokeUserCredentials(ctx, tx, userID string) error     // 实现 CredentialRevoker：删除该成员全部 API 密钥
func (s *Service) Confirm(ctx, user identity.User, tokenHash []byte, password string) error
func (s *Service) SetEnabled(ctx, enabled bool) error
func (s *Service) Forget(userID string) // 会话撤销后清这个用户的校验缓存
```

`app` 用 `identityapi.New(...).WithPasswordObserver(subsonic)` 注入，`identity` 不导入 `subsonic`。

```go
// subsonic/httpapi：浏览依赖由 app 注入
type Browse struct {
    Scan          ScanControl // getScanStatus、startScan：library.Service 的 ScanRunning、StartIncrementalScan
    Zones         *zones.Service // 点唱机与播放队列
    Catalog       *catalog.Store
    Personal      *personal.Service
    Listening     *listening.Service
    ReadArtwork   func(ctx context.Context, resourceID string, lookupOnly bool) (mime string, data []byte, err error)
    DataDirectory string
}
func Register(mux *http.ServeMux, service *auth.Service, guard *identity.Guard, version string, browse Browse)

// subsonic：个人状态随实体输出；没有值时对应字段省略
type PersonalState struct {
    StarredAt *time.Time // personal 子任务填写
    Rating    *int       // userRating
}
```

## 3. 数据（迁移 0081）

```sql
subsonic_settings(id smallint PRIMARY KEY CHECK (id = 1), subsonic_enabled boolean NOT NULL DEFAULT true) -- 单行
subsonic_credentials(user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, sealed bytea NOT NULL, updated_at timestamptz NOT NULL DEFAULT now())
TRIGGER invalidate_subsonic_password AFTER UPDATE OF password_hash ON users -- 哈希变化即删该用户副本
-- 0084
subsonic_jukebox_settings(user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, jukebox_zone_id uuid REFERENCES playback_zones(id) ON DELETE SET NULL)
ALTER TABLE playback_zones ADD COLUMN last_played_at timestamptz
```

- 新装与升级的实例都默认开启。
- `sealed` 用实例密钥加密，用途 `"subsonic-password"`，附加数据绑定 userID。解密失败（密钥换了、数据被篡改）视同没有副本。
- 点唱机的选择与密码副本分开存放：改密、开关实例都不影响它；删除播放区时外键把选择清空。
- 触发器覆盖只连数据库的命令行 `reset-password`：副本被删，用户之后要重新登录网页或在账号页确认一次密码。

### 副本写入时机

| 入口 | 行为 |
| --- | --- |
| 网页登录成功、本人改密（成员与管理员）、管理员建用户、管理员重置密码 | 同一事务里先改密码哈希（触发器删旧副本），再经 `ObservePassword` 写新副本 |
| 实例关闭 | 不写 |
| 加密失败（实例密钥读不出或写不进） | 跳过写入，记 Warn `event=subsonic.credential.seal_failed`、`module=subsonic`、`user_id`、`error_kind=secret_unavailable`；入口本身照常成功 |
| 数据库错误 | 原样返回，整个事务回滚 |
| `PUT /api/v1/admin/subsonic {enabled:false}` | 同一事务里删除全部副本 |
| 命令行重置、管家工具改密 | 没有观察者，只由触发器删旧副本 |

本人改密（成员与管理员）和管理员重置密码时，同一事务里还经 `RevokeUserCredentials` 删除该成员的全部 API 密钥（2026-12-20）：
旧密钥立即返回 44，客户端要换新密钥重新配置。命令行 `reset-password` 同样删除（同一撤销实现，见[身份合同](./identity-contracts.md)“命令行恢复”）。

Subsonic 的 `p=` 登录成功**不**补写副本：只有网页入口知道该不该保存。

## 4. 协议外壳与接口

- 路由：mux 只注册 `/rest/`，按去掉 `.view` 后缀的接口名分发；GET 与 POST 表单（体积上限 64 KiB）都接受。
- 外壳：`status`、`version="1.16.1"`、`type="roomusic"`、`serverVersion=<构建版本>`、`openSubsonic=true`。
  - XML 命名空间 `http://subsonic.org/restapi`；
  - JSON 顶层 `{"subsonic-response":{...}}`；
  - `f` 为空或 `xml`、`json`，其他值（含 `jsonp`）返回错误 0。
- 已实现接口：

| 接口 | 响应 |
| --- | --- |
| `ping` | 空外壳 |
| `getLicense` | `license{valid=true}` |
| `getOpenSubsonicExtensions` | 只列已实现的扩展，都是 v1：`formPost`、`songLyrics`、`transcodeOffset`、`indexBasedQueue`、`apiKeyAuthentication` |
| `getMusicFolders` | 一个虚拟文件夹 `id=1`、`name="ROOMusic"` |
| `getUser` | 只能查本人；`streamRole`、`downloadRole`、`jukeboxRole` 为 true，`folder=[1]` |
| `setRating` | `id` 是曲目、专辑组或艺人（`personal.SetRatingByID` 判断类型）；`rating=0` 清除，1–5 设置。缺参数或非整数 → 10，整数越界 → 0，ID 不存在 → 70，失败都不写入。与网页端评分是同一份数据，见 `personal-contracts.md` §9 |

### 4.1 浏览与搜索

专辑的 `name`、`sortName` 和歌曲的 `album` 使用所属发行摘要的 `album_title`。按专辑名称排序时使用代表发行的同一显示名。

专辑的 `artist`、`displayArtist` 与歌曲的 `displayAlbumArtist` 共用代表发行摘要文字，有链接时各艺人的有效主名按身份去重后以 ` / ` 连接，按专辑艺人字段的有效值回退。歌曲的 `artist`、`displayArtist` 取曲目摘要中的主名显示串，保留可匹配的原连接词；`artists[]` 与 `albumArtists[]` 也使用有效主名。歌词精确匹配仍使用此前的曲目字段文字，路径推断使用原有的主名匹配。

ID 直接用 ROOMusic 的 UUID：歌曲是曲目 ID，专辑是专辑组 ID，艺人是艺人 ID。歌曲的 `parent` 与 `albumId` 都是专辑组 ID。`coverArt` 是 `al-<组 ID>` 或 `ar-<艺人 ID>`，歌单是 `pl-<歌单 ID>`。不可用（全部曲目缺失）的专辑不出现在任何列表里。

| 接口 | 读取 | 要点 |
| --- | --- | --- |
| `getArtists` | `catalog.BrowseArtists` | 只列专辑艺人，按网页端艺人列表的首字母分组（`InitialGroup`）；艺人投影重建中返回空索引 |
| `getArtist` | `BrowseArtistAlbums` | 该艺人作为专辑艺人的可用专辑 |
| `getAlbum` | `BrowseAlbumTracks` | 默认版本的全部碟，按（碟、序号）排序；只有碟有标题时给 `discTitles` |
| `getSong` | `LoadBrowseTracks` | 缺失曲目 → 70 |
| `getAlbumList2` | 见下表 | `size` 默认 10、上限 500；`offset` 只计可用专辑 |
| `search3` | `BrowseSearch` | `query` 必填，`""` 与空串都表示全部；三栏各自 `*Count`（默认 20、上限 500）和 `*Offset`。沿用网页端搜索的规范化、别名与 legacy 匹配。艺人投影未就绪时艺人栏为空，不报错 |
| `getRandomSongs` | `RandomTracks` | `size`、`genre`、`fromYear`、`toYear`；只取在场曲目 |
| `getSimilarSongs` | `similar.Service.Query`、`LoadBrowseTracks` | 起点为歌曲、专辑组或艺人 UUID。 `count` 默认 50、上限 500，歌曲起点从结果排除。响应 `similarSongs.song` |
| `getSimilarSongs2` | 同上 | 起点为艺人 UUID，数量同上，响应 `similarSongs2.song`。两个接口在起点待分析、分析不可用或找不到起点时均返回空歌曲列表，待分析时提升起点曲目优先级。见[声音相似曲目合同](./sonic-similarity-contracts.md) |
| `getGenres` | `ListGenres` | 专辑数与歌曲数按有效流派统计 |
| `getArtistInfo2`、`getAlbumInfo2` | 艺人简介与 MusicBrainz ID、专辑 MusicBrainz ID 与介绍 `notes` | 没有资料时返回空对象，不报错。认证后按账号 `users.locale` 选择简介和介绍，NULL 取中文，缺失回退另一语言。`getAlbumInfo`/`getAlbumInfo2` 收到组 id，`notes` 依次按语言、组内可见版本的代表顺序、来源等级选一份。其他版本的首选语言优先于代表版本的另一语言。XML 与 JSON 都用纯文本 `notes` |

| `getAlbumList2 type` | 顺序 |
| --- | --- |
| `alphabeticalByName` / `alphabeticalByArtist` | 标题排序键 / 有效专辑艺人排序键 |
| `newest` | 加入时间新到旧 |
| `random` | 每次请求取新种子，同一请求内稳定 |
| `byYear` | `fromYear`、`toYear` 必填，`fromYear>toYear` 时倒序 |
| `byGenre` | `genre` 必填，按代表版本的流派过滤 |
| `starred` | 收藏时间新到旧（`personal`） |
| `recent` / `frequent` | 最近播放 / 播放次数（`listening.AlbumIDs`）。`recent` 沿 `play_history_user_recent_idx(user_id,played_at DESC,id DESC)` 每批 500 条倒序读取，组首次出现时的时间即组内最后播放时间，凑够 offset+size 个组并读完同一时刻的记录即停；`frequent` 在 `play_history_user_track_idx` 上按曲目计数后连到组聚合，排序与分页在库内完成（2026-12-20，迁移 0193） |
| `highest` | `personal.HighestRatedAlbums`：评分降序，同分按评分时间新到旧，再按组 ID；按批读取，不可用专辑不占位置 |
| 其他值或缺 `type` | 10 |

### 4.2 本人评分

同一响应里的歌曲、专辑、艺人共用一次 `personal.LookupRatings`，按 ID 取回结果（它会去重并统一小写，不能按位置对齐），超过上限时分批（曲目 `personal.TrackLimit`，专辑、艺人各 1,000）。艺人按解析后的锚点取最新评分，规则见 `personal-contracts.md` §9。`search3` 读评分时遇到艺人投影重建（`ErrArtistCatalogPreparing`），只给专辑和歌曲带评分，艺人栏返回空。

### 4.3 封面 `getCoverArt`

- `id` 按前缀找资源：`al-` 专辑封面；`ar-` 艺人图，没有时回退到该艺人一张专辑的封面；`pl-` 本人歌单第一张有封面的组。找不到 → 70，客户端显示自己的占位图。
- `size` 归到五档：0（原图，不缩放）、64、128、256、512、1024（大于 512 一律 1024）。
- 缩放用 `golang.org/x/image/draw` 的 CatmullRom。输出 JPEG（质量 85），原图是带透明的 PNG 时输出 PNG。能读 JPEG、PNG、GIF、WebP。
- 解码与缩放走 `platform/imagefit.Decode`：原图像素总数超过 4096×4096 时直接失败，不解码；全进程同一时刻只解码一张（名额 1，与资料库缩略图、封面校验与外部封面预览共用），等待名额时请求取消立即返回。单次峰值按最坏格式约 450 MiB，见该包注释的核算。
- 缓存在 `<数据目录>/cache/subsonic-art/<资源ID>-<档位>.jpg|png`，先写临时文件再改名；同一键并发只缩放一次（singleflight）。资源 ID 由内容寻址，内容变了键就变，缓存不需要失效。
- 响应头：`ETag` 是 `<资源ID>-<档位>`，命中 `If-None-Match` 返回 304；`Cache-Control: private, max-age=31536000, immutable`。

### 4.4 点唱机 `jukeboxControl`

目标播放区：`subsonic_jukebox_settings` 里选过、且仍属本人的播放区；否则取本人可见播放区里 `last_played_at` 最近的（编组成员自己的播放区不参加）；都没有时返回错误 0“没有可控制的播放区”。所有写操作经 `zones.Service`，与网页端 HTTP 处理器同一组命令，网页端经事件流实时看到。

| `action` | 播放区操作 |
| --- | --- |
| `get` / `status` | 读状态；`get` 另带 `jukeboxPlaylist.entry[]`（歌曲，经 `ratedEntities`；重复曲目各占一位，扫描后缺失的曲目用队列里已有的摘要，下标与网页队列一致） |
| `set` | `replace_queue`（空 `id` 列表时 `clear_queue`），暂停在第一首 |
| `add` | `enqueue` |
| `clear` / `remove index` | `clear_queue` / 下标换算成 `entry_id` 后 `remove_entry` |
| `skip index offset` | `play_entry` 加 `StartPositionSeconds`；省略 `offset` 时从 0 |
| `start` / `stop` | `play` / `pause` |
| `shuffle` | `shuffle_queue` |
| `setGain gain` | 0–1；编组时 `SetGroupVolume`（保留组内比例），否则 `SetVolume`（保留静音状态） |

- 状态字段：`currentIndex`（没有当前项为 -1）、`playing`（播放意图，加载与缓冲中也是 true）、`gain`、`position`（只在实际 `playing` 时按服务端时钟外推，没有当前项为 0）。
- 下标换算：先读队列，按队列版本核对顺序。写入带 `ExpectedRevision`，冲突时重读、重新换算，再写一次；仍冲突返回 0，不留部分写入。
- 局域网设备的认领沿用 `devices` 的规则：本人要有有效的网页会话（浏览器可以关着）。

### 4.5 收藏、歌单与歌词

浏览、收藏、歌单、点唱机输出的实体都经 `ratedEntities`：同一次只读事务里批量读评分（`LookupRatings`）和收藏时间（`LookupFavorites`），填进 `PersonalState{Rating, StarredAt}`，输出 `userRating` 与 `starred`。

| 接口 | 映射 | 要点 |
| --- | --- | --- |
| `star` / `unstar` | `personal.SetFavorites` | `id`、`albumId`、`artistId` 都可重复，至少给一个（否则 10）。先校验全部 ID，有一个不存在整体 70、不写入。整批在一个事务里，实际有变化时收藏 revision 只加一次；重复 star 保留原收藏时间。艺人按收藏的锚点规则：star 保留第一条等价请求的锚点，unstar 去掉本人的全部等价锚点 |
| `getStarred2` | 收藏三张列表 | 与网页端“收藏”一致：保留不可用的专辑、艺人与缺失曲目；艺人的收藏时间取等价锚点里最新的 |
| `getPlaylists` | `personal.Playlists` | 只列本人的；`username` 是别人时 50 |
| `getPlaylist` | `PlaylistTracks` | 别人的或不存在 70；`coverArt` 为 `pl-<歌单 ID>` |
| `createPlaylist` | `Execute` | 没有 `playlistId`：新建，每个请求一个新的随机幂等键（协议没有幂等语义，同名同曲目再建是另一个歌单）。有 `playlistId`：读出当前歌单后 `replace_items` 整体替换 |
| `updatePlaylist` | `Execute` | `name` 改名，`songIndexToRemove`（按原顺序的零基下标）删除后再追加 `songIdToAdd`；改名与曲目变化合为一次 revision。`public`、`comment` 接受但忽略，歌单始终私有 |
| `deletePlaylist` | `Execute` | 读取 `id`，缺失或为空返回 10，UUID 非法、别人的或不存在返回 70，系统歌单返回 50 |
| `getLyricsBySongId` | `catalog.LoadTrackLyrics` | 返回 `lyricsList.structuredLyrics[]`：`lang`（`[lang:]`/`[la:]` 标签，没有时 `und`）、`synced`、`line[{start?, value}]`；纯文本行省略 `start`，同步首行的 0 毫秒保留；没有歌词时空列表 |
| `getLyrics` | `catalog.MatchTrackForLyrics` | 按现有曲目搜索的顺序取标题与艺人规范化后完全一致的第一首，返回可显示行用换行连接的纯文本；匹配不上返回空 `lyrics` |

歌单写入一律“读当前歌单 → 在内存里算出新曲目列表 → 带 revision 的命令”，修改类请求的幂等键由用户 ID 加命令内容（含 revision）算出。`revision_conflict` 时重读、重算一次，仍冲突返回 0，不留部分写入。

`getPlaylists` 和 `getPlaylist` 的每日推荐歌单带 `readonly=true` 与 `validUntil`（下一个实例本地午夜，RFC 3339，含时区偏移）。JSON 使用同名字段，XML 使用歌单元素属性，普通歌单省略两项。系统歌单按账号语言显示“每日推荐”或“Daily Mix”，无账号语言时用中文。`createPlaylist` 和 `updatePlaylist` 的有效请求若带系统歌单的 `playlistId`，返回协议错误 50（`Forbidden`）。见[每日推荐与 AI 歌单合同](./recommendation-contracts.md)。

### 4.6 播放流与听歌记录

- **客户端设备**：鉴权成功后，`/rest/` 的每个请求都按（用户、客户端名 `c`）登记或取回一台 `subsonic` 设备（`zones.EnsureClientDevice`，规则见 `playback-zone-contracts.md`），把它的播放区放进请求上下文。`stream` 用它的设置，并刷新 `last_seen_at`。

`stream` 按顺序取第一个满足的情况：

| 情况 | 输出 |
| --- | --- |
| `format=raw` | 原文件（`playback.OpenSource`）；CUE 分轨用关闭全部处理的设置渲染成 FLAC |
| 直发：设备没有任何处理（`render.HasProcessing` 为假）、源是 FLAC/MP3/AAC(M4A)/Ogg Vorbis/Opus/WAV 且不是 CUE、没有 `timeOffset`、`format` 为空或与源相同、`maxBitRate` 为空或不低于源码率 | 原文件，`http.ServeContent`：支持 Range，强 ETag 用内容指纹；读取经 `playback.LifecycleReader`，应用停机后不再交付字节，HTTP 关停不必等满期限 |
| 其余 | `RenderTrack`：`format` 取 `mp3`/`opus`/`aac`/`flac`；没给时有 `maxBitRate` 或设备音质为有损用 Opus，否则 FLAC。`timeOffset` 秒数作起点。响应带实际 MIME、`Accept-Ranges: none`，先刷出响应头再分块写出 |

- `download`：始终原文件；CUE 分轨同 `format=raw`。
- 两者都发 `Cache-Control: private, no-store`、`X-Content-Type-Options: nosniff`。`estimateContentLength` 忽略。
- 错误：曲目缺失或目录停用 70；`format` 不认识 10；渲染名额用尽 0“服务器忙”（不排队，在写响应头之前返回）；渲染途中客户端断开时中止响应。
- `scrobble`：`submission=true`（默认）经 `listening.RecordTrackAt` 计入听歌记录，播放时长取目录里的曲目时长，客户端给的 `time`（毫秒）作播放时间；幂等键为用户、曲目与 `time` 字符串的 SHA-256，按 UUIDv8 写入，没给 `time` 时按服务器整秒算。重复或并发提交只记一次。`submission=false` 只更新“正在播放”。
- `getNowPlaying`：“正在播放”只存在进程内，按用户覆盖，10 分钟后过期，所有用户都能看到；歌曲经 `ratedEntities`，带请求者本人的评分与收藏。

### 4.7 播放队列、旧版与按文件夹浏览、流派与扫描

| 接口 | 合同 |
| --- | --- |
| `savePlayQueue`、`savePlayQueueByIndex` | 写进调用方 `c` 对应设备的播放区。每项一个 `id`，空值忽略；非空队列必须给 `current`（在列表内）或从 0 开始的 `currentIndex`。下标越界、清空时仍给下标返回 10。`position` 单位毫秒，省略或为空时为 0。没有 `id` 时清空这台客户端的队列。只记状态，播放留在客户端。 |
| `getPlayQueue`、`getPlayQueueByIndex` | `zones.LatestQueue` 在本人所有设备（网页、手机、其他客户端）的非空队列里，按位置保存时间和最近播放时间取最新的一个。返回 `playQueue` 或 `playQueueByIndex`：`username`、`changedBy`（设备名）、`changed`、毫秒 `position`、有序 `entry`；ByIndex 用下标，可区分重复曲目。没有队列时返回空的 `playQueue`，没有当前项。 |
| `getIndexes`、`getMusicDirectory` | 虚拟文件夹 1。根索引按艺人首字母分组，带 `ignoredArticles` 与毫秒 `lastModified`，`ifModifiedSince` 命中时返回空成功外壳。艺人目录的子项是专辑（`isDir=true`、`title`、`parent`）；专辑目录的子项是歌曲，`parent` 为专辑组 ID。ID 与 ID3 接口互通，可直接用于 `stream`、`star`、`getAlbum`。 |
| `getStarred`、`getAlbumList`、`search2` | 复用 ID3 版的查询与分页，外层换成 `starred`、`albumList`、`searchResult2`，专辑按目录子项输出。`star`/`unstar` 的 `id` 可以是曲目、专辑组或艺人的 UUID。 |
| `getArtistInfo`、`getAlbumInfo` | 外层 `artistInfo`、`albumInfo`。前者接受艺人、专辑、曲目 ID，后者接受专辑或曲目 ID，换算到对应实体后与 ID3 版一致。 |
| `getSongsByGenre` | 必填 `genre`；`count` 默认 10、上限 500，`offset` 默认 0，`musicFolderId` 只认 1。按代表发行的流派选在场曲目，顺序稳定，返回 `songsByGenre.song`。 |
| `getScanStatus`、`startScan` | `scanStatus.scanning` 表示是否在扫描，`count` 是在场曲目数。所有成员可读；只有管理员能触发，与网页端“扫描”是同一个手动增量扫描，正在扫描时返回当前状态；普通成员 50。 |

协议依据：[indexBasedQueue](https://opensubsonic.netlify.app/docs/extensions/indexbasedqueue/)、[savePlayQueueByIndex](https://opensubsonic.netlify.app/docs/endpoints/saveplayqueuebyindex/)。

## 5. 鉴权

1. 实例关闭 → 40（先于参数检查，不泄露原因）。
2. 带 `apiKey`：同时带 `u`、`p`、`t`、`s` 任一项 → 43；缺 `v` 或 `c` → 10。按密钥的 HMAC-SHA256 摘要查 `subsonic_api_keys`，查不到、已吊销或成员已停用 → 44。`last_used_at` 至多每分钟更新一次。只带 `p` 和 `t`/`s` 的旧式请求不算冲突，仍按密码登录。依据：[apiKeyAuthentication](https://opensubsonic.netlify.app/docs/extensions/apikeyauth/)、[错误码](https://opensubsonic.netlify.app/docs/responses/error/)。
3. 密码或令牌登录：缺 `u`、`v`、`c` 任一，或既没有 `p` 也没有完整的 `t`+`s` → 10。
4. `identity.CheckLogin`：先查来源限流，再按用户名查未停用的账号，（`p` 方式）再查成功校验缓存，最后占账号核对名额；与网页登录共用同一个 `LoginThrottle` 和计数。
   只有核对失败才计数，同一组正确凭据的并发请求不计失败、不触发锁定或来源暂停；同一账号同时核对的数量有上限，超出的请求排队（规则见[身份合同](./identity-contracts.md)“登录限速”）。
   找不到、停用都返回 40，与密码错误不可区分；被限流返回 0（见第 7 节）。
5. `p`：有 `enc:` 前缀时按 hex 解码（解码失败按密码错误处理），再按 bcrypt 校验。同一来源、同一用户名和密码的并发未命中经 singleflight 合并为一次核对，共享结果；
   共享的核对不随单个请求取消。
6. `t`+`s`：解密副本，计算 `md5(密码+s)`，与 hex 解码后的 `t` 常量时间比较；没有副本或解密失败返回 40，计入失败次数。
7. 成功校验缓存（只用于 `p`）：按用户存 `sha256(当前密码哈希)` 与 `sha256(哈希 + "\x00" + 密码)`，从核对通过起固定 5 分钟过期，命中不续期，每分钟清扫一次。
   查缓存在账号限流之前，命中即通过、不占核对名额，只用先前核对通过的结果，猜测无法借它绕过计数；来源暂停仍先于它生效。
   改密后哈希变化，缓存自然失效；改密、重置和会话撤销后 `Forget`，关闭实例时清空。每个请求仍会查一次账号，停用立即生效。
8. 成功后 `httpserver.SetActor` 记 `actor_id`，用户放进请求上下文。不建会话、不写 cookie，`/rest` 不做同源检查。

## 6. 网页端接口

守卫与严格 JSON 解码同其他 `/me`、`/admin` 接口（未登录 401，成员访问 admin 403，写请求同源检查）。

| 方法与路径 | 输入 | 成功 | 失败 |
| --- | --- | --- | --- |
| GET `/api/v1/me/subsonic` | 无 | `{enabled, ready, username, jukebox_zone_id}`，`ready` 表示副本存在且能解密，关闭时 `ready=false`；`jukebox_zone_id` 没选过或已失效时为 null | 503 |
| POST `/api/v1/me/subsonic/confirm-password` | `{password}` | 204 | 403 `current_password_incorrect`；429 `too_many_attempts` 带 Retry-After；409 `subsonic_disabled`；400 `invalid_input`；加密失败 503 `database_unavailable` |
| GET `/api/v1/admin/subsonic` | 无 | `{enabled}` | 503 |
| PUT `/api/v1/me/subsonic` | `{jukebox_zone_id: UUID \| null}` | 与 GET 相同的对象 | 400 `invalid_input`（严格解码）；404 `not_found`（不存在或不是本人的播放区）；409 `subsonic_disabled` |
| PUT `/api/v1/admin/subsonic` | `{enabled}` | `{enabled}`；关闭时同事务删除全部副本 | 400 `invalid_input`、503 |

成员 API 密钥（迁移 0146，表 `subsonic_api_keys(id, user_id, name, digest UNIQUE, ciphertext, created_at, last_used_at)`；`digest` 是实例密钥派生的 HMAC-SHA256，`ciphertext` 用 `platform/secret` 加密并绑定成员）：

| 方法与路径 | 请求 | 成功 | 错误 |
| --- | --- | --- | --- |
| GET `/api/v1/me/subsonic/api-keys` | — | `{items:[{id,name,created_at,last_used_at}]}`，新建的在前，不含明文 | 401 |
| POST `/api/v1/me/subsonic/api-keys` | `{name}`，去掉首尾空格后 1–64 字 | 201，元数据加 `secret` | 400 `invalid_input`；同源校验 |
| GET `/api/v1/me/subsonic/api-keys/{id}/secret` | — | `{secret}`，随时可以再取 | 404 `not_found`（不存在、已吊销、不是本人的） |
| DELETE `/api/v1/me/subsonic/api-keys/{id}` | — | 204 | 404 `not_found`；同源校验 |

四条路由涉及凭据，在管家工具清单 `steward/apitools` 里登记为排除。

确认密码用 403 而不是 401：前端请求层把 401 当作会话结束。它与成员自助改密的当前密码核对共用限流与计数。样本在 `app/testdata/api-samples/subsonic/`，前端契约测试 `frontend/src/test/api-contract.test.ts` 逐份登记。

## 7. 错误矩阵（`/rest`）

| 条件 | HTTP | `error.code` |
| --- | --- | --- |
| 实例关闭（任何接口，含未知接口） | 200 | 40 |
| 缺少凭据参数 | 200 | 10 |
| 用户不存在、停用、密码错、令牌错、没有副本 | 200 | 40 |
| 来源或账号被限流（2026-12-20 起） | 200 | 0，消息 `Too many failed sign-in attempts. Try again in N seconds`（N 为剩余等待秒数向上取整；N 为 1 时写作 `1 second`）。OpenSubsonic 没有限流专用码；不用 40，免得客户端当成密码错误、要求重新配置 |
| `apiKey` 与 `u`/`p`/`t`/`s` 任一项同时出现 / 密钥无效、已吊销或成员停用 | 200 | 43 / 44 |
| 普通成员 `startScan` | 200 | 50 |
| `getUser` 缺 `username` / 查别人 | 200 | 10 / 50 |
| 浏览接口缺必填参数、数字参数非法或为负、未知 `type` | 200 | 10 |
| 浏览 ID 不是 UUID 或不存在、专辑不可用、没有封面 | 200 | 70 |
| 未知接口 | 404 | 0 |
| 不支持的方法、`f` 值，表单解析失败 | 200 | 0 |
| 数据库等内部故障 | 200 | 0（`Service unavailable`） |

## 8. 日志与隐私

- 请求完成日志的 `route_template` 固定为 `/rest/`；接口名记在 `subsonic_endpoint`，只取已注册的接口名，其他一律记 `unknown`，不回显客户端输入。
- 查询串不进日志（中间件原有行为）。`subsonic` 包内的日志不写 `u`、`p`、`t`、`s` 的值。
- 诊断导出：`subsonic_endpoint` 列为安全字段，`/rest/` 列为安全路由；凭据正则覆盖 `u=`、`p=`、`t=`、`s=`、`apiKey=`。API 密钥的明文和摘要都不进日志、错误信息和缓存键。

## 9. 正确与错误的做法

- **错误**：让副本写入失败中断网页登录。这会让副本这个附带功能拖垮核心入口，实例密钥一出问题，所有人都登录不了网页。
  **正确**：只有显式的确认密码入口在加密失败时报 503，其余入口记 Warn 后跳过（第 3 节）。
- **错误**：在 Subsonic 的 `p=` 登录成功后补写副本。
  **正确**：副本只由网页入口写，管理员关闭后 `p=` 也写不进去。
- **错误**：按位置把 `LookupRatings` 的结果对回本页实体。
  **正确**：它会去重并统一小写，按 ID 建映射再取（§4.2）。
- **错误**：`highest` 先按评分取一页再过滤不可用专辑，导致页面变短、偏移错位。
  **正确**：偏移只计可用专辑，不够一页时继续读下一批。
- **错误**：新建歌单的幂等键只由用户与请求内容算出。同名同曲目的歌单以后再也建不出来，旧歌单删掉后还会返回已不存在的 ID。
  **正确**：新建用随机键；只有带 revision 的修改类请求按内容算键（§4.5）。
- **错误**：改密后靠清缓存来让旧密码失效。
  **正确**：缓存绑定当前密码哈希，哈希一变就不会命中；`Forget` 只是额外的清理。
- **错误**：把“`p` 与 `t`/`s` 同时出现”也判为 43。这会拒绝原来能登录的旧客户端。
  **正确**：43 只用于 `apiKey` 与其他凭据参数混传（§5）。

## 10. 测试

| 用例 | 断言 |
| --- | --- |
| `TestSubsonicProtocolResponseEncoding` | XML/JSON 外壳、命名空间、错误外壳、各接口字段名与类型 |
| `TestSubsonicPasswordCacheExpiryAndBinding` | 5 分钟过期、绑定哈希与候选密码、`Forget`/清空后不命中 |
| `TestPostgreSQLSubsonicAuthenticationAndPayloads` | `p=`、`enc:`、`t+s` 对 `ping.view` 成功，POST 表单，五个接口载荷 |
| `TestPostgreSQLSubsonicProtocolErrors` | 第 7 节错误矩阵 |
| `TestPostgreSQLSubsonicSharesWebLoginThrottle` | Subsonic 失败触发的限流对网页登录生效，反之亦然 |
| 并发与限流（2026-12-20，测试代理补） | 同一组正确凭据 20 个并发请求全部成功、不计失败、不暂停来源；`p` 命中缓存不进限流，并发未命中只核对一次；被限流返回 0 而不是 40 |
| 改密作废密钥（2026-12-20，测试代理补） | 本人改密、管理员重置后旧 API 密钥 44，`p` 缓存命中的请求改用旧密码失败 |
| `TestPostgreSQLSubsonicExistingMembers` | 开启前已有的用户：`p=` 可用且不补写副本，`t+s` 40；确认或重新登录后可用 |
| `TestPostgreSQLSubsonicDisableClearsCredentials` | 关闭后副本表为空、`/rest` 全 40；再开启仍需重新登录或确认 |
| `TestPostgreSQLSubsonicPasswordRotation` | 改密、重置、只改数据库哈希后旧密码三种方式都失败（含缓存期内），新密码 `t+s` 立即可用 |
| `TestPostgreSQLSubsonicDiagnosticsHideCredentials` | 请求日志与诊断导出不含 `p`、`t`、`s` 的值，有 `subsonic_endpoint` |
| `TestPostgreSQLSubsonicSealFailurePreservesIdentity` | 密钥损坏时登录与改密成功、Warn 不含密码与密文，确认密码 503 |
| `TestPostgreSQLSubsonicWebSettings` | 网页端四个接口的守卫与第 6 节状态码，样本录制 |
| `TestPostgreSQLSubsonicMigrationRoundTrip` | 0081 up → down → up |
| `TestPostgreSQLSubsonicPersonal*`、`TestSubsonicPersonalWireEncoding` | §4.5：收藏双向互通与锚点、批量原子性、歌单读写与版本冲突、他人歌单 50/70、歌词三种形态与旧接口匹配 |
| `TestPostgreSQLSubsonicStream*` | §4.6：直发与 Range、均衡后渲染的 PCM 与会话一致、码率、APE/DSF/CUE、`timeOffset`、不控速、断开后进程回收、并发名额、目录停用、客户端设备与网页端设置、scrobble 幂等与正在播放 |
| `TestPostgreSQLSubsonicJukeboxPlaybackAndQueue`、`…GroupGain` | 点唱机各 action 与网页快照、队列、事件流一致；设备与编组音量 |
| `TestPostgreSQLSubsonicJukeboxRecentPlayback`、`…WebSettings` | 自动选择、没有播放区时错误 0、本人隔离；网页端 GET/PUT 状态码矩阵 |
| `TestPostgreSQLSubsonicJukeboxRetriesWithLatestIndex`、`…RejectsPersistentRevisionConflicts` | 冲突后按新下标重试；持续冲突返回 0 且没有部分写入 |
| `TestPostgreSQLSubsonicJukeboxMigrationRoundTrip` | 0084 往返 |
| `TestSubsonicBrowseEntityMapping`、`TestSubsonicBrowseWireEncoding` | 实体映射、可选字段省略、XML/JSON 编码 |
| `TestSubsonicBrowseProtocol` | 合成曲库（多碟、CUE、多艺人、有无封面与流派）上 §4.1 各接口的 XML 与 JSON |
| `TestSubsonicBrowseAlbumLists`、`TestSubsonicBrowsePersonalAlbumLists` | 各 `type` 的顺序、分页、500 截断、参数错误；收藏、最近、最常播放的用户隔离与不可用过滤 |
| `TestSubsonicBrowseSearchPagination` | 三栏分页、艺人索引未就绪时艺人栏为空 |
| `TestSubsonicBrowseRandomTracks` | 流派、年份、在场过滤 |
| `TestSubsonicBrowseCoverArt` | 五档、透明 PNG、缓存命中、ETag/304、艺人图回退、歌单隔离、70 |
| `TestSubsonicBrowseScale` | 一万个可见专辑组下 `getAlbumList2` 与 `search3` 单次 p95 < 300ms；需 `ROOMUSIC_SUBSONIC_BROWSE_SCALE=1`，夹具 `testdata/subsonic-browse-scale.sql` |
| `TestPostgreSQLSubsonicPlayQueueSync` | §4.7：跨客户端保存与读取、网页后改动成为最新、ByIndex 一致、显式空 `id` 与省略 `id` 都清空、没有队列时为空、扩展声明 |
| `TestPostgreSQLSubsonicLegacyBrowse` | §4.7：索引→艺人目录→专辑目录走通，ID 用于 `stream`、`star`、`getAlbum`；旧版列表、搜索、收藏、资料与 ID3 版一致 |
| `TestPostgreSQLSubsonicSongsByGenrePagination`、`…ScanStatusAndPermissions` | §4.7：流派分页；扫描状态；管理员触发、普通成员 50 |
| `TestPostgreSQLSubsonicAPIKeyLifecycle` | §5、§6：生成、列表、取回、吊销；他人取回 404；登录、吊销后 44、混传 43、停用成员 44；旧式 `p`+`t`/`s` 仍可登录；列表与日志不含明文；`last_used_at` 节流 |
| `TestPostgreSQLMigrationRollbackRoundTrip/0146_` | 0146 up → down → up |

```bash
cd backend
mise exec -- go test ./internal/subsonic/... ./internal/app/ -run 'Subsonic|Route|Dependency'
ROOMUSIC_TEST_RUN='Subsonic' ../scripts/test-integration.sh
```
