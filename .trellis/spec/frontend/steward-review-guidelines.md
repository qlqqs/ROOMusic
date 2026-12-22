# 管家的前端约定：方案、审查、联网与后台

> 从[管家的前端约定](./steward-guidelines.md)拆出，章节编号不变。

## 11. 修改方案与模式（C6）

- 方案的界面状态（`run/plan-store.ts`，模块级 store，按方案 ID 存）：`phase`（`pending`、`submitting`、`decided`、`superseded`、`expired`、`gone`）、
  勾选的项（默认全选）、“不再问我”的工具、提交时接受的项、确认被拒绝的原因、每一项的撤销结果（带幂等键，结果不确定后重试沿用）。面板与整页互换、切页面不丢，
  登出时 `resetPlans` 清掉。要显示的方案由 `plansOf` 算出：本页记下的，加上会话详情里没记过的未处理方案与已处理的历史（`plans`，按服务端状态显示）；
  等待决定的方案内容以会话详情为准（摘要变了换成新内容，原来的勾选保留、新出现的项默认勾选），过了 `expires_at` 是 `expired`（`useConversationPlans` 在最早的有效期到时重绘），
  会话详情已读到、本页没有运行、服务端却不再把它当未处理时，取 `plans` 里的状态，没有时是 `gone`。
- 方案卡片（`components/plan-card.tsx`，原型的 `section.plan`）：标题“修改方案”与一句话（“N 项，都可以撤销”“其中 M 项不能撤销”、已决定后“应用了 N 项”“没有修改”、
  “已作废”“已过期”“已失效”）；每项一个勾选框（可访问名称是工具中文名加目标名）；第一行工具名（加粗），对象另起一行次要色；改动一项一行：字段名（`planFieldLabel`，核对问题的问题标识解析成“曲目艺人：模型修正与外部资料不一致”这类中文）在左，
  “旧值（`<del>`）→ 新值（`<ins>`）”在右（`ChangePair`，审查结果的摘要行也用它）：旧值 `--diff-del-bg` 浅红底、新值 `--diff-ins-bg` 浅绿底，`diff-text.ts` 的 `diffText` 按码点做最长公共子序列，改动片段包 `<mark>` 深一档；
  任一边是“（空）”、任一边超过 200 个码点、相同部分少于较长一边的 40% 时返回 null，只画整块底色；“（空）”不加底色；核对状态写成标签（未核对灰色、已核对绿色），读屏另有“原来”“改为”。
  宽卡片（容器 ≥520px）字段、旧值、箭头、新值四列对齐，窄卡片短值同行、长值换行。依据是 `Basis`：来源图标（`FolderOpen` 本地、`Globe` 外部，mixed 两个，读屏“依据（…）：”）加最多两行文字，超出时“展开”；
  “不可撤销”“需要你本人确认”是带锁图标的中性 `StatusTag`。卡片是 `--color-raised` 白卡加 `--shadow-sm`，`data-awaiting`（pending/submitting）时顶边 2px 金线；底部“不再问我”在左、按钮靠右，“不修改”在“应用 N 项修改”之前（2026-12-03）。
  决定之后每项左边是状态（已执行绿色、没有执行警示色），没有执行时在改动之后、依据之前写原因与怎么办（`failureHintOf`）。
  改法（`PlanOutcome`，方案项的可选 `outcome`，管家提出修改时附带，只展示）：标题行“改法”、情况名与字段名，四种图形模板——保留现值（保留的值绿框加圆圈对勾，不采用的值淡化加 ✕ 并写来源）、改用外部写法与改成新值（“现在”的值块 → 改后的绿框值块）、需要你先做一步（手势圆标的第一步与编号的之后一步）；容器窄于 420px 时值块上下排、箭头向下。方案卡片排在依据之后，审查结果的行排在审查意见之后。“应用 N 项修改”（没有勾选时停用）、“不修改”（提交空的接受列表）、
  方案里全部项都可以撤销的工具各一个“这次对话里，<工具中文名>不再问我”（`autoApprovableTools`，只在 assistant 模式；Steward 模式的确认不接受免确认工具，
  卡片不显示这个勾选，提交的 `auto_approve_tools` 是空数组，后端对非空值返回 `400 invalid_input`）；不可撤销的工具（艺人合并、拆开、改名、忽略候选）没有这个勾选，
  assistant 模式下每次都要确认。提交的 `auto_approve_tools` 只带勾过、可以免确认、并且至少有一项被接受的工具（`autoApproveToolsOf`；后端对其余情况返回 `400 invalid_input`）。
  目标名、旧值新值与依据都只按文本节点渲染。会话正在回答时两个按钮停用。
