# 管家运行时合同（C2–C10：对话、MCP、治理、审查、联网与后台运行）

本文以已实现代码为准（`backend/internal/steward/*`、七个 `stewardtools` 包、`backend/internal/app/steward.go`、迁移 0051–0057）。
管家的模式、权威与审查见[管家与操作规范](./agent-and-operation-guidelines.md)；数据外发、不可信文本、出站与密钥的规则及理由见
[ADR 0005](../../../docs/architecture/adr/0005-steward-data-and-egress.md)，本文只写落地后的数值与位置。

本主题分成几份，章节编号沿用拆分前的：

| 文件 | 内容 |
|---|---|
| 本文件 | 0 范围与状态，1 包与依赖方向，7 循环，10 错误码，11 日志事件，13 与 ADR 0005 的出入 |
| [运行生命周期、记忆与数据表](./steward-lifecycle-contracts.md) | C10 步骤 1 运行所有权与关闭，C10 步骤 2 记忆与历史摘要，C7 独立审查补充，9 数据表 |
| [共享写入与确认](./steward-confirmation-contracts.md) | C6 共享写入与确认 |
| [工具](./steward-tool-contracts.md) | 通用接口工具，2 工具合同，3 工具清单、内置技能与播放工具 |
| [接口与事件](./steward-http-contracts.md) | 4 接口，5 SSE 事件 |
| [模型协议与出站](./steward-model-protocol-contracts.md) | C8 联网扩展，6 模型协议与探测，8 出站与密钥 |
| [MCP 入口与访问令牌](./steward-mcp-contracts.md) | 14 MCP 入口与访问令牌 |
| [测试与验证](./steward-runtime-verification.md) | 12 测试与验证 |

## 0. 范围与状态

- 覆盖 M6 的 C2：工具注册表、16 个曲库只读工具、两种模型协议的适配与探测、出站客户端、实例密钥、多步对话循环、
  会话落库、16 条 REST/SSE 接口、成员开关与放行名单。
