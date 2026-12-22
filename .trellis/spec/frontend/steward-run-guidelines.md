# 管家的前端约定：运行与显示

> 从[管家的前端约定](./steward-guidelines.md)拆出，章节编号不变。

## 2. 运行状态（`run/run-store.ts`）

- 进行中的运行放在模块级 store，不放在组件里：发消息与继续由 store 发起请求并读流，切页面、面板与整页互换都不打断（R6）。
  组件经 `hooks/use-run.tsx` 的 `useThread`、`useRunningConversations`、`useRunDetached` 订阅，它们用 `useSyncExternalStore(subscribeRuns, …)` 只取自己要的那一项。
  C10 起 store 由 `createRunStore()` 建出，模块导出其中一个实例的方法（`startRun`、`attachRun`、`stopRun`、`resetRuns`）；测试另建实例模拟两个标签页。
  接回、断线重连、`lastSeq`、`detached` 与停止的新语义见[第 14 节](./steward-review-guidelines.md#14-后台运行未读与记忆c10)；本节其余描述仍适用。
- 快照 `{runs, ends}` 按会话 ID 存，每次变化换新的 `Map`：
  - `runs`：`{userText, baseSequence, view, phase}`。`userText` 为 `null` 是继续（不追加用户消息）；`baseSequence` 是开始时
    已落库的最后一条消息序号；`phase` 是 `running`、`stopping`、`settling`。
  - `ends`：最近一次运行怎么结束的（`done` 事件、`disconnected`、`request_failed`），下一次运行开始时清掉；只在内存里。
- 发起：`startRun({conversationId, text, baseSequence, context, refresh, onToolFinished})`，同一会话已有运行时不再发起。返回的 Promise 在流开起来
  （`{started: true}`）或开流前失败（带 `ApiFailure`）时完成，调用方据此把草稿放回输入框；之后的读流在后台继续。
  `context` 是随消息发的页面上下文（`null` 时请求体里没有这个字段）；继续（`text` 为 `null`）没有请求体、不带上下文——后端的继续接口不接受 `context`
  （带了 `400`），原用户消息的上下文保持发送时的样子，所以调用方继续时传 `null`。每收到一个 `tool_finished`，按 `call_id` 找到工具名调用 `onToolFinished`。
  `useStartRun(conversationId, text, baseSequence, context, decision?)` 包了一层：传入重读会话与列表的 `refresh`、按 `toolDataScopeOf` 刷新数据的 `onToolFinished`、
  把运行里的 `plan` 事件记进方案 store 的 `onPlan`，开流前得到 `403 steward_disabled` 时让设置查询失效。
- 确认方案（C6）：`startRun` 的 `decision: {planId, body, seed}` 走确认接口（`openDecision`，响应是 SSE），`text` 为 `null`，并进最后一个回合；
  运行从 `seed`（方案项对应的等待确认条目）开始，确认后执行方案项的 `tool_started`、`tool_finished` 按 `call_id` 落在这些条目上。
  开流前被拒绝时不记 `ends`（`request_failed`），由方案卡片就地说明；仍会重读会话（摘要不一致时卡片随之换成新的内容）。
- 结束后以落库为准：收到 `done`（或重新接回也没接上）后 `phase` 变成 `settling`、记下结束信息，调用 `refresh`（`run/refresh.ts` 的 `refreshAfterRun`：
  用户还停在这个会话里时先标记已读，再让该会话、列表与设置的查询失效并等它们重读），完成后从 `runs` 移除。运行期间重读会话时，对话区只取 `sequence <= baseSequence`
  的消息，之后的部分由运行自己显示，不会重复。
- 停止：`stopRun` 只调用取消接口，服务端结束运行后每条接着的连接都收到同一个 `done`（会话已释放，重读到的是空闲）；取消接口失败或回答
  `{cancelled: false}`（done 正在路上）时回到 `running`，不断开连接（C10：断开不会停止服务端的运行）。本页没有这次运行时只调用取消接口。
- 登出与换用户：`app/runtime.ts` 在 `session.onEnded` 与 `dispose` 里调用 `resetStewardState()`，即 `resetRuns()`（中止所有请求、
  清空快照）加 `resetDock()`（清掉会话 ID、草稿、提示、预选模型）。`run-store` 与 `dock-store` 各有一个模块级 `epoch`：`resetRuns`、
  `resetDock` 递增它，异步操作开始时记下，返回后不一致就不再写入。发送（`components/conversation-view.tsx` 的 `send`）在建会话、
  写入预选模型、开流前被拒绝之后都先核对 `dockEpoch()`：请求得到 401 时会话边界先清空这里，旧用户的草稿与提示不能留给下一个登录的人。

- 运行中插话（2026-12-03）：
  - 解码：`input_queued {queued}`、`input_withdrawn {queued_id}`、`input_accepted {step, queued_id, message_id}`、`input_returned {queued_ids}`；接口 `queueMessage`（`202 {queued}`）与 `withdrawQueuedMessage`（`204`）。
  - 归并：`RunView.queued` 是待并入的插话，`RunView.accepted` 记下每条并入发生在第几步之后、当时已有的条目与来源数；`runSegmentsOf` 据此把一次运行切成几段，
    `threadOf` 让第一段照旧（发消息是新回合、继续并进最后一个回合），其余每段是以插话开头的新回合，key 是它落库的消息 ID，刷新后与落库还原的回合一致。
    `ThreadView.queued` 是还没并入的插话（`history_gap` 时为空）。
  - 发送（`conversation-view.tsx` 的 `send`）：本页运行在 `running` 且不是后台整理会话时走 `queueRunMessage`，先按接口的响应放进队列，事件再到不重复；
    `409 not_running`（回答刚好结束）或本页在停止、收尾时，`whenRunSettled` 等运行收尾完，再用缓存里会话的最后序号（`useCachedLastSequence`）按普通消息发。
    其他拒绝把文字放回输入框并就地说明（`queue_full` 写“最多同时等 5 条插话……”）。
  - 撤回：插话气泡左边的撤回键调用 `withdrawRunMessage`，成功后文字接回输入框（`appendDraft`，换行分隔）；`already_accepted` 不做什么（它随即成为新回合），不在队列里时移除气泡。
  - 未送达：`input_returned` 或流断了、最后没接上时本地还有待并入的，run-store 调 `onReturned`，`useRunCallbacks` 把文字按顺序接回这个会话的输入框并弹顶部提示“插话没有送达，已放回输入框”（每个打开这个会话的标签页都放回）。
  - 输入框：运行中停止键旁保留发送键（读屏名“插话”），回车即插话；提示行写“回答时也能接着说，管家会在下一步开始前看到”。后台整理会话运行时只有停止键。
  - 气泡（`thread.tsx` 的 `QueuedMessage`）：用户的话的样子，虚线边、次要色，时钟图标（读屏名“待并入”），排在回合之后、接回提示与结束说明之前。

## 3. 归并与显示（`run/reduce.ts`）

- 流式事件与已落库消息归并成同一种结构：`Turn = {key, userText, items, texts}`，`items` 是所有步骤的工具调用，`texts` 是各步文字。
  `applyRunEvent` 处理事件，`turnsFromMessages` 还原落库消息（助手消息里 `tool_call` 块与 `tool_calls` 按下标对上），两者显示一致。
- `StepItem.status` 多一种 `awaiting_confirmation`（C6）：后端先为方案里的调用发 `tool_started` 再发 `plan`，`plan` 事件把这些条目原地改成等待确认（`executed` 为假，没有的补上），落库的调用记录也可能是这个状态；
  过程里写“等你确认”，回合里什么也没执行、只有等确认的修改时摘要写“N 项修改等你确认”。`StepItem.textsBefore` 是回合里排在这次调用之前的文字段数
  （流式取事件的 `step`，没有 `step` 时取当时的段数；落库取所在助手消息之后的段数），方案卡片据此排在提出它的那段文字之后、确认后的回答之前。
- 继续或确认并进最后一个回合时（`threadOf`），运行里与落库同一 `callId` 的条目用运行里的状态原地替换（保留落库的 `textsBefore`），新的条目排在后面。
- `StepItem.executed`：流式收到的都算执行过；落库的以 `duration_ms` 非空为准（因 `token_limit` 或取消没执行的、中断的都没有耗时）。
  摘要“查了 N 处资料，用时 X”只数执行过的只读调用（改动类是 `toolWritesOf` 或条目带 `write`）；没有只读调用时只写“用时 X”，还没有耗时数据时退回“做了 N 步”。
  收起时执行过的改动类调用各占一行露在摘要下面（展开后不重复），已放进方案卡片、审查结果的调用（本回合方案项的 `call_id`）不露出（`components/steps.tsx`，2026-12-03）。
- 过程里的话（2026-12-03，`narrationIndexesOf(turn, placedCallIds)`）：第 i 段文字之后还有执行过、不在等确认、不是提问（`ask_user`）、不属于已放置方案的调用时，它是过程里的话，
  不进回答区，展开过程后按时间夹在条目之间（`plainTextOf` 取纯文本，小圆点加次要色）；模型自带搜索（`NATIVE_SEARCH`）发生在它那一步文字之前，按 `textsBefore - 1` 算位置。
  运行中同样适用：一段文字之后出现了工具调用，它就从回答区移进过程。
- 等回答的提问（2026-12-03）：`pendingQuestionOf(turns)` 取最后一个回合的最后一道题；会话可作答（已配置、不是空白新对话、不是后台整理）且不在回答中时，`ConversationView` 把它作为 `Composer` 的 `above` 贴在输入框正上方（`.above` 最高 45vh、内部滚动），
  `Thread` 的 `dockedQuestion` 让对话里不再重复它；回答之后它回到对话里作为只读记录。
- `RunView.waiting`：刚开始或这一步的工具都执行完时为真，界面显示“正在想…”；收到文字、有工具在执行、`done` 后为假。
- `hooks/use-run.tsx` 的 `threadOf` 组合落库内容与运行：发消息是新回合，继续并进最后一个回合；`canContinue` 只在本页没有运行、
  会话空闲、最后一条落库消息是 `user` 或 `tool`（`isIncomplete`），或有已确认但没执行完的方案（`unfinishedPlans`，C6）时为真，
  结束说明的“重试”“继续”只在这时出现（有没执行完的方案时由方案卡片给“继续”），避免 `409 nothing_to_continue`。
  以 `context_limit` 结束时显示服务端提供的具体原因；旧事件缺少说明时采用中性的输入过长提示。
- 进度与用量（2026-12-03）：
  - `RunView.startedAt`（`run_started`）、`step`（收到的最大步数，插话并入后不回退）、`usages`（按步记下 `usage` 事件，含缓存读取、推理）；
    进行中的过程展开，第一行是 `RunProgress`：转圈加“第 N 步，已用 m:ss”，每秒刷新，从服务端开始时间算起，刷新或接回后接着算；没有开始时间时只写第几步。正在执行的条目图标换成转圈，`waiting` 时末尾一行“正在想…”（都在过程里，不再单独占行）。
  - 收起后的“用时”是回合的实际等待时间（`turnElapsedMs`：用户消息到这一回合最后一条消息的落库时间），不再是各条目耗时之和；什么都没执行（只有等确认的修改）时不写用时。
  - 回合末尾一行（`thread.module.css` 的 `.tail`）：左边是来源，右边是 `TurnUsage`：14px 圆环（`components/usage-ring.tsx`，这一轮最后一步的输入 ÷ 上下文长度，≥80% 警示色；读屏名“本轮用量”），悬停提示、点击展开各行：输入（不含缓存）、输出（推理）、缓存读取（命中率 = 缓存读取 ÷ 全部输入）、缓存创建、上下文占用（最后一步的输入 ÷ 当前模型的 `context_length`，不知道时按 272K）；照 sub2api 拆开，输入、缓存读取、缓存创建之和是接口的输入，未知的缓存项不写；输入区的上下文圆环面板同样分“上一轮输入（不含缓存）”“上一轮缓存读取”“上一轮缓存创建”（2026-12-04）；
    计数用 `formatTokens`（K、M、B，见界面用语规范第 4 节）；用量全未知的回合不显示，未知的部分省略。落库的回合取各助手消息的用量，进行中取 `usage` 事件。
  - 回答好了的提示（`hooks/use-run.tsx` 的 `answeredUnseen`）：以完成、等回答、等确认结束，会话没打开（`viewing`）或页面在后台，并且不是后台整理会话时，弹“{名字}回答好了”，“查看”在面板（宽屏且不在整页对话）或整页里打开它。
  - 步数用完的说明用 `done.end.step_limit`：“一次回答最多请求模型 N 次。”，没有值时不写这一句。
- 工具条目（`tool-labels.ts`，[后端工具清单](../backend/steward-tool-contracts.md#3-工具清单)与 C6 的全部工具）：每个工具有中文名与 lucide 图标；未登记的工具名原样显示（扳手图标）。
  - 选歌与草稿（只读，2026-12-09）：`list_sound_tags`“查看声音标签”、`find_tracks`“按条件筛选曲目”（结果写 `matched_count` 首）、`similar_tracks`“找相似曲目”（写返回的首数）、`draft_playlist`“生成歌单草稿”（参数是标题，结果写 `track_count` 首）。
  - 主要参数 `toolArgumentOf(name, input, output)`：先用工具自己的规则——`control_playback`、`edit_queue` 的 `action`，`play_tracks` 的 `placement`，
    `set_play_mode` 的 `mode`，`set_device_volume` 的音量（`volume` 0–1 写成百分比，`muted`），`list_favorites`、`set_favorite` 的 `kind`，
    `create_playlist`、`rename_playlist` 的 `name`；C6 的 `correct_release` 写改了哪些字段（“标题、年份”），`change_release_group` 的 `action`，
    `set_default_release` 的 `release_id` 为 null 时“改回自动选择”，`review_release_issue` 的 `action`，`rename_artist` 的新名字或“改回最常见的写法”，
    `ignore_artist_candidate` 的 `ignored`；取不到时用通用规则：输入的 `q`，或结果里 `title`、`name`、`representative.title`、
    `artist.name`、`playlist.name`、`track.title`。
  - 右侧 `toolResultOf`：改动类工具的结果说明（`set_favorite` 按 `favorited` 写“已收藏/已取消收藏”，`play_tracks`、`add_playlist_tracks` 按 `track_ids`
    写“N 首”，歌单与历史的其他写入写“已新建”“已改名”“已删除”“已移除”“已移动”，治理工具写“已修改”“已调整”“已设定”“已核对”“已认领”“已合并”“已拆开”“已改名”“已忽略”“已撤销”），其余是数量（`pagination.total` 或 `items.length`，按工具的单位）。
  - 失败按 `error_code`：“没找到”“没有权限”“已停止”“没有完成”“没有执行”（`token_limit`）、“分区不在线”（`zone_offline`）、
    “没有可用的输出”（`renderer_unavailable`）、“内容已被改过”（`revision_conflict`）、“你没有选这一项”（`declined_by_user`）、“没有执行”（`not_executed`，与 `token_limit` 同一短语）、“队列已满”（`queue_full`）、“这个设备的音量不能调”（`volume_fixed`）、
    “歌单数量已到上限”（`playlist_limit_reached`）、“歌单曲目已到上限”（`playlist_track_limit_reached`）、“没有可播放的曲目”（`no_playable_tracks`），其余“失败”。
  - 曲库与个人数据里的文字只按文本节点渲染。
  - 读过图片的 `read_library_file`（输出带 `image.root_id` 与 `image.path`，`toolImageOf`）在条目下显示 48px 缩略图，`src` 是管理员接口
    `GET /api/v1/library-roots/{id}/image?path=`，`alt` 写文件名（内嵌封面写“<文件名> 的内嵌封面”），加载失败就不显示；进行中、失败的条目不显示。

## 4. 接口与流

- SSE 的按行解析在 `shared/lib/sse.ts` 的 `SseParser`，播放区事件流（`features/player/zones/event-stream.ts`）与管家共用。
- `shared/api` 的 `apiStream` 接受 `method: "POST"` 与 `body`：`endpoints.ts` 的 `openRun` 用它发消息与继续，`openDecision` 用它确认方案（C6）；开流前的拒绝按错误信封抛出
  `ApiError`，401 照常通知会话边界。运行事件由 `decodeRunEvent(event, data)` 解码，不认识的事件名丢掉，解不了的事件跳过。
  C6 的形状假设集中在 `decoders.ts`：`plan` 事件是 `{type, step?, plan}`；方案是 `{plan_id, digest, expires_at, status?, items}`，方案项
  `{id, call_id, tool, target, changes:[{field, before, after}], revertible, basis?, decision?, operation_id?}`；会话详情多 `pending_plan`（可空）与 `plans`（全部方案）；
  确认后执行方案项的 `tool_started`、`tool_finished` 没有 `step`；已执行项的操作记录取工具输出的 `operation_id`（`operationIdOf`）。
- 会话 `status: "running"` 但本页没有运行时不再轮询（C10）：对话区接回这次运行（[第 14 节](./steward-review-guidelines.md#14-后台运行未读与记忆c10)）；接回之前与接不回来时输入框不能发送，
  接不回来时提示“没能接上这次回答的进度，可以刷新页面查看最新的结果。”。
- `apiStream` 另接受 `lastEventId`（写 `Last-Event-ID` 头），`204` 原样返回给调用方（接回时没有这次运行的事件）。
- `ApiError.body`（`shared/api/errors.ts`，取用 `errorBodyOf`）：http 失败时的整个 JSON 响应体。只给知道这个接口合同的调用方，
  用自己的解码器读错误信封旁边的字段；目前只有检测失败用 `decodeProbeFailure` 取本次的探测报告。网络失败、无效响应时没有响应体。
  显示的文字：检测报告里每一步的 `failure.error.message`（后端已脱敏，最多 500 字）原样列出；`provider_unreachable` 用错误信封的 `message`
  （后端按错误分类给的固定说明）；其他错误码按前端的文案表选择。

## 5. 页面上下文与个人数据刷新（C5）

- 接线：steward 不导入其他 feature，`context/host.tsx` 定义 `StewardHost = {page, playback, refreshData}` 与 `StewardHostProvider`；
  `app/shell/steward-host.tsx` 的 `StewardHostScope` 在 `AppShell` 里挂一次，面板与整页对话都在它下面。`usePageContext`、`usePlaybackContext`
  读这里；没有 provider（单独的组件测试）时两者是 `null`，刷新什么也不做。
- 正在看（`usePageSource`）：`useMatchRoute` 匹配 `/albums/$groupId`（`album`）、`/artists/$artistId`（`artist`）、`/me/playlists/$playlistId`（`playlist`），
  ID 不是 UUID 时不带 ID；标题只从查询缓存取（`useSyncExternalStore` 订阅查询缓存，不发请求）：专辑取 `catalogKeys.group` 的 `representative.title`，
  歌单取 `personalKeys.playlistDetail` 的 `playlist.name`，艺人在 `artistsKeys.details` 下按 ID 找 `artist.name`（键里有目录 epoch）；还没读到时只带路径与 ID。
  其他页面是 `other`，标题是侧栏里的名字（`nav-items.ts` 的 `navLabelOf`），另有“我的”“搜索结果”“设置”；整页对话（`/steward*`）里是 `null`。
- 正在播放（`usePlaybackSource`）：`usePlayerSelector` 分别选出正在控制的分区 ID、设备名（就是分区名）、当前曲目的 ID、标题、艺人与 `status`；
  还没读到分区时是 `null`，分区里没有曲目时只带分区与状态。
- 标签行（`context/context-chips.tsx`）：在输入框里、文字之上（`Composer` 的 `context` 渲染进 `.box`）。图标按 `page.kind`（album `Disc3`、artist `MicVocal`、playlist `ListMusic`、track `Music`、other `FileText`），
  播放是 `AudioLines`、只有分区时 `Speaker`；可见文字只有标题（没有标题时是路径），“正在看：”“正在播放：”“播放设备：”前缀只给读屏，`title` 属性给全文；
  每个标签有“移除“正在看””“移除“正在播放””按钮；没有标签时整行不渲染。标题只按文本节点渲染，过长时省略号。
- 点掉只对当前草稿有效：`dock-store` 按草稿的键（会话 ID 或 `"new"`）记下点掉时那一项的标识（页面是路径，播放是分区 ID 加曲目 ID），
  面板与整页共用；换了页面或曲目后新的标签照常出现，只是标题读到了或状态变了不算换。发送时按当时的标识算出 `context` 并清掉点掉的记录；
  开流前失败、文字放回输入框时，点掉的记录一起放回。继续（“重试”“继续”）不带上下文，也不动点掉的记录。
- 请求体：`requestContextOf` 只放没被点掉的项，路径截到 512 个字符、标题类截到 300 个字符（后端超出时 400）；两项都没有时不发 `context`。
  消息解码器接受用户消息上可选的 `context`（可以是 `null`），对话里不显示。
- 数据刷新：`tool-labels.ts` 给改动类工具标 `changes`（`set_favorite` → `favorites`；歌单的六个写入 → `playlists`；`delete_play_history_item` → `history`；
  C6 的专辑治理与 `revert_operation` → `catalog`，艺人的合并、拆开、改名、忽略候选 → `artists`），`toolDataScopeOf` 取出；工具结束（成功或失败都算）时
  `refreshData` 让 `personalKeys.favorites`、`personalKeys.playlists` 或 `listeningKeys.all` 失效；`catalog`、`artists` 让 `governanceKeys.all` 失效，
  再分别调用 app 的 `useReleaseDataRefresh`、`useArtistDataRefresh`（与管理员在页面上操作之后相同）。方案项的“撤销”成功后按 `catalog` 刷新。
  只读工具与播放类工具不刷新：播放区的变化由分区事件推到浏览器。不通知其他标签页，它们靠窗口重新聚焦时的重新读取对齐。

## 6. Markdown 回答（`components/answer.tsx`）

- `react-markdown` 加 `remark-gfm`，不启用 `rehype-raw`：回答里的 HTML 标签按文字显示。
- 链接只在协议是 `http`/`https` 时渲染成 `<a target="_blank" rel="noreferrer noopener">`（`safeHref`），其他协议与相对地址只显示文字。
- 图片不加载，显示“［图片：替代文字］”。表格套一层可横向滚动的容器，单元格一律左对齐，不用 Markdown 的对齐标记。
- 站内引用（对话卡片，2026-12-03）：`urlTransform` 放行 `roomusic:`，其余沿用 `defaultUrlTransform`。`references/references.ts` 认 `roomusic:<album|release|track|artist|playlist>/<UUID>` 与
  `https://musicbrainz.org/release/<MBID>`；句中的引用是 `ReferenceChip`（18px 封面加管家写的名字，读屏名与悬停提示是“类型 名字，副标题”），
  每一项只有一个引用（加空白与结尾标点，松散列表里包在段落中）的列表是 `ReferenceCardList`（44px 封面、名字、副标题、右侧播放，整行可点），否则保持列表、引用是标签。
  打开：专辑 `/albums/$groupId`，版本与曲目在专辑页用 `release`、`track` 定位，艺人 `/artists/$artistId`，歌单 `/me/playlists/$playlistId`，外部发行新标签页打开 MusicBrainz。
- 取数（`references/use-references.tsx`）：回答里有引用时 `Answer` 包一层 `AnswerReferences`，同一回合各段用同一个查询键，生成结束后一次 `POST /me/steward/references`；
  生成中与读取中显示同尺寸的占位，对不上（不存在、看不到、读取失败）时站内对象按链接文字显示，MusicBrainz 发行保持普通外链。
- 组合：封面、播放键与播放控制卡是 `StewardHost` 的可选插槽 `renderArt`、`renderPlay`、`renderPlaybackCard`，由 `app/shell/steward-host.tsx` 用 `app/routes/steward-references.tsx` 提供
  （封面用 `artworkPath`，艺人用 `ArtistMonogram`；专辑放代表版本、版本放整张、曲目只放这一首、歌单放全部，结果用顶部提示）；没有插槽时显示占位、不显示播放。
- 歌单草稿卡（2026-12-09，`draft/drafts.ts`，app 的 `routes/steward-draft-card.tsx`）：`draft_playlist` 的成功结果只有 `{draft_id, title, note, track_ids, track_count, duration_seconds}`，后端不存草稿。
  `draftIndexOf(view.turns)` 在整段对话里按同一 `draft_id` 的出现顺序编号，记上一版曲目与被哪一版取代；曲目重复或曲数与列表不符的结果忽略。草稿的 `key` 是“草稿 ID:版本号”，流式与落库后相同、不跨会话重复，读曲目摘要与记“已保存”都按它（模型给的调用标识可能每个回合重复，不能当键）。
  经 `StewardHost.renderDraftPlaylist` 在回合的回答之后渲染。最新一版是完整卡片：没保存时顶边金线；标题、版本号、曲数与口语总时长、这一版的 +加 −减；有上一版时“相比第 N 版”的改动行（浅绿、浅红底，可收起），再是“全部曲目”；先显示 6 首。
  底部播放（替换队列，只放能播放的）、加入队列、“保存为歌单”（`CreatePlaylistDialog`，名字预填标题，曲目按草稿顺序）；保存后换成“已保存为”与歌单链接，记在 localStorage `roomusic:steward-draft-saved:<key>`。旧版本收成一行“标题：第 N 版，已更新为第 M 版”，点开是完整卡片。
- 播放控制卡：最后一个回合里有成功的 `play_tracks`、`control_playback`、`edit_queue`、`transfer_playback` 时，在回答之后显示正在控制的播放区的正在播放（封面、曲名、艺人、播放区名，播放或暂停、下一首）；
  管家作用的播放区（最后一次调用的 `zone_id`，转移取 `target_zone_id`）不是正在控制的那个时不显示。
- `frontend/vite.config.ts` 的 `codeSplitting.groups` 里有 `markdown` 分组，按包名列出 `react-markdown`、`remark-*`、`mdast-util-*`、
  `micromark*`、`hast-util-*`、`unist-util-*` 等间接依赖。升级或新增 Markdown 相关依赖时同步这个列表，否则新的间接依赖会落进首屏的 `vendor`。
