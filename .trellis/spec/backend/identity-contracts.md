# 身份与成员合同

## 1. 范围与触发

当代码涉及初始化管理员、登录与当前用户（查看者）响应、成员创建/停用/会话撤销、改密码与重置密码、命令行恢复密码、密码规则、登录与当前密码核对的限速、来源校验与会话 Cookie，以及这些接口的写入失败映射时，
遵守本合同。请求与响应的通用规则（错误信封、JSON 请求体、分页）、HTTP 缓存与数据库迁移见
[Core 0 当前运行合同](./core0-runtime-contracts.md)；目录新增与停用、恢复的幂等见 [目录与扫描流程合同](./library-scan-contracts.md)。

## 2. 接口签名

- 用户更新请求：`{ "disabled": boolean }`；响应：`{ "disabled": boolean }`。
- 查看者：初始化管理员（`POST /setup/admin`，201）、登录（`POST /auth/login`）的响应为
  `{ "id": UUID, "username": string, "role": "admin" | "user" }`。前端用 `id` 与 `role` 判断是否同一查看者、成员表里哪一行是“你”，
  用户名只用于显示。
- 当前用户 `GET /auth/me` 返回上述查看者字段，另含 `locale`。已设置时为 `"zh-CN"` 或 `"en"`，未设置时为 `null`。
- 登录用户通过同源请求 `PUT /auth/me/locale` 更新自己的账号语言。请求体为 `{"locale":"en"}` 或 `{"locale":"zh-CN"}`，成功返回 204 空响应；缺少字段或取值无效返回 400。迁移 `0158_user_locale` 在 `users.locale` 保存此值，回退删除该列。
- 自助改密码：`POST /auth/password`，请求 `{ "current_password"?: string, "new_password": string }`，
  管理员的 `current_password` 可省略，若提供则忽略；成员仍需提供，省略按空串处理并得到 `403 current_password_incorrect`。
  响应 `200 { "password_changed": true }`，不重新设置 Cookie。“再输入一次”只在前端比较。
- 管理员重置密码（2026-11-05）：`POST /users/{id}/password`，请求 `{ "password": string }`，响应 `200 { "password_reset": true }`。
  用独立端点，不扩展 `PATCH /users/{id}`（那里只接受 `disabled`）。

## 3. 合同

### 来源与会话 Cookie（2026-11-05）

完整的三模式配置表、`FromHost` / 守卫签名、判定顺序与 Cookie 规则见[来源与会话 Cookie 合同](./identity-origin-contracts.md)，
触及来源配置、守卫或应用装配时必须同时读取。`config.Load` 一次确定 `legacy` / `allow-list` / `same-host`，
生产默认不填清单，按 Origin 与请求 Host 规范化后是否一致放行；清单仍可选，开发无清单的旧行为不变。
清单与主机一致模式共用 `trustedOrigin` 判定来源与 Cookie `Secure`，拒绝时记录有界的 `identity.origin.rejected` WARN 日志。

### 身份与成员接口

- 初始化管理员与新建成员的密码只允许 6–72 位可打印 ASCII（U+0020–U+007E，含空格），由
  `identity.ValidPassword` 与 `MinPasswordLength`、`MaxPasswordLength` 统一校验。字符数与字节数一致，且不超过 bcrypt 的 72 字节上限。
  不合规返回 `400 invalid_input`，不调用 bcrypt、不写库；提示“用户名不能为空，密码需要 6 到 72 位英文字母、数字或符号”。登录不检查新密码规则，兼容已有账号。
- 写入失败只按 PostgreSQL 唯一约束冲突（`*pgconn.PgError`，SQLSTATE `23505`）判断“已存在”：新建成员映射 `409 username_taken`，
  初始化管理员（插入用户、写入初始化标记或提交）映射 `409 setup_closed`。其他数据库错误一律 `503 database_unavailable`，
  不伪装成冲突。
- `PATCH /users/{id}` 与 `POST /users/{id}/sessions/revoke` 先校验路由 ID 是 UUID，否则 `400 invalid_id` 且不访问数据库；
  撤销未知用户的会话返回 `404 not_found`，不再对任何 ID 都返回 200。
