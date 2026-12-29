# 管家运行时合同：工具

> 从[管家运行时合同（C2–C10：对话、MCP、治理、审查、联网与后台运行）](./steward-runtime-contracts.md)拆出，章节编号不变。

## 管家通用接口工具

取值固定的工具参数必须在 `input_schema` 中声明 `enum`，取值来自后端同一份定义。

对话注册表从 `steward/apitools.Endpoints` 装配具名接口工具。`Deferred` 工具参与身份复查和执行，不进入每步的模型工具定义。`find_api` 按页面、用途、工具名和参数检索，最多返回 20 项。`call_api{tool,input}` 在保存助手消息、调用记录和发送步骤事件前解包。对话执行记录使用真实工具名，发给模型的当轮与历史调用统一包回 `call_api`，沿用原 `call_id`。正常调用保留协议原块。模型填写用户字段时丢弃该消息的协议块，仅重放脱敏后的内容；Messages 在缺少原块的工具续轮关闭自适应思考，下一条用户消息恢复配置的思考强度。工具输入使用清单声明的字段，模型不能填写用户字段。

管理员优先使用专用工具。`list_api_routes` 分页列出主路由的方法、路径和处理函数。清单与通用调用共同使用 `apitools.ClassifyRoute`。可用具名接口返回 `tool`，拒用项返回 `exclusion`；两者均缺省时，`api_get` 直接读取，`api_request` 经敏感方案确认后写入。执行按当前身份在主 ServeMux 重新匹配。JSON 响应屏蔽凭据，非 JSON 响应只给状态、类型和长度。

受保护的会话写入按路径家族拒用。目录浏览与全局诊断导出的读取项标记为 `ModelSafe=false`，清单给出拒用理由。单专辑诊断报告 `GET /api/v1/admin/diagnostics/release-groups/{id}` 适用通用读取。诊断 SQL 使用独立只读账号，文件诊断的绝对路径限定在实例数据目录和部署目录。完整边界见 [ADR 0005 第 3 节](../../../docs/architecture/adr/0005-steward-data-and-egress.md)。

同时接受 `page` 和 `page_size` 的具名读取接口，结果超过 64 KiB 时自动缩页（`apitools` 的 `fitPage`）。页长逐次减半，除不尽原偏移时再减到能整除，新页始终从原页首项开始。先按首次结果里各项的字节数算出哪一档放得下，直接用这一档重新读取，一般只重查一次，仍超出时继续减半。返回的 `pagination` 是实际页码与页长。缩到单项仍超出时，`api_list_conflicts` 与 `api_get_match_candidate` 返回 `result_too_large`，其余按通用规则截断。

后台整理和后台调查各用独立注册表。调查从对话工具中自动选取 `ScopeRead`，另加入 `file_issue_report`。个人范围的 `find_api` 和 `call_api` 即使标记为 `ReadOnly` 也不进入调查；每次预览和调用仍检查身份与可用条件。

写工具沿用 shared 预览。方案项、预览和开始／结束事件提供 `label`、`sensitive`、`user_fields`；预览另有 `summary`。会话详情的 `messages[].tool_calls[]` 仅对延迟工具按当前注册表补上 `label` 和布尔值 `sensitive`。用户字段为 `{name,label,secret,optional?}`。确认接口的 `user_values` 以方案项 ID 和字段名索引，只在当前执行请求内传递。可选字段省略表示沿用原值，显式提交空串表示清除密钥或代理密码；不写入管家数据库、模型历史、日志或事件。已批准项恢复时若填写值已失效，记为失败并要求重新发起。

具名写接口的过程记录使用静态动作 `Definition.Label`。方案卡使用 `Preview.Label`，默认取清单里的 `Action`。外部来源、客户端接入、匿名统计、成员状态、重复艺人提醒和定时扫描按布尔输入显示具体决定，参数中省略该开关。恢复提醒使用 `revert` 图标，定时扫描仅在开启时显示时间；缺少开关时沿用静态预览。描述及 `find_api` 的检索和返回沿用 `Summary`。预览快照与方案项可带 `icon`（动作图标键）、`params`（按显示顺序排列的 `{label,value}` 字符串对）、`statement`（理由正文）。旧快照缺少这三项时按原字段投影，方案摘要仍只由执行输入决定。

