# 管家的前端约定：测试

> 从[管家的前端约定](./steward-guidelines.md)拆出，章节编号不变。

## 16. 测试

| 位置 | 内容 |
| --- | --- |
| `src/test/fake-steward.ts` | Vitest 的管家替身（检测替身与后端 `mergeSettings` 一致：换了主机或端口又没提交 `key` 时清掉已存密钥，`model` 为空时只列模型、工具支持未确认；C8 起设置带联网搜索的字段（`searchSettingsDefaults`，样本有这些字段时以样本为准），`PUT` 处理 `search_source`、`searxng_url`、`search_key`，提交来源 `native` 而生效的自带搜索不是 `supported` 时 `400 invalid_input`；测试搜索按已保存的来源回答，`searchTestResult` 预置结果；C6 起另有方案：会话详情带 `pending_plan` 与 `plans`（调用已有结果的项带 `result`），读取时判定过期；发新消息作废未处理的方案；确认接口按设计的校验顺序——会话与方案归属且 pending → 未过期 → 摘要 → 会话空闲 → 选择的项与工具（免确认的工具须全部可撤销且至少有一项被接受）——返回 `plan_not_found`、`plan_expired`、`plan_digest_mismatch`、`conversation_busy`、`invalid_input`，通过后记下 `decisions[i].stream`；新建与 `PATCH` 接受 `assistant`、`steward`、`operator`，有运行或未处理方案时改模式 409；撤销接口记下操作 ID 与幂等键，`nextRevertResponse` 预置拒绝；
C7 起方案可带 `review`（`reviewOf` 合成）与 `reviewed`（审查已处理的项：批准执行的 `accepted` 带操作记录，拒绝的 `rejected_by_review`，这些项不能再确认），
会话列表带 `pending_item_count`；Steward 模式会话的确认带非空 `auto_approve_tools` 是 `400 invalid_input`；
重新审查接口的校验顺序是会话与方案归属且 pending → 未过期 → 会话是 Steward 模式（否则 `409 review_not_applicable`）→ 会话空闲，`nextReviewResponse` 预置开流前的拒绝，
带请求体是 400，通过后记下 `reviews[i].stream`；C10 起会话带 `unread`、`run_status`、`last_run_finished_at`、`summary_through_message_id`，设置的未读数按会话的 `unread` 数出来；
`eventLogs` 里的会话接回时打开可控的流（`attaches[i]`，记下 `Last-Event-ID`），其余 204，`nextAttachResponse` 预置拒绝；`fakeSse` 的 `send` 遇到 `seq` 同时写 `id` 行；
取消让这个会话每条还开着的流收到 `done`（cancelled）并把会话置回空闲；`POST …/read` 记进 `reads`；记忆接口按上限与成员开关回答）：`installStewardApi` 实现设置的读写（`PUT` 按后端 `mergeSettings` 的规则 1–3 清密钥、清检测结论、降级工具能力）与检测、会话增删改查、可控的运行流（`fakeSse` 逐个推送事件、`fail` 模拟断开，请求被中止时流随之出错）、取消、管理员接口；`nextRunResponse`、`probeResponse` 预置开流前的拒绝与检测失败。运行请求按后端规则检查请求体（发消息只认 `text`、`context`，`kind` 枚举与长度上限；继续带 `context` 也算不合格；不合格时 `400 invalid_request`），`runs[i].context` 记下请求体里的上下文（没有时 `null`） |
| `src/features/steward/**/*.test.ts(x)` | 解码器（含消息的 `context`、方案、模式、没有 `step` 的工具事件）、方案 store（默认值、过期、摘要变化、gone、作废、历史）、方案文字、归并（含等待确认的条目与确认后的替换）、工具标签（参数、结果说明、失败短语、只读与改动、改动的数据）、过程摘要的措辞、上下文的点掉与截断、Markdown 安全、run-store（发起、发消息请求体里的 `context`、继续没有请求体、`onToolFinished`、`onPlan`、确认的请求体与开流前拒绝、停止、登出中止） |
| `src/features/steward/**` 的 C10 用例 | 解码器（会话与设置的新字段、`seq`、`history_gap`、`history_compacted`、已读与记忆的边界用合成数据；C10 的后端样本在 `src/test/api-contract.test.ts` 登记）；归并（按序号去重、合并文字的后缀、gap 与分界、微秒比较、`runBaseSequenceOf`、`compactedTurnKeyOf`）；`threadOf`（接回不重复、gap 显示落库内容、分界的回合）；run-store（带 `Last-Event-ID` 重连与去重、204 回退、重试用完、4xx 不重试、`history_gap`、接回与 `detached`、两个 store 实例一处停止两处都结束、登出中止接回与等待中的重试、接回的流断开再接）；会话列表的三种标记；记忆工具的标签；`apiStream` 的 `Last-Event-ID` 与 204 |
| `src/app/steward.test.tsx`、`src/app/agent-settings.test.tsx` 的 C10 用例 | 入口提示点与读屏说明、打开会话后消失、后台结束时出现而停在会话里时结束即标记已读；打开正在运行的会话接回并停止、接不回来的说明与只请求一次、`steward_run_limit` 的原因、“管家已将部分对话整理为摘要”的位置、列表标记与已读；记忆的空状态与上限说明、添加（去空白、超长停用）、修改、删除与全部清除的确认、到上限、后端说到上限、成员开关关闭时只读可删 |
| `src/app/steward.test.tsx` 的“修改方案”“模式” | 运行里出现方案与卡片的位置、旧值新值与依据、勾选与提交的请求体、结果与撤销、撤销被拒绝、刷新后恢复（未处理与已处理）、“不修改”、发消息作废、过期、摘要不一致；空白新对话与已有会话的模式切换、Shift+Tab 只在输入框里、运行中与有方案时停用 |
| `src/app/steward.test.tsx` 的“审查” | 运行中的审查中、结论与批准项的执行、转人工的确认卡片；刷新后的撤销、拒绝理由按文字显示、确认转人工的项；审查不可用后重新审查与“我自己确认”（Steward 模式没有“不再问我”）；不是 Steward 模式时没有“重新审查”与 `review_not_applicable` 的说明；
审查中被停止后不再显示“审查中”；批准之后内容变了；重新审查开流前被拒绝；同一个模型的说明与模型菜单里的审查模型；会话列表的“N 项等你确认” |
| `src/features/steward/run/review-store.test.ts`、`components/session-list.test.ts` | 审查的界面状态（审查中、结论、运行中与刷新后的取舍、运行结束去掉审查中）、会话名下的状态 |
| 界面细化（2026-12-03） | `diff-text.test.ts`（变音、末位数字、整体替换、空值、长值、码点）、`run/reduce.test.ts` 的“过程里的话”（含 ask_user 与模型自带搜索）、`components/steps.test.tsx`（摘要、露出的改动行、进行中）、`thread.test.tsx`、`review-result.test.tsx`（分组、规则标签）、`context-ring.test.tsx`（80% 按四舍五入）、`suggestions.test.tsx`（按页面、待认领、点了不发送）、`app/shell/dock-resizer.test.tsx`、`steward-marks.test.tsx`、`tab-bar.test.tsx`；`src/app/steward.test.tsx` 的提问贴在输入框上方、卡片下拉换对话后焦点 |
| 问题报告（2026-12-07） | `report/issue-link.test.ts`（栏位对应、空栏、生成说明、截短顺序与长度上限、复制内容的格式）、`report/report-card.test.tsx`（三种结论与已关闭的按钮、打开与再次打开、截短提示、续聊预填不发送、`changeOf`）；后端样本 `inbox/open-report`、`report-fix`、`report-opened`、`report-closed` 在 `src/test/api-contract.test.ts` 登记 |
| `src/app/operations.test.tsx` 的来源标签 | 管家（确认）、管家（直接执行）、MCP、管家（审查通过），没有来源的不显示 |
| `src/app/steward.test.tsx` 的“页面上下文”“工具结束后刷新个人数据” | 用 `vi.mock` 换掉 `features/player/zones/api` 的 `browserZoneApi`：设了 `fakeZoneServer` 的用例有分区与曲目，其余用例照旧（没有播放区）；专辑页的标签与请求体、点掉后发送、点掉后中断再继续（继续没有请求体）、整页里没有“正在看”、`invalidateQueries` 的键 |
| `src/app/agent-settings.test.tsx` 的“联网搜索（C8）”、`src/app/steward.test.tsx` 的“联网（C8）” | SearXNG 保存的请求体与测试搜索、测试失败的原因、Tavily 密钥（请求体、末四位、不进 mutation 缓存、清除、需要重新填写）、模型自带的可选条件与“修改自带搜索”、成员的 `egress_denied`、手动选 Responses；运行里的 search 事件、读取网页的域名与失败原因、citations 的来源列表，刷新后从落库的 `searches`、`citations` 显示一致，模型自带搜索失败 |
| `src/features/steward/**` 的 C8 用例 | 解码器（设置的搜索字段、测试搜索、search 与 citations 事件、消息上的 `searches`、`citations` 可省略）、归并（搜索条目与来源去重、落库还原）、工具标签（域名、结果条数、读取网页、MusicBrainz、错误码）、过程条目的结果列表与来源列表（只有 http/https 是链接、标题按文字显示） |
| 运行中插话 | `run/reduce.test.ts`（四个事件、按并入切段）、`run/run-store.test.ts`（入队、未送达、断线时本地的插话、`not_running`、撤回、等收尾）、`hooks/use-run.test.ts`（发消息与接回时切出新回合）、`components/composer.test.tsx`、`components/thread.test.tsx`（待并入气泡与撤回）；后端样本 `steward/queue-*`、`steward/event-input-*` 在 `src/test/api-contract.test.ts` 登记 |
| `src/app/steward.test.tsx`、`src/app/agent-settings.test.tsx`、`src/app/tokens.test.tsx` | 页面级：入口与名字、面板与整页、流式与结束说明、会话列表、`/steward` 去向、焦点与 Esc、Agent 栏目、令牌与旧地址 |
| `e2e/support/steward.ts`、`e2e/steward.spec.ts`、`e2e/steward-plan.spec.ts`、`e2e/steward-review.spec.ts`、`e2e/steward-web.spec.ts` | 浏览器冒烟（C8 另有设置的 PUT 与测试搜索、`seedWebConversation`（模型自带搜索、读取网页、回答引用两处来源）；联网搜索一组的保存与测试、对话里的搜索条目与来源、390px 无横向溢出；C7 另有 `seedReviewedConversation`（批准已执行、转人工、拒绝各一项）与 `seedUnavailableReviewConversation`，重新审查接口一次性返回整段 SSE；审查结果、撤销与确认、390px 重新审查、三种模式与模型菜单里的审查模型；C6 另有 `seedPlanConversation` 预置停在方案上的会话，确认接口一次性返回整段 SSE，撤销接口只认方案里的那条记录；方案的勾选、应用、结果与撤销，模式菜单与 Shift+Tab）：`installStewardMock(page)` 用 `page.route` 接管管家接口（优先于 `api-mock.ts` 的上下文拦截），发消息一次性返回整段 SSE；桌面面板到整页、390px 标签栏对话与切换会话、旧地址重定向；
C10 的 `background: true` 让发消息只返回前半段事件就断开，带 `Last-Event-ID` 的接回挂着（`heldEvents`），刷新后从头接回时回放整次运行并结束：运行中刷新后回答接着显示、问题与第一步各出现一次 |

其他页面的测试没有装管家替身时，设置接口得到 404，入口不显示，不影响它们原有的断言。