- 提交（`useDecidePlan`）：`phase` 先变 `submitting`，流开起来后 `decided`；开流前被拒绝时就地说明（`plan_digest_mismatch` 提醒内容已换成最新的、`conversation_busy`、
  网络失败等），`plan_expired` 变 `expired`，`plan_not_found` 变 `gone`。提交后按钮消失，焦点移到卡片标题。
- 结果列表：每项“已执行”“没有执行：<失败短语>”“未选”（`declined_by_user` 或没有接受）“未执行”（`not_executed` 或作废）、“正在执行”（接受了、还没有结果、会话在回答），
  “还没执行”（接受了、还没有结果、不在回答中）；已执行且可撤销、能取到操作记录的项有“撤销”，
  调用受治理操作的撤销接口（`endpoints.ts` 的 `revertOperation`，带新的幂等键），成功写“已撤销”，被拒绝就地说明原因，结果不确定时给“重试撤销”。
  作废、过期、已失效的方案只列出内容，不能再应用，底部一句说明。
- 位置：卡片放在方案项对应的调用所在的回合（`placePlans`，按 `call_id` 找；找不到时是最后一个回合），排在那一步的文字之后，确认后的回答接在卡片下面。
  运行中卡片在“live”回合里，运行结束重读之后落到已保存的回合（重新挂载，状态在 store 里不丢）。
- 没执行完的方案：已确认、但有接受的项在 `plans` 里还没有 `result`（运行被停止或服务重启之后，`unfinishedPlanIdsOf`）时，`canContinue` 为真，
  卡片底部写“回答停在了这里，有确认过的修改还没执行。点“继续”接着执行；发新消息不会执行它们，会记为未执行。”并给出“继续”（走继续接口，后端先执行剩下的项）；
  结束说明不再重复“继续”按钮，输入框提示行写“发新消息不会执行方案里剩下的项”。只有“继续”恢复执行，新消息让剩下的项记为未执行（或对账出已执行的结果）。
- 发消息：有未处理的方案时输入框照常可用，提示行写“发新消息会作废上面的方案”；流开起来后 `supersedePlans` 把它标为作废（后端同时以 `not_executed` 回给模型）。
  运行以 `awaiting_confirmation` 结束时没有结束说明。
- 模式（`components/mode-menu.tsx`，原型的 `.mode` 与菜单）：输入框下模型按钮左边，主色字，图标与名字（Assistant `CircleAlert`、Steward `ShieldCheck`、Operator `Zap`），可访问名称“模式：<名字>”。
  菜单（`useMenu` 的 `description` 与 `footer`）三项：Assistant“修改曲库前先给你看方案，你确认后执行”，Steward“由另一次模型调用审查，通过的自动执行；拿不准的回来问你”（C7），
  Operator“不询问，直接执行；外部资料里的内容也可能促成修改”，当前项右侧“当前”，底部“Shift + Tab 在输入框里切换”。
  输入框（`Composer` 的 `onShiftTab`）里按 Shift+Tab 按 Assistant → Steward → Operator 轮换，不移动焦点；其他地方的 Shift+Tab 照常。
  空白新对话选的模式记在 `dock-store` 的 `newMode`，创建会话时带上（`POST {mode}`），之后回到默认；默认是设置里的 `default_mode`（设置 › Agent 的“模式”一组，`Segmented` 选中即保存，只提交 `default_mode`，已有会话不变）；已有会话经 `PATCH {mode}` 切换，失败就地提示“没能切换模式”。
  正在回答、会话在运行而本页还没接上、有未处理的方案、正在创建或修改会话时按钮停用，Shift+Tab 不拦截。模式说明在按钮的悬停提示与读屏名里（窄屏只留图标），
  输入框下的提示行只写状态（2026-12-03）：后台整理会话、回答中可以插话、方案会作废、剩下的项不会执行，以及 Steward 模式下审查与对话是同一个模型时“审查与对话是同一个模型，独立性有限”；没有时不渲染。