- `GET /users` 读某一行或遍历失败时返回 `503 database_unavailable`，不静默跳过：列表不能少人而不报错。
- 401 的 message 一律是“需要登录”，与角色无关（403 的“需要管理员权限”不变）；前端仍按错误码选文案。
- 成员写操作（创建、停用/启用、撤销会话）没有 `Idempotency-Key`，也不写操作记录。F3 裁决（2026-10-02）把它延到 M3 决定；M3 裁决（G6，2026-10-13）
  **不纳入 M3**（见 [ADR 0003](../../../docs/architecture/adr/0003-governed-operations.md) 与[受治理操作合同](./governance-contracts.md)第 11 节）：
  重复创建已被用户名唯一约束挡住，家庭场景价值低，接入会牵动身份接口里 SQL 的抽取，单独做更好审查。原计划作为独立小任务接入，
  2026-11-03 的路线调整（R4，只有一个管理员）撤销该任务，不再做。现状：停用/启用设定绝对状态，重复执行
  结果相同；撤销会话重复执行只是再撤销一次；重复创建得到 `409 username_taken`，不会建出第二个账号。前端对结果不明的成员操作
  不重试，刷新列表让管理员核对。
- `Guard.Usernames(ctx, ids)`（M3）批量返回用户 ID（小写 UUID）到用户名，不存在的用户没有键；操作记录页用它显示“谁”，只返回用户名，不返回角色或其他字段。

### 登录限速（2026-11-05）

策略在 `identity/throttle.go`，SQL 在 `identity/login.go`，日志在 handler。
构造：`NewLoginThrottle(now func() time.Time)`。

```go
func (t *LoginThrottle) Begin(ctx context.Context, username, source string, fingerprint [8]byte) (*Attempt, error)
func (t *LoginThrottle) BeginPassword(ctx context.Context, userID string, fingerprint [8]byte) (*Attempt, error)
func (a *Attempt) Succeeded() // 释放名额，清本组合失败计数
func (a *Attempt) Failed()    // 释放名额，记一次失败（账号；登录另计来源）
func (a *Attempt) Abandon()   // 底层故障：只释放名额
```

只有核对失败才计数（2026-12-20 起，取代原来的“预计数、成功撤回”）。`Begin` 占用一个核对名额：
同一组合（用户名 + 来源，或改密命名空间的用户 ID）同时核对的数量不超过 `max(1, accountThreshold - 当前失败数)`；
登录另占来源名额：同一来源换着用户名也一样，窗口内的失败加核对中的请求不超过 `sourceLimit`。超出的请求排队，等到有核对结束、账号被锁或 ctx 结束（返回 ctx 错误，按读错处理）。
因此锁定前能尝试的猜测数以阈值为上界，同一组正确凭据的并发请求（Subsonic 客户端同步封面墙）全部成功、不计失败。
核对结束必须调用三者之一，重复调用无效。
`Login` 返回 LoginResult（User/Token）、Attempt、error；只有核对出凭据错误时带 Attempt（Failures/LockedFor 为 `Failed` 记录后的快照），
事务内复核失败（期间改了密码或停用）也是凭据错误但不带 Attempt、不计数。`ThrottledError` 含 `Scope`（account/source）、`RetryAfter`、`Started`（首次来源暂停）。
`identityapi.New(database, guard, throttle, logger)`：nil 限速器用真实时钟，nil logger 丢弃；`app.WithLoginThrottle` 注入假时钟。
独立实例，重启清空；每操作读一次时钟。

- 来源仅取 `RemoteAddr`：`netip.ParseAddrPort` 失败再 `ParseAddr`，失败用 `unknown`；去 zone、`Unmap()`，IPv4 完整地址、IPv6 掩码后的 /64。
  不读转发头、不改写 RemoteAddr；反代共用来源，局域网独立。
- 用户名原样匹配，不折叠/去空白；键存 `sha256(username)` 与来源。

| 常量 | 规则 |
| --- | --- |
| `accountThreshold=5` | 第 5 次失败仍 401，后续拒绝不计数、不延长等待 |
| `baseWait=1m`、`maxWait=15m` | 第 5–9 次失败后等 1/2/4/8/15 分钟，此后 15；移位先判上限 |
| `accountForget=24h` | 最后失败满 24 小时遗忘；成功只清本组合 |
| `sourceLimit=30`、`sourceWindow=1m`、`sourcePause=1m` | 窗口只含已确认的失败，满 30 次后的下一次请求拒绝并暂停 1 分钟；成功不加也不撤。核对中的请求占名额，名额用完时排队、不拒绝 |
| `maxAccounts=10000`、`maxSources=4096` | 每来源最多 30 项；每分钟随 Begin 清理，无后台协程 |