普通接口方案使用空的 `changes`。预览通过 app 注入的 `Names.Name(ctx, kind, id)` 读取目标名称，读不到或查询失败时显示接口的 `Page`。引用参数只显示查到的名字，内部编号、版本校验、游标、令牌和依据摘要不进入卡片。参数按中文名、枚举译名、产品名和“开／关”展示，复杂值仅投影可读文字。用户填写项只来自 `user_fields`。`api_adopt_musicbrainz_name` 的目标、旧值、新值和采用结果继续取专用预览。独立审查通过 `ReviewPreview` 重读字段证据。

敏感工具仅由用户在方案卡确认，禁止会话免确认、operator 直执和审查代批。MCP 在列举和直接调用时均排除敏感工具、延迟工具及目录入口 `find_api`、`call_api`。每个具名接口调用同一 ServeMux 的已登记模式，以方案项幂等键提交请求；非 2xx 保留接口错误码与消息。按清单逐路径打码后才写入结果。数组项可按字段值匹配，如 `fields.field=lyrics` 遮盖歌词行；来源证据原文也不进入模型历史。恢复时若从业务操作表对账，只回传 `operation_id`。备份保留规则使用 `set_backup_retention`；成员写入在预览和执行前检查目标身份。

## 2. 工具合同

```go
type Role string   // RoleMember = "user"（成员与管理员都满足）、RoleAdmin = "admin"
type Scope string  // ScopeRead = "read"、ScopePersonal = "personal"、ScopeShared = "shared"
type Caller struct{ User identity.User; Source string; SharedExecution bool; ConversationID, PlanID, Mode, TokenID, IdempotencyKey, RequestID string } // 所有字段由后端入口提供
type Handler func(ctx context.Context, caller Caller, input json.RawMessage) (json.RawMessage, error)
type Definition struct {
    Name, Description string
    Input, Output     json.RawMessage // JSON Schema 对象
    MinRole           Role
    Scope             Scope
    Revertible        bool
    Untrusted         bool            // 输出含标签、文件名等不可信文本
    HideRoleDenied    bool            // 身份不足时按读取目标不可见返回 not_found
    MaxOutputBytes    int             // 只读工具可提高输出上限，零值沿用 64 KiB
    Available         func(context.Context, Caller) bool // nil 表示始终可用，列表与调用均检查
    Preview           func(context.Context, Caller, json.RawMessage) (Preview, error)
    Handler           Handler
}
type Result struct{ Output json.RawMessage; Truncated, Untrusted bool }
```

| 入口 | 行为 |
| --- | --- |
| `Registry.Register(def)` | 只在启动时串行调用。拒绝：空名称、重名、`MinRole`/`Scope` 非上述取值、`Handler` 为空、两个 schema 任一不合规。失败不改注册表 |
| `Registry.ListContext(ctx, caller)` / `List(caller)` | 按名称排序返回 MinRole 与 Available 允许的定义副本（不含 Handler、Preview、Available）；List 使用后台上下文，不按范围过滤 |
| `Registry.Invoke(ctx, caller, name, input)` | 依次：查工具 → 按 `caller.User` 重新鉴权并检查 Available → 范围为 `read`/`personal`，或后端已许可执行的 `shared` → 输入是合法 JSON 且符合输入 schema → `ctx` 未取消 → 执行 → 输出必须是合法 JSON → 截断 |

