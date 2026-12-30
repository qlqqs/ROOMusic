# 已实现的组件目录

从[组件规范](./component-guidelines.md)拆出：已实现的共用组件（M1a）、专辑组件（M1b）、受治理操作、收藏与歌单、歌词组件的约定；组件职责、Props、状态、可访问性、样式与测试等通用约定仍在组件规范。

本主题分成几份，章节编号沿用拆分前的：

| 文件 | 内容 |
|---|---|
| 本文件 | `shared/ui` 共用组件 |
| [各功能](./component-catalog-features.md) | 专辑、受治理操作、收藏与歌单、歌词组件 |

## 已实现的共用组件与约定（M1a，`shared/ui`）

`shared/ui` 只放至少两处使用、与策略无关的表现组件，样式用 CSS Modules 与 `styles/tokens.css` 的变量：

| 组件 | 约定 |
| --- | --- |
| `Page`、`Panel` | `Page` 默认限宽 1240px 并居中，封面网格、书架、艺人目录这类浏览页给 `width="browse"`，随窗口变宽到 2400px（2026-12-28）；它渲染唯一的 `h1`（并设置“页面名 · ROOMusic”标题），标题很长时 `compactTitle` 降一级字号（M1b：专辑名超过 80 个字符），完整显示并换行；给 `header` 时它替换默认页头（标题、说明与操作），由它渲染唯一的 `h1`，文字与 `title` 相同（歌单与我喜欢的音乐的封面页头，2026-11-08）；`Panel` 是带标题的区段，给 `headingRef` 时标题可以被程序聚焦（`tabIndex=-1`，不进 Tab 顺序）；`Page` 的 `back` 插槽放在标题上方，放 `BackLink`（2026-12-03）。原来的 `StatList` 已删除，改用 `FactList` |
| `QueryContent` | 数据区块的首次加载（保留结构的 `Skeleton`，不画成空库）、失败、成功，以及“刷新失败但还有旧数据”（旧数据继续显示，行内 `FailureNotice` 与“重试”在其上方）。没有数据而失败时由 `LoadFailure` 占住区块的位置（2026-12-03）；它只依赖最小的查询形状，不依赖查询库 |
| `LoadFailure`、`QueryFailure`（2026-12-03） | 区块没读到数据：占住内容的位置，居中写图标（连不上服务器用断云，其余用警示）、一句标题（默认“没有读到”，调用方给更具体的“没有读到 API 密钥”）、`describeFailure` 的原因、必带的“重试”（`onRetry` 返回 promise 时忙碌）与复制请求 ID 的按钮，`role="alert"`。页面、对话框与弹出层里“错误占据内容位置”的读取失败一律用它；已有旧数据时不用它。`QueryFailure` 在查询已失败时二选一：没有数据用 `LoadFailure`，有旧数据用行内 `FailureNotice` 加“重试”。写操作与提交的错误仍用 `FailureNotice` |
| `Notice`、`FailureNotice` | 行内状态或错误，由图标与文字表达，颜色只做辅助：图标颜色与顶部弹出提示一致（说明 `--text-secondary`、成功 `--color-success`、警告与错误 `--color-warning`），不加深色描边或色条（2026-12-03）；错误 `role="alert"`，其余 `role="status"`；可附下一步操作；请求 ID 平时不显示：标题行尾一个复制图标按钮（`RequestIdButton`，读屏名“复制错误编号”）复制它，成功后两秒对勾与“已复制错误编号”；没有剪贴板（经 http 局域网地址打开）时点按钮在旁边显示编号并选中（2026-11-25），同时写进控制台。用于页面状态、对话框里的错误与加载失败；操作的结果改用顶部弹出提示（下一行） |
| `ToastProvider`、`ToastViewport`、`useToast`、`useMutationToast`、`useResultToast`、`ToastButton`、`ToastAction` | 顶部居中的短时弹出提示（2026-11-29 起），操作的结果一律用它，不占页面位置。外观照 Sonner：380px 宽的一行，图标、文字（有标题时正文是淡色第二行）、按钮、关闭；按钮有两个及以上时另起一行靠右，正文不被挤成多行（2026-12-04）；第一个按钮实心深底（深色主题反过来），其后的按钮与链接是淡色文字，错误编号是“#”图标。最多三条，最新的在最前，旧的缩小叠在后面只露一条边，指针移上去或焦点进来整摞展开。成功与说明 4 秒（带下一步 8 秒）后消失，整摞展开时都不走时间，关闭按钮平时隐藏、指针移上来才出现；失败与警告不自动消失，关闭一直显示；同一 `key` 的新提示替换旧的。下一步按钮用 `ToastButton`（先关掉这条再做；在对话框的行内提示里按普通按钮显示），做完要把提示换成结果的按钮用 `ToastAction`；能撤销的修改带“撤销”（`UndoOperationButton` 直接撤这次操作，提示换成结果；选定候选、按编号或插件点名对应之后也带，写这个提示的组件随后会卸载时同样用它）。仍留在原处的：对话框里的失败、输入框旁的校验、描述当前状态的提示（上限、停用、待认领已不需要等）、只显示一次的内容（新令牌）与整页错误 |
| `useConnectionPill`（`app/shell/connection-pill.tsx`，2026-12-03） | 顶部的连接胶囊，放在 `ToastViewport` 的 `top` 槽位（提示摞上方，同在浏览器顶层）：深底浅字的 32px 胶囊，和浅色的弹出提示一眼分开。断开超过 2 秒才出现；浏览器离线写“网络已断开”，不给重试；连不上服务器写“连不上服务器 · N 秒后重连”和“重试”（读屏名“重试连接”）；探测中写“正在重连”；恢复后成功色“已恢复连接”两秒。读屏由常驻的 `ConnectionAnnouncement` 按阶段播报一次，倒计时不播报 |
| `SecretField`（2026-11-29） | 密钥框：已保存、没填与更换是同一个框（宽 360px，`fill` 时占满行），切换时不跳。`saved` 给末四位时整个框是“更换{名字}”按钮，显示掩码、等宽的末四位与铅笔，读屏说明“已保存，末四位 …”；`saved` 为 null 时是密码输入框。`onSave` 给了才有 ✓（输入了内容才出现，Enter 同样），不给时用 `form` 把输入框挂到外面的表单；`onCancel` 给了才有 ✕“取消更换”（Esc 同样）；`onClear` 给了才有清除图标。状态切换时只在焦点原本在框里（或掉到 body）时移动焦点：进输入框、回到框上；不抢别处的焦点。密钥值只在调用方 state 里 |
| `ProcessTable`、`ProcessRow`、`ProcessAction`（2026-11-29） | 全库处理表：四列对齐（图标、名称、现状、两列操作），行用 subgrid；`ProcessAction` 是一行的做法下拉加“开始”：`options` 第一项默认选中，按钮读屏名“开始{做法}”、悬停说明随选项变，选中项 `disabled` 时按钮停用（选项不停用），`busy`/`busyText` 写“正在…”。测试用 `test/process-action.ts` 的 `processStart(scope, 做法)` 选中并取按钮 |
| `Button`、`TextField` | `Button` 有 `size: "md" | "sm"`（2026-12-03，sm 为 28px、触屏仍 44px 命中区）；链接要有按钮外观时用 `buttonClassName(variant, size)`。有主要 / 警示 / 次要 / 细框 / 只有图标五种外观（`primary | danger | secondary | outline | icon`；`danger` 是警示色的主要按钮，只用于不能撤销的确认，2026-12-08；`outline` 是中性细框的文字按钮，2026-11-29 起用于成排对齐的操作：全库处理表、暂停与继续），只有图标时必须给 `label`，用作 `aria-label`，也是悬停提示的文字（`tooltip` 可另给提示文字，如心形状态未读到时的说明）；不用原生 `title`（2026-11-08 起）；忙碌态不设 `disabled`（焦点留在按钮上），点击被忽略并设置 `aria-busy`，文案由调用方改成“正在…”；文字按钮也可以给 `tooltip`（2026-11-28）：悬停弹出一行说明按钮做什么，读屏经 `aria-describedby`（按钮外的 `hidden` 元素）读到同一句；给了 `tooltip` 的文字按钮停用时用 `aria-disabled` 而不是 `disabled`，点击被忽略、悬停仍能看到说明；`TextField` 的 label、说明与错误经 `aria-describedby` 关联，错误同时设置 `aria-invalid`；输入框外观来自 `Input`（下文），错误行是 `FieldError` |
| `StatusTag` | 文字加图标，不只靠颜色；`tone="count"`（2026-12-03）是胶囊形的计数，圆角用 `--radius-tag` |
| `useTooltip`（2026-11-08） | 图标按钮与图标链接的悬停提示：返回 `triggerProps`（放到触发元素上）与 `tooltip`（渲染在触发元素旁）。只响应鼠标，停留 300ms 显示，移开、按下、Esc、滚动或窗口缩放立即消失，按下后要移出再移入才会再出现；键盘焦点不弹，提示 `aria-hidden`（读屏靠 `aria-label`）。浮层 fixed 定位，渲染到 `trigger.closest("dialog") ?? document.body`，不被表格、播放器栏裁掉，默认在上方、放不下翻到下方。`Button variant="icon"`（含 `MenuButton iconOnly`）、心形、侧栏展开按钮都用它；新加的图标控件也用它，不写 `title` |
| `Avatar`（2026-11-08） | 圆形头像，内容是用户名的第一个字素（拉丁字母大写）；装饰性（`aria-hidden`），旁边总要写出用户名。用户菜单与歌单页头共用 |
| `ModalDialog`、`ConfirmDialog` | 原生 `<dialog>` 的模态：有可访问名称，打开时焦点进入（确认对话框初始焦点在“取消”，避免回车直接确认），Esc 与取消可关闭，关闭后焦点回到触发按钮；提交中确认忙碌、取消与 Esc 暂时无效；确认的前提没就绪（例如数量还在读）时 `confirmDisabled` 停用确认；`tone="danger"` 时确认按钮用 `Button variant="danger"`，只给不能撤销的操作（2026-12-08 移除目录起）；阻塞性错误留在对话框内。子内容只在打开时渲染，关闭即丢弃其中的私有状态。2026-12-03 起：`size: "sm" | "md" | "lg" | "xl"`（440/520/640/980px）；内容用 `DialogHeader`（`titleId`、`title`、`description`、`actions` 工具按钮、`onClose` 给了才有右上角“关闭”按钮、`closeDisabled`、`headingRef`、`sticky`）、`DialogBody`、`DialogFooter`（`notes` 按钮上方整行说明、`status` 左侧状态或次要操作、`divided` 正文很长时的分隔线，按钮靠右、吸底）。按钮栏只有一个关闭作用的按钮（“完成”“关闭”）时不给 `onClose`；`ConfirmDialog` 用这三个部件、不带关闭按钮；居中对话框固定在离顶部 12vh（最多 96px）处、只向下伸展，出现报错或内容变高时不重新居中（2026-12-04） |
| `CountLead` | 确认框的主句：涉及的数量放大写在前面，单位与要做的事接在后面，窄时说明换行（全库重做、移除目录共用，2026-12-08） |
| `DataTable` | 真正的 `<table>`（有 caption、`rowHeader`）；以**容器宽度**（CSS 容器查询，小于 640px）而不是视口宽度决定是否堆叠成“标签：值”，因为带侧栏时 768px 视口里内容区只有约 500px；不产生任何横向滚动（局部滚动区需要可聚焦，会引入额外的无障碍负担）。列选项：`truncate`（宽表单行省略，`max-width: 0` 让列宽按 `width` 比例分配，`cellTitle` 给悬停全文）、`secondary`（堆叠时不带标签，与其他 secondary 列在行标题下合成一行“·”分隔的小字）；`contextRows` 给行加 `data-context-row`；`nowrap` 列在宽表里不换行（时间、短类别、按钮列），同表有长文字列时短列不会被挤成一列一个字，长列吸收剩余宽度（2026-12-04） |
| `Disclosure`（M3） | 页面底部折叠的区块（“取值来历”“修改记录”）：原生 `<details>` 的展开状态由 React 持有，**折叠时不渲染内容**（没有可聚焦的隐藏控件，内容里的请求也在展开后才发出），展开时挂载；标题行是原生 `summary`（Enter 与空格展开），可经 `summaryRef` 取到，区块外的操作结束后可把焦点带回；换对象时用 `key` 回到折叠 |
| `Pagination`（F3，2026-12-05 统一） | 全站唯一的翻页：`<nav>` 带可访问名称（如“扫描记录分页”，同一页面可能不止一个分页），两端是上一页、下一页图标（读屏名“上一页”“下一页”），中间是页码条，窗口由 `shared/lib` 的 `pageWindow` 算：总页数 ≤7 全列，否则首尾常驻、当前页两侧各一页、其余收成省略号；当前页不是链接，`aria-current="page"`，读屏文字“第 x / y 页”；页码链接可见文字是数字、读屏名“第 N 页”。窄屏（<768px）只留“‹ 5 / 20 ›”。到头的箭头是 `aria-disabled` 的变淡图标，不消失。只有一页时不渲染。总页数已知传 `pageCount`；只知道有没有下一页（搜索、筛选结果超过 1,000 的专辑与歌曲列表）传 `hasMore`，不显示末页。路由页面用 `renderLink` 生成链接（通常是路由 `Link`，组件不依赖路由，箭头带 `rel`），路由 `Link` 必须带 `activeOptions={{ exact: true }}`，否则指向第 1 页的链接会被路由按查询参数子集判成当前页并加上 `aria-current`；对话框与卡片内的本地翻页传 `onPageChange`，组件渲染按钮。`align` 默认居中（列表下方，上边距 24px），设置卡片底部、对话框里用 `end` 靠右，间距交给父级。不再另写翻页控件。页码的 URL 约定见[状态规范](./state-management.md) |
| `LinkSegments`（2026-11-28） | 写进地址的筛选与页内标签页：每项是调用方渲染的路由链接（当前项 `aria-current="page"`，读屏名“名称，数目”）。`segments` 是相连的分段（状态），`chips` 是胶囊（类别，可以只放图标与数目，说法进悬停提示），`tabs` 是底边细线的标签页（外部匹配、曲库）；不能选的项渲染成 `aria-disabled` 的文字。链接要带 `activeOptions={{ explicitUndefined: true }}`，否则路由会把省略参数的那项也标成当前项；页签在 480px 以下把间距收到 16px，五个页签仍排一行（2026-12-04） |
| `QueueRowContent`、`QueueMark`、`queueRowClassName`（2026-11-28） | 队列列表一行的内容（40px 封面、最多两行的标题、副标题、右侧标记，`done` 时打勾变灰）；行本身是调用方渲染的链接，完整说明写进链接的读屏名，标记 `aria-hidden` |
| `IconLink`（2026-11-28） | 只有图标的链接（“打开这张专辑”），`label` 是读屏名也是悬停提示 |
| `FlowSteps`、`FlowStep`（2026-11-28） | 设置 › 曲库的流程条：`<ol>` 一行排开，步间细线，窄屏两列；每步是调用方渲染的链接，读屏名“名字：现状”，`tone` 为 `active`（转动的细环，尊重减少动态效果）或 `attention`（金色）。步骤由 library 与 curation 各自提供（`LibraryFlowSteps`、`CurationFlowSteps`），app 组合 |
| `useStickyItems`、`useQueueKeys`、`useContainerWide`、`useCachedCount`（`shared/lib`，2026-11-28） | 队列的公共行为：处理完的项按原位置留在列表里并标 `done`（同一范围内；翻页占位数据不算），`J`/`K` 切换（输入框与对话框里不响应），容器宽度决定两栏还是顺序导航（看容器不看视口），侧栏待办数字只读缓存 |
| `PlayButton`（2026-12-03） | 圆形播放键：`label`（读屏名与提示）、`playing` 显示暂停、`size: "row" | "bar" | "card" | "page" | "stage"`（28/32/40/52/64px）、`tone: "ink" | "accent"`、`tooltip`、`busy`、`disabled`；内部是 `Button variant="icon"`，尺寸由 `--play-size` 决定，调用方可在窄屏覆盖。卡片叠层放在 `media-card.module.css` 的 `.overlayAction` 里 |
| `AnchoredPopover`（2026-12-03） | 锚定在控件上的浮起卡片：整屏透明的原生 `<dialog>`（焦点约束、Esc 关闭沿用 `ModalDialog`），卡片按锚点定位，默认在上方，放不下时到下方（`data-below`）；`sheet`（默认开）时窄于 768px 变底部抽屉。接口：`anchor`、`titleId`、`onClose`、`width`、`initialFocus`、`className`；卡片底色可用 `--popover-card-bg` 覆盖 |
| 弹出层与整屏样式（2026-12-03） | `popover.module.css` 的 `.popover`（菜单、取值出处、艺人图片、评分、搜索建议、管家上下文说明 `composes` 它）；`fullscreen-dialog.module.css` 的 `.dialog`（全屏播放器、窄屏搜索整屏层、`AnchoredPopover` 外层） |
| `OptionCard`（2026-12-03） | 带说明的单选或勾选卡片：`type`、`name`、`value`、`checked`、`onChange(checked)`、`disabled`、`title`、`description`、`aside`、`children`（选中后才出现，放在 label 外、卡片框里）。内容排法特殊的卡片 `composes` `option-card.module.css` 的 `.card`；选中与焦点环取自里面的原生输入（`:has(input:checked)`、`:has(input:focus-visible)`），不另写类名 |
| `OptionPicker`、`OptionList`（2026-12-23） | 可搜索、可手填的单选：`label`、`options: { value, hint? }[]`、`value`、`emptyLabel`（给了才有空值一项）、`placeholder`、`busyValue`（正在提交的值，整个列表停用；下拉按钮改用 `aria-disabled`，焦点不丢）、`onPick`。`OptionList` 直接放在页面里，`OptionPicker` 是下拉形式，选中即关闭并把焦点还给按钮。焦点一直在输入框里，上下键移动、Enter 选中；列表里没有的内容显示为“使用“…””。选项多或允许自填时用它，固定的几项用 `Segmented` 或 `Select`。`Segmented` 的选项可以单独 `disabled` |
| `Meter`（2026-12-03） | 单值是 `role="progressbar"`（`value` 为 null 时只有轨道），分段（`parts`，`pattern: solid | light | stripe | muted`）是带名字的 `role="img"`；`label` 读屏名、`valueText`、`thin`、`tone: "accent" | "muted" | "warning"` |
| `FactList`（2026-12-03） | `items: { label, value, key? }[]`，`variant: "plain" | "ledger"`；描述列表，值用等宽数字 |
| `Input`、`inputClassName`、`FieldError`、`CheckboxRow`（2026-12-03） | `Input({ invalid, compact })` 不带标签的输入框；样式模块里用 `composes: input [compact | multiline] from shared/ui/input.module.css`；`FieldError({ id, alert })` 警示图标加文字；`CheckboxRow` 勾选框加文字（可带 `description`），整行是 label |
| `CountBadge`、`Spinner`、`BackLink`（2026-12-03） | `CountBadge({ count, label })` 胶囊计数，数字含义由旁边的文字或读屏名说明；`Spinner({ size, label })` 匀速 1s 的 `LoaderCircle`，不给 `label` 时是装饰；`BackLink({ label, accessibleName, renderLink })` “‹ 上级”，链接由调用方渲染 |
| 共用样式模块（2026-12-03） | `segment.module.css`（`.track`、`.segment`：分段，选中取自 `aria-current`、`aria-pressed`、`aria-checked`、已选中的单选框或 `data-selected`）、`chip.module.css`（`.chip` 带框、`.choice` 无框）、`media-card.module.css`、`track-row.module.css`。跨文件复用用 `composes`，只写在单一类选择器上。被 `composes` 的共用模块（chip、segment、popover、input、visually-hidden、status-tag、media-card、option-card、track-row）里，只有单个类名的基础规则写成 `:where(.x)`，优先级为 0；悬停、选中等状态规则照常写。原因：Vite 把被组合的文件内联进每个组合方的输出，懒加载分块里的副本晚到，会把组合方同优先级的覆盖压回去。全局的 `base.css`、`select.css` 放在 `@layer base`，元素选择器不会压过 `:where` 规则。新增被组合的共用模块按同样写法 |
| `EmptyState`（`compact`）、`StatusPage`、`StatusBlock`、`DetailPlaceholder`、`PathList`（2026-12-03） | `EmptyState({ icon, title, children?, action?, compact? })`：说明可省略；紧凑档横排、不画框，放进已有卡片。`StatusPage({ icon, title, description, action? })` 是页面唯一的 h1 并设文档标题；登录卡片里用 `StatusBlock inCard`（`AuthLayout` 给 `icon` 时自动用它）。`DetailPlaceholder({ icon, children })` 主从页详情区的空占位。`PathList({ paths, kind?: "file" \| "folder", label? })` 等宽路径列表 |

