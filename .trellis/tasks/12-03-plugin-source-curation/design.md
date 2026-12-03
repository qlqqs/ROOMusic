# 设计：整理链接入插件音乐源

决定编号 D1–D12 见 [prd.md](prd.md)。本文写边界、合同、数据流、迁移与兼容。各子任务按节号引用。

## 1. 结构总览

| 角色 | 由谁提供 | 做什么 | 子任务 |
|---|---|---|---|
| 识别源 | MusicBrainz（不动）；插件的 `album_search`、`album_tracks`、`track_search` | 认出专辑或散曲，建对应、补空缺 | A、I |
| 资源源 | Cover Art Archive、LRCLIB；插件的 `cover_art`、`lyrics`，以及识别结果里的封面与歌词编号 | 跟着对应精确取；有回显才算核对过 | A、M |
| 取值 | 字段层的外部层 | 多个外部来源按识别先后取值 | O |
| 收尾 | 外部匹配列表、元数据问题列表、管家 | 所有来源都没认出的进列表；管家查插件候选、选定写入 | I、M |

```text
扫描 → 模型修正 → MB 识别（release 队列）
                    ├─ 已匹配 ───────────────────────────────┐
                    └─ 未匹配 / 有冲突 / MB 未启用             │
                         → 插件识别（plugin_release 队列）    │
                              ├─ 某个插件认出 ────────────────┤
                              └─ 都没认出 → 外部匹配列表 → 管家 │
                                                              ↓
                                      封面、歌词、艺人资料队列（跟着对应取）
```

边界不变：
- 插件只给候选，宿主核对后写入。
- 写入只经 `curation.Writer`，人工修正优先，每条写入可撤销。
- Extism 类型只出现在 `plugins/runtime`。
- 插件对应不进入任何结构操作（D1）。

## 2. ABI 扩展（子任务 A）

### 2.1 新增能力

能力名用 `album_*`，对插件作者更直观，也不与内置的 `release_lookup` 混淆。

**`album_search`**
- **输入**：
  - `title`：必填。空白时返回 1，不出站。
  - `artist`：可选。
  - `track_count`：0 表示未知。
  - `limit`：1–50，缺省 10。
- **输出**：`{total, total_known?, complete?, items}`。每条专辑摘要的字段：
  - **必填**：`external_id`（具体版次的稳定编号）、`title`、`artists`、`source_url`。
  - **可选**：`artist_credits`、`total_tracks`、`year`、`release_date`、`release`、`artwork`、`cover_url`、`raw`。
  - 其中 `release` 沿用 `track_search` 候选的发行对象：版次说明、地区、厂牌与目录号、条码、类型、碟摘要、组。
  - 字段语义与 `track_search` 候选的同名字段一致，解码函数复用 `backend/internal/plugins/track_candidate.go`。
- **逐条校验**（D9）：不合格的条目丢弃并计数，其余照用；顶层结构错才整次失败。

**`album_tracks`**
- **输入**：
  - `album_id`：必填，来自同一插件的 `album_search` 或 `track_search`。
  - `cursor`：省略表示首页。
  - `limit`：每页曲目行数，缺省 200。
- **输出页**：
  - 页头：`album_id`（须与输入相同）、`total_discs`、`total_tracks`、`next_cursor`、`complete`、`source_url`，以及可选的 `artwork`。
  - `media[]`：每碟有 `position`、`title`、`format`、`track_count`、`disc_ids` 和有序的 `tracks[]`。
  - 曲目行沿用候选字段：`external_id`、`track_number`、`track_number_text`、`title`、`artists` 或 `artist_credits`、`duration_ms` 或 `duration_seconds`、`recording`、`isrcs`、`works`、`lyric_refs`。
- **整页校验**（D9）：任一行不合格，整页作废。
- **读取**：宿主按游标读到 `complete`，最多 4 页。
  - 读不全的曲表不做整版吻合判定，只能用于部分覆盖判定；与 MB 的“列表可能被截断时拿不准”一致。

### 2.2 旧能力的可选字段（D4）

