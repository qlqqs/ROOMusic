# 收藏与歌单的前端约定（M5 ② ③）

本文件记录 `features/personal` 与 app 层组合的已实现合同。接口形状见任务
收藏与歌单技术设计（本机归档 `.trellis/tasks/archive/2026-11/11-04-classical-m5-favorites/design.md`） §4–§6、§9 与后端
[个人数据合同](../backend/personal-contracts.md)；组件与状态的通则仍以[组件规范](./component-guidelines.md)、[状态规范](./state-management.md)为准。

## 归属与依赖

- `features/personal` 拥有收藏与歌单的 API、解码器、查询键、心形（`FavoriteButton`）、批量收藏状态范围（`FavoriteStatusScope`）、
  “添加到歌单…”与新建/改名对话框、收藏页与歌单页的内容（`FavoritesView`、`PlaylistsView`、`PlaylistDetailView`）、“播放全部”候选的读取
  （`usePersonalQueue`）与跨标签页刷新（`PersonalSync`）。它只导入 `shared`、`auth` 的会话范围与 `catalog` 的公开合同（封面、卡片网格、
  曲目安全摘要），**不导入 player、listening、governance**；这些 feature 也不导入 personal。
- 解码器只依赖 `shared/api` 与 catalog 的纯解码模块（`catalog/api/decoders`、`catalog/api/track-summary`），样本测试与真实服务用例可以直接导入。
  曲目安全摘要 `TrackSummary` 的解码器与显示规则（`trackTitleOf`、`trackArtistOf`）归 catalog，收藏、歌单（以后的搜索与艺人页）共用。
- app 负责组合：
  - `app/routes/track-actions.tsx` 的 `TrackActions` 是**所有曲目行的统一动作**：三个只有图标的按钮——播放、心形、“更多操作”菜单（下一首播放、加入队列、播放相似曲目、添加到歌单…，
    再接页面自己的项，例如“从历史中移除”、歌单的移动与移除），放在标题行右侧、时长左边，一行不换行；读屏名和悬停提示是 `playLabel`（“从这首开始播放”“播放 曲名”）、“收藏《曲名》”与“更多操作”（2026-11-07 起）。
    专辑页、历史页、收藏页、歌单详情、艺人页与全局搜索的曲目结果（M5 ④）都用它，不另造一套；搜索、艺人页等 `DataTable` 列表的动作列用 `besideRowHeader`，窄屏堆叠时留在行标题同一行，带 `contextRows` 的行双击等同于点播放；我喜欢的音乐、我的评分、歌单详情与播放历史用 `TrackTable`（见下文“曲目表与页头”）。
    “播放相似曲目”在曲目在场且声音分析可用时出现在“加入队列”之后，更多菜单和行右键菜单共用该项。
  - `app/routes/track-playback.ts` 是曲目安全摘要（历史条目同形）→ `PlayerTrack` 的唯一映射与“为什么不能播放”的判断。
  - `app/routes/personal-playback.tsx` 的 `PersonalPlayAll` 是收藏与歌单的“播放全部”。
  - `app/player-personal-actions.tsx` 把心形与“存为歌单”放进 player 的中立插槽；player 不导入 personal。
- 中立插槽：`PlayerBar.renderCurrentTrackActions(track)`、`PlayerQueue.renderQueueActions(tracks)`、`FullscreenPlayer` 的同名两个插槽（队列抽屉经 `QueueButton` 转交）；
  `AlbumDetailView.renderReleaseScope({ groupId, release }, children)` 包住选中版本的头部与曲目区；`HistoryView.renderRowsScope(items, children)` 包住历史表格。
  插槽函数保持引用稳定（`useCallback` 或模块级函数），曲目行才能跳过没有变化的重绘。

## 查询键与失效