2026-11-14 新增的 `SettingsGroup`、`SettingRow`、`Segmented`、`Switch`、`MenuAction.group`、`TextField labelHidden` 与 `useMediaQuery` 的约定见[界面布局与交互约定](./interface-layout-guidelines.md)。

页面级约定：

- 外壳有“跳到主要内容”链接、`nav` 与 `main` 地标；导航用链接，当前页有 `aria-current`；窄屏使用底部概览、专辑、艺人、我的标签，顶栏提供全局搜索。个人入口汇集到 `/me`，底部占位同时计入标签栏和迷你播放栏。
- 设置页布局与旧地址重定向见[状态规范](./state-management.md)“URL State”。
- 宽屏外壳的顶栏（`app/shell/top-bar.tsx`，2026-11-25）：左边全局搜索，右边管家按钮与头像按钮；头像的读屏名与提示是“用户名，角色”（退出中为“正在退出…”），向下弹出菜单“账号”：用户名为分组标题，账号、设置，最后一组退出登录。退出失败的提示浮在头像下方，不假装已退出。手机的账号、设置与退出位于“我的”页。
- 菜单用 `useMenu`（`shared/ui/menu-button.tsx`）：`placement: "above" | "below"`、`matchTriggerWidth`、菜单项 `icon`（不进可访问名称）；
  浮层渲染到 `trigger.closest("dialog") ?? document.body`——模态 `<dialog>` 打开时 body 之外的内容是惰性的，渲染到 body 的菜单在对话框里点不了。
  `MenuButton` 是它的薄包装。菜单项是按钮，导航类菜单项（“设置”）在 `onSelect` 里 `navigate`，这是“导航用链接”的例外。
  `useMenu` 另返回 `openAt(point, anchor)`：按视口坐标打开（右键菜单），滚动移动 anchor 时关闭，关闭后焦点回到打开前的元素。
  M6 C6 起菜单项可带 `description`（项名下一行灰色说明，是可访问名称的一部分，管家的模式菜单用它写各模式的含义），
  `useMenu` 可带 `footer`（菜单底部一行不可聚焦的小字，`aria-hidden`，模式菜单的“Shift + Tab 在输入框里切换”）。
  `actions` 里也可以放一行单选 `MenuChoice`（`kind: "choice"`，2026-11-29，头像菜单的「外观」）：
  - 名称靠左，右边一排图标，每个是 `menuitemradio` 加 `aria-checked`，名称在 `aria-label` 和悬停提示里。
  - 点选调用 `onChange`，菜单不关闭。
  - 上下键和其他项一样经过每个图标，左右键只在这一排里移动，到两端停住。