| 能力 | 新输入（可选） | 新输出（可选回显） | 宿主怎么用 |
|---|---|---|---|
| `lyrics` | `track_id`：插件曲目编号；`lyrics_id`：曲表里 `lyric_refs[].external_id` | `title`、`artist`、`duration_seconds`、`track_id` | 回显的编号与请求一致 → 精确；否则用三项回显按 LRCLIB 规则核对（`candidateLyrics`）；没有回显 → 照写并标“插件资料未核对” |
| `cover_art` | `album_id`：插件专辑编号 | `title`、`artist`、`album_id` | 回显 `album_id` 与请求一致 → 精确；否则专辑名、艺人按放宽比对核对；没有回显 → 照写并标未核对 |

- 宽松解析输入的插件不受新输入字段影响。
- 新输出字段可省略，所以旧插件在新宿主上照常可用。
- 带回显字段的新插件在旧宿主上会被严格解码拒收，文档写明最低版本。

### 2.3 宿主侧

- `sources` 包增加：
  - 窄接口 `AlbumFinder`：`SearchAlbums(ctx, AlbumQuery) (AlbumSearchResult, error)`、`AlbumTracks(ctx, albumID, cursor string) (AlbumTracksPage, error)`；
  - 读整张曲表的助手，转成 `sources.Release`（`Media`、`Tracks`、`Complete`），供结构判定直接使用。
- 插件适配器实现 `AlbumFinder`。需要同步加两项能力的地方：
  - `supportedCapabilities`、预检；
  - `curation.Sources` 的按能力取用（`PluginIDs`、带闸门的查找）；
  - 前端 `PLUGIN_CAPABILITIES` 与能力说明文字。
- 运行时（R2）：
  - 先给 `runtime.Engine.Call` 写基准测试，量化每次重建编译模块的耗时；
  - 收益明显时，按插件编号加 SHA-256 缓存已编译模块，每次调用只新建实例；
  - 插件替换、删除或文件哈希变化时，丢弃缓存。

### 2.4 文档与示例

- `docs/plugins.md`：
  - ABI 表加两项能力与旧能力的可选字段；
  - 新增两份字段定义 JSON Schema 与样例；
  - 写明首个支持的版本；
  - 编号长度按字符（D8，属子任务 S，文档可一并改）。
- `track-nested-demo` 加 `album_search`、`album_tracks`（合成数据），给识别测试用。
- `lyrics-demo` 加回显字段；另保留一个不回显的测试用例，用来验收“未核对”路径。

## 3. 插件识别（子任务 I）

### 3.1 何时进队列（D2、D7）

新增队列主题 `plugin_release`：迁移放开 `curation_work_states.subject` 的检查，`ProgramQueueSubjects` 加一项。

一张发行同时满足以下四条时进投影：
1. 可整理：在 `curation_eligible_releases` 里，不是播客或有声书。
2. MB 的 `release` 主题结论是未匹配或有冲突，或 MB 未启用；且任何来源都还没有 `matched` 结论。
3. 至少一个启用的插件声明了 `album_search`（专辑名查专辑），或声明了 `track_search`（曲名反查、散曲）。
4. 输入摘要变化。摘要由三部分组成：
   - 发行的识别摘要；
   - 启用识别插件的“编号 + SHA-256”有序列表；
   - `PluginMatchRuleVersion`。

MB 后来认出（例如 90 天重查）时，已有的插件对应保留，显示按第 5 节 MB 在前。

### 3.2 三条路（D7）

按识别先后依次问插件；某个插件认出就停，后面的插件不再问。

| 路 | 准入 | 调用 | 判定 |
|---|---|---|---|
| 专辑名查专辑 | 专辑名、艺人都是真实值，与 MB 准入一致（含修正层的值） | 调一次 `album_search(title, artist, track_count)`；零结果时去版本后缀再查一次。按碟数、曲数在本地筛选，读至多 3 张的 `album_tracks` | 复用 MB 名字查询的结构判定 |
| 曲名反查专辑 | 专辑名是占位或艺人缺失，且至少两首曲名是真实值 | 对两首调 `track_search(title, artist?, duration)`，取两首共同的 `album_id`，读它的 `album_tracks` | 同上，按整张曲表核对 |
| 散曲 | 散放单曲，曲名与艺人是真实值 | `track_search(title, artist, duration)` | 按标题、艺人、时长筛，恰好一个通过就建曲目级对应；多个通过不建（第一版不建艺人对应） |

**结构判定**复用 MB 名字查询的规则：
- 严格线、硬线与软差异；
- 一首离群、多碟拼一碟；
- 部分覆盖；
- 两首曲名全不相同、两套文字都不同时的反证。

