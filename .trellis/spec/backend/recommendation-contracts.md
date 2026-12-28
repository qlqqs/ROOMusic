# 每日推荐与 AI 歌单合同

## 1. 范围与签名

`backend/internal/recommend` 提供按账号和实例日期生成的每日推荐，以及供管家使用的曲目筛选和歌单草稿。声音标签、索引与多种子相似的合同见[后台音频分析合同](./audio-analysis-contracts.md)和[声音相似曲目合同](./sonic-similarity-contracts.md)。

| 方法 | 路径 | 授权与输入 | 200 响应 |
| --- | --- | --- | --- |
| GET | `/api/v1/me/daily-mix` | 登录。只读取本人，查无当天结果时尝试生成 | `{daily_mix: DailyMix 或 null}` |
| POST | `/api/v1/me/daily-mix/refresh` | 同源、登录。无业务请求体，无幂等键 | `{daily_mix: DailyMix 或 null}` |
| GET | `/api/v1/admin/recommendations/settings` | 管理员 | `RecommendationSettings` |
| PUT | `/api/v1/admin/recommendations/settings` | 同源、管理员。JSON 对象仅接受必填布尔值 `daily_mix_enabled` | `RecommendationSettings` |

`DailyMix` 包含 `date`（实例本地 `YYYY-MM-DD`）、`generation`（正整数）、`playlist_id`（UUID）、`track_count`、`duration_seconds`、`fresh_track_ids`（整份推荐中属少听部分的曲目 ID）和 `preview`（按歌单曲序的前 10 个可读取的 `TrackSummary`，含 `release.artwork` 封面引用）。曲目数和时长按成功取得的整份摘要计算，未知时长不计入总和。可用摘要少于 10 首时响应为 `null`。

`RecommendationSettings` 是 `{daily_mix_enabled: boolean, sonic_available: boolean, generated_today: integer, timezone: string}`。`generated_today` 是读取设置时当天已保存结果的账号数，开启请求的响应可能早于后台补生成。

四个接口的 JSON 响应均使用 `Cache-Control: no-store`。

## 2. 生成与系统歌单

