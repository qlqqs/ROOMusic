# Frontend Directory Structure

## 现状与意图

2026-10-01 的 M1a 已按下面的结构重建 `frontend/src/`。目录只为获批页面和真实消费者建立，不预建空文件夹；
M2a 已建立 `player`，M3 已建立 `governance`，M5 ② ③ 已建立 `personal`，M5 ⑤ 已建立 `artists`，M6 C3/C4 已建立 `steward`；M7 E1 已建立 `curation`（自动整理的管理员接口、设置页的区段、概览的状态行与一次性提示）；通用 `operations`（Change Set 与审批）随对应获批阶段建立，
基础 Release 搜索由 `catalog` 拥有，不为它新增搜索服务。
设计变量集中在 `styles/`，不复制设计工具的运行时。

## 实际布局

```text
frontend/
├── e2e/                            # Playwright 冒烟；受控后端在 e2e/support/api-mock.ts，响应取自后端样本，专辑的长内容与多版本数据在 e2e/support/albums-data.ts
├── playwright.config.ts            # 路由模拟
├── playwright.real.config.ts       # 隔离真实Go服务与原生音频；脚本启动
├── public/licenses/                # 只有 README.txt（2026-11-07 起不再打包网页字体）
└── src/
    ├── main.tsx
    ├── app/
    │   ├── providers.tsx           # QueryClient、会话、Router 的装配
    │   ├── runtime.ts              # createAppRuntime：缓存、会话控制器、路由与清理的唯一接线
    │   ├── router.tsx              # 路由树与守卫
    │   ├── brand/                  # 品牌标志 BrandMark（界面用 logo-small.svg）与标签页图标 favicon.svg（带深色模式）；大图原稿在 docs/brand/
    │   ├── shell/                  # 外壳、侧栏、窄屏导航、身份区、导航项
    │   ├── routes/                 # 页面组合与整页状态（登录、无权限、不存在、服务不可用）；跨 feature 的组合（如历史页的播放动作 history-playback.tsx）
    │   └── *.test.tsx              # 页面级测试：经应用运行时与替身后端验证整页行为
    ├── features/
    │   ├── auth/                   # 初始化、登录、退出、会话生命周期与跨标签页同步
    │   ├── members/                # 成员列表与管理（管理其他账号，生命周期与 auth 不同）
    │   ├── library/                # 目录、目录操作记录、扫描记录、扫描详情与诊断
    │   ├── player/                 # 播放器：api、engine（含计次跟踪器、歌词分组与定位）、provider、能力查询、底栏、歌词面板与正在播放页
    │   ├── listening/              # 播放历史：播放上报器（带幂等键、有限重试、会话结束作废）、概览的“最近播放”区块与“播放历史”页（`/me/history`，M5 ①）
    │   ├── personal/               # 收藏与歌单（M5 ② ③）：心形与批量收藏状态、收藏页、歌单列表与详情（拖动与菜单排序、撤销）、“添加到歌单…”与新建对话框、跨标签页刷新
    │   ├── search/                 # 全局搜索（M5 ④）：顶栏搜索框与建议、最近搜索、结果页的类别切换、总览（最佳匹配）与各类分页、匹配说明
    │   ├── artists/                # 艺人（M5 ⑤）：艺人列表（首字母、两种排序、角色筛选）与艺人页（名字、专辑、按角色的曲目），播放与管理经插槽由 app 组合
    │   ├── scrobbling/             # 听歌同步：账号页的 Last.fm 与 ListenBrainz 连接、Last.fm 授权回调（?lastfm=callback 完成后替换地址）、管理员的 Last.fm 应用密钥对话框；合同见 backend/scrobbling-contracts.md
    │   ├── subsonic/               # 第三方客户端（Subsonic）：账号页的连接方式、确认密码与点唱机控制（可选播放区由 app/routes/account-page 从播放器设备算出，subsonic 不导入 player）、设置 › 第三方客户端的实例开关（管理员）
    │   ├── steward/                # 管家（M6 C3/C4）：访问令牌、管家卡片与整页对话、运行 store、设置页 Agent 栏目；轻量入口 index.ts 与按需加载的 chat.ts
    │   ├── curation/               # 自动整理：设置、进度、批次、全库处理与外部来源对照
    │   ├── inbox/                  # 待处理页：元数据、外部匹配、待认领、重复艺人合在一处
    │   ├── background/             # 后台处理页的队列表；各项开关由各自的功能模块提供
    │   ├── recommendations/        # 每日推荐的管理员设置；推荐的展示在 personal
    │   ├── lan-devices/            # 局域网设备设置（管理员）
    │   ├── network/                # 出站代理设置（管理员）
    │   ├── insights/               # 匿名统计与“关于”
    │   ├── system/                 # 备份、运行版本、新版本检查与诊断信息
    │   ├── tagwriteback/           # 写入文件标签：专辑页、列表与全库的写入和恢复
    │   ├── governance/             # 受治理操作（M3，管理员）：编辑发行信息、调整归组、设定默认版本（M4）、撤销、操作记录页与专辑详情的“修改记录”
    │   └── catalog/                # 专辑：列表（M1b）、详情（M1b）、封面、证据展示、默认版本标签与版本对比（M4），以及概览的计数（M1a）
    ├── shared/
    │   ├── api/                    # 请求、错误分类、解码原语、错误信封、重试策略、失败文案
    │   ├── ui/                     # 无策略的表现组件
    │   ├── i18n/                   # 界面语言、词条与按语言的格式化器
    │   ├── diagnostics/            # 页面诊断：请求、错误、操作轨迹与环境的采集，管家下发的现场只读检查
    │   └── lib/                    # 与领域无关的小机制：幂等键与请求 ID、时间、数字、类名、页面标题、页码解析与越界规范化
    ├── assets/                     # 随应用打包的图片
    ├── styles/                     # tokens.css、base.css、fonts.ts
    └── test/                       # 测试共用基础设施：渲染、替身后端、样本读取、受控通道；专辑数据与接口行为（catalog-data.ts）、受治理操作的接口行为（governance-data.ts）
```