清理没有在途核对、未锁定且满 24h 的账号，窗口空、暂停结束且没有在途核对的来源；满表先清理再淘汰最旧失败项，有在途核对的不淘汰（全部在途时短暂超出上限）。
窗口 `(now-1m, now]`。失败数归零且没有在途核对的组合随即删除；旧尝试（指纹变化、淘汰后重建）只改它自己的状态，不清除重建的状态。
来源暂停期间请求在查库前就被拒绝，核对不会发生，因此成功不解除暂停，最多再等 1 分钟。

顺序：同源 → JSON → 来源检查（拒绝不查库）→ 查启用用户 → 指纹 → （Subsonic `p` 方式先查缓存，命中即通过）→ Begin 持锁复查并占名额 → bcrypt → Succeeded/Failed。
`sql.ErrNoRows` 视为凭据错，其他读错 503、不计数。不存在/停用做等价 bcrypt：`sync.Once` 用随机串和 DefaultCost 建虚拟哈希。
旧 SHA-256 校验不变（保留理由见 `VerifyPassword` 注释：bcrypt 迁移前建立、之后没改过密码的账号仍靠它登录）；正确时 Succeeded，再建 24h 会话；写错 503、不计数。
bcrypt 哈希遇到超过 72 字节的密码不比较，但仍对虚拟哈希做一次同成本 bcrypt，与账号不存在时耗时一致；仍计一次失败。
指纹取 `sha256(password_hash)` 前 8 字节，不存在/停用为零；变化丢弃旧状态，重置后可立即登录。
账号锁定仍查库识别指纹、不核对密码；来源暂停不随重置解除，最多再等 1 分钟。
429 `too_many_attempts` 带 Retry-After（剩余时间向上取整秒数，至少 1），登录文案“登录失败次数太多，请过几分钟再试”，不结束会话。

日志：401 写 INFO `identity.login.failed`：`module=identity`、`request_id`、`source`、`username`、`consecutive_failures`；
开始等待写 WARN `identity.login.throttled`，加 `scope`、`retry_after_seconds`，来源事件省略用户名/次数。
用户名截前 64 字节并清理非法 UTF-8，request_id 取 X-Request-ID；不记密码/哈希/指纹/Cookie。重复拒绝只记 HTTP 完成事件。

### 改密码与重置密码（2026-11-05）

- 业务都在 `identity/passwords.go`：`ChangeOwnPassword`、`ChangeAdminOwnPassword`、`ResetPassword`、`ResetPasswordByUsername` 共用 `setPasswordTx`；
  `ChangeOwnPassword` 与 `ChangeAdminOwnPassword` 共用锁定当前会话行的 `lockOwnSessionTx`。
  管理员自助改密不读取旧哈希、不调用 `LoginThrottle`、不核对当前密码；仍保留当前会话并撤销本人其他会话。
  handler（`identity/httpapi/passwords.go`）里没有 SQL。新密码沿用 `ValidPassword`，不合规时不调用 bcrypt、不访问数据库；
  bcrypt 都在事务外完成，不在持有行锁时做慢计算。
- 自助改密码：当前会话保留（令牌与到期时间不变），本人其他会话全部撤销。事务内先锁用户行、再锁当前会话行，
  锁内的哈希和事务外读到的不同就按当前密码错误处理，两个并发请求最多成功一个。新密码可以和当前密码相同（效果是退出其他设备）。
- `ChangeOwnPassword` 增加 db 后的 `throttle *LoginThrottle` 参数：校验新密码、读哈希后，用 `BeginPassword(userID, fingerprint)`
  占名额再核对，错了记失败。键为独立命名空间的 `"password:"+用户 ID`，不分来源、无来源额度，其余规则同登录。
  第 5 次错仍 403，随后 429 `too_many_attempts` + Retry-After，文案“当前密码输错次数太多，请过几分钟再试”。
  核对正确即清除失败计数并释放名额，原事务复核不变。此当前密码核对限速只用于成员。