- 全部在 `viewerQueryKey(generation, "personal", …)` 之下：`favorites` 前缀（两栏 `[favorites, kind, "list", {page, pageSize, revision}]`、
  批量状态 `[favorites, "lookup", {trackIds, groupIds}]`（ID 小写、去重、排序）、候选 `[favorites, "track", "queue"]`）；`playlists` 前缀
  （`list`、对话框逐页加载的 `list/picker`、`["id", playlistId, "detail" | "items" | "queue"]`、`containing-track`）。revision 没有时写 `null`。
- 心形切换成功：先把每一份已缓存的批量状态里**这一个目标**改成回执的值，再让 `favorites` 前缀失效。回执里的集合版本不当作整份旧状态的确认。
- 歌单写命令成功：先把已缓存的条目页与摘要里的歌单状态（版本号、曲目数）换成回执里的（紧接着的下一条命令不会因自己的上一条冲突），
  再让 `playlists` 前缀整体失效（列表、各歌单、`containing-track`）；删除先移除该歌单的查询。
- “播放全部”的候选用 `fetchQuery(staleTime: 0, gcTime: 0)` 在按下时读取，不后台预取、不留在缓存里。
- 跨标签页：`PersonalSync` 挂在已登录布局里，用 `BroadcastChannel("roomusic:personal")` 只发 `{scope: "favorites" | "playlists"}`，
  收到后只让自己当前代次的对应前缀失效、不再转发；窗口聚焦或页面重新可见时让 `personal` 前缀失效（不受 30 秒新鲜期限制）；同一次切回会先后触发这两个事件，1 秒内只失效一次。
  不传用户、内容或请求载荷；数据库的版本号仍是并发权威。

## 艺人收藏（M5 ⑤）

- “我的收藏”第二栏“艺人”（`?tab=artists`）：一行一位，名字链接到艺人页、下面是概况，心形在右；合并过的按合并后的艺人显示一次；暂时没有存在的曲目时标“暂时不可用”，仍可取消。
  保留行、翻页带集合版本与“列表有更新”与专辑一栏相同。艺人数据还在整理（503 `artist_catalog_preparing`）时只说一句，不显示成“还没有收藏”。
- `FavoriteStatusScope` 的 `artistIds` 另发一次 lookup（只带 `artist_ids`）：整理中只有艺人的心形读不到状态，曲目与专辑不受影响。lookup 的 `artists` 按输入 ID 回答，
  `resolved_artist_id` 是它现在对应的艺人；范围按两者都能查到。心形切换 409 `artist_catalog_not_ready` 时说“艺人信息正在整理，请稍后再试。”。

## 心形

- 一页一个 `FavoriteStatusScope`（一批 ID 一次 `POST /me/favorites/lookup`），范围里每个心形按目标读取；换一批 ID 时先沿用上一批已知的状态
  （`keepPreviousData`），不闪成不可用。专辑页的范围先只含专辑，版本详情到达后加上整版曲目（最多 10,000）。播放器栏与正在播放页各自一个只含当前曲目的范围。
- 切换是乐观的：进行中的切换（任何组件发起的）由范围经 `useMutationState` 叠加成目标值显示；失败后叠加消失，自然回到服务端的状态，
  不需要逐份回滚缓存，也不会把别的目标的并发切换一起回滚。同一目标的切换共用写操作键 `[personal, "favorite-toggle", kind, id]`，
  进行中再点不起作用（`busy`，焦点留在按钮上），PUT 与 DELETE 不会交错到达。
- 失败就近说一句：“没能收藏，请稍后再试。”“没能取消收藏，请稍后再试。”“已经找不到它了。”（404）；结果不确定（网络、无效响应、5xx）时说
  “不确定是否成功，正在重新读取。”。结果不确定的目标记在按 QueryClient 隔离的共享标记里（`unconfirmed-favorites.ts`，键含会话代次），
  **所有位置**的同一目标都保持忙碌，直到某个范围读到一次在标记之后才开始、并且成功的批量状态（用单调序号比较读取开始与标记的先后，不用时钟）；
  确认时把确定的值写进每一份已缓存的批量状态再解除。重读也失败时仍然不能切换，每个位置说“没能确认是否已收藏。”并给“重新读取”（重新读取全部批量状态）。曲目行把这句话放进行内提示；播放器栏放不下，只给读屏。
