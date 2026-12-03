# 技术设计：管家界面细化

只改前端：`frontend/src/features/steward/`、`frontend/src/app/shell/`、`frontend/src/styles/tokens.css`，以及对应的测试与规范。后端接口、解码器形状不变。

## 1. 设计变量（`styles/tokens.css`）

浅色、深色各声明一份（变量里的 `var()` 在声明处取值，两套都要写全）：

| 变量 | 浅色 | 深色 | 用途 |
| --- | --- | --- | --- |
| `--diff-del-bg` | `color-mix(in srgb, var(--color-warning) 12%, transparent)` | 同式 20% | 旧值整块 |
| `--diff-del-mark` | 同式 28% | 同式 40% | 旧值里改动的字 |
| `--diff-ins-bg` | `color-mix(in srgb, var(--color-success) 14%, transparent)` | 同式 20% | 新值整块 |
| `--diff-ins-mark` | 同式 32% | 同式 40% | 新值里改动的字 |
| `--layout-steward-width-min` / `-max` | `360px` / `560px` | — | 卡片拖宽范围（默认仍是 `--layout-steward-width` 390px） |

文字一律用 `--text-primary`，底色只做区分；实现后用 axe 核对对比度。

## 2. 差异计算（新文件 `features/steward/diff-text.ts`）

- `diffText(before: string, after: string): { before: Segment[]; after: Segment[] } | null`，`Segment = { text: string; changed: boolean }`。
- 按 Unicode 码点做最长公共子序列（`Array.from` 切分，保证 ä、汉字、表情不被拆开），相邻同类片段合并。
- 不标片段（返回 null，只用整块底色）的情况：任一边为“（空）”占位；任一边超过 200 个码点；公共部分少于较长一边的 40%（视为整体替换）。
- 纯函数，单元测试覆盖：变音符号、末位数字、整体替换、空值、长值、CJK。

## 3. 卡片

### 3.1 修改方案（`components/plan-card.tsx` 与样式）
- 容器：`--color-raised` 底、`--color-divider` 边、`--radius-lg`、`--shadow-sm`；`data-awaiting`（phase 为 pending/submitting）时顶边 2px `--color-accent`。
- 项的栅格：`16px | 内容 | 右侧`；勾选框、结果状态图标 `align-self: start`，上边距按 13px 行高对齐第一行。
- `ItemBody`：
  - 标签：`badge` 换成 `StatusTag tone="neutral"` 加 `Lock` 图标（不可撤销、需要你本人确认）。
  - `Changes`：保留 `<del>/<ins>` 与 VisuallyHidden“原来/改为”；值里按 `diffText` 包 `<mark>`（`data-side="del|ins"`）；容器查询 `@container (min-width: 520px)` 时三列对齐，否则 `flex-wrap` 让短值同行、长值换行。
  - 依据：新组件 `Basis`（同文件）：来源图标（`FolderOpen`、`Globe`，mixed 两个都放，读屏名“本地证据/外部资料/本地证据与外部资料”）＋一段文字，`line-clamp: 2`，溢出时末尾“展开”按钮；替代原 `Note title="依据（…）"`。审查意见仍用 `Note`（见 3.2）。
- 底部：`justify-content: flex-end`；“不再问我”勾选靠左（`margin-right: auto`），按钮顺序“不修改”“应用 N 项修改”。
- 新增 `variant?: "card" | "embedded"`：`embedded` 不画外框与标题，只渲染项与底部，供审查结果的“等你确认”组使用。

### 3.2 审查结果（`components/review-result.tsx`）
- 现有 `rowStatusOf` 不变，按 `tone` 与 `label` 分组：
  - `ask` 且在 `confirmable` 里 → “等你确认”组：用 `PlanCard variant="embedded"`（只含 confirmable 项），不再另画行；`showConfirm` 为假（例如已提交）时这些项按状态落到其他组。
  - `escalated_to_human` → “转给管理员”组。
  - `pending`（审查中、正在执行、还没执行）→ “进行中”组，组头用转圈或时钟图标。
  - `done` → “已执行”；`no` → “没有执行”。
- 组内的行：新组件 `CompactRow`：第一行图标、工具名、对象（省略号）、右侧撤销（`RevertControl`）或展开箭头；第二行改动摘要（第一处改动的“原 → 新”，同样带差异底色）或失败原因（`detail`）；`<details>` 展开后是完整 `ItemBody` 与审查意见 `Note`（等你确认、没有执行默认展开改为默认收起，因为原因已在第二行）。
- 规则转人工：`source === "policy"` 显示 `StatusTag` “规则”＋悬停提示“按规则交给你确认，不是审查模型的判断”。
- 头部 meta：“由 X 独立审查”，`title`/tooltip 带“不带这次对话的内容”；同模型的警示保留一行。
- 外层沿用卡片样式；有等你确认的项时 `data-awaiting`。

