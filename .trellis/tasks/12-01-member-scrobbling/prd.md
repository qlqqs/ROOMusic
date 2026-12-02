# 成员自行开启 Last.fm 或 ListenBrainz 同步

## Goal

每个成员自己决定，要不要把听歌记录同步到自己的 Last.fm 或 ListenBrainz 账号（两个可以同时连接）。连接后，ROOMusic 计入听歌记录的播放会发到对方服务，正在播放也会同步显示；断开后就不再外发。不连接的成员，任何数据都不会外发。

## 背景（2026-12-02 代码核对）

- 听歌记录只有 `play_history` 一张表（`backend/migrations/0016_play_history.sql:7-19`），没有来源、设备列。写入口都在 `backend/internal/listening/service.go`：`Record`（`:83`）和 `RecordTrackAt`（`:98`）共用 `insert`（`:109`），写入后没有事件。
- 两个计次入口的时间口径不同：
  - 播放区（网页与局域网设备）：`backend/internal/app/zones.go:12-17`。门槛为 min(时长/2, 240 s)（`backend/internal/listening/threshold.go:5-21`、`backend/internal/zones/listen_tracker.go:15-57`），`played_at` 记的是到达门槛的时刻。
  - Subsonic：`backend/internal/subsonic/httpapi/scrobble.go:81`，`played_at` 记的是客户端给的时间，一般是开始时刻。
  - 外部服务都要开始时刻，所以要新增 `started_at`。
- 正在播放：Subsonic 只写进内存表（`scrobble.go:15-52`）；播放区没有“开始播放”的钩子。
- 播放区和设备都只属于一个成员，计次也算在这个成员名下。
- 成员设置在 `/settings/account`（`frontend/src/app/routes/account-page.tsx:19-40`），里面已有 Subsonic 客户端连接一组。
- 密钥：`backend/internal/platform/secret` 按成员和用途用 AES-256-GCM 封装。构建时注入应用密钥有先例（`deploy/production/Dockerfile:21-39`、`.github/workflows/release.yml:136-165`）。
- 外发：
  - 出站策略在 `backend/internal/platform/egress/client.go:21-25`，成员填写的地址用 `PublicOrAllowlist`，管理员填写的用 `Unrestricted`。
  - 限速与退避在 `backend/internal/sources`。
  - 项目没有通用的外发队列，后台循环写法参考 `backend/internal/insights/scheduler.go`。
- 下一个迁移编号是 0144。

## 决定（2026-12-02，qlqq 在选择框中选定）

| # | 事项 | 决定 |
| --- | --- | --- |
| D1 | Last.fm 应用密钥 | CI 镜像内置项目密钥，管理员可以改填自己的。没有内置值的镜像，管理员填写后就能用 |
| D2 | 正在播放 | 播放区和 Subsonic 都发。只发一次，失败不重试 |
| D3 | 旧记录 | 不补发，只同步连接之后计入的播放 |
| D4 | 未发记录 | 服务出错时退避重试。授权失效时暂停，并提示“需要重新连接”，重连后接着发。开始时间超过 14 天的不再发。主动断开时立即删除凭据和未发记录 |
| D5 | 兼容 ListenBrainz 的自建服务 | 允许改服务地址，默认官方地址。内网地址需要管理员把它加进放行名单 |
| D6 | 发送的元数据 | 用界面显示的值。已对应 MusicBrainz 的，附录音和发行编号 |

## Requirements

- R1 连接：
  - Last.fm 走网页授权，回到 ROOMusic 后自动完成，`state` 签名，有效期 10 分钟。
  - ListenBrainz 填用户令牌，可以改服务地址，保存前先校验令牌。
  - 每个成员的每个服务只有一个连接，凭据加密存储，任何接口和日志都不出现凭据明文。
- R2 入队：播放计入 `play_history` 时，在同一事务里为该成员每个正常状态的连接排队。开始时间超过 14 天的不入队（D3、D4）。
- R3 发送：
  - 后台按连接分批发送：Last.fm 每批 50 条；ListenBrainz 每批 1000 条，单次请求不超过 10 MB。
  - 元数据按 D6。
  - 结果处理：
    - 成功：删除该条；
    - 对方明确忽略：删除，不重试；
    - 授权失效：连接改为“需要重新连接”，队列保留；
    - 暂时失败：退避重试；
    - 超过 14 天：删除。
