# 喜欢、播放历史和歌单同步到 ListenBrainz 与 Last.fm

## Goal

成员连接 ListenBrainz 或 Last.fm 后，ROOMusic 里能在对方表达的个人数据都同步过去，不留缺口：
- 喜欢的曲目同步为红心（love）；
- 连接前的播放历史补发；
- 个人歌单同步为 ListenBrainz 歌单。

之后的每次变化继续跟着同步。

## Background

- 2026-12-02 听歌同步验收时，qlqq 发现：播放的是已喜欢的歌，ListenBrainz 上红心仍是空心。原任务 `12-01-member-scrobbling`（已归档）只同步正在播放和新的听歌记录。以下几项当时都列为不做：喜欢、连接前的历史、歌单。
- ROOMusic 的个人数据：
  - `favorite_tracks`、`favorite_albums`、`artist_favorites`（喜欢）；
  - `rating_tracks/albums/artists`（1–5 星）；
  - `personal_playlists` 与 `personal_playlist_items`（个人歌单）；
  - `play_history`（含 `started_at`）。
  - 喜欢的写入方：`personal/favorites.go`、`favorite_batch.go`、`favorite_moves.go`，Subsonic 的 star 也走 personal。
- 对方能接收的内容。ListenBrainz 文档：https://listenbrainz.readthedocs.io/en/latest/users/ 的 api/core、api/recordings、feedback-json、api/playlist、api/metadata：
  - **红心**：`POST /1/feedback/recording-feedback`，body 为 `recording_mbid` 和/或 `recording_msid` 加 `score`。`score` 为 1 表示红心，-1 表示讨厌，0 表示去掉。
    - `recording_msid` 只能从 ListenBrainz 的听歌记录里拿（`GET /1/user/{name}/listens`，每条带 `recording_msid`），或从带 `return_msid` 的 playing_now 拿。
    - 名称查录音编号：`GET /1/metadata/lookup/`，参数 `artist_name`、`recording_name`、`release_name`，返回 `recording_mbid`。
  - **历史听歌记录**：`listen_type: "import"`，每次最多 1000 条，最早时间戳 1033430400，没有上限。
  - **歌单**：
    - 新建：`POST /1/playlist/create`（JSPF，每首歌必须带录音 MBID）；
    - 改名和公开状态：`edit/{mbid}`；
    - 歌曲：`item/add`、`item/delete`、`item/move`；
    - 删除：`delete`。
  - **限流**：建议每秒最多一次；看 `X-RateLimit-*` 头，超限返回 429。
- Last.fm 能接收的：
  - `track.love`、`track.unlove`，按艺人加曲名；
  - `track.scrobble`，只收 14 天内的记录；
  - 没有歌单接口。
  - 官方文档自动抓取返回 402，没能核对，按已知协议实现，用模拟端点测试。本机没有 Last.fm 密钥，不做真实账号验收。
- 评分、喜欢的专辑和艺人，在两个服务上都没有对应的东西。

## Requirements

### R1 喜欢的曲目同步为红心
- 已连接（`active`）的服务，在成员喜欢一首歌后设红心，取消喜欢后去掉红心。
  - ListenBrainz 用 `score` 1 和 0；Last.fm 用 love 和 unlove。
  - 来源包括网页、Subsonic 的 star、批量操作、整理合并时的喜欢迁移。
- 连接或重新连接后，把这个对方账号上的红心对齐到 ROOMusic 当前的喜欢：
  - 补发所有喜欢；
  - 以前由 ROOMusic 设过红心、现在已经不喜欢的，去掉红心。
  - 对方账号上成员自己设的、ROOMusic 从没碰过的红心不动。
- ListenBrainz 按以下顺序定位录音，不丢歌：
  1. 本地的 MusicBrainz 录音编号；
  2. ListenBrainz 的名称查找（metadata lookup）得到的 MBID；
  3. 该账号听歌记录里这首歌的 `recording_msid`。
  - 三种都没有时（从没发过听歌记录、名称也查不到），这条红心保持待发。之后发出这首歌的听歌记录、或本地对上 MusicBrainz 时，再补发。待发的项不会被丢弃。
- Last.fm 按显示用的艺人名和曲名发送，所有歌都能同步。

### R2 连接前的播放历史补发
- 连接或重新连接后，把这个对方账号还没收到过的播放记录补发过去：
  - ListenBrainz：全部，用 `import`；
  - Last.fm：只发 14 天内的，更早的对方不收。
- 已经成功发过的记录按“成员 + 服务 + 对方用户名”记下，重新连接时不重复发。连接的是另一个对方账号时，照常补发。
- 新播放按原来的逻辑实时发送。