- 读屏名称固定是“收藏《标题》”，状态由 `aria-pressed` 表达；状态还没读到时按钮不可用并以悬停提示说明（`tooltip`，不用 `title`）。

## 我的音乐的页面与侧栏（2026-11-07 起）

- 侧栏“我的音乐”一组（在“聆听”之后、“管理”之前）：我喜欢的音乐 `/me/liked`、我的收藏 `/me/favorites`、播放历史 `/me/history`、我的歌单 `/me/playlists`。
  没有共同的页签布局，每页自己的 `Page` 标题与侧栏名字一致；我喜欢的音乐与歌单详情用封面页头（`Page.header`），歌单详情的 `h1` 与浏览器标题是歌单名（2026-11-08 起）。
- “我的歌单”的名字是去歌单列表页的链接，旁边是无边框的展开收起图标按钮（读屏名“歌单列表”，`aria-expanded`）。展开后列出 `usePlaylists(1)` 的歌单
  （与歌单页第 1 页同一个查询键，新建、改名、删除之后跟着刷新；最多 20 个，按最近修改倒序），当前所在的歌单高亮；总数多于这一页时末尾是“全部歌单”。
  展开状态存在 `localStorage`（`roomusic.nav.playlists-expanded`），默认展开；收起时不请求歌单。手机在“我的”页列出歌单与新建入口。
- 侧栏的播放来源标记由 app 的 `PlaybackOriginProvider` 记录本页最近一次喜欢列表或歌单“播放全部”的曲目序列；当前队列前段仍匹配且当前条目在此段才显示，暂停时音柱静止。刷新或换会话清空来源，不从曲目交集猜测歌单；服务端尚未提供跨设备的来源身份。侧栏没有单个专辑项，专辑播放状态在专辑页显示。
- `/me` 为“我的”入口页；旧地址 `/me/favorites?tab=tracks` 在路由的 `beforeLoad` 里转到 `/me/liked`，页码跟着转并替换历史项。

## 我喜欢的音乐（`/me/liked`）与我的收藏（`/me/favorites`）

- 我喜欢的音乐是收藏的曲目（`LikedTracksView`），整页由它渲染（封面页头、“歌曲 N”、曲目表与翻页）；`page` 只在 2 及以上时写进地址。
- 我的收藏（`FavoritesView`）有“专辑 / 艺人”两栏：`?tab=artists`（专辑是默认，不写）与 `page`（2 及以上才写），两栏各自翻页；艺人一栏只在艺人功能可用时出现，不可用时不显示切换。
- 三个列表超出末页时都在读到真实总数后替换成末页；翻页版本、回到顶部与“列表有更新”在 `favorite-list-parts.tsx` 里共用。
- 专辑栏是与专辑库同一种网格（`AlbumGridLayout`），可见的专辑整张卡片是链接，心形在卡片下方（不放进链接）；暂时没有可见版本的专辑灰色、
  标“暂时不可用”、没有链接，仍可取消收藏。收藏的曲目用 `TrackTable`，序号按当前页偏移连续编号，没有“收藏时间”列；文件缺失的行灰色、标“文件缺失”、不能播放但可以取消收藏。
- **保留行**（`useRetainedRows`）：第一次读到这一页时记下顺序与内容；之后服务端已经没有的行（刚取消收藏的）留在原处、心形变空心，可以马上点回来；
  后台重新读取、窗口聚焦、其他标签页的通知都不让它消失。服务端多出这一页没显示的行时只提示“列表有更新。”与“刷新”，不自动挤进来。
  换页、换栏、按“刷新”或重新加载才按服务端的列表重新显示。保留层只是显示，不往 Query 缓存里塞伪造的收藏；还有保留行时不规范化页码。
