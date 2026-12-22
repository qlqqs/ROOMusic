# 管家运行时合同：模型协议与出站

> 从[管家运行时合同（C2–C10：对话、MCP、治理、审查、联网与后台运行）](./steward-runtime-contracts.md)拆出，章节编号不变。

## C8 联网扩展

搜索设置、测试搜索与四个外部资料工具见[管家联网合同](./steward-web-contracts.md)。
迁移 0056 增加搜索设置和密钥；设置新增 search_source、searxng_url、search_key_saved/search_key_last_four/search_key_needs_reentry，
请求接受 search_key。probe_result 新增 native_search（supported/unsupported/unknown）、responses_available；
overrides 新增可选 native_search，覆盖优先。仅显式提交 search_source=native 时要求 supported。
同一迁移增加 responses 协议 CHECK 和助手 provider_blocks jsonb；同协议同端点同模型原样重放，换端点/协议/模型只保留普通消息历史。
provider_blocks 归属包含 model，单条消息连同归属序列化后超过 256 KiB 不落库原始块，保留文字、展示投影与本地工具历史。
Responses 的请求、函数工具/结果、强制 submit_review、用量、错误、探测与本地历史规则见联网合同。
Responses 自带搜索不设置 max_tool_calls（Codex 类上游拒绝该参数）；Messages 使用 web_search_20250305/max_uses=5；pause_turn 继续且计入步数。只有 native+supported 的主调用附加搜索工具。
search/citations SSE 按线上顶层字段输出，详情 searches/citations 缺省 []；原始块不进日志或审查证据。
每次搜索最多 10 条结果、每步最多 20 条引用；query/title 按 rune 截断至 400/200 字符，URL 超过 2048 字符丢弃条目。
steward.search.finished 固定 message=管家模型搜索结束、module=steward，不记录查询词与原始块。

## 6. 模型协议与探测

整理修正通过 `ToolDefinition.Strict` 请求严格参数约束。Chat Completions 在 `function.strict` 写入 true，Responses 和 Messages 在工具对象的 `strict` 写入 true。若端点明确拒绝严格模式，或严格工具请求收到参数错误 HTTP 400、422，适配器省略该键并重试，进程内按协议、基础地址与模型记住结论。首个成功流事件确认严格模式可用；首次确认可用或不可用时以 `curation.model.strict_schema` 记录端点域名、协议及布尔结论。强制工具选择被拒时继续沿用自动选择与系统提示。工具参数与回退文本都由修正层核对。

提示缓存：主对话请求（含后台整理会话）的 `Request.PromptCacheKey` 是会话 ID，Responses 与 Chat Completions 写入 `prompt_cache_key`。
整理模型修正、对话摘要及方案审查在 Responses 与 Chat Completions 下分别使用固定键 `curation-correction-v2`、`steward-summary` 和 `steward-review`，后台与非后台审查共用同一个键。
这三类请求在 Messages 下不带键。整理模型修正的首轮和补答轮也不标记 `system`，因为工具定义随批次变化，无法复用缓存前缀。其余后台单次调用（含只读试填）不带键。
Messages 默认将 `system` 发成文本块数组，末块带 `cache_control: {"type":"ephemeral"}`（工具定义排在 system 之前，一并缓存）；
带会话缓存键的请求另标记最后一条消息，编码后的 `messages` 至少有 4 条时再标记倒数第二条 `role=user` 消息。
消息断点加在各自最后一个本地编码块上（文本、图片、`tool_use` 或 `tool_result`），原样回传块保持不变，同一条消息只标一次。系统与消息合计最多 3 个标记。
一次性请求不标消息：缓存写入按 1.25 倍计价，之后不会再读。只用默认 5 分钟有效期，不发保温请求。
端点以参数错误指名 `prompt_cache_key` 或 `cache_control` 时去掉该字段重试，按协议、基础地址与模型在进程内记住；这条判断排在严格模式之前
（严格工具请求的任何 400/422 都会被当成严格模式不支持）。思考强度与看图探测不带 `cache_control`，避免把去掉字段后的成功当成参数可用。
`provider.EncodeRequest` 按端点已知的能力编码实际请求体，`RequestTokens` 与前缀稳定回归共用它。
`RequestTokens` 先清空 `PromptCacheKey`（缓存键及其带出的消息缓存标记不是模型输入），设置页的首轮估算与运行时同一提示的估算因此一致；再对编码后的请求体按字符类计数（`countClasses` 与 `classes.tokens()`）：ASCII 字母 0.25、数字 1、每段连续字母数字另加 0.2、ASCII 标点 0.5、空格与换行 0.3、中日韩与其余非 ASCII 各 1；
超过 16 个字符且大小写或字母数字混杂的段按每字符 0.5 计。系数按七个分词器的实测上界校准（夹具 `provider/testdata/token_calibration.json`：p1 ≥ 1.0、总量 ≤ 1.25），所有调用方共用，不分别调整。图片仍按每张 1600。

