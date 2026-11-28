# 设计：管家通用接口工具（方案 F）

## 接口清单

- **位置**：新包放在 `steward` 之下，或由 `app` 注入（遵守依赖方向门禁）。
- **内容**：一张 Go 表 `[]Endpoint`，每行包括：
  - `Tool`：工具名，例如 `resolve_conflict`。
  - `Method`、`Pattern`、`Summary`（中文用途）、`Page`（界面叫法）。
  - `Input`：JSON schema，用 `tool.Definition` 支持的子集；路径参数、查询参数、请求体都由它描述。
  - `Write`、`Revertible`、`Sensitive`。
  - `UserFields`：由用户在方案卡上填写的字段。
  - `Redact`：响应里要打码的 JSON 路径。
  - `ModelSafe`：输出能否发给模型。
  - `Preview`：可选，写接口的预览函数。没有时，方案卡用 `Summary` 加参数（`UserFields` 显示为待填写）作为变化列表。
- **页面**：`Page` 用界面上的叫法，例如元数据、外部匹配、待认领、重复艺人、曲库设置、操作记录、成员、备份、网络、局域网设备、第三方客户端、Agent 设置。

### 覆盖测试

1. 在 `app` 组装路由处（`backend/internal/app/app.go:269`），把交给各包 `Register` 的 `*http.ServeMux` 换成包装后的 mux，不改各包的签名。
   - 如果各包需要具体类型，就在组装完成后从 mux 读出已注册的模式：用测试里的已知模式表配合 `mux.Handler` 探测，或者给 app 层加一个记录表。具体做法在实施时选，原则是不改 20 个包的签名。
2. 测试断言：每个模式要么在清单里，要么在排除表里，并且清单里没有已经不存在的模式。
   - 不尝试自动判断哪些接口需要管理员。
   - 排除表逐条写原因：登录登出、音频流、文件上传下载、本人改密（`identity/httpapi/passwords.go:28`）、方案确认与审查、令牌创建、MCP 入口、Subsonic 接口等。

## 接口工具

- 每行生成一个 `tool.Definition`，`Deferred: true`。
  - `Scope`：读接口为 personal，写接口为 shared。
  - `ReadOnly`、`Revertible` 取自清单。
  - `Sensitive` 是新增字段。
- `Handler` 统一走进程内调用，见下一节。
- `ListContext` 列出的工具照旧包含延迟工具，供 `s.definitions` 查表。`modelTools` 过滤掉延迟工具（`runtime/run.go:336-342`），所以每次请求发给模型的列表不含它们。

### 解包

- 在 `runtime/run.go:415` 组装 `inputCalls` 之前，遇到 `call_api{tool, input}` 时：
  - 校验 `tool` 存在且是延迟工具；
  - 把这次调用的 `Name` 和 `Arguments` 换成真实值。
- 换完之后，持久化、方案卡、免确认、审查、撤销和前端显示都按真实工具名处理，不需要特例。
- 解包失败（工具不存在、不是延迟工具）时，以 `call_api` 的名义返回错误结果。

### `find_api`

- 只读 personal 工具，参数为 `{query?, page?}`。
- 对清单的工具名、用途、页面、参数说明做关键词匹配。
- 返回最多 20 条，每条包括 `{tool, summary, page, write, revertible, sensitive, input_schema, user_fields}`。

## 进程内调用

- **身份**：
  - `Guard` 加一个进程内身份入口，例如把 `identity.User` 放进 context。`Authenticate` 先查 context，没有再读 Cookie，网页请求的行为不变。
  - 直接读 Cookie 的两个 handler（`identity/httpapi/passwords.go:28-29`、`subsonic/httpapi/settings.go:95-96`）列入排除表，不改。
- **请求**：按 schema 把入参拆成路径、查询和 JSON 体，构造 `http.Request`，交给同一个 mux，用 `httptest.ResponseRecorder` 接收响应。
- **Origin/CSRF**：只对带进程内身份的请求放行。外部请求的检查不变，并有测试覆盖。
- **请求头**：
  - `Idempotency-Key` 取方案项现有的 `idempotency_key`（`plan_store.go:44`）。
  - `X-Request-ID` 沿用当次运行的值。
