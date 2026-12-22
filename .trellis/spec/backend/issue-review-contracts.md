# 元数据问题与核对合同（阶段 M4 第二项）

## 1. 范围与触发

管理员通过元数据页查看发行及曲目需要关注的字段、归组冲突和缺失来源。单发行摘要、组摘要、批量摘要、元数据列表与管家读取采用同一份投影。

## 2. 数据模型与处理时机

迁移 0124 建立 `catalog_attention_items(release_id,track_id,field,kind,basis,detected_at)`。同一发行、可空曲目编号、统一字段名、种类最多一行。依据相同的刷新保留发现时间，依据改变后更新发现时间。核对行仍存于 `release_issue_reviews`，由操作记录给出核对人和时间。

`fieldlayers.RefreshReleases` 在同一写事务中先写取值表，再调用 `catalog_refresh_attention`。投影版本升级后维护任务按发行重建。识别工作状态、MusicBrainz 结论与对应、修正范围、整理模型配置变化也会更新条目；扫描的缺失及替代来源处理在自己的事务内同步更新。

发行满足下列两个条件才进入判定。

- 识别工作状态为 `matched`、`conflict`、`unmatched`、`query_error` 或 `done`。没有工作状态的历史数据可用 MusicBrainz 已保存的匹配结论。
- 整理未配置模型，或发行已有修正范围且全部为 `done` 或 `shelved`。整理模型沿用专用配置优先、其次开启者的管家模型的约定。

此前发行属于整理中，待办和 `attention_count` 为零。元数据列表的 `summary.processing` 单独统计可见且整理中的发行数，不受分页或问题筛选影响。

## 3. 问题、依据与计数

| 种类 | 判定与依据 |
| --- | --- |
| `uncertain` | 发行扫描的 `uncertain_apply` 决定保留原因、选值、候选、曲目计数和原决定。`inferred_value` 只收录扫描层正在显示的推断值，曲目按当前 `track_observations.inferred` 和对应字段值判断。发行扫描的 `artist` 归入 `album_artist`。扫描规则 `album_artist_roster_v1` 与当前完成范围中针对该发行的 `album_artist_track_roster` 核对结果合为一个 `uncertain:album_artist` 条目，原因是 `album_artist_track_roster`，依据保留扫描决定及模型核对记录。 |
| `unidentified` | 发行识别工作状态为 `done` 且冲突含 `insufficient_evidence`，按发行出一项，依据为 `mode` 与 `method`。 |
| `correction_shelved` | 发行有搁置的修正范围，按发行出一项。依据的 `scopes` 按目录键排序，每项保存 `directory_key`、`last_error`、`attempts`、`model`。 |
| `artwork_unselected` | 迁移 0162。就绪发行没有显示中的 artwork，且有 `kind='image'` 的附件。依据 `{"attachments":[{path,width,height}]}` 按路径排序，附图增减后重新打开。 |
| `artwork_missing` | 迁移 0162。就绪发行没有显示中的 artwork、没有图片附件，且 artwork 工作状态不是待做或稍后重试（外部补齐已结束）。依据 `{"links":[{source,external_id}]}`，新建外部对应后重新打开。`curation_work_states` 的 artwork subject 变化会触发对账。两类封面项的 `review` 必须带 1 至 1000 字的 `reason`（其他类不接受 `reason`），缺了返回 `400 invalid_input`；界面上的“不设封面”没有输入框，前端发送固定理由（`iaNoCoverReason`），管家写自己的理由。 |
| `model_rejected` | 当前完成范围中无法写入的核对结果按目标字段合并，保留范围、出处摘要、模型、原值、引文和原因。无法还原目标或字段的结果归到范围首个发行的 `model_rejected:model_output`。 |
| `plugin_unverified` | 迁移 0152。无回显的外部封面或歌词写入时，在同一事务生成问题。封面键为 `plugin_unverified:artwork`，歌词键为 `plugin_unverified:<曲目 UUID>:lyrics`。依据含 `source`、`external_id`、`plugin_version`、`operation_id`；详情的 `plugin:{source,source_name,external_id}` 标明资料来源，歌词项带 `track_id,track_title`。`evidence` 返回依据，`basis` 返回核对令牌。可核对保留、取消核对或撤销媒体操作。撤下媒体后问题消失。 |
| `model_unverified` | 已写入并展示、仍需人工核实的模型值。依据包含当前修正值的编号、原始核对记录和候选值。核实前识别与归组跳过这些值；逐项核实或修改后可采用。 |
| `grouping` | 扫描归组原因非空，依据为原因与有序来源引用。同一来源目录内至少两个有同目录冲突的在库版本全部归入同一专辑组，且有成员的当前归入来自人工决定时，退出归组待办。归组与撤销记录写入后，在同一事务重算原组和目标组全部成员。 |
| `missing` | 缺失且未被在库的同一物理或 CUE 来源替代；按来源身份去重。依据包含最后看到时间（Unix 微秒）和来源引用。 |

