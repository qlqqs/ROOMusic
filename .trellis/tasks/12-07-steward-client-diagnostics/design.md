# 设计：管家前端诊断

## 1. 总体

```
浏览器（每个标签页）                                  后端                                   管家
  采集层（全局拦截）──批量上传──> POST client-events ──> client_diagnostic_* 表 ──query_database──> 模型
  探测执行器 <──推送通道 diagnostics.probe── 探测中转 <──probe_client_page── 模型
             ──POST probes/{id}/result──>  中转 ──结果（含截图）──>
```

- 查询被动记录：不做专门工具，表进应用 schema，由只读诊断的启动授权自动开放给 `query_database`。管家技能 `diagnostics.md` 写明表结构和常用查询。
- 现场探测：新增两个管理员只读工具，`list_client_pages` 和 `probe_client_page`。
- 现有 `POST /api/v1/diagnostics/client-errors` 和 `frontend/src/features/system/client-errors.ts` 由新机制取代，见 §8。

## 2. 前端采集层（`frontend/src/shared/diagnostics/`）

在入口挂一次，登录前也运行。所有采集写进同一个内存环（2000 条），按页面 ID 归属。页面 ID 是每个标签页加载时生成的随机值。

| 来源 | 做法 | 记录内容 |
| --- | --- | --- |
| 接口与其他请求 | 全局包装 `window.fetch` 和 `XMLHttpRequest`，不在各功能里埋点，失败只按状态码判断（网络错误、4xx、5xx）；状态码正常但内容不能用（非 JSON、信封或解码失败）只有请求层知道，由 `apiRequest` 记一条 `invalid_response`，带原因、字段路径与响应体开头 | 方法、路径（查询串经屏蔽）、状态码、耗时、请求与响应大小、`X-Request-ID`。失败时（网络错误、非 2xx、非 JSON、解码失败）另记全部响应头（Set-Cookie 除外）、响应体前 64 KiB、请求体前 16 KiB（键名屏蔽）、解码失败的字段路径与原因 |
| 成功请求聚合 | 同一方法、路由、状态码的成功请求在 60 秒窗口内合并成一条 | 次数、最短、最长、平均耗时；轮询不会刷屏 |
| 流式连接 | 包装层识别 `text/event-stream` 与管家运行流 | 打开、断开（原因）、重连次数 |
| JS 错误 | `error`、`unhandledrejection`，React 根的 `onCaughtError`/`onUncaughtError` | 类名、消息、完整调用栈、组件栈 |
| 控制台 | 包装 `console.error`/`warn` | 参数序列化后的文本（每条 4 KiB） |
| 资源加载 | `document` 捕获阶段的 `error` 事件，加上 `PerformanceObserver('resource')` | 脚本分块、样式、图片、字体的地址、类型、失败或耗时异常 |
| 音频 | `document` 捕获阶段的媒体事件 | `error`（MediaError 码与消息）、`stalled`、`waiting`、播放地址（经屏蔽）、`readyState`、`networkState` |
| 操作轨迹 | 路由订阅，`click` 捕获阶段取最近的按钮或链接的读屏名，提示组件与错误提示组件上报 | 路由模板与实际路径、按钮名、用户看到的提示与报错文字 |
| 环境 | 启动时、变化时（在线状态、可见性、窗口尺寸、语言）记一条 | 前端构建号与后端是否一致、浏览器、平台、屏幕、视口、设备像素比、语言、时区、`isSecureContext`、`location.origin`、Service Worker、存储用量与配额、`navigator.connection` |

前端构建号：取页面入口脚本的文件名（Vite 产物带内容哈希，如 `index-abc123.js`，由页面里 `script[type=module][src]` 的地址得到）。后端启动时从内嵌的 `web/dist/index.html` 解析出入口脚本文件名，在每个 `/api/` 响应上加头 `X-RooMusic-Frontend`。前端比较两者，不一致说明标签页还停在升级前的旧页面。所有用户都能拿到，不依赖只给管理员的版本接口。访问地址是否被信任由后端判断：上传时按现有 Origin 信任规则记 `origin_trusted`。

上传：
- 每 15 秒、页面隐藏、`pagehide` 时，把环里未上传的部分用 `fetch keepalive` 发到 `POST /api/v1/diagnostics/client-events`。
- 未登录时只缓存在 `sessionStorage`（至多 500 条）；登录后连同原时间戳一起上传。不开放匿名上传入口。
- 上传请求本身不记录，避免循环。