- 翻页带集合版本：点页码链接时把当前页的 `revision` 带给目标页；服务端返回 409 `favorites_changed` 时丢掉它、从当前版本重新读，不把两个版本拼在一起。
  直接打开某一页不带版本。

## 曲目表与页头（2026-11-08）

- `TrackTable` / `TrackTableRow`（`features/personal/components/track-table.tsx`）：我喜欢的音乐（“收藏的曲目”）、我的评分、歌单详情（“歌单曲目”）与播放历史（listening，经 personal 的公开入口）共用。
  交互与专辑曲目表相同（2026-12-02）：`TrackActions` 用 `playPlacement="lead"`，播放按钮绝对定位在序号一格，精确指针下悬停或聚焦时换掉序号，触屏常驻；双击行等同于点它（`shared/lib/track-row-gestures.ts`）；
  当前曲目由 app 用 `useCurrentTrackMarker` 经 `CurrentTrackScope` 传入，序号换成音柱（catalog 的 `Equalizer`）、标题强调色加粗。
  专辑之后的列默认是“发行”；页面可以用 `details`（表）与 `details`（行）换成自己的列：播放历史是“最近播放”（相对时间，悬停看完整时间）与“播放 N 次”。
  div 加 `table`/`rowgroup`/`row`/`columnheader`/`rowheader`/`cell` 角色，表头依次是 `#`、标题、专辑艺人、专辑、发行、（操作）、时长，各行用 subgrid 与表头对齐。
  标题下只在曲目艺人与专辑艺人不同时小字写曲目艺人（与专辑页规则相同）；专辑艺人用 `album_artist`，没有时退回发行艺人；专辑名链接到专辑（文件缺失时是纯文字）；发行只写年份。
  `sortable` 时最前面多一列拖动把手：能悬停的设备上把手平时透明，悬停、聚焦或拖动这一行时出现，触屏一直显示。
  容器窄于 640px 时去掉表头，折叠成“[把手] 序号、标题 + 次要信息一行（专辑艺人 · 专辑 · 年份，放不下省略）、操作、时长”，不横向滚动。
  rowgroup 里只能放行：歌单的 `DndContext` 包在 `TrackTable` 外面（dnd-kit 不传 `accessibility.container` 时把读屏说明与播报区渲染在原位）。
- `CollectionHero`（`collection-hero.tsx`）：左封面（歌单是拼图封面，我喜欢的音乐是心形 `LikedCover`，播放历史是时钟；后两者都是 `IconCover`：最近那首的专辑封面压白色图标，没有封面时金色淡底），右边 `h1` 标题（歌单后有铅笔“改名”）、`Avatar` 与用户名（歌单加创建日期）、
  “播放全部”与“···”（`PersonalPlayAll` 的 `trailing`；我喜欢的音乐没有“···”）。背景从 `useArtworkTint`（catalog，24×24 取样封面饱和色、
  低饱和返回 null，按资源缓存）的淡色渐变到页面底色；没有颜色时用中性淡色，我喜欢的音乐用金色淡色。容器窄于 560px 时封面缩小，仍是左封面右信息。
- `SongsHeading`：页头下的“歌曲 N”（`h2`，`tabIndex=-1`），翻页与移除后程序把焦点放在这里；歌单旁边灰色小字写总时长，播放历史写计次规则。
  播放历史清除全部后“歌曲 N”随空状态消失，焦点落到页头标题（`CollectionHero` 的 `titleRef`）；“清除全部历史”在页头“···”（历史操作）里。

## 歌单

- 写命令都带幂等键（`useIdempotentCommand`）：一次用户意图一个键；结果不确定时界面给“重试”，用**同一个键与同一个请求**重发，不换键、不重新取版本；
  改了输入再提交就是新的意图。除新建与撤销外都带读到的 `expected_revision`；409 `revision_conflict` 时说“歌单刚在别处改过，已重新读取，请再试一次。”，
  不自动用新版本重发。
