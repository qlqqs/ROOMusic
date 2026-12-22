# 管家运行时合同：接口与事件

> 从[管家运行时合同（C2–C10：对话、MCP、治理、审查、联网与后台运行）](./steward-runtime-contracts.md)拆出，章节编号不变。

## 4. 接口

### 4.1 通则

- 每条路由的检查顺序：写方法（非 `GET`）先来源校验（`403`，见[来源与会话 Cookie 合同](./identity-origin-contracts.md)）→ 鉴权（`401 unauthorized`，样本 unauthorized）→
  `/admin/steward/*` 要求管理员（`403 forbidden`）→ 非管理员读成员开关，关闭时 `403 steward_disabled`（样本 disabled）。
  成员开关因此作用于 `/me/steward/*` 的全部接口，包括设置的读写；管理员不受影响。
- 请求体：单个 JSON 对象、≤ 1 MiB、合法 UTF-8，拒绝未声明的字段。不是合法 JSON 为 `400 invalid_json`；不是对象、类型不符或有未知字段为 `400 invalid_input`。
- 文本字段含 NUL 时 `400 invalid_input`。路径里的 `{id}` 必须是 UUID（大小写均可，内部转小写），否则 `400 invalid_id`。
- 一切数据按 `user_id` 取自当前登录用户；别人的会话与不存在的会话同样是 `404 not_found`。管理员没有读取他人设置、会话的接口。
- 时间为 UTC RFC 3339。

| 方法与路径 | 身份 | 用途 | 成功 |
| --- | --- | --- | --- |
| `GET /me/steward/settings` | 登录 | 读自己的设置 | `200 Settings` |
| `PUT /me/steward/settings` | 登录 | 部分更新设置 | `200 Settings` |
| `POST /me/steward/settings/probe` | 登录 | 探测端点，成功时保存 | `200 Settings` |
| `GET /me/steward/conversations` | 登录 | 会话列表 | `200 {items, pagination}` |
| `POST /me/steward/conversations` | 登录 | 新建会话 | `201 Conversation` |
| `GET /me/steward/conversations/{id}` | 登录 | 会话与全部消息 | `200 Conversation + {messages}` |
| `PATCH /me/steward/conversations/{id}` | 登录 | 改标题、模型、模式 | `200 {title, model, mode}` |
| `DELETE /me/steward/conversations/{id}` | 登录 | 删除会话 | `200 {deleted: true}` |
| `POST /me/steward/conversations/{id}/messages` | 登录 | 发消息，响应是 SSE | `200 text/event-stream` |
| `POST /me/steward/conversations/{id}/continue` | 登录 | 从现有历史继续，响应是 SSE | `200 text/event-stream` |
| `POST /me/steward/conversations/{id}/plans/{plan_id}/decision` | 登录 | 确认方案并继续，响应是 SSE | `200 text/event-stream` |
| `POST /me/steward/conversations/{id}/plans/{plan_id}/review` | 登录 | 重新独立审查 pending 项，响应是 SSE | `200 text/event-stream` |
| `POST /me/steward/conversations/{id}/cancel` | 登录 | 取消正在进行的运行，任意标签页可调用 | `200 {cancelled}` |
| `POST /me/steward/conversations/{id}/queued-messages` | 登录、同源 | 运行中插话：请求体与发消息相同（`text`、`context`，同一套校验），放进本次运行的待并入队列 | `202 {queued: {id, text, context, queued_at}}`；会话不存在或不是本人 `404`；没有进行中的交互运行或是后台整理会话 `409 not_running`；队列已有 5 条 `409 queue_full` |
| `DELETE /me/steward/conversations/{id}/queued-messages/{queued_id}` | 登录、同源 | 撤回还没并入的插话 | `204`；已开始并入 `409 already_accepted`；不在队列里 `404 not_found` |
| `GET /me/steward/conversations/{id}/events` | 登录 | 按游标回放并接回当前运行 | `200 text/event-stream`；无日志 `204` |
| `POST /me/steward/conversations/{id}/read` | 登录、同源 | 标记本人会话已读，不改变排序 | `200 {read: true}` |
| `POST /me/steward/references` | 登录、同源 | 对话卡片：一次读取回答里引用的对象。请求 `{albums?, releases?, tracks?, artists?, playlists?, external_releases?}`，各是 UUID 数组（外部是 MusicBrainz 发行 MBID），去重后每类最多 50 个 | `200`，总有六个键，各是“小写 ID → 摘要”；不存在、看不到的不出现，歌单只给本人的；外部发行只读本地已缓存的最新快照，不发出站请求；ID 非法、超限或未知字段 `400 invalid_request` |
| `GET /admin/steward/settings` | 管理员 | 读成员开关 | `200 {members_enabled}` |
| `PUT /admin/steward/settings` | 管理员 | 写成员开关 | `200 {members_enabled}` |
| `GET /admin/platform/egress-allowlist` | 管理员 | 放行名单 | `200 {items}` |
| `POST /admin/platform/egress-allowlist` | 管理员 | 添加放行项 | `200 AllowlistEntry` |
| `DELETE /admin/platform/egress-allowlist` | 管理员 | 删除放行项（请求体指定） | `200 {deleted: true}` |