## 3. 屏蔽

每条规则在一处定义；凭据键名规则要在浏览器和服务器各执行一次，前后端各一份，两边注释互指，改动时一起改。

| 规则 | 唯一定义处 | 作用点 |
| --- | --- | --- |
| 凭据样式的键名与查询参数（`password`、`token`、`secret`、`cookie`、`api_key`、`^key$`、`^pin$`、`^code$` 等）的值换成 `[redacted]`；网址去掉用户名与密码；不记 `Authorization`、`Cookie`、`Set-Cookie` | 前端 `shared/diagnostics/redact.ts` 的 `SECRET_KEY`，后端 `clientevents/redact.go` 的 `clientCredentialKey` 与之相同（不用诊断包按子串匹配 `key` 的 `CredentialKey`，免得抹掉 `sort_key` 等普通字段） | 上传前的所有记录、现场检查结果；后端入库前与收到检查结果后再执行一遍 |
| 通用凭据文本（`diagnostics.RedactCredentials`） | 后端诊断包 | 入库前与现场检查结果回传后对所有字符串再过一遍 |
| 管家对话与记忆接口（`/api/v1/me/steward/conversations…`、`/api/v1/me/steward/memories…`）的请求体与响应体不入库；现场检查的 `fetch` 拒绝这些路径 | 后端 `clientevents/privacy.go` 的 `privatePrefixes` | 入库时去掉匹配路径的 `request_body`、`response_body`；检查结果里 `fetch` 的 `path` 或 `final_url` 命中时去掉 `body`；下发探测前校验 |
| 页面上的私人元素：管家对话正文、输入框、会话标题与切换菜单、记忆正文与编辑框展开 `PRIVATE_PROPS`（`data-diagnostics-private`） | 属性与选择器定义在 `shared/diagnostics/redact.ts`，各元素所在组件标注 | 页面文字写成 `[private]`；截图盖灰块；操作轨迹与提示文字里写成 `[private]` |
| 查询缓存里的管家对话、会话、记忆、引用，整理对话 | `features/steward/query-keys.ts` 的 `stewardPrivateQueries`、`features/curation/query-keys.ts` 的 `curationPrivateQueries`，由 `app/runtime.ts` 传给 `queryCacheSnapshot` | 现场检查的 `cache` 项只给键名与条数 |
| 密码输入框 | 前端采集器 | 任何时候只给“空/已填” |

后端校验现场检查路径时先规范化：拒绝含 `.`、`..` 段、编码斜杠（`%2f`）、编码点（`%2e`）或编码反斜杠（`%5c`）的路径，再按前缀匹配私人路径清单。

## 4. 存储

迁移新增三张表：

- `client_diagnostic_pages`：`page_id`（主键）、`user_id`、`started_at`、`last_seen_at`、`frontend_build`、`backend_version`、`user_agent`、`origin`、`environment jsonb`。
- `client_diagnostic_events`：`id bigserial`、`page_id`、`user_id`、`occurred_at`、`received_at`、`kind`（`request`、`request_summary`、`stream`、`error`、`console`、`resource`、`media`、`action`、`notice`、`environment`、`dropped`）、`route`、`request_id`、`status`、`data jsonb`。索引为 `(user_id, occurred_at)`、`(kind, occurred_at)`、`(request_id)`。
- `client_diagnostic_probes`：`id`、`page_id`、`page_user_id`、`requested_by`（管理员）、`conversation_id`、`checks`、`status`、`requested_at`、`completed_at`、`error`。用于审计谁在什么时候检查了谁的页面；不存截图和响应体。

保留 30 天。应用里每小时清理一次过期行，分批删除。

额度：每个用户每 10 分钟至多入库 3000 条。超出的批次丢弃，并补一条 `dropped` 事件记下丢弃条数。单批至多 200 条、1 MiB。

错误类事件（`error`、失败的 `request`、`resource`、`media`）同时写一条 WARN 日志 `client.event.reported`（白名单字段），保持现在“日志环与诊断导出里有页面报错”的行为。

只读诊断的防漏合同测试会扫到新表。列名没有凭据样式，不需要登记；`data` 里的内容由 §3 负责。

## 5. 现场探测

### 通道

