# 听歌同步合同

成员自己把听歌记录同步到 Last.fm 或 ListenBrainz（任务 `12-01-member-scrobbling`，迁移 0144）。代码在 `backend/internal/scrobbling`，接口在其 `httpapi/`。

## 1. 边界

- `listening`、`zones`、`subsonic` 不导入 `scrobbling`：
  - 入队靠 `play_history` 上的触发器，与写入同一事务；
  - 正在播放靠 `zones.NowPlayingNotifier`（`zones.Options.NowPlaying`、`subsonicapi.Browse.NowPlaying`），由 `app` 装配为 `scrobbling.Sender`。
- 成员不连接时不外发任何数据。
- 外发全部经 `egress`：Last.fm 的地址固定，按管理员身份（`Unrestricted`）；ListenBrainz 的地址按连接者角色，普通成员 `PublicOrAllowlist`，放行名单复用 `steward_egress_allowlist`（`stewardapi.OutboundClientForRole`）。

## 2. 数据

| 表或列 | 规则 |
| --- | --- |
| `play_history.started_at` | 见[播放历史合同](./listening-contracts.md#3-数据与计次规则) |
| `scrobble_accounts` | 每个成员每个服务一行（`UNIQUE (user_id, service)`），`user_id` 级联删除。`credential` 用 `secret` 按成员封装，用途 `scrobble.lastfm`（会话密钥）或 `scrobble.listenbrainz`（用户令牌）。`base_url` 只有 ListenBrainz 有。`state` 为 `active` 或 `reauth_required`，`last_error` 是错误代码 |
| `scrobble_queue` | 主键 `(account_id, play_id)`，两个外键都级联删除；`attempts`、`next_attempt_at`。只存待发的，发出或放弃即删，不留发送历史 |
| `scrobble_lastfm_settings` | 单行。自定义的 API key 与 shared secret 以 `instance` 身份封装，用途 `scrobble.lastfm.api`、`scrobble.lastfm.secret`，两者同时有或同时空 |
| `scrobble_receipts` | 写接口的幂等收据：`(user_id, request_key)`、请求的 HMAC、首次成功的状态码与 JSON 正文（只有状态或末四位，不含凭据）。失败不写收据 |

触发器 `enqueue_member_scrobble`：`play_history` AFTER INSERT，条件 `NEW.started_at >= now() - 14 天`，为该成员每个 `active` 连接插一行，有插入时 `pg_notify('roomusic_scrobble')`。`reauth_required` 的连接不收新记录，已排队的保留。

down 迁移删除触发器、函数、四张表和 `started_at`。

## 3. Last.fm 应用密钥

- 取用顺序：自定义优先，其次构建注入的内置值（ldflags `scrobbling.bundledAPIKey`、`bundledSharedSecret`，Dockerfile 的 BuildKit secret `lastfm_api_key`、`lastfm_shared_secret`），都没有就是 `missing`。CI 缺值只警告。
- 设置或清除自定义密钥后，所有 Last.fm 连接改为 `reauth_required`，`last_error='app_key_changed'`。值没变或清除时本来就不是自定义，不做任何事。

## 4. 接口

成员接口要求登录；管理员接口要求管理员。写请求要求同源和 `Idempotency-Key`（1–256 字符）：同一成员同一键先取事务级 advisory lock（类别 `SCRB`）再查收据，同键同体重放原样返回首次响应、不再执行（Last.fm 授权码只兑换一次），同键不同体 `409 idempotency_conflict`。`authorize` 不走收据。所有响应 `Cache-Control: no-store`。

| 方法与路径 | 请求 | 响应 |
| --- | --- | --- |
| `GET /api/v1/me/scrobbling` | | `{lastfm, listenbrainz}`，每项 `connected`、`state`（含 `disconnected`）、`remote_username`、`base_url`、`last_sent_at`、`last_error`、`pending`；Last.fm 另有 `available` |
| `POST /api/v1/me/scrobbling/lastfm/authorize` | | `{url}`：Last.fm 授权页，`cb` 为请求来源的 `/settings/account?lastfm=callback&state=…` |
| `POST /api/v1/me/scrobbling/lastfm/complete` | `{token, state}` | 状态 |
| `PUT /api/v1/me/scrobbling/listenbrainz` | `{token, base_url?}` | 状态。先调 `/1/validate-token`，通过才保存 |
| `DELETE /api/v1/me/scrobbling/{service}` | | 状态。删除连接，队列随级联删除 |
| `GET/PUT/DELETE /api/v1/admin/scrobbling/lastfm-key` | PUT `{api_key, shared_secret}` | `{source, api_key_last_four, shared_secret_last_four}`，`source` 为 `bundled`、`custom`、`missing` |

管家：管理员密钥的三个接口登记为管家工具 `get_lastfm_key`（只读）、`set_lastfm_key`、`clear_lastfm_key`（敏感操作，逐次确认；`api_key`、`shared_secret` 由用户在确认卡片里填写，不经模型），响应的末四位脱敏，做法同外部来源密钥。成员的 5 个接口在 `apitools.Exclusions` 中排除：连接的授权与凭据只在本人浏览器里完成。

`state` 为 `<到期秒>.<HMAC>`，HMAC 由 `secret.Store.Sign` 绑定成员、用途 `scrobble.lastfm.state`、到期时间和当时的 API key，有效 10 分钟；换了密钥的旧 `state` 也失效。

| 错误码 | 状态 | 场景 |
| --- | --- | --- |
| `invalid_input` | 400 | 参数、地址格式、服务名不对；缺幂等键 |
| `invalid_state` | 400 | `state` 被改、过期或换了密钥 |
| `invalid_credential` | 400 | 对方拒绝令牌或授权 |
| `address_not_allowed` | 403 | ListenBrainz 地址不在出站策略允许范围 |
| `lastfm_unavailable` | 409 | 没有应用密钥 |
| `idempotency_conflict` | 409 | 同键不同体 |
| `scrobbling_unavailable` | 503 | 对方不可用或其他失败 |

样本在 `backend/internal/app/testdata/api-samples/scrobbling/`，前端在 `src/test/api-contract.test.ts` 登记。

## 5. 发送

`Sender.Run` 在 `app.Open` 启动：被 `pg_notify` 唤醒，另每 15 秒检查一次。每轮先删除开始时间超过 14 天的队列行（包括暂停的连接），再逐个连接发送：

- 选连接与队列行都用 `FOR UPDATE … SKIP LOCKED`，按 `started_at` 排序。停用成员的连接不发。
- Last.fm：每批最多 50 条 `track.scrobble`，`timestamp` 为开始时刻；逐条看 `ignoredMessage`，被忽略的也删除。
- ListenBrainz：1 条用 `single`，多条用 `import`；每批最多 1000 条、整体不超过 10240000 字节，单条超过 10240 字节的丢弃。
- 元数据取 `catalog.LoadBrowseTracks`（界面显示的值）：曲名、艺人、专辑、专辑艺人、时长、曲序，以及 MusicBrainz 录音和发行编号。Last.fm 放录音编号到 `mbid`；ListenBrainz 放 `additional_info` 的 `recording_mbid`、`release_mbid`，带 `submission_client=ROOMusic` 与版本。曲目已不在目录里的丢弃。

| 结果 | 处理 |
| --- | --- |
| 成功 | 删除队列行，`last_sent_at=now()`，清空 `last_error` |
| Last.fm 单条被忽略 | 删除该行 |
| ListenBrainz 整批 400（拒收） | 多条时不加 `attempts`、不退避，该连接的下一批上限减半（内存中，进程重启回到 1000），下一轮在新事务里立即重发前半；只剩一条仍 400 时删除该条。成功或删除单条后上限恢复 1000 |
| 授权失效（Last.fm 错误 4、9、14、15；ListenBrainz 401；凭据解不开；密钥缺失） | 连接改 `reauth_required`，`last_error='invalid_credential'`，队列保留，重连后继续 |
| 暂时失败（网络、429、5xx、ListenBrainz 400 与 401 以外的 4xx、Last.fm 11、16、29、其他非 200） | `attempts+1`，退避 `min(3600, 30·2^attempts)` 秒；响应带 `X-RateLimit-Reset-In` 或 `Retry-After` 时以响应为准；`last_error='upstream_unavailable'` |
| 开始时间超过 14 天 | 删除 |

## 6. 正在播放

- 播放区：同一访问第一次在播放中推进进度时通知一次（`listenVisit.notified`），暂停后继续、拖动不重发。
- Subsonic：`scrobble` 的 `submission=false` 更新内存表后通知。
- 通知不阻塞调用方：每个服务一个容量 64 的通道，满了丢弃并记警告；事件超过 10 秒未发出就丢弃。只发给通知时刻之前已连接的 `active` 连接；不落库、不重试。
- Last.fm 用 `track.updateNowPlaying`，ListenBrainz 用 `playing_now`（不带 `listened_at`）。

## 7. 出站

- 每个“主机:端口”共用一个 `sources.Limiter`，每秒最多 1 次请求；限速响应会让该地址进入冷却。请求超时 10 秒。
- 请求带 `sources.UserAgent()`（`ROOMusic/<版本> ( <项目地址> )`）。
- 日志只记模块与服务名，不记令牌、会话密钥、shared secret、请求体；upstreammock 对请求参数脱敏。

## 8. 协议核对

ListenBrainz 已按官方文档核对。Last.fm 的官方文档对自动抓取返回 402，授权流程、`api_sig`、批量上限、错误码与 `ignoredMessage` 按已知协议实现，集中写在 `lastfm.go` 文件开头，部署后用真实账号验证。
