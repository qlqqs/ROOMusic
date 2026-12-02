# 设计：喜欢、历史和歌单同步

## 边界

- 后端：
  - `backend/internal/scrobbling`：发送循环、两个服务的客户端、接口；
  - 新迁移；
  - `backend/internal/upstreammock`：补上新端点的模拟；
  - `app` 负责装配。
  - personal 包不改，喜欢和歌单的变化由数据库触发器入队。
- 前端：`frontend/src/features/scrobbling`，加上歌单公开开关和待同步数量。

## 数据

按生命周期分两类表：

- **对方账号的同步状态**：按 `(user_id, service, remote_username)` 记，断开后保留。重新连接同一个对方账号时沿用；连接另一个账号时从头开始。
  - `scrobble_delivered(user_id, service, remote_username, play_id)`：成功发出的播放记录。
    - `play_id` 外键关联 `play_history`，级联删除。
    - 补发历史时排除已在表里的；实时发送成功后也写进来。
  - `scrobble_remote_loves(user_id, service, remote_username, track_id, recording_mbid, recording_msid, synced_at)`：ROOMusic 在对方设过的红心，以及当时用的录音标识。
    - 去掉红心时用同样的标识。
    - 对齐时只处理这张表和当前喜欢之间的差异，不碰成员自己在对方点的红心。
  - `scrobble_remote_playlists(user_id, service, remote_username, playlist_id, remote_id, synced_revision, missing_count)`：
    - `playlist_id` 不设外键，歌单删了也要靠它删对方的歌单。
  - `listenbrainz_msids(user_id, remote_username, track_id, metadata_digest, recording_msid)`：从听歌记录里拿到的 msid。曲目显示信息变了以后，摘要对不上就重新取。
- **工作队列**：挂在连接上，断开时级联删除。
  - 已有的 `scrobble_queue`（播放记录）。
  - `scrobble_love_queue(account_id, track_id, attempts, next_attempt_at)`。
  - `scrobble_playlist_queue(account_id, playlist_id, attempts, next_attempt_at)`。
- `scrobble_accounts` 增加 `playlists_public boolean NOT NULL DEFAULT false`，只对 ListenBrainz 有意义。
- 迁移号：合入时定为 0147（0145 是上传，0146 是 Subsonic 密钥），2026-12-02 合入。

## 入队

- `favorite_tracks` 的 INSERT 和 DELETE 触发器：给该成员每个 `active` 连接写入 `scrobble_love_queue`（已存在就把 `next_attempt_at` 提前），然后 `pg_notify('roomusic_scrobble')`。整理合并迁移喜欢，表现为 DELETE 加 INSERT，自然覆盖。
- `personal_playlists` 和 `personal_playlist_items` 的增删改触发器：给 ListenBrainz 连接写入 `scrobble_playlist_queue`，按歌单去重。
- 新建连接（插入，或 `reauth_required` 改回 `active`）时，在同一事务里做三件事：
  - 补历史：把该成员还没送达这个对方账号的 `play_history` 入队。Last.fm 只补 `started_at` 在 14 天内的。
  - 对齐红心：当前喜欢的，加上 `scrobble_remote_loves` 里已经不在喜欢中的，一起入队。
  - 对齐歌单（只对 ListenBrainz）：当前所有歌单，加上 `scrobble_remote_playlists` 里已经删掉的，一起入队。
- 切换歌单公开：该账号所有歌单入队。
- 实时播放的触发器不变。原来 `drain` 会删掉超过 14 天的队列项，现在只删 Last.fm 的；ListenBrainz 的历史记录要保留着发出去。

## 发送

- 每个连接轮流处理三个队列，顺序是：新播放、红心、歌单、历史补发。
  - 实时播放（`started_at` 在 14 天内）和历史补发分开取。每轮先发实时的，历史每轮最多一批（ListenBrainz `import` 一批 1000 条），大批补发时新播放不会被挤掉。