- 推送：页面打开播放事件流时带上 `page` 参数（页面 ID）。`zones/httpapi/events.go` 的事件循环再订阅诊断中转的页面信道，收到指令写出 `event: diagnostics.probe`。中转只是一个内存表，不让 zones 业务依赖诊断。
- 回传：`POST /api/v1/diagnostics/probes/{id}/result`，同源校验、登录校验，探测必须属于这个用户的这个页面；截图走 multipart。
- 隐藏超过 30 秒的控制端标签页没有事件流，不能探测，由被动记录补位；`list_client_pages` 标明每个页面是否可探测。

### 工具

| 工具 | 输入 | 输出 |
| --- | --- | --- |
| `list_client_pages` | `user`（可选）、`online_only` | 页面 ID、用户、当前路由、构建号、是否与后端一致、是否可探测、最后活动时间 |
| `probe_client_page` | `page_id`，`checks`（可多选，见下表），`fetch`（`fetch` 检查的参数） | 各检查的结果；截图作为图片交给模型查看 |

| 检查 | 内容 |
| --- | --- |
| `fetch` | 经页面发起本站 GET 或 HEAD：`path` 必须以 `/` 开头且同源，可带 `Accept`；返回状态码、全部响应头（Set-Cookie 除外）、Content-Type、耗时、响应体前 256 KiB（按 §3 屏蔽），是否经过 Service Worker |
| `page` | 当前路由、标题、可访问性树形式的页面结构与文字（至多 128 KiB），可见元素的位置与尺寸，焦点元素，打开的对话框 |
| `cache` | 前端查询缓存：每个键的状态、更新时间、错误，以及数据（按 §3 屏蔽，单键至多 16 KiB） |
| `storage` | `localStorage`、`sessionStorage` 的键与值（屏蔽），Cookie 只给名字，存储配额 |
| `player` | 播放器状态与队列摘要、所有媒体元素的 `src`（屏蔽）、`currentTime`、`buffered`、`readyState`、`networkState`、`error` |
| `resources` | `performance.getEntriesByType('resource'/'navigation')` 全量 |
| `console` | 内存环里本页最近的控制台输出与错误（不论是否已上传） |
| `environment` | §2 的环境项现值 |
| `screenshot` | 当前视口截图（JPEG，至多 2 MiB，长边至多 2560 像素）；私人元素先盖色块 |

- 等待结果至多 20 秒，超时返回“页面没有响应”（页面关闭或休眠），探测记为超时。
- 页面执行时不发任何写请求。`fetch` 检查只允许 GET、HEAD，由执行器和后端在下发前双重校验。
- 截图库用 `modern-screenshot`（或同类、无运行时依赖、按需动态加载，不进首屏包），实现前核对许可证并登记第三方声明。
- 被检查的页面不弹提示（2026-12-07 用户决定），每次检查都写审计表。

工具定义：`MinRole: admin`、`Scope: read`、`Untrusted: true`（页面文字和响应体可能来自曲库标签），`MaxOutputBytes` 调到 512 KiB。截图复用管家看封面的图片通道（`CanViewImages`）；模型不支持看图时只返回截图的尺寸和“当前模型不能看图”。

## 6. 管家技能与 ADR

- `backend/internal/steward/skills/diagnostics.md` 增加一节“浏览器端问题”：先用 `query_database` 查 `client_diagnostic_events`（按请求 ID、用户、时间），再用 `probe_client_page` 现场核实；附三张表的列说明和几条常用查询。
- ADR 0005 修订：
  - 第 3 节：所有登录用户浏览器端的请求、错误、操作轨迹和环境，对管理员的管家可读；对话与记忆正文屏蔽。
  - 第 4 节：现场探测是固定的只读检查，不能执行任意代码；检查其他成员的页面不提示，有审计记录。
  - 第 7 节：剩余风险“截图与页面文字可能包含屏幕上的其他个人信息”。

## 7. 接口登记

- 新路由 `POST /api/v1/diagnostics/client-events`、`POST /api/v1/diagnostics/probes/{id}/result` 是页面自用的上报入口，登记进 `steward/apitools/exclusions.go`。
- 合同写进 `.trellis/spec/backend/diagnostics-contracts.md`，取代原“页面报错上报”一节。

## 8. 替换旧上报（用户决定：不兼容，2026-12-07）

