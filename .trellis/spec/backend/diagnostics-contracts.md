# 问题反馈诊断合同

## 管理员导出诊断信息

`GET /api/v1/admin/diagnostics` 通过 `RequireAdmin` 校验会话和角色。未登录返回 `401 unauthorized`，普通成员返回 `403 forbidden`。响应头含 `Cache-Control: no-store`。

成功返回 200，JSON 字段如下。HTTP 接口与管家工具共用一个 `diagnostics.Service` 和日志环。

| 字段 | 内容 |
| --- | --- |
| `generated_at` | 生成报告的时间，RFC 3339 UTC |
| `status` | 管家 `get_system_status` 使用的 `SystemStatus`。含构建信息、启动时刻、运行秒数、数据库连通性、主池与只读池状态、迁移版本、曲库统计和分类错误列表 |
| `disks` | 管家 `get_disk_usage` 的 `items` 数组。每项含用途、目录末级名称、总字节数、可用字节数，末级名称命中凭据规则时替换成 `[redacted]`，音乐根另有 `root_id`。单项探测失败时保留该项，两项容量为 null，`error_code` 为 `disk_unavailable` |
| `features` | 功能设置摘要，字段见下表 |
| `problem_logs` | 从只收 WARN 及以上的[警告环](./logging-guidelines.md#管家诊断日志环与配置事件c9)按时间从新到旧取最多 100 条，不受访问日志数量影响 |
| `logs` | 最近 100 条各级别日志。两份日志列表每条均含 `time`、`level`、`fields`，无匹配项时返回 `[]` |

| `features` 子项 | 字段 |
| --- | --- |
| `curation` | `enabled`、`paused`、`active`、`inactive_reason`、`model_protocol`、`model`。按启用者的管家设置、手动覆盖及整理专用模型选择协议和模型名，未配置时为空串 |
| `steward` | `members_enabled`（成员可用）、`model_configured`（存在已配置模型）、`has_mcp_token`（存在未撤销令牌） |
| `sources[]` | `id`、`enabled`、`active`、`inactive_reason`；`configured` 按声明的密钥名记录是否已设置。AcoustID 另含布尔值 `bundled_application_key_present` 和 `bundled_application_key_rejected` |
| `proxy` | `enabled`、`scheme` |
| `update_check` | `enabled`、`forced_off` |
| `insights` | `enabled`，经 `insights.Service.Enabled` 只读开关，不计算上报内容 |
| `runtime` | `os`、`arch`、`go_version`、`install`（`fnos` / `container` / `other`）、`database`（`embedded` / `external`）、`environment`、`origin_mode`、`audio_analysis`、`scan_workers`、`analysis_workers`、`ffmpeg_path_custom`、`fpcalc_path_custom`；最后两项为布尔值 |

子项读取失败时该项为 null，响应仍为 200，`status.errors` 增加 `features_<子项>_unavailable`。整理模型单独读取失败时仅两个模型字段为 null，子项码为 `curation_model`。管家三个布尔值分别读取，对应子项码为 `steward_members_enabled`、`steward_model_configured`、`steward_has_mcp_token`。

磁盘列表整体读取失败时仍返回 200，`disks` 为 `[]`，并在 `status.errors` 追加 `disk_unavailable`。
若 `SystemStatus` 返回请求上下文错误，返回 `503 diagnostics_unavailable`，消息为“暂时无法读取诊断信息”。
导出复用管家的脱敏结果，仅含诊断字段、固定消息和分类错误。字段白名单及凭据、路径、自由日志正文的处理见[日志规范](./logging-guidelines.md)。

日志环的白名单文本字段会屏蔽绝对路径。管理员管家通过 `list_recent_logs` 另取 `detail`，其中保留排查所需的路径、动态消息和其他属性，按凭据规则屏蔽并限制大小。

## AirPlay 精确对时

`GET /api/v1/admin/diagnostics/ptp` 经 `RequireAdmin` 校验后返回本机时钟。可用 `?peer=<局域网 IPv4>` 查看某个接收端。非法地址返回 `400 invalid_peer`。成功响应包含 `available`、`clock_id`、`grandmaster_id`、`offset_ns`，有值时还包含 `role` 和 `reason`。本机时钟可用、对端未知时保留本机时钟标识并返回 `available=false`、`reason=peer_unknown`。接口用于真实接收端演练和人工排障，在管家工具中登记排除。

## 管理员导出专辑整理信息

`GET /api/v1/admin/diagnostics/release-groups/{id}` 先执行 `RequireAdmin`。未登录返回 `401 unauthorized`，普通成员返回 `403 forbidden`。管理员提交非 UUID 返回 `400 invalid_id`，组不存在或没有可见成员返回 `404 not_found`。读取必需的目录快照失败返回 `503 diagnostics_unavailable`。成功与错误响应均带 `Cache-Control: no-store`。此接口从磁盘读取原始文件，供管理员人工反馈，登记在管家接口排除表。

| 层级 | 字段 |
| --- | --- |
| 顶层 | `generated_at`、`build: {version, commit}`、`curation`（与全局诊断同口径）、`group_id`、`releases`、`truncated`、`errors`（设置读取错误码数组，正常时为 `[]`） |
| `releases[]` | `release_id`、`title`、`external_links`、`attention`（未处理的 kind 去重列表）、`manual_corrections`（存在人工字段层）、`evidence`、`common_tags`、`files` |
| `external_links[]` | `source`、`external_id`、`method`、`confidence`，均为字符串。包含发行对应与以该发行为目标的发行组匹配 |
| `evidence` | 与同一版本的 `GET /api/v1/releases/{id}/evidence` 共用目录投影，含 `release_id`、`fields`、`grouping`、`truncated`。引文、字段值和路径文本经诊断脱敏 |
| `files[]` | `root_id`、`path`（根内相对路径）、`source_status`（扫描记录中的原值）。成功时含 `format` 和 `tags`；原始标签数量或总字节达到解析器上限时含 `tags_truncated: true`。读取失败时含 `error_code`；超额时含 `tags_omitted: true` |
| `common_tags[]`、`files[].tags[]` | `key`、`value`、`truncated`（单个值被解析器截短）。只收文本，先用 `SensitiveTagKey` 判断标签键（含 `user` 等连接参数），命中即屏蔽值。键与普通值使用 `RedactFieldText` 处理网址、绝对路径和疑似凭据 |

整理设置读取失败时仍返回 200，`curation` 为 null，顶层 `errors` 包含 `features_curation_unavailable`。仅整理模型读取失败时保留其余整理设置，两个模型字段为 null，`errors` 包含 `features_curation_model_unavailable`。

组内列出全部可见版本，沿用组详情的成员次序。文件清单包含扫描标记为 `missing` 的曲目，读取结果以本次访问磁盘为准。CUE 分轨取父音频路径，同一路径有多种扫描状态时分别列项，每个登记根与相对路径的组合在整份报告中只读取一次。每个版本按原始键值与出现次数取可读文件的交集，放入 `common_tags`，其余标签留在各文件下。

单组最多读取 300 个不同文件；超额文件仅列根 ID、相对路径、扫描状态和省略标记，顶层 `truncated` 为 true。报告使用 30 秒的总读取期限。文件读取超时保留此前的结果，尚未完成的文件标记 `timeout`。文件不存在标记 `file_not_found`、无法解析标记 `invalid_file`、其他读取失败标记 `file_unavailable`。

## 浏览器诊断事件

`POST /api/v1/diagnostics/client-events` 先用 `RequireSameOrigin` 检查来源，再验证登录。缺少 Origin 返回 `403 origin_required`，来源不受信任返回 `403 origin_forbidden`，会话无效返回 `401 unauthorized`。此端点与现场检查的回传接口都登记在通用接口工具的排除表。

请求是至多 1 MiB 的 UTF-8 JSON 对象，含 `page` 和 1 到 200 条 `events`。字段名区分大小写。结构化字段中的未知键、重复键、尾随 JSON 或超限请求返回 `400 invalid_json`，事件约束或页面归属不符返回 `400 invalid_client_events`。页面和事件的时间均为 RFC 3339。

| 对象 | 字段和约束 |
| --- | --- |
| `page` | `page_id` 为 `page-` 加 16 位小写十六进制，另含 `started_at`、`frontend_build`、`user_agent`、`origin`、至多 16 KiB 的 JSON 对象 `environment` |
| `events[]` | `occurred_at` 介于收到前 30 天与收到后 5 分钟之间，`route` 保存至多 512 字符的实际路径，`request_id`、`status` 允许 null，`data` 是至多 96 KiB 的 JSON 对象 |
| `kind` | `request`、`request_summary`、`stream`、`error`、`console`、`resource`、`media`、`action`、`notice`、`environment`、`dropped` |

后端按认证用户确定页面归属，保存服务端收到时间、构建版本和按实例来源规则计算的 `origin_trusted`。每批在一个事务中更新页面与事件。同一用户在滚动 10 分钟内可写入 3000 条。超额时整批丢弃，补记或累加服务端 `dropped` 事件的 `data.count`。两种结果均返回空的 204。

入库前逐层处理 JSON：凭据样式的键（`clientevents/redact.go` 的 `clientCredentialKey`，与前端 `redact.ts` 的 `SECRET_KEY` 同一条规则）有值时写 `[redacted]`，字符串经 `diagnostics.RedactCredentials`，移除认证和 Cookie 头。对话与记忆接口的私人路径清单由 `clientevents` 维护。请求地址、最终地址或事件路由命中时，已有的 `request_body` 和 `response_body` 改存 `{"omitted":"private"}`。错误、失败的请求、资源及媒体事件在成功提交后写入 `client.event.reported` WARN，日志只含类别、标识和状态等白名单元数据。

迁移 0165 创建 `client_diagnostic_pages`、`client_diagnostic_events` 与 `client_diagnostic_probes`。应用每小时分批清理 30 天前的数据。管理员的只读账号按启动授权读取这些表。

## 页面构建号与在线状态

服务启动时从内嵌的 `web/dist/index.html` 提取模块入口脚本文件名。常规与降级模式的所有 `/api/` 响应通过 `X-RooMusic-Frontend` 返回该文件名，缺少产物时省略此头。

`GET /api/v1/me/playback/events` 的可选参数 `page` 用于登记已登录用户的在线页面。格式无效时忽略此参数。管理员只读工具 `list_client_pages` 接受可选的 `user`、`online_only`，返回 `pages` 数组。各项含 `page_id`、`user_id`、`username`、`route`、`frontend_build`、`frontend_current`、`probeable`、`started_at`、`last_seen_at`。`frontend_current` 比较页面构建号和当前内嵌产物，`probeable` 表示该用户与页面的事件流在线。输出标记为不可信，大小上限 512 KiB。

## 现场检查

- 管理员只读工具 `probe_client_page` 输入 `page_id`、`checks`（`fetch`、`page`、`cache`、`storage`、`player`、`resources`、`console`、`environment`、`screenshot`，与前端 `shared/diagnostics/probe.ts` 的 `PROBE_CHECKS` 一致），`checks` 含 `fetch` 时必须带 `fetch: {method, path, accept?}`，反之不能带。
- 下发前校验（`clientevents/probes.go`、`privacy.go`）：`method` 只能 `GET`、`HEAD`；`path` 以 `/` 开头、不以 `//` 开头、至多 2048 个字符（按字符计），不含反斜杠、`#`、控制字符，不含 `.`、`..` 段和 `%2f`、`%2e`、`%5c`，规范化后不能命中私人路径清单。私人路径清单只在 `clientevents/privacy.go` 定义，入库和现场检查共用，浏览器端不重复。
- 先写 `client_diagnostic_probes`（`pending`，编号由数据库生成），再经该页面最新的一条事件流写出 `event: diagnostics.probe`，`data` 为 `{"probe_id","checks","fetch"?}`。页面不在线或通道已满时记 `failed`（`page_offline`）。至多等 20 秒，超时记 `timeout`；调用方取消记 `failed`（`canceled`）；收到结果记 `completed`。审计行不存结果和截图，30 天后清理。
- 检查不在被检查的页面上提示（2026-12-07 用户决定）。
- 回传 `POST /api/v1/diagnostics/probes/{probe_id}/result`：同源与登录校验；multipart 总计至多 4 MiB，`result` 部分是 `{"page_id","results":{...}}`、至多 1 MiB，`screenshot` 可选、JPEG、至多 2 MiB；未知部分或重复部分返回 `400 invalid_probe_result`。检查必须发给这个用户的这个页面且仍在等待，否则 `404 not_found`。截图用 `image/jpeg` 读文件头校验。成功 204。结果按入库规则再屏蔽一遍；`fetch` 结果的 `path` 或 `final_url` 命中私人路径时 `body` 换成 `{"omitted":"private"}`（`maskPrivateFetch`，字段名与前端 `probe.ts` 的 `runFetch` 对应）。
- 前端全部检查项的总时限是 17 秒（`probe.ts` 的 `TOTAL_BUDGET_MS`），超出的项记 `{"error":"deadline"}`；结果按 UTF-8 字节限 1 MiB（`RESULT_LIMIT` 与 `MaxProbeResult`）。工具输出上限是 `MaxProbeResult` 加 16 KiB；工具输入里的检查项由 `ProbeChecks` 生成。
- 工具输出 `{"probe_id","page_id","results","screenshot"?: {"bytes","attached"}}`；截图经 `tool.Caller.Attach` 交给能看图的对话模型，`attached` 为 false 表示当前入口或模型不能看图。
- 两个页面自用的接口（`client-events`、`probes/{probe_id}/result`）登记在 `steward/apitools/exclusions.go`，模型不能经 `call_api` 伪造上报或检查结果。

## 管家只读诊断（2026-12-07）

- 管理员诊断工具：`query_database`、`get_runtime_snapshot`、`list_files`、`read_file`、`search_files`、`get_runtime_environment`（`backend/internal/platform/diagnostics/stewardtools`），全部 `Scope: read`、`Untrusted: true`。查询、快照、环境和列目录的 JSON 输出预算为 256 KiB。读文件与搜索的 JSON 预算为 6 × 256 KiB + 4096 字节，以容纳 JSON 转义；`read_file` 的原始字节窗口最多 256 KiB。系统状态、磁盘与最近日志沿用注册表的 64 KiB 默认预算。文件工具只读实例数据目录与部署目录，规则在 `diagnostics/access.go`。范围见 ADR 0005 第 3 节“管理员的管家能访问什么”总表。
- `query_database` 只走 `postgres.OpenStewardReadOnly` 返回的只读池：独立登录角色 `roomusic_read_<库与 schema 的短哈希>`，每次启动轮换服务端生成的密码，只在内存；`default_transaction_read_only`、`statement_timeout=5s`、`CONNECTION LIMIT 2`；收回 PUBLIC 的数据库 TEMP 权限。同步失败只记 WARN，工具不可用，应用照常启动。
- 权限边界在账号上，不检查语句文本。不要给只读角色加任何写权限、角色成员关系（`pg_read_all_stats` 除外）或 `SET` 权限。
- 文件工具：`data` 区域拒读 `steward/instance.key`（含软硬链接别名）；`deploy` 区域拒读 `secrets/`、`postgres/`、`data/`、`backups/`，多硬链接文件拒读；非文本只给元数据；`.env` 与 compose 中键名像密钥的值与带认证信息的网址替换成 `[redacted]`。
- 测试：`TestPostgreSQLStewardReader*`（集成）、`TestStewardInstance*`、`TestStewardDeploymentRedaction` 等。