- 模型按钮是带边框的选择框（`Cpu` 图标、模型名省略号、箭头，最宽为输入区的一半）。发送键左边是 `ContextRing`（`components/context-ring.tsx`，`Composer` 的 `meter`）：取最后一个有 `lastInput` 的回合，
  占用 = `lastInput ÷ context_length`（缺省 `DEFAULT_CONTEXT_WINDOW`），20px 圆环，≥80% 警示色，读屏名“上下文 N%”（≥80% 加“，快满了”）；点开是一块说明（百分比、进度条、已用/总量、上一轮输入与输出），点外面或 Esc 收起；没有用量时不渲染。
- 操作记录页（`features/governance` 的 `OperationList`）在操作者下面显示来源标签：对话且带 `review_id`、审查结论是 `approved`（或没有结论字段）是“管家（审查通过）”（C7），
  对话且带 `plan_id` 是“管家（确认）”（审查转给用户、由用户确认执行的也是这个），对话不带 `plan_id` 是“管家（直接执行）”，`mcp` 是“MCP”；没有 `origin` 的不显示。
- 接口工具（管理接口清单生成的工具）：方案项、`tool_started` 与会话详情的 `tool_calls` 带 `label`（中文用途）与 `sensitive`；`toolLabelOf(name, label)`
  对没有登记的工具名用这个 `label`。敏感项在方案卡标“需要你本人确认”，不出现在“这次对话里不再问我”（`autoApprovableTools` 排除）。
  `user_fields`（`{name, label, secret, optional?}`）在待确认项下渲染成 `TextField`（`secret` 用密码框），值只在 `PlanCard` 的组件状态里（不进 plan-store、草稿与浏览器存储），
  随确认请求的 `user_values[itemID][name]` 发出后清空；接受的项有没填的必填字段时“应用”停用并提示“还有 N 处要你填写”；选填字段留空不带（沿用原值）。
  失败码 `user_values_expired` 显示“填写的值已失效，请重新发起”。

## 12. 审查（C7）

- 线上形状（`api/decoders.ts`）：设置多 `review_model`（可省略，空字符串表示与对话同一个模型）；会话的 `mode` 可以是 `steward`；会话列表每项可带
  `pending_item_count`（未处理方案里等用户决定的项数，后端返回整数、没有未处理方案时为 0；解码时可省略）；方案带 `review`（最近一次审查，可空），方案项的 `decision` 多 `rejected_by_review`；
  运行事件多 `review_started {plan_id, model}` 与 `review_finished {review}`（`step` 可省略），`done.reason` 多 `review_unavailable`。审查是
  `{review_id, plan_id, model, status: completed|unavailable, policy_version, expires_at, items: [{item_id, decision: approved|rejected|needs_human_confirmation, risk, reasons, source: model|policy}]}`，
  不可用时 `items` 为空。重新审查是 `POST …/plans/{plan_id}/review`（没有请求体，响应是 SSE，`endpoints.ts` 的 `openReview`）。
- 流程（后端）：方案落库 → `review_started` → `review_finished` → 批准的项逐个 `tool_started`/`tool_finished`（审查前已为送审的调用发过一次 `tool_started`，
  归并时同一 `call_id` 原地更新，不重复）→ 有转人工的项时发只含这些项的 `plan` 并以 `awaiting_confirmation` 结束；审查不可用、或批准之后执行之前内容变了时
  以 `review_unavailable` 结束，方案保持未处理。两种结束都没有结束说明（`run-ended.tsx`）。被拒绝的项以失败的 `tool_finished`（`rejected_by_review`）落库，失败短语“审查没有通过”。