### 3.3 提问卡片（`components/question-card.tsx`）
- 编号改成 20px 的键帽（细边框方块）；推荐项左侧 2px 金线、键帽金边，“推荐”用 `StatusTag tone="accent"`，理由并入说明（次要色），不用绿色。

## 4. 回合（`components/thread.tsx`、`components/steps.tsx`、`run/reduce.ts`）

### 4.1 中间的话与回答
- 新纯函数 `splitTurnTexts(turn, placedCallIds)`（`run/reduce.ts`）：`executedAfter(i)` = 回合里存在 `executed && status !== "awaiting_confirmation"` 且 `textsBefore > i` 的条目。满足的第 i 段是过程里的话（narration），其余是回答。等确认的方案项不算“之后执行过”，所以方案前的说明仍是回答。
- 运行中同样适用：一段文字之后出现了工具调用，它就从回答区移进过程（与 Claude、Cursor 一致）。
- `Steps` 接收 `narration: {index, text, beforeItem}`，展开时按 `textsBefore` 把话插在条目之间（`narr` 行：小圆点＋次要色文字，Markdown 只取纯文本，按文本节点渲染）。

### 4.2 收起后的形态
- 摘要行：`查了 N 处资料`（只数执行过的只读调用）＋`，用时 X`；没有只读调用时只写`用时 X`；什么都没执行、只有等确认的修改时保持“N 项修改等你确认”。
- 摘要行下面常显改动行：`executed` 且是改动类（`toolWritesOf(name) || toolDataScopeOf(name) !== null || item.write === true`），并且 `callId` 不在本回合已放置的方案里（方案卡片、审查结果显示过）。成功显示结果说明，失败显示失败短语。
- 进行中：摘要行换成 `RunProgress`（转圈＋“第 N 步，已用 m:ss”，读屏不逐秒播报），列表展开；`status === "running"` 的条目用 `LoaderCircle`（减少动态效果时不转）；`waiting` 时末尾加“正在想…”行。删除用户的话下面那行单独的进度。
- 搜索结果（`components/sources.tsx` 的 `SourceList`）：标题主色、域名次要色，下划线只在悬停与焦点时出现。

### 4.3 结束说明（`components/run-ended.tsx`）
- 外观改为左侧 1px `--color-warning` 细线、警示图标、原因一句，按钮（重试、继续、检查模型设置）同一行；“已停止”不用警示样式（次要色、无图标）。

## 5. 来源与用量

- `Citations`（`components/sources.tsx`）：一行小标签 `编号＋域名`（`<a>`，新标签页打开，`aria-label` 为“来源 N：标题，域名”，悬停提示标题）；超过 3 个显示“+N”按钮，展开后是现有的编号列表。没有 http/https 地址的来源照旧不可点。
- 回合尾行：来源在左，右端是 `UsageRing`（新组件，替代 `TurnUsage` 的仪表图标）：14px 圆环＝这一轮的 `lastInput / contextLength`；点击展开原来的三行说明（`usageLines` 不变）；用量全未知时不显示。

## 6. 输入区（`components/composer.tsx`、`model-menu.tsx`、`mode-menu.tsx`、`context/context-chips.tsx`）

- `Composer`：`context` 渲染进 `.box` 内、文本框之上；新增 `meter?: ReactNode` 放在发送键左侧。
- 上下文标签：图标按 `page.kind`（album `Disc3`、artist `MicVocal`、playlist `ListMusic`、track `Music`、other `FileText`）与播放（`AudioLines`）；可见文字只有标题，`aria-label`/提示为“正在看：标题”“正在播放：曲名”“播放设备：设备名”；移除按钮不变。
- 模型按钮：触发器加 1px `--color-neutral-400` 边框、`--radius-md`、`Cpu` 图标、名字省略号、`ChevronDown`；最大宽度约为工具行的一半。
- 上下文圆环 `ContextRing`（新组件，供输入区与回合尾共用画法）：20px，轨道 `--color-neutral-300`，弧线 `--color-accent`，`>= 80%` 时 `--color-warning`；数据取最后一个有用量的回合（`sumUsage` 的 `lastInput`）与当前会话模型的 `context_length`（缺省 `DEFAULT_CONTEXT_WINDOW`）；点击打开弹出框（共用 `useMenu`/弹出层样式）：标题“上下文 N%”、进度条、已用/总量、上一轮输入与输出。没有回合或用量未知时不渲染。
- 提示行：`modeHints` 只在模式按钮的悬停提示里；`hint` 只传状态提示（方案作废、插话说明、剩下的项不会执行、独立性有限），没有时不渲染这一行。
- 窄屏：`@container`（composer 宽度 < 420px）时模式按钮隐藏名字，只留图标与箭头。

## 7. 会话列表与卡片下拉（`components/session-list.tsx`、`components/panel.tsx`）

