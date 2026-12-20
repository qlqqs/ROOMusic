# 身份与出站：Subsonic 限流、改密作废密钥、目录工具、fake-ip

- 父任务：../12-20-scan-fixes/prd.md（决定 D2、D3、D4、D5、D6、D11）
- 通用约定：../12-20-scan-fixes/agent-guide.md
- Subsonic 的认证方式（p、t+s、apiKey）受协议约束，不改协议行为。行号基于扫描基线，动手前重新核对。

## 需求

### R7 Subsonic 的合法并发请求被当成猜密码，返回 40

- 位置：
  - `identity/login.go:67`：CheckLogin 先调 Begin、预记一次失败，再核对；
  - `identity/throttle.go:137-147`：同一账号在途 5 个就锁 1 分钟（accountThreshold=5、baseWait=1 分钟）；同一来源在途满 30 个（sourceLimit=30），整个来源暂停 1 分钟，网页登录也被挡；Succeeded 不撤销暂停；
  - `subsonic/auth/cache.go`：p 方式的缓存在 Begin 之后才查，5 分钟过期不续期，未命中的并发请求不合并；
  - `subsonic/httpapi/routes.go:166`：把 throttled 映射为错误 40“用户名或密码错误”。
- 后果：首次同步封面墙时，客户端并发拉封面，被锁、返回 40，封面加载失败。
- 要求：
  - 同一组正确凭据的并发请求，不计为失败，不触发锁定或来源暂停。
  - 防暴力猜测的上界保持：锁定前能尝试的猜测数，不超过“阈值 + 同时核对数”量级。
  - p 方式先查缓存，命中就不进限流。同一凭据的并发未命中合并为一次核对。
  - 来源级暂停只由真实失败触发，后续成功应按合同清除或缩短。
  - 被限流时，返回的 Subsonic 错误不能冒充“用户名或密码错误”：按 OpenSubsonic 选最贴切的错误码和消息，并写进 subsonic-contracts.md。
  - 网页登录与 Subsonic 共用限流时，Subsonic 的突发不能把网页登录挡住，除非确实有失败。

### D2 改密、重置时作废 Subsonic 密钥与管家令牌

- 现状：
  - 只有本人路径会写 subsonic_api_keys 与 steward_access_tokens；
  - `identity/passwords.go:192/194` 与 `users.go:118/152` 只撤销 sessions。
- 要求：
  - 本人改密、管理员重置他人密码成功时，在同一事务或同一次提交里：
    - 删除或撤销该用户全部 Subsonic API 密钥；
    - 撤销该用户全部管家访问令牌；
    - 让该用户的 Subsonic p 方式缓存失效。
  - 遵守依赖方向：identity 不导入 subsonic 或 steward。用 identity 已有的 PasswordObserver 或回调机制，在组合根接线；表的写入由各自的能力完成。
  - 停用账号的现有行为不变：认证时已检查 disabled_at。
  - 同步改文档：identity-contracts.md、subsonic-contracts.md、docs/subsonic-clients.md、docs/steward-mcp.md、管家令牌相关规范，写明“改密或重置后需重新配置客户端”。
  - 接口响应格式不变。前端提示由前端子任务负责，在报告里写明前端需要知道的行为。

### D3 删除专用目录工具

- 位置：`library/stewardtools/config.go:52/54/77-78` 的 add_library_root、add_root_exclusion。
  - 它们不是敏感工具，路径由模型填写；在管家模式（operator）和 MCP 读写令牌下可以直接执行，且不可撤销。
  - 同一操作在 `steward/apitools/endpoints.go:220/225` 的接口工具标了 sensitive，路径由用户填写。
- 要求：
  - 删掉这两个专用工具，以及只为它们服务的预览、处理分支；
  - 清理名字对照表、审查证据登记（如 SupportsReviewEvidence）、提示词或技能文档里对它们的引用，确保管家改用接口工具版本；
  - 同目录的其他专用工具保留；
  - 同步规范：steward-config-contracts.md 等。

### D4 放行 198.18.0.0/15

