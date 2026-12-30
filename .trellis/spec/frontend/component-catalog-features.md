# 已实现的组件目录：各功能

> 从[已实现的组件目录](./component-catalog.md)拆出，章节编号不变。

## 已实现的专辑组件（M1b，`features/catalog`）

2026-11-14 起专辑页头（`AlbumHeader` 经 `Page header` 渲染、操作行与“更多”菜单）、版本标签、曲目行序号位播放与双击播放、`Cover variant="thumb"` 以[专辑与播放器布局](./album-and-player-layout.md)为准。

| 组件 | 约定 |
| --- | --- |
| `Cover` | 正方形封面：详情保留裱边，网格卡片去掉卡纸边框、仅保留细线与圆角；不加滤镜，真实封面 `object-fit: contain` 不裁切；四态（加载中的同尺寸底色、已加载、没有封面的唱片图标占位、加载失败加“封面无法加载”）由 `data-state` 表达，占位里不排标题（标题就在旁边）；占位图标随封面缩放用列方向弹性盒里的百分比宽度，不给每个封面框开 `container-type`（2026-11-24 实测：收藏页一屏卡片加超长标题时首次绘制卡住约 5 秒）；`variant="card"` 是装饰（`alt=""`、懒加载、对读屏隐藏），`variant="detail"` 有替代文字（“《标题》封面”“《标题》没有封面”）并在失败后提供“重新加载封面”（换 `key` 重新挂载图片，浏览器重新发请求）。只引用同源的封面接口，不拉外部图片 |
| `AlbumCard`、`AlbumGrid` | 卡片主体是一个 `Link`（里面没有按钮），可选 `renderPlay(group)` 在链接之外渲染播放键；精确指针悬停或键盘聚焦时显现，触屏不显示，由 app 组合播放逻辑，catalog 不导入 player；链接的可访问名称含标题与艺人，标题最多 3 行（`line-clamp`，完整文字仍在 DOM 里）；网格 `repeat(auto-fill, minmax(var(--cover-grid-min), 1fr))`（160px，窗口 ≥1600px 为 184px）；“N 个版本”只在 `release_count > 1` 时出现，单版本组没有版本字样 |
| `AlbumFilters`、`AlbumListView` | `FilterField` 即时筛选（250ms，一次输入过程一条历史），清除后焦点回到输入框，字节超限在字段旁说明且不写地址；“需要关注”用 `FilterChip` 立即生效，排序用 `SortMenu`。结果数用 `aria-live="polite"`，“正在更新…”只给看得见的人；翻页时旧结果保持可见并标 `aria-busy`；点页码链接时滚到结果标题并聚焦 |
| `AlbumDetailView` | 页面标题与 h1 取决于选中的版本，所以详情自己渲染 `Page`（路由组件不包 `Page`）；头部用组详情里的摘要先渲染，曲目区单独显示加载态；选中的版本读详情得到 404 时就地提示并给出办法，不影响页面其余部分 |
| `AlbumHeader`、`VersionNav` | 头部是封面加概况：一行灰色小字、细竖线分隔、只写值（`ul[aria-label="概况"]`，每项带只给读屏的“年份：”等标签；年份未知不写，介质多于 1 张才写“N 张碟”，流派与总时长有才写，整张都是 CUE 分轨时最后写“CUE 分轨”，有一首曲目时长未知就不写总时长，总时长用 `formatSpokenDuration` 口语写法；窄屏换行时分隔线不出现在行首，2026-11-08 起）；发行标签（`VersionNav`，放进 `AlbumHeader` 的 `releases` 槽，在操作行下面，2026-12-29 起）是 `<nav aria-label="发行">` 里的链接，不是 ARIA 标签页：每个标签是 24px 小封面、年份与区分项（`release-label.ts` 的 `labelReleases`（返回发行与短名的配对列表），与对比列头共用），读屏名与悬停提示相同，再加介质、介质数与曲目数（按 `parts` 逐项判断，已当区分项的不重复）；生效中的默认发行只带书签图标、读屏名写“默认发行”（所有成员可见，自动选择时没有）；行末细分隔线之后的“对比”（读屏名“对比发行”）以当前发行为基准打开对比对话框，它换到行首时（`useLineStarts`）不画分隔线 |
| `VersionComparisonDialog`、`ComparisonGrid`、`ComparisonStack`、`SharedFacts`（M4，2026-12-29 重做） | `ModalDialog`（不给 `size`，宽度由类名决定：随列数变化、最宽 `min(1320px, 100vw - 边距)`）、最高 90vh，标题行 sticky（发行多时带 `useShelf` 的翻页按钮）、内容在对话框内部滚动，初始焦点在标题上；内容只在打开时挂载（打开后才请求），加载时按组详情的发行数预留宽度。模型在纯函数 `comparison.ts` 的 `comparisonModel`：基准是正在查看的发行（不在数据里时取第一列、`current` 为 null），各发行都相同的项进 `shared`（顶部“相同”一行），全空的行不出现，标题与专辑艺人只在不同时成行，编号与条码不标不同，时长占比按最长发行、曲目数差相对基准；格里不放来源标记。宽屏是每个发行一列的真表格（显式 ARIA 角色、读屏标题“各个发行的对比”），左侧 sticky 的图标栏是行标题，滚动区隔离层叠上下文以免图标栏盖住吸顶标题，打开时将正在查看的列滚入可见区且不移动标题焦点；格的状态 `base` / `same` / `differs`，不同的格左侧金色竖线加读屏文字“（与正在查看的发行不同）”（没有正在查看时写“（与“名字”不同）”），大号数字与长度条 `aria-hidden`、另有只给读屏的完整写法；没有值写“—”加读屏的“没有记录”。`(max-width: 639px)` 时改为 `ol` 堆叠，每个发行几行短写法，不同的值加粗加金点，时长与曲目后显示相对基准的非零曲目数差。列头下的“查看此发行”关闭对话框并切换发行 |
| `ReleaseMedia` | 一张介质时直接是 `<ol role="list">`，多于一张时每张一个 `<section aria-labelledby>`，三张及以上时顶部加跳到每一张的胶囊（`MediaJump`，2026-11-29 起：细框胶囊写“第 N 张”加曲数，读屏名是“第 N 张，12 首”；一行放不下横向滑动；吸在顶栏下面——宽屏贴主内容区顶边、窄屏让开顶栏——吸住时底边一条分隔线；标题已越过胶囊行的最后一张是当前项，金色浅底加粗、`aria-current="location"`，点了的那张滚到底也排不到顶时仍算当前；点击把焦点放到分段标题上并滚到胶囊行下面，不改地址），表头只在第一张出现；栏目按整个版本判断（`data-artist`、`data-composer`、`data-has-actions` 组合出 `--cols`，窄容器直接覆盖 `grid-template-columns`）：有曲目艺人与专辑艺人不同（或艺人有修正、补全标记）时才有“艺人”一栏，作曲一栏只写 `ownTrackCredits` 去掉页头共同署名后的作曲，整张都是 CUE 分轨（`allCueTracks`）时行内不标“CUE 分轨”（页头概况写一次）；窄容器没有第二行时标题跨两行居中；分段用 `content-visibility: auto`，占位高度只写块方向的 `contain-intrinsic-block-size`（简写 `contain-intrinsic-size` 带一个值会同时给宽度，窄屏上被跳过的分段有 480px 的固有宽度，整页横向溢出）；古典作品（⑧）：同一张介质里相邻且 `work.index` 相同的曲目由纯函数 `groupTracksByWork` 归成一项，渲染为作品小标题（作品名，右侧是组内总时长，任一首未知即未知）加嵌套的 `ol`（`aria-labelledby` 指向作品名），组内行只写 `work.movement ?? title`，其余照常；`work` 全为 null 时结构不变 |
| `ReleaseFacts`、`EvidenceSection`、`FieldMarkTag` | 发行信息里没有值的条目不列出（发行日期只在比年份细时列，首发日期与发行日期相同时不列，地区写中文名）；来源图标 `FieldMarkTag`/`FieldLayerMark` 按接口的 `field_layers` 取显示层：人工修改（铅笔）、来自 MusicBrainz 等外部资料（地球）、模型修正（机器人）、程序推断（魔术棒），只有图标，文字在悬停提示与读屏名（`role="img"`），扫描值不标；专辑名的图标在 `h1` 外，标题的读屏名只是专辑名。“取值来历”是 `Disclosure`（折叠时不渲染内容，换版本用 `key` 回到折叠），内容见[界面布局的专辑详情一节](./album-and-player-layout.md#专辑详情)：`provenance-digest.ts` 把 `provenance` 归纳成对照行、外部补上的字段与一致项数（纯函数），两边只写值、不逐字标差异（2026-11-29 去掉 `TextDiff`），`EvidenceSourceButton` 是管理员按需读取的出处浮层 |
| 共同署名（`track-credits.ts`） | `sharedTrackCredits` 找出版本内全部曲目共有的署名组（至少两首，按细分或角色分组，以排序后的姓名集合比较，展示顺序沿用首曲），由页头的 `SharedCredits` 列一次（“全部曲目 作曲 甲 钢琴 乙”，组与组之间只靠留白分开，读屏另有标点）；`ownTrackCredits` 只保留没列进页头的组，用在曲目行的作曲一栏与右栏的 `TrackInfo`（名字已写在曲目艺人里的演奏者不再列）。有 `detail`（乐器或工种）的按细分成组，组名用 `creditDetailLabel`（已知键中文名，歌词或标签原写法原样），否则按角色、组名用 `creditRoleLabel`；组与名字都按接口顺序（后端按作词→作曲→编曲→指挥→演奏→制作人排好） |
| `labels.ts` | 署名角色、署名细分、证据字段、来源、可信度、处理方式、原因码与归组方式的中文名；清单按后端当时的取值核对，**未知取值原样显示**，后端新增取值不会让页面出错（样本里出现过的取值都有中文名，由测试保证） |

## 已实现的受治理操作组件（M3，`features/governance`）

管理员的受治理写操作、元数据页与待认领页（M4 第三项）的组件约定已移到 [governance-components.md](./governance-components.md)（本文件接近 24 KB 的上限；内容原样搬移，之后的增补写在那里）。

## 已实现的外部来源组件（`features/curation`）

| 组件 | 约定 |
| --- | --- |
| 来源的状态（`features/curation/identification-state.ts`） | 一个来源对一张专辑的状态只在这里判断：已匹配 → 停用 → 已确认不匹配 → 有冲突 → 后端给的 `unresolved`（查询出错、等待重试、线索不足）→ 没认出 → 还没查。来源对照、头部小标签与专辑页的“外部识别”共用。来源对照与小标签的说法也在这里；专辑页只有还没有结论的来源用它，有结论的写“已匹配、未匹配、有冲突”（`matchStatusText`）。整张专辑的结论（`sourcesVerdict`）按“已认出 → 分不出版本 → 查询出错 → 等待重试 → 还没查 → 没认出 → 线索不足”取第一个：有一个来源没查完，就不写“都没认出” |
| `SourceTable`（待处理页的专辑详情） | 所有能识别专辑的来源按识别顺序一行一个：名称与查询经过、结论、操作；停用的灰显，已删除插件留下的结论也列出并可撤销。查询出错和等待重试的写原因与下次时间（`unresolvedText`），出错的是别的来源（识别 MusicBrainz 时的 AcoustID）时写出它的名字。MusicBrainz 有冲突时逐行列出候选，“选这个”按快照选定；还没有对应时（没认出、线索不足、查询出错、等待重试、还没查）粘贴发行编号或地址，先预览会改几个字段再点“就是这张”。插件按名字“找候选”，选“就是这张”直接对应，不核对曲目结构（ADR 0012 D12） |
| “确认都不匹配…”（`DismissForm`） | 没有来源认出、并且后端说有可以确认的来源（`dismissible`，与忽略入口同一个判断）时才出现；理由必填、最多 1,000 字，一次忽略这张专辑的所有来源，本地文件变了才重新识别；成功提示带“撤销” |
| `ReleaseMatchResults`、`MatchCandidates`（专辑详情的“外部识别”） | 管理员的折叠区块，每个来源一行；还没有结论的排在前面，写状态、原因和下次时间；有冲突时下面列候选，网页上只能选 MusicBrainz 的，插件候选只列出。“重新查询”针对整张专辑，只放在一行：先是还没有结论的，再是有冲突或没认出的，最后是已匹配的 |

候选或专辑在操作之前变了（409 `item_stale`）时写明已更改并请用户刷新，不自动重试；选定、对应与撤销的结果都弹在顶部；`SourceTable` 里的共用一个键，后一次替换前一次。

## 已实现的收藏与歌单组件（M5 ② ③，`features/personal`）

心形、批量收藏状态范围、收藏页、歌单页、“添加到歌单…”对话框与各页共用的曲目行动作（`app/routes/track-actions.tsx`）的约定写在
[personal-guidelines.md](./personal-guidelines.md)。

## 已实现的歌词组件（M2b，`features/player`）

| 组件 | 约定 |
| --- | --- |
| `LyricsPanel({ trackId })` | 自己取数（`useTrackLyrics`），经 `QueryContent` 呈现加载（普通文字）、失败（`FailureNotice` 加“重试”）、没有歌词（空态）、纯文本与同步五种状态；同步与纯文本子组件按曲目 `key` 重建，关闭跟随等局部状态不带到下一首；面板 `position: relative`，内部框架绝对铺满所在格，歌词再长也不撑高“封面 \| 歌词”那一行（窄于 760px 的单栏改为随内容增高、最高 60vh） |
| 同步歌词 | `<ol role="list">`（`list-style: none` 会让部分读屏丢掉列表语义，所以显式写 role），每组一个 `<li>`，当前组 `aria-current="true"`，`data-state`（`past`、`active`、`upcoming`）驱动样式；媒体可拖动时每组是 `<button>`，用 roving tabindex（只有当前组可 Tab 到，方向键、Home、End 移动焦点），不可拖动时是普通文本，可滚动区域本身可聚焦（axe 的 `scrollable-region-focusable`）；可滚动区域用 `role="group"` 加名称，不再用第二个名为“歌词”的 `region`（axe 的 `landmark-unique`） |
| 跟随滚动 | 目标位置由 `offsetTop` 相对滚动容器（容器必须 `position: relative`）计算，列表本身不能定位；只有用户输入事件（滚轮、触摸、滚动键、点滚动条）暂停跟随，不监听 `scroll`；`scrollTo`、`matchMedia` 在 jsdom 里没有实现，由 `test/setup.ts` 提供默认桩，需要断言的测试自己替换 |