- R4 正在播放：
  - 播放区每次访问第一次推进进度时发一次。
  - Subsonic 的 `submission=false` 会转发。
  - 不落库、不重试，失败不影响播放和计次。
- R5 断开：立即删除凭据和该连接的未发记录，之后不再外发。
- R6 Last.fm 应用密钥：
  - 取用顺序：自定义优先，其次内置，都没有就不可用。
  - 管理员可以查看来源和后四位，可以设置、清除。
  - 更换或清除后，已有的 Last.fm 连接改为“需要重新连接”。
- R7 界面：
  - 账号设置页新增“听歌同步”一组，用图标、状态和图标按钮表达。
  - 能看到对方用户名、最近发送时间、未发条数、需要重新连接的提示。
  - Last.fm 不可用时，普通成员看到说明，管理员可以直接配置密钥。
  - 操作结果用顶部提示。
- R8 出站：
  - 所有请求经 `egress`，遵守实例代理设置。
  - ListenBrainz 的地址按 D5 套用出站策略。
  - 每个服务地址每秒最多发 1 次请求；请求带 `User-Agent: ROOMusic/<版本> ( <项目地址> )`，这是 ListenBrainz 的要求。

## Acceptance Criteria

- [x] AC1（R1、R5）ListenBrainz：
  - 令牌有效时连接成功，并显示对方用户名；
  - 令牌无效时拒绝；
  - 普通成员填内网地址时，被出站策略拒绝；
  - 断开后，凭据和队列都清空。
- [x] AC2（R1）Last.fm：
  - 授权回调完成后连接成功；
  - `state` 被篡改或过期时拒绝；
  - 响应和日志里都不出现会话密钥。
- [x] AC3（R2）播放区和 Subsonic 各计入一次播放后，入队行数等于正常状态的连接数。以下三种情况不入队：未连接、需要重新连接、开始时间超过 14 天。
- [x] AC4（R3）对模拟服务发送：
  - 分批大小正确，开始时间正确，界面显示的值和 MusicBrainz 编号都带上了；
  - 单条被忽略的删除；
  - 授权失效后改为需要重新连接、队列保留，重连后发出；
  - 暂时失败按退避重试；
  - 超过 14 天的删除。
- [x] AC5（R4）正在播放：
  - 播放区每次访问只发一次，Subsonic 的 `submission=false` 会转发；
  - 模拟服务出错时，计次照常。
- [x] AC6（R6）管理员设置和清除自定义密钥后，来源和后四位显示正确，已有的 Last.fm 连接改为需要重新连接。没有任何密钥时，Last.fm 显示为不可用。
- [x] AC7 删除成员、删除播放记录时，级联删除连接和队列；迁移可以回退。
- [x] AC8（R7）设置页在四种状态下显示正确：未连接、已连接、需要重新连接、Last.fm 不可用。浅色、深色、手机宽度都要截图核对。接口样本已登记到前端契约。
- [ ] AC9 部署后（需授权）由 qlqq 用真实账号验收：
  - 从播放区和 Subsonic 各放一首，Last.fm 和 ListenBrainz 上都出现正在播放和听歌记录，开始时间正确；
  - 断开后再放一首，不再出现。

## Out of Scope

- 从 Last.fm 或 ListenBrainz 导入播放记录、喜欢、推荐。
- 补发连接之前的听歌记录。
- 把“喜欢”同步为 Last.fm 的 love 或 ListenBrainz 的 feedback。
- 管理员替成员连接，或者查看成员的连接。
- 部署和真实账号验收：都需要另行授权。

## 技术文档

- 设计见 `design.md`，实施步骤与验证命令见 `implement.md`。
- Last.fm 官方文档对自动抓取返回 402，没能核对。设计按已知协议写，AC9 用真实账号验证。

## 规划决定记录

- 路线：人工选定。D1–D6 由 qlqq 在选择框中拍板。整体方案还要等 qlqq 审阅后批准实施。
- 2026-12-02 qlqq 选定：AC9 只用 ListenBrainz 的真实账号验收，通过后归档。Last.fm 暂时申请不到密钥，没有经过真实账号验收；以后有密钥时单独验。
