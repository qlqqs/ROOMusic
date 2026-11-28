# 现状：各字段的取值路径（2026-11-28 只读盘点，main 9a1adcb9）

下面是只读调研的结果，全部按当前代码和迁移给出锚点。

先说最要紧的四个发现：

1. **介质（medium）模型值压过人工值。** 0119 里 `media_type` 是"模型值优先，没有才用下一层"。不过 `media_type` 目前没有人工修正入口，所以这只是隐患，还没出过错。
2. **`auto_fields` 看不到 0119 的模型显示值，也不分来源。** 它只读 `release_auto_values` 和 `track_auto_values`。另外 MusicBrainz 写入的 `album_type` 即使被扫描值盖住、没有显示，也会出现在 `auto_fields` 里。
3. **显示和证据对"过期自动值"的看法不一致。** `release_effective` 不检查 `scan_basis`，过期的自动值会一直显示，直到被撤下。证据层则会把它判为无效。
4. **"需要关注"会把已有模型值的字段继续算作问题。** `album_type` 和 `media_type` 的不确定决定不会被 0119 的模型显示值压下，因为字段名也不一样（`medium` 对 `media_type`）。

## 一、发行字段

| 字段 | 最终计算位置 | 已实现的层序 | 特殊规则 | 读取方 |
|---|---|---|---|---|
| title（完整版本名） | `release_governed_values`（`0115_album_types.sql:44`） | 人工 > 自动（MB 或模型级别 1，同一行）> 扫描 `releases.title` | 自动值不分级别，每个字段只有一行（主键 `release_id, field`）；不校验 `scan_basis` | 摘要 `release.go:30`；搜索 `searchindex/write.go:121`；Subsonic `entities.go:52,104` 直接用 `Title` |
| album_title（显示名） | `read.go:562-573` `Summary()` | 人工标题（`release.go:31` 的 EXISTS 判断）> `group_title` > `AlbumDisplay` 剥掉后缀 | `allowFallback = !completedScope`（`release.go:21-27`），已完成的模型修正范围不做兜底 | 所有经过 `ReleaseSummaryColumns.Summary()` 的读取；Subsonic 没有用它 |
| 入口标题 group_title | `0117_correction_groups.sql:29` `catalog_correction_group_title(group_id)` | 只认仍持有移动的 `release_group_change` 操作，且成员与锚点的归组键都还有效 | 没被撤销、没被后来的移动取代；`curation_eligible_releases` | `release.go:33` |
| artist / album_artist | `0115:44,50` | 人工 album_artist > 自动 album_artist > 扫描 `artist` 或 `album_artist` | album_artist 的修正同时盖掉 `artist` | 摘要 `release.go:35-36`；refs 走 `artist_effective_credits`（`artist_refs.go:35-49`）；`read.go:374-384` 又单独实现了一遍 |
| year | `0115:51-52` | 人工（包括 null）> 自动 > 扫描 | mode=null 时直接给 NULL | `release.go:37` |
| genre | `0115:55-56` | 人工 > 自动 > 扫描 | | `read.go:139`；`browse_albums.go:141`（Subsonic） |
| label / catalog_number / barcode / edition | `0115:57-64` | 人工 > 自动 > 扫描 | 模型的 edition、catalog_number、barcode 写在级别 1 的自动值里 | 详情头部 `read.go:136-145`；edition 进摘要 `release.go:34`，之后会被 `AlbumDisplay` 改写 |
| album_types | `0119:43-47` | 人工（null 时为 `{}`）> 0119 模型显示值（标签引文优先，其次取最新 id，`0119:27-34`）> 扫描（非空）> governed（人工 > 自动/MB > 扫描）> 标题后缀兜底（`album_title.go:21-28`） | 外部值只补空缺；模型的类型不写入 `release_auto_values`（`correction_write.go:38-46` 对它返回空的 display） | `release.go:39` |
| media_type | `0119:40-41` | 模型显示值 > governed（就是扫描值，没有人工层） | 用 `NormalizeMediaType` 归一（`correction_write.go:49-58`） | `release.go:39`；证据层读的是扫描值 `curation_evidence.go:209` |
| source_type | `0115:53` | 只有扫描值 | | `release.go:38` |
| artwork | `release.go:41-44,61-63` | 本地 `release_artworks` > `release_external_artworks` | 外部封面只在没有本地封面时参与 join | 摘要、`browse_artwork.go:12,45` |

## 二、曲目字段

| 字段 | 计算位置 | 层序 | 说明 |
|---|---|---|---|
| title / artist | `track_effective`（`0065:28`，`0100:26`） | 人工 > 自动 > 扫描 | 不校验 `scan_basis`；读取方：`read.go:202`，`track_summary.go:43`，`search_sql.go:54`，`searchindex/write.go:138` |
| 曲目艺人 refs | `artistgraph/refresh.go:86-90` → `artist_effective_credits` | correction > auto（自动值或 `release_match_credit_parts`）> scan | 模型的拆分（`local_credit_parts`）通过 `facts.go:33-45` 改写 auto 层的姓名；读取：`artist_refs.go:55-61` |
| 角色署名（作词、作曲等） | 显示文字来自 `track_credits` 扫描值（`read.go:296-303`）；身份来自 `artist_effective_credits` | 不分层，作为 scan 层事实（`facts.go:314-320`） | 模型拆分经 `role_credits.go:20-32` 进入（要求范围有效、未撤回、原文和 `source_ref` 一致），撤回后回到程序拆分；refs 按字节边界匹配（`role_credit_refs.go:21-35`） |
| 曲号 / 碟号 | 直接读 `tracks.position`、`media.position` | 只有扫描值 | 排序用 `COALESCE(sort_position, position)`（`read.go:205`） |
| duration | `track_display_durations`（`0036:5`） | 分析时长（指纹一致且差值明显）> 扫描时长 | |
| lyrics | `lyrics.go:105-106` | `tracks.lyrics` 和 `track_external_lyrics` 两个都取，由 Go 选择 | 没有修正层 |
| artwork | 没有曲目级封面 | 继承发行封面 | Subsonic `entities.go:64` |
| ISRC | 只显示 `cue_isrc`（`read.go:274-279`） | 只有扫描值 | `track_identifiers` 里的 isrc 只进证据（`curation_evidence.go:432`） |