- 配色（2026-11-29）：`shared/lib/color-scheme.ts` 管偏好（浅色、深色、跟随系统），存在 localStorage，提供 `useColorScheme()` 和 `setColorSchemePreference()`。
  - `index.html` 的内联脚本先写好 `<html data-theme>`。
  - `ModalDialog` 的 `theme="dark"` 让对话框固定用深色变量，全屏播放器就是这样。
  - 在绘制时读 CSS 变量的画布（波形）要在 `scheme` 变化后重画。
  - 颜色变量的两套取值见 `frontend/DESIGN.md` 3.1“深色”。
  `useRowContextMenu({ label, actions, inside })`（`shared/ui/context-menu.tsx`）把它挂到 `inside` 最近的 `[data-context-row]` 祖先上，处理右键、菜单键与 Shift+F10。
- 管理页由 `AdminGate` 把关：非管理员显示“需要管理员权限”，不渲染页面内容，也就不调用管理接口；后端仍独立鉴权。
- 停用与撤销类操作先确认并说明影响范围，恢复与重新启用直接执行；目标是自己时对话框额外提示会被退出登录。
- 失败文案按**错误码**选择（各 feature 的 `*-messages.ts`，`as const` 映射），不比较后端 message；未知错误码显示后端的安全
  message（`describeFailure`），请求 ID 由 `Notice` 行尾的按钮复制。
