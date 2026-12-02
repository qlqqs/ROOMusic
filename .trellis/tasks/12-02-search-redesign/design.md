# 搜索与搜索页重做：技术设计

需求见 `prd.md`，交互依据是 `research/mockup.html`。本次只改前端，后端接口和合同不变。

## 边界

- `features/search` 不导入 player、personal、artists 的播放部件。播放入口照现有做法，由 app 经插槽组合：
  - 建议浮层里曲目的播放：`GlobalSearchBox` 新增 `onPlayTrack?: (item: SearchTrackItemDTO) => PlayOutcome`。由 `app/shell` 的顶栏和窄屏搜索层传入，内部调用 `usePlayerEngine().playTracks([playerTrackOfSummary(item)])`，能不能播放沿用 `unplayableReason`。结果用 `useResultToast` 显示在顶部。
  - 最佳匹配的播放：`renderBestMatchPlay(best)` 插槽。艺人用 `useArtistPlayback(artistId).start("album")`（同 `ArtistRowPlay`）；专辑用 `AlbumCardPlay` 的同一套逻辑，放整张专辑；曲目用 `TrackActions` 的播放。
  - 专辑卡片：改用 catalog 已有的专辑卡片（与专辑库同一外观，含封面上悬停出现的播放按钮 `renderPlay`），匹配说明经卡片的附加行传入；没有这个口子时在 catalog 卡片上补一个可选的 `extra` 插槽。
  - 艺人卡片：新增圆形头像卡片，播放按钮用 `ArtistRowPlay`，经插槽传入。
- 曲目表沿用 `DataTable` 加 `contextRows`。c8b98591 起双击行等于点行里的播放按钮，搜索结果自动具备；`TrackActions` 的 `playPlacement` 照其他曲目表的现行用法。

## 地址与查询

- `SearchPageSearch` 改为 `{ q?, type?: "artists" | "albums" | "tracks", page? }`：`type` 缺省表示“全部”，`page` 只用于单个类别，第 1 页不写进地址。
- 旧参数 `artists_page`、`albums_page`、`tracks_page` 不再解析（D6），出现时被忽略。
- 查询：
  - 总览查询始终发出，供类别切换显示数量，并组成“全部”：艺人每页 10 条、专辑每页 10 条、曲目每页 5 条，都是第 1 页。艺人数据未就绪时不查艺人，也不显示艺人类别。
  - 单个类别另发一个分页查询：艺人 24、专辑 24、曲目 50，`page` 来自地址。总览查询仍从缓存提供数量。
  - 两组查询沿用 `useResultsPage` 的代次与占位数据处理。
- 数量显示沿用 `resultCountText`，超过 1,000 写“1,000+”。分页沿用 `SearchPagination`，只靠 has_more 判断，把“上一页”“下一页”换成图标按钮，读屏名不变。

## 最佳匹配（D5）

- 只看总览第 1 页的第一条，依次检查艺人、专辑、曲目，取第一条满足下列条件的：
  - 艺人：`match.kind === "exact"`，且 `field` 是 `artist_name` 或 `artist_alias`；
  - 专辑：`match.kind === "exact"`，且 `field === "release_title"`；
  - 曲目：`match.kind === "exact"`，且 `field === "track_title"`。
- 后端结果按 match_rank 排序，完全相同的一定排在每类第一条，所以只看第一条就够了。
- 都不满足时不显示最佳匹配，曲目一块占满整行（用宽表，带专辑列）。
- 纯函数 `bestMatchOf(artists, albums, tracks)` 放在 `features/search`，单测覆盖。

## 建议浮层

- 每类显示上限：请求 `limit=4`，艺人和专辑各取前 3 条，曲目取 4 条。`SUGGESTION_LIMIT` 改为 4，显示上限是组件里的常量。
- 选项结构不变，仍是 ARIA 组合框：焦点留在输入框，用 `aria-activedescendant` 指向选中项。
  - 曲目行的播放按钮 `tabIndex=-1`，只供指针点击。键盘用 Shift+Enter 播放，写进输入框的 `aria-keyshortcuts` 和底部提示。
  - 最近搜索的删除同理，键盘用 Delete。
- “查看全部结果”放在滚动列表之外，仍是最后一个选项，序号不变。
- 加载状态：`aria-busy` 照旧；看得见的“正在查找…”换成顶部的细进度线（减少动态效果时改为静止的细线）。读屏播报不变。
- 缩略图：专辑和曲目用 catalog 的 `Cover`（加一个约 36px 的小尺寸 variant）；艺人用现有艺人头像组件（有 `image` 时用图片，没有时用首字母）。
- 搜索框宽度：顶栏里聚焦时从 360px 过渡到 520px，减少动态效果时不过渡。窄屏搜索层的输入框用 16px 字号。

## 最近搜索（D4）

- 新模块 `features/search/recent-searches.ts`：localStorage 键 `roomusic:recent-searches:<userId>`，每个账号单独一份，同一浏览器上的家庭成员互不看见。
- 存储格式是字符串数组，最多 6 条，按大小写不敏感去重，最新的排在最前。
- 读写包在 try/catch 里，读不到就当作空列表；用 `useSyncExternalStore` 加 `storage` 事件同步多个标签页。
- 记录时机：提交搜索，以及打开或播放建议里的艺人、专辑、曲目时，记下当前的搜索词。

## 窄屏搜索层

- `app-shell` 里现有的 `ModalDialog` 搜索对话框改成整屏版式（复用 `ModalDialog`，换样式类）：顶部是返回按钮和输入框，下面是建议列表。
- `GlobalSearchBox` 增加 `layout: "popover" | "sheet"`。在 sheet 布局下，列表放在输入框下方的普通流里，不用 fixed 定位，类别名作为组标题。

## 兼容与回退

- 不改后端，也不改数据。整体回退就是撤回前端提交。
- 最近搜索的本地存储键是新加的，回退后留在浏览器里，不会影响任何功能。
