# scan-fix-identity-security 测试报告

工作目录 `scan-identity-security`，分支 `fix/scan-identity-security`。未提交、未推送，没有派生子代理。没有修改实现代码（见第 4 节）。

## 1. 改动文件

### 修改的既有测试

| 文件 | 说明 |
| --- | --- |
| `backend/internal/identity/throttle_test.go` | 按“只有失败才计数、名额排队”重写：新增 `failThrottle`/`failPassword`（先 Begin 再 Failed），Begin 统一带 5 秒上限的 ctx，排队写错时报错而不是挂起；14 个旧用例改写，新增 5 个 R7 用例（见第 2 节） |
| `backend/internal/identity/source_throttle_test.go` | `TestSourceThrottleLoginStateIndependent` 改为记真实失败 |
| `backend/internal/platform/egress/client_test.go` | `TestIsPublicIP`：198.18.0.0/15 内地址（含边界与 IPv4 映射）为公网；`2001:2::/48` 内地址仍被拒 |
| `backend/internal/app/login_throttle_integration_test.go` | `DatabaseErrorsDoNotCount`、`SessionWriteErrorsDoNotCount` 改用记真实失败的来源额度探针（新辅助 `requireSourceQuotaUnused`） |
| `backend/internal/app/subsonic_integration_test.go` | `TestPostgreSQLSubsonicSharesWebLoginThrottle` 按新语义改写；新增并发用例与 `requireSubsonicThrottled` |
| `backend/internal/app/steward_config_c9_test.go` | 删掉调用两个专用目录工具的部分，改经目录服务准备数据；工具数 24→22、共享工具 11→9；新增目录工具单元用例 |
| `backend/internal/app/outbound_proxy_integration_test.go` | 探测用例改端口的子用例带上密码；新增 `proxy_password_required` 集成用例 |
| `backend/cmd/roomusic/reset_password_test.go` | 三处成功输出补第二行（D22 文案）；新增作废与回滚两个集成用例 |

### 新增测试文件

| 文件 | 说明 |
| --- | --- |
| `backend/internal/identity/login_test.go` | 假数据库驱动下的 `CheckLogin`：缓存先于限流、底层故障不清失败计数、超长密码两条路径耗时一致 |
| `backend/internal/subsonic/auth/authenticate_test.go` | 假数据库驱动下的 `Authenticate`：并发未命中合并、p 缓存先于限流 |
| `backend/internal/subsonic/httpapi/routes_test.go` | 被限流映射为错误 0 且消息带秒数；凭据错误与停用仍是 40 |
| `backend/internal/identity/httpapi/logout_test.go` | 退出：数据库报错 503、会话不存在 200、成功三种结果 |
| `backend/internal/networkproxy/settings_test.go` | `storedPassword` 的沿用与拒绝规则 |
| `backend/internal/app/password_credential_revoke_integration_test.go` | D2：改密、重置后密钥与令牌失效、p 缓存失效、撤销失败回滚、停用行为不变 |

## 2. 每条需求的测试与取舍

各用例“改动前是否失败”的依据：标“已验证”的，是临时换回基线实现跑过、确认失败后恢复的；标“编译失败”的，用到了新接口（如 `Begin(ctx, …)`、`Abandon`、`CheckLogin` 的 `cached` 参数、`storedPassword`），基线下编译不过；其余是按断言与基线行为推断的。

### R7 限流