## 三、补充问题

### 1. 视图链

**release_effective：**
- `0017:67` 建立
- → `0032:33` 重建（genre 改为 genres）
- → `0058:25` 加入 `release_auto_values`
- → `0115:40` 加入 album_types
- → `0119:36` 把它改名为 `release_governed_values`，再在 `0119:37` 新建一层 `release_effective`，只覆盖 media_type 和 album_types，其余列原样透传
- 依赖视图：`catalog_model_display_values`（`0119:27`）

**track_effective：** `0065:28` → `0100:26`（加入 `scan_tags`、`sort_position`）。曲目没有 governed/display 分层，也没有模型显示值。

### 2. auto_fields / corrected_fields

- 计算在 `fields.go:86-100` 的 `loadFieldNames`：只做 `release_corrections`/`track_corrections` 与 `*_auto_values` 的 UNION；同一字段两边都有时算 corrected。
- 输出位置：发行头部 `read.go:164-165`，HTTP `handlers.go:232-238`，曲目 `read.go:359-360`，对比 `comparison.go:150-151`。
- **0119 的模型 album_type 和 medium 不在 auto_fields 里**，因为它们只存在 `curation_correction_values`。
- auto_fields 不区分 MB 和模型（不读 `writer_level`）。
- MB 写入的 `album_type` 即使被扫描值盖住、实际没显示，也会被标成 auto。
- 管家工具的详情 `stewardtools/details.go:62` 只给 `CorrectedFields`，没有 `AutoFields`。
- `governance/corrections.go:332-357` 里的 `Auto` 只来自 `LoadAutoValues`，而 `EffectiveValue` 已经包含 0119 的值，两者可能对不上。

### 3. 如何从记录推出写入方和来源

- `release_auto_values` 本身有：`operation_id`、`writer_level`（1–4，`0088:1-3`）、`scan_basis`。
- 来源从 `operations.origin` 推出：`provider_kind` 为 `source`（程序外部，如 musicbrainz）或 `model`，另有 `provider`，`mode` 为 `model_correction` 或 `local_cleanup`（`fields.go:201-204`）。
- 级别定义在 `fields.go:172-177`：1 本地模型，2 模型参考，3 模型外部，4 程序外部。旧行 `writer_level` 为 NULL 时由 `EffectiveLevel()`（`fields.go:180-188`）推断。
- 写入规则（`writer.go:309-333`）：
  - 级别低于现有值时跳过（`lower_priority`）
  - 现有值是级别 1 且出处是标签引文（`sources @? '$[*].tag'`）时，外部值不能覆盖（`occupied`）；出处是路径时可以替换。MB 写 `album_type` 例外
  - OnlyEmpty：已有人工值，或已有自动值且不可替换时跳过
  - 被抑制的值跳过（`suppressionExists`，`writer.go:338`）
- 0119 的显示值：来源要沿 `curation_correction_values.operation_id` 找到 `operations.origin.provider`，出处在 `sources` 的 tag/path/cue 里。

### 4. 同一套优先级被多处重新实现

| 位置 | 重复的规则 | 风险 |
|---|---|---|
| `read.go:374-384` | album_artist 人工 > 自动 | 与视图重复 |
| `artistgraph/facts.go:140-143,186-193` | 自己 join 修正和自动值 | 与视图重复 |
| `artistgraph/refresh.go:79-90` 对比 `curation_artist_credits.go:38-47` | 判定 auto 层的条件 | **两处不一致**：后者要求有 `local_credit_parts`，不认 `release_match_credit_parts` |
| `curation_evidence.go:208-254` 和 `412-442` | 自己从 `releases` 叠加各层，并校验 `scan_basis` | 视图不校验，过期自动值在显示和证据里结论不同；label、catalog_number、edition 的自动值不进 `fields`，除非是本地级别 1 的值 |
| `issues.go:21-33` | 用"有没有人工或自动值"判断字段是否已处理 | 不认 0119 的模型值 |
| `release.go:31` 与 `read.go:569-572` | 标题优先级在 Go 里又写了一遍 | 与视图重复 |
| `artistgraph/facts.go:281-290`（`release_match_credit_parts` 清理） | 又一份人工、自动判断 | 与视图重复 |

### 5. issues / attention_count

- 定义：`release.go:18`，等于以下三项之和：
  - **字段问题** `ReleaseOpenFieldIssues`（`issues.go:41`）：`release_field_decisions.action='uncertain_apply'`，同字段没有人工修正也没有自动值（artist 对应到 album_artist），且没有依据相同的核对（`issues.go:21-40`）
  - **归组问题**（`issues.go:44-53`）：`release_grouping_evidence.reason` 非空，且没有有效核对
  - **缺失曲目**（`issues.go:58-72`）：按来源去重，每首逐一比对核对依据
- 批量版本：`summary_batch.go:20-22` 规则相同，缺失数来自 CTE。
- 考虑的层只有扫描决定、人工修正、`release_auto_values` 三种。**不考虑 0119 模型显示值、模型修正范围、归组标题**，所以 album_type、media_type 有模型值时仍会被计为问题。
- `governance/issue_read.go:293` 复用同一套常量；管家工具 `stewardtools/issues.go` 也走这里。