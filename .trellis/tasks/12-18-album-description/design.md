# 专辑介绍与模型补全介绍：技术设计

本文的文件锚点以 2026-12-18 main（4cfc3b87）为准。实现前先读以下合同：
- `.trellis/spec/backend/` 下的 `curation-contracts.md`、`sources-contracts.md`、`plugin-contracts.md`、`subsonic-contracts.md`、`steward-web-contracts.md`、`database-guidelines.md`；
- `.trellis/spec/frontend/` 下的 `artist-guidelines.md`、`directory-structure.md`。

## 命名

| 用途 | 名称 |
|---|---|
| 能力、屏蔽主题、工作状态主题、程序队列 id | `album_description` |
| 外部介绍（开放来源、插件、联网）的操作类型 | `release_external_description` |
| 手动编辑的操作类型 | `release_manual_description` |
| 表 | `release_external_descriptions`、`release_manual_descriptions` |
| 模型补全的待定项 kind | `release_description`（target_type 为 release）、`artist_description`（target_type 为 artist） |
| 模型任务类型、后台队列 id | `description_model` |
| 模型补全的队列表 | `curation_description_model_queue` |
| 模型提交工具 | `submit_description` |

## 1. 数据（迁移 0190，阶段 A 一次建齐）

### 新表

```sql
CREATE TABLE release_external_descriptions (
  release_id uuid PRIMARY KEY REFERENCES releases(id) ON DELETE CASCADE,
  text text NOT NULL CHECK (char_length(text) BETWEEN 1 AND 4000),
  lang text NOT NULL CHECK (lang IN ('zh','en')),
  source text NOT NULL CHECK (source IN ('wikipedia','theaudiodb','web_search') OR source ~ '^plugin:[a-z0-9-]{3,40}$'),
  external_id text NOT NULL CHECK (char_length(external_id) BETWEEN 1 AND 2048),
  source_url text NOT NULL CHECK (char_length(source_url) BETWEEN 1 AND 2048),
  license text, license_url text,
  citations jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(citations)='array' AND jsonb_array_length(citations) <= 5),
  basis_source text CHECK (basis_source IN ('musicbrainz','plugin')),
  basis_id text,
  operation_id uuid NOT NULL REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK ((basis_source IS NULL) = (basis_id IS NULL)),
  CHECK (source <> 'web_search' OR (basis_source IS NULL AND jsonb_array_length(citations) BETWEEN 1 AND 5)),
  CHECK (source = 'web_search' OR basis_source IS NOT NULL)
);
CREATE TABLE release_manual_descriptions (
  release_id uuid PRIMARY KEY REFERENCES releases(id) ON DELETE CASCADE,
  text text NOT NULL CHECK (char_length(text) BETWEEN 1 AND 4000),
  lang text NOT NULL CHECK (lang IN ('zh','en')),
  operation_id uuid NOT NULL REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED,
  updated_at timestamptz NOT NULL DEFAULT now()
);
```

- 上限 4000 字，与艺人简介、`sources.BioText`、前端 `MAX_BIO_CHARS` 一致。
- `basis_*` 记录这份介绍是凭什么取到的：
  - `musicbrainz`：取的时候所依据的 release-group MBID；
  - `plugin`：插件只凭标题和艺人名找到，basis_id 为 `plugin:<id>`。

### 按最新定义重建的约束

每条都按名称先 DROP 再 ADD：
- `operations_type_ck`：以 0140:19-23 为准，加入两个新的操作类型。
- `curation_work_states_subject_check`：以 0151 为准，加入 `album_description`。
- `curation_pending_items_target_ck`：以当前最新定义为准（实现时 grep 确认是 0132 还是更新的迁移）：
  - release 分支的 kind 加 `release_description`；
  - artist 分支的 kind 从只有 `artist_identity` 扩成 `artist_identity`、`artist_description`；
  - 新 kind 各自满足“每对象最多一个未结项”的唯一索引（artist 的 `curation_pending_items_artist_open_idx` 已经按 `(artist_id, kind)` 建）。
- `curation_order_capabilities`：以 0153 为准，追加 `album_description`。
- `curation_source_order_versions`：插入 `album_description` 的种子行，列与 0150 一致。

### 模型补全的队列

队列结构与 `curation_artist_web_queue` 相同，另加整轮计数：