schema 子集（输入、输出都按此编译，出现其他关键字注册失败）：`type`（`object/array/string/number/integer/boolean/null`，单个字符串）、
`description`（文字说明）、`anyOf`（至少满足一个分支）、`properties`、`required`（不重复的字符串数组）、`additionalProperties`（只接受 `false`，省略表示允许）、`enum`（非空、不重复）、
`items`、`maxItems`（按数组元素计）、`minimum`、`maximum`、`minLength`、`maxLength`（按 Unicode 字符计）。数值用精确有理数比较，长度与元素数量上限须为非负整数。
`Invoke` 只校验输入；输出 schema 只在注册时编译，输出是否符合由处理器负责。

调用错误（`*tool.Error{Code, Tool, Message}`，`errors.As` 识别；处理器返回的其他错误保留原错误链）：

| `Code` | 常量 | 含义 |
| --- | --- | --- |
| `tool_not_found` | `CodeNotFound` | 没有这个工具 |
| `permission_denied` | `CodePermissionDenied` | 当前用户不满足最低身份 |
| `tool_scope_unsupported` | `CodeUnsupportedScope` | shared 工具没有确认预览能力且当前未获执行许可 |
| `approval_required` | `CodeApprovalRequired` | shared 工具尚未取得后端执行许可 |
| `validation_failed` | `CodeInvalidInput` | 输入不是合法 JSON 或不符合输入 schema；处理器内的 UUID、搜索词校验也用这个码 |
| `not_found` | `CodeTargetNotFound` | 处理器要读取的对象不存在或不可用，可附本次调用已经校验的 `MissingTargetIDs` |

单个结果的 JSON 编码默认最多 64 KiB。`read_library_file` 以 416 KiB 为上限，容纳 64 KiB 文本原文解码及 JSON 转义后的完整内容。
超出工具上限时，`Output` 改成承载原 JSON 文本前缀的 JSON 字符串，按 UTF-8 字符边界截断，转义后的总长不超过上限。
同时设置 `Truncated = true`，此时输出形状变为字符串。只有 `ScopeRead` 的定义可以配置 `MaxOutputBytes`，最小为 64 KiB。

### 新增一个工具

1. 在拥有该数据的业务包下的 `stewardtools` 子包里写 `tool.Definition`，处理器只调用本能力已公开的服务层或读取方法，不直接查别的能力的表。
2. 输入 schema 只用上面的子集，写 `additionalProperties: false`；分页工具沿用 `page`（1–1,000,000，默认 1）与 `page_size`（1–50，默认 20）。
3. `MinRole` 与对应 REST 读接口的身份要求一致；需要按调用者限定可见范围时用 `caller.User`。
   读取的对象不存在时返回 `&tool.Error{Code: tool.CodeTargetNotFound}`，不要返回裸的业务错误。
4. 输出里不放 ADR 0005 第 3 节排除的字段（绝对路径与挂载位置、歌词、密钥与会话标识、他人的个人数据）；输出含标签、文件名等文字时 `Untrusted: true`。
5. 新的 `stewardtools` 包先在 `app/dependency_rules_test.go` 登记，再在 `app/steward.go` 的 `definitions` 里追加。
6. `Invoke` 鉴权后直接执行 `read` 与 `personal`；`personal` 不经过共享写入确认或 `operations.Run`，三种模式语义相同。
   `shared` 经鉴权进入方案预览或后端许可的直接执行路径。
7. 在同包的集成测试里覆盖最低身份、分页上限与输出不含排除字段，并更新第 3 节的清单。

## 3. 工具清单

[写入文件标签](./tag-writeback-contracts.md)的三个管理员工具只接受明确的发行编号 `release_ids`。`tag_writeback_preview`（`read`）一次预览 1 至 20 个发行的摘要。`tag_writeback_write` 和 `tag_writeback_restore`（`shared`）一次为 1 至 200 个发行启动一个后台运行，均不可通用撤销，助手模式须确认，管家模式转人工。管家不得修改目录授权，或按全库、目录、筛选条件或运行编号发起操作。相关管理路由不得经 `call_api` 调用。