### 4.2 设置

```text
Settings = {endpoint, key_last_four, key_saved, key_needs_reentry, protocol: ""|"openai"|"messages"|"responses", model, review_model, display_name,
            default_mode: "assistant"|"steward"|"operator", reasoning_effort: "low"|"medium"|"high",
            probe_result: ProbeResult|null, probed_at: time|null, overrides: Overrides, updated_at: time|null, unread_conversation_count: int}
Overrides = {protocol?: "openai"|"messages"|"responses", model?: string, tool_support?: "supported"|"unsupported"|"unconfirmed"}
ProbeResult = {provider_name?, protocol?, models: [{id, display_name?}], tool_support, reasoning_effort?: "supported"|"unsupported", failures?: [{step: "endpoint"|"models"|"tools"|"responses"|"native_search"|"reasoning_effort", protocol?, error: {kind, status_code?, message}}]}
```

- 从未保存过时 `default_mode` 为 `assistant`，`updated_at: null`（样本 settings-empty）。响应里永远没有密钥明文与密文。
- `key_saved`：库里有密文。`key_needs_reentry`：密文用当前实例密钥解不开（实例密钥文件换了或丢了）；其余设置保留。
- `key_last_four`：密钥最后四个 Unicode 字符，不足四个时是全部。

`PUT` 请求 `{endpoint?, key?, protocol?, model?, review_model?, reasoning_effort?, display_name?, default_mode?, overrides?}`，省略的键保留原值；`key` 以外的键写 `null` 等同省略：

| 字段 | 校验 |
| --- | --- |
| `endpoint` | 去首尾空白；空字符串表示清除；否则必须是 `http`/`https`、无用户信息、无查询与片段、主机是合法域名或不带 zone 的 IP、端口 1–65535 |
| `key` | 只写。省略保留已存密钥；`null` 清除已存密钥（样本 settings-cleared-key）；字符串必须去空白后非空且不含控制字符，用 `secret.Seal(user_id, "steward.model", key)` 加密后保存 |
| `protocol` | `""`、`openai`、`messages` 或 `responses` |
| `model` | 去首尾空白 |
| `reasoning_effort` | 默认 `medium`，支持 `low`、`medium`、`high`，其他值返回 `400 invalid_input` |
| `review_model` | 去首尾空白，空串跟随本次对话模型；省略保留，不改变主模型探测结果 |
| `display_name` | 去首尾空白，≤ 20 个字符；空表示默认名字 |
| `default_mode` | `assistant`、`steward` 或 `operator`，其他值返回 `400 invalid_input`。仅改此字段不会取消运行 |
| `overrides` | 给出时整体替换已有覆盖项（`{}` 清空）；`model` 给出时非空 |