```sql
CREATE SEQUENCE curation_web_generation_seq;   -- 从当前艺人队列 generation+1 起
CREATE TABLE curation_description_model_queue (
  id boolean PRIMARY KEY DEFAULT true CHECK (id),
  generation bigint NOT NULL DEFAULT 0,
  state text NOT NULL DEFAULT 'idle' CHECK (state IN ('idle','running','stopped')),
  actor_id uuid REFERENCES users(id),
  run_tool_calls integer NOT NULL DEFAULT 0, run_tokens bigint NOT NULL DEFAULT 0,
  stop_reason text CHECK (stop_reason IN ('admin','run_limit','done')),
  started_at timestamptz, stopped_at timestamptz
);
```

- 待定项复用 `curation_pending_items.artist_web_generation / artist_web_priority / artist_web_actor`，这样现有约 15 处 `artist_web_generation IS NULL` 的过滤自动生效。
- 两个队列共用序列 `curation_web_generation_seq`，generation 不会撞号。
- 所有“按 generation 关联队列表”的 SQL 都要加上 kind 条件，或按 kind 分派到对应的队列表：
  - `curation/model_queue.go:15/24/29`
  - `model_usage.go:47/70`
  - `stewardtools/tools.go:83/251`
  - `model/item.go:27`
  - `model/exceptions.go:349/501`
  - `external_link.go:269`
- 艺人队列 `StartArtistWeb` 的 generation 改为从这个序列取（阶段 C）。

### down 迁移

照 0068、0074 的写法：
1. 删除引用新操作的 plan 行、屏蔽、工作状态、待定项、`operations_release_targets` 和 operations，期间 `SET CONSTRAINTS ALL IMMEDIATE`。
2. 删除新表、新序列和种子行。
3. 原样恢复各约束和函数。

## 2. 等级、写入、撤销（阶段 A）

- **等级：** 复用艺人的等级规则（`catalog/artists_media.go:55-75`）：手动 4，有许可的外部来源 3，插件 2，web_search 1。
  - 把它改名为通用的 `MediaRank` / `MediaRankSQL`，原名保留别名。
  - 读取用 `catalog/release_description.go` 的 `ReleaseDescriptionRowsSQL`：手动表 UNION 外部表，取等级最高的一行。
- **写入：** `curation/release_description.go` 的 `ApplyReleaseDescription`，照 `artist_media.go` 的 `ApplyArtistBio` 和 `external_artwork.go` 的 `ApplyArtwork`。
  - 事务内依次：
    1. `LockAutoRelease`；
    2. 核对依据（见第 3 节）；
    3. 已有同级或更高等级的介绍，或命中屏蔽，就跳过；
    4. `removeLowerRank`，然后插入；
    5. 写 `operations_release_targets`，推进 `auto_revision`。
  - web_search 来源必须有本 actor 已领取的 `release_description` 待定项，并带 1–5 条引用（`ValidateArtistMediaCitations` 改名为通用的 `ValidateCitations`）。
- **撤销：** 删除对应行，并写屏蔽：subject 为 `album_description`，value_hash 取 `{source, external_id}` 的哈希。之后流程和联网都不会再写同一个身份。发行已被删除时报冲突。
- **手动编辑：** `PutReleaseDescription(releaseID, expectedRevision, text, lang)`。
  - 用 `releases.edit_revision` 做版本检查：在 `catalog/governance/auto_values.go` 给 `LockedAutoRelease` 加 `CheckEdit` 和 `BumpEdit`。
  - 撤销时恢复写入前的快照。
- **“介绍不对”：** 照 `artist_media_reject.go`。
  - 当前显示手动行：清掉手动行。
  - 当前显示外部行：撤销它所属的操作，同时写屏蔽。
- **生命周期：**
  - 发行合并后，来源发行只是被隐藏，介绍留在原行，跟封面一样。
  - 换组不影响介绍（按 release 存）。
  - 重做时两张表加入 `redo_sweep.go` 的清扫列表。
  - 发行被删除时由外键级联清掉。
  - 认领不转移介绍。
- **注册：** 在 `app/app.go` 的 operationKinds 注册两种操作；在 governance 的前后端解码、变更摘要、撤销对话框里补上这两种类型。

