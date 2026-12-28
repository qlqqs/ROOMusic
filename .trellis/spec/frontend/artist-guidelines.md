# 艺人与别名的前端约定（M5 ⑤）

本文件记录 `features/artists` 与相关 feature、app 层组合的已实现合同。接口形状见任务
搜索与艺人联合设计（本机归档 `.trellis/tasks/archive/2026-11/11-04-classical-m5-search/design.md`） §7–§12 与后端[艺人合同](../backend/artist-contracts.md)；
艺人收藏的接口见收藏与歌单技术设计（本机归档 `.trellis/tasks/archive/2026-11/11-04-classical-m5-favorites/design.md`） §8。组件与状态的通则仍以
[组件规范](./component-guidelines.md)、[状态规范](./state-management.md)、[收藏与歌单约定](./personal-guidelines.md)为准。

## 归属与依赖

- **catalog 的纯数据模块**拥有各处共用的艺人合同：`ArtistRef`（`artist_id, name, display_name`，`api/decoders.ts`）、`ArtistSummary`、
  九个角色（发行艺人、专辑艺人、曲目艺人、作词、作曲、编曲、指挥、演奏、制作人，固定此序）与首字母分组的词表及中文名（`api/artist-summary.ts`），以及曲目摘要上的回退规则 `trackArtistRefsOf`、`albumArtistRefsOf`（与
  `trackArtistOf`、`albumArtistOf` 同一个回退，名字与链接不会错配）。search、personal、governance、artists 都从这里取，互不导入解码器。
- **catalog 的 `ArtistNames`**（`components/artist-names.tsx`）是唯一把署名渲染成艺人链接的组件：只有艺人数据就绪（`artists_state=ready`）且有引用时，
  每位艺人一个 `/artists/{artist_id}` 链接（文字用接口给出的 `name`，即艺人的默认名称；显示文字里按顺序找得到每位艺人时保留原文的连接词，如“A feat. B”，由 `catalog/format.ts` 的 `artistNameJoiners` 切分，找不到时多位之间“ / ”），否则原样文字，**不加“正在整理”之类的说明**。
  就绪与否由外壳里的 `ArtistLinksScope` 读一次目录状态、经 context 提供，曲目行不各自订阅查询。专辑卡片整张是链接，卡片显示后端摘要的艺人文字。曲目表在双方都有引用时比较艺人 ID 集合，不区分顺序和写法；缺引用时按原文比较。人工修正或自动补全的艺人列保留标记。
  用在：专辑页标题下的专辑艺人、曲目行的曲目艺人与每条署名、“制作人员”、播放器栏与正在播放、历史、收藏、歌单、搜索结果与艺人页的曲目行。
- `features/artists` 拥有艺人列表与艺人页的 API、解码器、查询键、URL 校验（`artist-search.ts`）与视图；只导入 catalog 的公开合同，
  **不导入 player、personal、governance、search**。艺人页的播放、心形、管理员操作与曲目行动作都经插槽由 app 组合（`app/routes/artist-detail-page.tsx`）。
- governance 拥有艺人的治理（`use-artist-commands.ts`、合并/拆开/改名对话框、“重复艺人”的候选页）；它可以导入 artists 的公开入口（找人、读详情取版本号），
  artists 不导入 governance。
- 艺人资料（图片、简介、外部对应）的展示与管理员写入都归 `features/artists`（2026-11-24）：来源印章、遮罩、弹层、撤回胶囊是同一个整体，不拆到 governance 再经插槽传入。
  app 只决定是否给 `onMediaChanged`（管理员才给，刷新艺人与搜索的缓存，`app/routes/use-artist-media-refresh.ts`）；后端仍独立鉴权。