- 状态（`run/review-store.ts`，模块级，按方案 ID 存，登出时 `resetReviews`）：运行里收到的审查（`reviewStarted` 记“审查中”，`reviewFinished` 记结论）、
  用户选了“我自己确认”（`manual`）、重新审查的请求状态与开流前被拒绝的原因。`useStartRun` 的 `onReview` 写入它；收到 `review_started` 时重读会话
  （审查事件里只有方案 ID，送审的各项要从会话详情取）。流一结束（`run-store` 的 `onEnd`：任何原因的 `done`、没有 `done` 就断开、读流出错，在重读会话之前）
  就 `settleReviews`，把没等到结论的“审查中”去掉：审查中被停止（`done.reason = cancelled`）或保存失败时不会有 `review_finished`，也不落审查记录。
  要显示的审查 `reviewViewOf`：本页运行中以运行里收到的为准，否则以会话详情里方案的 `review` 为准，没有时用运行里收到的。
- 渲染（`conversation-view.tsx`）：方案有审查（或正在审查）时用 `components/review-result.tsx` 代替修改方案卡片，位置规则不变（`placePlans`）；
  各项的内容取会话详情里的完整方案（运行里的 `plan` 事件只有等确认的项）。
- 审查结果（原型的 `section.review`）：标题“审查结果”，右侧“由 <模型> 独立审查，不带这次对话的内容”；审查模型与这个会话的对话模型相同时另起一行
  “审查与对话用的是同一个模型，独立性有限；可以在设置里另选审查模型。”。审查中写“审查中…”（`role="status"`），各项状态“审查中”。
  审查完成后按 `rowStatusOf` 的结果分组（2026-12-03）：等你确认（确认组，见下）→ 转给管理员（`code` 为 `escalated_to_human`）→ 进行中（审查中时组名“审查中”）→ 已执行 → 没有执行；空组不出现，组头是图标、组名与数量。
  组里每项是 `CompactRow`（`<details>`，默认收起）：摘要行是工具图标、工具名与目标（省略号）、按规则转人工的“规则”标签与展开箭头，第二行是没有执行的原因（审查没有通过、你没有选这一项、方案已作废/已过期/已失效、批准之后内容变了需要重新审查等）加审查的第一条理由，
  或第一处改动的 `ChangePair`；展开后是 `ItemBody bare`（改动、参数、依据，怎么办的 `failureHintOf`）、审查意见（`reasons` 用“；”连接，风险是文字，只有“风险高”警示色）与改法。
  已执行且可撤销的项右侧有“撤销”（与方案卡片相同的 `RevertControl`）。头部 meta 是“由 X 独立审查”，“不带这次对话的内容”在 `title` 与读屏文字里。理由、目标名与值都只按文本节点渲染，不走 Markdown。
- 转人工的项：方案还在等待决定时，审查结果的第一组就是确认（`PlanCard variant="embedded"`，组头“等你确认”是它的标题，只含审查转给用户、方案里还没处理的项；`ruleItemIds` 给按规则转人工的项加“规则”标签），这些项不再出现在别的组；规则与 C6 相同：
  不可撤销的修改没有“不再问我”，确认走确认接口。提交后卡片收起，各行显示结果，焦点移到“审查结果”标题。确认过但没执行完时审查结果底部给“继续”。
- 需要重新审查（审查 `unavailable`，或审查完成但有批准的项没有执行、本页也不在回答）：写“审查不可用，这份方案什么都没有执行。”或“批准之后内容有变化……”，
  给“重新审查”（只在 Steward 模式的会话；`useRereviewPlan`：走审查接口，运行从方案项对应的条目开始，开流前被拒绝就地说明，
  其中 `409 review_not_applicable` 写“当前模式不使用审查，可以自己确认。”，`plan_expired`、`plan_not_found` 改变方案的状态）与
  “我自己确认”（显示标题为“修改方案”的卡片，包含全部还没处理的项，焦点只在点了这个按钮之后移到卡片标题）。重新审查的 `review_started` 清掉“我自己确认”。
  嵌入的确认卡片只在 assistant 模式有“不再问我”。