- 列表（`/me/playlists`）：卡片是封面拼图（前四个文件还在的不同专辑，文件没了的专辑由后端跳过；不足四个用第一个；第一个没有封面就是文字版面）、名字、曲目数与总时长
  （口语写法 `formatSpokenDuration`，如“12 首 · 1 小时 20 分钟”；有时长未知的曲目时已知时长只是下限，写成“1 小时 20 分钟以上”，不加括号说明；全都未知只写曲目数）。“新建歌单”只要名字，建好后进入这个歌单。
- 详情（`/me/playlists/{id}`）：侧栏里这个歌单高亮；封面页头里是歌单名（`h1`）与铅笔“改名”、头像、用户名与“YYYY-MM-DD 创建”、“播放全部”与“歌单操作”菜单（“删除歌单”，确认文案“歌单《X》会被删除，不能恢复。”）；页头下“歌曲 N”旁边是总时长。没有“全部歌单”链接（侧栏有入口）。
  撤销让歌单超过上限时显示“歌单比上限多 N 首，先移除一些才能再添加。”。同一时间只有一条修改在进行，其他入口暂时不可用。
- 排序：行首把手用 `@dnd-kit`（`PointerSensor` 覆盖鼠标与触屏，把手 `touch-action: none`；`KeyboardSensor` 空格拿起、方向键移动、空格放下、Esc 取消，
  中文播报）。拖动只在当前页内，放下后先按新顺序显示，提交 `action: "before"`：锚点是放下后紧跟着的条目，本页最后时用 `page_after_item_id`（整个歌单最后时是 null）；
  失败时回到原顺序。“更多”里的上移、下移、移到最前、移到最后按整个歌单移动，首尾时对应项不可用；移出本页时提示移到了第几首、第几页。
  修改进行中把手不设 `disabled`（键盘放下后焦点不丢），只是不能开始新的拖动。
- 移除不弹确认：成功后提示“已移除《X》”并给“撤销”，焦点回到“歌曲 N”标题（打开菜单的那一行已经不在了）。撤销只带 token，按服务端回执的位置说
  “已放回《X》，在第 N 首。”或“《X》已在歌单里。”，位置在别的页时跳到那一页。只显示最近一次移除的撤销。
- “添加到歌单…”对话框：歌单按最近修改倒序逐页加载（“显示更多歌单”）；一首时已包含它的歌单标“已在歌单里”、满了的标“已满”，都不可选；
  对话框里可以直接新建并加入（同一个请求）。结果在原处说：一首“已加入《X》。”，一批“《X》：已加入 N 首，M 首已在歌单里。”。
  专辑头部的“添加到歌单…”加入当前选中版本的全部曲目（碟序、轨序）；队列的“存为歌单”按队列顺序去重（只留第一次出现），名字预填“队列 年-月-日”（本地日期）。
- 名字：去掉首尾空白后必填，最多 100 个字（按 Unicode 码点，与后端一致），不能有控制字符，可以重名。
- 导入 M3U（2026-12-06）：列表页“新建歌单”旁与空状态里各有一个上传图标按钮（读屏名“导入歌单”，提示“导入 M3U 歌单”），可多选；
  在这一页把文件拖进窗口任何位置也能导入（`usePlaylistFileDrop` 监听 window，只认带 Files 的拖放，进出计数防闪烁，整窗显示“松开以导入歌单”）。
  选中或拖入的文件只收 `.m3u/.m3u8`（按扩展名），混入别的文件时顶部提示忽略了几个，一个都没有时提示只能导入这两种。结果对话框开着时再拖入，列表描虚线、放下排到后面。
  `useImportPlaylists` 按顺序逐个 `apiUpload`，每个文件一个幂等键，一个失败不影响其余；结果不确定时右侧“重试”图标按钮沿用同一文件与同一个键。每建好一个就让 `personalKeys.playlists` 失效并通知其他标签页。