成员可调用 `list_sound_tags`、`find_tracks`、`similar_tracks`、`draft_playlist`。工具的范围、声音可用性、输入输出和错误见[每日推荐与 AI 歌单合同](./recommendation-contracts.md#5-管家只读工具)。

管理员通过 `find_api` 发现 `api_similar_tracks`，用 `call_api` 按 `{type, id, count?}` 调用。该具名工具执行只读的 `GET /api/v1/similar`，返回曲目摘要。参数、结果和错误见[声音相似曲目合同](./sonic-similarity-contracts.md)。

管理员通过 `find_api` 和 `call_api` 使用外部匹配接口工具。`api_list_conflicts` 的可选参数 `state` 从 `apicontract.ConflictStates()` 取值，默认 `open`，`dismissed` 返回理由、时间与可撤销的操作编号。`api_dismiss_match_conflict` 为可撤销写操作，经确认卡提交发行 `id` 和必填 `reason`，收据含 `operation_id`。`scope=release` 对整张发行的全部来源生效，含查询出错的来源，不接受 `source`、`snapshot_id`、`file_digest`；省略 `scope` 时 `source=musicbrainz` 必填，冲突另传当前 `snapshot_id`，未匹配另传 `file_digest`。

`match_release_external` 供管理员在聊天和 MCP 中使用，`ScopeShared`、`Revertible: true`、`Untrusted: true`。`source` 缺省为 `musicbrainz`，使用 `release_id`、`entity`（`release` 或 `recording`）和 `mbid`。选插件专辑时传 `source=plugin:<id>`、`release_id`、`entity=release` 和 `external_id`，编号保留大小写，上限 128 个字符。预览展示插件来源和候选资料；确认后按相同碟号、曲序写入能对位的曲目，受治理操作可撤销。两种来源均可带展示依据 `basis` 和改法 `outcome`。聊天沿用 C6/C7 确认策略，MCP 读写令牌直接执行。预览显示目标版本资料、层级及可补的空字段；结果含 `level`、`operation_id`、`operation_ids` 并提示“署名、封面等稍后自动补齐”。后台整理使用单独注册表。核对、拒绝码和幂等收据见[管理接口合同第 7.2.1 节](./curation-admin-contracts.md#721-忽略与点名)。

原有 16 个曲库工具，全部 `Scope: read`、`Revertible: false`、`Untrusted: true`，输出 schema 都是 `{"type":"object"}`。
“分页”指接受 `page`、`page_size`。所有 `id` 是 36 字符的 UUID（处理器再校验格式并转小写）。

| 工具 | 最低身份 | 参数（* 必填） | 调用的读取方法与输出 | 相对 REST 去掉或收窄的内容 |
| --- | --- | --- | --- | --- |
| `search_library` | 成员 | `type`*：`albums/tracks/artists`、`q`（≤ 200，无 `where` 时必填）、`where`、分页 | 关键词用 `Search`；`SearchFiltered` 另给每项 `matched`，专辑另带 `matched_release_id` | 仅专辑和曲目支持条件 |
| `list_albums` | 成员 | `q`、`attention`：`required`、`where`、分页 | `ListReleaseGroups` 或 `FilterReleaseGroups` → `{items, pagination}`，`pagination` 含 `total_relation` 与 `has_more`：只带 `q` 时 `gte` 表示总数是下界，用 `where` 时总数精确；带条件时每组另附 `matched_release_id` 和 `matched` | — |
| `get_album` | 成员 | `id`*、分页 | `LoadReleaseGroup`；`pagination` 只分 `releases`，另带 `releases_truncated` | 版本最多是服务层给出的前 100 个 |
| `get_release` | 成员 | `id`*、分页 | 版本摘要、头信息、`media`、署名、证据摘要；`pagination` 对所有介质的曲目统一分页，空介质不返回 | 没有歌词；曲目来源只有文件名 |
| `get_track` | 成员 | `id`* | `LoadTrackSummaries` 的摘要 + `detail`（所在版本里的 `ReleaseTrack`，缺失曲目为 `null`） | 没有歌词 |
| `list_artists` | 成员 | `q`、`role`、`initial`：`A`–`Z`/`kana`/`#`、`sort`：`name`（默认）/`album_count`、分页 | `ListArtists` | — |
| `get_artist` | 成员 | `id`* | `LoadArtist`（名字固定为服务层首批 20 条） | — |
| `list_artist_albums` | 成员 | `id`*、`q`、`participation`：`any`、分页 | `ListArtistAlbums` | `participation=appears_on` 见[艺人 REST 接口](./artist-rest-contracts.md#rest) |
| `list_artist_tracks` | 成员 | `id`*、`role`*、分页 | `ListArtistTracks` | — |
| `get_release_evidence` | 管理员 | `id`* | `LoadProvenance`（先确认版本存在） | 返回字段的显示层和被覆盖的值，省略歌词、路径、引文 |
| `list_release_issues` | 管理员 | `status`：`open`（默认）/`reviewed`、`category`：`fields/grouping/missing_tracks`、分页 | `governance.Store.ListIssues` → `{items, summary, pagination}` | — |
| `get_release_issues` | 管理员 | `id`*、分页 | `LoadReleaseIssues`；`missing_tracks.pagination` 只分缺失曲目明细 | 核对信息只留 `{operation_id, reviewed_at}`，含依据令牌、不含核对人 |
| `list_scans` | 管理员 | 分页 | `library.Service.ListScans` → `{items, pagination}` | `root_progress` 只有 `{index, total, id}`，没有根目录名称 |
| `get_scan_report` | 管理员 | `id`*、分页 | `GetScanReport`（分页作用于 `added_albums.items`） | — |
| `get_scan_status` | 成员 | 无 | `ActiveScan` → `{scan}`，无活动扫描时 `null` | `root_progress` 没有名称；成员另外没有 `id` |
| `list_operations` | 管理员 | `release_id`、`group_id`、`artist_id`（并集）、分页 | `operations.Reader.List` + 各 `Kind.Describe` → `{items: [{id, type, created_at, release, album, artist, changes, reverts, reverted_by, revertible, origin}], pagination}` | 没有操作者、请求标识、前后状态原文 |

- 两个工具的 `where` 取 `{"all":[...]}` 或 `{"any":[...]}`，可再嵌一层组，最多八个 `{field,op,value}`。同一可见版本满足条件才命中，同组有多个命中版本时取 ID 最小者；曲目必须现存，按其当前版本判断专辑条件。可叠加关键词；待关注按整组判断。管家工具数量不变。
- 专辑字段为 `album.title/artist/year/label/catalog_number/barcode/types/media_type/added_at/latest_scan_added/mb_match`，曲目字段为 `track.title/artist/artist_link/number/disc/duration/isrc`。类型、链接名及 ISRC 按任一项匹配。入库时间用 RFC 3339，时长用秒。仅管理员可选 `*.source.*`（人工、模型、扫描、外部、程序显示层）、`album.mb_match`（`release/release_group/none`）和 `album.latest_scan_added`（最后成功扫描）。成员使用这些字段时返回 `validation_failed` 和“仅管理员可筛选 <字段>”。聊天和 MCP 入口都会把 `permission_denied` 的说明换成“无权调用此工具”，使用 `validation_failed` 可保留具体字段名。
- `eq/ne` 比较值，`contains/not_contains` 按字面子串比较，文本忽略大小写。`regex/not_regex` 用区分大小写的 PostgreSQL 正则，限 200 字符。`gt/gte/lt/lte` 限数字和时间，`empty/not_empty` 省略值，否定条件含空值。每项 `matched` 只含条件引用的显示值。查询同一只读快照，单条语句限 8 秒，超时返回 `validation_failed` 并提示缩小范围。总数精确，搜索分页另带 `total_relation="eq"` 和 `has_more`。
- `get_album`、`get_release`、`get_track` 从同一快照返回详情和 `field_layers`。键取显示字段名，值含 `layer`，外部层另含 `source`，如 `{"year":{"layer":"external","source":"musicbrainz"}}`。专辑采用代表版本的显示层。
- `role` 取值：曲目角色 `track_artist/lyricist/composer/arranger/conductor/performer/producer`；`list_artists` 另可取 `release_artist/album_artist`。
- `q` 去掉首尾空白后最多 200 字节，含非空白控制字符时返回 `validation_failed`。
- `list_operations` 按版本筛选时同时包含以该版本为来源的认领。
- 对象不存在：目录工具遇到 `catalog.ErrReleaseNotFound`、`ErrReleaseGroupNotFound`、`ErrTrackNotFound`、`ErrArtistNotFound`，
  扫描工具遇到 `library.ErrScanNotFound` 时返回 `not_found`（`*tool.Error`）。
- 处理器返回的其他错误不是 `*tool.Error`，在循环里统一记为 `tool_execution_failed`（[第 7 节](./steward-runtime-contracts.md#7-循环)）。

### 单张专辑整理的只读工具

`list_library_directory` 与 `read_library_file` 的最低身份为管理员。两者及下面的 `load_skill` 均为 `ScopeRead`、`Untrusted: true`，注册到聊天和 MCP 的注册表。后台整理注册表不含这三个工具。

| 工具 | 参数（* 必填） | 输出 |
| --- | --- | --- |
| `list_library_directory` | `root_id`*、`path`（空或省略表示根）、分页 | `{path, items, pagination}`，按名称排序。各项含 `name,type,size_bytes`，链接只含 `name,type`。扫描归属在可选的 `owners` 中，每项含 `release_id,release_title`，曲目另含 `disc_number,track_number` |
| `read_library_file` | `root_id`*、`path`* | `{path,type,size_bytes}`，文本另有 `text,encoding`，音频另有 `format,audio,tags`，图片另有 `format,width,height`，文件夹图片和内嵌封面均带 `image` |
| `load_skill` | `name`* | `{name,text}`，`text` 为包含头部的 Markdown 全文 |

- `root_id` 取自 `list_library_roots`。路径以 `/` 分段，最多 4 KiB。绝对路径与含 `..` 的路径返回 `validation_failed`。
  在已启用的登记根中使用 `os.OpenRoot` 打开目录和文件，逐段核对目录并拒绝打开链接。
  内置忽略规则和用户排除规则检查每段路径。缺失、停用、排除或无法安全打开的目标统一返回 `not_found`。
- 类型为 `directory`、`audio`、`image`、`text`、`other` 或 `link`。先过滤再分页，随后只查询当页归属。
  曲目按根 ID 和物理路径、CUE sheet、CUE 父音频反查，只取 `source_status='present'`。附件按发行来源根和附件相对路径反查。
  工具生成的路径字段只返回根内相对路径。
- `.cue .log .nfo .txt .m3u .m3u8` 上限 64 KiB 原始字节，超出返回 `too_large`。音频解析使用已打开的句柄，仅投影已解析的标签、
  编号、注释与容器参数。图片解码失败返回 `invalid_file`。封面按[看图合同](./steward-image-contracts.md)随本轮请求附带。工具 JSON 省略封面字节、歌词与原始标签字节。

### 内置技能

技能放在 `backend/internal/steward/skills/*.md`，随服务用 `go:embed` 打包。头部由 `---` 围起，包含 `name`、
`description`、`min_role`，文件名与名称一致。列表和全文读取均按技能最低身份过滤。
`load_skill` 的最低身份为成员，输入 `{name}`，对未知技能或调用者未达到该技能 `min_role` 时统一返回 `not_found`。

聊天模型能调用 `load_skill` 且当前身份有可用技能时，主系统提示在模式说明后追加“可用技能”，只列名称和用途。
后台整理的系统提示省略这段。`album-curation` 指导管理员调查本地文件、查证 MusicBrainz、修正归组并建立对应，写入沿用各操作工具的鉴权与审批。`playlist-generation` 对成员可见，引导用只读工具生成草稿，见[每日推荐与 AI 歌单合同](./recommendation-contracts.md#5-管家只读工具)。

### C5 播放与个人库工具

新增 21 个，全部 `MinRole: RoleMember`、`Revertible: false`、输出 schema 为 `{"type":"object"}`。
按 `caller.User.ID` 调用公开服务，不接受用户 ID；除了只返回删除数的 `delete_play_history_item`，均声明 `Untrusted: true`。
UUID 校验格式并转小写；分页默认 `page=1/page_size=20`，页码最大 1,000,000，页大小最大 50；`list_playlists` 最大 20。

| 包/工具 | 范围 | 输入（* 必填）与输出 |
| --- | --- | --- |
| zones / `get_playback` | read | 可选 `zone_id`；`Snapshot` → `{server_time,zones,devices}`，省略 ID 返回本人全部分区 |
| zones / `get_queue` | read | `zone_id`*、分页；`ReadQueue` → `{zone_id,queue_revision,entries,pagination}` |
| zones / `control_playback` | personal | `zone_id`*、`action`*：play/pause/stop/next/previous/seek；seek 必须带非负 `position_seconds`；`Command` → `{server_time,zone,queue_change,affected_entries}` |
| zones / `play_tracks` | personal | `zone_id`*、`placement`*：replace/next/end；`track_ids` 与 `release_id` 二选一；曲目 1–10,000 首；`Command` → 分区与队列变化 |
| zones / `edit_queue` | personal | `zone_id`*、`action`*：remove/move/clear/play_entry；非 clear 需要 `entry_id`，move 另需从 0 开始的 `to_index`；`Command` → 分区与队列变化 |
| zones / `set_play_mode` | personal | `zone_id`*、`mode`*：sequential/repeat_all/repeat_one/shuffle；`Command` → 分区与队列变化 |
| zones / `transfer_playback` | personal | `zone_id`*、`target_zone_id`*；`Command` → 分区与队列变化，另含 `target_zone` |
| zones / `set_device_volume` | personal | `device_id`*，`volume`（0–1）与 `muted` 至少一项；省略项取当前快照；`SetVolume` → `{server_time,device}` |
| listening / `list_play_history` | read | 分页；`Tracks` → `{items,pagination,has_history}`，按曲目汇总本人播放次数 |
| listening / `list_recent_releases` | read | 无；`RecentReleases` → `{items,has_history}`，最多 8 个发行 |
| listening / `delete_play_history_item` | personal | `track_id`*；`DeleteTrack` → `{deleted}`，删除本人该曲目的全部历史记录，无记录返回 0 |
| personal / `list_favorites` | read | `kind`*：track/album/artist、分页；`FavoriteTracks/Albums/Artists` → `{items,pagination,revision}` |
| personal / `list_playlists` | read | 分页；`Playlists` → `{items,pagination}` |
| personal / `get_playlist` | read | `playlist_id`*、分页；`PlaylistItems` → `{playlist,items,pagination,page_after_item_id}`，playlist 含 revision |
| personal / `set_favorite` | personal | `kind`*：track/album/artist、`target_id`*、`favorited`*；album 的 ID 是专辑组；`SetFavorite` → 收藏状态与 revision |
| personal / `list_ratings` | read | `kind`*：track/album/artist、`min_rating`（1–5）、`sort`（rating/recent）、分页（默认 20、最大 50）；`RatedTracks/Albums/Artists` → `{items,pagination}`（2026-11-25） |
| personal / `set_rating` | personal | `kind`*、`target_id`*、`rating`*（0–5，0 清除）；`SetRating` → `{target_kind,target_id,rating,rated_at}`，未知目标 `not_found`（2026-11-25） |
| personal / `create_playlist` | personal | `name`*（去空白后 1–100 字符）、可选 `track_ids`（最多 10,000）；`Execute(create)` → playlist 与 added/existing/duplicate_count |
| personal / `rename_playlist` | personal | `playlist_id`*、`expected_revision`*、`name`*；`Execute(rename)` → `{playlist,changed}` |
| personal / `delete_playlist` | personal | `playlist_id`*、`expected_revision`*；`Execute(delete)` → `{playlist_id,deleted}` |
| personal / `add_playlist_tracks` | personal | `playlist_id`*、`expected_revision`*、`track_ids`*（1–10,000）；`Execute(add_items)` → playlist 与加入/已有/重复数 |
| personal / `remove_playlist_track` | personal | `playlist_id`*、`expected_revision`*、`item_id`*；`Execute(remove_item)` → `{playlist,removed,undo}` |
| personal / `move_playlist_track` | personal | `playlist_id`*、`expected_revision`*、`item_id`*、`action`*：up/down/first/last/before；before 可带 `before_item_id`，省略表示末尾；`Execute(move_item)` → `{playlist,moved,changed}` |

- 播放投影只列分区 ID、设备 ID、版本、队列长度、模式、当前曲目、状态、故障与进度；设备只列 ID、分区、名字、种类、在线与音量/静音。
  不输出 `stream`、`next_stream`、`output_session_id`、信号链。队列与当前曲目复用安全的 `TrackSummary`。
- `play_tracks` 的发行输入通过 `catalog.Store.LoadReleaseMedia` 获取现有 present 曲目顺序，然后交 `zones.Service.Command` 的
  play_tracks/play_next/enqueue 构造队列；不自行查 SQL。没有曲目时用 `ReleaseExists` 区分不存在（`not_found`）与
  已存在但无 present 曲目（`no_playable_tracks`，说明“这张专辑没有可播放的曲目”）。后端没有单独的发行队列构造服务。
- 在线限制完全沿用 `zones.Service.Command`：只有实际开始播放的命令与转移目标需要在线；pause、stop、clear、set_mode、
  入队、移动以及从离线源分区转出不另加在线门禁。移除当前条目若导致开始下一首，仍按服务判定是否需要在线。
  分区服务继续负责锁、事务和 SSE 推送；不自动重试命令。`SetVolume` 也不额外限制在线，省略值来自同一次调用的快照。
- 上述 `Command` 写工具统一返回 `{server_time,zone,queue_change,affected_entries}`，转移另含 `target_zone`。
  `queue_change` 仅含 kind 与 queue_revision（无变化为 null），不内联 entries；`affected_entries` 在分区命令持锁时计数：
  插入/替换是加入数量，移除/移动是 1，清空/转移是源队列数量，没有队列变化是 0。内部 `CommandResult.AffectedEntries`
  使用 `json:"-"`，不改变 REST 与分区 SSE 的响应。
  写工具的 zone/target_zone 用 failure_count 替代 failures，current 仅含 entry_id 与 track 的
  track_id/title/artist/present/duration_seconds；title、artist 各最多 300 字符，不展开发行与艺人列表。
  因此即使处理 10,000 首曲目，返回仍低于 64 KiB；完整队列用分页 `get_queue` 读取。
- 歌单工具内部每次生成 UUID 幂等键，`expected_revision` 必须在 1–9,007,199,254,740,991 内、来自 `get_playlist`。
  调用 `Execute` 后将非 2xx 的 `{error:{code,message}}` 转为工具错误；冲突返回 `revision_conflict` 并要求重读。
- 业务错误映射：不存在或他人的对象 → `not_found`；非法业务参数 → `validation_failed`；离线 → `zone_offline`；
  没有渲染器 → `renderer_unavailable`；队列已满 → `queue_full`；固定音量 → `volume_fixed`；
  歌单数/曲目数上限 → `playlist_limit_reached` / `playlist_track_limit_reached`；艺人准备态沿用 `artist_catalog_preparing/not_ready`。
- 删除历史沿用“按曲目删除全部记录”；删除歌单没有恢复令牌，只有移除歌单条目返回 undo。工具不提供清空全部历史。