- `PlayerTrack` 增加可选的 `artistRefs`：两个构造入口（`playerTrackOf`、`playerTrackOfSummary`）都给出；缺省等于空数组，只用于显示，不进入刷新恢复的记录。
- 队列里已有曲目的显示元数据（I4）：引擎只提供 `updateTrackMetadata(patches)`（纯函数 `patchTrackMetadata`，按曲目 ID 只换标题、艺人与 `artistRefs`、专辑名与专辑艺人、封面；
  条目 ID、顺序、当前项、历史、随机袋、播放状态与进度都不变，不重新加载音频，不写恢复记录）。由 app 的 `PlayerMetadataRefresh`（已登录布局里，包住外壳）驱动：
  艺人数据变为就绪、就绪时 epoch 变大、艺人治理成功（`useArtistDataRefresh` 失效完之后）各刷新一次；从当前曲目起往后再到前面、去重后最多 1,000 首，
  一次 `POST /tracks/summaries`（catalog 的 `fetchTrackSummaries`，响应复用 `trackSummaryDecoder`），不在结果里或请求失败的保持原样；新一轮开始后旧一轮不再写入。第一次读到目录状态时不刷新。

## 地址与查询键

- `/artists?q=&initial=&role=&sort=album_count&page=`：q 与专辑列表同一个校验；initial 是 A–Z、`kana`、`#`，只在按名字排序时保留；
  role 是九个角色之一；按名字排序是默认、不写；任何筛选改变都回到第 1 页；越界页码替换成末页。按名字排序时按首字母分组显示，按专辑数排序时不分组。
- `/artists/{id}?albums_page=&appears_page=&track_role=&tracks_page=`：专辑、参与的专辑、曲目各自翻页（名字不在地址里，见“又名”）；“参与的专辑”取 `participation=appears_on`（以其他身份参与、不是专辑艺人的组），卡片下写专辑艺人，第 1 页就没有时整栏不出现；曲目栏按七个曲目级角色分栏（`artistTrackRoles`，只列有曲目的角色，没有数据的角色不显示），换角色时曲目回到第 1 页。
  路径不是 UUID 时不发请求、显示“艺人不存在”；详情给出 `redirect_artist_id` 时用替换历史的方式带到现在的艺人页。
- `/me/favorites?tab=artists`：“我的收藏”的艺人一栏；`/search?type=artists&page=`：搜索结果的艺人一类与页码；`/operations?artist=`：这位艺人的操作记录（与 release、group 取并集）；
  艺人候选（名称相近、同一外部艺人、身份建议）在管理员的“待处理”页（`/inbox?category=artist`），已忽略的名称候选在已处理的“已忽略”里（2026-12-04 起，原“重复艺人”页取消）。
- 侧栏“艺人”、“我的收藏”的“艺人”一栏只在 `artists_state` 是 `preparing` 或 `ready` 时出现；`unavailable`、状态还没读到或读取失败时不出现（I5）。
- 键在 `viewerQueryKey(g, "artists", …)` 之下，列表、详情、名字、专辑、曲目都带目录 epoch（`{ e }`）：艺人数据发布或重新整理后 epoch 变大，页面自动按新键重读；
  目录状态还没读到时不发请求，读取失败时 e 为 -1。“播放全部/随机播放”的候选每次按下用 `fetchQuery(staleTime: 0, gcTime: 0)` 读，随机每次换一个 seed。
- 艺人的收藏状态与曲目、专辑**分开请求**（`personalKeys.favoriteArtistLookup`，同在 lookup 前缀下，心形切换一起修补）：整理中带艺人的 lookup 整体 503，
  不能连累曲目与专辑的心形。lookup 的艺人按输入 ID 与 `resolved_artist_id` 都能匹配（合并过的旧 ID 与现在的 ID 是同一位）。
- 失效：外壳看到 epoch 变大时，在原有的目录失效之外让 artists、personal 的 favorites 前缀与 listening 失效；艺人治理成功后（`useArtistDataRefresh`）让 catalog、
  artists、search、favorites、listening 失效，governance 前缀由命令自己失效。

## 整理中与错误