- 当前密码错误返回 `403 current_password_incorrect`，不用 401：前端请求层把 `401 unauthorized` 当作会话结束，
  而输错当前密码不代表掉线（见[会话生命周期规范](../frontend/session-lifecycle.md)）。
- 管理员重置：撤销该成员的全部会话；停用的成员也可以重置，`disabled_at` 不动；不锁管理员集合（不改变启用管理员数量）。
- 长期凭据随改密作废（2026-12-20）：本人改密（成员与管理员）和管理员重置成功时，同一事务里删除该账号的全部 Subsonic API 密钥、
  吊销全部管家访问令牌；任何一步失败整个事务回滚，密码也不变。提交后 `WithSessionRevoked` 回调清除该账号的 Subsonic `p` 方式缓存。
  客户端（Subsonic 应用、MCP 客户端）都要用新的密钥或令牌重新配置。接口响应不变，前端负责提示。
  `identity` 不导入 `subsonic` 与 `steward`：两个能力实现 `CredentialRevoker.RevokeUserCredentials(ctx, tx, userID)`，各写自己的表，
  由 `app` 经 `identityapi.WithCredentialRevokers` 注入；`ChangeOwnPassword`、`ChangeAdminOwnPassword`、`ResetPassword` 的最后一个参数是
  `PasswordChangeHooks{Observer, Revokers}`。命令行 `roomusic reset-password` 也作废密钥与令牌（见“命令行恢复”）。
  对自己调用返回 `403 self_password_reset`：管理员改自己的密码走 `/auth/password`（不需要当前密码），重置端点只管其他成员；被锁在门外时用 `roomusic reset-password` 恢复。
  比较用 `strings.EqualFold`，路由里的 UUID 可能是大写。
- 两个接口同成员写操作一样不带 `Idempotency-Key`、不写操作记录（R4）。前端对结果不明的改密码与重置不自动重试。

### 密码观察者（2026-11-25）

- `PasswordObserver.ObservePassword(ctx, tx, userID, password)` 在登录、本人改密（成员与管理员）、管理员建用户、管理员重置密码的事务里调用，位置在密码哈希写入之后、提交之前；返回错误则整个事务回滚。
- 登录因此改为：`CheckLogin` 核对密码与限流后，开事务 `FOR SHARE` 复核账号未停用且哈希未变，再写会话并通知观察者。复核失败按 `invalid_credentials` 处理。
- `CheckLogin` 与 `ConfirmPassword` 供 Subsonic 复用网页登录与当前密码核对的限流；`identity` 不导入 `subsonic`，由 `app` 经 `WithPasswordObserver` 注入。
  `CheckLogin` 的 `cached` 参数可为 nil：非 nil 时在占用核对名额之前调用，只能依据先前核对通过的结果判断，命中即通过、不进账号限速（来源暂停仍先于它生效）。
- `VerifyPassword` 对超过 `MaxPasswordLength` 的输入直接返回 false，不交给 bcrypt。
- 目前唯一的观察者是 Subsonic 的密码副本，规则见 [Subsonic 兼容接口合同](./subsonic-contracts.md) 第 3 节。

### 命令行恢复（2026-11-05）

- `roomusic reset-password <用户名>`（`cmd/roomusic/reset_password.go`，运维入口：生产在部署目录执行 `docker compose exec app /app/roomusic reset-password <用户名>`，开发 `scripts/reset-password.sh`（读取 `.env.dev`，拒绝生产配置））。
  不带参数启动时仍是服务；`help`、`-h`、`--help` 输出用法；其他参数是未知命令。
- 只读 `config.DatabaseURL()`，只调用 `postgres.Connect`（连接与 ping，不迁移、不初始化目录、不恢复扫描、不启动 HTTP）。
- 作废长期凭据（2026-12-20）：命令行重置是账号被盗、密码被改后夺回控制权的路径，攻击者建的凭据必须一并失效。
  `ResetPasswordByUsername` 接收 `PasswordChangeHooks`，命令行传入与网页装配相同的两个撤销实现：
  `subsonic/auth.Service`（删全部 API 密钥）与 `steward/token.Store`（吊销全部访问令牌）。两者只用传入的事务，构造不做 I/O，
  用命令行已有的连接构造，不需要实例密钥。与网页重置同一事务，任一步失败整体回滚。没有观察者：密码副本由触发器删除，不写新副本。