| 验收点 | 用例 | 改动前 |
| --- | --- | --- |
| 20 个并发正确凭据全部成功、失败计数为 0 | `TestLoginThrottleConcurrentCorrectCredentialsNeverCount`（单元，另断言同时核对数不超过 5、之后仍有完整 5 次额度）；`TestPostgreSQLSubsonicConcurrentCorrectCredentialsNeverThrottle`（集成，p、t+s、enc: 三种方式各 20 个并发，之后错 4 次不锁、网页登录不受影响） | 编译失败；集成用例按基线预计数会有请求被锁 |
| 错误密码在阈值处锁定 | `TestLoginThrottleThresholdBackoffAndRejectedAttemptsDoNotCount`（改写，另断言来源窗口只记 5 次真实失败） | 改写的旧用例 |
| 并发错误密码时，锁定前的核对数以阈值为上界 | `TestLoginThrottleConcurrentWrongPasswordsBoundedByThreshold`（16 个并发，恰好核对 5 次，其余 11 个收到账号限流） | 基线也满足上界（预计数），这条保护的是不变量 |
| 排队请求在账号被锁时收到限流 | `TestLoginThrottleQueuedAttemptThrottledWhenAccountLocks` | 编译失败 |
| 排队请求在 ctx 取消时退出；名额释放后继续 | `TestLoginThrottleQueuedAttemptHonoursContextAndProceedsOnRelease` | 编译失败 |
| p 缓存先于限流（账号被锁时缓存命中仍成功） | `TestCheckLoginCachedHitBypassesAccountThrottle`（identity 层）；`TestAuthenticateCachedPasswordBeforeThrottle`（Subsonic 层，`Forget` 后回到限流）；集成 `TestPostgreSQLSubsonicSharesWebLoginThrottle` | Subsonic 层**已验证**：基线返回 too many attempts |
| 同一凭据并发未命中只做一次 bcrypt | `TestAuthenticateMergesConcurrentPasswordMisses` | **已验证**：基线下请求被限流 |
| 底层故障用 Abandon，不清掉已有失败计数 | `TestLoginThrottleAbandonKeepsFailures`（throttle 层）；`TestCheckLoginVerifyErrorKeepsFailures`（`CheckLogin` 层） | 编译失败；按基线逻辑，`Succeeded` 会把计数清零 |
| 被限流的 Subsonic 响应是错误码 0，消息带秒数 | `TestAuthFailureThrottledIsGeneralErrorWithSeconds`；集成 `requireSubsonicThrottled` | 基线返回 40 |

- 并发合并用例的做法：
  - 假驱动把读用户的查询阻塞在闸门上，等 100ms 后记下这段时间的读用户次数，再放行。
  - 合并后应为 1 次，没有合并的实现会是多次。
  - 这里只依赖“这段时间里其余请求已经进入合并”，不依赖机器速度。
  - 计数是“核对途中的读用户次数”，没有直接数 bcrypt：bcrypt 调用没有可注入点，我没有为测试改实现。

### D2 与 D22

| 验收点 | 用例 |
| --- | --- |
| 本人改密、管理员改自己的密码、管理员重置他人之后，API 密钥（Subsonic 错误 44）与管家令牌（MCP 401）都认证失败 | `TestPostgreSQLPasswordChangeRevokesLongLivedCredentials`（三个子用例） |
| 命令行 reset-password 之后，密钥删除、令牌写入吊销时间，其他账号不受影响 | `TestPostgreSQLResetPasswordCommandRevokesAPIKeysAndStewardTokens` |
| p 缓存命中的请求在改密后失败 | 同上三个子用例：先预热缓存，改密后旧密码返回 40、新密码可用 |
| 撤销任一步出错时整个事务回滚、密码不变 | `TestPostgreSQLPasswordResetRevokeFailureRollsBack`（分别让 `subsonic_api_keys`、`steward_access_tokens` 的写入报错：503 `database_unavailable`，哈希、会话、密钥、令牌都不变）；`TestPostgreSQLResetPasswordCommandCredentialRevokeFailureRollsBack`（命令行） |
| 停用账号的行为不变 | `TestPostgreSQLDisabledAccountKeepsLongLivedCredentials`（停用期间两者都失败，恢复后原凭据照常可用，说明停用不删除凭据） |

- 每个子用例都另断言：旁观账号的凭据仍有效，本人改密后新建的凭据可用。
- 改动前，改密只撤销会话，密钥与令牌仍有效，这些断言会失败。