- 扫描阶段只在变化时经礼貌型 live region 播报一次，轮询得到相同阶段不重复播报。M5 ⑥ 起只有服务端给出的确定进度（`progress.percent_ppm`）才显示百分比，
  前端不推算、不补动画；剩余时间（ETA）仍不做。
- 扫描进度（M5 ⑥）：百分比由 `library/scan-progress.ts` 换算，界面和读屏文字统一用 `formatScanPercent` 显示四位小数，首页状态（`scan-summary.tsx`）与扫描详情的进度行（`scan-flow.tsx`）都画共用的 `Meter`，曲库页的扫描行（`scan-section.tsx`）与处理流程（`library-flow-steps.tsx`）只写百分比。`Meter` 是只读的 `role="progressbar"`，名称“扫描进度”，`aria-valuemin=0`、
  `aria-valuemax=100`、`aria-valuenow` 保留服务端进度换算出的百分数（没有成功结束的扫描最多 99），`aria-valuetext` 写出当前目录与阶段、全局文件累计与整体百分比
  （如“第 2 / 共 3 个目录，读取标签，已处理 1,200 / 2,400 个文件，整体进度 42.1234%”；计数时“正在数文件，已检查 1 / 3 个目录”，不把目录单位读成文件）。
  没有进度数据时进度条不给数值：运行中说“正在准备”，旧扫描不显示这一块。文件比计数时多时写“已处理 A 个文件（计数时 T 个）”，不写成 A / T。
  阶段说的是当前目录（允许“第 1 个目录保存”之后是“第 2 个目录读取标签”，整体进度不倒退）；全部目录处理完时是“保存扫描结果”。
  目录序号所有成员可见，目录名称只在管理员的扫描详情显示。播报用 `aria-live="polite"`，只读阶段/目录那句话（变化时读一次），扫描详情的终态仍由状态标签的
  `role="status"` 播报。失败、取消、不完整停在停下的位置，换中性色并写“停在……”，不补满；取消请求中仍显示进度。不做滑块，不加键盘调节，不抢焦点。