## 3. 作废依据（阶段 A）

艺人的做法（`artist_link.go:240` 的 `clearUnlinkedMedia`）搬不过来。发行的 MB 发行组来自发行链接，或者 `release_group_match`。

1. **链接变更时撤下：** 钩子放在 `curation/links.go` 的 `withdrawLinkedFields`。
   - 触发：MB 的 `release` 或 `release_group_match` 链接改了 external_id，或被移除。
   - 动作：删除受影响发行中 `basis_source='musicbrainz' AND basis_id <> 新的组 MBID` 的行。
   - 不写屏蔽，写法照 `external_lyrics.go:109-150` 的 `WithdrawLyrics`。
2. **流程兜底：** digest 带上 ExternalGroupID。每次投影都比较行上的 basis_id 和当前的组 MBID，不一致就撤下，再重新取。
3. **写入时核对：** 在 `catalog` 导出 `CurrentReleaseGroupMBID`（复用 `curation_evidence.go:244-258` 的连接）。写入前比较，不一致就返回 `stale`，跳过写入。

## 4. 开放来源（阶段 A）

- **能力：** `sources.ReleaseDescriptionLookup = "album_description"`；默认先后为 wikipedia、theaudiodb（`curation/source_order.go:24` 一带）。
- **MusicBrainz：** release-group 带 `inc=url-rels` 查询，取 wikidata 和 wikipedia 两种 rel。解析逻辑与 `artist_links.go` 抽成共用的 `urlRelLinks`。
- **Wikidata：** 把艺人用的“按 statement 反查”泛化成 `entityByStatement(prop, mbid)`。
  - 用 `haswbstatement:P436=<rg>` 搜索，要求恰好 1 条结果。
  - 取 `claims` 和 `zhwiki`、`enwiki` 的 sitelinks，并复核 P436 里确实包含这个 MBID。
  - MB 已经给出 QID 时跳过搜索，但同样复核。
- **维基百科：** 把 `ArtistBio` 抽成 `summary(lang, title, expectQID)`，艺人和专辑共用。
  - 跳过消歧页；返回语言必须等于请求的语言。
  - 有 QID 时要求 `wikibase_item` 与它相同，防止跳到艺人或单曲页；没有 QID 时要求标题规范化后相同。
- **TheAudioDB：**
  - `prepare()` 把密钥插到文件名前，不再写死 `/artist-mb.php`。
  - 请求 `album-mb.php?i=<rg MBID>`，要求返回的 `strMusicBrainzID` 一致。
  - 字段名（`strDescriptionEN`，以及中文字段的真实名称）由实现者对照官方文档或实网核实后在报告里写明。
  - 链接为 `https://www.theaudiodb.com/album/<idAlbum>`，不带许可。
  - upstreammock 的脱敏规则一并通用化（`server.go:239`）。
- **文本处理：** 一律经过 `BioText`：取首段、去掉 `[n]`、截到 4000。
- **没有 MB 发行组的发行：** 只交给插件（阶段 B），内置来源一律跳过。

## 5. 流程位置（阶段 A）

- **新工作状态主题 `album_description`，按 release 投影：**
  - `curation/progress.go:39` 的 `ProgramQueueSubjects` 加上它。
  - `program/` 下：
    - `queue_projection.go`：在 artwork、lyrics 之后投影；
    - `pass.go`：`subjectDigest`、`needsWork` 等分支，`process` 调用 `applyDescription`；
    - `queue_worker.go`：优先级与 artist_media 同级，低于封面和歌词；
    - `queue_progress.go`：caps 映射；
    - `queue_recovery.go`：step 为 `description/<provider>/<externalID>`，恢复上限 3；
    - `queue_query.go`。
  - 前端的固定元组要在同一阶段一起改，否则解码失败：
    - `features/curation/api/decoders.ts:142` 的 `PROGRAM_QUEUE_IDS`；
    - `features/background/api/decoders.ts:5` 的 `BACKGROUND_QUEUE_IDS`。
- **新文件 `program/release_description.go`：**
  - 识别未结束时返回 `waiting`（复用 `ReleaseRecognitionPendingSQL`）。
  - 已有手动行，或已有同级及以上且依据仍然有效的外部行，就跳过。
  - 先查链接，再按 `descriptionQueries` 依次请求：默认顺序是内置组后插件组，每组先 zh 后 en；用户自定义了先后就按自定义。
  - 失败时照 `mediaFallback`：全部来源都明确没有，状态记 `done`；有失败就记 `try_later`。模型补全候选正是靠这个 `done` 状态挑出来的。
