# Subsonic 兼容接口合同

`backend/internal/subsonic` 让 Symfonium、Feishin 等 Subsonic/OpenSubsonic 客户端用 ROOMusic 的账号连接。本文记录骨架（2026-11-25，迁移 0081）的协议外壳、鉴权、登录密码副本、实例开关与网页端设置接口，以及浏览、搜索与封面（§4.1–4.3）、点唱机（[§4.4](./subsonic-endpoints-contracts.md#44-点唱机-jukeboxcontrol)，迁移 0084）、收藏歌单与歌词（[§4.5](./subsonic-endpoints-contracts.md#45-收藏歌单与歌词)）、播放流与听歌记录（[§4.6](./subsonic-endpoints-contracts.md#46-播放流与听歌记录)，迁移 0085），以及播放队列、旧版与按文件夹浏览、流派取歌与扫描（[§4.7](./subsonic-endpoints-contracts.md#47-播放队列旧版与按文件夹浏览流派与扫描)）和 API 密钥（§5、§6，迁移 0146）。产品裁决见任务 `.trellis/tasks/11-25-opensubsonic-api/` 与 `12-02-subsonic-gaps`。

本主题分成几份，章节编号沿用拆分前的：

| 文件 | 内容 |
|---|---|
| 本文件 | 1–3 范围、包与数据，5 鉴权，6 网页端接口，7–10 错误、日志与测试 |
| [各接口](./subsonic-endpoints-contracts.md) | 4 协议外壳与接口 |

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
  **正确**：它会去重并统一小写，按 ID 建映射再取（[§4.2](./subsonic-endpoints-contracts.md#42-本人评分)）。
- **错误**：`highest` 先按评分取一页再过滤不可用专辑，导致页面变短、偏移错位。
  **正确**：偏移只计可用专辑，不够一页时继续读下一批。
- **错误**：新建歌单的幂等键只由用户与请求内容算出。同名同曲目的歌单以后再也建不出来，旧歌单删掉后还会返回已不存在的 ID。
  **正确**：新建用随机键；只有带 revision 的修改类请求按内容算键（[§4.5](./subsonic-endpoints-contracts.md#45-收藏歌单与歌词)）。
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
| `TestPostgreSQLSubsonicPersonal*`、`TestSubsonicPersonalWireEncoding` | [§4.5](./subsonic-endpoints-contracts.md#45-收藏歌单与歌词)：收藏双向互通与锚点、批量原子性、歌单读写与版本冲突、他人歌单 50/70、歌词三种形态与旧接口匹配 |
| `TestPostgreSQLSubsonicStream*` | [§4.6](./subsonic-endpoints-contracts.md#46-播放流与听歌记录)：直发与 Range、均衡后渲染的 PCM 与会话一致、码率、APE/DSF/CUE、`timeOffset`、不控速、断开后进程回收、并发名额、目录停用、客户端设备与网页端设置、scrobble 幂等与正在播放 |
| `TestPostgreSQLSubsonic(Starred2MatchesPagedReads\|Starred2EmptyAndPreparing\|PlaylistsMatchPagedReads\|PlaylistDetailMatchesPreviousReads\|PlaylistCoverMatchesPreviousRule\|AudioMatchesSummaryReads)` | 与改前分页写法的参照实现（`subsonic/httpapi/personal_reads_legacy_test.go`）逐字节对照 JSON 与 XML：`getStarred2` 一个只读事务、语句数不随页数增长；`getPlaylists` 0/1/21/45/201 个歌单且不读组摘要；`getPlaylist` 缺失曲目只有安全摘要；`pl-` 封面按窗口读、找到即停；`stream`/`download` 不读曲目摘要。事务与语句用 pgx 跟踪器计数 |
| `TestPostgreSQLSubsonicJukeboxPlaybackAndQueue`、`…GroupGain` | 点唱机各 action 与网页快照、队列、事件流一致；设备与编组音量 |
| `TestPostgreSQLSubsonicJukeboxRecentPlayback`、`…WebSettings` | 自动选择、没有播放区时错误 0、本人隔离；网页端 GET/PUT 状态码矩阵 |
| `TestPostgreSQLSubsonicJukeboxRetriesWithLatestIndex`、`…RejectsPersistentRevisionConflicts` | 冲突后按新下标重试；持续冲突返回 0 且没有部分写入 |
| `TestPostgreSQLSubsonicJukeboxMigrationRoundTrip` | 0084 往返 |
| `TestSubsonicBrowseEntityMapping`、`TestSubsonicBrowseWireEncoding` | 实体映射、可选字段省略、XML/JSON 编码 |
| `TestPostgreSQLSubsonicBrowseProtocol` | 合成曲库（多碟、CUE、多艺人、有无封面与流派）上 [§4.1](./subsonic-endpoints-contracts.md#41-浏览与搜索) 各接口的 XML 与 JSON |
| `TestPostgreSQLSubsonicBrowseAlbumLists`、`TestPostgreSQLSubsonicBrowsePersonalAlbumLists` | 各 `type` 的顺序、分页、500 截断、参数错误；收藏、最近、最常播放的用户隔离与不可用过滤 |
| `TestPostgreSQLSubsonicBrowseSearchPagination` | 三栏分页、艺人索引未就绪时艺人栏为空 |
| 浏览缓存（2026-12-28） | [§4.1.1](./subsonic-endpoints-contracts.md#411-浏览缓存)：首次构建共用、写入后立即读取在等待期内拿到新数据、间隔下限、大曲库等不及时用旧缓存、失败保留旧缓存；各顺序与逐条 SQL 的结果一致。用例：`TestBrowseCacheFirstBuild`、`TestBrowseCacheRefresh`、`TestBrowseCacheShutdown`、`TestBrowseLibraryCompactMemory`、`TestPostgreSQLBrowseCacheMatchesLegacyQueries`、`TestPostgreSQLBrowseCacheReadAfterWrite`、`TestPostgreSQLBrowseCacheSlowRebuildServesStale`、`TestPostgreSQLBrowseCacheSharedAcrossEntrypoints` |
| 艺人缓存（2026-12-29） | [§4.1.1](./subsonic-endpoints-contracts.md#411-浏览缓存)：计数、角色、两种顺序与改前逐条 SQL 一致（含 `artistCountsCTE` 直接对照、九种角色与五类首字母）；收藏、评分不触发重建；写入后各入口第一次读取拿到新结果；首次构建超过等待上限时只取计数的读取现算；缓存落后时略去已不可用与刚重定向的艺人，专辑艺人索引报告较旧的修订号。用例：`TestArtistLibraryMemory`、`TestArtistLibraryRolesAndInitials`、`TestPostgreSQLArtistLibraryMatchesLegacyQueries`、`TestPostgreSQLArtistCountsComputedWhileFirstBuildRuns`、`TestPostgreSQLArtistLibraryBehindWrites`、`TestPostgreSQLArtistCountsIgnorePersonalWrites`、`TestPostgreSQLArtistCountsReadAfterWrite` |
| `TestPostgreSQLSubsonicBrowseRandomTracks` | 流派、年份、在场过滤 |
| `TestPostgreSQLSubsonicBrowseCoverArt` | 五档、透明 PNG、缓存命中、ETag/304、艺人图回退、歌单隔离、70 |
| `TestPostgreSQLSubsonicBrowseScale` | 一万个可见专辑组下 `getAlbumList2` 与 `search3` 单次 p95 < 300ms；需 `ROOMUSIC_SUBSONIC_BROWSE_SCALE=1`，夹具 `testdata/subsonic-browse-scale.sql` |
| `TestPostgreSQLSubsonicPlayQueueSync` | [§4.7](./subsonic-endpoints-contracts.md#47-播放队列旧版与按文件夹浏览流派与扫描)：跨客户端保存与读取、网页后改动成为最新、ByIndex 一致、显式空 `id` 与省略 `id` 都清空、没有队列时为空、扩展声明 |
| `TestPostgreSQLSubsonicLegacyBrowse` | [§4.7](./subsonic-endpoints-contracts.md#47-播放队列旧版与按文件夹浏览流派与扫描)：索引→艺人目录→专辑目录走通，ID 用于 `stream`、`star`、`getAlbum`；旧版列表、搜索、收藏、资料与 ID3 版一致 |
| `TestPostgreSQLSubsonicSongsByGenrePagination`、`…ScanStatusAndPermissions` | [§4.7](./subsonic-endpoints-contracts.md#47-播放队列旧版与按文件夹浏览流派与扫描)：流派分页；扫描状态；管理员触发、普通成员 50 |
| `TestPostgreSQLSubsonicAPIKeyLifecycle` | §5、§6：生成、列表、取回、吊销；他人取回 404；登录、吊销后 44、混传 43、停用成员 44；旧式 `p`+`t`/`s` 仍可登录；列表与日志不含明文；`last_used_at` 节流 |
| `TestPostgreSQLMigrationRollbackRoundTrip/0146_` | 0146 up → down → up |

```bash
cd backend
mise exec -- go test ./internal/subsonic/... ./internal/app/ -run 'Subsonic|Route|Dependency'
ROOMUSIC_TEST_RUN='Subsonic' ../scripts/test-integration.sh
```