结构判定在 `program` 包内做成与来源无关的函数，输入为 `sources.Release`。如果 MB 路径里有写死来源的判定，抽出时保持 MB 行为不变，并用现有测试对照。

**多版本**：
- 多张都通过且同属一个组：认其中按候选顺序的第一张，标版本存疑，只补封面、年份、流派与专辑艺人（D13）。
- 不同组或没有组：记冲突。

**调用上限**：每个插件每张发行至多 8 次调用（搜索 2 次、反查 2 次、曲表 4 页）。用完仍未定的记冲突 `request_limit`。

**出错**：
- 插件返回 2、超时或来源暂停：该插件这一项稍后重试，接着问下一个插件。
- 后面的插件认出就结束。
- 都没认出又有插件待重试：整项稍后重试，下次只问待重试的插件。
- 插件输出整体结构错：该插件这一项记 `query_error`，接着问下一个。

### 3.3 写什么（D1、D3）

- **对应**：写入 `external_links`，`source='plugin:<id>'`。
  - 专辑：`object_type='release'`，`external_id` 为插件专辑编号。
  - 曲目：`object_type='track'`，`external_id` 为插件曲目编号。
  - 迁移把 `external_links.source` 的检查放开为 `^[a-z0-9._-]{1,64}$` 或 `^plugin:[a-z0-9-]{3,40}$`。
- **字段**：认到具体专辑时，按 D3 的字段集只补空缺。部分覆盖或版本存疑时，只补封面、年份、流派与专辑艺人（D13）；MB 组级仍只补封面与年份。
  - 写入经 `curation.Writer`，`Source{Kind:"source", Provider:"plugin:<id>", WriterLevel: LevelProgramExternal}`。
  - 依据写“<插件名> 专辑 <编号>，依据结构核对”。
- **快照**：规范化后的 `album_tracks` 结果存进 `external_snapshots(source, 'release', album_id, 'album_tracks')`。
  - 字段行记快照编号；对应撤下时字段随之撤下，沿用快照字段规则。
- **结论**：写入 `curation_release_match_results(release_id, 'plugin:<id>')`，状态为 matched、unmatched 或 conflict。
- **实现**：新写入路径单独成文件，复用字段推导与写入器，不在 MB 的 `planMatch`、`writeMatch` 里加分支。
- **D1 的范围**：不建艺人对应，不触发归组、艺人合并、整张并入，不写 `curation_match_names`。

### 3.4 读外部对应的旧逻辑限定来源（R5）

插件对应和 MB 对应写进同一张表后，下列读取要逐处确认来源范围：MB 专有的补 `source='musicbrainz'`；与来源无关的确认对插件对应同样成立。审计结果写进整理合同。

- **限定 MB**（D1）：
  - `backend/internal/catalog/governance/release_merge.go:135`
  - `backend/internal/curation/release_merge_evidence.go:121`
- **随认领迁移**（插件对应也跟着迁移）：
  - `backend/internal/catalog/governance/claims.go:38`
  - `backend/internal/catalog/governance/claim_link_dependencies.go:32`
- **逐处判断**：
  - `backend/internal/curation/match_results.go:67,169`
  - `backend/internal/curation/unlisted.go:28`
  - `backend/internal/curation/match_dismissal.go:64-65`
  - `backend/internal/curation/external_link_revert.go`
  - `backend/internal/curation/model_link_withdrawal.go:23`
  - `backend/internal/curation/snapshot_fields.go:21`
- **重扫删除**（对所有来源成立）：`backend/internal/catalog/ingest/replaced_sources.go:31,110-120`。
- **不受影响**：读艺人类对应（`object_type='artist'`）的地方，因为第一版插件不写艺人对应。

### 3.5 列表与界面（D5）

- 未匹配、有冲突两个列表加条件：该发行没有任何来源的 `matched` 结论。计数、交给管家的范围随列表一起变。
- 专辑详情的识别结论按来源分行，补插件名和平台标签。
- 自动整理页的进度多一行“插件识别”。

### 3.6 升级与重查

