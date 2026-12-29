# 日志规范

## 合同

Core 0 将结构化 JSON 日志写入 stdout/stderr，供容器运行时采集。当前使用 Go
标准库 `log/slog` 的 JSON handler；事件 schema 和脱敏规则独立于具体实现。
`roomusic serve` 启动时用 `slog.SetDefault` 把应用日志器设为默认，没有注入日志器的代码和标准库 `log` 的输出也进“系统日志”。

日志用于解释运行时行为，不替代扫描运行历史、来源观测、Change Set 或
Operation Journal。这些内容都是可查询的业务记录，并各自拥有保留与恢复语义。

## 事件结构

每个事件都包含：

- `time`：RFC 3339 UTC 时间戳；
- `level`：日志级别；
- `event`：稳定的事件名称；
- `message`：供人阅读的上下文；
- `module`：所属能力名称；
- 适用的关联标识符。

示例输出：

```json
{
  "time": "2026-09-01T12:00:00Z",
  "level": "INFO",
  "event": "library.scan.completed",
  "message": "library scan completed",
  "module": "library",
  "scan_run_id": "scan_...",
  "library_root_id": "root_...",
  "observed_files": 1842,
  "duration_ms": 9314
}
```

使用 `http.request.completed`、`identity.session.revoked`、
`library.scan.started` 和 `operations.change_set.failed` 等稳定的点分隔事件名。
不要把 ID 或状态值放进事件名。

## 关联

- 在 HTTP 边界生成或校验有界的 `request_id`，并回写响应。不要信任无上限的调用方输入。
- 通过 context 传递关联信息，不要在每个函数中重复拼接 logger 字段。
- 存在相应作用域时加入 `scan_run_id`、`operation_id`、`change_set_id` 和 `task_id`。
- 未来 Music Steward 流程可按需加入 `agent_run_id`、`review_run_id`、`mode`、
  `tool`、`approval_status` 和 `operation_id`。使用稳定 ID 和枚举值；不得记录提示词、
  chain-of-thought、原始模型响应或完整 Change Set payload。
- 只有在安全或操作诊断确有必要时才记录稳定的 actor/user 标识；不得记录邮箱、显示名或
  session token。
- 请求接收的后台操作应保留发起请求的 `request_id`，并获得自己的持久化操作标识。

## 级别

| 级别 | 用途 |
| --- | --- |
| `DEBUG` | 默认关闭的本地诊断细节；绝不能成为秘密信息绕过 |
| `INFO` | 进程生命周期和有意义的成功状态转换 |
| `WARN` | 已处理但被拒绝或降级、需要关注的情况 |
| `ERROR` | 需要干预的意外失败或耗尽操作 |

不要把每个 4xx 都记录为 error。凭据无效和 revision 过期是预期结果，只有安全或运维策略
要求时才聚合或使用 warn。PostgreSQL 中断或内部不变量被破坏属于 error。

## HTTP、扫描和操作事件

### HTTP 完成事件（Core 0 当前实现）

HTTP 边界在请求完成后恰好写出一个 `http.request.completed` 事件。事件由
`backend/internal/platform/httpserver/middleware.go` 的请求中间件产生，字段合同如下：

| 字段 | 合同 |
| --- | --- |
| `event` | 固定为 `http.request.completed` |
| `module` | 固定为 `platform` |
| `message` | 固定为 `http request completed` |
| `request_id` | 经过长度和字符集校验的请求 ID，并回写 `X-Request-ID` |
| `method` | HTTP 方法 |
| `route_template` | ServeMux 注册的安全路由模板（嵌套 mux 在完成时读取最终 `Request.Pattern`，不只保留外层命名空间）；无法匹配或落入 `/api` 兜底时为 `<unmatched>` |
| `status` | 最终 HTTP 状态码；未显式写入时为 200 |
| `response_bytes` | 处理函数写出的字节数（gzip 压缩前的大小；直接返回预压缩的 `assets/` 文件时为压缩后的大小，见 core0-runtime-contracts.md） |
| `duration_ms` | 从进入中间件到完成事件的非负毫秒数 |
| `actor_id` | 可选的稳定用户 ID，仅在已有认证查询成功时出现 |

`time` 和 `level` 由 JSON `slog` handler 提供。状态小于 400 使用 `INFO`，
400--499 使用 `WARN`，500 及以上使用 `ERROR`。中间件只负责关联、计时、响应统计和
分级，不执行数据库认证或权限判断；日志写入失败不得改变 HTTP 响应、事务或 panic
语义。路由字段只使用注册模板，禁止退化为含查询字符串、完整私有路径或资源内容的
原始 URL。

事件示例：

```json
{
  "event": "http.request.completed",
  "module": "platform",
  "message": "http request completed",
  "request_id": "req-example",
  "method": "GET",
  "route_template": "GET /api/v1/releases/{id}",
  "status": 200,
  "response_bytes": 512,
  "duration_ms": 3,
  "actor_id": "user-example"
}
```