- 实例开关默认关闭。生成要求声音分析可用（`sonic_status=enabled`，见[运行时设置](./audio-analysis-contracts.md#运行时设置)；管理员关闭、`ROOMUSIC_SONIC_ANALYSIS=off`、工作者缺失或自检失败时不可用，暂停不影响），可用性与全库分析进度独立。跳过记录、标签分析和管家四个工具独立于每日推荐开关。
- 调度在应用启动、开启设置后的异步唤醒、实例本地午夜补齐当天缺项。实例时区取 `ROOMUSIC_TIMEZONE`，默认 `Asia/Shanghai`。活跃账号须未停用，且近 60 天有计次播放，或至少有一项曲目、专辑或艺人收藏或评分。任意登录账号都可经 GET 按需补生成。
- 每账号每本地日期保存一份结果，首次成功的 `generation=1`。同日再次读取返回已保存的曲序。一次换批排除本次开始时保存的当日结果，成功时将 `generation` 加一并替换当日结果与系统歌单。若换批不足 10 首，返回空并保留已有结果和版本。首次生成不足 10 首时清理该账号遗留的系统歌单。推荐结果与歌单条目同事务写入。
- 生成分三步。第一个事务在账号锁内读当日结果、播放、偏好与近期推荐，随即提交；选曲在事务外进行；第二个事务重新核对开关与账号锁，当日 `generation` 没变才保存，变了就从头再来：首次读取改用已保存的结果，换批在新的一批上再换。保存前去掉已不在场或根目录停用的曲目（声音索引在后台刷新），剩余不足 10 首按不足处理。同一实例内生成依次进行，并发请求等到后直接用先完成的结果。
- 按需生成与调度都是每个账号取一次当前索引，一次生成只用同一版。选曲时索引文件读坏，就重建索引、为该账号重新生成一次，这时还没有保存任何结果；仍失败时按需请求返回错误，调度记 `recommend.generate_failed` 并继续下一个账号。
- 每日结果写入时清理本人早于 `date-7` 的记录，调度也按此口径清理全库。调度移除不活跃账号且没有当天结果的遗留系统歌单。开关关闭后，所有每日记录和系统歌单在设置写入的同一事务内删除。开关仍开启但声音分析不可用时，调度清理系统歌单，保留每日记录；清理在锁定 `recommendation_settings` 行的事务里进行并再核对一次可用性，等待在途的生成事务提交（2026-12-11）。音频分析恢复后可从当天记录重建歌单。
- 每人至多一份 `system_kind="daily_mix"` 的本人只读系统歌单。连续更新沿用歌单 ID 并递增 `revision`。系统歌单可以读取及播放。普通歌单命令的限制、本地化与配额见[本人收藏与歌单合同](./personal-contracts.md)，Subsonic 扩展字段见[Subsonic 合同](./subsonic-endpoints-contracts.md#45-收藏歌单与歌词)。

### 选曲边界

- 候选限于活动根目录中在场的代表发行版曲目。本人评分为 1 或 2 星及因跳过暂停的曲目始终排除。口味以近 365 天计次播放（半衰期 30 天）、单曲收藏 `+2`、5 星 `+2`、4 星 `+1` 合计。播放数据窗口与暂停口径见[播放历史合同](./listening-contracts.md#9-推荐用的播放统计与跳过记录)。
- 目标 50 首，熟悉与少听分别以 30 和 20 首为目标，有空位可互补。熟悉部分取有正口味权重的曲目，按权重及距上次播放时间抽取，可含未分析的曲目。少听部分限累计计次不超过 2 且有声音向量的曲目。口味权重最高的至多 200 首已索引曲目形成 1–4 个中心，按中心权重分配名额并优先抽取相近曲目。没有正口味权重时，按当前声音标签的主流派分层抽取少听曲目。
- 优先未在此前 7 日推荐、且熟悉部分在近 14 天未播放的曲目。数量不足时先补此前推荐过的曲目，按最后推荐日从早到晚，再允许熟悉部分使用近期播放过的曲目。当日当前一批始终排除。给定候选、账号、日期与 `generation`，抽样结果固定。只为有播放、收藏、评分或近期推荐记录的曲目建候选项，索引内其余曲目按下标处理，相似度并行计算，各中心只排到用得上的名次，结果与整池排序相同。
- 所有批次均按主艺人和专辑组各限 2 首，同主艺人且同规范化标题只入选一首。熟悉与少听交错，相邻曲目不重复主艺人。最终至少 10 首才保存。

## 3. 跳过记录

服务端播放区只在当前收听尚未达到计次门槛时，为实际离开当前条目的 `next`、跳到其他条目的 `play_entry` 和移除当前条目的 `remove_entry` 记一次跳过。命令离开前补采位置，存累计已播秒数。同条目操作、其他命令、自然前进、队列播完、转移、跟随区及 Subsonic 客户端自行播放均不记跳过。补采达到计次门槛时按播放处理。钩子及失败行为见[播放区服务端合同](./playback-zone-service-contracts.md#11-跳过记录钩子0174)。

## 4. REST 校验与错误

| 条件 | 状态与错误码 |
| --- | --- |
| POST 或 PUT 缺可信来源 | 403 `origin_required`（缺少 Origin）或 `origin_forbidden`（来源不可信），先于鉴权 |
| 未登录、会话失效或账号停用 | 401 `unauthorized` |
| 成员访问管理员设置 | 403 `forbidden` |
| PUT 的 JSON 非法、超 64 KiB、有未知或重复键、含尾随内容或字段类型错误 | 400 `invalid_json` |
| PUT 缺少 `daily_mix_enabled` 或值为 `null` | 400 `invalid_input` |
| 开关关闭时 GET 每日推荐 | 200 `{"daily_mix":null}` |
| 开关关闭时 POST 换批 | 409 `daily_mix_disabled` |
| 开关已开但声音分析不可用，GET 或 POST 每日推荐 | 200 `{"daily_mix":null}` |
| 声音分析不可用时 PUT 开启 | 409 `sonic_unavailable`。仍允许关闭 |
| 鉴权后设置、生成、索引或摘要的未分类服务错误 | 503 `database_unavailable` |

## 5. 管家只读工具

四个工具在聊天与 MCP 注册为 `MinRole=RoleMember`、`ScopeRead`，无需确认。`list_sound_tags` 与 `similar_tracks` 仅在声音分析可用时出现。`find_tracks` 的非声音条件和 `draft_playlist` 可独立使用。输入为 JSON 对象，拒绝未知键。UUID 按小写规范化。

| 工具 | 输入 | 输出 |
| --- | --- | --- |
| `list_sound_tags` | `threshold` 可省，范围 `[0,1]`，默认 `0.5` | 固定四组 `genre`、`mood`、`theme`、`instrument`，各为 `[{key,count}]`。只列达到阈值的曲目数大于 0 的标签，计数降序、同数按键升序，`genre` 最多 80 项 |
| `find_tracks` | 可选共用筛选条件、`exclude_artist_ids`（至多 50 个艺人 UUID）、`sort`、`limit`（1–200，默认 50） | `{tracks,matched_count}`，计数在截取 `limit` 之前。排除艺人时使用已就绪的有效曲目艺人署名 |
| `similar_tracks` | 可选共用筛选条件，`seeds` 必填（1–10 个 `{type,id,weight?}`），`count` 可省（1–100，默认 30）。`type` 为 `track`、`album`（专辑组）、`artist`，`weight` 为正数，默认 1 | `{tracks,matched_count}`，计数在候选筛选和排除之后、去重、配额与抽样之前 |
| `draft_playlist` | `title` 必填（1–100 字符，去首尾空白后须非空），`track_ids` 必填（1–200 个曲目 UUID），`note` 可省（至多 300 字符），`draft_id` 可省（UUID） | `{draft_id,title,note,track_ids,track_count,duration_seconds}`。曲目按首次出现顺序去重，时长仅累加已知值。省略 `draft_id` 时生成新标识，修订时传同一标识和完整新曲序 |

`find_tracks` 与 `similar_tracks` 共用以下可选输入。

- `tags` 至多 6 项 `{key,min?,max?}`。`key` 取词表完整键，至少提供一个上下限，区间 `[0,1]` 含端点且 `min ≤ max`。条件同时成立才匹配。
- `where` 沿用 `search_library` 的曲目条件语法及字段权限，支持如 `{field:"album.genre",op:"contains",value:"Ambient"}` 的显示流派条件。匹配曲目须在活动根目录、在场且属于当前代表发行版，所有条件在同一代表版上评估。见[管家运行时合同](./steward-tool-contracts.md#3-工具清单)。
- `listening` 只读本人的计次播放、曲目收藏与评分。`play_count_min`、`play_count_max` 是 `0` 至 `9007199254740991` 的整数，未播放计 0。`played_within_days`、`not_played_within_days` 为 1–3650 的整数，以当前时间向前按 24 小时计算，恰在分界的播放属于 `played_within_days`，未播放者属于 `not_played_within_days`。`favorite` 为布尔值。`rating_min`、`rating_max` 为 1–5 的整数，指定评分条件时排除未评分曲目。次数和评分均包含端点，下限不得大于上限。
- `exclude_track_ids` 可传至多 500 个曲目 UUID。

结果 `tracks` 的每项为 `{track_id,title,artist,album,year,duration_seconds,scores?}`，`year` 与 `duration_seconds` 可为 `null`，`scores` 仅在有标签条件时输出并按条件顺序排列。`find_tracks` 的 `sort` 可为 `tag_score`（第一项标签分数降序，有标签时默认）、`random`（无标签条件时默认）、`most_played`（累计次数降序）、`least_recently_played`（最久未播优先，未播放最先）。`tag_score` 要求有标签，非随机排序同分按 ID 升序。两个工具各有 512 KiB JSON 输出预算。

草稿逐首校验在场、根目录活动，且来源和编码在本实例的渲染格式表内。允许非代表发行版。工具只校验并返回完整草稿，歌单和草稿均无业务落库，聊天工具结果可随会话保存。`playlist-generation` 技能要求从工具结果取曲目，默认约 30 首，追问沿用 `draft_id`。用户在草稿卡片上保存或播放，也可在对话中明确要求管家使用现有写入或播放工具。技能可见性见[管家运行时合同](./steward-tool-contracts.md#内置技能)。

| 条件 | 工具错误码与结果 |
| --- | --- |
| schema、UUID、标签键、区间、排序、目录条件或种子权重不合法 | `validation_failed` |
| 工具身份或 `Available` 不满足 | `permission_denied` |
| 种子不存在或类型不匹配 | `not_found` |
| 任一种子没有可用声音向量 | `sonic_pending` |
| `find_tracks` 使用标签条件但声音分析不可用 | `sonic_unavailable` |
| 草稿有未知或不可播放的曲目 | `not_found`，整体拒绝。聊天和 MCP 的错误 `message` 列出本次已规范化且不可用的全部 ID，按去重后的输入顺序 |
| 数据库或索引读取失败 | `database_unavailable` |

## 6. 合同样本与验证点

- `backend/internal/app/testdata/api-samples/recommendations/` 和 `TestPostgreSQLDailyMixAPISamples` 覆盖四个接口、关闭与空结果、换批、Web／Subsonic／管家只读错误、名称本地化和下次本地午夜。验证调度、读取与换批对当天记录和歌单的写入一致，关闭后清零。
- `backend/internal/recommend/selection_test.go` 与 `candidates_integration_test.go` 核对配额、同批重现、换批排除、小库阈值与日期窗口。跳过和计次的边界用例见[播放区服务端合同](./playback-zone-service-contracts.md#11-跳过记录钩子0174)。
- `TestPostgreSQLStewardPlaylistTools` 验证声音词表与条件、播放窗口、种子与排除、草稿顺序和时长以及无业务落库。`TestPostgreSQLStewardDraftMissingIDsReachClients` 验证聊天与 MCP 的 `not_found` 保留全部无效 ID。

## 7. 边界案例

- 成功换批时，响应的 `playlist_id` 与旧批相同，`generation` 加一，歌单内容和记录同步变更。
- 基准空态为 `200 {"daily_mix":null}`。换批不足 10 首的响应是空，随后读取仍可取得上一批。
- 草稿修订传入同一 `draft_id` 和新版本的完整 `track_ids`。只传新增曲目会使输出只含这些曲目。发现不可用 ID 时按错误中的完整列表替换后重新提交完整曲序。
- 筛选纯音乐时，可将词表中的 `instrumental` 用作下限条件。只传标签键会返回 `validation_failed`，合法输入可写为 `{"tags":[{"key":"instrumental","min":0.7}],"limit":10}`。