- `PluginMatchRuleVersion` 升级或插件 SHA-256 变化时，该插件的未匹配、有冲突项重新排队；先用快照重判，只对结论会变的再请求。已匹配的不重查，因为编号稳定。
- 未匹配的 90 天重查一次，与 MB 一致。
- 插件停用或删除时，已写入的保留，可按来源整批撤销。这是现有规则。

## 4. 资源与管家（子任务 M）

### 4.1 封面（D11）

- `artworkGap` 的条件从“有 MB 对应”改为“有任一来源的对应”；没有对应的仍不找封面。
- **有插件对应的发行**：
  1. 先用识别快照里的封面：`artwork[]` 中发行作用域的正面图，或 `cover_url`。它来自结构核对过的结果，算精确。
  2. 没有时，再按第 5 节的先后问 `cover_art(album_id, title, artist)`。
- **有 MB 对应的发行**：沿用现有顺序（Cover Art Archive → 插件），插件结果按 D4 用回显核对。

### 4.2 歌词

- 曲目有插件对应、快照里有 `lyric_refs` 时，调 `lyrics(lyrics_id, track_id, …)`；回显的编号一致算精确。
- 其余按名字查，即现有流程；来源按第 5 节的先后，按 D4 核对。

### 4.3 插件资料未核对（D4）

- **类别**：新问题类别 `plugin_unverified`，迁移放开 `catalog_attention_items.kind`。
  - 问题键：封面为 `plugin_unverified:artwork`，歌词为 `plugin_unverified:<track_id>:lyrics`。
  - 进元数据问题列表；列表筛选、计数和管家的 `list_release_issues` 都与 `model_unverified` 同等处理。
- **收尾**：
  - 网页和管家的“核对”等于保留。
  - 撤销走现有外部封面、外部歌词的撤销。
  - 拿不准时保留并写理由，管家必须收尾。
- **用途限制**：待核实的资料只显示，不作任何识别依据。

### 4.4 管家查插件、选定写入（D12）

- **查候选**：新管理接口 `GET /api/v1/admin/curation/releases/{id}/plugin-candidates?source=plugin:<id>&title=&artist=`。
  - 用本地有效的名字（可覆盖）调 `album_search`；
  - 返回候选，并附本地与候选的碟数、曲数对照。
  - 按管理接口清单自动成为管家的延迟具名工具。
- **写入**：`match_release_external` 增加 `source` 参数，取 `musicbrainz` 或已启用的 `plugin:<id>`。
  - 插件来源时读 `album_tracks`，按“管家选定的不核对结构”写对应与字段，按碟号、曲序对位写曲目级；
  - 随后封面、歌词按 4.1、4.2 跟进。
- **技能**：`admin-queues`、`album-curation` 补插件候选的用法。
- **不做**：网页上点选插件候选的界面不在第一版。

## 5. 来源先后（子任务 O，D6）

- **存储**：新表 `curation_source_order(capability, source, position)`。
  - 能力取 `identification`、`cover_art`、`lyrics`、`artist_image`、`artist_bio`。
  - 默认：内置来源在前，保持各能力原有顺序；插件按安装顺序。
  - 识别里 MB 固定第一、不可移动。
  - 新装的插件追加到末尾，删除插件时移除。
- **接口**：
  - `GET /api/v1/admin/curation/source-order`；
  - `PUT /api/v1/admin/curation/source-order/{capability}`：提交完整的有序列表，带版本号，防止并发覆盖。
- **使用方**：
  - `mediaFallback`（封面、歌词）、艺人图文、插件识别里插件之间的先后；
  - 字段层外部层的排序：`fieldresolve` 的 `selectRows` 改为按识别先后排，字母序只在同序时兜底。
  - 先后变化时，刷新那些同一字段有两个以上外部来源值的发行。
- **界面**：外部源设置页每种能力一组。
  - 行内用上移、下移图标按钮，提示与读屏名写明“上移 <来源名>”“下移 <来源名>”；
  - 识别组里 MB 显示锁定图标。

## 6. 小修（子任务 S）

- **编号长度按字符（D8）**：
  - 改 `backend/internal/plugins/track_candidate.go:10` 的 `externalID`；
  - 改 `backend/internal/plugins/source.go` 里 `label(r.ID, 128)` 与 `credit()` 的编号检查，统一按字符计；
  - `docs/plugins.md`、`.trellis/spec/backend/plugin-contracts.md` 改为“128 个字符”。