feature 只建需要的子目录；文件名统一小写短横线，组件以 PascalCase 导出，样式模块与组件同目录（`*.module.css`）：

```text
features/library/
├── api/                            # DTO、decoder、endpoint（decoders.ts、endpoints.ts）
├── components/                     # 组件与它们的样式、文案映射（root-messages.ts）
├── hooks/                          # 查询与命令 hook
├── query-keys.ts                   # 带查看者代次的查询键
├── scan-status.ts                  # 纯函数的视图投影与文案映射放在 feature 根目录的小模块
├── index.ts                        # 窄公开入口：只导出 app 组合页面所需的内容
└── *.test.ts(x)
```

测试与被测单元同目录。跨页面的整页行为（路由、会话、替身后端）放在 `app/*.test.tsx`；测试共用的替身后端与读取
后端样本的代码放在 `src/test/`，它们依赖 vitest，不被 Playwright 复用。浏览器冒烟放在 `frontend/e2e/`。
例外是只依赖解码器与样本读取的纯模块（M1b 的 `catalog-data.ts`：专辑数据与列表、组详情、版本详情、完整证据的接口行为，M4 起还有版本对比；M3 的 `governance-data.ts`：
修正、归组、撤销与操作记录的接口行为，含预期版本、幂等重放与各种 409，M4 起还有专辑的版本号与默认版本、专辑目标的记录与撤销、按专辑筛选的并集，
以及问题与核对：`seedIssues` 预置扫描结论、`scanIssues` 模拟依据变了的重扫，依据令牌、过期、`issue_changed` 与“需要关注”的重算）：
Vitest 的替身（`fake-catalog.ts`、`fake-governance.ts`）与 Playwright 的受控后端共用它们，让两层对同一份“后端行为”断言；Playwright 运行在 Node 里，
所以 e2e 只能导入这类纯模块（不能导入 vitest、`*.module.css` 或会连带导入它们的应用代码；各 feature 的 `api/decoders.ts` 只依赖 `shared/api`，真实服务用例可以直接导入）。
一个 feature 的解码器要复用另一个的解码器时，直接取对方的 `api/decoders` 模块（governance 取 catalog 的版本摘要解码器）：公开入口会连带导入组件与样式。