- 读艺人列表、艺人页、收藏的艺人一栏、候选页得到 503 `artist_catalog_preparing` 时只说一句“艺人信息正在整理，请稍后再试。”，不显示成空列表或“未收藏”；
  epoch 变大后自动重读。别处的艺人名在整理中是纯文字；搜索的艺人栏与艺人建议只在就绪时出现，整理中不出现、不说明。
- 艺人的心形切换得到 409 `artist_catalog_not_ready` 时就近说同一句话；治理命令的 409 按错误码选文案（`artistFailureMessages`），
  不把整理状态当成数据库故障。

## 列表与详情呈现（2026-11-15）

- 列表用 `FilterField` 即时筛选、`FilterChip` 单选角色与 `SortMenu` 排序，历史规则见[状态规范](./state-management.md)；`release_artist` 仍归到“专辑艺人”胶囊。
- 宽屏多栏目录（每栏至少 280px，栏数随宽度增加），窄屏一栏；窗口 ≥1600px 时分组字母在左侧一栏、与第一行并排；每行是 `ArtistMonogram` 名字圆章（2026-12 起放在 catalog，搜索结果也用它；尺寸有 small、large 与撑满卡片的 fill）、姓名、角色与专辑数，姓名是链接名称，其他信息作描述。首字母索引宽屏横排吸顶、手机右侧竖排；不推算接口未提供的分组数量。
- `ArtistHeader` 统一返回、圆章、名字、角色与操作行；播放与随机由 app 的 `useArtistPlayback` 组合，行内悬停播放复用同一钩子。
- 声音分析可用时，`app/routes/artist-detail-page.tsx` 在页头播放操作旁放“播放相似曲目”图标按钮，以艺人 ID 为起点。
- `useArtistAdminActions` 返回 `{ actions, panel }`，管理项进入详情“更多”的“管理”组，对话框与操作反馈经 panel 渲染；普通成员不显示管理菜单。

## 治理界面

- 命令模型与发行的相同：一次意图一个幂等键，结果不确定时用同一个键“重试”；悲观更新，成功或失败都刷新；`revision_conflict` 说明“艺人刚被修改过”。
  合并、拆开、改名与忽略**都没有撤销**：确认前各用一句话说明（“合并不能撤销，需要时可以再拆开。”“拆开不能撤销，需要时可以再合并。”“改名不能撤销，需要时可以再改。”），
  操作记录的“撤销”位置写反向的办法（“需要时可以拆开”……）。
- 合并：在艺人页搜到另一位并入当前艺人；从候选合并时先选保留哪一位的主名（默认参与更多的一位），两边的版本号读详情得到。
- 拆开（I1、I2）：
  - 最前面列出之前并入这里、现在可以拆回原身份的艺人（管理员接口 `GET /artists/{id}/merged-sources`，前端不从操作记录推断；没有时这一块不出现），
    每位一个“拆回《X》”：一键选好别名方式与那次合并带过来、现在仍在这里的名字键，目标恢复这位（收藏和原来的链接随之回来）。
  - 手动选名字时，所选名字键全部来自同一位已并入的艺人就默认恢复这位，否则默认新艺人；管理员明确选过“拆给谁”之后按他选的。
  - 别名整体拆回，或按专辑分给同名的另一位（名字按名字键成组，同一个键的写法一起拆）。按专辑时的专辑来自 `GET /artists/{id}/albums?participation=any`：
    以任何身份参与的专辑，每项标出身份，可按专辑名筛选（`q`）、在对话框里翻页，翻页与筛选时已选的保留。
  - 先预览（版本数、曲目数、已分给别人而不动的处数），再确认；预览过时（409 `artist_scope_changed`）自动重新预览。