- 位置：`platform/egress/client.go:175`。
- 要求：
  - 从 IsPublicIP 的拒绝列表里移除这一段；
  - 在 ADR 0005 或 outbound-proxy-contracts.md 里写明原因：OpenClash 等的 fake-ip 模式会把所有域名解析到这一段；放行后，在这种网络里“禁止访问局域网”的保护由路由器侧决定。
  - IPv6 的 2001:2::/48 基准地址保持拒绝。

### L 超过 72 字节的密码有计时差，可枚举账号

- 位置：`identity/guard.go:263` 对真实账号直接返回 false；`login.go:41` 对不存在的账号跑一次 dummy bcrypt。
- 要求：两条路径耗时一致。可以在查库前对所有用户统一拒绝超长密码，或对超长密码也跑一次 dummy bcrypt。选最简单、一致的做法，并确认不影响限流计数的语义。

### L 退出时数据库出错照样回 200

- 位置：`identity/httpapi/handlers.go:216-222`。服务端会话仍然有效，回调也没执行。
- 要求：数据库出错时返回 5xx 错误，用现有错误格式和错误码约定，不清 Cookie，让用户能重试。成功路径不变。

### L 代理设置换主机后仍沿用已存密码

- 位置：`networkproxy/settings.go:144-153、172-179`。测试和保存在请求不带密码时，沿用已存的密文；即使主机改了，也照样带过去。管理员因此能把只写的密码明文发到自己的主机。
- 要求：
  - 只有协议、主机、端口、用户名都没变时，才沿用已存密码；
  - 变了且没带密码，就返回明确的错误码，提示需要重新输入密码，中英文都有；
  - 错误码已与前端约定：HTTP 400，`code` 为 `proxy_password_required`，保存（PUT）和测试（POST …/test）都用它。前端已按这个码在密码处提示，并在这几项变了时直接展开密码输入框；
  - 同步改 outbound-proxy-contracts.md。

### D5、D11、D6 文档

- D5：在身份或安全相关规范里写明不加 frame-ancestors 的理由与接受的风险，依据见父任务决定清单。
- D11：在 backup-management-contracts.md 里写明：网页上传的备份由内置超级用户执行 pg_restore，管理员等同主机所有者。
- D6：SHA-256 兼容分支保留；guard.go 的英文注释改为中文，说明它为什么保留。

## 范围

- 允许改：
  - `backend/internal/identity/`
  - `backend/internal/subsonic/auth/`、`backend/internal/subsonic/httpapi/routes.go`，以及认证错误映射所在的文件
  - `backend/internal/steward/token/`
  - `backend/internal/library/stewardtools/`
  - `backend/internal/steward/` 里的工具对照表、审查证据登记、提示词与技能文件中涉及 D3 的部分
  - `backend/internal/networkproxy/`
  - `backend/internal/platform/egress/`
  - `backend/internal/app/` 的接线代码（组合根），只做接线
  - 对应规范、ADR 0005、docs
- 不改：
  - subsonic 的 browse_cover 和 audio，属于播放子任务；
  - 前端。

## 验收

- [ ] 同一组正确凭据，20 个并发 Subsonic 请求全部成功，无锁定、无来源暂停；错误密码仍会在阈值附近被锁。
- [ ] p 方式命中缓存时不进限流；同一凭据的并发未命中只核对一次。
- [ ] 被限流时返回的不是 40，规范已写明。
- [ ] 改密、重置之后，旧 API 密钥和旧管家令牌立即认证失败，p 缓存失效；停用行为不变。
- [ ] 专用 add_library_root、add_root_exclusion 已删除，管家只能经需确认的接口工具添加目录与排除。
- [ ] 198.18.0.0/15 视为公网，规范写明原因。
- [ ] 超长密码在账号存在与不存在时耗时一致。
- [ ] 退出时数据库出错返回错误、不清 Cookie。
- [ ] 代理主机等变化后不带密码时被拒绝，并返回明确提示。
- [ ] D5、D6、D11 文档或注释已改。