`provider.Provider.Stream(ctx, Request) (Stream, error)`；`Request = {Model, System, Messages, Tools, MaxOutputTokens, ReasoningEffort}`，不带采样参数。
`Stream.Next()` 同步拉取，统一事件为 `text`、`tool_call`（完整参数）、`opaque`、`usage`（累计快照）、`done`（结束原因）。

| 项 | `openai`（Chat Completions） | `messages`（Messages） |
| --- | --- | --- |
| 资源路径 | `chat/completions`、`models` | `messages`、`models` |
| 认证头（密钥为空时不发） | `Authorization: Bearer <key>` | `Authorization: Bearer <key>`；主机是 `api.deepseek.com` 时改用 `x-api-key` |
| 版本头 | — | `anthropic-version: 2026-10-21` |
| 请求体 | `model`、`messages`（系统提示词作首条 `system`）、`stream: true`、`stream_options.include_usage: true`、`tools`、可选的 `reasoning_effort`、带会话缓存键时的 `prompt_cache_key`。有限输出预算时带 `max_tokens`（地址命中 OpenAI 预设即 `api.openai.com` 时改用 `max_completion_tokens`） | `model`、`max_tokens`、`stream: true`、`system`（文本块数组，见下方提示缓存）、`messages`、`tools` |
| 工具结果 | 每个结果一条 `role: tool` 消息，错误只能写在内容里 | 并入用户轮次的 `tool_result` 块（排在文本之前），带 `is_error` |
| 工具调用 | 按 `index` 累积 `id`、名称、参数分片；也接受整块参数 | `tool_use` 块，参数来自 `input_json_delta` 或起始块的 `input`，必须是对象 |
| 不透明块 | `refusal` 文本 | `text`、`tool_use` 以外的内容块原样保留（思考块连同签名） |
| 用量 | `prompt_tokens`、`completion_tokens`；`completion_tokens_details.reasoning_tokens` 记推理输出。与 Responses 共用缓存字段顺序：详情依次看 `input_tokens_details`、`prompt_tokens_details`，缓存读取取 `cached_tokens`，缓存创建先在两处找 `cache_write_tokens`，再找 `cache_creation_tokens`。无对应详情字段时，缓存读取依次取顶层 `cache_read_input_tokens`、`cache_read_tokens`、`cached_tokens` 中首个正数，缓存创建依次取顶层 `cache_write_tokens`、`cache_creation_input_tokens`、`cache_write_input_tokens`、`cache_creation_tokens` 中首个正数。字段缺失时省略，已上报但所取用量非正数时记 0 | `input_tokens` 加缓存创建与读取，`output_tokens`；另记 `cache_read_input_tokens`（缓存读取）与 `cache_creation_input_tokens`（缓存写入） |
| 结束原因 | `stop`→正常、`tool_calls`→工具、`length`→输出上限 | `end_turn`/`stop_sequence`→正常、`tool_use`→工具、`max_tokens`/`model_context_window_exceeded`→输出上限 |