- 导入结果（`ImportPlaylistsDialog`）每个文件一行，三列：状态图标（虚线圈等待、转圈进行中、对勾完成、禁止号整份没对上、警示三角出错）、歌单名链接（未建成时是文件名）、右对齐的“收入 / 条目”
  （条目 = 收入 + 超出上限 + 未找到，不含重复）。下面一条细分段计量条：实心按路径、斜纹按歌名、灰色超出上限、空着的是未找到；说明行写来源文件名，斜纹与灰色两项前有同花纹的小色块作图例。
  “N 项未找到”在说明行右侧，展开后每条是文件名、所在目录（一行省略）与“第 N 行”，网络地址整串显示并说明“网络地址，不能导入”；截断时说“只列出前 N 项，共 M 项。”。
  `playlist_import_empty` 是中性的一句说明，不是错误框；其他失败用警示色并带请求 ID。底部状态进行中“正在导入 i / n”，结束后汇总新建了几个歌单、共几首、几个文件未导入。
  导入进行中“完成”和关闭都不可用，打开时焦点放在列表上。点“完成”后新歌单卡片带 `data-fresh` 描一圈强调色，2.4 秒淡出（减少动态效果时只描边）。
- 导出：详情页“歌单操作”菜单的“导出为 M3U8”用 `<a download>` 直接下载 `/export`，不经 fetch。
- 系统歌单（2026-12-09）：歌单状态带 `system_kind`（目前只有 `"daily_mix"` 每日推荐，普通歌单是 null，解码器必填）。系统歌单只读：
  - 列表卡片左下角压小日期签（`DailyMixStamp`），名字后有锁（`SystemPlaylistBadge`，提示“这个歌单由系统维护，不能编辑”）；侧栏 26px 小封面不放日期签。
  - 详情页头名字后是锁，归属行换成“每天 0 点自动更新”这类说明；没有改名、删除、拖动、上移下移与移除，行菜单仍可收藏和加入其他歌单；“你还没怎么听过”的曲目在标题前有金色小圆点（`FreshMark`，取每日推荐的 `fresh_track_ids`）。
  - 播放全部右侧多一个换一批图标按钮；“歌单操作”菜单是“另存为歌单…”（读播放队列，名字预填“每日推荐 年-月-日”，只存在场曲目，有文件缺失时提示里说明没放进去几首）与导出。
  - “添加到歌单…”对话框不列系统歌单。服务端对系统歌单的写命令回 409 `playlist_read_only`。
- 每日推荐的缓存是 `personalKeys.dailyMix(g)`（在 personal 前缀下）。换一批成功后直接写这份缓存、让歌单查询失效，并向其他标签页依次发 `dailyMix` 与 `playlists` 两个范围。
- 歌单列表头部与空状态里有 `generate` 插槽，由 app 放管家的“用 AI 生成歌单”按钮（personal 不导入 steward）。

## 播放全部

收藏的曲目与歌单的“播放全部”每次按下都读一次候选（服务端先去掉文件缺失的，再按顺序取前 10,000 首并给出省略数），
再去掉这个浏览器放不了的，用一次 `playTracks` 替换当前队列（原来的队列满了也不影响）。提示把三组数分开说：
“已选择 N 首。跳过了 M 首文件缺失、U 首不能在这里播放。另有 O 首超出 10,000 首的上限，这次没有放进来。”；一首都不能播放、读取失败或会话变了时当前队列不变。
行内的“下一首播放 / 加入队列”仍按队列剩余容量整批检查，放不下就整批拒绝。

## 星级（评分，2026-11-25）

- 组件都在 `features/personal`：`RatingStatusScope`（一页一次 `POST /me/ratings/lookup`，艺人另发一次；做法同 `FavoriteStatusScope`，`keepPreviousData`）、
  `RatingStars`（无状态滑块）、`RatingControl`（接上范围与写入）、`useRatingPopover`（浮层）、`useRatingMenuAction`（“更多操作”里的“评分…”）、`RatingBadge`（曲目行只读小星）。
  凡是放了心形范围、又有曲目行动作的地方（`TrackFavoritesScope`、专辑页、艺人页、我喜欢的音乐、歌单、播放器栏）都要同时放 `RatingStatusScope`，否则 `useRatingStatus` 抛错。
