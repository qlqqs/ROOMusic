# 技术设计：管理页与曲库设置重设计

需求与验收见同目录 `prd.md`（R0–R8、AC1–AC12）。设计稿 `temp/admin-redesign/admin-redesign-a2.html`。

## 1. 拆分

| 子任务 | 内容 | 执行 | 依赖 |
| --- | --- | --- | --- |
| A 后端只读补充 | R8.1–R8.5、迁移 0118、接口样本、规范 | Codex 实现（gpt-6.2-astra）+ 另一个 Codex 写测试（gpt-6.2-sol） | 无 |
| B 外部匹配页与曲库合并 | R1、R3、R6 与旧地址重定向 | 主代理 | 前端解码器按第 2 节合同先写；真实接口联调在 A 合入后 |
| C 三个管理页重做 | R0 队列组件、R2、R4、R5 | 主代理 | R2.3 的分布条依赖 A 的 `candidate_track_counts`，其余不依赖 |

B 与 C 共用第 3.1 节的队列组件，C 先做队列组件（元数据页最简单，先落地验证），B 再用。

## 2. 后端合同（子任务 A）

所有新增都是响应里的新字段或可选查询参数；旧前端忽略未知字段（`frontend/src/shared/api/decode.ts:2`），不影响旧版本页面。

### 2.1 封面：catalog 导出批量读取

- catalog 新增导出函数 `(*Store).ReleaseArtworks(ctx, releaseIDs []string) (map[string]*ReleaseArtwork, error)`：复用 `releasesql.ReleaseSummaryArtworkJoin`/`releaseSummaryArtworkProjection`（`backend/internal/catalog/internal/releasesql/release.go:30-52`）与 `releaseArtworkFromProjection` 的校验（`backend/internal/catalog/read.go:583`），一页一次查询，形状与专辑摘要的 `artwork` 相同（`resource_id`、`mime`、`width`、`height`，没有时 `null`）。
- curation 的 `Writer` 目前不持有 catalog（`backend/internal/curation/settings.go:16-23`）：以小接口注入（`ReleaseArtworks`），在 app 组装处传入；不在 curation 里拼 catalog 内部 SQL。导入方向须通过 `TestPackageDependencyDirections`。
- 冲突、放宽匹配、模型修正三个列表在分页之后按本页 ID 补 `artwork`。

### 2.2 有冲突列表（R8.1、R8.3）

`GET /api/v1/admin/curation/conflicts?page=&page_size=&category=`

- 每项新增 `artist`（`coalesce(nullif(r.album_artist,''),r.artist,'')`，与 `relaxed_matches.go:13` 同写法）与 `artwork`。
- 冲突类别由后端统一定义（新文件，集中列出代码到类别的映射；没有列出的代码归 `other`），类别：
  - `structure`：`track_count`、`media_count_mismatch`、`position_conflict`、`inferred_positions`、`flattened_discs`、`disc_fuzzy`、`disc_spread`
  - `duration`：`duration_mismatch`、`duration_soft`、`duration_outlier`、`duration_missing`
  - `text`：`title_mismatch`、`artist_mismatch`、`title_artist_mismatch`、`tag_text_mismatch`
  - `identifier`：`barcode_mismatch`、`catalog_mismatch`、`media_format_mismatch`、`pseudo_release`、`isrc_mismatch`、`isrc_spread`、`acoustid_mismatch`、`acoustid_sparse`、`acoustid_spread`、`release_tag_mismatch`、`mixed_release_tags`、`group_tag_mismatch`、`artist_tag_mismatch`、`disc_tag_mismatch`、`recording_tag_mismatch`、`track_tag_mismatch`
  - `grouping`：`different_release_groups`、`ambiguous_editions`、`ambiguous`、`too_many`、`list_truncated`
  - `other`：其余（`request_limit`、`insufficient_evidence`、`insufficient_corroboration`、`existing_link`、`suppressed` 及将来新增的代码）
- 每项新增 `categories: string[]`（去重、按上面的顺序）。类别由 `conflicts` 与非空的 `reason` 一起决定。
- `category` 参数只接受上面六个值，其他值 400 `invalid_input`；筛选条件是该项的冲突代码至少有一个属于这个类别。
- 页面新增 `summary: { total, categories: { structure, duration, text, identifier, grouping, other } }`：不随筛选与分页变化，各类别是含该类别的张数（一张可计入多个类别）。`total` 与不筛选时的 `pagination.total` 相同，侧栏数字用它。
- 实现：在 `MatchConflicts` 的 `conflicts` CTE（`backend/internal/curation/match_results.go:115-124`）上加筛选；计数用 `unnest(conflicts)` 映射到类别后 `count(DISTINCT release_id)`。映射在 Go 里定义，以参数数组传给 SQL（两个平行数组：代码、类别），不在 SQL 里写死。

### 2.3 发行问题的逐值曲目数（R8.2）