- **digest：** 包含 ExternalGroupID、规范化的标题和艺人名、当前介绍的等级、来源和依据、插件摘要、屏蔽标记、providers 摘要。

## 6. 读取、界面、Subsonic、管家（阶段 A）

- **读取：**
  - `catalog/projection.go:88` 的 `ReleaseDetail` 加 `description`：`{text, lang, source, source_url, license, license_url, citations}`，没有时为 null。手动行的 source 为 `manual`。
  - 由 `provenance.go:134` 的 `LoadReleaseDetail` 读取。
- **写接口：**
  - `PUT /api/v1/releases/{id}/description`，body 为 `{expected_revision, text, lang}`；
  - `POST /api/v1/releases/{id}/description/reject`，body 为 `{expected_revision}`；
  - 两者都要求 Idempotency-Key。
- **前端：**
  - 把 artists 下的 media-popover、media-icon-button、source-glyph、citation-rows，以及 `artist-media-source.ts` 中与艺人无关的部分，挪到 `frontend/src/shared/ui/media-text/` 和 `shared/api/media-text.ts`，艺人改为引用共享模块。
  - 新组件 `features/catalog/components/album-description.tsx`，写法照 `artist-bio.tsx`：折叠 3 行，来源浮层显示来源、许可和引用；管理员可以编辑，或点“介绍不对”。
  - 只显示当前所看版本的介绍。位置按界面设计稿定，候选是 `album-header.tsx` 的 hero 之下，或 `album-detail-view.tsx` 曲目区之上；先出预览给 qlqq 看。
- **Subsonic：**
  - `protocol.AlbumInfo` 加 `Notes`（xml 为 notes，json 为 notes）。
  - `getAlbumInfo` 和 `getAlbumInfo2` 收到的是组 id。先取代表版本（规则同 `browse_albums.go` 的 Representative）的介绍；代表版本没有时，回退到组内其他可见版本中按同一排序的第一条介绍。
  - notes 用纯文本。
- **管家 api 工具：**
  - 在 `steward/apitools/endpoints.go` 加 `update_release_description` 和 `reject_release_description`；
  - 新增页面常量 `pageAlbum`；
  - `preview_labels.go` 的能力标签加上 `album_description`。

## 7. 插件能力（阶段 B）

- **ABI：** `plugins/source.go` 照 `ArtistBio`（:251）写。
  - 函数 `album_description`，输入 `{release_group_mbid, release_mbid, album_id, title, artist, lang}`。
  - 输出 `{text, lang, source_url, external_id, license?, license_url?, title?, artist?}`。
- **校验：**
  - 拒绝含 NUL 的输出；lang 必须等于请求的语言；文本经过 `BioText`；source_url 必须是 http(s) 且不超过 2048。
  - 没有 MBID 时，必须回显 title 和 artist，且规范化后与本地一致。
- **写入：** source 为 `plugin:<id>`，等级 2。有 MB 依据时 basis 为 (`musicbrainz`, 组 MBID)，否则为 (`plugin`, `plugin:<id>`)。
- **登记：**
  - 后端：`plugins/store.go:97`、`app/app.go:694`。
  - 前端：`features/curation/api/` 下的 `plugins.ts`、`source-order.ts`、`decoders.ts`，以及 `curation-text.ts`。
  - 文档：`docs/plugins.md`、`plugin-contracts.md`、`sources-contracts.md`。

## 8. 模型补全介绍（阶段 C）：艺人和专辑共用

### 候选

由管理员手动启动，或在单个页面点按钮，不随整理自动开跑。候选按类型分：

- **发行：** 同时满足：
  - 可见；
  - 手动表和外部表里都没有它的介绍；
  - 它的 `album_description` 工作状态为 done，并且不在 needs_work、pending 或 try_later 中；
  - 不在模型补全屏蔽里；
  - 标题和艺人名不是占位值。
- **艺人：** 同时满足：
  - 是在库的主署名艺人（规范艺人）；
  - 手动简介和外部简介都没有；
  - `artist_media` 工作状态为 done；
  - 不在模型补全屏蔽里。