旧接口 `POST /api/v1/diagnostics/client-errors` 删除，新的采集层取代 `client-errors.ts`。

- 兼容对象：升级前已打开、尚未刷新的旧版标签页。
- 不兼容的影响：这些标签页报的页面错误得到 404，被前端吞掉，刷新后恢复；没有别的调用方。
- 兼容的影响：要保留旧接口和旧合同一个版本，再找时机删除。

## 9. 回滚

功能分布在前端采集层、上传与探测路由、两个工具注册三处，去掉注册与挂载即停用。三张表只增不改，down 迁移删表。

## 10. 接口合同（前后端并行实现的依据）

### 编号

- 页面 ID：`page-` 加 16 位小写十六进制，用 `crypto.getRandomValues` 生成（局域网 HTTP 不是安全上下文，不能用 `randomUUID`）。
- 探测 ID：后端生成的 UUID。

### `POST /api/v1/diagnostics/client-events`

同源校验（`RequireSameOrigin`）后验证登录。请求体至多 1 MiB，未知键拒绝：

```json
{
  "page": {
    "page_id": "page-0123456789abcdef",
    "started_at": "2026-12-07T05:00:00.000Z",
    "frontend_build": "index-abc123.js",
    "user_agent": "...",
    "origin": "https://music.example.com",
    "environment": { "...": "任意 JSON 对象，至多 16 KiB" }
  },
  "events": [
    {
      "occurred_at": "2026-12-07T05:00:01.234Z",
      "kind": "request",
      "route": "/settings/devices",
      "request_id": "web-0123456789abcdef",
      "status": 200,
      "data": { "...": "任意 JSON 对象，单条至多 96 KiB" }
    }
  ]
}
```

- `kind` 取值：`request`、`request_summary`、`stream`、`error`、`console`、`resource`、`media`、`action`、`notice`、`environment`、`dropped`。
- `route` 是实际路径（不含查询串），至多 512 字符；`request_id`、`status` 可为 null。
- `events` 1 到 200 条；`occurred_at` 不早于 30 天前，不晚于收到时间后 5 分钟。
- `page` 按 `page_id` 插入或更新（`last_seen_at` 取收到时间）；页面已属于其他用户时拒绝。后端另记 `backend_version`（`buildinfo`）和 `origin_trusted`。
- 后端对所有字符串值再过一遍 `diagnostics.RedactCredentials`。
- 成功返回 204。格式错误返回 `400 invalid_json` 或 `400 invalid_client_events`。超过额度时仍返回 204，丢弃本批，并补记或累加一条 `dropped`（`data.count`）。

### 推送通道

- `GET /api/v1/me/playback/events` 增加可选查询参数 `page`（格式同页面 ID）；不合格时忽略，不报错。
- 指令事件：

```
event: diagnostics.probe
data: {"probe_id":"<uuid>","checks":["fetch","page","screenshot"],"fetch":{"method":"GET","path":"/api/v1/admin/upnp/devices","accept":"application/json"}}
```

- `fetch` 只在 `checks` 含 `fetch` 时出现：`method` 为 `GET` 或 `HEAD`，`path` 以 `/` 开头、不以 `//` 开头，至多 2048 字符。

### `POST /api/v1/diagnostics/probes/{probe_id}/result`

- 同源校验后验证登录；探测必须发给这个用户的页面，且仍在等待，否则返回 `404 not_found`。
- multipart，总计至多 4 MiB：
  - `result`：JSON 对象 `{"page_id": "...", "results": {"<检查项>": {...} 或 {"error": "..."}}}`，至多 1 MiB。
  - `screenshot`（可选）：`image/jpeg`，至多 2 MiB。
- 返回 204。后端把结果交给等待中的工具调用，更新审计表的 `status`（`completed`、`timeout`、`failed`）与 `completed_at`。

### 响应头

- 所有 `/api/` 响应带 `X-RooMusic-Frontend: <入口脚本文件名>`；开发模式（没有内嵌产物）不带。

### 工具输出

- `list_client_pages`：`{"pages":[{"page_id","user_id","username","route","frontend_build","frontend_current","probeable","started_at","last_seen_at"}]}`。`frontend_current` 表示与后端当前产物一致；`probeable` 表示推送通道在线。
- `probe_client_page`：`{"probe_id","page_id","status","results":{...},"screenshot":{"width","height"}}`，截图本身作为图片交给模型。