- 迁移 `0118`：`release_field_decisions` 加 `candidate_track_counts jsonb NULL`（与 `candidates` 等长的整数数组；`NULL` 表示还没有记录）。down 迁移删列。
- 扫描：`chooseValue`（`backend/internal/catalog/ingest/organizer.go:97-183`）已有 `counts map[string]int`。按写入 `Candidates` 的顺序，同时产出每个候选的**曲目数**：只数曲目自身的非推断观察，不含目录名那一票（`appendFolderDecisionObservation`，`organizer.go:518`）；只来自目录名的候选记 0。`persist.go:199-200` 一并写入。
- 读取：`FieldIssue`（`backend/internal/catalog/governance/issue_read.go:185-194`）新增 `CandidateTrackCounts []int`，JSON `candidate_track_counts`，列为 `NULL` 时输出 `null`；长度与 `candidates` 不一致时输出 `null`。
- 旧数据在这张专辑下次被重新整理（增量扫描触及或完整重扫）后才有数；前端遇到 `null` 只显示值的标签，不画分布条。发布说明里写：部署后做一次“完整重扫”让已有问题都带上曲目数。

### 2.4 目录曲目数（R8.4）

- `rootResponseQuery`（`backend/internal/library/root_info.go:31-34`）LEFT JOIN `(SELECT source_root_id, count(*) FROM tracks WHERE source_status='present' GROUP BY 1)`，`RootInfo` 新增 `TrackCount int`，JSON `track_count`（没有曲目为 0）。口径与资料库统计（`backend/internal/catalog/stats.go:26`）一致，不加索引。
- 只在目录列表里出现，目录命令的结果形状不变（与 `scan_watch_mode` 同样的约定）。

### 2.5 模型修正按生效筛选，放宽匹配与修正补封面（R8.5）

- `GET /api/v1/admin/curation/corrections?page=&page_size=&state=active|inactive`，默认 `active`：
  - `active`：这张发行至少有一条生效的修正；列出它的全部修正（失效的照常带 `active:false`，前端变灰）。
  - `inactive`：这张发行的修正全部失效。
  - 其他值 400 `invalid_input`。
- 页面新增 `summary: { active, inactive }`（发行张数，不随筛选与分页变化）。范围沿用列表现在的 `visible` 连接，不改成 progress 的 `curation_eligible_releases`。实现：在 `corrected` CTE 里用 `correctionActive`（`backend/internal/curation/correction_api.go:13-19`）物化 `bool_or(active)`。
- 放宽匹配与模型修正列表每项新增 `artwork`（2.1）。

### 2.6 测试与样本

- 单测：类别映射（每个已知代码落在预期类别、未知代码归 `other`）、`category`/`state` 参数校验、`chooseValue` 的曲目数（目录名一票不计入、只来自目录的候选为 0）。
- 集成（按名字收窄）：扩展 `TestPostgreSQLReleaseIssuesDetail`、`TestPostgreSQLCurationRelaxedMatches`、`TestPostgreSQLCorrectionManagement`、目录列表相关用例，新增冲突类别筛选与计数用例（至少两个类别、一张跨两类的专辑）。
- 接口样本：重录受影响的样本（`curation/conflicts*`、`curation/relaxed-matches/*`、`curation/corrections-page`、`release-issues/get*`、`library-roots/list*`），样本里要有：带封面与不带封面的项、`candidate_track_counts` 为 `null` 与有值、`summary` 各类别非零。前端解码器与 `frontend/src/test/api-contract.test.ts` 同步。
- 规范：`curation-contracts.md`（119、166、406、492 行附近）、`issue-review-contracts.md`（78-80 行）、`library-scan-contracts.md`/`library-folder-contracts.md` 更新字段说明。

## 3. 前端结构（子任务 B、C）

### 3.1 共用：队列

- `shared/ui` 新增 `QueueLayout`（列表栏 + 详情栏；用容器查询，容器窄于约 900px 时按 `open` 状态只显示一栏，详情栏顶部渲染“返回列表”）。列表项组件 `QueueItem`（封面槽、标题、副标题、右侧标记槽、`done` 状态）。键盘：`useQueueKeys(items, selectedId, onSelect)` 处理 `J`/`K`，输入框与对话框打开时不响应。
- “处理完仍留在列表里”：`useStickyHandled(pageItems)` 在当前路由会话内记住已处理的项（ID 与最后一次显示的数据），重新读取列表后把它们按原位置插回并标记 `done`；离开页面或刷新即清空。侧栏数字由列表重新读取自然更新。
- 结果提示：沿用 `release-command-notice` 与 `Notice`，放在详情顶部；成功时附加“下一项”按钮（`J` 提示），选中下一个未处理项。

### 3.2 元数据（C）

- `issues-view.tsx` 改为 `QueueLayout`；筛选改为分段控件 + 图标筛选（`FilterChip` 加图标变体）。
- `release-issues-detail.tsx`：字段段改为逐行账簿；分布条组件 `ValueDistribution`（`candidates` + `candidate_track_counts`，`null` 时只显示标签；鼠标与读屏名写“值 · N 首”）。
- `edit-release-dialog.tsx` 增加 `focusField` 与 `flaggedFields`（带原因）参数：打开时焦点在该字段，字段带金色框与原因行。