- **前端清单解码**：`frontend/src/features/curation/api/plugins.ts:15-16` 去掉上游 16 个、密钥 8 把的上限，与后端一致（后端只限清单整体 64 KiB）。
- **启动容错**：
  - `plugins.Open` 读到解析失败的插件记录时，把该插件标为停用、原因 `invalid_manifest`，其余照常加载；
  - 接口与前端解码接受新原因；
  - 迁移视 `source_plugins.disabled_reason` 是否有约束而定。

## 7. iTunes 示例插件（子任务 T，D10）

- **位置**：`backend/plugins/examples/itunes/`，独立 Go 模块，构建方式与现有示例相同。
- **能力**：

| 能力 | 用的接口 | 说明 |
|---|---|---|
| `album_search` | `search?entity=album&media=music&country=…` | |
| `album_tracks` | `lookup?id=…&entity=song` | 一页给全 |
| `track_search` | `search?entity=song` | |
| `cover_art` | `lookup` | 取 `artworkUrl100` 换成大图尺寸；回显 `album_id`、标题、艺人 |

- **上游**：
  - 接口 `https://itunes.apple.com/`，`min_interval_ms` 3000（官方约每分钟 20 次）；
  - 图片 `https://is1-ssl.mzstatic.com/image/thumb/` 至 `is5`，图片地址须落在声明的上游前缀内。
- **地区**：
  - 按查询文字选商店：含假名查 `jp`；只含汉字先查 `tw`、无结果再查 `jp`；其余查 `us`。`cn` 商店没有音乐目录（2026-12-03 实测，见 iTunes 子任务 smoke.md）。
  - 每次调用至多问两个商店，具体按实测命中率定。
- **字段映射**：
  - 照实填：`trackTimeMillis` → `duration_ms`，以及碟号、曲号、曲数、发行日期、流派。
  - 版权行不当厂牌。
  - 没有条码和歌词。
- **条款**：实施时核对 Apple 搜索接口的使用条款，写进插件说明。它是示例，不内置。
- **生产验收**：I、M 合入并部署后，在本机生产实例安装启用，用真实目录观察。门槛定在定向样本上，全量只报数字。

## 8. 迁移、兼容与回滚

- **迁移编号**：从 0149 起，谁后合入谁取 main 当前值加一；合入前通知共用主仓库的会话。
  - 每个迁移带回退 SQL。
  - 加迁移时同步更新诊断样本里的 `migration_version`。
- **预计迁移**：

| 子任务 | 迁移内容 |
|---|---|
| I | `external_links.source` 检查放开 `plugin:`；`curation_work_states.subject` 加 `plugin_release` |
| M | `catalog_attention_items.kind` 加 `plugin_unverified` |
| O | 新表 `curation_source_order` |
| S | 视 `source_plugins.disabled_reason` 有无约束而定 |

- **兼容**：

| 组合 | 行为 |
|---|---|
| 旧插件 + 新宿主 | 照常安装调用；没有回显的歌词、封面照写并标未核对；没有新能力的插件不参与识别 |
| 新插件 + 旧宿主 | 声明新能力的包在预检被拒；带回显字段的输出被拒；文档写明最低版本 |

- **回滚**：各子任务可独立回退代码；插件写入的数据按来源整批撤销。

## 9. 效率

- **流水线**：MB 与插件识别各一条队列，MB 出结论后插件队列马上能领到这一项；MB 每秒 1 次的限速卡不住插件。
- **调用上限**：每个插件每张发行至多 8 次调用；每次调用控制在一两个上游请求内，多步由宿主串起来，避免 10 秒预算被限速等待吃光。
- **快照重判**：插件升级或规则升级时，先用快照重判，不重新请求。
- **编译复用**：已编译模块按插件版本复用，见 2.3。

## 10. 验证策略

- 仓库测试全用合成数据：模拟上游加示例插件。真实文件和真实服务的响应不进仓库。
- 每个子任务只跑：
  - 改动包的单测；
  - 用 `ROOMUSIC_TEST_RUN` 收窄的定向集成用例；
  - 依赖门禁 `TestPackageDependencyDirections`。
  
  不跑整套集成测试，也不跑前端全套测试。
- 新接口和新取值要录接口样本，包括暂停、异常状态，并过前端契约测试。
- 生产验收见第 7 节，只在定向样本上设门槛。