### D3 删除专用目录工具

- `TestC9FolderAdditionsOnlyThroughSensitiveAPITools`（单元，不连库）断言以下几点：
  - `ConfigTools` 里已没有 `add_library_root`、`add_root_exclusion`；
  - 同目录的 `list_library_roots`、`set_library_root_enabled`、`remove_root_exclusion` 仍在；
  - `api_add_library_root`、`api_add_root_exclusion` 是 sensitive、ScopeShared、不可撤销；
  - 它们的 `path` 在 user_fields 里，不在模型输入的 schema 里。
- c9 既有用例的改法：
  - 需要目录或排除时，经 `library.Service.AddRoot`、`AddExclusion` 准备数据（新辅助 `c9AddRoot`）；
  - `DatabaseErrorsAndRecordFailureLog` 的收据失败改由 `set_library_root_enabled` 触发，断言目录状态回滚为 active。

### D4

- `TestIsPublicIP`：198.18.0.0、198.18.0.1、198.19.255.255、`::ffff:198.18.0.1` 视为公网；`2001:2::1`、`2001:2:0:ffff::1` 仍被拒。

### 超长密码计时

- `TestCheckLoginOverlongPasswordTimingMatchesMissingAccount`：账号存在（真实 bcrypt 哈希）与不存在两条路径各跑 3 次、取最小值，要求两者相差在 4 倍以内，同时断言两条路径都计一次失败。
- 比较的是两条路径耗时的量级，不依赖机器速度。
- **已验证**：换回基线 guard.go 后失败，账号存在 1.29µs，不存在 46.7ms。

### 退出

- `TestLogoutDatabaseResults`（假驱动）覆盖三种结果：
  - 数据库报错：503 `database_unavailable`、不清 Cookie、不调撤销回调；
  - 会话已不存在：200 并清 Cookie、不调回调；
  - 撤销成功：200、清 Cookie、回调收到用户 ID。
- 基线下报错情况返回 200 并清 Cookie。

### 代理密码

- 单元 `TestStoredPasswordOnlyForSameTarget`：
  - 覆盖协议、主机（含大小写）、端口（含变为空）、用户名的变化；
  - 有已存密码时拒绝，没有已存密码时不受限；
  - 目标不变时沿用；端口两边都为空视为未变。
- 集成 `TestPostgreSQLOutboundProxyPasswordRequiredOnTargetChange`：
  - 四项任一变化且不带密码时，PUT 与 POST …/test 都返回 400 `proxy_password_required`，已存密文不变，响应不泄露密码；
  - 都不变时，测试接口照常探测，保存沿用原密文；
  - 没有已存密码时换主机不受限；
  - 变化时带上新密码可以保存。

### 删除或拆掉的旧用例

| 旧用例 | 处理与理由 |
| --- | --- |
| `TestLoginThrottleSuccessRemovesOnlyItsOwnSameTimeStamp` | 实现代理已删。它断言的 stamp ID 机制已删除，来源窗口只记真实失败，成功不再需要撤回时间戳，新语义下没有对应行为 |
| `TestLoginThrottleConcurrentAttemptsPrecount` | 改写为 `TestLoginThrottleConcurrentWrongPasswordsBoundedByThreshold`：保留“锁定前最多 5 次”的上界，按新语义由名额而不是预计数保证 |
| `TestLoginThrottleStaleSuccessCannotClearRecreatedState` 的 forgotten、evicted 子用例 | 删除，保留 fingerprint 子用例，用例改名 `…ClearReplacedState`。理由如下： |
| | 新实现里，有核对在进行的状态不会被遗忘清理或淘汰；遗忘改为原地清零，不重建状态。 |
| | 因此“旧尝试清掉重建状态”这两种情形不会发生。 |
| | 改为在 `TestLoginThrottleBoundedAccountsEvictOldestAndSweep` 里断言在途状态不被淘汰。 |
| c9 `PreviewPathsAndTargetCards` 里 `add_library_root` 的路径校验与同名目录显示部分 | 删除。这些只校验已删工具自己的预览与路径校验。接口工具走目录 HTTP 接口，由该接口的用例负责 |