### 3.3 外部匹配（B）

- 新路由 `/matches`（`features/curation` 拥有；页面 `app/routes/matches-page.tsx`），查询参数：`tab`（`conflicts` 省略 / `relaxed` / `corrections`）、`release`、`category`、`page`、`scope`、`state`。
- 有冲突详情的本地信息读发行详情（已有查询），候选分组在前端按 `title + artist` 归并（保持组首次出现的顺序，含本地曲数的组前移）。选版本沿用 `useSelectMatchCandidate`；成功后的提示带“在操作记录里查看”（`/settings/operations?release=`），不提供一键撤销（选定会写多条治理操作，现在没有按选定整体撤销的接口）。
- 放宽匹配：`relaxed-matches-section.tsx` 改为表格；整批撤销沿用 `RelaxedMatchesRow` 里的确认框与分段进度，入口移到标签页的“更多操作”菜单。
- 模型修正：`corrections-section.tsx` 改为按专辑分块，出处浮层组件 `CorrectionSourcePopover`（点击打开、Esc 关闭、焦点回到按钮）；原设置页“模型修正”行里的“重试搁置的目录”“撤销全部模型修正”菜单搬到本标签页的“更多操作”。
- 侧栏：`useCachedTodoCounts` 增加 `conflicts`（冲突页 `summary.total`）与 `artistCandidates`（待处理候选 `pagination.total`）；`primary-nav.tsx` 管理分组加“外部匹配”。

### 3.4 设置 › 曲库（B）

- `settings-sections.ts`：`/settings/library` 改名“曲库”，删除 `/settings/curation` 项。`/settings/library` 的查询参数：`tab`（`dirs` 省略 / `curation` / `sources` / `records`）、`scan_page`、`batch_page`、`marker_page`、`log`（记录分段：`scans` 省略 / `roots` / `batches` / `markers`）。
- `/settings/curation` 改成重定向路由（替换历史项）：`batch_page` → `tab=records&log=batches&batch_page`；`marker_page` → `tab=records&log=markers&marker_page`；`conflict_page` → `/matches?page`；`relaxed_page`/`relaxed_scope` → `/matches?tab=relaxed&page&scope`；`correction_page` → `/matches?tab=corrections&page`；无参数 → `tab=curation`。
- 流程条 `LibraryFlow`：数据来自目录列表、正在进行的扫描、整理进度与冲突/放宽计数（都是已有查询，只读缓存或同一页面已在用的查询，不新增请求类型）。
- 现有分区组件按标签页重新组合，不复制逻辑：目录与扫描（`root-section`、`scan-section`、`scan-schedule-control`）、自动整理（`curation-switch-section`、`curation-progress-section`、`curation-model-section`）、外部来源（`curation-sources-section`、`plugins-section`）、记录（`scan-history-section`、`root-operations-section`、`curation-batches-section`、`suppressions-section`）。
- 站内链接：第 1 节列出的文件里指向旧地址的链接改为新地址（`curation-summary.tsx`、`scan-summary.tsx`、`album-list-view.tsx`、`library-empty-state.tsx` 等）。

### 3.5 待认领与重复艺人（C）

- 待认领：`claims-view.tsx` 用 `QueueLayout`；`claim-target-picker.tsx` 推荐改为单选卡片、搜索框就地展开；`claim-preview.tsx` 的逐项去向用图标列（迁移、保留、改回自动选择）。
- 重复艺人：`artist-candidates-view.tsx` 改卡片网格；头像用艺人 `image`，没有时首字母占位；理由高亮在 `reasonText` 里返回片段数组而不是字符串；忽略后卡片内显示“已忽略”与“恢复提示”（沿用 `ArtistCommandNotice` 的恢复逻辑，移到卡片内）；合并对话框（`merge-artist-dialog.tsx` 的“从重复艺人合并”分支）改为头像卡片单选。分段计数：待处理与已忽略各读第一页取 `pagination.total`。

## 4. 兼容、发布与回退

- 后端新增字段可以先于前端发布；前端解码器对新字段按必填解码（与本次后端同版本发布，镜像同时包含前后端），不做旧后端兼容。
- 迁移 0118 只加可空列，回退时 down 删列；旧代码不读这列，回退安全。
- 发布后：生产做一次完整重扫，让已有字段问题带上曲目数（不做也不出错，只是先显示标签）。
- 前端旧地址 `/settings/curation` 永久保留重定向。

## 5. 文档

- `frontend/DESIGN.md` 第 4 节导航（管理分组、设置栏目）与 `DESIGN-components.md` 第 5 节（队列、分布条、出处浮层、流程条）补充；`.trellis/spec/frontend` 的组件目录与状态规范补充队列与路由参数。
