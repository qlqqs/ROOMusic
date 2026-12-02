# 实施计划：成员自行开启 Last.fm 或 ListenBrainz 同步

分支 `feat/member-scrobbling`，从本地 `main` 开。用 Orca 编排：后端实现、后端测试、前端三项，依赖关系如下。

| 步骤 | 执行者 | 依赖 | 内容 |
| --- | --- | --- | --- |
| 1 后端实现 | Codex `gpt-6.2-astra`（high） | 无 | 迁移、写入口、scrobbling 包、装配、接口样本 |
| 2 后端测试 | Codex `gpt-6.2-sol`（high） | 1 | 集成测试与上游模拟 |
| 3 前端 | 主代理 | 1 的接口样本 | 账号设置页“听歌同步”、管理员密钥对话框 |
| 4 验收 | 主代理 | 2、3 | 审阅、门禁、真实账号验收（需授权） |

## 1 后端实现

1. 迁移 0144（up、down 各一份）：
   - `play_history.started_at`，含回填；
   - `scrobble_accounts`、`scrobble_queue`；
   - 入队触发器和 `pg_notify`；
   - Last.fm 自定义密钥的实例级存储。
2. `listening.Record`、`RecordTrackAt` 写入 `started_at`；幂等重放的逻辑不变。
3. `backend/internal/scrobbling`：
   - 两个服务的客户端：Last.fm 的签名、授权、`track.scrobble`、`track.updateNowPlaying`；ListenBrainz 的 `validate-token`、`submit-listens`；
   - 连接管理、`state` 签名、应用密钥的取用顺序；
   - `Sender.Run`、`NowPlaying`；
   - `httpapi`。
4. `zones` 增加 `NowPlayingNotifier` 接口，在访问第一次推进进度时调用；`subsonic` 的 `submission=false` 也调用它。`app` 负责装配，启动发送循环。
5. 构建注入：`deploy/production/Dockerfile` 与 `.github/workflows/release.yml` 增加 `LASTFM_API_KEY`、`LASTFM_SHARED_SECRET`。缺值时只警告，不让构建失败。
6. 在 `backend/internal/upstreammock` 增加 Last.fm、ListenBrainz 的模拟端点，供集成测试和本地开发使用。
7. 录制接口样本 `backend/internal/app/testdata/api-samples/scrobbling/*.json`。至少覆盖四种状态：未连接、已连接、需要重新连接、Last.fm 不可用。

验证：
- `cd backend && mise exec -- go build ./...`
- `cd backend && mise exec -- go test ./internal/scrobbling/... ./internal/listening/... ./internal/zones/... ./internal/subsonic/... -count=1`
- `cd backend && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`
- 用 `ROOMUSIC_TEST_RUN` 收窄，只跑听歌记录、Subsonic scrobble、播放区计次的已有集成用例，以及接口样本用例。

## 2 后端测试（另一个代理，不改实现）

- 在播放区计次和 Subsonic 提交后，入队行对应每个已连接的服务；未连接、需要重新连接，以及开始时间超过 14 天的记录，都不入队。
- 发送：
  - Last.fm 分批，每批 50 条；ListenBrainz 用 `single` 或 `import`；
  - 带上 MusicBrainz 编号和界面显示的值；
  - 单条被忽略的删除；
  - 授权失效后连接改为需要重新连接，队列保留，重连后发出；
  - 暂时失败时退避；
  - 超过 14 天的删除。
- 断开连接、删除成员、删除播放记录，都会级联删除对应行。
- 正在播放：播放区每次访问只发一次，Subsonic 的 `submission=false` 会转发，失败时不影响播放和计次。
- 接口：
  - Last.fm 的 `state` 被篡改或过期时拒绝；
  - ListenBrainz 令牌无效时拒绝；
  - 普通成员填内网地址时被出站策略拒绝；
  - 管理员密钥的设置与清除，清除后已有连接改为需要重新连接；
  - 凭据只显示后四位，不出现在响应和日志里。
- 迁移回退。

验证：用 `ROOMUSIC_TEST_RUN` 只跑新增和改动过的用例，另跑 `go vet ./internal/app/ ./internal/scrobbling/...`。

## 3 前端

- `frontend/src/features/scrobbling/`：接口解码、请求 hooks、`ScrobblingSettings` 组件，挂到 `account-page.tsx`。
- Last.fm 回调：`/settings/account?lastfm=callback&token&state` 调用 complete 接口后，用 `replace` 清掉地址参数。
- 管理员密钥对话框可以复用 `source-key-row.tsx` 的交互。
- 验证：
  - tsc；
  - 定向 eslint；
  - 新增组件测试；
  - `src/test/api-contract.test.ts` 登记新样本。
- 用本地构建的前端只读打开生产页面截图，浅色、深色和手机宽度各一张。

## 4 验收与合入

- 审阅改动是否越界，检查有没有凭据出现在日志或响应里。
- 合入前在合并结果上跑依赖门禁、`go build ./...`，以及改动包的整包单测。
- 真实账号验收需要授权，并且要先部署：
  - 由 qlqq 在生产上连接自己的 Last.fm 和 ListenBrainz；
  - 分别从播放区和 Subsonic 客户端各放一首；
  - 核对对方页面上的正在播放、听歌记录、开始时间和 MusicBrainz 归并；
  - 断开后再放一首，确认不再发送。
- 部署前先确认本地构建的镜像有没有 Last.fm 内置密钥。没有内置值时，管理员要先在设置里填写。参考记忆“本地镜像缺 AcoustID 应用密钥”。

## 回滚点

- 迁移 0144 的 down 会删除新表和新列。
- 发送循环只在有连接时外发；回滚镜像后，未发记录随表一起删除。