M1b 的 `features/catalog/` 实际布局（只列与 library 不同的部分）：

```text
features/catalog/
├── album-search.ts                 # 列表与详情的 URL 参数校验与规范化（纯函数）、从 history state 取返回列表的参数
├── labels.ts                       # 署名与证据词表的中文名，未知值原样显示
├── format.ts                       # 卡片摘要、时长、介质标题、署名文字、发行信息条目
├── comparison.ts                   # 版本对比表的行、差异与格式文字（M4，纯函数）
├── api/                            # decoders.ts（含样本往返与上限）、endpoints.ts（列表、组、版本、证据、对比、封面地址）
├── hooks/                          # use-album-page、use-album、use-release、use-release-evidence、use-release-comparison（M4）、use-library-totals
└── components/                     # cover、album-card/grid/filters/list-view、album-detail-view、album-header、version-nav、release-media/facts、evidence-section、library-summary、
                                    # default-version-tag、version-comparison-dialog、comparison-table（M4）
```

M3 的 `features/governance/` 实际布局（只列与 library 不同的部分）：

```text
features/governance/
├── labels.ts、field-draft.ts       # 可修正字段的中文名与取值显示；编辑对话框的草稿模型（只记动过的字段，规划要提交的修改与校验）
├── change-summary.ts               # 操作记录的类型名、改动逐行描述、撤销前的“会改回什么”预览、不能撤销的原因（纯函数）
├── operations-search.ts            # 操作记录页的 URL 参数校验与规范化（纯函数）
├── issues-search.ts、issue-text.ts # 问题页的 URL 参数（status、category、page、release）；类别名与每行的数目文字（M4，纯函数）
├── claims-search.ts、claim-text.ts # 待认领页的 URL 参数（page、release、target）；留着的修改、位置、理由与预览每项的文字（M4 第三项，纯函数）
├── api/                            # decoders.ts（含样本往返）、endpoints.ts（修正、归组、默认版本、问题与核对、认领、撤销、操作记录）
├── hooks/                          # use-release-commands（命令状态机）、use-release-corrections、use-operations、use-revert-flow（撤销对话框的开合与焦点兜底）、
│                                   # use-issues（问题列表与版本的问题）、use-claims（待认领列表、详情、预览与提示）、use-container-wide（问题页与待认领页的两栏与顺序导航）
└── components/                     # edit-release-dialog、join-album-dialog、detach-album-dialog、release-admin-actions、release-command-notice、
                                    # operation-list、revert-operation-dialog、operations-view（操作记录页内容）、release-history（专辑详情的“修改记录”）、
                                    # issues-view、issue-list、release-issues-detail、issue-actions（元数据页，M4）、
                                    # claims-view、claim-list、claim-detail、claim-target-picker、claim-preview（待认领页，M4 第三项）
```

## 归属

- `app` 组合路由、顶层 provider、会话启动与外壳，不吸收 feature 策略。`runtime.ts` 是缓存、会话与路由之间唯一的接线点。
- `auth` 拥有初始化与登录表单、会话控制器、退出、当前身份的展示与角色标签；服务器仍是认证权威。管理**其他**账号不属于
  `auth`，由 `members` 拥有。
- `members` 拥有成员列表、新建、停用、重新启用与撤销会话。
- `library` 拥有目录与扫描管理、目录操作记录、扫描记录（F3）、扫描详情与诊断的展示。
- `catalog` 拥有 Release/ReleaseGroup 的列表与详情、Medium/Track 展示、来源与封面展示（M1b 实现），以及概览里的专辑数。
- `player` 拥有单一媒体生命周期、队列/模式/恢复、浏览器能力与播放界面；只经 catalog 公开合同读发行，
  不反向导入 app，也不把播放器全局状态放到 shared。进度与离散快照分开订阅。