- 改名：写一个主名；已经改过时也可以改回最常见的写法。写的名字不在名字列表里时，后端同时补一条手动别名。
- 又名（页头主名下面一行，`ArtistAliases`）：列出主名以外的写法与手动别名，主名不重复；超过详情给出的数量时行尾“还有 N 个”打开全部名字的对话框（对话框内本地翻页）。管理员由 app 经插槽 `renderName`、`renderAddName` 传入 governance 的 `ArtistNameMenu`（点名字弹出“设为主名”、手动别名另有“删除别名”）与 `ArtistAddName`（行尾加号原处展开输入框，回车添加、Esc 收起）；给了添加插槽时没有别名也显示这一行。主名改回自动选择在“更多”的“修改主名…”。
  不是默认名称的名字行尾有星形“设为默认名称”；手动别名（`origin=manual`，`key_id` 为 null，标“手动”）另有垃圾桶“删除别名”，正被用作默认名称的不能删；
  管理员选的默认名称行尾有“改回自动选择”；列表下方是“添加别名”输入框与加号。都和页头共用一组命令，结果提示在页头操作行下方，可从操作记录撤销。
  拆开对话框只按名字键分组，跳过没有名字键的手动别名。
- 候选：只是提示，理由写看到了什么（如“同一张专辑的专辑艺人写‘甲’，曲目艺人写‘乙’”“‘甲（乙）’括号里写着‘乙’，可能是别名，也可能是所属团体”），不写结论；可以合并或忽略，忽略后的提示里可以马上“恢复提示”（反向操作），之后也能在“已忽略”里逐条恢复，最近忽略的在前。
- 操作记录：目标是艺人的记录在“对象”列链接到艺人页（已合并的会被带到现在的艺人）；类型名“合并艺人”“拆开艺人”“修改艺人主名”“添加艺人别名”“删除艺人别名”“忽略重复艺人提示”“恢复重复艺人提示”。

## 艺人资料（2026-11-24）

- 页头：`ArtistPortrait` 是大圆章与来源印章；印章在圆章右下 45°，图标表示来源（书本 = 有许可的外部来源，拼图 = 插件，人加笔 = 管理员提供），
  悬停提示“图片来源：名字 · 许可”，点开 `MediaPopover`（非模态：打开时焦点进第一项，Esc 关闭并还焦点，外部按下或 Tab 离开时关闭）。
  简介 `ArtistBio` 折叠 3 行，下面一行只有图标：来源、展开；原来的“简介：… / 图片：…”文字署名行不再显示，作者与许可在来源弹层里。
- 共享文字块（2026-12-18）：艺人简介与专辑介绍共用 `shared/ui/media-text/`（`MediaTextBlock`、`MediaPopover`、`MediaIconButton`、`SourceGlyph`、`CitationRows`）与 `shared/api/media-text.ts`（来源、引用、语言与正文解码器）；`ArtistBio`、`AlbumDescription` 只是传入文案和管理员动作的薄包装。专辑介绍用 `wide`，铺满曲目那一栏、右边对齐时长列；艺人简介保持 72ch。
- 模型补全：后台处理 › 模型整理里的一层开关，打开后自动运行；艺人页和专辑页没有入口，也不轮询单项状态，进度在后台队列表的 `description_model` 行。
- 管理员（`useArtistMedia`）：
  - 圆章悬停出现遮罩与“加图片”，点击选文件或把图片拖到圆章上；客户端先查 JPEG/PNG/WebP 与 16 MB，上传中显示本地预览与进度弧（`apiUpload` 的 PUT 与幂等键）。
  - 简介原地编辑：码点计数 `n / 4000`，Esc 取消，⌘/Ctrl+Enter 保存。
  - 介绍和简介按语言各存一份（2026-12-19）。编辑框上方是“中文 / English”单选（`role="radiogroup"`，共用 `segment.module.css`）：
    - 默认选正在显示的那份，没有内容时选界面语言。
    - 切换时用管理员精确接口（`GET releases/{id}/description?lang=`、`GET artists/{id}/bio?lang=`）读该语言的正文，读取期间正文只读并显示“正在读取…”。打开时预读另一种。
    - 两种语言的草稿分别保留。另一种有未保存修改时，单选上显示强调色圆点，读屏名称补“（有未保存的修改）”。
    - 保存带所选语言。保存时另一种有未保存修改，成功后切过去并聚焦；否则关闭。保存返回前锁定单选和正文。
    - 标记不对作用于正在显示的那份，请求带它的语言。语言值和解码器用 `shared/api/media-text.ts` 的 `MEDIA_LANGS`、`mediaLangDecoder`，不再按是否含汉字猜。
  - 指定对应：印章弹层的链接图标，或在页面任意处（输入框之外）粘贴 MusicBrainz / Wikidata 链接；识别规则 `linkInputOf`，输入停顿 250ms 后预览，
    显示名字、简介短语、条目号与名字是否一致，点勾确认；与当前对应相同的显示“已是当前对应”。
  - 标记不对：资料立即隐藏，底部浮出撤回胶囊（6 秒倒计时环）；超时、再标记另一项、换艺人或离开页面（`pagehide`）时提交，卸载时用 `keepalive`。
  - 写入一律悲观：成功后刷新再换上新资料；失败弹在顶部（错误仍用文字）。