不得记录 query string、请求体、Cookie、Authorization/session token、密码、数据库
URL、完整 NAS 路径、音频或封面内容。匿名请求不填充 `actor_id`；错误 envelope 与
`request_id` 的关联行为保持不变。

### 扫描和操作事件

扫描日志以聚合为先。记录扫描开始/最终状态以及有意义的批次或失败摘要；逐文件解析和
不支持格式的细节应放在有界扫描诊断中。对于 100,000 首歌曲的库，不得每首曲目发出一条
info 日志。

每个 root 的身份规划结束时记一条聚合 INFO 事件 `library.scan.identity_resolved`：`scan_run_id`、`library_root_id`、
`walk_complete`，以及同内容匹配、重绑定、歧义键、换内容、暂缓 scope、指纹计算/复用/失败与 scope 失败的计数；不含任何
路径。逐文件的歧义、暂缓、换内容细节放在有界扫描诊断里（`identity_ambiguous`、`content_replaced`、
`identity_deferred`、`fingerprint_failure`）。

操作生命周期使用持久化 `operation_id` 记录；前后状态和恢复数据保存在 Change Set/
Operation Journal 中。记录“可回滚”不等于实现恢复。

Assistant、Steward 和 Operator 使用同一套操作事件词汇。日志可以说明批准来自用户、
reviewer 或不需要批准；不得把 Operator 描述为“auto-approved”，也不得把 Review
Subagent 响应当作执行已提交的证据。批准引用、执行状态和回滚状态由持久化日志负责。

## 敏感数据

绝不记录：

- 密码、密码哈希、Cookie 值、session token、CSRF secret；
- 数据库 URL、Redis/Meilisearch key、provider secret 或环境变量转储；
- 原始 Authorization header 或完整请求/响应 body；
- 未限制的 NAS 绝对路径或包含私人数据的文件名；
- 音频字节、封面字节、完整 tags，或发送给客户端的 stack trace。

在确有运维需要时，优先使用 `library_root_id`、规范化相对路径和有界/脱敏的错误类别。
管理诊断可以通过授权 API 暴露更多信息，但日志仍遵循最小披露原则。

[.env.dev.example](../../../.env.dev.example) 中的示例值用于说明哪些配置属于 secret；示例
不代表可以记录真实值。

## 失败日志

在最外层边界只记录一次意外错误，并带上分类错误码、包装后的内部原因和关联字段。
避免重复堆栈和手工拼接日志字符串。日志不得改变返回值或提交行为。

进程启动会校验配置，只记录启用了哪些能力，不得输出连接字符串。panic 恢复事件应结构化
并带有关联信息，但不得向 REST 客户端暴露 panic 细节。

## 反模式

- 在请求、扫描或 repository 代码中使用纯文本 `fmt.Printf` 诊断。
- 为了调试方便记录完整音乐库路径。
- 把日志作为目录停用/恢复操作的唯一记录。
- 只用动态 message 文本作为可检索事件标识。
- 把高基数 metrics 伪装成逐文件日志。
- 声称 Redis 或 Meilisearch 健康状态是 Core 0 应用的必需条件。

这些要求来自 Core 0 可观测性合同（本机归档 `.trellis/tasks/archive/2026-09/08-31-roomusic-core-0-rebuild/prd.md`）
和仓库内的[大型音乐库产品背景](../guides/product-goals.md)。

## 管家诊断日志环与配置事件（C9）

`cmd/roomusic/main.go` 用 `diagnostics.NewHandler` 包装原 JSON Handler，并通过
`app.WithDiagnostics` 将同一个进程内环交给管理员诊断工具和诊断导出接口。日志环分主环与警告环，容量各 1000，重启清空；
原 Handler 先输出，环使用 TryLock，竞争时丢弃本次环记录，不等待、不建立队列。
旁路脱敏或入环出错不得改变原 Handler 的输出、返回值和业务行为。

主环收全部级别，警告环另存一份 WARN 及以上的记录：每个请求都有一条 Info 访问日志，客户端整库同步时几秒就能把主环换一遍。
`Recent` 的 `MinLevel` 为 WARN 或以上，或 `Level` 是 `WARN`、`ERROR` 时读警告环，否则读主环，其余筛选条件相同。

日志环保存 `{time,level,fields,detail?}`。`fields` 是白名单字段，`detail` 是仅供管理员管家读取的凭据脱敏原文。

字段名及可接受的值类型由 `platform/diagnostics/logattrs.go` 的 `safeLogKey` 统一定义。

- `event`、`module`、`subsonic_endpoint` 等接收字符串，`*_id` 保存后端记录 ID。
- 计量字段如 `duration_ms`、`input_tokens` 接收数值，duration 转为毫秒；模型用量可以为 `*int` 或 `*int64`。`status` 同时接受字符串与数值。
- `fields` 只取顶层或匿名组中的白名单属性。命名组的展开字段、`error`、`path`、`message` 等其余属性按下述详情规则处理。