- 空参数规范成 `{}`。C8 起不透明块在 provider_blocks 落库，只回传给同协议同端点同模型；Responses 的完整合同见联网合同。
- 读取上限：单个 SSE 事件 8 MiB、单次响应累计 64 MiB、非 2xx 的错误正文只读 64 KiB。
- 非 2xx、流里出现 `error` 对象或 `event: error` 都按失败处理。没有收到协议结束标志就断开是 `stream_interrupted`。
- 输出上限截断在工具参数中间：`openai` 的结束原因是 `length`、`messages` 的结束原因是 `max_tokens`/`model_context_window_exceeded` 时，
  参数不是完整 JSON 的工具调用被丢弃，不产生 `tool_call` 事件，流照常以“输出上限”结束（循环里得到 `token_limit`）。
  其他结束原因下参数不完整是 `invalid_response`。

端点地址拼接（`provider/endpoint.go`）：去掉路径末尾的 `/`；路径为空时补 `/v1`，若主机命中预设且预设协议与本次协议相同则补预设的前缀；
`messages` 协议下路径以 `/anthropic` 结尾时再补 `/v1`；最后接 `/<资源路径>`。已带路径的地址不改。

| 预设 | 主机 | 前缀 | 协议 |
| --- | --- | --- | --- |
| DeepSeek | `api.deepseek.com`（路径为 `/anthropic` 或其下） | `/anthropic` | messages |
| DeepSeek | `api.deepseek.com` | 空 | openai |
| OpenAI | `api.openai.com` | `/v1` | openai |
| Anthropic | `api.anthropic.com` | `/v1` | messages |
| Ollama | `localhost:11434`、`ollama.com` | `/v1` | openai |
| LM Studio | `localhost:1234` | `/v1` | openai |
| vLLM | `localhost:8000` | `/v1` | openai |
| OpenRouter | `openrouter.ai` | `/api/v1` | openai |
| Google Gemini | `generativelanguage.googleapis.com` | `/v1beta/openai` | openai |
| Groq | `api.groq.com` | `/openai/v1` | openai |
| Mistral / xAI / Moonshot / 硅基流动 | `api.mistral.ai`、`api.x.ai`、`api.moonshot.cn`、`api.siliconflow.cn` | `/v1` | openai |
| 智谱 | `open.bigmodel.cn` | `/api/paas/v4` | openai |

回环 IP 写法的主机按 `localhost` 加端口匹配。预设只用于猜测协议、补前缀和 `provider_name`，不代表工具能力。

交互对话使用原有 HTTP 重试。收到 HTTP 429、503 响应头时可重发同一请求，含首次最多发送 5 次。自首次发送起，10 秒内可发起重试。有效的 `Retry-After`（秒数或 HTTP 日期）决定等待时长，否则从 300 毫秒起翻倍，上限 3 秒。所需等待超过剩余预算时立即按本次错误处理。等待遵守调用方的 context。成功响应直接交给现有流解析器，读流期间的超时、中断及错误事件按下表处理。

错误分类（`provider.Error{Kind, StatusCode, Message}`；`Message` 去掉密钥与敏感请求头后最多 500 个字符）：

| `kind` | 判定 | 接口错误码与消息 |
| --- | --- | --- |
| `timeout` | HTTP 408、504 或错误类型 `timeout_error`；连接、等待响应头、读错误正文、读模型列表或读流时超时（含单次请求 5 分钟、探测 1 分钟的时限） | `503 provider_timeout`“模型端点请求超时” |
| `egress_denied` | 出站策略拒绝 | `403 egress_denied`“出站地址不允许” |
| `tool_unsupported` | 明确错误码 `tool_unsupported`，或错误信息含 `does not support tools` | `422 provider_no_tool_support`“模型不支持工具调用” |
| `authentication` | HTTP 401 或错误类型 `authentication_error` | `503 provider_unreachable`“模型端点认证失败，请检查密钥” |
| `rate_limit` | HTTP 429、`rate_limit_error` 或 Responses 的 `rate_limit_exceeded` | `503 provider_unreachable`“模型端点限流或额度不足” |
| `model_not_found` | 错误体的 `code` 或 `type` 为 `model_not_found`，或 404 且消息形如 `model "…" not found` | `503 provider_unreachable`“模型不存在，请检查模型名称” |
| `invalid_response` | 无法解析、不符合协议、超过读取上限 | `503 provider_unreachable`“模型端点响应格式无效” |
| `stream_interrupted` | 结束标志之前断开 | `503 provider_unreachable`“模型端点响应中断” |
| `unreachable` | 连接或传输失败 | `503 provider_unreachable`“无法连接模型端点，请检查接口地址” |
| `other` | 端点返回重定向（`RedirectError`，状态为重定向状态码，消息写明跳转到的主机名、提示改填 API 地址，后台分类 `configuration`）；其余失败 | `503 provider_unreachable`“无法连接模型端点或完成请求” |