字段依据的 `layers` 是按层序和来源排序的取值表行，包含字段、层、来源、顺序、原值、有效性、是否显示、出处和操作编号。其余键包括 `field`、`shown`、`candidates`，扫描决定在 `decisions`，模型核对记录在 `checks`，已写入值的编号在 `value_ids`。对象编号来自条目自身。单纯模型改动标签或与扫描相同均不构成一种新问题。

人工设值和清空均解决字段问题。MusicBrainz 最新结论为 matched、已有工作状态也为 matched 时，发行凭当前发行或发行组对应、曲目凭当前录音对应，才能用该来源的有效外部同值核实。带快照的字段还须能将快照实体关联到当前对应。识别结论、对应的替换或删除都触发重算。

名字类软差异为空时，发行名称和专辑艺人还可由当前发行或发行组对应核实。曲目艺人可用当前录音对应上的拆分署名原文，或逐字段名字核对表中的 MusicBrainz 艺人名，两者都须与显示值一致。逐字段证据绑定本地曲目、字段、对应行、录音编号及该对应的操作，写入、更新和删除按发行重算。其余字段要核对其各自的外部值。仍有效的人工核对进入已核对计数，依据改变重新进入待处理。旧来源类型和介质核对依照原来的原因、选值与候选比较。缺失曲目核对仍逐首比较编号及最后看到时间。

`catalog_attention_reviews` 给每行附加核对键与依据比较结果。字段键为 `种类:字段` 或 `种类:曲目UUID:字段`；原来的 `source_type`、`media_type` 两个发行扫描问题和 `grouping`、`missing_tracks` 保留原键。迁移 0139 的两个发行级问题直接使用种类名作核对键，各字段条目仍按字段键核对。待处理条目数就是 `attention_count`。列表的 `open`、`reviewed` 按字段、归组、缺失、识别不了、修正搁置及字段种类计条目，筛选的 `summary` 计有相应条目的可见发行。

- **依据令牌**：依据的 JSONB 文本输出（PostgreSQL 对同一个值的输出唯一：键排序、去重）取 SHA-256，读取接口作为 `basis` 返回；核对请求带回它，
  执行器锁住发行之后重新计算，不同就 `409 issue_changed`。扫描不改发行的版本号，没有令牌的话，页面打开与提交之间的一次扫描会让管理员核对一个自己没看到的情况。
- 已知的多余提醒：候选值按出现次数排序，次数变化导致顺序变化也算“情况变了”；文件改名会让归组冲突重新提醒一次；来源路径最多 100 条，超出部分的变化发现不了。

## 4. 核对与取消核对

`POST /api/v1/releases/{id}/issue-review`，请求体 `{expected_revision, issue, action: "review", basis}` 或 `{expected_revision, issue, action: "unreview"}`。

- **检查顺序**：同源（403）→ 管理员（401/403）→ 路由 ID（`400 invalid_id`）→ `Idempotency-Key`（`400 invalid_input`）→ 请求体（`invalid_json`；
  版本号小于 1、`issue` 不是支持的核对键、`action` 不对、`review` 缺 `basis` 或为空、`unreview` 带 `basis` 都是 `400 invalid_input`）→ `operations.Run`。
