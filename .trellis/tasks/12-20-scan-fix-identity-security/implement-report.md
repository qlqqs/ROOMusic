# scan-fix-identity-security 实现报告

工作目录 `scan-identity-security`，分支 `fix/scan-identity-security`。未提交、未推送，没有新写测试。

## 1. 改动文件

### 后端代码

| 文件 | 说明 |
| --- | --- |
| `backend/internal/identity/throttle.go` | R7：限流状态机改为“占核对名额、只有失败才计数”；`Begin`/`BeginPassword` 加 ctx，名额满时排队；新增 `Attempt.Failed`、`Abandon`；来源窗口只记真实失败（去掉 stamp ID 与撤回） |
| `backend/internal/identity/source_throttle.go` | 改用共用的 `recordSourceFailureLocked` |
| `backend/internal/identity/login.go` | `CheckLogin` 增加 `cached` 参数（命中即通过、不进账号限流）；按核对结果调用 `Succeeded`/`Failed`/`Abandon`；`Login` 只在核对出凭据错误时返回 Attempt |
| `backend/internal/identity/passwords.go` | 当前密码核对改用新 Attempt 接口、核对完即释放名额；改密与重置函数的最后一个参数改为 `PasswordChangeHooks` |
| `backend/internal/identity/password_observer.go` | D2：新增 `CredentialRevoker` 接口与 `PasswordChangeHooks{Observer, Revokers}` |
| `backend/internal/identity/guard.go` | 超长密码在 bcrypt 哈希上也跑一次虚拟 bcrypt；D6：SHA-256 兼容分支注释改为中文并写明保留理由 |
| `backend/internal/identity/httpapi/handlers.go` | 退出时数据库出错返回 503、不清 Cookie；`WithCredentialRevokers`；登录失败日志兼容不带 Attempt 的复核失败 |
| `backend/internal/identity/httpapi/passwords.go` | 改密与重置传入 `passwordChangeHooks()` |
| `backend/internal/subsonic/auth/cache.go` | 缓存拆成 `hit`（只查）与 `verify`（未命中做 bcrypt 并写入），固定 5 分钟过期，不续期 |
| `backend/internal/subsonic/auth/authenticate.go` | `p` 方式：先查缓存再进限流；同一来源、用户名、密码的并发未命中用 singleflight 合并；`enc:` 解码失败时保留原文作合并键 |
| `backend/internal/subsonic/auth/service.go` | 增加 `flights singleflight.Group` |
| `backend/internal/subsonic/auth/api_keys.go` | D2：`RevokeUserCredentials` 在事务里删除该成员全部 API 密钥 |
| `backend/internal/subsonic/httpapi/routes.go` | 被限流时返回错误码 0 与带秒数的消息，不再返回 40 |
| `backend/internal/steward/token/store.go` | D2：`RevokeUserCredentials` 在事务里吊销该用户全部未吊销令牌 |
| `backend/internal/app/app.go` | 接线：`WithCredentialRevokers(subsonic, tokens.store)`；去掉已无用的 `reservedPaths` 配置项 |
| `backend/internal/app/steward.go`、`steward_tools.go` | D3：删 `stewardConfig.reservedPaths`，`ConfigTools` 新签名 |
| `backend/internal/library/stewardtools/config.go` | D3：删除 `add_library_root`、`add_root_exclusion` 及只为它们服务的预览、执行分支、`validateNewRoot`、`displayLibraryPath`；`ConfigTools(service, logger)` 不再接收程序自用目录 |
| `backend/internal/platform/egress/client.go` | D4：拒绝列表移除 `198.18.0.0/15`，注释写明原因；`2001:2::/48` 保持拒绝 |
| `backend/internal/networkproxy/settings.go` | 代理密码：新增 `ErrPasswordRequired` 与共用判断 `storedPassword`，保存和测试共用 |
| `backend/internal/networkproxy/httpapi/handlers.go` | 映射 400 `proxy_password_required`，中英文消息 |

### 仅为编译做的最小测试改动

| 文件 | 改动 |
| --- | --- |
| `backend/internal/identity/throttle_test.go` | 调用 `Begin`/`BeginPassword` 处补 `context.Background()`；`.stamps` 改为 `.failures`；删除 `TestLoginThrottleSuccessRemovesOnlyItsOwnSameTimeStamp`（断言已删除的 stamp ID 与 `stampID` 字段，无法编译） |
| `backend/internal/identity/source_throttle_test.go` | 补 `context.Background()` |
| `backend/internal/app/login_throttle_integration_test.go` | 补 `context.Background()` |
| `backend/internal/app/steward_config_c9_test.go` | `ConfigTools` 新签名；`stewardConfig` 去掉 `reservedPaths` 字段 |
| `backend/internal/steward/skills/admin_queues_test.go` | `ConfigTools` 新签名 |