- 模型菜单（`model-menu.tsx`）：Steward 模式下标出审查模型：另选了的写“正用作审查模型”，没有另选时当前模型写“当前，也用作审查模型”。其他模式不标。
- 会话列表（`session-list.tsx` 的 `sessionStateOf`）：读屏文字“正在回答”（本页正在审查时是“审查中”），`pending_item_count` 大于 0 时“N 项等你确认”，两者用“，”连接；看得见的是行尾记号（第 14 节）。

## 13. 联网（C8）

- 线上形状（`api/decoders.ts`，按任务的 `wire-shapes.md`）：设置多 `search_source`（`none`/`searxng`/`tavily`/`native`）、`searxng_url`、`search_key_saved`、
  `search_key_last_four`、`search_key_needs_reentry`（都是必需字段）；`protocol` 多 `responses`；`probe_result` 多可省略的 `native_search`（`supported`/`unsupported`/`unknown`）
  与 `responses_available`（C8 之前保存的检测结论没有，按“没有确认”处理），`overrides` 多 `native_search`。生效的自带搜索是 `effectiveNativeSearch`：覆盖项、检测结果、`unknown` 依次取。
  测试搜索 `POST …/settings/search-test`（没有请求体，`decodeSearchTest`）总是 200：`{ok: true, result_count}` 或 `{ok: false, code}`。
  运行事件多 `search {step?, search_id, query, status: completed|failed, results?: [{title?, url}], error_code?}` 与 `citations {step?, citations: [{url, title?}]}`；
  助手消息多可省略的 `searches`（同 search 事件去掉 type、step）与 `citations`，缺省按空数组。导出的解码器 `decodeSearchTest`、`decodeSearchRecord`、`decodeCitation` 供契约测试登记。
- 设置（`settings/agent-search.tsx`，模型一组之后，原型的 `.radio`）：说明一句（只发搜索词，搜到的内容是外部资料）、四个带说明的单选项（不联网搜索、自己的 SearXNG、Tavily、模型自带的搜索），
  SearXNG 时一行地址，Tavily 时一行密钥；“保存”只提交 `{search_source}`，SearXNG 另带 `searxng_url`，填了 Tavily 密钥另带 `search_key`。
  密钥与模型密钥同样处理：只在组件 state 里，提交时放进 ref（`useSaveSearchSettings`），不进 mutation 的 variables；同样用密钥框，输入框属于联网搜索的表单、由“保存”保存；已存时“更换 Tavily 密钥”“清除 Tavily 密钥”（`{search_key: null}`）；
  `search_key_needs_reentry` 时警示并换成输入框，同样可以清除。SearXNG 没填地址、Tavily 没有可用的密钥时不能保存。
  “模型自带的搜索”只在生效的自带搜索是 `supported` 时可选，否则停用并说明原因（检测确认不支持、没能确认、还没检测）与去哪里改；已保存为模型自带、之后结论变了时这一项保持选中，可以换走。
  “测试搜索”只在已保存的来源是 SearXNG 或 Tavily、并且没有未保存的改动时可用（否则写“保存之后才能测试。”）；成功写“这次搜到 N 条结果。”，失败按 `code` 一句中文
  （`searchTestFailureTexts`：`searxng_json_disabled`“这个实例没有开启 JSON 输出……”、密钥不对、额度用完、连不上、没有配置、地址不允许）。
  保存被拒绝按错误信封说明：`egress_denied` 写成员的 SearXNG 地址只能是公网地址、请管理员放行（与模型端点同一种写法），`invalid_input` 提到模型自带要先确认支持。
- 检测结果（`settings/probe-result.tsx`）多“自带搜索”一行（支持、不支持、还没有确认），“修改”写 `overrides.native_search`，可以改回检测结果；检测结论被清掉时这一行与“调用工具”一样不显示。
- 检测结果还有“看图片”一行（`probe_result.vision`：能、不能、还没有确认；旧结论没有这一项按还没有确认），只读，不能手动修改；没测过按看不了处理，换模型后由后端重置。
  接口类型的菜单多“OpenAI Responses 接口”：检测没有确认（`responses_available` 不是 true）时这一项带说明“检测没有确认这个接口支持”，仍然可以选；手动选了它时检测结果下面再写一句。
  检测结论本身是 `responses` 时（OpenAI 兼容端点的 Responses 工具调用探测通过）接口类型直接显示这一项，不带这两处说明。