- **指纹**：`{type: release_issue_review, release_id, expected_revision, issue, action, basis}`（`governance.IssueReviewRequest.Fingerprint`）。
- **执行器**（`governance.IssueReviewExecutor`）：`lockVisibleRelease`（只锁发行行；不存在或不可见 `404 not_found`）→ 版本号不等 `409 revision_conflict` →
  - `review`：问题现在不存在或依据令牌不等于请求的 `basis` 是 `409 issue_changed`；这一类现在没有待处理的部分（已核对且仍有效）是 `400 no_changes`；否则写入现在的依据（覆盖过期的行）。
  - `unreview`：没有核对行 `400 no_changes`（过期的行也可以取消）；否则删除。
  - 核实 `model_unverified` 时，依据中仍属当前范围的修正值在同一事务内解除待核实标记，刷新问题并安排识别复查。取消核实或撤销按原来依据中的值编号恢复相应资格。所属范围整轮替换后，值未变的修正值继承已核实；关注项刷新时（`catalog_refresh_attention`，迁移 0192），依据中修正值都已核实的问题的核对行改到新依据。见[模型修正层](./curation-correction-contracts.md)的待核实写入规则。
  - 发行的 `edit_revision` 加一；前后状态是 `{issue, review: {basis, operation_id} | null}`。
- **响应**：`{release_id, issue, reviewed, revision, operation_id}`；同键同义重放返回同一份响应。
- 与修正、归组共用发行的版本号，所以规则仍是“只能撤销最近一次修改”。取消核对是普通的新操作（预期版本是当前版本号），任何时候都能做。
- 并发：只锁发行行，不锁组行，不会与归组、默认版本形成环形等待。扫描的 `CandidateBatch.Persist` 先更新发行行再重写证据，所以执行器锁住发行之后读到的依据
  不会是同一版本扫描写到一半的样子；`ingest.MarkMissingInDirectories` 不锁发行行，它提交后新标为缺失的曲目不在依据里，照常计入。

## 5. 撤销与展示

`governance.IssueReviewOperations()` 实现 `operations.Kind`，由 `app` 注册：

- **Revert**：把核对行恢复成前态（有前态就写回当时的依据与操作，核对人仍是原来的人；没有就删除）；恢复的核对现在过期也照样恢复（有效性在读取时判断）。
  版本号不等于原记录的 `result_revision` 是 `409 revert_conflict`，版本不可见 `404 not_found`。
  **加锁顺序**：前态有核对行时先 `SELECT … FOR KEY SHARE` 锁住它引用的那条更早的操作记录，再锁发行行。写回的行在提交时的外键检查会给那条记录加 KEY SHARE 锁，
  而撤销那条更早的记录会先 `FOR UPDATE` 锁它、再锁发行行；不按这个顺序会死锁（`TestPostgreSQLRevertingAnUnreviewAndTheOriginalReviewDoNotDeadlock`，去掉这把锁时
  PostgreSQL 报 `40P01`）。操作记录从不更新或删除，KEY SHARE 不挡任何其他写入。
- **Describe**：复用 `loadReleaseInfos`；改动摘要 `{kind: "release_issue_review", issue, from: {reviewed, track_count}, to: {reviewed, track_count}}`
  （`track_count` 只在缺失曲目的核对上有，取依据里的曲目数，其余为 `null`）；`revertible` 与修正相同。状态损坏时 `changes` 为 `null`。

## 6. 读取接口（只有管理员）