- 扫描详情（2026-12-08 改版，管理员）：标题写开始时间（“<时间> 的扫描”），页头一行是阶段标签（`role="status"`）、触发方式（图标加文字）、完整重扫标签、结束的扫描写“用时 …”，
  不是成功的阶段再写一句阶段说明；运行中“取消扫描”在页头右侧。主体是 `scan-flow.tsx` 的“文件 → 曲目 → 专辑”三段：文件段取报告的处理数（没有报告时取进度快照，
  没成功结束写“/ 总数”），成功且有跳过时给“跳过 N 个”（把焦点带到诊断标题）；曲目、专辑写新增（大字）与更新、消失。运行中写“结束后统计”，`legacy`、`unavailable`
  写“没有统计”。运行中与没有成功结束时三段下面是进度行（百分比、阶段或“停止于…”、管理员才有的当前目录与局部计数、`partial` 的说明），成功的扫描不显示进度条。
  成功的扫描先列新增专辑再列诊断，没有成功结束的反过来。
- 新增专辑（`scan-added-albums.tsx`）：`ready`/`partial` 才请求报告；`unavailable`（或读取时 503 `scan_report_unavailable`）只说“无法生成本次报告，扫描结果已保存。”。
  一行一张：40px 缩略封面（`Cover` thumb）加两行文字，标题与艺人是扫描时的样子，第二行接 `albumMeta`（年份、碟数、曲目数）；现在还看得到就链接到当前所在的专辑，
  看不到时封面褪色、标“已不可见”、不给入口；不显示需要关注的数目；可能接替旧版本的在行尾放“认领”图标链接（`IconLink`，
  读屏名写接替了哪张），沿用 `/inbox?item=claim:<旧版本>&target=<新发行>`，不在这里创建认领命令。多于 5 张时先显示 5 张，“展开全部 N 张”后是整页加分页，“收起”回到第 1 页。
