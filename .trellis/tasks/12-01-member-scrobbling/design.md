# 设计：成员自行开启 Last.fm 或 ListenBrainz 同步

## 边界

- 新包 `backend/internal/scrobbling`：连接管理（Last.fm 授权、ListenBrainz 令牌）、发送队列、后台发送循环、正在播放转发、两个服务的客户端。包内 `httpapi/` 提供接口。
- `listening`、`zones`、`subsonic` 不依赖 `scrobbling`。
  - 入队靠 `play_history` 的数据库触发器完成，与写入在同一事务里，不会漏。
  - 正在播放靠 `zones`、`subsonic` 暴露的接口，由 `app` 装配。
- 两个服务的地址与限速走 `egress` 和 `sources.Limiter`，不另造。

## 数据（迁移 0144）

### `play_history.started_at`

外部服务要的是“开始播放”的时间，现在只有 `played_at`。两个写入口的 `played_at` 含义不同：播放区是到达门槛的时刻，Subsonic 是客户端给的开始时刻。

- 新增 `started_at timestamptz NOT NULL`，由写入方给值：
  - `listening.Record`（播放区）：`now() - played_seconds`。
  - `RecordTrackAt`（Subsonic）：客户端给的时间（与 `played_at` 相同）。
- 存量行回填为 `played_at - played_seconds * interval '1 second'`，这些行不会发送，只为保持非空。
- 幂等重放比较的字段不变。

### `scrobble_accounts`

- 每个成员每个服务一行：`user_id`（级联删除）、`service`（`lastfm`、`listenbrainz`）、`credential`（`secret` 封装：Last.fm 存会话密钥，ListenBrainz 存用户令牌；用途分别为 `scrobble.lastfm`、`scrobble.listenbrainz`）、`base_url`（仅 ListenBrainz，默认 `https://api.listenbrainz.org`）、`remote_username`、`state`（`active`、`reauth_required`）、`connected_at`、`last_sent_at`、`last_error`（错误代码，可空）。
- 唯一约束 `(user_id, service)`。两个服务可以同时连接。

### `scrobble_queue`

- 字段：`account_id`（级联删除）、`play_id`（引用 `play_history`，级联删除）、`attempts`、`next_attempt_at`。主键 `(account_id, play_id)`。
- 触发器：`play_history` AFTER INSERT 时，为该成员每个 `active` 连接插一行，`next_attempt_at=now()`。条件是 `NEW.started_at >= now() - 14 天`，这样 Subsonic 离线补交的过旧记录不入队。
- `reauth_required` 的连接不入队新记录，但保留已排队的；重连后继续发。
- 发送成功或确定不再发送时删除该行，只在连接上更新 `last_sent_at`；不保留发送历史。
- 断开连接即删除账号行，未发记录随级联一起删除。
- 删除成员、删除播放记录时，级联删除对应行。

### Last.fm 应用密钥

- 构建时注入：`scrobbling/lastfm.bundledAPIKey`、`bundledSharedSecret`（`-X` ldflags），沿用 `deploy/production/Dockerfile:21-39` 和 `.github/workflows/release.yml:136-165` 中 AcoustID 的做法。CI 缺值时只警告、不失败：管理员可以自己填。
- 管理员自定义：实例级一行，用 `secret` 以 `instance` 身份封装，显示后四位。生效顺序为自定义优先，其次内置，都没有就是 `missing`。
- 更换或清除密钥后，旧密钥下取得的 Last.fm 会话全部作废，对应连接改为 `reauth_required`。

## 接口

成员接口都要求同源请求，写接口带幂等键，错误码沿用 `apicontract` 的约定。

- `GET /api/v1/me/scrobbling`：两个服务的状态。字段有 `connected`、`state`、`remote_username`、`base_url`、`last_sent_at`、`last_error`、`pending`（未发条数），Last.fm 另有 `available`（应用密钥是否可用）。
- `POST /api/v1/me/scrobbling/lastfm/authorize`：返回 Last.fm 授权地址。
  - `cb` 为当前站点的 `/settings/account?lastfm=callback&state=<签名>`。`state` 用实例密钥 HMAC 签名，含成员编号和 10 分钟有效期。
  - 回调地址由浏览器打开，所以内网地址也可以用。
- `POST /api/v1/me/scrobbling/lastfm/complete {token,state}`：校验 `state`，调 `auth.getSession` 换会话密钥，保存后返回状态。
- `PUT /api/v1/me/scrobbling/listenbrainz {token,base_url?}`：先调 `/1/validate-token` 校验，通过才保存。
  - `base_url` 由成员填写，出站策略为 `PublicOrAllowlist`；管理员账号为 `Unrestricted`。这与 `steward/httpapi/outbound.go:21-31` 的规则一致，放行名单复用 `steward_egress_allowlist`。
- `DELETE /api/v1/me/scrobbling/{service}`：断开连接，删除凭据和未发记录。
- `GET/PUT/DELETE /api/v1/admin/scrobbling/lastfm-key`：查看来源（`bundled`、`custom`、`missing`）和后四位，设置或清除自定义密钥。