- **`GET /api/v1/release-issues?status=open|reviewed&category=fields|uncertain|model_rejected|model_unverified|plugin_unverified|grouping|missing_tracks|unidentified|correction_shelved&page=&page_size=`**：`status` 缺省 `open`（有待处理部分的版本），
  `reviewed` 是有被仍然有效的核对压下部分的版本（缺失曲目部分核对时同一个版本出现在两边）；`category` 缺省全部；非法值（含重复给出、空值）`400 invalid_filter`，
  分页同其他列表（默认 50、最大 100，`400 invalid_pagination`）。按有效标题、艺人与 ID 排序。列表项的 `open` 与 `reviewed` 分别返回字段合计 `fields`、四类字段明细 `uncertain`、`model_rejected`、`model_unverified`、`plugin_unverified`，以及 `grouping`、`missing_tracks`、`unidentified` 与 `correction_shelved`。每项的字段合计为四类字段条目数之和，`open.fields + open.grouping + open.missing_tracks + open.unidentified + open.correction_shelved + open.artwork_unselected + open.artwork_missing` 等于该发行的 `attention_count`。详情的 `artwork_unselected` 返回 `{attachments, basis, status, reason, review}`，`artwork_missing` 返回 `{links, basis, status, reason, review}`，没有时为 null；收件箱类别为 `artwork`，行标记 `open.artwork` 是两种键之一或 null。
  `summary.open`、`summary.reviewed` 按相同类别统计至少有一个相应条目的可见发行数。一个发行可以出现在多个字段种类中，`fields` 对这些发行去重，`all` 对全部类别去重。两份汇总覆盖全库，与当前筛选和分页无关。`pagination.total` 取所选状态、类别的汇总。管家工具 `list_release_issues` 使用相同筛选与计数。
- **`GET /api/v1/releases/{id}/issues`**：不存在或不可见 `404 not_found`。`{release_id, group_id, revision, release: 版本摘要, edition, fields: [...], grouping: … | null,
  missing_tracks: … | null, unidentified: … | null, correction_shelved: … | null}`：
  - `fields` 是现在仍算问题或已核对的字段（已修正的不列），每项 `{track_id, track_title, disc, position, field, kind, issue, value, reason_code, candidates, candidate_track_counts, reviewable, basis, status, review}`；核对时原样回传 `issue` 与 `basis`。曲目条目提供取值表显示的曲名、碟序和曲号。碟序缺值时取所属介质的位置。发行字段的 `track_id`、`track_title`、`disc`、`position` 均为 `null`。
  - `candidate_track_counts` 与 `candidates` 按下标对应，只统计曲目自身的非推断观察；单靠目录名得到的值为 0。迁移 0118 之前的决定在下一次整理后补数，完整重扫可更新已有发行。计数尚未记录或与候选长度不符时返回 `null`。
  - `unidentified` 返回 `{mode, method, basis, status, review}`。网页可按发行重新查询；查明外部编号时由管家点名，也可补正本地线索后重查。
  - `correction_shelved` 返回 `{scopes, basis, status, review}`，可按发行重新修正。两个对象在没有对应条目时为 null，核对、取消及撤销沿用发行问题的版本与依据规则。
  - `grouping`：`{reason_codes, source_refs, truncated, siblings: [{release_id, group_id, title}], basis, status, review}`；`siblings` 是同一扫描目录
    （`source_root_id` 与 `relative_directory` 相同）的其他可见版本，最多 20 个。
  - `missing_tracks`：`{count, tracks: [{id, title, medium_position, position, source, last_seen_at, reviewed}], truncated, basis, status, review}`，最多列 1000 首，
    依据始终覆盖全部。路径经 `SafeRelativeSourceRef` 处理（与证据的来源路径一致，不返回绝对路径）。
  - `status` 是 `open` 或 `reviewed`；`review` 是 `{operation_id, reviewed_at, reviewer: {id, username}, by}`，`by` 沿用[待处理合同](./inbox-contracts.md)的处理者结构；有核对行时返回 `review`（时间与操作者取自操作记录，
    用户名由 HTTP 层经 `identity.Guard.Usernames` 批量补上）。有核对行而 `status` 是 `open`，就是“核对之后情况变了”。
  - 明细读取条目表，缺失曲目与摘要按同一来源口径计数。

## 7. 与扫描、认领的关系