### 规范与文档

| 文件 | 说明 |
| --- | --- |
| `.trellis/spec/backend/identity-contracts.md` | 登录限速改为“只有失败才计数、名额排队”；改密作废长期凭据与接线方式；超长密码计时；`CheckLogin` 的 `cached`；退出 503；正确/错误案例与必需测试 |
| `.trellis/spec/backend/identity-origin-contracts.md` | D5：新增“页面嵌入（接受的风险）”小节 |
| `.trellis/spec/backend/subsonic-contracts.md` | `CheckLogin` 签名、`CredentialRevoker`；鉴权顺序（缓存先于限流、singleflight、固定过期）；错误矩阵：限流返回 0；改密删除 API 密钥；测试表补两行 |
| `.trellis/spec/backend/steward-runtime-contracts.md` | 公网网段清单去掉 `198.18.0.0/15` 并写原因；访问令牌随改密、重置吊销 |
| `.trellis/spec/backend/steward-config-contracts.md` | D3：删工具表两行，写明添加目录与排除只走 `api_add_library_root`、`api_add_root_exclusion`；`ConfigTools` 签名 |
| `.trellis/spec/backend/outbound-proxy-contracts.md` | 密码沿用条件与 `proxy_password_required` |
| `.trellis/spec/backend/backup-management-contracts.md` | D11：上传备份由内置超级用户 `pg_restore`，管理员等同主机所有者 |
| `docs/architecture/adr/0005-steward-data-and-egress.md` | D4：决策记录与第 5 节写明 fake-ip 原因 |
| `docs/subsonic-clients.md` | API 密钥用法；改密、重置后密钥被删要重新配置；排查表补限流、密钥失效；删掉“不支持 API 密钥登录”这条过时说法（迁移 0146 起已支持） |
| `docs/steward-mcp.md`、`docs/upload-api.md` | 改密、重置后令牌自动吊销，需要重新配置 |

## 2. 每条需求的改法与取舍

### R7 Subsonic 合法并发被当成猜密码

- 限流状态机（`throttle.go`）：
  - `Begin` 不再预记失败，改为占一个核对名额：同一组合同时核对数不超过 `max(1, 阈值 - 当前失败数)`，超出的排队，直到有核对结束、账号被锁或 ctx 结束。
  - 失败才计数（`Failed`），到阈值锁定，等待档位不变。锁定前能尝试的猜测数以阈值（5）为上界，比设计稿建议的“阈值 + N”更紧，而且不需要新常量。
  - 锁过期后仍有失败计数时，每次只放一个核对。
  - 底层故障用 `Abandon` 只释放名额；原来是调 `Succeeded`，会把之前的失败计数一并清掉。
- 来源级：窗口只记真实失败，在途核对不占额度，去掉了 stamp ID 和“成功撤回”。合法突发不会再触发来源暂停，网页登录不会被 Subsonic 突发挡住。
  - 关于“后续成功应清除或缩短暂停”：暂停期间请求在查库前就被拒绝，核对不会发生，所以成功没法解除暂停（最多 1 分钟）。
  - 我没有让一次成功清掉来源的失败窗口。来源限流防的是换着账号撒网，攻击者用自己的有效账号登录一次就能清零，等于废掉这层保护。规范里写明了。
- p 方式：`CheckLogin` 新增 `cached` 回调，放在查账号之后、`Begin` 之前；命中直接通过，不占名额、不查账号锁。
  - 仍先查账号，停用和改密立即生效。
  - 来源暂停仍先于缓存生效：保留“暂停的来源不查库”的合同，暂停只由 30 次真实失败触发。
  - 同一来源、用户名、密码的并发未命中用 `singleflight` 合并，键里的密码是 sha256 摘要。共享核对用 `context.WithoutCancel`，不随单个请求取消。
  - 缓存从核对通过起固定 5 分钟，命中不续期，限制旧证明的寿命；每用户每 5 分钟最多一次 bcrypt，又有 singleflight 合并。