HTTP 响应按状态与错误类型判定的先后是：`timeout` → `authentication` → `rate_limit` → `model_not_found` → `tool_unsupported` → `other`。
JSON 错误信封只给上表的固定消息；适配器脱敏后的 `Message` 出现在 `probe_result.failures[].error.message` 与 `done.end.message` 里。

探测 `provider.Probe(ctx, client, endpoint, key, model)`：

1. 地址命中预设时先试预设协议，再按 `openai`、`messages` 去重尝试；未知地址直接按此顺序。
2. 对每个候选协议 `GET <models>`：成功即选定协议并记下模型列表；失败记一条 `step: "models"` 的失败再试下一个。
   `messages` 的列表按 `has_more`/`last_id` 用 `after_id` 翻页；`openai` 列表里出现 `has_more` 视为无效响应。
3. 全部失败：`protocol` 为空，返回最后一个错误。
4. `model` 为空时到此为止，`tool_support` 为 `unconfirmed`。
5. 否则用该模型做工具调用探测：一次流式请求，提示词明确要求调用 `roomusic_probe` 工具（空对象参数）、`MaxOutputTokens` 1024，不使用强制工具调用。
   `messages` 端点在 Messages 下探测一次，并读取模型能力字段里的自带搜索结论。
6. 模型列表选定 `openai` 的端点先在 Responses 下做这次探测：
   - 结论为 `supported`：`protocol` 定为 `responses`，`tool_support=supported`，`responses_available=true`。
   - 请求出错：记一条 `step: "responses"`、`protocol: "responses"` 的失败，`responses_available=false`，回退。
   - 请求完整结束但没有调用工具：`responses_available=true`，不记失败，回退。
   - 回退时 `protocol` 保持 `openai`，在 Chat Completions 下再做一次工具调用探测，结论与失败（`step: "tools"`）取这一次的。
   Responses 阶段的失败只用 `step: "responses"`：`step: "tools"` 的非“不支持工具”失败会让探测接口放弃保存（4.3）。
7. `responses_available=true` 时在 Responses 下做自带搜索探测，细则见联网合同。

| `tool_support` | 条件 |
| --- | --- |
| `supported` | 流里出现了 `roomusic_probe` 调用，且结束原因是请求执行工具 |
| `unsupported` | 端点返回 `tool_unsupported` 错误 |
| `unconfirmed` | 没给 `model`；或流正常结束但模型没有调用工具（不记失败）；或工具步骤出错且原因不足以判断（记一条 `step: "tools"` 的失败） |

`Probe` 本身只在没有协议可用或上下文结束时返回错误；工具步骤的失败写在报告里，由接口层决定状态码与是否保存（4.3）。

## 8. 出站与密钥

规则与理由见 ADR 0005 第 5、6 节。实现后的具体情况：

出站（`platform/egress`，由 `httpapi/outbound.go` 按请求构造）：