## 发送

### 后台循环

`scrobbling.Sender.Run(ctx)`，在 `app.Open` 中启动。写法仿 `insights/scheduler.go`：定时唤醒，有新入队时也被唤醒，触发器之后由 `pg_notify` 发信号。

每轮按连接取到期的记录，用 `FOR UPDATE SKIP LOCKED`，按 `started_at` 排序：
- Last.fm：每批最多 50 条，调 `track.scrobble`。
- ListenBrainz：1 条用 `single`，多条用 `import`，每批最多 1000 条，且每次请求不超过 10 MB、每条不超过 10 KB（官方常量 `MAX_LISTENS_PER_REQUEST`、`MAX_LISTEN_PAYLOAD_SIZE`、`MAX_LISTEN_SIZE`）。同一服务地址每秒最多发 1 次请求；所有请求带 `User-Agent: ROOMusic/<版本> ( <项目地址> )`，这是官方要求。

### 元数据

- 取界面显示的值：`track_effective`、`release_effective`，可复用 `catalog/browse_tracks.go:60-80` 那类读取。
- 发送字段：曲名、艺人、专辑、专辑艺人、时长、曲序。
- 已有 MusicBrainz 对应时，带录音编号（`external_links` 中 `object_type='track'`）和发行编号（`object_type='release'`）：Last.fm 放在 `mbid` 参数里；ListenBrainz 放在 `additional_info` 的 `recording_mbid`、`release_mbid` 里，并带上 `submission_client=ROOMusic`、`submission_client_version`（名称字段里不带版本号）。时长用 `duration_ms`，缺值的键直接省略。
- 曲目已从目录中删除时，该条丢弃。

### 结果处理

| 情况 | 处理 |
| --- | --- |
| 成功 | 删除队列行，更新 `last_sent_at`，清空 `last_error` |
| 单条被对方忽略（Last.fm 的 ignoredMessage） | 删除该行，不重试 |
| 授权失效（Last.fm 错误 9；ListenBrainz 401） | 连接改为 `reauth_required`，记下 `last_error`，停止发送该连接，队列保留 |
| 服务暂时不可用、限速、网络错误、5xx | `attempts+1`，按 min(1 小时, 30 秒 × 2^attempts) 退避；响应带限速头时以响应为准 |
| 记录的开始时间超过 14 天 | 删除，不再发送 |

## 正在播放

- `scrobbling.NowPlaying(ctx, userID, trackID)` 不落库，只发给该成员的 `active` 连接：一次请求，超时 10 秒，失败只记日志。
- 播放区：同一访问第一次在播放状态下推进进度时调用一次，位置在 `zones/listen_tracker.go` 的 `sample`。暂停后继续、拖动进度条都不重复调用。`zones` 定义 `NowPlayingNotifier` 接口，由 `app` 装配，未装配时为空实现。
- Subsonic：`scrobble` 的 `submission=false` 在更新内存表后调用同一个接口。
- Last.fm 调 `track.updateNowPlaying`；ListenBrainz 用 `listen_type=playing_now`，不带 `listened_at`。

## 前端

- `/settings/account` 新增“听歌同步”一组，放在 Subsonic 客户端连接之后。Last.fm、ListenBrainz 各一行，用服务图标、状态和图标按钮表示；文字放进提示和读屏名（见记忆“界面用图标少写字”）。
  - 未连接：显示连接按钮。Last.fm 点击后整页跳转到授权地址，回来时页面读取 `?lastfm=callback&token&state`，调用 complete 接口后清掉地址参数。ListenBrainz 打开对话框，填令牌，可展开改服务地址。
  - 已连接：显示对方用户名、最近发送时间、未发条数，以及断开按钮（需确认）。
  - `reauth_required`：用警示色提示“需要重新连接”，按钮改为重新连接。
  - Last.fm 不可用时：普通成员看到说明“管理员尚未配置”；管理员在这一行多一个钥匙按钮，打开密钥对话框（来源、后四位、填写、清除）。
- 操作结果用顶部提示，对话框里的错误留在对话框内（见记忆“结果用顶部弹出提示”）。

## 兼容与回滚

- 迁移可回退：down 删除两张表、触发器、`started_at` 列。
- 不影响现有接口字段。`play_history` 只新增一列，听歌历史的接口不暴露它。
- 只有成员主动连接才会外发，默认不发送任何数据。

## 协议核对（2026-12-02）

- ListenBrainz：已按官方文档核对（core API、JSON 格式、限速三页）。结论都已写进上文。
- Last.fm：官方文档页面对自动抓取返回 HTTP 402，没能核对。以下几点按已知协议设计，实现时要用真实账号逐条验证，见 implement.md 的验收步骤：
  - 网页授权与 `auth.getSession`；
  - `api_sig` 的算法；
  - `track.scrobble` 每批最多 50 条，时间为开始时刻；
  - 错误码：9 为会话失效，11、16 为暂时不可用，29 为限速；
  - ignoredMessage 的含义。