- `listening` 拥有播放上报（幂等键、有限重试、会话结束作废）、概览的“最近播放”区块（读取、卡片、“全部历史”链接、清除确认）与“播放历史”页（`/me/history`）的内容
  （M5 ①，`HistoryView`：按曲目汇总的列表、分页、缺失行、移除与清除确认，以及“播放全部”候选的读取 `useHistoryQueue`）；经 catalog 公开合同取封面与专辑艺人的显示规则，
  历史页与“我的音乐”其他页同一套页面（2026-12-02），经 personal 的公开入口只取展示组件（`CollectionHero`、`IconCover`、`SongsHeading`、`TrackTable`），不用 personal 的数据与命令（personal 不导入 listening，没有循环）；
  不导入 player：`player` 导入它的上报器，概览页（app 层）组合区块。历史页的播放动作由 app 组合：`HistoryView` 经插槽 `renderPlayAll` 与
  `renderTrackActions(item, requestRemove)` 接收 `app/routes/history-playback.tsx` 里的“播放全部”与行内播放/“更多”菜单，菜单里的“从历史中移除”调用插槽给的
  `requestRemove`（确认对话框仍归 listening）。`HistoryItem → PlayerTrack` 的映射（`playerTrackOfHistoryItem`）也在 app：player 只经 catalog 公开合同读发行，不认识历史条目。
  “我的音乐”没有共用的页签布局（2026-11-07 起）：侧栏有我喜欢的音乐（`/me/liked`）、我的收藏（`/me/favorites`，专辑 / 艺人）、播放历史、我的歌单四个入口，每页用自己的 `Page` 标题；`/me` 为汇集个人入口的“我的”页；`/me/favorites?tab=tracks` 仍转到 `/me/liked`。
- `personal`（M5 ② ③）拥有收藏与歌单：API 与解码器、查询键、心形与批量收藏状态范围、收藏页与歌单页的内容、“添加到歌单…”与新建/改名对话框、
  “播放全部”候选的读取与跨标签页刷新；只导入 catalog 的公开合同（封面、卡片网格、曲目安全摘要），不导入 player、listening。
  曲目行的统一动作（`app/routes/track-actions.tsx`：播放、心形、“更多”）、曲目安全摘要到队列曲目的映射（`track-playback.ts`）、收藏与歌单的“播放全部”
  （`personal-playback.tsx`）以及播放器栏、队列上的心形与“存为歌单”（`app/player-personal-actions.tsx`，经 player 的中立插槽）都在 app。
  细节见[收藏与歌单的前端约定](./personal-guidelines.md)。
- `governance`（M3）拥有管理员对发行的受治理写操作的界面与命令状态：编辑发行信息、调整归组、撤销、操作记录页与专辑详情的“修改记录”；
  M4 起还有专辑的默认版本（设定、改回自动选择与撤销）、问题的详情与核对（专辑详情的“查看问题”经现有插槽）、认领（专辑详情的“可能接替了……”提示经同一个插槽）与艺人候选的处理；
  这些详情组件由 inbox 的“待处理”页组合，governance 自己不再有列表页。
  只读的默认版本标签与版本对比（所有成员可见）在 catalog；问题页用的证据字段与原因码的中文名由 catalog 公开。
  它导入 catalog 的公开合同（封面、专辑艺人的显示规则、专辑搜索与专辑详情的读取），**catalog 从不导入 governance**：专辑详情里的管理员区块由 app 经插槽
  （`renderReleaseActions`、`renderAdminSections`、`renderCoverAction` 等）传给 catalog 的详情视图；写操作之后刷新什么缓存、版本换了专辑组之后导航到哪里，由 app 提供给命令 hook，
  governance 不知道别的 feature 的查询键，也不依赖路由的页面。
- `inbox`（2026-12-04）拥有管理员的“待处理”页（`/inbox`）：汇总接口的解码器、查询键与 URL 校验（`inbox-search.ts`），列表（一个对象一行，行尾按类别的图标与数目）与按对象种类的详情窗格。
  原元数据、外部匹配、待认领、重复艺人四页合在这里。详情由 curation（外部来源对照、已处理里的放宽匹配与模型修正、批量撤销）与 governance（字段、归组、缺失曲目、修正搁置、认领、艺人候选）的公开组件组成，
  只经它们的公开入口导入；处理者的解码器取 governance 的 `api/decoders`。刷新缓存与写操作命令由 app 的 `app/routes/inbox-page.tsx` 传入。