- 终端里隐藏输入、输入两次；不在终端时从 stdin 读一行（最多 4 KiB，只去掉末尾换行，不 `TrimSpace`）。读密码不计时；
  读完并校验后，连库与重置共用 30 秒超时。用户名精确匹配，与登录一致。成功后该账号全部会话撤销，停用状态不变。
  成功输出两行固定文案：已重置并在所有设备上退出登录；Subsonic API 密钥和管家访问令牌已全部作废、相关客户端需要重新配置。停用的账号再加一行提示。
- 退出码：成功 0；参数错误或未知命令 2；读不到密码、两次不一致、密码不合规、缺少 `ROOMUSIC_DATABASE_URL`、连不上数据库、
  用户不存在、其他数据库错误都是 1；被中断 130，先恢复终端状态。输出只用固定文案，不打印底层错误，不出现密码和数据库地址。
- 重置后限速随新密码指纹失效；来源暂停最多仍需 1 分钟。
- 包装脚本先编译到临时目录再运行，原样透传退出码（`go run` 会把 2 改成 1）。

### 用户停用事务

- 用户禁用/启用在同一事务中锁定启用管理员集合和目标用户，检查最后管理员，
  更新 `disabled_at`，并在禁用时撤销该用户未撤销 session。

## 4. 校验与错误矩阵

| 条件 | 行为 |
| --- | --- |
| 清单模式下来源解析失败或不在清单 | `403 origin_forbidden`，不写库、不写 Cookie |
| 主机一致模式下来源解析失败、Host 缺失或不一致 | `403 origin_forbidden`，不写库、不写 Cookie |
| 写请求缺少来源（三种模式） | `403 origin_required`，不写库、不写 Cookie |
| 登录/当前密码核对限速（当前密码核对仅成员） | `429 too_many_attempts` + `Retry-After`，不核对、不计数 |
| 登录查用户错误（非 `sql.ErrNoRows`） | `503 database_unavailable`，不计数 |
| 退出时撤销会话的数据库错误（非 `sql.ErrNoRows`） | `503 database_unavailable`，不清 Cookie、不调用撤销回调，用户可重试；会话不存在或已失效仍 200 并清 Cookie |
| 登录不存在/停用/密码错误 | `401 invalid_credentials`，同提示、计数及 bcrypt 成本 |
| 用户目标不存在 | `404 not_found`，事务回滚 |
| 禁用最后一个启用管理员 | `409 last_admin`，不改用户或 session |
| 用户 SQL/事务失败 | `503 database_unavailable` 或分类错误，不返回成功 |
| 初始化管理员或新建成员时用户名为空白，或密码不在 6–72 位范围内，或包含可打印 ASCII 之外的字符 | `400 invalid_input`，文案说明长度与字符范围；不调用 bcrypt，不写库 |
| 新建成员的用户名唯一约束冲突（SQLSTATE `23505`） | `409 username_taken` |
| 新建成员的其他数据库错误（触发器异常、约束以外的失败） | `503 database_unavailable`，不返回 409 |
| 初始化管理员：已初始化，或插入/写标记/提交时的唯一约束冲突（另一次初始化抢先） | `409 setup_closed` |
| 初始化管理员的其他数据库错误 | `503 database_unavailable`，不返回 409 |
| `PATCH /users/{id}`、撤销会话的路由 ID 不是 UUID | `400 invalid_id`，不访问数据库 |
| 撤销未知用户的会话 | `404 not_found`，不是 200 |
| `GET /users` 读某一行或遍历失败 | `503 database_unavailable`，不返回少了人的列表 |
| 改密码或重置时新密码不合规 | `400 invalid_input`“新密码需要 6 到 72 位英文字母、数字或符号”；先于核对当前密码，不调用 bcrypt，不写库 |
| 自助改密码（成员）：当前密码错误，或并发中已被别处改过 | `403 current_password_incorrect`，不写库，会话全部保留 |
| 自助改密码（管理员） | 不核对当前密码，带或不带 `current_password` 都按新密码规则处理 |
| 自助改密码：没有会话、会话失效、用户停用（含事务进行中被撤销或停用） | `401 unauthorized`，回滚 |
| 重置：普通成员 / 目标是自己 | `403 forbidden` / `403 self_password_reset`，不写库 |
| 重置：路由 ID 不是 UUID / 用户不存在 | `400 invalid_id`，不访问数据库 / `404 not_found`，回滚 |
| 改密码或重置：bcrypt 生成失败 / 其他数据库错误 | `500 internal_error` / `503 database_unavailable`，密码与会话都不变 |