| 项 | 实现 |
| --- | --- |
| 管理员的模型端点 | `Unrestricted`：不检查地址 |
| 成员的模型端点 | `PublicOrAllowlist`：请求 URL 的主机名加有效端口（未写端口时 `http` 为 80、`https` 为 443）在放行名单里则不检查 IP；否则解析出的每个 IP 都必须是公网地址，混合结果里有一个不是就拒绝 |
| 放行名单 | 每次请求开始时读一次全表；主机名转小写并去掉末尾的点，IP 写成标准文本（IPv4 映射地址还原成 IPv4） |
| 判断位置 | 保存设置、探测、发消息时各预检一次（`CheckEndpoint`，只解析不连接），实际拨号时再对要连的 IP 判断一次；连接按解析出的 IP 拨号 |
| 重定向 | 模型端点一律不跟随（`MaxRedirects: 0`，管理员与成员相同）：端点返回重定向即失败，归为 `other`（后台分类 `configuration`，消息写明跳转主机，常见于把控制台网页当接口地址），密钥不会发到重定向目标。`egress` 包本身支持按 `MaxRedirects` 跟随并对每一跳重新判断，本阶段没有调用方使用 |
| 协议 | 只允许 `http`、`https` |
| 代理 | 不读环境变量里的代理设置 |
| 超时 | 单次请求总时限 5 分钟；预检 10 秒；探测整体 1 分钟。超时对外是 `503 provider_timeout` |
| 拒绝的表达 | `egress.Error{Code}`（`address_not_allowed`、`scheme_not_allowed`、`too_many_redirects`），`errors.Is(err, egress.ErrDenied)`；对外是 `403 egress_denied` |

公网地址（`egress.IsPublicIP`）：不带 zone，还原 IPv4 映射后是全局单播且不是私有地址，并且不在下列网段内：
`0.0.0.0/8`、`100.64.0.0/10`、`192.0.0.0/24`、`192.0.2.0/24`、`192.88.99.0/24`、`198.51.100.0/24`、`203.0.113.0/24`、`240.0.0.0/4`、
`::/96`、`::ffff:0:0:0/96`、`64:ff9b::/96`、`64:ff9b:1::/48`、`2002::/16`、`2001::/32`、`2001:2::/48`、`2001:10::/28`、`2001:db8::/32`、`3fff::/20`、`100::/64`。
回环、链路本地、唯一本地、组播、未指定地址由前两个条件排除。
`198.18.0.0/15`（IPv4 基准测试网段）不在清单内，视作公网：fake-ip 模式的代理把所有域名解析到这一段，原因见 [ADR 0005](../../../docs/architecture/adr/0005-steward-data-and-egress.md) 第 5 节；IPv6 的 `2001:2::/48` 仍排除。

放行名单接口：请求体 `{host, port}`，`host` 是合法域名或不带 zone 的 IP（不含端口与方括号），`port` 1–65535。
添加返回 `AllowlistEntry = {host, port, added_by: UUID|null, created_at}`（样本 allowlist-added），重复添加保留原添加者与时间；
列表按主机、端口排序（样本 allowlist）；删除不存在的项 `404 not_found`（样本 allowlist-deleted）。

密钥（`platform/secret`）：

| 项 | 实现 |
| --- | --- |
| 实例密钥文件 | `<ROOMUSIC_DATA_DIR>/steward/instance.key`，32 字节随机数；目录 0700，文件 0600；先写临时文件再改名 |
| 生成时机 | 第一次加密（`Seal`）时发现文件不存在即生成；此后进程内复用。解密（`Open`）不创建文件，文件不存在时返回 `ErrCannotOpen`。文件存在但长度不是 32 字节时加解密失败 |
| 算法 | AES-256-GCM |
| 密文格式 | 1 字节版本（`1`）+ 12 字节随机数 + 密文与认证标签；存 `steward_user_settings.key_ciphertext` |
| 绑定 | 附加数据 = 用户 ID 与用途（各带 8 字节大端长度前缀）；模型密钥的用途是 `steward.model`。换用户、换用途、改动密文都解不开 |
| 解不开时 | 统一返回 `secret.ErrCannotOpen`；设置里 `key_needs_reentry: true`，新建会话、发消息、沿用已存密钥的探测返回 `409 steward_not_configured`；提交新密钥或 `key: null` 即可恢复 |
| 使用 | 每次发消息或探测时解密，只放进本次请求的认证头；保存新密钥时解密旧密钥用于比较是否变化。适配器的错误信息里出现密钥（原文或其 JSON 转义形式）时替换为“[已隐藏]”，形如认证头的片段替换为“[请求头已隐藏]” |