- `search`（M5 ④）拥有全局搜索：顶栏与窄屏搜索层的搜索框（组合框、建议与最近搜索）、结果页 `/search` 的 URL 状态（`q`、`type`、`page`）、类别切换、“全部”总览与最佳匹配、各类结果与分页（共用 `Pagination` 的 `hasMore`）、
  “匹配到了什么”的小字（`match-note.ts`；命中艺人本身——专辑艺人、曲目艺人、艺人名、别名——时不写，2026-12-04）。它只经 catalog 的 `api/decoders` 与 `api/track-summary` 复用组摘要、曲目安全摘要（`trackSummaryDecoder`，曲目结果在它之外再解码 `match`）与目录状态的解码器，
  曲目标题与艺人的显示规则用 catalog 公开的 `trackTitleOf`、`trackArtistOf`，
  经公开入口读目录状态（`useCatalogState`）；**不导入 player 与 personal**：曲目行用统一的 `TrackActions`（播放、心形、“更多”里的下一首播放、加入队列、添加到歌单…），
  由 app（`app/routes/search-playback.tsx`）经插槽 `renderTrackActions` 组合，一页曲目的收藏状态经插槽 `renderTrackRowsScope` 由 `TrackFavoritesScope` 一次读出（`app/routes/search-page.tsx`）；
  专辑卡片、艺人头像与最佳匹配的播放键经 `renderAlbumPlay`、`renderArtistPlay`、`renderBestMatchPlay` 组合（`AlbumCardPlay`、`ArtistRowPlay`），建议里曲目的直接播放经 `onPlayTrack` 与 `nowPlaying`（`useSearchTrackPlay`，顶栏与窄屏搜索层共用）；建议浮层没有心形；
  曲目摘要转队列曲目与“能否播放”的判断和其他页共用（`app/routes/track-playback.ts` 的 `playerTrackOfSummary`、`unplayableReason`）。
  外壳（app）放置搜索框、处理“/”快捷键，并在目录状态的 epoch 变大时取消旧代次的搜索请求、让目录缓存失效（`app/shell/use-catalog-epoch-sync.ts`）。
- `artists`（M5 ⑤）拥有艺人列表与艺人页的 API、解码器、查询键（带目录 epoch）、URL 校验与视图；只导入 catalog 的公开合同（艺人摘要、艺人引用、可点的艺人名
  `ArtistNames`、封面与卡片网格），不导入 player、personal、governance、search。艺人页的播放全部/随机播放（`app/routes/artist-playback.tsx`）、心形、曲目行动作与
  管理员的合并/拆开/改名（governance 的 `useArtistAdminActions`）由 app 经插槽组合（`app/routes/artist-detail-page.tsx`）。详细合同见[艺人约定](./artist-guidelines.md)。
- `steward`（M6 C3/C4）拥有管家的 API 与解码器、进行中的运行（模块级 store）、面板状态、对话界面与设置页的 Agent 栏目；只导入 auth 的公开入口与 shared，
  不导入其他 feature。外壳经 `index.ts` 取入口、名字与面板状态，对话界面经 `chat.ts` 按需加载；SSE 行解析在 `shared/lib/sse.ts`。详细约定见[管家的前端约定](./steward-guidelines.md)。
- 通用 `operations` 拥有 Change Set 与审批的状态及受支持的恢复界面，不是通用 toast（尚未建立；M3 的操作记录与撤销界面在 `governance`）。
- `shared/api` 拥有同源请求、凭据、请求关联、响应体处理、错误信封、重试策略与解码原语；feature 的端点与 DTO 留在 feature。
  `fetch` 只在 `shared/api/request.ts` 中调用，由 ESLint 规则保证。
- `shared/ui` 放至少两处使用的、无策略的表现组件：不发请求、不判断角色、不引用 feature（M3 把折叠面板抽成 `Disclosure`，“取值来历”与“修改记录”共用）。

## Import Rules