## 5. 正确、基准与错误案例

- 限速正确：公网失败不挡局域网；同一组正确凭据的 20 个并发请求全部成功、不计失败。错误：在途核对计入失败、来源名额用完时直接返回 429、429 当掉线。

- 来源正确案例：清单同时允许局域网 http 与公网 https，分别登录/退出时 Cookie 的 `Secure` 跟随来源；反代改写 Host 不影响判断。
- 来源基准案例：非生产未设置清单时，既有 `NewGuard(..., false, "")` 和开发配置继续按旧模式工作。
- 来源错误案例：清单设置后仍保留 `ROOMUSIC_SECURE_COOKIES=false`，必须拒绝启动，不能静默忽略。

- 正确：管理员状态变更锁定同一组管理员行，session 撤销与 `disabled_at` 一起提交；
  两个并发禁用请求至多成功一个。
- 错误：忽略 `Exec` 错误后返回 200。

## 6. 必需测试

- 限速假时钟：阈值/各等待档、拒绝不延期、成功只清本组合、来源隔离、30/31 边界与窗口到期；并发正确凭据全部通过且不计数、
  并发错误凭据在锁定前的尝试数不超过阈值、排队请求在锁定后被拒或 ctx 结束时返回及 race；
  指纹变化、24h 遗忘、两表上限/清理/最旧淘汰（不淘汰在途）、旧尝试不删重建状态；来源解析各种地址及非法输入。
- 改密与重置作废长期凭据：建 API 密钥和管家令牌后本人改密、管理员重置，两者立即认证失败；回调失败时密码不变。
- 退出时数据库出错：503、不清 Cookie。
- 身份集成：429/Retry-After/到点恢复、来源隔离/上限、不存在/停用同码同计数、读错 503 不计数、重置解除、T9 跨来源共用且无来源额度；
  保留事务测试，检查日志脱敏/仅开始记 WARN。补 `errors/too-many-attempts` 样本及前端提示、不掉线测试（测试步骤负责）。
- `platform/weborigin` 表驱动覆盖大小写、默认/非默认端口、IPv6 方括号、配置允许而请求拒绝末尾 `/`；
  拒绝路径/查询/片段/用户信息、`null`、file/ftp、空主机、端口 0/65536、非 ASCII 主机与通配。
- `platform/config` 清理来源相关环境变量，覆盖清单规范化/去重、非法项错误包含配置名及该项、三模式组合与冲突优先级、生产缺清单进入主机一致模式、
  纯 http 清单及未设置旧开关成功、旧开关冲突、`PUBLIC_URL` 清单内/外、旧模式读取结果不变。