- 星级是 `role="slider"`，一个 Tab 停留点；读屏名“评分《标题》”（艺人“评分“名字””），值“3 星”/“未评分”，预览时“3 星，按 Enter 保存”。
  方向键与 Home/End 只移动预览，Enter 写入；Delete/Backspace 清除；数字 1–5 直接写入；Esc 先放弃预览（`stopPropagation`，不关浮层）。点当前星级清除。
  不用 radiogroup：radio 的方向键每按一下就选中一次，会逐级写入。
- 写入乐观：进行中的值经 `useMutationState`（写操作键 `[personal, "rating-write", kind, id]`）叠加显示，失败后回到服务端的值并说“评分没有保存，请稍后再试。”。
  评分的 PUT/DELETE 是幂等的，结果不确定时只让评分查询失效重读，不像心形那样锁住目标。跨标签页同步用 `PersonalScope` 的 `"ratings"`。
- 放置：专辑页、艺人页头部在心形右侧，`placement="header"` 时宽屏前面一条细线、窄屏（≤767px）排到操作行最后单独一行；曲目行“更多操作”第一项“评分…”（提示列是当前星级），
  评过分的行在动作图标左侧显示只读小星（`role="img"`，读“N 星”）；播放器栏心形右边一颗星（评过分实心带数字，读屏名“评分《标题》：3 星”），点开浮层；全屏播放器直接放五颗星。
- 浮层 fixed 定位在打开它的元素旁（菜单选中时焦点已回到“更多操作”，取 `document.activeElement` 作锚点），打开时焦点在星级上（div 不受 React `autoFocus` 管，挂载后手动 `focus()`）；
  写入成功后停 600ms 再关并还焦点，失败时不关。Esc、外部按下、Tab 离开、滚动或缩放时关闭。
- 测试：`fake-personal.ts` 带一个内存评分替身；交互用例在 `rating-interactions.test.tsx`。

## 我的评分（`/me/ratings`，2026-11-25）

- 地址：`tab`（tracks 默认，不写）、`min`（2–5，1 默认不写）、`sort`（recent，rating 默认不写）、`page`（≥2）；`router.tsx` 的 `validateSearch` 把不合法的值写成 undefined。换栏、换筛选、换排序都回到第 1 页。
- `RatingsView`（personal）给出三栏、工具行与列表；app 的 `RatingsPage` 经插槽给曲目栏的“播放全部”（`PersonalPlayAll` 的来源 `{kind:"ratings",minRating,sort}`，播放来源键 `"ratings"`）与每行动作。侧栏“我的音乐”在“我的收藏”之后，图标 `Award`（“我的收藏”已用星）。
- 筛选 `RatingFilter`：五颗星的 radiogroup（读屏名“筛选”，每颗“N 星及以上”，第 1 颗“全部评过分的”），方向键与 Home/End 移动并选中，点当前那颗回到全部；和评分的星级形状相同但不共用状态。排序是一个图标按钮，读屏名“排序：按评分”/“排序：最近评分”。
- 每项可直接改评分：列表查询键在 `[personal,"ratings","list",…]` 下，评分写入让评分的全部查询失效，本页按新值重新读取，条目移位或被筛掉（不像收藏页保留已取消的行）。曲目行宽屏放可改的星级、隐藏动作里的只读小星；窄屏只留只读小星，改分走“评分…”。专辑卡片与艺人行用 `size="sm"`（固定 24px 一颗，320px 两列卡片放得下）。
- 空状态：没有筛选时“还没有评过分的曲目”并说在哪里打分；有筛选时“没有 4 星及以上的专辑”并给“看全部评过分的”。