- **限制**：
  - 请求体上限 64 KiB。
  - 响应超过工具输出上限时，按现有截断规则处理。
  - 非 2xx 转成工具错误，把响应的 `error` 和 `message` 原样带给模型。
- **结果**：
  - 先按 `Redact` 打码，再写入结果和返回给模型。
  - `ModelSafe=false` 的接口不登记为读工具，需要时另写过滤后的专用读工具。
- **日志**：补上工具名、清单项、请求 ID。

## 写入与确认

- shared 工具本来就走方案卡（`run_tools.go:40`）。
- 免确认：沿用现有规则，必须可撤销并且在名单里（`plan_store.go:208-214`），但 `Sensitive` 的工具不能加入名单，在 `DecidePlan` 时拒绝。
- operator 模式：`sharedDirect`（`run.go:753-758`）遇到 `Sensitive` 返回 false，改为出方案卡。
- 审查：`reviewPolicy`（`review.go:177`）遇到 `Sensitive` 一律转人工确认，理由是“敏感操作需要你本人确认”。非敏感的接口工具没有审查证据登记时，按现有逻辑转人工（`run_review.go:92`）。以后要让审查模型批准常见的接口工具，再给它们补证据，本任务不做。
- MCP：`allowsDefinition` 排除 `Sensitive` 和 `Deferred` 的工具，`find_api` 与 `call_api` 也不经 MCP 开放（`mcp/server.go:34-40`）。
- 撤销：`Revertible` 的接口如果返回 `operation_id`，沿用现有的撤销显示。

## 用户填写的字段

1. **模型侧**：模型的入参里这些字段必须为空或不出现，否则这次调用被拒。`find_api` 的返回里写明这些字段由用户填写。
2. **方案卡**：`PlanItem` 的预览带上 `user_fields: [{name, label, secret: bool}]`。前端为这些字段显示输入框，`secret` 为真时用密码框。
3. **确认请求**：`PlanDecision`（`runtime/plans.go:59-63`）加 `UserValues map[itemID]map[field]string`，带 `json:"user_values"`，只从确认接口读入。
   - `DecidePlan` 检查每个被接受的项都填了必填字段。
   - 这些值不写进数据库，也不写进事件。
4. **执行**：同一次请求里执行待处理项（`run.go:203`）时，把内存里的值并进入参，再调用 handler。执行完后丢弃，结果里不回显。
5. **值丢失**：如果确认后进程重启、值不在了，执行时发现缺少必填字段，该项按失败处理，提示“填写的值已失效，请重新发起”。

## 和专用工具一致

以下接口在清单里带上与对应专用工具相同的前置检查，或者直接标为不登记并改用专用工具，二者选其一，实施时逐条定：
- 备份删除，对应备份保留规则（`backup/stewardtools/tools.go:74,93`）；
- 成员操作，对应不能对自己操作的规则（`identity/stewardtools/tools.go:66,92`）。

## 后台

- `find_api`、`call_api` 和接口工具只注册进对话注册表，不进 `backgroundRegistry`（`app/steward.go:171-176`）。
- 修 `submit_artist_media` 的注册（`app/curation_model.go`）。

## 前端

- **工具标签**：`tool-labels.ts` 对未知的接口工具名改用后端下发的 `summary`。方案项和步骤事件里已经带有工具名，需要时加 `label` 字段。
- **方案卡**：
  - 敏感项标“需要你本人确认”；
  - `user_fields` 渲染成输入框，未填完时不能提交确认；
  - 值只放在组件 state 里，不进草稿，也不进 localStorage。
- **工具过程**：显示成“调用：<用途>”。

## 风险

- **模型拼错参数**：先用 schema 校验并返回字段级错误；接口自身的报错原样返回。
- **清单维护成本**：覆盖测试会强制每个新路由选择登记或排除。
- **不要误伤流程字段**：打码按清单逐个声明。合并、认领、重复艺人、插件安装都要有端到端用例。