- 扫描不读写核对表、不改版本号与操作记录：依据不变的重扫之后核对保持，依据变了就重新计入（结构保证，`TestPostgreSQLIssueReviewsSurviveARealRescan` 与真实服务用例守住）。
- 成员关系不连续而新建的发行（M3 的 G8，见[受治理操作合同](./governance-contracts.md)第 7 节）是新版本，没有核对，问题重新出现；旧版本的核对随旧版本留存（不可见）。M4 第三项起管理员可以把它们认领给新版本（归组和原有的来源、介质核对可迁移；带种类和对象的新增核对保留在旧版本，缺失曲目沿用原有规则，见[认领合同](./claim-contracts.md)）。
- 全部文件都找不到的版本不可见，不在问题页，也不计入“需要关注”（现状不变）。

## 8. 错误码（新增）

| 条件 | 响应 |
| --- | --- |
| 核对时问题已不存在，或依据令牌与现在的不同（页面打开之后扫描改了问题） | `409 issue_changed` |
| 问题列表的状态或类别非法 | `400 invalid_filter` |
| 这一类已经核对过且仍然有效 / 取消时没有核对 | `400 no_changes` |

其余错误（401、403、400、`404 not_found`、`409 revision_conflict`、`idempotency_conflict`、撤销的各种 409、`503`、`500`）与[受治理操作合同](./governance-contracts.md)第 8 节相同。

## 9. 必需测试与断言点

- `internal/catalog`：`issues_integration_test.go`——核对表的约束；各类核对只压下自己那一类，原样重写依据不算变化，依据变了重新计入，缺失曲目逐首判断，
  组的计数与“只看需要关注”。`governance/issue_review_integration_test.go`——四类核对与取消（含过期的行）、各种拒绝都没有副作用、令牌稳定（键顺序与空白无关，同一时间相等、
  再次出现后不等）、撤销恢复前态与原核对人（过期也恢复）、`revert_conflict`、`Describe`、同键重放、与修正、归组随机交错不死锁、两个撤销交叉的死锁回归。
  `governance/issue_read_integration_test.go`——列表的数目之和、筛选、分页与 `summary`、与 `attention=required` 一致，详情的内容、上限与核对状态。`governance/issue_review_test.go`：指纹。
- `internal/operations`：`group_target_integration_test.go`——迁移后的类型约束接受核对。
- `internal/app`：`issue_review_api_integration_test.go`——401、跨源与非管理员 403、各种 400 都没有副作用；核对、取消、撤销与记录列表；同键重放与同键异义；
  并发请求；读取接口的权限与 400；**合成素材真实重扫后核对保持、依据变了重新计入**。接口样本：`issue-reviews/{reviewed,unreviewed}.json`、
  `release-issues/{list,list-reviewed,list-missing-tracks,get,get-reviewed}.json`、`operations/{list-issue-reviews,reverted-issue-review}.json`、
  `errors/{issue-changed,invalid-filter,revision-conflict-issue}.json`（依据令牌规范化为顺序编号）。
- 真实服务：`frontend/e2e/real/issues.real.ts`（见[前端验证分层](../frontend/quality-verification-layers.md)）。
- 运行 `go test -race -count=1 ./internal/operations/...` 与 `go test -count=1 ./internal/catalog/... ./internal/app/...`（PostgreSQL 集成需隔离 PostgreSQL 18，
  见[质量规范](./quality-guidelines.md)）。

## 10. 边界与已知限制

- 不做新的检查规则（缺封面、缺年份等）、严重程度与置信度、建议值、批量核对、问题页内搜索与导航上的数量；不接外部参照与 Music Steward（M6）。
- 来源类型与介质类型只能核对，不能修改（M3 的 G2 不变）；不把曲目在版本之间移动，不合并或拆分 Release（M4 第五项）。
- 普通成员只看到“需要关注”的数字变化；看不到问题页、核对人或“已核对”标记；“来源与证据”照常写扫描结论。
- 回退：关闭写入路由，核对行保留；要让“需要关注”回到原来的算法，回退 `internal/releasesql/issues.go` 与 `read.go` 的查询即可，表可以留着。不写 down 迁移。