- 主机一致模式按[来源合同的必需测试](./identity-origin-contracts.md#6-必需测试)覆盖 `FromHost` 全部合法/非法边界、
  同主机双协议与非默认端口、Host 缺失/错配、转发头无效、登录/退出 Cookie、日志字段与 256 字节上限；集成验证拒绝不写库。
- `identity` 的无数据库守卫测试覆盖双来源通过、协议错配/其他主机/非法格式/缺来源拒绝；Host 和转发头不影响清单模式；
  登录/退出 Cookie 的 `Secure`、`HttpOnly`、`SameSite`、`Path`；旧模式协议、`PUBLIC_URL` 主机、请求 Host 三条路径各有正反例。
- `internal/app/identity_api_integration_test.go` 用清单配置装配，两个来源分别登录、写操作和退出成功并核对 Cookie；
  拒绝来源登录为 403 且 sessions 不增加。数据库用隔离测试库，JSON 样本不重写。

- 身份与成员（F3，`internal/app/identity_api_integration_test.go`，PostgreSQL）：三处查看者响应带 `id` 且与成员列表一致；
  初始化管理员与新建成员只把唯一约束冲突映射为 409（用测试库里的触发器注入 `RAISE EXCEPTION`，SQLSTATE 是 `P0001` 而不是
  `23505`，必须得到 503 且没有部分写入）；密码 5/6/72/73 位 ASCII 的边界；非 UUID 与未知用户 ID；`listUsers` 遇到读不了的行
  返回 503；401 文案与角色无关；非法 JSON 只写一个信封。`identity/password_test.go` 另测中文、全角、emoji 与控制字符（含制表符、换行）拒绝，
  空格与各种符号接受，以及 72 位 ASCII 与 bcrypt 的上限一致。
- 改密码与重置（2026-11-05，同一文件）：成员当前会话保留、其他会话撤销、旧密码失效；当前密码错误是 403 且不改任何东西；管理员不带 / 带错 `current_password` 都返回 200，当前会话保留、其他会话撤销；
  5/73 位与中文新密码不写库；原子性与并发只成功一次；重置撤销全部会话、普通成员 403、非 UUID 400、未知用户 404、对自己 403、
  停用成员重置后仍停用。接口样本 `auth/password-changed`、`users/password-reset` 与三个错误样本在 `api_samples_integration_test.go`。
- 命令行（`cmd/roomusic/reset_password_test.go`）：依赖注入覆盖退出码 0/1/2/130 与固定文案；隔离库上重置后旧会话失效、新密码能登录；
  用户不存在与密码不合规时数据不变；输出不含密码和数据库地址；首尾空格保留；重置后该账号的 API 密钥被删、访问令牌被吊销。`platform/postgres` 测 `Connect` 不迁移。

## 7. 错误与正确示例

### 来源与 Cookie

错误：根据转发头放行，按请求 Host 放行清单外来源，或未校验就创建会话并设置 Cookie。
任何模式都不按转发头放行；清单模式不看 Host，主机一致模式只比较 `request.Host`。
正确：登录/退出先调用 `RequireSameOrigin(w, r)`，失败立即返回；登录创建会话后调用 `SetSessionCookie(w, r, token)`，
退出调用 `ClearSessionCookie(w, r)`。清单与主机一致模式的校验和 Cookie 共用 `trustedOrigin`，不另写来源解析或转发头规则。

### Wrong

```go
_ = db.ExecContext(ctx, "UPDATE users SET disabled_at=NOW() WHERE id=$1", id)
writeJSON(w, 200, map[string]bool{"disabled": true})
```

这会吞掉数据库错误，也没有最后管理员保护或 session 原子撤销。

### Correct

```go
tx, err := db.BeginTx(ctx, nil)
// lock enabled admins and target, validate last-admin invariant
// update user and revoke sessions in the same tx
if err == nil {
    err = tx.Commit()
}
if err != nil {
    _ = tx.Rollback()
    writeAPIError(w, r, http.StatusServiceUnavailable, "database_unavailable", "无法更新用户")
    return
}
writeJSON(w, http.StatusOK, map[string]bool{"disabled": requested})
```

前端的用户更新响应同样必须经过所属 feature 的唯一 decoder（`features/members/api/decoders.ts`），禁止把 `unknown`
直接 cast 成 `UserDTO`。

### 写入失败与请求体错误

错误：把任何插入失败都当成“已存在”，数据库故障就变成了“用户名已存在”；`DecodeJSON` 已经写出 `invalid_json` 之后，
同一个表达式又写了第二个错误信封，一个响应里有两个 JSON 文档。

```go
if !httpserver.DecodeJSON(w, r, &in) || strings.TrimSpace(in.Username) == "" {
	httpserver.WriteError(w, r, 400, "invalid_input", "...") // 解码失败时是第二次写
	return
}
if _, err := db.ExecContext(ctx, insertUser, id, in.Username, hash); err != nil {
	httpserver.WriteError(w, r, 409, "username_taken", "用户名已存在")
	return
}
```

正确：解码与校验分两步；只认 SQLSTATE `23505`，其余如实报告为不可用。

```go
if !httpserver.DecodeJSON(w, r, &in) {
	return
}
if strings.TrimSpace(in.Username) == "" || !identity.ValidPassword(in.Password) {
	httpserver.WriteError(w, r, 400, "invalid_input", invalidAccountMessage)
	return
}
if _, err := db.ExecContext(ctx, insertUser, id, in.Username, hash); err != nil {
	if isUniqueViolation(err) { // errors.As(*pgconn.PgError) 且 Code == "23505"
		httpserver.WriteError(w, r, 409, "username_taken", "用户名已存在")
		return
	}
	httpserver.WriteError(w, r, 503, "database_unavailable", "无法创建用户")
	return
}
```