- 过程条目（`tool-labels.ts`）：`web_search`“联网搜索”（查询词，“N 条结果”）、`fetch_page`“读取网页”（访问的域名，跳到别的域名写“甲 → 乙”；“已读取”或“已读取，过长的部分截掉了”）、
  `search_music_metadata`“查 MusicBrainz”（“专辑：查询词”，“N 条”）、`get_music_metadata`“读取 MusicBrainz 条目”（条目的标题，没有时是种类）。只显示域名（`domainOf`，去掉 `www.`），不显示路径与查询串。
  失败短语加联网的错误码（`fetch_blocked_address`“不能访问这个地址”、`fetch_blocked_port`“只能访问 80 和 443 端口”、`fetch_unsupported_type`“不是文字网页”、`fetch_not_found`“网页不存在”、`fetch_forbidden`“网站拒绝访问”、`rate_limited`“请求太频繁”等）。
- 模型自带搜索（`run/reduce.ts`）：search 事件与落库的 `searches` 都还原成名字为 `NATIVE_SEARCH`（`$native_web_search`，不会与工具重名）的已结束条目，`input` 是 `{q}`，`output` 是 `{results}`，
  显示为“联网搜索（模型自带）”；落库时排在这条助手消息的工具调用之前。算进“查了 N 处资料”，没有耗时。
  搜索条目（工具与模型自带）成功时下面列出结果（`components/sources.tsx` 的 `SourceList`，可访问名称“<条目名>的结果”）：标题（空时用域名）与灰色的域名。
- 来源（`Turn.citations`、`RunView.citations`，`mergeCitations` 按地址去重）：回合里所有回答之后一行小标签（`Citations`，列表的可访问名称“来源”）：编号加域名，标题在 `title` 与读屏名“来源 N：标题，域名”里；
  超过 3 个时末尾“+N”按钮，展开后下面是完整的 `SourceList`（可访问名称“全部来源”）。没有 http/https 地址的只显示编号与标题，不能点。继续或确认时运行里的来源并进最后一个回合。没有可显示的来源时整块不出现。
  搜索结果的标题用正文色，下划线只在悬停时出现。
- 外部内容的显示：标题、地址、查询词只按文本节点渲染；只有 `http`/`https` 的地址是链接（`safeHref`），新标签页打开，`rel="noopener noreferrer"`；其他地址只显示标题，标题也没有时不列。

## 14. 后台运行、未读与记忆（C10）