## 3. 实际运行的验证（都在 `backend/` 下，`mise exec --`，本轮运行）

| 命令 | 结果 |
| --- | --- |
| `go vet ./...`（开始时确认所有测试能编译） | 通过 |
| `go test ./internal/identity/ -run 'Throttle' -count=1 -timeout 120s`（改写后逐组跑，统一 ctx 上限保证不挂起） | 通过 |
| `go test ./internal/identity/... ./internal/subsonic/auth/ ./internal/subsonic/httpapi/ ./internal/networkproxy/... ./internal/platform/egress/ -count=1 -timeout 300s`（整包单元） | 通过 |
| `go test ./internal/app -run '^(TestPackageDependencyDirections\|TestStewardAPIRouteCoverage)$' -count=1` | 通过 |
| `go test ./internal/app -run '^(TestC9FolderAdditionsOnlyThroughSensitiveAPITools\|TestStewardAPIRouteCoverage)$' -count=1` | 通过 |
| `go vet ./internal/app/ ./cmd/roomusic/` 与 `gofmt -l internal/ cmd/` | 通过（输出为空） |
| 改动前失败验证：临时换回基线 `guard.go` 跑 `-run Overlong`；临时换回基线的 identity 与 subsonic/auth 实现跑 `-run TestAuthenticate` | 均按预期失败，随后恢复实现文件，diff 与恢复前一致 |
| `ROOMUSIC_TEST_RUN='^(…43 个用例…)$' ./scripts/test-integration.sh`（经 `sg docker`，用例名单在 `temp/scan-identity-test/run.txt`，`go test -list` 核对 43 个全部命中） | 43 个全部 PASS，0 SKIP；`internal/app` 140s，`cmd/roomusic` 31s。日志在 `temp/scan-identity-test/integ1.log` |

- 第一次跑集成脚本失败：当前会话没有 Docker 组身份，报 permission denied，没有运行任何用例。按本机说明改用 `sg docker -c` 重跑后通过。
- 集成用例名单：
  - 登录限流 7 个、改密限流 2 个；
  - Subsonic 认证 6 个；
  - D2 新增 3 个；
  - 本人改密、管理员重置相关 7 个，同源与同主机生命周期 2 个；
  - 上传令牌共用 MCP 限流 1 个；
  - c9 共 6 个；
  - 代理 3 个；
  - 命令行重置 6 个。
- 没有运行：
  - `-race`：本机没有 gcc，交给 CI；
  - `internal/app` 整包单元测试：实现代理已跑过；我只改了该包的集成用例，新增的唯一单元用例已单独跑过；
  - 整包集成测试。

## 4. 遗留与范围外发现

- 实现代码：没有发现需要修的缺陷，没有改动。
- 以下是观察到的行为，未改动：
  - 已修：限流消息在 1 秒时原写作 “Try again in 1 seconds”。现在 1 秒时写 “1 second”，其余写 “N seconds”。改了 `subsonic/httpapi/routes.go`，`routes_test.go` 补了 1 秒的期望，`subsonic-contracts.md` 同步。`go test ./internal/subsonic/httpapi/ -count=1` 通过。
  - 合并核对的共享 ctx：Subsonic p 方式合并核对用 `context.WithoutCancel`。核对在名额满时排队，单个客户端断开后，共享核对仍会等到有名额或账号被锁才结束，等待时间受同账号其他核对约束，不会无限期。
  - 来源暂停仍先于缓存生效：被暂停的来源即使缓存命中也被挡（最多 1 分钟），这与实现报告和规范一致。
- 集成用例新增的接口样本：无。我没有改接口样本，也没有跑前端契约测试。