- 扫描诊断（`scan-diagnostics.tsx`）：按汇总的类别顺序分组，组头写类别与汇总的数目，组里逐行写相对路径（没有的写“没有对应的文件”）与说明；刷新是图标按钮；明细超过 100 条时说明只显示前 100 条。
- 概览“最近新增”（catalog 的 `RecentlyAddedPanel`）：所有成员可见，接口给最多 8 张，卡片复用 `AlbumGrid`/`AlbumCard`，“全部专辑”到 `/albums?sort=added_at_desc`；
  全部卡片放在 `useShelf` 横向书架中，溢出时在标题行显示翻页按钮，不再按列数截掉卡片。聚焦后卡片滚进可见范围；加载用 8 张占位，失败照常显示，成功且为空时整块不渲染，接口 404 按没有新增处理。
  app 的概览页通过 `renderPlay(group)` 传入 `AlbumCardPlay`，播放代表版本的可播放曲目；catalog 不导入 player。键盘按每张卡片的链接、播放键依次聚焦，触屏不显示悬停播放键。
- 用户内容（用户名、目录名、专辑与曲目标题等）允许任意位置换行（`overflow-wrap: anywhere`），超长值不撑破布局。**网格项与弹性项还要 `min-width: 0`**：
  `overflow-wrap: anywhere` 只让文字能折行，网格轨道与弹性项的“自动最小宽度”仍可能取内容的最小宽度（尤其是被 `content-visibility` 跳过、保留着上一次渲染宽度的分段），
  窗口先宽后窄时整页横向溢出；M1b 的 Playwright 有“先宽后窄”的回归用例。
- **“仅供读屏”的绝对定位元素需要定位祖先**：`VisuallyHidden` 与 `DataTable` 的 caption 是绝对定位的，没有定位祖先时它们的包含块是整个文档，不受主内容区裁剪，
  会把文档撑得比窗口还高，窗口本身能滚出一片空白。桌面外壳的两个滚动区（`.main`、`.sidebar`）因此是 `position: relative`；新增的滚动容器同样要这样做。
  Playwright 的 `expectNoDocumentScroll` 检查它（≥768px 时窗口本身不能再滚动）。
- 界面标签里的数字（“版本 2”“第 2 张”）用 `lining-nums`；作品标题里的数字保持标题字体默认的旧式数字。
- 表格里每一行都重复的链接文字（“查看详情”）用 `VisuallyHidden` 补上对象（如开始时间），读屏的链接列表里能分辨是哪一行。
- 原生 `<dialog>` 模态在最后一个可聚焦元素之后会把焦点交给浏览器界面或 `body`，不是严格的循环；测试断言“焦点始终在对话框内或
  在 `body` 上”，而不是要求严格循环。