前三条由 lint 检查：`frontend/eslint/module-boundaries.js`，规则名 `roomusic/module-boundaries`。它按解析后的真实路径判断，动态 `import()` 也管；测试与 `src/test/` 不受限。

- 引用别的 feature，只能经它的 `index` 或 `api/decoders`。另外开放三个模块：catalog 的 `api/artist-summary`、`api/track-summary`（给别的解码器复用），steward 的 `chat`（按需加载）。需要的内容没有导出时，加到对方的 `index`。
- feature 不引用 `app`：需要多个 feature 配合的流程放在 `app`。
- `shared` 不引用 `app` 和 feature。几个 feature 都要用的通用函数放 `shared/lib`（如 `bytes.ts` 的 `utf8ByteLength`）。

另外两条靠审查：feature 之间不能循环引用；公开入口保持窄，只导出别处真正用到的内容。

### 按需加载与 `sideEffects`（2026-11-15）

- 管理页（`/inbox`、`/settings/library` 及扫描详情、`/settings/members`、`/settings/operations`、
  `/settings/backups`）与 `/settings/playback` 在 `app/router.tsx` 用 `lazyRouteComponent(() => import(...), "导出名")` 按需加载，
  全项目只用这一种写法。守卫、`validateSearch` 与 `AdminGate` 留在静态路由里，懒加载组件放在 `AdminGate` 之内、外面套
  `app/routes/lazy-page.tsx` 的 `LazyPage`（加载占位用 `Skeleton`，代码块加载失败显示错误与“刷新页面”）。成员首屏路由不拆。
- `frontend/package.json` 声明 `"sideEffects": ["**/*.css"]`：只有 CSS 导入算副作用，打包器据此丢掉 feature 公开入口里未被使用的组件，
  成员页从同一入口导入查询解析函数或小 hook 时不会把管理页组件拉进首屏。因此 TS 模块不能依赖“被导入即执行”的顶层副作用
  （注册、全局监听、修改原型）；确有需要时在 `main.tsx` 显式调用。
- 验证：`vite build --manifest` 后从入口沿静态 `imports` 统计首屏 JS/CSS，管理页组件的特征文字只能出现在按需加载的代码块中。

## Naming

- React components and their exported types use `PascalCase`; hooks start with
  `use`; functions/values use `camelCase`.
- 文件名统一小写短横线（`root-table.tsx`、`use-scan.ts`）；路由与 feature 目录名使用产品词汇，不用后端表名。
- Wire types end in `DTO` when distinction from a view/domain model matters.
  Runtime decoders use verbs such as `decodeReleaseDetail`.
- Tests use `*.test.ts` or `*.test.tsx` beside the owner. Do not create a
  repository-wide `__tests__` mirror tree.

## Example Placement

A Release page route composes `ReleaseDetail` and its feature hook. The hook
calls an endpoint function in `catalog/api/endpoints.ts`, which uses the shared
HTTP transport and a decoder from `catalog/api/decoders.ts`. A reusable skeleton
may move to `shared/ui` only when another implemented feature needs the same
presentation contract（`DataTable` 就是这样在目录、操作记录、诊断与成员列表都需要时才进入 `shared/ui` 的）。

The page never imports a PostgreSQL-shaped row, exposes an absolute artwork path,
or combines a scan mutation into catalog display merely because both mention a
Release.

## Production Boundary

The frontend build output is embedded or served by the Go application in
production. Do not add a production Node server, cross-origin authentication
scheme, or CORS dependency for Core 0. Local development may use a dev-server
proxy to the Go REST API.

## Anti-Patterns

- Global `components`, `hooks`, `services`, or `types` buckets containing
  unrelated feature policy.
- One `api.ts` file with every endpoint and DTO.
- Importing private feature state to avoid defining a narrow contract.
- A generic `utils.ts` that accumulates path, permission, date, and Release
  rules.
- Creating player, Agent chat, plugin marketplace, or Meilisearch client folders
  before those phases are approved.

This structure mirrors backend capability ownership in
[Modular Design](../guides/modular-design.md) and the current
Core 0 PRD（本机归档 `.trellis/tasks/archive/2026-09/08-31-roomusic-core-0-rebuild/prd.md`）.
