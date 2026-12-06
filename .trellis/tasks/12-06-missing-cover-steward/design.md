# 设计：缺封面待处理与手动封面

## 边界

- 扫描选图规则（`backend/internal/library/scanner.go` 的 `selectArtwork`、`listFolderArtworkCandidates`）不改。
- 外部封面的程序补齐（`backend/internal/curation/program/enrich_media.go`）不改。
- 新增三块：人工层封面写入（附图、上传、已知外部来源三种来源）；两类待处理项；管家工具与技能说明。上传只开放给界面。

## 1. 人工层封面

### 存储与显示

- 写入现有人工层：`release_corrections` 的 `artwork` 字段，值为 `{ref}`。按字段层规则，人工 > 扫描 > 外部（`fieldresolve/fields.go:125`）。之后扫描选出 cover.jpg，或者外部补上封面，都不会覆盖人工选定的封面（用户决定 D1）。
- 图片文件写入 artwork 存储（`catalog/artwork/artwork.go`），ref 指向存储键。
- 修 R8（D7）：人工层 artwork 的校验从“ref 非空”改为“ref 是存储键格式，且 `artwork.Store.Exists`（`catalog/artwork/artwork.go:125`）为真”。PATCH corrections 和 `correct_release` 都会经过这一校验；报错文字说明要用“设封面”工具。2026-12-06 生产上管家写出了 CAA 网址作为 ref，校验让它通过了。
- 修 R7：`artwork.go:208-212` 判断文件是否仍被引用时，加入 `release_corrections` 中 artwork 的 ref。这样扫描侧的 `RemoveWithFeedback` 清理时不会删掉人工封面的文件。
- 被替换的旧人工封面按艺人手动图片的做法放入 `artwork_retained`，供撤销恢复（参照 `curation/artist_manual.go:141-206`）。

### 写入服务

一个服务函数写人工封面，来源三选一：

- `attachment`：专辑自己的图片附件，参数为 `root_id` 加 `path`，与 `read_library_file`、`list_library_directory` 返回的写法一致；2026-12-06 管家第一次写附图时，自然写出的就是这种形式。路径必须是 `release_attachments` 中该专辑 `kind='image'` 的行。读取时沿用 `readFolderArtworkFile` 的安全检查：普通文件、不是符号链接、大小不超过 16MB、通过 `ValidateImage`。
- `upload`：管理员上传的图片，multipart 方式，限 JPEG、PNG、WebP，16MB 以内，并通过 `ValidateImage`。做法参照艺人图片上传（`curation/httpapi/artist_image.go:17-98`）。只存进 artwork 存储，不写音乐文件夹。
- `external`：已知外部来源，参数为 `provider` 加目标（`release` 或 `release_group` 的 MusicBrainz ID，或插件 `album_id`）。后端用 `sources.CoverFinder(provider).Covers` 取 `FrontImage`，再按 `enrich_media.go` 的方式取图（插件走 `PluginImage`，coverartarchive 走 `FrontCover`）。不接受任意 URL（用户决定 D2）。

写入在 `operations.Run` 中执行，带版本号校验，操作可撤销。操作记录保存来源（附件路径，或 provider 与外部 ID）。另提供清除人工封面的操作：删除人工层的 artwork，回到自动选择，同样可撤销。

### 接口

- `GET /api/v1/releases/{id}/attachments`（管理员）：返回该专辑的图片附件，包括相对路径、宽、高、缩略图地址；缩略图复用现有 `GET /library-roots/{id}/image?path=`。
- `PUT /api/v1/releases/{id}/artwork`（管理员）：JSON 请求体为 `{source:"attachment", path}` 或 `{source:"external", provider, kind, external_id}`，另带期望版本号。
- `PUT /api/v1/releases/{id}/artwork/upload`（管理员，multipart）：上传本地图片，另带期望版本号。登记进 `steward/apitools/exclusions.go`，和艺人图片上传一样不开放给管家。
- `DELETE /api/v1/releases/{id}/artwork`（管理员）：清除人工封面。
- `GET /api/v1/releases/{id}/external-cover?provider=&kind=&external_id=`（管理员，只读）：预取已知来源的正封面，返回尺寸并把图片交给管家查看，不写入。

新增路由都登记进管家接口目录（`steward/apitools/endpoints.go`）：写入类标为 reversible。在 `catalog/stewardtools/review.go` 的 `SupportsReviewEvidence` 登记证据，避免管家模式一律转人工。

## 2. 两类待处理项

新迁移（0162）：

- `catalog_attention_items.kind` 增加 `artwork_unselected`（有附图未设封面）和 `artwork_missing`（无附图也无封面）。`field='artwork'`，`release_issue_reviews.issue` 的取值约束同步放开这两个键。
- `catalog_refresh_attention` 新增两段，只对 `ready` 的专辑生成：
  - `artwork_unselected`：没有 `shown` 的 artwork 字段层，并且有 `kind='image'` 的附件。basis 为附件列表 `[{path,width,height}]`，按路径排序。
  - `artwork_missing`：没有 `shown` 的 artwork 字段层，没有图片附件，并且外部封面的程序补齐已经结束：`curation_work_states` 中 subject=artwork 不处于待做或稍后重试；没有外部对应的专辑本来就不会补。basis 为当前外部对应的列表（来源加 ID），以后建立新对应时会重新出现。