- 抽出 `useConversationGroups()`：在 `groupConversations` 前把 `run_status === "awaiting_confirmation" || pending_item_count > 0` 的对话放进“等你确认”组（只在非空时出现），其余按今天、本周、更早。
- 行：标题单行省略；行尾 `SessionMark`：回答中 `LoaderCircle`、等你确认 `Hand`＋项数、有新回答圆点；`aria-describedby` 指向隐藏的 `sessionStateOf` 文字（现有函数不变，测试可沿用）。“更多”菜单不变。
- 列表头：`h2`“对话”＋图标按钮“新对话”（窄屏列表屏已有标题栏的“新对话”，保持 `showNew` 逻辑）。
- 卡片标题下拉 `ConversationSwitcher`：按钮（名字＋对话标题＋`ChevronDown`，`aria-haspopup="menu"`）；弹出层复用 `useMenu`，列最近 8 个（同分组与记号），当前项打勾；末项“全部对话”（`History` 图标）走 `expand` 的同一逻辑。选择后 `setDockConversation(id)`，焦点回到输入框。

## 8. 卡片拖宽（`app/shell/app-shell.tsx`、`dock-store.ts`）

- `dock-store` 增加 `width`（`roomusic.steward.dock-width`，读不到或越界时用默认），`setDockWidth(px)` 夹在 360–560。
- 外壳给 `.dock` 设 `--steward-dock-width`，样式 `width: min(var(--steward-dock-width, var(--layout-steward-width)), calc(100% - var(--layout-sidebar-width) - 2 * var(--space-4)))`。
- 左边缘 8px 把手：`role="separator"`、`aria-orientation="vertical"`、`aria-valuemin/max/now`、`aria-label="调整管家卡片宽度"`、可聚焦；指针拖动（`pointerdown` + `setPointerCapture`，向左拖变宽）；方向键 ±10px，Home/End 到最小/最大；悬停与拖动时显示 2px 金线。拖动中给 body 加 `cursor: col-resize`、禁止选中文字。

## 9. 空白对话的建议（`components/conversation-view.tsx`、新文件 `components/suggestions.tsx`）

- `suggestionsOf(page, pathname)` 纯函数按 R9 的表返回 `{icon, text}[]`；管理列表四页按路径匹配，文字与 `StewardHandoffButton` 的提示词同源（抽成共享常量，避免两处写法不同）。
- 空白时渲染：名字（`Sparkles` 金色）、一句说明、建议列表（按钮）；点击 `saveDraft(key, text)` 后聚焦输入框、光标在末尾。整页对话里页面上下文为 null，用“其他页面”那组。
- 未配置模型时仍是现在的引导，不显示建议。

## 10. 顶栏与标签栏状态（`hooks/use-steward-activity.ts` 新文件，`app/shell/top-bar.tsx`、`tab-bar.tsx`）

- `useStewardActivity(): { running: boolean; awaiting: number; unread: number }`，从 `index.ts` 导出：
  - `running`：本页 run-store 有运行，或会话列表里有 `run_status === "running"`；
  - `awaiting`：会话列表 `pending_item_count` 之和（没有项数而 `run_status` 为 awaiting 的算 1）；
  - `unread`：沿用设置里的 `unread_conversation_count`。
  - 会话列表查询只在 `available && configured` 时启用，沿用现有的刷新时机（运行结束、标记已读、窗口重新聚焦），不加轮询。
- 顶栏按钮：转动的金色弧线（SVG，`prefers-reduced-motion` 时静止整圈）、右上角数字（`awaiting > 0`）或圆点（`unread > 0` 且没有数字）；`aria-describedby` 的隐藏说明扩成“正在回答；N 项修改等你确认；N 个对话有新回答”中存在的几项（`stewardUnreadText` 改名为 `stewardStatusText`，旧调用一并改）。
- 标签栏同样的记号（尺寸按标签栏图标缩小）。

## 11. 规范与文档

- `frontend/DESIGN.md`：3.1 增加差异颜色（D9 例外，只限管家卡片）、3.3 增加拖宽范围；第 4 节“管家”按新形态改写（卡片下拉、建议、状态记号、过程与回答、来源标签、圆环、输入区、差异颜色、审查分组）。
- `.trellis/spec/frontend/steward-guidelines.md`：第 3、7、8、9、11、12 节与测试表随改。

## 12. 风险与取舍

- 运行中文字从回答区移进过程时会跳动一次：与成熟产品一致，接受；不为它加动画。
- 顶栏读取会话列表多一次请求：只在管家可用且接上模型时读，命中已有缓存（面板与整页本来就读它）。
- 审查结果改分组后，现有页面级测试大量依赖“等你确认的修改”标题与行文：由测试代理按新结构更新。
- 回滚：全部改动在任务分支，单独合入；有问题整体回退这次合并。
