# 管家的前端约定

本文记 M6 C4（对话页）、C5（页面上下文、播放与个人库工具）、C6（修改方案、模式、治理工具）、C7（审查结果、Steward 模式、审查模型）、C8（联网搜索、读取网页、MusicBrainz、Responses 接口）与 C10（后台运行与接回、未读、历史摘要的分界、记忆）落地后的前端结构与约定，以代码为准：`frontend/src/features/steward/`、`frontend/src/app/shell/`、
`frontend/src/app/routes/steward-page.tsx`、`frontend/src/app/routes/agent-settings-page.tsx`。后端接口、SSE 事件与错误码见
管家运行时合同的[接口与事件](../backend/steward-http-contracts.md)、[错误码](../backend/steward-runtime-contracts.md#10-错误码)与[共享写入与确认](../backend/steward-confirmation-contracts.md)，审查的提示词、证据摘要与策略见[管家审查合同](../backend/steward-review-contracts.md)；界面与原型的对应见 [DESIGN.md](../../../frontend/DESIGN.md) 第 4 节“管家”。

本主题分成几份，章节编号沿用拆分前的：

| 文件 | 内容 |
|---|---|
| 本文件 | 0 范围，1 目录与入口，7–10 入口、面板、整页与设置，15 问题报告 |
| [运行与显示](./steward-run-guidelines.md) | 2 运行状态，3 归并与显示，4 接口与流，5 页面上下文，6 Markdown 回答 |
| [方案、审查、联网与后台](./steward-review-guidelines.md) | 11 修改方案与模式，12 审查，13 联网，14 后台运行、未读与记忆 |
| [测试](./steward-verification.md) | 16 测试 |

## 0. 范围

- 已有：入口与名字、浮起的管家卡片（2026-11-25 前是右侧停靠面板）、整页对话（会话列表、改名、删除）、流式回答与过程条目、结束说明（重试、继续）、模型菜单、
  未配置引导、设置页的 Agent 栏目（名字、模型与检测、访问令牌、管理员的成员开关与内网地址放行）；C5 起有输入框上方的“正在看/正在播放”标签
  与随消息发送的页面上下文，播放、播放历史、收藏与歌单工具的过程条目，以及这些工具结束后的个人数据刷新；
  C6 起有修改方案卡片（逐项确认、结果与撤销、刷新后恢复、作废与过期）、输入框下的模式按钮与菜单（Assistant、Operator）、
  曲库与艺人治理工具的过程条目与查询失效，以及操作记录页的来源标签（见[第 11 节](./steward-review-guidelines.md#11-修改方案与模式c6)）；
  C7 起有审查结果（审查中、按项的状态与理由、撤销、转人工的确认、审查不可用后的重新审查与自己确认）、模式菜单里的 Steward、设置里的审查模型、
  模型菜单里标出审查模型、会话列表的“N 项等你确认”与“审查中”，以及操作记录的“管家（审查通过）”（见[第 12 节](./steward-review-guidelines.md#12-审查c7)）；
  C8 起有设置里的“联网搜索”一组（来源、SearXNG 地址、Tavily 密钥、测试搜索）、检测结果里的“自带搜索”、接口类型 Responses，
  联网四个工具与模型自带搜索的过程条目，以及回答下面的来源列表（见[第 13 节](./steward-review-guidelines.md#13-联网c8)）；
  C10 起运行不随连接停止：断线自动接回、打开或刷新正在运行的会话时接回、任何标签页都能停止，会话列表的运行中、等待确认与有新回答三种标记，
  入口的提示点，“管家已将部分对话整理为摘要”一行，设置里的“记忆”一组，以及记忆三个工具的过程条目（见[第 14 节](./steward-review-guidelines.md#14-后台运行未读与记忆c10)）。
- 没有（后端也没有）：审查模型用另一个端点、跨服务重启接回运行、摘要正文的显示、
  展开工具条目看原始输入输出、在对话里显示历史消息带过的上下文、浏览器通知。不做禁用占位。

## 1. 目录与两个公开入口

```text
features/steward/
├── index.ts          # 轻量入口：外壳、路由与运行时直接导入
├── chat.ts           # 对话界面入口：StewardPanel、StewardPage，按需加载
├── api/              # decoders.ts（设置、探测、会话、消息、运行事件、方案、管理员、令牌）、endpoints.ts
├── run/              # reduce.ts（事件与落库消息 → 回合）、run-store.ts（进行中的运行，C10 起含接回）、plan-store.ts（方案的界面状态，C6）、review-store.ts（审查的界面状态，C7）、refresh.ts、viewing.ts（正停在哪些会话里，C10）
├── dock-store.ts     # 面板状态、草稿、草稿里点掉的上下文标签、对话区提示、空白新对话预选的模型与模式
├── context/          # context.ts（上下文的形状、点掉与截断规则）、host.tsx（app 传进来的页面、播放与刷新）、context-chips.tsx（标签行）
├── hooks/            # use-steward-settings、use-conversations、use-run、use-plans（C6；C7 加重新审查与审查的快照）、use-agent-settings、use-access-tokens、use-memories（C10）
├── tool-labels.ts    # 工具的中文名、图标、主要参数、结果说明、失败短语与会改动的数据
├── plan-text.ts      # 方案卡片的字段名、旧值新值与依据来源的文字（C6）
├── components/       # 面板、整页、对话区、回合、过程、回答（Markdown）、来源列表（C8）、结束说明、输入框、模式与模型菜单、方案卡片、审查结果（C7）、会话列表、令牌（C3）
└── settings/         # Agent 栏目：名字、模型与检测结果、联网搜索（C8）、记忆（C10）、成员段、文案
```

- `index.ts` 只导出外壳与路由需要的东西：`useStewardEntry`、`DEFAULT_STEWARD_NAME`、`useDockState`、`setDockOpen`、`toggleDock`、
  `preferBlankConversation`、`resetStewardState`（`resetRuns`、`resetPlans`、`resetReviews`、`resetDock`）、`AgentSettings`，以及 C5 的 `StewardHostProvider` 与上下文类型（见[第 5 节](./steward-run-guidelines.md#5-页面上下文与个人数据刷新c5)）。侧栏、标签栏、外壳与 `app/runtime.ts` 静态导入它；
  `package.json` 的 `sideEffects` 让没用到的导出（`AgentSettings`）不进首屏。
- `chat.ts` 导出 `StewardPanel` 与 `StewardPage`。外壳用 `React.lazy(() => import("../../features/steward/chat"))` 加载面板，
  路由用 `lazyRouteComponent(() => import("./routes/steward-page"))` 加载整页。分成两个入口，是因为同一个模块既被静态导入又被动态导入时
  不会单独成块：对话界面与 Markdown 依赖要等第一次打开面板或整页才下载。
- `features/steward` 只导入 `auth` 的公开入口与 `shared`，不导入其他 feature：页面、播放与别的 feature 的查询键由 app 经 `StewardHostProvider` 传入（[第 5 节](./steward-run-guidelines.md#5-页面上下文与个人数据刷新c5)）。

## 7. 入口与名字

- `useStewardEntry()`：设置查询（`GET /me/steward/settings`）读到了才显示入口；读取失败、还没读到、或是 `403 steward_disabled`
  （包括之前读到过、重读时被拒）都不显示。名字取 `display_name`，空时是“管家”。侧栏、标签栏、面板标题与输入框提示都取这里，
  设置页保存后直接写设置缓存，不刷新就变。`configured` 是 `readinessOf` 不为 `not_configured`（密钥要重填、模型不支持工具也算接上）；
  窄屏标签栏只在 `available && (configured || unread > 0)` 时占一格，侧栏入口不看 `configured`（没接上时从侧栏或设置进入引导页）。
- 侧栏“聆听”里管家排在艺人之后（`app/shell/nav-items.ts` 的 `steward` 项，`visibleNavGroups(role, {steward})`）：在别的页面上是
  开合面板的按钮（`aria-expanded`、`aria-controls="steward-dock"`，`id="steward-entry"`），在整页对话里是指向 `/steward` 的当前项链接。
  图标是 `nav-items.ts` 的 `StewardIcon`（lucide `Loader`，对应原型的八道光芒），侧栏与标签栏共用。
- 窄屏标签栏第五项在“艺人”与“我的”之间（`app/shell/tab-bar.tsx`），链接到 `/steward`，名字过长时省略。
- 提示点（C10）：`useStewardEntry().unread` 取设置的 `unread_conversation_count`（缺省为 0），大于 0 时侧栏入口名字右侧、标签栏图标右上角各有一个强调色圆点（`aria-hidden`），
  数量经 `aria-describedby` 指向的隐藏文字说明，入口的可访问名称不变。
- 状态记号（2026-12-03，`hooks/use-steward-activity.ts` 的 `useStewardActivity`，`app/shell/steward-marks.tsx`）：顶栏按钮与标签栏管家项显示 `running`（本页有运行，或会话列表里有 `status`/`run_status` 为 running 的）——外圈转动的金色弧线，
  减少动态效果时静止整圈；`awaiting`（会话列表 `pending_item_count` 之和，只知道 `run_status` 为 awaiting_confirmation 的算 1）——右上角数字；`unread`——右上角圆点，数字优先。
  说明文字是 `stewardStatusText`（“正在回答；N 项修改等你确认；N 个对话有新回答”中存在的几项）。会话列表查询只在 `available && configured` 时启用，沿用列表现有的刷新时机，不轮询。
  不为它轮询：运行结束（`refreshAfterRun`）、打开会话标记已读后（`useMarkRead`）与窗口重新聚焦时随设置查询重读。
- 管理列表交给管家（`components/handoff-button.tsx` 的 `StewardHandoffButton`，从 steward 公开入口导出）：放在元数据页“待处理 / 已核对”分段右边、
  外部匹配“有冲突”的类别筛选右边、待认领与重复艺人列表头部；放宽匹配、模型修正标签没有入口。`available && configured` 才渲染；`count` 为 0 或还没读到时停用（文字按钮带
  `tooltip`，悬停说明“列表是空的”“正在读取列表”）。点击：`startBlankConversation()` → `saveDraft("new", 提示词)` → 宽屏 `setDockOpen(true, {focus: true})`，
  窄屏（<768px，没有面板）转到 `/steward` 整页、不自动聚焦。提示词只说哪个页面的哪个列表并带当前类别（“处理元数据页待处理的问题（类别：归组冲突）”），
  不列具体项，由管家按内置技能 `admin-queues` 自己查；不自动发出。按钮带 `data-steward-handoff`，外壳据此认出焦点来源。
- 交给管家的动作是 `useStewardHandoff()`（同文件导出）：`(prompt, topic?) => void`，上面的按钮与“关于”页共用。“关于”页反馈组的“通过{管家名}报告问题”（2026-12-09，
  `insights/components/about-settings.tsx` 的 `StewardReportRow`）只对管理员、且 `available && configured` 时渲染，排在 GitHub“反馈问题”前；
  提示词 `handoffPrompts.reportIssue`（“我遇到了一个问题，请调查原因并写问题报告。情况是：”），后面由用户写情况再发送。管家按问题报告流程（第 15 节）查重、写报告，用户审阅后在 GitHub 提交。
- 用 AI 生成歌单（`components/generate-playlist-button.tsx` 的 `StewardPlaylistButton`，2026-12-09）：放在歌单列表头部与空状态（经 personal 的 `generate` 插槽），星标图标按钮，读屏名与提示“用 AI 生成歌单”。
  `available` 就显示（没配置模型时打开后是引导）。点击：`useStewardHandoff()` 传入“帮我生成一个歌单：”和主题 `"playlist"`。选歌规则在成员技能 `playlist-generation` 里，提示词不另写。

## 8. 面板（`app/shell/app-shell.tsx`、`dock-store.ts`、`components/panel.tsx`）

- 面板状态在 `dock-store.ts`：`open` 记在 localStorage（`roomusic.steward.dock-open`）；`conversationId`（只记读取成功过的会话）、
  `newModel`（空白新对话预选的模型）、`blankIntent`、`focusPending` 只在内存。草稿与对话区提示按会话 ID（空白新对话用 `"new"`）存在同一个
  模块里，可订阅（`useDraft`、`useViewNotice`）：新对话创建后对话区按新会话重新挂载，开流前失败写回的文字与提示照样显示。
- 断点（外壳样式表，`--layout-steward-width` 390px）：≥768px 面板是浮在主内容右侧的卡片（12px 圆角、细边框、`--shadow-lg`，
  上沿在顶栏下方、下沿在播放栏上方各留 12px，打开时 240ms 从右侧滑入，减少动态效果时没有），不加遮罩、不挤占内容；焦点在卡片里时按 Esc 收起；焦点在面板外时 Esc 归页面自己（提示、专辑详情等），输入法组合中的 Esc、菜单与对话框已处理的 Esc
  也不算；<768px 不渲染面板。整页对话（`/steward*`）里不渲染面板。
- 焦点：由用户点顶栏的管家按钮打开时（`toggleDock` 设 `focusPending`），内容就绪后焦点移进输入框，没有输入框时移到面板本身；就绪前用户已把焦点挪去别处
  （外壳传入的 `canTakeFocus`：焦点不在管家按钮、不在 `[data-steward-handoff]` 的交给管家按钮，也不在 `body`）就不移；移进输入框时光标放在末尾（接着写预填的提示）。页面载入时按记住的开关打开的不移焦点。收起（“收起”按钮、Esc）后焦点回到
  顶栏的管家按钮 `#steward-entry`（`app/shell/top-bar.tsx`）。
- 面板标题栏：名字与当前对话标题是一个下拉按钮（`components/conversation-switcher.tsx`，`useMenu`），列出 `groupSessions` 排好的最近 8 个对话（组名是菜单组标题，状态文字是项右侧的 hint，当前项打勾），
  最后“全部对话”走“展开到整页”同一逻辑；选一项 `setDockConversation(id)` 并 `requestDockFocus()`，新会话就绪后焦点回到输入框。右侧新对话、展开到整页（同时收起面板）、收起。记着的会话读到 404 时回到空白新对话。
- 拖宽（`app/shell/dock-resizer.tsx`）：卡片左边缘 8px 的 `role="separator"`（`aria-valuemin/max/now`，读屏名“调整管家卡片宽度”），指针拖动（`setPointerCapture`，向左变宽）、方向键 ±10px、Home/End 到 360/560；
  `dock-store` 的 `width` 记在 localStorage `roomusic.steward.dock-width`（读不到或越界时用默认），`setDockWidth` 夹在 `DOCK_WIDTH_MIN/MAX`；外壳把它写成 `.dock` 的 `--steward-dock-width`，窗口放不下时仍按 `min()` 收窄。拖动中 `body[data-resizing]` 禁止选中文字。
- `dock-store` 的 `newTopic`：空白新对话的用途，目前只有 `"playlist"`；`startBlankConversation(topic)` 设置，打开某个会话、另开普通新对话或 `resetDock` 时清掉。
- 空白对话（`components/suggestions.tsx`）：`suggestionsOf(page, topic)` 在 `topic` 为 playlist 时不论页面都给四个生成歌单的例子（`/me/playlists` 也是这四条），其余按页面类型与路径给建议（管理列表的句子取 `handoff-prompts.ts` 的 `handoffPrompts`，与 `StewardHandoffButton` 同源；`/inbox` 用 `handoffPrompts.inbox`），
  `EmptyConversation` 渲染名字、一句说明与建议按钮；点了 `flushSync(saveDraft)` 后聚焦输入框（`Composer` 的 `inputRef`）、光标在末尾，不发请求。未配置时仍是引导，不显示建议。

## 9. 整页与 `/steward` 的去向（`components/steward-page.tsx`）

- 路由 `/steward` 与 `/steward/$conversationId`（`app/router.tsx`），两条路由之间切换时页面重新挂载。宽屏左边是会话列表（今天、本周、更早；
  有等你确认的对话时顶部单独一组“等你确认”（`groupSessions`）；标题行“对话”右侧是图标按钮“新对话”；每行单行标题，行尾 `SessionMark` 记号（文字见[第 14 节](./steward-review-guidelines.md#14-后台运行未读与记忆c10)，给读屏）；每项“更多”里改名、删除，悬停或聚焦时盖在记号的位置），右边是对话；<768px 两者分两屏，标题栏左侧“全部对话”切到列表。
- `/steward` 依次转到：面板记着的会话 → 列表里最近的会话 → 空白新对话。用户在应用里要的是空白新对话时设 `blankIntent`，不再转到最近的会话：
  “新对话”按钮与展开空白面板调用 `startBlankConversation`，标签栏调用 `preferBlankConversation`（面板记着会话时仍转到它），记着的会话 404 时同样。
  `blankIntent` 在打开某个会话后清掉，刷新后不存在，所以刷新或直接打开 `/steward` 会到最近的会话。
- 地址里的会话读取成功才记进面板状态；不存在或非法的 ID 显示“这个对话不存在或已经删除”，不记。删除正在回答的会话时确认框改成“停止回答”。
- 空白新对话发第一条消息时才创建会话（预选了模型就随后 `PATCH`；`PATCH` 失败时仍换到建好的会话，消息不发、文字留着、提示模型没有切换成功）。
- 成员开关关闭（设置查询是 `steward_disabled`，旧数据还在也一样）时整页只有说明。

## 10. 设置页 Agent 栏目（`settings/`、`app/routes/agent-settings-page.tsx`）

- `/settings/agent`，所有登录用户都有；`/settings/tokens` 经根路由的旧地址重定向到它（`settings-sections.ts` 的栏目名是“Agent”）。
- 名字：保存只提交 `{display_name}`，“恢复为‘管家’”提交空字符串，最多 20 个 Unicode 字符。
- 模型：地址与密钥只经“检测”保存（探测接口成功即保存），对话模型另有“保存”（只提交 `{model}`）。审查模型（C7）在对话模型下面，同样可选检测到的模型或直接填写，
  “保存”只提交 `{review_model}`；留空（占位“与对话模型相同”）提交空字符串，说明写明两者相同时审查的独立性有限。思考强度（第六轮）紧跟在对话模型下面，
  是“低 / 中 / 高”的分段选择，选中即保存（只提交 `{reasoning_effort}`），默认中；管家对话、审查、自动整理与试填共用这一档。检测结论 `probe_result.reasoning_effort`
  为 `unsupported` 时，说明末尾写“当前模型不支持，已忽略。”，检测结果里另有“思考强度”一行（“可以调节”或“不支持，已忽略”，没有修改菜单）。检测进行中（`useProbePending`，按 mutation key 判断）
  同一栏的改名保存、模型保存、清除、更换与“修改”都停用。
- 密钥：输入值只在 `AgentModel` 的组件 state 里；提交检测时放进一个 ref，由 `useProbeSettings` 的 `mutationFn` 取用，检测结束（成功或失败）就清掉，
  不进 mutation 的 `variables` 与任何浏览器存储；检测成功后清空输入框。密钥用密钥框 `SecretField`（2026-11-29）：已存时显示掩码与末四位，点框（“更换模型密钥”）就地换成输入框，输入框属于检测表单，由“检测”保存，框内没有 ✓；框内清除图标“清除模型密钥”（`{key: null}`）；`key_needs_reentry` 时
  提示重新填写，同样可以清除。已存密钥时把地址改成别的主机或端口（`authorityOf`，与后端 `endpointAuthority` 同一规则），密钥一行换成输入框并说明
  要重新填写，留空表示这个地址不需要密钥（后端会清掉旧密钥，合同 4.2 规则 1）；只改路径时沿用已存密钥。
- 检测结果：“修改”写 `overrides`（在已有覆盖项上整体替换），改过的标“手动修改”，可以“改回检测结果”（去掉这一项）。改接口类型、换地址或清除、更换
  密钥后，后端清掉检测结论（规则 2）；`probe_result` 为空但协议或覆盖项不为空时只渲染“接口类型”一行（仍可修改、改回），并提示之前的检测结论已作废、
  需要重新检测。检测失败时显示本次报告（标注没有保存）与每一步失败的原因，原设置不变；保存模型或清除密钥时这份报告一起清掉。
  `egress_denied` 时说明成员只能用公网地址、需要管理员放行。
- 保存、检测得到 `403 steward_disabled` 时让设置查询失效，栏目随即切到说明。
- 记忆（C10，`settings/agent-memories.tsx`）排在联网搜索之后、访问令牌之前，见[第 14 节](./steward-review-guidelines.md#14-后台运行未读与记忆c10)。
- 访问令牌：C3 的 `AccessTokens` 原样放在这一栏。成员开关关闭时成员看到说明，名字与模型不显示，记忆与令牌两组保留（记忆可以查看与删除、不能添加与修改；令牌按 C3 合同仍能查看与吊销，不能新建）。
- 成员段只对管理员渲染：成员开关（`/admin/steward/settings`）与“成员可以连接的内网地址”（`/admin/steward/egress-allowlist` 的列表、添加、移除）。

## 15. 问题报告（2026-12-07，`report/`）

后端合同见[问题报告合同](../backend/steward-report-contracts.md)，界面依据 ADR 0005 第 3 节“问题报告”与 ADR 0006 第 9 节。

- 卡片来源：`thread.tsx` 的 `reportsOf(turn)` 取本回合 `file_issue_report` 调用的输出（`reportOf(output)` 解码），在回答之后渲染 `ReportCard`；待处理页的 `report-pane.tsx` 用同一张卡片，
  上方是“后台调查 · 时间”与“调查过程”链接。卡片数据经 `useReport(snapshot, onChanged)` 放进 `stewardKeys.report(id)`，工具输出作 `initialData`（`initialDataUpdatedAt: 0`，打开即重读），
  `opened`、`closed` 两个 mutation 用接口返回值更新缓存。
- 按结论显示：
  - `bug`：标题旁“将公开”；逐栏列出模板各栏（诊断信息默认折叠）、可能重复的 issue；“在 GitHub 上提交”打开预填链接并调用 `POST …/opened`，打开过之后显示时间、“再次打开”（不再记录）与“关闭报告”；“不提交”关闭；“复制完整内容”给 `issueText(body)`。
  - `environment`：没有公开标记与 GitHub 按钮。`fix.kind` 为 `in_app` 时把 `changes` 里“名称：现值 → 新值”拆成删除线与新值（`changeOf`，拆不开按原文），按钮“按方案修复”；
    `on_server` 列出步骤与可复制的命令，按钮“已处理，重新检查”；`rechecked_at` 有值而仍未关闭时提示“复查未通过”。
  - `undetermined`：只有“发生了什么”等文字与“关闭”。
  - 已关闭的卡片没有操作按钮；`rechecked_at === closed_at` 时写“复查通过，已关闭”。
- 续聊按钮不自动发送：`saveDraft(conversationId, 固定文字)` 预填输入框后跳到 `/steward/$conversationId`，用户可补充再发。
- 预填链接（`issue-link.ts`）：`https://github.com/qlqqs/ROOMusic/issues/new?template=bug_report.yml`，栏位 id 与模板一致（`title`、`version`、`what-happened`、`steps`、`request-id`、`diagnostics`、`environment`），
  空栏不带；使用环境末尾附双语生成说明。链接上限 `MAX_ISSUE_URL_LENGTH = 7500`，超长时依次截短诊断信息、复现步骤、发生了什么（按编码后长度二分，截在字符边界，末尾带截短说明），卡片提示用复制的完整内容粘贴。
- 标题是公开内容，完整显示、换行，不截断；卡片用容器查询，窄于 420px 时各栏改为上下排列。
- 会话类型 `diagnosis`：解码器接受，`steward-page.tsx` 的会话列表只列 `chat`，打开调查会话时标题旁显示“问题调查”。
  “设置 → 后台处理”的后台会话列表（`decodeCurationConversationPage`）同时列 `curation` 与 `diagnosis`，`kind` 接受这两种，`mode` 接受全部管家模式（`stewardModes`）。
- 待处理页：分类 `report`（Bug 图标），只列后台调查且 `state=ready` 的报告；复查未通过的行带标记。