- 允许只保存名字而不配置端点（样本 settings-name）；完整保存见样本 settings-saved。
- 密钥可选：没有密钥的端点可以保存、探测和对话，请求不带认证头。
- 保存在一个事务里完成（`Store.UpdateUserSettings`）：锁住该用户的设置行 → 读当前值 → 合并 → 出站检查 → 写入；任何一步失败都不保存。
- 出站检查：合并后的 `endpoint` 非空时，按用户身份建出站客户端并预检地址（10 秒，只解析不连接，[第 8 节](./steward-model-protocol-contracts.md#8-出站与密钥)）。
  策略拒绝 `403 egress_denied`（样本 egress-denied-settings），解析超时 `503 provider_timeout`，解析失败 `503 provider_unreachable`。
  每次 `PUT` 都检查，只改名字的请求也一样；`endpoint` 为空时不检查。

合并规则（`httpapi/settings.go` 的 `mergeSettings`，探测也用它），按顺序：

1. 主机或端口变了（主机名转小写、去掉末尾的点，未写端口时 `http` 取 80、`https` 取 443），请求里没有 `key` 键，而库里有密钥：
   清除已存密钥；本次请求没有给 `protocol` 时把 `protocol` 置空，给了则保留提交的值。请求带了新密钥或 `key: null` 时不触发。
2. 出现下列任一变化时，清除 `probe_result` 与 `probed_at`；本次请求提交了 `overrides` 时保存提交的值，没有提交时把已存的 `overrides` 置为 `{}`：
   `endpoint` 文本变化；`protocol` 变化；生效协议变化；密钥变化（提交的新密钥与已存明文不同或已存的解不开，或清除了已有密钥）。
3. 否则，`model` 或生效模型变化时：已存 `probe_result` 的 `tool_support` 改成 `unconfirmed`，移除思考强度结论及 `tools`、`reasoning_effort` 两步的失败记录，
   `probed_at` 不变；`overrides.tool_support` 去掉；请求里给了 `model` 时 `overrides.model` 也去掉。
4. 其余情况不动 `probe_result`，`overrides` 按请求替换或保留。

生效值（新建会话、发消息、继续运行时计算）：`protocol`、`model` 取 `overrides` 里的值，没有则取设置本身；`tool_support` 取 `overrides`，
没有则取 `probe_result.tool_support`，没探测过为 `unconfirmed`。
“已配置”= 生效后的 `endpoint`、`protocol`、`model` 都非空（密钥不是必需）；否则 `409 steward_not_configured`（样本 not-configured）。
库里有密钥但解不开时同样是 `409 steward_not_configured`。
`tool_support` 为 `unsupported` 时 `422 provider_no_tool_support`；`unconfirmed` 可以使用。
探测得到 `unsupported` 时会保存（4.3），之后发消息被拦截；用 `overrides.tool_support` 可以手动改写这个结论。

### 4.3 探测

`POST /me/steward/settings/probe`，请求 `{endpoint?, key?, model?}`。校验与合并规则同 `PUT`（包括 `key: null`、主机或端口变化时清除密钥），
省略的取已保存的值。探测先不加锁读取设置并合并，网络请求在事务外进行，成功后用一个短事务锁定设置行、按最新设置重新合并并写入；失败不写库。
全实例同时最多 2 个探测发出网络请求，其余等待空位，等待期间不占数据库连接；请求取消时停止等待。
写入时端点、协议、模型或已存密钥已被他处改变的，探测报告不再对应当前设置：只保存本次提交的字段，不写 `probe_result`。

1. 合并后没有端点：`409 steward_not_configured`。
2. 取密钥：请求给了就用它；`key: null` 或密钥因主机、端口变化被清除时不带密钥；否则用已存密钥，解不开为 `409 steward_not_configured`；
   没有已存密钥时不带认证头探测。
3. 按用户身份建出站客户端（[第 8 节](./steward-model-protocol-contracts.md#8-出站与密钥)）。预检加探测总时限 1 分钟，其中预检 10 秒。
4. 预检失败时不连接，报告为 `{models: [], tool_support: "unconfirmed", failures: [{step: "endpoint", error: {kind, message}}]}`，
   `kind` 是 `egress_denied`、`timeout` 或 `unreachable`。
5. 预检通过后执行 `provider.Probe`（[第 6 节](./steward-model-protocol-contracts.md#6-模型协议与探测)）。
6. 成功时保存：合并后的 `endpoint`、`model` 与密钥变更，本次的 `probe_result`、`probed_at`，`overrides` 重置为 `{}`，`protocol` 写成识别出的协议。保留 `default_mode` 原值。
   失败时什么都不保存，原设置与原探测结论保持不变。

响应：

| 情况 | 状态与码 | 是否保存 |
| --- | --- | --- |
| 协议识别成功，且没给 `model`、或结论为 `supported`、或模型正常结束但没有调用工具（`unconfirmed`） | `200 Settings`（样本 probe-supported、probe-keyless-unconfirmed） | 是 |
| 工具步骤里端点明确报告不支持工具（`unsupported`） | `200 Settings`，`probe_result.tool_support` 为 `unsupported`（样本 probe-unsupported；之后发消息的拦截见样本 provider-no-tool-support） | 是 |
| 地址被出站策略拒绝 | `403 egress_denied`（样本 egress-denied） | 否 |
| 预检、模型列表或工具步骤超时，或超过总时限 | `503 provider_timeout`（样本 provider-timeout） | 否 |
| 所有候选协议的模型列表都失败（按最后一个错误分类），或工具步骤出现其他错误（认证、限流、模型不存在、响应无效、中断、连不上） | `503 provider_unreachable`，`message` 按错误分类给出（样本 provider-unreachable） | 否 |
| 没有端点，或已存密钥解不开 | `409 steward_not_configured` | 否 |

上表的失败响应在错误信封旁边带本次的探测报告与时间：`{error, request_id, probe_result, probed_at}`；这份报告没有存进设置。
成功探测里更早一种协议的模型列表失败会留在已保存的 `probe_result.failures` 里（`step: "models"`）。

### 4.4 会话

```text
Conversation = {id, title, mode: "assistant"|"operator"|"steward", model, status: "idle"|"running", created_at, updated_at,
                unread: bool, run_status: "idle"|"running"|"awaiting_confirmation", last_read_at: time|null, last_run_finished_at: time|null}
Message = {id, sequence, role: "user"|"assistant"|"tool", content: Block[], context?: MessageContext, input_tokens: int|null, output_tokens: int|null, cached_input_tokens: int|null, cache_write_tokens: int|null, reasoning_tokens: int|null, created_at, tool_calls: ToolCall[]}
Block = {type: "text", text} | {type: "tool_call", tool_call: {id, name, arguments}} | {type: "tool_result", tool_result: {call_id, content, is_error}}
ToolCall = {id, name, input, output: JSON|null, truncated, untrusted, status: "running"|"succeeded"|"failed"|"awaiting_confirmation", error_code: string|null, duration_ms: int|null}
```

| 接口 | 请求 | 说明 |
| --- | --- | --- |
| 列表 | 查询 `page`（默认 1）、`page_size`（默认 20，最大 100） | 按 `updated_at` 倒序、`id` 升序；`pagination: {page, page_size, total}`（样本 conversations）；参数无效 `400 invalid_pagination` |
| 新建 | `{title?, mode?}`，`mode` 接受 `"assistant"`、`"steward"` 或 `"operator"`，省略或传 `""` 时使用个人设置的 `default_mode` | 要求已配置（否则 409/422，见 4.2）；`title` 去首尾空白；`model` 记下当时的生效模型，不随设置变化，只能用下面的 `PATCH` 改（样本 conversation-created） |
| 读取 | — | 会话字段加 `messages`（按 `sequence` 升序）、`pending_plan`（没有时 null）和 `plans`（全部方案及结果）。`content` 只投影上面三种块，适配器的不透明块（思考块等）不返回 |
| 改标题、模型、模式 | `{title?, model?, mode?}`，至少给一个，否则 `400 invalid_input` | 省略的字段保留原值；两者都去首尾空白，`title` 可以为空；`model` 为空字符串表示使用默认模型（发消息时取当时的生效模型），不校验模型是否存在；只有修改 mode 才要求会话空闲且没有 pending 方案；不在 assistant/operator/steward 中的模式返回 400 invalid_request。响应 `{title, model, mode}` 是修改后的值（样本 conversation-renamed、conversation-model-updated、conversation-model-default） |
| 删除 | — | 级联删除消息与工具调用；正在运行时 `409 conversation_busy`（样本 conversation-deleted） |
| 取消 | — | 会话不存在 `404`；本进程里有这个用户这个会话的运行则取消并返回 `{cancelled: true}`，否则 `{cancelled: false}`（样本 cancel-idle） |

- `tool_result.content` 是工具输出的 JSON 文本，没有来源标记；标记只在发给模型时加（[第 7 节](./steward-runtime-contracts.md#7-循环)）。
- `tool_calls[].id` 是存储标识；模型给的调用标识在 `content` 的 `tool_call.id` 与 `tool_result.call_id` 里。同一条消息的 `tool_calls` 按 `position`
  （模型给出调用的顺序，从 0 开始，不在响应里）排序，与 `content` 里 `tool_call` 块的顺序一致。
- 运行中断后留下的工具调用是 `status: "failed"`、`error_code: "interrupted"`、`output: null`、`duration_ms: null`，后面没有对应的 `tool` 消息（[第 7 节](./steward-runtime-contracts.md#7-循环)）。

### 4.5 发消息

`POST /me/steward/conversations/{id}/messages`，请求 `{text, context?}`（text 去空白后非空）。开始流之前按顺序检查，失败时返回普通 JSON 错误：

| 顺序 | 检查 | 失败 |
| --- | --- | --- |
| 1 | 会话属于当前用户 | `404 not_found`（样本 conversation-not-found） |
| 2 | 会话状态不是 `running` | `409 conversation_busy`（样本 conversation-busy） |
| 3 | 已配置、已存密钥能解开、工具能力不是 `unsupported` | `409 steward_not_configured` / `422 provider_no_tool_support` |
| 4 | 端点地址预检（10 秒） | `403 egress_denied`；超时 `503 provider_timeout`；解析不了 `503 provider_unreachable` |
| 5 | Supervisor 没有同一会话的运行，当前用户占用未满 3 个；随后数据库原子占用（`idle` → `running`） | `409 conversation_busy` / `409 steward_run_limit` |

占用成功后才写响应头并开始 SSE。运行使用：会话的 `model`，为空时取当前的生效模型；当前设置的生效 `endpoint`、`protocol` 与密钥（没有密钥时不带认证头）。
发消息与继续运行都从调用者当前设置读取 `display_name`，交给运行时构造系统提示词（[第 7 节](./steward-runtime-contracts.md#7-循环)）。

### 4.6 继续运行

`POST /me/steward/conversations/{id}/continue`，接受无请求体、空白体或空对象 `{}`，不接受任何字段；
带 context（包括 null）或其他未知字段时返回 `400 invalid_request`，不合规 JSON/UTF-8 仍返回 `400 invalid_json`。
来源校验、认证与成员开关守卫和发消息一致。
开始流前按 4.5 的 1–5 检查，再在已占用会话内读取历史：最后一条消息必须为 `user`、`tool` 或 finish_reason=pause_turn 的助手消息；
空会话或最后一条是其他角色时释放占用，返回普通 JSON 错误 `409 nothing_to_continue`（样本 continue-nothing）。
检查通过才开始 SSE，事件及 `done` 语义与发消息相同（第 5 节）。原用户消息的 context 保持不变，运行时 Continue
分支只重放历史，不调用 SetMessageContext，不追加用户消息、不修改会话标题。

### 4.7 接回与未读（C10 步骤 1）

- `GET …/conversations/{id}/events` 只允许所有者；不存在和他人会话均 `404 not_found`。先做归属检查，再读取事件日志。
- 游标使用 `Last-Event-ID` 十进制非负整数，也接受 `?after=`；两者同时给出时头优先，省略为 0；无效或溢出为 `400 invalid_input`。
  只回放序号严格大于游标的事件，再连续推送实时事件；已有运行已结束但日志仍在且游标后有事件时同样回放，随后关闭。已结束且游标已到日志末尾时返回空 204，不建立空的 200 流。
- 当前进程没有该会话日志（包括结束满 60 秒释放、进程重启）时返回空 `204`；前端读取详情及列表状态，不重复发送原消息。
- 列表保留 `status`（数据库 idle/running）和 `pending_item_count`；新增 `run_status` 优先取 running，否则有未过期待处理项则为
  awaiting_confirmation，其余为 idle。详情使用同样投影。待确认状态保存在数据库，不随连接、事件日志释放而消失。
- `unread = last_run_finished_at != null && (last_read_at == null || last_run_finished_at > last_read_at)`。
  真正开始后的正常完成、等待确认、取消或错误释放运行都会记录结束时间；nothing_to_continue、方案过期等前置失败不写结束时间，不产生新的未读。`POST …/read` 只推进当前所有者的 last_read_at，不修改 updated_at；
  打开会话及停留期间收到 done 后调用该接口。运行中调用 read 不会吞掉未来完成产生的未读。
- GET/PUT settings 及成功探测的 Settings 响应均增加 `unread_conversation_count`（非负整数、本人未读会话总数）。
- GET settings 与成功探测的响应带 `required_context`：`Runner.EstimateFirstTurn` 按本人身份可见的真实工具表、默认模式与空白输入估算第一轮所需窗口（公式同 `context_too_small`）。没有有效协议时、PUT 与探测失败响应省略。
  无会话为 0，不因读取设置或详情自动标记已读；入口图标使用此计数。

### 4.8 页面与播放上下文

```json
{"page":{"path":"/albums/…","kind":"album","id":"UUID","title":"标题"},"playback":{"zone_id":"UUID","zone_name":"分区","track_id":"UUID","title":"曲目","artist":"艺人","status":"playing"}}
```

- 发消息时 `context`、page、playback 可以省略或为 null；page 与 playback 均为空时（包括 `{}`）整体无上下文，存 SQL NULL，
  重放不产生空的来源块；历史里已有的空对象也按无上下文处理。页面 kind 必须是 album/artist/playlist/track/other。
- `path` 最多 512 字符；title、zone_name、artist 最多 300 字符；出现的非空 ID 必须是 UUID，规范为小写。
  playback.status 接受空、idle/loading/playing/paused/buffering/error。文本不接受 NUL；不接受未知字段和错误类型。
- context 无效返回 `400 invalid_request`；外层 JSON 格式错误仍为 invalid_json，发消息的外层未知字段仍为 invalid_input；
  继续接口的未知字段按 4.6 返回 invalid_request。
- 上下文只提示界面状态，不放宽任何资源权限；存入 `steward_messages.context`，会话读取接口在消息上单独返回 context，正文不包含它。
- 发给模型的来源包装与只保留最近一份上下文的规则见[第 7 节](./steward-runtime-contracts.md#7-循环)。

## 5. SSE 事件

响应头 `Content-Type: text/event-stream`、`Cache-Control: no-store`、`X-Accel-Buffering: no`、`X-Content-Type-Options: nosniff`。
流以注释行 `: ping` 开始，之后每 15 秒一次心跳。每个事件包含 `id: <序号>`、`event: <名>`、`data: <JSON>`，空行结束；data 增加 `seq`，与 id 相同。
序号以进程启动时的 Unix 微秒为基数，由应用级 Supervisor 原子递增，使用十进制且处于 JavaScript 安全整数范围；序号跨重启递增，不保证连续。心跳无 id。客户端按序号去重，重启后从会话详情重新建立视图。

```text
id: 42
event: text
data: {"seq":42,"type":"text","step":1,"text":"回答增量"}

```

`history_gap` 的 data 为 `{type:"history_gap",seq}`：更早事件已省略，前端读取完整会话详情，并在 done 后再次读取已落库结果。

| 事件 | `data` | 时机 |
| --- | --- | --- |
| `text` | `{type, step, text}` | 模型的文本增量 |
| `tool_started` | `{type, step, tool_started: {call_id, name, input}}` | 即将执行一次工具调用 |
| `tool_finished` | `{type, step, tool_finished: {call_id, status: "succeeded"\|"failed", output, truncated, untrusted, error_code?}}` | 结果已落库 |
| `usage` | `{type, step, usage: {input_tokens?, output_tokens?, cached_input_tokens?, cache_write_tokens?, reasoning_tokens?}}` | 一次模型请求结束后（失败的请求已收到用量时也发），该步的最终用量；缓存读写与推理是输入、输出的一部分，未知的项省略；端点没给任何用量时不发 |
| `run_started` | `{type, started_at}` | 运行占用会话、`Started` 之后发一次（服务端 RFC3339 时间），进事件日志，接回时随回放拿到；前端用它算“已用多久” |
| `input_queued` | `{type, queued: {id, text, context, queued_at}}` | 运行中插话进了待并入队列（Supervisor 发出，不带 `step`） |
| `input_withdrawn` | `{type, queued_id}` | 插话在并入前被撤回 |
| `input_accepted` | `{type, step, queued_id, message_id}` | 插话在第 `step` 步之后落库为用户消息（`message_id`），之后的步骤回答它 |
| `input_returned` | `{type, queued_ids}` | 运行结束时还没并入的插话（按入队顺序），在 `done` 之前发出；前端把文字放回输入框 |
| `done` | `{type, step?, end: {reason?, error_code?, error_kind?, status_code?, message?}}` | 运行结束，最后一个事件 |

- `step` 从 1 开始，是第几次模型请求。`call_id` 是模型给的调用标识。`output` 是未加来源标记的工具输出 JSON（失败时是 `{code, message}`）。
- 顺序：一步内先是若干 `text`，然后 `usage`，然后按调用顺序执行工具：串行执行的调用各一对 `tool_started`/`tool_finished`；
  并发段（[第 7 节](./steward-runtime-contracts.md#7-循环)流程第 5 步）先按调用顺序发出段内全部 `tool_started`，再按调用顺序发出各 `tool_finished`。`done` 在所有已产生的事件之后。
- C5 个人写工具沿用相同事件，成功结果仍先落库，再发 `tool_finished`。
- 因上限或取消而没有执行的工具调用不发 `tool_started`/`tool_finished`，只落库（[第 7 节](./steward-runtime-contracts.md#7-循环)）。
  例外：并发段里已发过 `tool_started` 的调用，取消前没开始执行的也发 `tool_finished`（`failed`、`cancelled`），每个开始事件都有对应的结束事件。

`done.end`：

| `reason` | 其他字段 | 含义 |
| --- | --- | --- |
| `completed` | — | 模型给出了不含工具请求的回答 |
| `step_limit` | `step_limit`（本次运行实际的上限：24，或 `RunParams.StepLimit`） | 收到新输入后用完上限次数的模型请求 |
| `context_limit` | `message` | 本次输入无法压入有效预算，message 说明实际原因。沿用会话置 idle、完成时间与未读状态落库、done 事件与回放路径 |
| `context_too_small` | `message` | 模型窗口已知、没有可精简的历史，且只含系统说明、工具和最后一条用户消息的请求仍超预算：不发模型请求，message 按账号语言写窗口与所需窗口（`输入 + min(8192, 输入/7)`，向上取整到 1024 的倍数）。上下文长度未知而端点因超长拒收、精简后仍放不下时也用它，message 按同一公式写管家至少需要的窗口。落库与回放同 `context_limit` |
| `token_limit` | — | 累计用量达到上限，或模型因输出上限停止（包括截断在工具参数中间） |
| `cancelled` | — | 调用了取消接口、身份/设置取消钩子、应用关闭，或后台凭据复查不通过 |
| `provider_error` | `error_kind`、`error_code`、`message`、`status_code?` | 模型请求失败或流没有完整结束。`error_kind` 与 `error_code` 按[第 6 节](./steward-model-protocol-contracts.md#6-模型协议与探测)的分类表（`provider_unreachable`、`provider_timeout`、`egress_denied`、`provider_no_tool_support`）；`message` 是适配器脱敏后的错误信息（最多 500 个字符），为空时用分类表的固定消息；`status_code` 是端点返回的 HTTP 状态，没有收到响应时省略 |
| `internal_error` | `error_code: "internal"`、`message`（“管家运行发生内部错误”） | 运行中发生 panic（[第 7 节](./steward-runtime-contracts.md#7-循环)） |
| （无 `reason`） | `error_code`、`message` | 运行中存储失败（`database_unavailable` 等），没有 `step` |

连接规则：

- 发消息、继续、确认方案及重新审查均由 `Supervisor.Start` 启动，随后 `Run.Subscribe(0)`。请求断开只 Close 订阅；运行继续。
- 同一步连续 text 用 strings.Builder 累积；单块追加上限为 64 KiB 或 1024 个增量边界，达到任一上限后另起块（单个更大增量独立成块）。回放使用各块末尾序号；保留增量边界，使 after 落在合并文本中间时只回放未读后缀。
  实时订阅仍接收原始增量。日志按文本缓冲、边界与条目数组的实际容量，以及非文本载荷估算限制为 4 MiB；超限逐块移除最早前缀并以 history_gap 标记，避免连同当前步最新文本整步丢弃。单个事件自身超过预算时也会被省略。
  日志追加、回放复制和订阅队列使用 Run 独立锁；Supervisor 全局锁只管理运行登记与状态，序号使用原子计数。
- 先回放快照再消费实时队列；锁内同时取快照和登记订阅。每订阅实时队列容量 64，满时关闭该订阅，不阻塞或取消运行；客户端携游标重连。
- 运行结束（含释放会话与内容收尾）后保留日志 60 秒；同会话开始新运行后接回的是最新运行。
- 每次启动前及后台每 60 秒复查发起会话、启用身份/角色、成员开关、端点和密钥快照。后台闭包仅保存启动时提取的会话 Cookie 值与设置/用户快照，每次用独立运行 context 构造最小鉴权请求，不保留原始 *http.Request。周期复查遇数据库错误跳过本次；前置复查出错仍返回错误，凭据失效调用 CancelUser。
  该兜底用于会话自然过期、外部命令行撤销及进程外变更；不依赖任何浏览器连接。每轮查询有 5 秒时限。
- 单次 SSE 写入 10 秒未完成放弃连接；此时同样只退订。