- 原因消失（有了显示中的封面，或附件变化导致类别切换）时，沿用现有的对账删除。
- 触发：字段层刷新（`fieldlayers/refresh.go:129`）已经调用对账；扫描写附件、人工封面写入和清除都会刷新字段层。artwork 工作状态变化需要触发对账，所以要扩展 `catalog_attention_state_changed` 中 `curation_work_states` 分支对 subject 的过滤。
- “保持没有封面”收尾：用现有的问题核对（`release_issue_reviews`，`governance/issue_review.go:151-241`），提交 basis 令牌并写理由，可撤销。basis 变化（附件增减、新的外部对应）后，这一项重新变成未核对。

需要同步的地方（新增 kind 的完整清单）：
- `apicontract/catalog.go:19-39`、`inbox.go:4`
- `governance/issue_read.go`（计数、筛选）、`ReviewableIssue`（`issue_review.go:39`）
- `inbox/index.go:14-21`
- `catalog/stewardtools/review.go:145-167`、`stewardtools/tools.go`（`list_release_issues` 的 category 枚举）
- 前端：`features/inbox/api/decoders.ts`、`inbox-marks.tsx`、`features/governance/api/decoders.ts`、`labels.ts`、`release-issues-detail.tsx`、`features/steward/plan-text.ts`
- 诊断样本的 `migration_version`，以及会出现新值的 API 样本

## 3. 管家

- 看附图：现有 `read_library_file` 可以查看文件夹图片。`get_release_issues` 返回的 `artwork_unselected` 项带附件路径和尺寸，管家据此逐张查看。
- 看外部图：通过上面的 external-cover 只读接口，把图片作为附图交给能看图的模型。
- 写入：通过 `PUT /releases/{id}/artwork`（attachment 或 external）。有附图时先用附图（D8）。
- 收尾：通过问题核对提交“保持没有封面”和理由。
- 模型不能看图时：工具返回明确说明“当前模型不能看图，无法选择”，管家告诉用户由人工在界面处理，不按文件名猜。
- 技能说明（`steward/skills/admin-queues.md`，以及工具描述）由主代理亲自写：写明扫描选图规则，方便管家解释“为什么没自动选上”；写明两类的处理顺序（有附图先看图，从附图里选；无附图先看已有外部对应和插件候选，再按已知来源取图；都不行按保持无封面收尾并写理由）。

## 4. 界面

按 2026-12-06 用户看过的预览实现（原型在 `temp/cover-preview/wt`，截图在 `temp/cover-preview/shots`）：

- 入口：专辑页“更多”菜单“管理”分组的“更换封面…”（排在“编辑发行信息”之后）；管理员悬停专辑封面出现遮罩和图标，点击打开同一个对话框。没有封面时，遮罩是实底，盖住占位图标。
- 对话框：左边是当前封面（标“没有封面”或“手动设定”），右边是附图网格，图下只标尺寸，文件名放进提示和读屏名。附图按文件夹分组，只有一个文件夹时不显示文件夹名。网格末尾是虚线“上传图片”格子；上传也支持把图片拖进对话框，或者粘贴。本地图片先排在网格最前并自动选中，左上角有上传标记，点“设为封面”后才真正上传。双击某张图直接设定。手动设过时，那张图左上角有星标，左下角有“恢复自动”。没有附图时，显示一行说明，下面是上传格子。窄屏时当前封面缩成一行，网格为三列。
- 待处理详情：新类别“封面”，用划掉的图片图标，列表行和类别筛选都有。详情里的“封面”一节复用同一个网格（含上传格子）；标题右侧是“设为封面”和“不设封面”（复用现有核对操作）。
- 结果用顶部提示，带“撤销”。
- 遵循界面约定：多用图标、少写文字，说明放进提示和读屏名；操作结果用顶部提示，可撤销的带“撤销”。定稿前先给用户看预览。

## 兼容与回滚

- 迁移只放宽约束、替换函数，不改已有数据。down 迁移删除两类新项，恢复旧约束和旧函数。
- 已有人工层 artwork（目前没有界面能写）的行为不变，只是文件开始被计入引用。
- 回滚方式：撤销人工封面的操作，或回退迁移与代码。

## 取舍记录

- 不把从附图选的封面写进扫描层：扫描层每次重扫都会重算，写进去会被覆盖；用户选了人工优先（D1）。
- 外部来源不接受任意 URL（D2）：后端只按 provider 加外部 ID 自己解析图片地址，也避免让服务端下载任意地址。
- 上传只开放给界面（D3）：管家没有本地文件，也不应替用户上传任意图片。