- 红心：
  - 先看期望状态：这首歌是否仍在 `favorite_tracks` 里；
  - 再和 `scrobble_remote_loves` 比较：期望是红心、表里已有，就跳过；期望不是红心、表里也没有，就跳过；
  - 否则发送，成功后更新表。
  - ListenBrainz 定位录音的顺序：
    1. 本地 `external_links` 里的 MusicBrainz 录音编号；
    2. `GET /1/metadata/lookup/`（艺人名、曲名、专辑名，用显示值），查到的写进进程内短期缓存；
    3. `listenbrainz_msids`。
    - 三种都没有时，这一项按长退避（上限 24 小时）保持待发。此外，这首歌的听歌记录发出、拿到 msid 以后，要把它的红心项提前到现在。
  - Last.fm：`track.love` / `track.unlove`，用艺人名加曲名。
- msid 回填：一批 ListenBrainz 听歌记录发出后，记下这批的时间范围。之后 `GET /1/user/{name}/listens` 按 `min_ts` / `max_ts` 取回这些记录，按 `listened_at` 和曲名匹配，写进 `listenbrainz_msids`。
  - ListenBrainz 是异步入库的，取不到就退避再取。
  - 没写进 msid 表的歌，不影响别的同步。
- 歌单（ListenBrainz）：
  - 歌单已被删除：有对应的远端歌单就删掉，然后清掉映射。
  - 没有远端歌单，或远端返回 404：新建歌单，名称、公开状态、曲目一次带上。
  - 已有远端歌单：先 `edit` 改名称和公开状态，再删掉远端全部曲目，按 ROOMusic 的顺序重新加入。加入受 `MAX_RECORDINGS_PER_ADD` 限制，按上限分批。
  - 曲目用前两种方式定位；定位不到的跳过，记进 `missing_count`。`missing_count > 0` 的歌单按长退避（上限 24 小时）重新同步，直到全部补齐。
  - JSPF 曲目 identifier 的格式和私有字段名，文档里没写，实现时以 ListenBrainz 服务端源码为准（`listenbrainz-server` 的 playlist API）。模拟端点按同样格式校验。
- 限流和失败：
  - 429：按 `X-RateLimit-Reset-In` 设置这个连接的 `next_attempt_at`；
  - 5xx 和网络错误：指数退避；
  - 401：沿用原来的处理，改为 `reauth_required`，队列保留；
  - 单条被对方拒收（400）：红心和歌单项记录 `last_error` 后按长退避，不删掉，保证不丢。
- 凭据和请求体不写进日志。

## 接口

- `GET /api/v1/me/scrobbling` 的每个服务增加：
  - `pending_loves`、`pending_playlists`、`pending_history`。原来的 `pending` 保留，含义是实时播放待发数。
  - ListenBrainz 另加 `playlists_public`。
- `PUT /api/v1/me/scrobbling/listenbrainz/settings`，body 为 `{playlists_public: bool}`，未连接时返回 409。
- 管家：这些成员接口和已有的成员接口一样排除在管家工具之外，在 `apitools` 的登记里写明。
- 接口样本：已连接（带各类待发数量）、歌单公开、未连接。

## 兼容

兼容对象：升级前就已连接的账号。qlqq 2026-12-02 选定“升级时自动补齐”。
- 迁移先推断哪些记录已发：该连接 `connected_at` 之后入库、且不在 `scrobble_queue` 里的播放记录，写进 `scrobble_delivered`。
- 然后对每个 `active` 连接执行一次“新建连接时的对齐”。
- 推断不到的旧记录（例如断开重连之前用旧连接发出的）会再发一次。ListenBrainz 对时间戳和录音都相同的记录会去重，不会重复显示。生产上目前没有 Last.fm 连接。
- 原来的 `scrobble_queue` 和实时发送不变。

## 回滚

down 迁移删掉新表、新列和触发器，并恢复原来的 `drain` 规则（代码回滚）。对方已经收到的数据不会撤回。