- t+s 方式不合并（每次盐不同），受名额约束，只有失败计数。
- 错误映射：被限流时返回 Subsonic 错误码 0，消息 `Too many failed sign-in attempts. Try again in N seconds`。OpenSubsonic 没有限流专用码，用 0 是为了不让客户端当成密码错误。
- 已知取舍：
  - 账号被别人锁住时，持有正确密码、命中缓存的客户端继续可用。缓存只存核对通过的结果，猜测命中不了。
  - 账号被锁后，网页登录正确密码仍是 429。

### D2 改密、重置作废密钥与令牌

- `identity` 新增 `CredentialRevoker.RevokeUserCredentials(ctx, tx, userID)`。Subsonic 服务删 `subsonic_api_keys`，管家令牌库写 `revoked_at`。
- `app` 经 `identityapi.WithCredentialRevokers(subsonic, tokens.store)` 注入，`identity` 不导入 subsonic 或 steward，依赖门禁通过。
- 调用位置在改密、重置的事务里，新哈希写入之后、提交之前。任何一步出错整个事务回滚，密码也不变，不会静默。
- `p` 缓存：提交后原有的 `sessionRevoked` 回调已调用 `subsonic.Forget`。另外缓存绑定哈希版本，改密后本来就不命中。
- 停用账号行为未改。
- 命令行 `roomusic reset-password` 原先不作废密钥和令牌；已按 D22 返工补上，见文末“返工：D22”。

### D3 删除专用目录工具

- 删除 `library/stewardtools` 里的 `add_library_root`、`add_root_exclusion`，以及只为它们服务的预览、执行分支和 `validateNewRoot`、`displayLibraryPath`。
- 接口工具版本 `api_add_library_root`、`api_add_root_exclusion` 不动：sensitive，路径为用户填写的 user field。
- 名字对照、审查证据（`SupportsReviewEvidence`）、提示词与技能文件里没有引用这两个专用名，无需改。
- `ConfigTools` 不再需要程序自用目录，删掉参数和 `stewardConfig.reservedPaths`，不留无用参数。
- 前端 `tool-labels.ts` 仍有这两个名字，按派活说明保留给旧对话显示。

### D4 fake-ip

- 移除 `198.18.0.0/15`，`2001:2::/48` 仍拒绝。原因写进 `IsPublicIP` 注释、ADR 0005 决策记录与第 5 节、运行时合同。

### 超长密码计时差

- `VerifyPassword` 遇到 bcrypt 哈希且密码超过 72 字节时，对虚拟哈希做一次同成本 bcrypt 再返回 false，与账号不存在时的路径耗时一致。
- 计数语义不变：两条路径都计一次失败。
- 没有选“查库前统一拒绝”：那样超长猜测不计数，还要改 Subsonic 与改密两条入口。

### 退出时数据库出错

- `sql.ErrNoRows`（会话已失效或不存在）照旧 200 并清 Cookie。
- 其他错误返回 503 `database_unavailable`（沿用登录的码与文案），不清 Cookie、不调用撤销回调。

### 代理密码

- `storedPassword(old, ciphertext, next)` 保存与测试共用：只有协议、主机、端口、用户名都没变才沿用已存密文。
- 任一项变了而没带密码，返回 `ErrPasswordRequired`，映射为 400 `proxy_password_required`。没有已存密码时不受限。
- 保存时先检查版本，再判断密码。
- 比较用 validate 规范化之后的值；主机大小写不同也算变化，从严处理。

### D5、D6、D11

- D5：写在 `identity-origin-contracts.md` 的“页面嵌入（接受的风险）”。
- D6：`guard.go` 注释改为中文并写明保留理由。
- D11：写在 `backup-management-contracts.md` 第 9 节。

### 前端会碰到的接口变化

| 接口 | 状态码 | code | 含义 |
| --- | --- | --- | --- |
| `PUT /api/v1/admin/network/proxy`、`POST /api/v1/admin/network/proxy/test` | 400 | `proxy_password_required` | 协议、主机、端口、用户名有变化且没带密码（与前端已约定） |
| `POST /api/v1/auth/logout` | 503 | `database_unavailable` | 新增：服务端撤销会话失败，Cookie 未清，会话仍有效，可重试 |
| `POST /api/v1/auth/password`、`POST /api/v1/users/{id}/password` | 200（不变） | — | 响应不变；副作用：该账号 Subsonic API 密钥全部删除、管家访问令牌（含仅上传令牌）全部吊销。前端应失效 Subsonic 密钥列表与令牌列表的查询，并提示重新配置客户端 |
| `/rest/*`（非前端） | 200 | Subsonic 错误 0 | 被限流，消息带剩余秒数；原来是 40 |