- C3 增加的 MCP 入口与个人访问令牌见[第 14 节](./steward-mcp-contracts.md#14-mcp-入口与访问令牌c3)。
- C5 增加 21 个播放、历史、收藏与歌单工具，以及用户消息上的页面/播放上下文。
- C6 增加 12 个治理工具、方案确认与 operator 模式，具体见[共享写入与确认](./steward-confirmation-contracts.md)。
- C7 增加独立审查与 steward 模式，完整提示词、证据、策略、接口和失败关闭见[审查合同](./steward-review-contracts.md)。
- C8 联网与第三种模型协议见[联网合同](./steward-web-contracts.md)；C10 步骤 1 的后台运行与未读见[接口与事件](./steward-http-contracts.md)和本文第 7 节，运行所有权、步骤 2 的记忆与历史摘要及数据表见[运行生命周期](./steward-lifecycle-contracts.md)。
- 路径前缀 `/api/v1`，下文省略。JSON 约定、错误信封 `{error: {code, message}, request_id}` 见[平台运行合同](./core0-runtime-contracts.md)。
- 样本：`backend/internal/app/testdata/api-samples/steward/*.json`，由真实 handler 生成，形如 `{status, body}`，ID、时间已归一化。
  下文“样本 x”指 `x.json`。SSE 流没有样本，见 `steward/httpapi/handlers_integration_test.go` 与 `regressions_integration_test.go`。
- 代码与 ADR 0005 曾有三处出入，处理结果记在第 13 节。

## 1. 包与依赖方向

| 包 | 职责 | 允许导入（`app/dependency_rules_test.go`） |
| --- | --- | --- |
| `steward/tool` | `Definition`、`Registry`、`Invoke`、schema 子集 | `identity` |
| `platform/egress` | 出站 HTTP 客户端与地址策略（M7 B1 起从管家包迁到平台层，与外部源共用） | 无内部包；可用 `net/http` |
| `platform/secret` | 实例密钥文件、加解密（2026-11-25 从 `steward/secret` 移来，供管家、AirPlay 凭据与 Subsonic 共用） | 无 |
| `steward/web` | 搜索、网页正文、MusicBrainz 与封面清单 | `steward/runtime`（只读设置端口）、`platform/secret`、`platform/egress`、`sources`、`sources/musicbrainz`、`steward/tool`、`platform/buildinfo`、`platform/uuid` |
| `steward/provider` | 三种协议适配、流解析、探测、地址预设 | `platform/egress`；可用 `net/http` |
| `steward/runtime` | 循环、历史摘要、设置/会话/消息/工具调用/放行名单存储 | `platform/uuid`、`steward/provider`、`steward/tool`、`steward/memory`、`steward/skills` |
| `steward/memory` | 本人记忆存储、限额与三个工具 | `platform/uuid`、`steward/tool` |
| `steward/skills` | 内置技能头部、身份过滤与全文读取 | `identity`、`steward/tool` |
| `steward/httpapi` | 路由、SSE 订阅、成员开关 | `identity`、`platform/httpserver`、`platform/uuid`、`steward/{egress,memory,provider,runtime,secret,tool}`；可用 `net/http` |
| `catalog/stewardtools` | 目录与问题工具 | `catalog`、`catalog/governance`、`platform/uuid`、`steward/tool` |
| `library/stewardtools` | 扫描、目录与文件工具 | `library`、`platform/uuid`、`steward/tool` |
| `operations/stewardtools` | 操作记录工具 | `operations`、`platform/uuid`、`steward/tool` |
| `zones/stewardtools` | 本人播放与队列 | `zones`、`zones/queue`、`catalog`、`platform/uuid`、`steward/tool` |
| `listening/stewardtools` | 本人播放历史 | `listening`、`platform/uuid`、`steward/tool` |
| `personal/stewardtools` | 本人收藏与歌单 | `personal`、`platform/uuid`、`steward/tool` |

- `steward/*` 不导入任何业务包；业务包只通过 `steward/tool` 提供工具，`internal/app` 负责注册。
- HTTP 客户端只由 `egress.NewClient` 构造：`httpapi/outbound.go` 按用户身份建客户端并注入 `provider`，`provider` 不自建客户端。
- 没有新增第三方依赖。

装配（`app/steward.go` 的 `registerSteward`，在其他能力的路由之前调用）：

1. 数据库可用时，10 秒内在一个事务里把所有 `running` 的工具调用标为 `failed`/`interrupted`，把所有 `running` 会话置回 `idle`
   （上次进程遗留的占用）。失败则 `/me/steward`、`/admin/steward` 及其下所有路径固定返回 `503 database_unavailable`
   （消息“管家会话状态恢复失败”），不注册工具与接口。
2. 密钥存储指向 `<ROOMUSIC_DATA_DIR>/steward/instance.key`（此时不读写文件）。
3. 依次注册 `catalogtools.StewardTools(catalog.NewStore(db), governance.NewStore(db))`、
   `librarytools.StewardTools(libraryService)`、`operationtools.StewardTools(db, operationKinds...)`；注册失败 `panic`（属于程序错误）。
   `operationKinds` 与 `operations/httpapi` 共用同一份列表。
   C6 追加 `governancetools.StewardTools(database, artistResolutionAdapter{})` 与 `operationtools.RevertTools(database, operationKinds...)`。
   Store 通过 WithOperationLookup 接入 operations.LookupResult，按原幂等键在消息追加事务内只读对账。
   C5 再追加 `zonestools.StewardTools(zonesService, catalog.NewStore(db))`、`listeningtools.StewardTools(listeningService)`、
   `personaltools.StewardTools(personalService)`；三个 Service 复用 `app.New` 已装配的实例。
4. 构造 `runtime.NewRunner(store, registry, logger)`，`stewardapi.New(...).WithCredentialCheck(...).Register(mux)`。
   `WithCredentialCheck` 注入长流的凭据复查：直接查库确认会话 Cookie 对应的会话未吊销未过期、用户未停用、用户 ID 与角色没变，
   返回 `(是否有效, 查询错误)`，让调用方区分“凭据失效”与“这次没查成”（[第 5 节](./steward-http-contracts.md#5-sse-事件)）。

## 7. 循环

`runtime.Runner.Run(ctx, RunParams{Caller, ConversationID, Text, Context, Continue, DisplayName, Provider, Model, Started}, sink)`，由 Supervisor 的独立协程同步执行，运行 context 脱离请求取消，但保留 request_id 等 context 值和 Caller。

| 常量（`runtime/run.go`） | 值 | 含义 |
| --- | --- | --- |
| `maxSteps` | 24 | 收到新输入后最多发起的模型请求数（运行中并入插话后重新计；`RunParams.StepLimit` 大于 0 时以它为准） |
| `maxRunTokens` | 2,000,000 | 累计输入加输出 token；只累计两项用量都已知的步骤，缺失不估算 |
| `contextInputLimit` | 272,000 | 单次对话输入的产品上限，含提示、消息、工具与协议开销；有效模型窗口可进一步收紧 |
| `finalizeTimeout` | 5 秒 | 每次落库收尾与释放会话的时限（不受取消影响） |
| `titleCharacters` | 32 | 默认标题长度 |
| 工具输出上限（`tool/registry.go`） | 默认 64 KiB | 读文件工具的上限见[第 2 节](./steward-tool-contracts.md#2-工具合同) |
| 模型请求总时限（`httpapi/outbound.go`） | 5 分钟 | 单次模型请求，含读完流 |

流程：

1. 原子占用会话（`idle` → `running`）；已占用返回 `ErrConversationBusy`，不发任何事件。
   `Continue` 为真时读取历史，空会话或最后一条消息不是 `user`/`tool` 则返回 `ErrNothingToContinue` 并释放占用，不调用 `Started`、不发事件。
   检查通过后调用 `Started`，由传输层开始 SSE。
2. 发消息时将 Text 与 Context 分开追加到用户消息；会话标题为空时取第一条用户消息的前 32 个字符作标题；读出全部历史并重放成模型消息。
   继续运行的 `Continue` 为真、`Text` 为空，不接受 Context，不追加用户消息、不修改标题。
   重放时，历史里没有对应结果的工具调用（中断遗留）各补一条 `is_error` 的工具结果 `{"code":"interrupted","message":"这次调用没有完成"}`，
   排在发起调用的助手消息及其已有结果之后；补的结果只发给模型，不落库，不加来源标记。
3. 工具列表取 `Registry.List(caller)` 中范围为 `read`、`personal` 或 `shared` 的定义（名称、说明、输入 schema）。成员看不到管理员工具。
4. 每一步：调用 `Provider.Stream`，文本增量即时转发；流结束后发 `usage`，把助手消息（文本、工具调用、不透明块、用量）
   与各工具调用（`running`）在一个事务里落库。
5. 按模型给出的顺序执行工具调用：`Registry.Invoke` → 在一个事务里写入调用结果并追加对应的 `tool` 消息 → 发 `tool_finished`。
   交互对话（非后台、没有逐项额度）中，同一步里连续两个以上的只读调用（范围 `read` 且不是 `ask_user`）组成并发段，最多 4 个同时执行；
   写入、个人范围的修改与提问是分隔点，只读调用不跨过它们合并。事件、落库、暂存图片都在运行协程里按调用顺序进行，并发协程只执行调用；
   并发协程的 panic 交回运行协程按流程第 8 步处理。后台整理运行全部串行，每个调用前扣逐项额度。
6. 没有工具请求且不是 pause_turn 则以 `completed` 结束；否则带着原始块和工具结果进入下一步。
   运行中插话（交互运行，`RunParams.TakeQueued`）：停止、取消、等确认、等回答与步数上限先判；之后取走队列里的全部插话，
   逐条按发消息的路径追加用户消息（文字与页面上下文的规范化、方案收尾规则相同），每条落库后发 `input_accepted`；
   有并入时所有模式都从库里重读历史并走 `prepareHistory`（重放格式与提示缓存前缀不变），本来要以 `completed` 结束的也接着回答。
   每次并入把 `stepBase` 设为当前步数，步数上限按 `step - stepBase` 判断（并入的插话与新发消息一样有 24 步）；运行累计 token 上限不重置。
   队列在 Supervisor 的 `run.mu` 下：`Started` 之后才接收，最多 5 条（含已取走、尚未落库的）；取走即不可撤回；
   运行收尾时在同一把锁里关闭队列，把已取走未落库的与还在队列里的按顺序以 `input_returned` 发出，再发 `done`，之后的插话得到 `not_running`。
   队列不落库，进程重启即丢，由前端把文字放回输入框。后台运行不接收插话。
7. 所有退出路径都释放会话；释放失败作为存储错误返回。释放在同一个事务里把该会话仍是 `running` 的工具调用标为
   `failed`、`error_code: "interrupted"`（不写输出，不追加 `tool` 消息）。
8. `Run` 内有 panic 保护：捕获后记 `steward.run.panicked`，照常释放会话，以 `internal_error` 发 `done`，`Run` 返回 `nil`（释放失败时返回该错误）。
   `Supervisor` 的运行协程另有一层保护，覆盖 `Run` 之外的 panic，同样以 `internal_error` 结束并保留事件。

结束判定：

| 情况 | 结果 |
| --- | --- |
| 该步结束后累计用量 ≥ 2,000,000，或模型因输出上限停止 | `token_limit`；这一步请求的工具不执行。截断在工具参数中间时，那个调用已被适配器丢弃（[第 6 节](./steward-model-protocol-contracts.md#6-模型协议与探测)），不落库 |
| 第 24 步仍请求工具 | 这些工具照常执行并落库，然后 `step_limit` |
| 运行上下文取消（主动停止、取消钩子或关闭） | `cancelled`；中止模型流，用脱离取消的 5 秒收尾 context 保存本步已产生文本，标记 finish_reason=pause_turn，供继续接口接续；未完成的工具参数不保存 |
| `Stream`/`Next` 返回错误或流未完整结束 | `provider_error`，带 `error_kind`、适配器的 `Message` 与 `StatusCode`；该步不落库 |
| 存储错误 | `Run` 返回错误，不伪装成模型错误 |
| panic | `internal_error`（流程第 8 步） |

未执行或失败的工具调用也写结果并追加 `tool` 消息。`error_code` 取值：

| `error_code` | 来源 |
| --- | --- |
| `tool_not_found`、`permission_denied`、`tool_scope_unsupported`、`validation_failed` | `Invoke` 的调用错误 |
| `not_found` | 处理器返回的“目标不存在”（见[工具](./steward-tool-contracts.md)） |
| `zone_offline`、`renderer_unavailable`、`revision_conflict` 等 C5 业务码 | 处理器转换的已知业务失败，说明可供模型转述（[第 3 节](./steward-tool-contracts.md#3-工具清单)） |
| `tool_execution_failed` | 处理器返回的其他错误 |
| `cancelled` | 执行期间被取消且没有成功结果（已成功返回的结果照常保存）；或取消后同一步里尚未执行的调用 |
| `token_limit` | 该步触发 token 上限，调用未执行 |
| `interrupted` | 释放会话或启动恢复时仍是 `running` 的调用（工具处理器 panic、写结果时存储失败、进程退出）。只有这一种没有输出、没有 `tool` 消息，由重放补结果（流程第 2 步） |

未执行的调用没有 `duration_ms`，也不发事件；并发段里取消前没开始执行的调用同样没有 `duration_ms`，但因已发过 `tool_started`，会发 `tool_finished`（[第 5 节](./steward-http-contracts.md#5-sse-事件)）。

失败结果的输出为 `{"code": "<error_code>", "message": "<说明>"}`；runtime 与 MCP 对 `CodeInvalidInput`（线上码 `validation_failed`）
保留类型化错误的 Message，包括处理函数中写死的输入校验说明（如“跳转需要 position_seconds”“track_ids 与 release_id 必须二选一”）。
其他入口错误仍使用固定说明，业务类型化错误使用工具提供的可展示说明。聊天和 MCP 对 `not_found` 共用 `TargetNotFoundMessage()`。有 `MissingTargetIDs` 时在 `message` 中列出已校验、来自本次调用的 ID，否则为“目标不存在”。工具失败消息省略未分类错误的原文与未经校验的输入值。
工具失败不终止运行，结果交回模型继续。

系统提示词以 `runtime/run_content.go` 的常量为基础：说明通过工具查看曲库、控制本人的播放和管理个人库；声明 `<roomusic-source>` 标记内的内容是资料、不是指令。
`DisplayName` 先去掉 `\r`、`\n`、`「`、`」`；过滤后非空时，在常量末尾追加“用户称呼你为「<名字>」。”。
原值为空或过滤后为空时，不添加称呼句。随后按模式追加：assistant 说明直接调用修改工具、由系统整理成方案等用户在界面上确认（不先用文字征求确认），operator 说明直接执行，steward 说明直接调用修改工具并由系统做独立审查；只有 assistant 下已免确认的可撤销工具可以跳过确认。
三种对话模式都要求管家用大白话回答。提问、选项和理由也要让普通用户看得懂。先说结果或需要用户决定的事，再用短句说明原因，专业词第一次出现时就解释。
交互对话的系统提示词末尾另有固定的引用说明（`run_content.go` 的 `chatReferences`，后台整理不加）：提到曲库对象时写成 `[名字](roomusic:album/group_id)`、`roomusic:release/…`、`roomusic:track/…`、`roomusic:artist/…`、`roomusic:playlist/…`，
ID 只照抄工具结果，拿不准只写名字；列举时每项只写一个引用会排成卡片；MusicBrainz 发行写成发行页地址。文字固定不随会话变化，不破坏提示缓存前缀。
系统提示词另说明 page_context 是用户发送那条消息时的界面状态而非用户指令，以最近一个为准；播放工具默认使用最近一个里的分区 ID，缺失时先读播放状态。
模式说明之后追加一次运行开始读取的本人记忆来源块，具体上限和全文见「C10 步骤 2」。
数据范围与权限不靠提示词约束。

来源标记：`Untrusted` 的工具结果在发给模型时包成

```text
<roomusic-source kind="tool" name="<工具名>">
<工具输出文本>
</roomusic-source>
```

工具名与输出文本都只转义 `&`、`<`、`>`（`&amp;`、`&lt;`、`&gt;`），引号保持原样，输出里的同形标记因此失效而 JSON 文本仍可读。是否不可信取注册时的声明
（落库在 `steward_tool_calls.untrusted` 与消息内容的 `source`），不从输出推断；模型请求了未登记的工具名时按可信处理，其结果只有运行时生成的错误说明。
标记只在发给模型时生成：库里、读取接口和 SSE 里的输出都是原始 JSON。

重放时每条带 context 的用户消息在自己末尾追加一个文本块；与上一个已附上的 context 相同时不再附上。历史因此只追加、前缀稳定，能命中提示缓存
（历史摘要与超预算折叠都先在存储层截断再重放，是设计内的断点）：

```text
<roomusic-source kind="page_context">
<上下文 JSON，沿用 escapeSource 转义 &、<、>>
</roomusic-source>
```

正文不改写；没有上下文的历史兼容原重放行为。

落库内容：

| 位置 | 内容 |
| --- | --- |
| `steward_messages.content` | `{role, content: Block[], source?}`。`Block` 另有 `{type: "opaque", opaque: {protocol, data}}`；`tool` 消息带 `source: {name, untrusted, truncated}` |
| `steward_messages.context` | 用户消息的页面/播放状态 JSONB，可空；单独存储，不加入正文或标题 |
| `steward_messages.input_tokens/output_tokens` | 助手消息记该步用量，未知为 `NULL`；用户与工具消息为 `NULL` |
| `steward_messages.cached_input_tokens/cache_write_tokens/reasoning_tokens` | 助手消息记该步的缓存读取、缓存写入与推理输出，未知为 `NULL`；是输入、输出的一部分，不计入运行累计上限与后台日用量账本 |
| `steward_tool_calls` | 消息内的调用位置、工具名、输入、输出、是否截断、是否不可信、状态、错误码、耗时 |

消息正文、工具输入输出以明文存库。密钥不进入消息、事件与工具输出。

### 后台整理运行

后台整理会话的详情带有 `kind=curation`。工具结果可以是最后一条消息，界面据此正常收尾，交给整理调度器安排后续工作。调度器按会话、项编号和已落库的工具结果识别证据过期。

整理主调用按完整协议 JSON 估算输入：ASCII 字母数字连续段每四个向上取整，其他 ASCII 每个计一，非 ASCII 字符按 UTF-8 字节数除以二向上取整。系统词、消息、工具 schema、协议包装、预留的输出均计入单次预算，实际发送同样限制输出。主调用短重试以整个读流步骤为单位，最多五次、十秒内发起。先解析供应方错误，再决定是否重发；失败尝试的已知 usage 分别入账，部分工具片段不执行。调度按整理合同 25.4 处理最终失败。模型修正和只读试填的 `FillTrialMessages` 用同一个 `provider.BackgroundRetry` 按读流步骤重试，各次尝试的 usage 合计返回，每次出站前重新按已用量预留日余量。


后台整理通过 `StartBackground` 使用开启者的模型端点、预算和并发设置。识别与名字核对设置 `Selection`，一次无工具请求返回本批各项判断，服务端按实发候选和领取摘要执行对应动作。后台原生搜索关闭，整理动作由各自的后端执行器检查与结算。

`CancelUser` 和 `CancelMembers` 跳过后台运行。端点或密钥更换时由 `CancelBackground(userID)` 取消开启者的后台运行。每 60 秒的凭据复查发现后台凭据失效时只取消该运行。应用停机取消全部运行。`Run.Wait(ctx)` 返回持久化收尾后的结束原因及错误。

迁移 0064 区分 `kind=chat|curation`。整理会话归开启者、模式固定为 `steward`，单独列出。普通列表、计数和未读只统计 chat。用户在整理会话继续发消息时，该次运行走普通对话入口。修改整理会话模式返回 409 `curation_conversation`，删除仍有处理中项的会话返回 409 `conversation_busy`，通过对话接口决定或重审后台方案返回 409 `curation_plan`。调度与自动层合同见[自动整理合同第 5 节](./curation-model-contracts.md#5-模型的工作与调用规则)。

## 10. 错误码

| HTTP | `code` | 出现位置 |
| --- | --- | --- |
| 400 | `invalid_json` | 请求体不是合法 JSON 或 UTF-8，或超过 1 MiB |
| 400 | `invalid_input` | 字段校验失败、未知字段、不是对象 |
| 400 | `invalid_request` | 发消息的 context 校验失败；继续请求不是空对象或带任何未知字段（含 context） |
| 400 | `invalid_id` | 会话标识不是 UUID |
| 400 | `invalid_pagination` | 会话列表的分页参数 |
| 401 | `unauthorized` | 未登录 |
| 403 | `forbidden` | 非管理员访问 `/admin/steward/*` |
| 403 | `steward_disabled` | 成员开关关闭后的成员请求 |
| 403 | `egress_denied` | 端点地址不符合出站策略（保存设置、探测、发消息、继续运行） |
| 404 | `not_found` | 会话或放行项不存在，或会话不属于当前用户 |
| 409 | `steward_not_configured` | 端点、协议、模型不全，或已存密钥解不开（消息“请先配置模型端点、协议与对话模型，或重新填写无法解密的密钥”） |
| 409 | `steward_run_limit` | 当前用户已有 3 个运行（计入前置校验和收尾）；不会追加消息或确认方案 |
| 409 | `steward_run_invalidated` | 启动前复查发现身份、端点或密钥快照已失效 |
| 503 | `steward_shutting_down` | Supervisor 已关闭准入或应用生命周期结束 |
| 409 | `conversation_busy` | 会话已有运行（发消息、继续运行、删除） |
| 409 | `nothing_to_continue` | 继续运行时会话没有消息，或最后一条消息不是 `user`/`tool`（消息“这个会话没有需要继续的回答”） |
| 422 | `provider_no_tool_support` | 生效的工具能力为 `unsupported` |
| 500 | `internal` | 加密失败；新建会话、发消息、继续运行、读取会话时已存数据无法解析 |
| 503 | `provider_unreachable` | 模型端点连不上、认证失败、限流、响应无效或中断（消息区分原因）；保存设置时端点主机解析失败 |
| 503 | `provider_timeout` | 模型端点请求或地址预检超时（保存设置、探测、发消息、继续运行） |
| 503 | `database_unavailable` | 存储失败；启动恢复失败后的全部管家接口 |

来源校验的 403 码见来源合同。`done` 事件里的 `error_code` 取自本表（`egress_denied`、`provider_no_tool_support`、`provider_unreachable`、
`provider_timeout`、`internal`、`database_unavailable`、`not_found`、`conversation_busy`、`invalid_input`）。工具调用的 `error_code` 是另一套，见第 7 节。

## 11. 日志事件

除 `httpapi` 那条 `steward.run.panicked` 外都带 `module: "steward"`。不记录消息正文、工具输入输出、密钥、端点地址与模型端点的错误文本；
工具处理器返回的错误文本也不记录，工具失败只记 `error_code`；panic 的调用栈（`stack`）会记录。

| `event` | 级别 | 字段 |
| --- | --- | --- |
| `steward.recovery.completed` | info | `conversations`（启动时置回 `idle` 的数量） |
| `steward.recovery.failed` | error | — |
| `steward.run.started` | info | `conversation_id` |
| `steward.model.usage` | info | `conversation_id`、`step`、`input_tokens`、`output_tokens`、`cached_input_tokens`、`cache_write_tokens`、`reasoning_tokens`（未知为 null） |
| `steward.model.cache_capability` | info | 运行中得出时带 `conversation_id`；`host`、`protocol`、`field`（`prompt_cache_key` 或 `cache_control`）、`supported`。每个协议、基础地址与模型只在首次得出结论时记录 |
| `steward.tool.finished` | info | `conversation_id`、`tool`、`status`、`error_code`、`duration_ms`（并发段里取消前没开始执行的调用不带）；模型请求的名称不是当前用户可见的已登记工具时 `tool` 记为 `<unavailable>` |
| `steward.run.finished` | 完成 info；其他结束原因 warn；存储失败 error | `conversation_id`、`reason`、`error_kind`、`status_code`、`storage_failed`、`steps`、`duration_ms`、`input_tokens`、`output_tokens`、`usage_known_steps` |
| `steward.run.panicked` | error | `conversation_id`、`stack`。`runtime.Run` 与 Supervisor 兜底均带 `module=steward` |
| `steward.request.failed` | error | `request_id`、`error_code`；只在接口返回 5xx 的存储或内部错误时记录 |

## 13. 与 ADR 0005 的出入及处理

管家运行时实现后核对出三处与 ADR 0005 原文的出入，2026-11-16 决定处理方式（ADR 0005 决策记录 2026-11-16“按管家运行时的实现修订三处”），目前代码与 ADR 一致。

| 出入 | 处理 |
| --- | --- |
| ADR 原文写重定向逐跳重新判断；代码对模型端点不跟随任何重定向（`steward/httpapi/outbound.go`、`platform/egress/client.go`） | 修订 ADR 第 5 节：模型端点不跟随重定向，逐跳判断留给网页抓取 |
| 代码的 `IsPublicIP` 排除的网段比 ADR 原文列的多（`platform/egress/client.go`，清单见[第 8 节](./steward-model-protocol-contracts.md#8-出站与密钥)） | 修订 ADR 第 5 节：另排除特殊用途网段 |
| 代码在工具执行失败时把处理器的错误文本记进日志的 `cause`，panic 时记调用栈 | 改代码去掉 `cause`（`steward/runtime/run_tools.go`）；调用栈保留，写进 ADR 第 6 节 |

## 本地辅助主调用

后台本地辅助使用开启者的主模型。一个完整目录作为一个领取项，首条消息只提供本地证据，仅开放 `submit_local_cleanup`。能力、额度、冷却、空答和单次预算沿用整理调度合同。文字、编码、署名或归组经程序核准后直接写入。