### 单个入口

- 艺人页、专辑页各有一个“模型补全”按钮，只有满足候选条件时才可用。
- 状态 DTO 与 `artist_web_search.go` 相同：configured、can_start、can_stop、queue、usage、state。

### 上限

都是常量：
- 每项最多 8 次工具调用、40,000 token；
- 每轮最多 400 次工具调用、2,000,000 token。

整轮触线时停止，原因为 `run_limit`；单项触线时搁置这一项。现有的共享每日预算仍然生效。

### 调度

- `curation/model/queue.go` 新增 `TaskKind DescriptionModel`。
- `model_queue.go` 的就绪条件加上 `kind IN ('release_description','artist_description')`，并按 generation 关联到 `curation_description_model_queue`，要求 state='running'。
- `scheduler.go` 的预算分支改成按“联网类任务”判断；ArtistWeb 和 DescriptionModel 各取自己的上限，DescriptionModel 同时累加队列表的 `run_*`。
- `app/curation_model.go`：
  - 只放行 `web_search`、`fetch_page`、`submit_description` 和 `shelve_pending_item` 四个工具；
  - StepLimit 约 25；
  - `EvidencePage` 和 `webEnabled` 放开到这个任务。

### 工具 `submit_description`

- **输入：** `{item_id, text, lang, citations: [{url, title}] 1..5}`。text 为 20–4000 字，通过 `PlainText` 校验。
- **程序核对：**
  1. 待定项是本 actor 领取的，kind 为 `release_description` 或 `artist_description`。
  2. 每条引用的 URL 都在本项的 `web_search` 结果或 `fetch_page` 记录里出现过。不允许编造引用，所以这条不走“先写入、标待核实”，直接拒绝。
  3. 至少一条引用的页面经 `EvidencePage` 抓取后，包含专辑标题和艺人名（专辑），或艺人名（艺人）；规范化后用子串比较。抓取遵守 `egress.PublicOnly`。
- **核对不通过：** 返回原因让模型重试，次数受单项上限约束；模型做不到就搁置。
- **写入：**
  - 专辑调用 `ApplyReleaseDescription`；艺人调用 `ApplyArtistBio`。
  - 艺人这边要把校验从“需要已领取的 `artist_identity`”放宽到也接受 `artist_description`（`curation/artist_media.go:212-228`）。
  - source 为 `web_search`，external_id 为 `"release"` 或 `"artist"`，引用存入 citations。
  - 等级为 1，之后开放来源取到时会自动替换。
- **撤销：** 写屏蔽，之后这一项不再进入模型补全候选。

### 提示词与界面

- **提示词：** 由主代理亲写。实现者只在 `backgroundPrompt(kind)`、`applyTaskPrompt` 和首条消息 `firstMessage` 里留占位，以及程序拼接的输入字段：
  - 专辑：标题、艺人、年份、类型、曲目数、厂牌、组 MBID、已知外部链接、语言优先级、剩余额度；
  - 艺人：名称、别名、代表专辑、已知外部链接、语言优先级、剩余额度。
- **HTTP：**
  - `GET/POST /api/v1/releases/{id}/description-model`
  - `GET/POST /api/v1/artists/{id}/description-model`
  - `GET/POST/DELETE /api/v1/admin/curation/description-model`
- **管家工具：** 加上对应的 get 和 start 工具，以及队列的 get、start、stop 工具。
- **界面：**
  - 后台队列加一行 `description_model`；
  - 队列启停放在后台队列区；
  - 单个按钮放在介绍的浮层，或管理员菜单里。
- **README：** 第 163 行改为反映新的行为，并补上专辑介绍。

## 9. 风险与取舍

- **两个队列共用 generation 字段：** 每一处按 generation 关联的 SQL 都要按 kind 区分。阶段 C 合入前要重跑艺人联网的回归用例，确认艺人队列没坏。
- **模型写的文字：** 只能核对“引用确实搜到过、页面上有这个名字”，核对不了细节对错。控制手段是：等级最低（开放来源一来就被替换）、可撤销、撤销后屏蔽、界面上标明来源是网络搜索并列出引用。
- **TheAudioDB 中文字段：** 未经实网核实，以实现者的报告为准。