响应字段没有新增或删除，接口样本没有增删。

## 3. 验证（本轮实际运行，都在 `backend/` 下用 `mise exec --`）

| 命令 | 结果 |
| --- | --- |
| `gofmt -l <全部改动的 .go 文件>` | 通过（输出为空） |
| `go build ./...` | 通过 |
| `go vet ./internal/identity/... ./internal/subsonic/auth/ ./internal/subsonic/httpapi/ ./internal/steward/token/... ./internal/library/stewardtools/ ./internal/networkproxy/... ./internal/platform/egress/ ./internal/app/ ./internal/steward/skills/` | 通过 |
| `go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1` | 通过 |
| `go test ./internal/app -run '^TestStewardAPIRouteCoverage$' -count=1` | 通过 |
| `go test ./internal/app -count=1` | 通过（集成用例未连库，跳过） |
| `go test ./internal/subsonic/auth/ ./internal/subsonic/httpapi/ ./internal/steward/token/... ./internal/library/stewardtools/ ./internal/networkproxy/... ./internal/steward/skills/ -count=1` | 通过 |
| `go test ./internal/platform/egress/ -count=1` | 失败 1 项，属有意变化，见下 |
| `go test ./internal/identity/ -count=1` | 有意变化导致失败和挂起；整包跑会卡到超时，所以逐个用例 `-run '^X$' -timeout 10s` 跑，结果见下 |

没有跑集成测试（实现代理不连库）。

### 因有意行为变化失败的既有用例（交测试代理改）

单元，`internal/identity`：

- 旧“预计数”语义，现在挂起（`Begin` 在名额满时排队，测试没有释放名额）：
  - `TestLoginThrottleSourceIsolationAndExactUsername`
  - `TestLoginThrottleConcurrentAttemptsPrecount`
  - `TestLoginThrottleForgetsAt24Hours`
- 旧语义断言 `Begin` 后的 `Failures()` 快照或预计数的来源额度，现在失败：
  - `TestSourceThrottleLoginStateIndependent`
  - `TestLoginThrottleThresholdBackoffAndRejectedAttemptsDoNotCount`
  - `TestLoginThrottleSuccessClearsOnlyThisCombination`
  - `TestLoginThrottleSourceLimitPauseAndRejectedAttemptsDoNotCount`
  - `TestLoginThrottleSourceSlidingWindowBoundary`
  - `TestLoginThrottleFingerprintResetAndSourcePause`
  - `TestLoginThrottleBoundedAccountsEvictOldestAndSweep`
  - `TestLoginThrottleBoundedSourcesEvictOldestAndSweep`
  - `TestLoginThrottleStaleSuccessCannotClearRecreatedState`
  - `TestLoginThrottlePasswordNamespaceHasNoSourceQuota`
  - `TestLoginThrottlePasswordSuccessClearsSameFingerprint`
- 已删：`TestLoginThrottleSuccessRemovesOnlyItsOwnSameTimeStamp`（stamp ID 机制已删除）。
- 写新用例时：失败要先 `Begin` 再调 `Failed()`，`Failures()`、`LockedFor()` 只在 `Failed()` 之后有意义。

单元，`internal/platform/egress`：

- `TestIsPublicIP`：`198.18.0.1` 期望 false，现在是公网（D4）。

集成（推测，未运行），`internal/app`：

- `login_throttle_integration_test.go` 里直接调 `throttle.Begin` 断言预计数或来源额度的用例，至少有：
  - `TestPostgreSQLLoginThrottleDatabaseErrorsDoNotCount`（`attempt.Failures() != 1`，且循环 30 次 `Begin` 不释放会挂起）
  - `TestPostgreSQLLoginThrottleSourceLimitAndRecovery` 等。
  - 要整文件核对。
- `TestPostgreSQLSubsonicSharesWebLoginThrottle`：
  - 锁定后用正确密码 `ping` 期望 40，现在缓存命中直接成功（需求“命中不进限流”）；
  - 未预热或锁定时被限流的 Subsonic 响应现在是错误码 0，不是 40。
- `steward_config_c9_test.go`：调用 `add_library_root`、`add_root_exclusion` 的地方都会报工具不存在，共 16 处，涉及：
  - `TestPostgreSQLC9ConfigToolsSuccessPreviewAndBoundaries`
  - `TestPostgreSQLC9StewardAllConfigToolsRequireHuman`
  - `TestPostgreSQLC9PreviewPathsAndTargetCards`
  - `TestPostgreSQLC9DatabaseErrorsAndRecordFailureLog`
  - 以及 `invoke`/`preview` 辅助所在用例。