### R3 个人歌单同步为 ListenBrainz 歌单
- 每个个人歌单在 ListenBrainz 上对应一个歌单，以 ROOMusic 为准：
  - 歌单新建、改名、加歌、删歌、排序变化后，把对方歌单的名称、公开状态和曲目整体覆盖成与 ROOMusic 一致；
  - 成员直接在 ListenBrainz 上做的改动，会在下次同步时被覆盖；
  - ROOMusic 里删除歌单时，删除对方对应的歌单；
  - 对方歌单已经被删了，就重新建一个。
- 曲目按 R1 的前两种方式定位录音（ListenBrainz 歌单只认 MBID）。定位不到的歌暂不放进去，之后能定位时自动补进去，并保持 ROOMusic 里的顺序。
- 歌单公开还是私有，由成员在账号设置的 ListenBrainz 一行里切换，默认私有。切换后所有已同步的歌单跟着改。
- Last.fm 没有歌单接口，不同步歌单。

### R4 断开与重新连接
- 断开只停止同步。对方已有的红心、歌单、听歌记录都保留，ROOMusic 记住的“已同步状态”也保留。
- 重新连接同一个对方账号时：红心和歌单对齐到 ROOMusic 的当前状态，原来对应的歌单接着用，不重复新建；听歌记录不重复发。

### R5 可靠性
- 所有同步项都进持久队列，暂时失败时退避重试，不会丢失。
- 授权失效时连接改为“需要重新连接”，队列保留，重连后接着发。
- 遵守限流：遇到 429 按 `X-RateLimit-Reset-In` 等待；大批量补发不能挤掉实时的新播放。
- 凭据不出现在日志和响应里。

### R6 界面
- 账号设置里 ListenBrainz 那一行，增加“歌单公开”开关，用图标表示，文字放在提示和读屏名里。
- 待同步数量包括播放记录、红心和歌单。

## Acceptance Criteria

- [ ] AC1 集成测试，用上游模拟：喜欢和取消喜欢都会让两个服务收到对应请求。覆盖网页、Subsonic star、批量操作、合并迁移四种来源。
- [ ] AC2 集成测试：ListenBrainz 按“本地 MBID → 名称查找 → 听歌记录里的 msid”依次定位。三种都没有时保持待发，补发听歌记录后能发出。
- [ ] AC3 集成测试：连接后补发全部喜欢和历史（Last.fm 只补 14 天内）。断开后再连接同一账号，不重复发历史，红心对齐；连接另一个账号会重新补发。
- [ ] AC4 集成测试：歌单的新建、改名、加歌、删歌、排序、删除、切换公开，对方歌单都覆盖成一致。对方歌单被删后会重建。定位不到的歌之后能补进去。
- [ ] AC5 集成测试：断开不删对方数据；重新连接后沿用原来对应的歌单。
- [ ] AC6 集成测试：429 和暂时失败时退避；授权失效时暂停，重连后接着发；大批量补发期间，新播放仍能及时发出。
- [ ] AC7 前端：开关、待同步数量的组件测试；接口样本登记进契约测试；浅色、深色、手机宽度截图。
- [ ] AC8 部署后（需授权）qlqq 用真实 ListenBrainz 账号验收：
  - 已有的喜欢变成红心，包括没对上 MusicBrainz 的歌；
  - 历史补发过去；
  - 歌单出现并且内容一致，公开开关生效；
  - 取消喜欢、改歌单后，对方跟着变。

## Out of Scope

- 从 ListenBrainz 或 Last.fm 导入任何数据（红心、听歌记录、歌单）。
- 评分（qlqq 选定不同步）；喜欢的专辑和艺人（对方没有对应的东西）。
- Last.fm 歌单（没有接口）；Last.fm 14 天以前的历史（对方不收）。

## Decisions

2026-12-02，qlqq 在选择框中选定：
- 没对上 MusicBrainz 的歌也同步；
- 连接时补发全部喜欢；
- 取消喜欢时去掉红心；
- Last.fm 一起做；
- 补发连接前的播放历史，并同步个人歌单；
- 不同步评分；
- 歌单公开与否由每个成员自己选；
- 对方的改动以 ROOMusic 为准覆盖；
- 断开时保留对方数据。

- 兼容：升级前就已连接的账号，在迁移时自动补齐。

qlqq 补充要求：凡是对方能接收的内容都要同步，不能有缺失。

规划批准方式：人工选定。qlqq 的长期偏好是规划完直接实现、取舍用选择框问，以上取舍都已问过。技术细节由主代理决定，写在 design.md。