后端合同见管家运行时合同的[运行生命周期](../backend/steward-lifecycle-contracts.md)、[接口与事件](../backend/steward-http-contracts.md)与[错误码](../backend/steward-runtime-contracts.md#10-错误码)。

- 运行与连接（`run/run-store.ts`）：
  - 每个数据事件带 `seq`（与 SSE 的 `id` 相同），`ActiveRun.lastSeq` 记下收到的最后一个；`isNewEvent(lastSeq, event)` 丢掉序号不大于它的事件，没有 `seq` 的照常收下。
    回放里同一步连续的 `text` 合成一条，序号是合并范围的末尾；断在中间时服务端按 `Last-Event-ID` 给出准确的后缀，客户端照常追加。
  - 流没有 `done` 就断了（发消息、继续、确认、重新审查、接回的流都一样）：按 `RECONNECT_DELAYS`（第一次马上，之后 1、2、4、8、15 秒，收到新事件后从头算）
    用 `openEvents(id, lastSeq)` 重新接回，期间 `reconnecting` 为真。`204` 表示服务端没有这次运行的事件，不记结束信息，以重读的落库内容为准；
    4xx 不再重试、重试用完时结束信息是 `disconnected`（“连接断了，没能接上这次回答”，说明回答可能还在后台继续、可以刷新页面查看）。
  - 接回期间（`reconnecting` 为 true）持续 2 秒后，回答末尾、`RunEnded` 之前显示一行转圈图标加“连接断了，正在接回”（`role="status"`），接回后消失；最后没接上时仍由 `RunEnded` 说明（2026-12-03）。
  - 接回（`attachRun`，`hooks/use-run.ts` 的 `useAttachRun`）：对话区在会话详情 `status` 是 `running` 而本页没有这次运行时调用（刷新、另一个标签页、重新打开），
    从 0 回放，`userText` 为 `null`、并进最后一个回合。`baseSequence` 取 `runBaseSequenceOf(detail)`：这次运行的消息都落在 `last_run_finished_at` 之后（按微秒比较，
    `compareTimestamps`）；第一条是用户消息时保留到它，否则保留到它之前一条，之后已经落库的部分由回放重新显示，不重复。
  - `detached`：`204`、被拒绝或重试用完时记下会话详情的 `updated_at`，同一版本不再自动接回（不反复请求）；开始新的运行时清掉。
  - `history_gap`：`RunView.gap` 为真并调用 `onGap`（重读会话详情）；`threadOf` 改为显示全部落库内容、运行只给出“正在想…”，`done` 后照常重读。
  - 登出与换用户：`reset` 中止所有连接（含接回与等待中的重试），沿用 `epoch` 的规则，上一个用户的流内容不会写进下一个用户的界面。
- 已读：对话区挂载时用 `run/viewing.ts` 登记“正停在这个会话里”，读到会话后 `useMarkRead` 调用 `POST …/read` 一次（会话原本未读或入口有提示点时再重读列表与设置）；
  运行结束时 `refreshAfterRun` 在用户还停在这里时先标记已读，再重读，提示点不会一闪而过。
- 会话列表（`components/session-list.tsx` 的 `sessionStateOf`、`isRunningItem`）：名下的状态是文字——“正在回答”（本页审查中时“审查中”，本页的运行、`status` 或
  `run_status` 是 `running` 都算）、“N 项等你确认”（`run_status` 是 `awaiting_confirmation` 而没有项数时“等你确认”）、“有新回答”（`unread` 且不在运行）。
  2026-12-03 起这些文字只给读屏（`SessionMark` 里的 `VisuallyHidden`），看得见的是行尾记号：回答中转圈、等你确认手形加项数、有新回答圆点。
  C10 之前的后端没有 `unread`、`run_status` 等字段，解码器按可缺失处理。
- 摘要分界：`summary_through_message_id`（会话详情）或运行里的 `history_compacted` 给出摘要覆盖到的最后一条消息，`compactedTurnKeyOf` 找到它所在的回合，
  `Thread` 在这个回合之后显示一行“管家已将部分对话整理为摘要”。若摘要覆盖到当前回合中尚未读回的步骤，实时提示跟随当前回合。界面保留完整历史。
- 发送处的新错误：`409 steward_run_limit`、`steward_run_invalidated` 显示服务端给的原因；`503 steward_shutting_down` 写“服务正在关闭，请稍后再试。”。
- 记忆（`settings/agent-memories.tsx`、`hooks/use-memories.ts`）：
  - 列表按更新时间倒序，每条内容保留换行、只按文字显示，下面是更新时间与“修改…”“删除…”（按钮经 `aria-describedby` 指向这条内容）；
    条数与字数的上限取自接口的 `limit`、`max_length`，写在列表上方，并说明只有自己能看到、每次对话都会发给配置的模型。空状态说明记忆的来源（管家在对话里记下的或手动添加的）。
  - 添加与修改用对话框（`textarea`，字数按 Unicode 字符计、去掉首尾空白，超出上限时说明并停用“保存”）；删除与全部清除先确认。
    写操作没有幂等键、不自动重试，无论成败都重读列表；`invalid_input`、`memory_limit_reached`、`not_found`、`steward_disabled` 有各自的说明。
  - 成员开关关闭时成员仍能查看与删除，“添加记忆”停用、没有“修改…”，上方说明原因。
  - 工具 `remember`（主要参数是内容，结果“已记下”或带 `id` 时“已改写”）、`forget`（“已删除”）是改动类，`changes: "memories"`：结束后 steward 自己让记忆查询失效
    （`ToolDataScope` 比 app 的 `StewardDataScope` 多这一类）；`list_memories` 只读，单位“条”。