- `outbound_proxy_integration_test.go` 探测用例的 `unreachable`、`target`、`timeout`、`authentication` 子用例改了端口而没带密码，现在得到 400 `proxy_password_required`。`authentication` 带了错误密码，不受影响。
- 改密、重置相关的 Subsonic API 密钥与管家令牌用例：若有“改密后密钥仍可用”的断言会失败，我没找到这样的断言。

## 4. 遗留与范围外发现（未动）

- （已由 D22 返工解决）命令行 `roomusic reset-password` 作废 API 密钥与令牌。
- 旧 SHA-256 哈希账号的核对是快速 sha256，而不存在的账号跑虚拟 bcrypt：这些旧账号有与密码长度无关的计时差，可借此判断账号存在。只影响正式版前建立、此后没改过密码的账号，属既有问题。
- `docs/subsonic-clients.md` 原写“不支持 OpenSubsonic 的 API 密钥登录”，与迁移 0146 起的实现不符，已顺带改正（D2 要求改这份文档）。
- 前端需要做的（不在本任务）：
  - 退出 503 的提示；
  - 改密、重置后失效密钥与令牌列表、提示重新配置；
  - `proxy_password_required` 已约定。

## 返工：D22（命令行重置也作废密钥与令牌）

### 改动文件

| 文件 | 说明 |
| --- | --- |
| `backend/internal/identity/passwords.go` | `ResetPasswordByUsername` 增加 `hooks PasswordChangeHooks` 参数，与网页重置共用 `resetPassword`；注释去掉“不经过装配的回调” |
| `backend/cmd/roomusic/reset_password.go` | 用命令行已有的连接构造 `subsonicauth.New(database, nil, nil, nil)` 与 `token.NewStore(database, nil)`，作为 `Revokers` 传入。两者只用传入的事务，不需要实例密钥、限流器或用户读取。成功后多输出一行：“这个账号的 Subsonic API 密钥和管家访问令牌已全部作废，相关客户端需要重新配置。” |
| `backend/internal/app/login_throttle_integration_test.go` | 仅为编译：第 237 行 `ResetPasswordByUsername` 调用补 `identity.PasswordChangeHooks{}`（否则 app 包编译不过，依赖门禁跑不了） |
| `.trellis/spec/backend/identity-contracts.md` | “改密码与重置密码”改为命令行也作废；“命令行恢复”补作废规则、两行成功文案；必需测试补断言 |
| `.trellis/spec/backend/subsonic-contracts.md` | 命令行重置同样删除 API 密钥 |
| `.trellis/spec/backend/steward-runtime-contracts.md` | 命令行重置同样吊销令牌 |
| `deploy/production/README.md` | 运维命令表“重置密码”一行说明退出登录、密钥与令牌作废 |
| `docs/subsonic-clients.md`、`docs/steward-mcp.md` | 写明命令行重置同样作废密钥、令牌；命令行重置后副本被删，要先确认一次密码 |

没有新增观察者：命令行重置后，密码副本仍由 0081 的触发器删除，不写新副本。

### 验证（backend/ 下，`mise exec --`，本轮实际运行）

| 命令 | 结果 |
| --- | --- |
| `gofmt -l cmd/roomusic internal/identity` | 通过（输出为空） |
| `go build ./...` | 通过 |
| `go vet ./cmd/roomusic/ ./internal/identity/` | 通过 |
| `go vet ./internal/app` | 通过（修正第 237 行之后） |
| `go test ./cmd/roomusic/ -count=1` | 通过（`TestPostgreSQL` 前缀用例不连库，跳过） |
| `go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1` | 通过 |

### 交给测试代理

- 有意的文案变化：`cmd/roomusic/reset_password_test.go` 第 484、552、599 行断言的成功输出少了新加的那一行。涉及 `TestPostgreSQLResetPasswordCommandRevokesSessionsAndChangesPassword`、`TestPostgreSQLResetPasswordCommandDisabledAccountRemainsDisabled` 及第 599 行所在用例。这些是集成用例，本轮未运行，连库后会失败，需要补上第二行。
- 建议补用例：命令行重置后该账号的 `subsonic_api_keys` 为空、`steward_access_tokens` 全部有 `revoked_at`。