- 页头的角色只列作词、作曲、编曲、指挥、演奏、制作人（`headerRolesOf`），是跳到“参与的曲目”对应角色的链接（`#artist-tracks`）；专辑艺人、曲目艺人不列。
- 网络搜索（2026-11-24）：
  - 来源 `web_search` 的印章是星光（强调色），来源弹层与简介来源弹层逐行列出依据网页（地球图标、主机名加路径、悬停是网页标题，只给 http(s)）。
  - 管理员另读 `GET /artists/{id}/web-search`（`artistsKeys.webSearch`，排队与处理中每 20 秒轮询）。只在点了才查：整理用的模型与网页搜索都配好（`configured`）时，
    来源弹层与“指定对应”弹层多一个放大镜对勾图标“联网查找这位艺人的身份”（`POST /artists/{id}/web-search`；`can_start` 为假或请求中时不可点；
    被拒时按 `model_not_configured`、`search_unconfigured`、`source_disabled` 就近说明缺什么）。
  - 印章按优先级取一种：有候选等你确认（金底地球加提示点）→ 排队或查找中（地球；悬停写“正在联网查找”或“排队等待联网查找（第 N 位，共 M 位）”；
    圆章外一圈缓慢转动的细弧，`prefers-reduced-motion` 下静止）→ 图片来源 → 管理员的“指定对应”。点开印章：有候选时是候选弹层，有图片时是来源弹层，否则是指定对应。
  - 对应是模型判断出来的（`links.judged_by_model`）时，“指定对应”弹层多一行星光图标“由模型判断是同一人”。
  - 候选弹层：每个候选一行（首字、名字、简短说明、条目号、可展开的依据网页），勾采纳；底部“都不是”把全部候选不采纳；处理中圆章显示进度弧、按钮 `aria-disabled`。
    采纳与不采纳直接调用自动整理的例外接口，响应体不在 artists 解码。
- 设置 › 自动整理 › 外部源的“网络搜索”行：名字前地球图标；缺的依赖（对话模型、搜索来源）写在这一行说明的第二行（“需要先在管家设置里配好…”加“去设置”链接到 `/settings/agent`，只写缺的，不再另写同义的 `search_unconfigured`；2026-11-25 起取代原来带警示点的星光与放大镜图标），
  有缺失时开关不可打开（已开的可关）。
- 艺人列表页标题旁的“整理艺人”（管理员，`ArtistWebQueueControl`，属 curation，由 app 放进页头操作）：一键把所有没对上 MusicBrainz 的艺人排进去联网查找，专辑艺人在前。
  只显示图标（`UserRoundSearch`；在查时换成停止 `CircleStop`，没查的保留；停下后读屏名“接着整理艺人”），在查时旁边写已处理几位、共几位，额度用完时写何时继续，停下后写“已停在 N/M”。
  整理用的模型或网页搜索没配好时整个控件不显示。