清单覆盖 HTTP 完成、身份拒绝、扫描/身份规划/增量统计、备份、目录投影批次、管家用量/审查/工具以及播放失败分类。
`fields.msg` 只保留 `diagnostics/messages.go` 中从产品调用点核对的固定文本，仍经过值脱敏。
显式 `msg` 属性先值脱敏，非固定文本在 `fields` 中统一为 `[omitted]`。

保留字符串统一做值脱敏：URI、带下划线前缀的 key/token/secret/password 等赋值（含查询参数）、JSON/冒号赋值、
Authorization Basic/Token/Bearer、Cookie、裸 sk-/sk-ant- 密钥和无协议 user:pass@host；检测到凭据形态时整串替为 `[redacted]`。
文本中的 Unix/Windows 绝对路径整体替换，空格属于路径直到引号/分隔符，不残留中间目录名；
`route_template` 只保留已登记 API/健康路由形状或 `<unmatched>`，MIME 值中的斜杠不作为绝对路径。
白名单字段不执行未知对象方法；每条最多 64 个属性、匿名组深度 8、字段名 128 字节、字符串 4096 字节，
过长字符串替为 `[omitted]`；脱敏后字段超过 16 KiB 则丢弃整条。脱敏与大小校验全部在取得环锁之前完成，锁内只写入。

`detail` 是可省略的字符串映射。动态 `slog.Record.Message` 写入 `detail.msg`，显式 `msg` 属性仍按白名单规则处理。
记录和 `WithAttrs` 的非白名单属性进入详情，命名组用点连接层级。字符串直接保留，数字与布尔转文字，error 取 `Error()`，其余用 `fmt.Sprint`。不调用 LogValuer；跳过抛出 panic 的 Error 值；凭据键的值替换为 `[redacted]`。

`RedactLogDetail` 使用 `RedactCredentials` 屏蔽私钥块、跨行引号或缩进的凭据赋值、常见裸令牌和带认证的网址。屏蔽标记为 `[redacted]`，其余文本保留路径、根目录和用户名。
脱敏结果单值最多 2048 字节，超长时在 UTF-8 字符边界截断并计入末尾的 `…`。
每条记录的详情值合计最多 8192 字节，跳过超出预算的条目，另按原有 16 KiB 上限校验 `fields`。

只有管理员管家的 `list_recent_logs` 以 `LogFilter.Detail=true` 读取详情，后台调查通过 `Errors()` 取得触发记录的详情。
两处都得到独立的详情映射。管理员诊断页和问题报告的诊断信息使用默认筛选，仅含 `time`、`level`、`fields`。
验证时核对两条读取路径的凭据屏蔽和映射隔离，以及默认筛选序列化时省略 `detail`。

进程入口在装配应用前为同一日志环启用 `<数据目录>/logs/roomusic.log`。文件接收原 JSON Handler 已编码的完整记录，逐个处理同名字段，按键及字符串内容屏蔽凭据。持久日志按 `persistentCredentialExempt` 保留计量字段和令牌记录 ID `token_id`。当前文件以追加模式打开，写入将超过 20 MiB 时依次改名为 `.1`、`.2`，保留含当前文件在内的三份。创建、追加或滚动失败时停用文件输出，原 JSON Handler 释放输出锁后通过同一 logger 告警一次。启用文件前的记录仍进入标准输出与日志环。实例备份使用 `pg_dump`，只备份数据库。

浏览器诊断记录成功入库后，其中的错误、失败的请求、资源与媒体事件各记一条 WARN，固定消息为 `client event reported`。
属性只有 `event=client.event.reported`、`module=frontend`、`kind`、`user_id`、`page_id`，有状态码时加 `status`，
请求 ID 符合 `web-` 加 16 位十六进制或 `req-` 加数字时加 `request_id`。错误正文、地址和响应体不进日志，只在 `client_diagnostic_events` 里。
超额或无效的批次只走通用 HTTP 完成日志，不产生这条事件。
接口权限、限流和导出内容见[问题反馈诊断合同](./diagnostics-contracts.md)。

成功的管家配置写入（含分区设置和套用 PEQ）记一条 INFO：

```json
{"event":"steward.config.changed","message":"管家配置已更新","module":"steward","tool":"set_scan_schedule","actor_id":"用户 UUID","source":"chat","target_id":"scan_schedule","conversation_id":"对话 UUID","token_id":"","request_id":"请求 ID"}
```

MCP 的 source=mcp、token_id 为令牌记录 UUID，conversation_id 为空；绝不记录令牌明文。
目标只用后端稳定 ID 或固定用途名。事件不记输入、配置值、成员用户名、目录路径或提示词。
对话/令牌记录 ID 作为 `_id` 白名单字段保留，`source`、`username` 和 `host` 进入脱敏详情。
日志仅表示实际变更或已发起动作（started=false 或 requested=false 不记配置变更；启动不表示后台任务已完成），不替代目录操作收据或统一幂等对账。
