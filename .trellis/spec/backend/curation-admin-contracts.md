# 自动整理合同：存储、管理接口与测试

> 从[自动整理合同](./curation-contracts.md)拆出，章节编号不变。

## 7. 进度、存储与接口

### 7.1 表和源闸门

整理使用 `curation_settings`、`curation_batches`、`curation_work_states`、`curation_pending_items`、`curation_model_exceptions`、`curation_model_usage`、`curation_model_state`、`curation_suppressions`、`external_links`、`release_external_values`、`track_external_values`、`release_external_artworks`、`track_external_lyrics`、`artist_external_artworks` 和 `artist_external_bios`。外部源设置在 `curation_source_settings`，源声明由应用装配注册。MusicBrainz、Cover Art Archive、LRCLIB 和 AcoustID 按注册顺序提供能力。AcoustID 还要求指纹工具和密钥可用。治理操作类型包括 `release_auto_correction`、`track_auto_correction`、`release_external_artwork`、`track_external_lyrics`、`external_link`、`release_group_change`、`release_merge`、`release_auto_merge`、`artist_merge`、`artist_link`、`artist_manual_image`、`artist_manual_bio`、`artist_external_artwork`、`artist_external_bio` 和 `local_model_grouping`。

源接口返回 `enabled`、`active` 和 `inactive_reason`。`inactive_reason` 还包括 `fingerprint_unavailable`、`bundled_key_rejected`、`search_unconfigured`、`key_missing` 和 `key_invalid`。后台调用统一经 `curation.Sources`，管家对话里的 MusicBrainz 工具直接使用适配器。

主要表的字段如下。

| 表 | 字段和约束 |
| --- | --- |
| `release_external_values`、`track_external_values` | 对象编号、字段和来源为主键，JSON 值、扫描依据、写入操作、级别和快照编号随行保存 |
| `releases` | `auto_revision BIGINT NOT NULL DEFAULT 1`、`curation_attempted_change_at`、`curation_retry_at timestamptz`、`curation_confirm_failures smallint NOT NULL DEFAULT 0` |
| `operations` | `batch_id UUID` 可空，`origin` 含 `provider_kind`、`provider`、`basis`。自动字段类型为 `release_auto_correction` |
| `curation_batches` | `id`、`tier`（`program` 或 `model`）、`opened_at`、`closed_at`、`actor_id`。详情实时统计 `operations` 和 `reverted` |
| `curation_suppressions` | `id`、`target_type`、`target_id`、`subject`、`value_hash`、展示用 `value`、`operation_id`、`created_by`、`created_at`，唯一键为目标、主题和值哈希 |
| `curation_settings` | 单行 `id=1`，`enabled`、`enabled_by`（`{id,username}`）、`enabled_at`、`updated_at`、`paused`、`model`、`model_daily_token_limit`、`max_request_tokens`、`max_output_tokens`（0185，可空）、`model_concurrency`、`correction_enabled`、`correction_paused`、`judgement_enabled`、`judgement_paused`（0184：新装四项都为 false，升级时 `enabled_at` 非空的实例两层开启）。每日上限默认 10,000,000。 |
| `curation_source_settings` | `source` 主键、`enabled`、`updated_by`、`updated_at` |
| `external_links` | `id`、`source`、`object_type`、`object_id`、`external_id`、`method`、`confidence`、可空 `operation_id`、`created_at`。唯一键为 `(source,object_type,object_id)` |
| `release_external_artworks` | `release_id` 主键、`content_hash`、`mime_type`、`width`、`height`、`storage_key`、`source`、`external_id`、`operation_id`、`created_at` |
| `track_external_lyrics` | `track_id` 主键、规范化 `lyrics`、`content_hash`、`source`、`external_id`、`operation_id`、`created_at` |
| `track_acoustic_fingerprints` | `track_id` 主键、`pipeline_version`、内容指纹、大小、微秒修改时间、CUE 起止帧、`status`、`fingerprint`、`duration_seconds`、`failure_category`、`attempts`、`computed_at` |
| `curation_source_keys` | `(source,name)` 主键、加密 `ciphertext`、`last_four`、`status`（`unchecked`、`valid`、`invalid`）、`updated_by`、`updated_at` |
| `release_merges` | `source_release_id` 主键、`target_release_id`、`operation_id`、`merged_at`，源与目标不能相同 |
| `operations_release_targets` | `(operation_id,release_id)` 主键，为整张并入操作保存所有涉及发行 |
| `release_match_credit_parts` | 发行、曲目、角色、位置、本地文本、姓名、MBID、对应和依据操作，删除触发器清理最后一条拆名对应 |
| `local_credit_parts` | `operation_id`、目标、角色、来源片段、原文、拆分段和连接词，用于保存已核对的艺人拆分 |
| `local_model_groupings` | `root_id`、`directory_key`、唯一 `operation_id`、源摘要、目录集合、分配 JSON 和其他路径 |
| `curation_match_dismissals` | 迁移 0126 建表，0138 允许空快照。每个发行和来源一行，按文件摘要使冲突或未匹配的确认生效，保留快照、理由、操作编号和时间。回退 0138 会清理无快照的确认行，操作历史保留。 |
| `curation_release_match_results` | `(release_id,source)` 主键，状态、查询时间、原因、冲突、`snapshot_id`、候选和选择；`snapshot_id`、候选和选择无值时分别为 `null`、空数组和 `null`。 |
| `curation_match_names` | 发行、目标类型、目标、字段、MusicBrainz 名称、外部编号、依据对应和依据操作 |
| `curation_artist_negative_pairs` | 无序名字对主键、原因、模型、`legacy`、决定时间 |
| `curation_model_state` | 单行配置状态，字段为 `config_key`、`model_key`、`pause_kind`、`reason_code`、`reason_detail`、`retry_at`、`backoff_seconds`、`streak_key`、`streak_items`、`tools_verified`。 |
| `curation_pending_items` | 目标、`kind`、`evidence`、`input_digest`、`status`、`attempts`、`next_attempt_at`、会话摘要、`review_retries`、`shelved_reason`、`match_rule_version`、`identity_digest`、`route`、`item_tool_calls`、`item_tokens`、`source_retry_count`、`claim_source_recovery_at`、`empty_count`（0–3）、`model_stop_code`、`single_request`、`reset_item_usage_on_claim`。艺人手动队列另有 `artist_web_generation`、`artist_web_priority`、`artist_web_suspended`、`artist_web_actor`。状态 CHECK 允许 `waiting_model`、`in_progress`、`resolved`、`shelved`、`waiting_route`，打开项唯一索引不含 `verify_*` 与 `name_patrol`。|
| `curation_artist_web_queue` | 单行 `id=true`、`state`（`idle`、`running`、`stopped`）、`generation`、`actor_id`、`started_at`、`stopped_at`、`fill_actor`、`fill_after` |

进度响应的 `releases` 含 `total`、`processed`、`matched`、`unmatched`、`conflict`、`try_later`、`query_error`，`pending` 含 `waiting_model`。发行统计使用当前规则的工作状态，已有版本记录的已匹配发行及当前文件摘要上确认不对应的发行也计入。有效确认跨规则升级继续计入已处理；`unmatched`、`conflict` 只算待处理，不含当前文件摘要上已确认不对应的发行，与未匹配列表、冲突列表的 `summary.total` 一致。`query_error` 是有来源查询出错的发行数，只算可见、可整理、没有任何来源已匹配、出错的来源没有生效忽略的发行，这些发行都在[待处理列表](./inbox-contracts.md)的 `source` 类别里。文件摘要变化后确认失效，恢复按规则版本统计。每条队列含 `id`、`state`、`remaining`、`ready`、速率、`eta_seconds`、`pause_reason`、`source` 和 `retry_at`。模型进度含运行数、并发数、配置状态、暂停原因、重试时间、模型名、日用量和 `waiting_model`、`in_progress`、`shelved` 计数，`waiting_route` 计入 `waiting_model`。

### 7.2 管理员接口

所有管理员写接口要求同源请求。主要接口如下。

| 方法和路径 | 当前行为 |
| --- | --- |
| `GET /api/v1/admin/curation/settings` | 返回 `enabled`、`enabled_by`（`{id,username}`）、`enabled_at`、`active`、`inactive_reason` |
| `PUT /api/v1/admin/curation/settings` | 设置 `{enabled}`，打开时记录开启者 |
| `GET /api/v1/admin/curation/progress` | 返回程序与模型进度，缓存见[后台队列与进度的缓存](#后台队列与进度的缓存) |
| `GET /api/v1/admin/curation/sources` | 按注册顺序返回源能力和状态 |
| `PUT /api/v1/admin/curation/sources/{id}` | 设置源 `{enabled}` |
| `PUT /api/v1/admin/curation/sources/{id}/keys/{name}` | 设置源密钥 |
| `DELETE /api/v1/admin/curation/sources/{id}/keys/{name}` | 删除源密钥 |
| `GET /api/v1/admin/curation/batches?page=&page_size=` | 倒序分页返回批次 |
| `GET /api/v1/admin/curation/batches/{id}` | 只返回批次摘要，不包含操作明细 |
| `POST /api/v1/admin/curation/reverts` | 按批次或来源批量撤销，带 `Idempotency-Key` 和游标 |
| `GET /api/v1/admin/curation/suppressions?release_id=&page=&page_size=` | 倒序分页返回抑制标记，`value` 的形状见[撤销与不再提出](./curation-write-contracts.md#33-撤销与不再提出) |
| `DELETE /api/v1/admin/curation/suppressions/{id}` | 成功 `204`，未知标记 `404 not_found` |
| `GET /api/v1/admin/curation/classifications` | 返回发行分类和规则版本 |
| `GET /api/v1/admin/curation/conflicts` | 按可选的 `state` 和 `category` 返回冲突分页，附全库可见且具整理资格的冲突摘要。 |
| `GET /api/v1/admin/curation/unmatched` | 按处理状态分页读取未匹配发行、查询经过和摘要 |
| `GET /api/v1/admin/curation/releases/{id}/match-results` | 返回识别候选和核对结果 |
| `POST /api/v1/admin/curation/releases/{id}/recheck` | 请求重新核对并返回 `202` |
| `POST /api/v1/admin/curation/releases/{id}/match-dismissal` | 确认不对应，记录理由并返回撤销操作编号 |
| `POST /api/v1/admin/curation/releases/{id}/external-match/preview` | 核对指定候选，预览层级和可补字段 |
| `POST /api/v1/admin/curation/releases/{id}/external-match` | 管理员按当前证据确认版本或发行组 |
| `POST /api/v1/admin/curation/releases/{id}/match-selection` | 管理员选择识别候选 |
| `POST /api/v1/admin/curation/releases/{id}/adopt-name` | 采用名称建议 |
| `POST /api/v1/admin/curation/releases/{id}/adopt-names` | 在同一事务中采用多项名称建议 |
| `POST /api/v1/admin/curation/model/retry` | 重试模型队列 |
| `POST /api/v1/admin/curation/exceptions/{id}/accept` | 接受艺人候选 |
| `POST /api/v1/admin/curation/exceptions/{id}/decline` | 否掉艺人候选 |

设置响应还包含 `model_concurrency`、`model`、`daily_token_limit`、`max_request_tokens`、`max_output_tokens` 和 `paused`，关闭状态的 `inactive_reason` 为 `disabled`。批次项目字段为 `{id,tier,opened_at,closed_at,operations,reverted}`。批量撤销请求为 `{scope:{kind:"batch",id,release_id?}|{kind:"provider",provider},cursor}`，响应为 `{reverted,skipped:[{operation_id,code}],next_cursor}`。`release_id` 限定撤销的发行范围，见[受治理操作合同](./governance-operation-records.md#44-操作分组与按发行撤销批次)。源项目字段为 `{id,name,capabilities,enabled,active,keys,requirements,upstreams,inactive_reason}`。抑制项目字段为 `{id,target_type,target_id,subject,value_hash,value,operation_id,created_by,created_at}`。

设置 PUT 接受 `enabled`、`paused`、`correction_enabled`、`correction_paused`、`judgement_enabled`、`judgement_paused`、`model`、`daily_token_limit`、`max_request_tokens`、`max_output_tokens` 和 `model_concurrency` 的部分更新，至少提供一个字段。某一层从关到开时清除它的暂停。`model` 最多 200 字节，空串表示使用开启者管家模型。`daily_token_limit` 接受 null 或 1–10¹² 的整数，`max_request_tokens` 必须为 1–10¹² 的整数，`max_output_tokens` 接受 null 或 1–10¹² 的整数，`model_concurrency` 只能为 1–16。仅从关闭到开启 `enabled` 时记录调用者并清除 `paused`，关闭不清除已有自动层。提高 `max_request_tokens` 会重新打开因 `content_too_long` 搁置的待定项和因 `request_budget` 搁置的修正范围，提高或清除 `max_output_tokens` 会重新打开因 `output_limit` 搁置的修正范围，并给重做因 `output_limit` 放弃的已完成范围重新打上重做标记（由不限改为有值不重开），提高或清除 `daily_token_limit` 会让因额度延到次日的待定项和修正范围立即可领取，切换模型会重置已停下的项。模型 PUT 的字段变化不改变程序输入摘要。

`GET /api/v1/admin/curation/progress` 返回 `state`、`rule_version`、`releases`、`pending`、`batch`、`queues`、`model` 和 `last_pass_finished_at`。`model` 段包含 `running`、`concurrency`、`configured`、`pause_kind`、`reason_detail`、`retry_at`、`can_retry`、`context_hint`（封顶时写窗口与实际上限）、`context_window`（整理模型的上下文长度，未知为 null）、`request_budget`（实际单次上限，未封顶时等于 `max_request_tokens`）、`state`、`unavailable_reason`、`model`、`today`、`daily_token_limit` 和 `items`。`today` 含日期、输入 token 和输出 token。没有装配程序循环时程序 `state` 和队列状态为 `unavailable`。

后台整理会话的列表和详情使用管家会话接口，整理合同只约定会话 `kind=curation`、开启者、项计数和删除时的繁忙冲突。艺人图片、简介、链接等 HTTP 写接口属于 [艺人合同](./artist-contracts.md)。管家普通对话、网页工具和审查证据分别见 [管家运行时合同](./steward-runtime-contracts.md)、[管家联网合同](./steward-web-contracts.md) 和 [管家审查合同](./steward-review-contracts.md)，不在本合同重复定义。

修正接口 `GET /api/v1/releases/{id}/corrections` 和修正成功响应中的每个字段带 `auto`，其值为 `{mode,value?,operation_id,provider_kind,provider}` 或 `null`，`effective_value` 是人工、模型、扫描及外部候选的显示结果。发行详情和版本对比按字段返回 `field_layers`，显示值、被覆盖的值和管理员分层依据见 [Catalog REST 合同](./catalog-rest-contracts.md)。

发行详情的识别投影总带 `musicbrainz_names` 数组，每项为 `{target_type,target_id,field,local_value,effective_value,musicbrainz_value,basis_operation_id,external_id,revision,can_adopt}`，无项目时为空数组。艺人对应投影带 `judged_by_model`，只有 `model_identity` 建立的对应才为真，并带对应操作 `operation_id`。

模型两层（2026-12-11，0184）：`correction` 由 `correction_enabled && !correction_paused` 放行，`verify`、`rejudge` 由 `judgement_enabled && !judgement_paused` 放行，闸门只在 `schedulingConditions.allows`；`local` 归组不受影响。关闭不撤销已写入的修正。
管理员对单张专辑的手动重试（`POST .../corrections/retry` 带 `release_id`，在等待行记下 `redo_requested_at`）不受层开关限制，自动修正暂停（`correction_pause`）仍然限制。
全库重扫的模型两步：层关闭时跳过并在该阶段写 `reason`（按请求语言），层暂停时停在该阶段等待，`reason` 写已暂停。

`GET /api/v1/admin/background/queues`（管理员，app 层组合）返回 `{items:[{id,state,reason,remaining,eta_seconds,retry_at,source_name}]}`，固定 14 行、固定顺序，
顺序为 `release`、`artwork`、`lyrics`、`artist_media`、`fingerprint`、`plugin_release`、`album_description`、`local`、`correction`、`judgement`、`artist_web`、`description_model`、`sonic`、`loudness`。`eta_seconds` 只在 `running` 且有速度时给出。`source_name` 是限流或连不上的来源名称，插件用登记的名称，只在原因是 `rate_limited` 或 `source_unavailable` 时有值，其他情况为 null。状态与原因只能是下表的组合：

| state | reason | 含义 |
|---|---|---|
| `running` | — | 正在处理 |
| `done` | — | 没有剩余 |
| `idle` | — | 有剩余但没有在跑，例如整理艺人未开始或已停止 |
| `disabled` | `curation_off` / `layer_off` / `sonic_off` / `source_off` / `key_missing` | 自动整理关、模型层关、声音分析关、所需来源都关（含没有启用插件）、缺密钥 |
| `stopped` | `enabler_unavailable` | 开启者不可用 |
| `unconfigured` | `model_missing` | 没配整理模型 |
| `paused` | `curation_paused` / `layer_paused` / `sonic_paused` / `model_paused` / `daily_limit` / `rate_limited` / `source_unavailable` | 自动整理暂停、本层暂停、声音分析暂停、模型层整体暂停（配置、额度、临时故障、空回复）、到每日上限、来源限流、来源连不上 |
| `auto_paused` | `correction_rejections` | 修正拒绝率过高自动暂停 |
| `waiting` | `waiting_for_scan` / `waiting_for_identification` / `waiting_for_retry` | 等扫描结束、声纹等识别稳定、等退避重试 |

判断顺序：自动整理关 → 开启者不可用 → 自动整理暂停（整理艺人、声音、响度三行不看自动整理）→ 没配模型 → 本层关 → 自动暂停 → 本层暂停 → 模型整体暂停或到上限 → 剩余为 0 是 `done`，否则 `running`/`idle`。程序队列沿用 `QueueProgress`，
模型各行按待处理项（不含模型不再领取的历史识别项）与修正范围计数、预计时间用最近一小时完成数估算，整理艺人用 `ArtistWebQueue`（全库入队未完成、还没有待处理项时 `ArtistWebQueue` 报 `running`，这一行也是 `running`、`remaining=0`，不按余量为零判为 `done`；其他行不受影响），声音与响度用 `LoadQueueProgress` 同一次快照。声音分析没开或不可用是 `disabled`+`sonic_off`，响度引擎不可用是 `disabled`+`source_off`（前端在这两行写“不可用”）。管家工具 `get_background_queues` 只读。

#### 后台队列与进度的缓存

- 整理进度和后台队列里的整理各行各自缓存 30 秒（`curation.ProgressCacheTTL`），从读完时起算，同时到达的请求合并成一次读取，发起者离开不取消。管家工具 `get_background_queues` 经同一处理器读取，共用这份缓存。`sonic`、`loudness` 两行不进这份缓存，状态每次现取，计数另有 2 分钟缓存，见[后台音频分析合同](./audio-analysis-contracts.md)。
- 缓存键由 `Writer.ProgressCacheKey` 生成：语言加上决定各行状态的设置类输入，每次请求用一条只读语句取得，任何入口改了都立即重新读取。包括整理设置、开启者的账号状态与管家设置、来源开关与密钥、已装插件、扫描起止，以及进程内已登记的插件和后台程序察觉到的停用、暂停、等待扫描。新增会改变行状态的设置时要加进这个键。
- 运行时状态不进键，最多晚 30 秒：计数、预计时间、每日上限、来源限流与重试、密钥被来源拒绝、模型暂停、修正自动暂停。
- 整理管理接口的每个写请求处理完后另让两份缓存立即失效，覆盖重做、手动重查等只改计数的操作，进行中的读取也不再留用。失效后的 30 秒内，新结果最多复用 5 秒，因为后台要过一会儿才跟上修改。
- 集成用例直接改计数或重试状态后要立即读新值时，先发一次整理管理写请求。

#### 7.2.1 忽略与点名

管理员用 `POST /api/v1/admin/curation/releases/{id}/match-dismissal` 确认不对应。冲突提交 `{source:"musicbrainz",snapshot_id,reason}`。未匹配须另传列表返回的 `file_digest`，快照为空时可省略 `snapshot_id` 或传 null。理由去除首尾空白后须为 1～1000 字。服务端在治理事务中校验匹配结论、快照、整理资格和当前文件摘要。过期返回 `409 item_stale`，不同键重复确认返回 `409 conflict`。`Idempotency-Key` 必填，同键同义回放原收据 `{operation_id}`。单来源撤销删除该操作拥有的确认记录。整张形式 `{scope:"release",reason}` 在发行锁内记录 MusicBrainz 和仍安装插件中尚未忽略的 unmatched/conflict 来源及文件摘要，同时核对当前未核对的 `unidentified`。MusicBrainz 沿用单来源表；插件来源清单归属本次操作，同一文件摘要且结论仍为未匹配或冲突时生效。已有忽略保持原归属。查询出错的来源同时停止自动重试，工作行改为 `unmatched`；没有结论的补一条 `reason=query_error` 的未匹配结论，已有的冲突或未匹配结论不变。没有可以确认的来源、也没有未核对的 `unidentified` 时返回 `409 item_stale`。一次 `POST /api/v1/operations/{id}/revert` 恢复整组，原有过期核对或忽略行一并恢复；补的结论删除，原来查询出错的来源立即重新排队。后续操作已接管需要恢复的核对或 MusicBrainz 忽略时返回 `409 revert_conflict`，整笔回滚。

待处理页用 `POST /api/v1/admin/curation/releases/{id}/external-match/preview` 预览，用同路径去掉 `/preview` 确认。两者接收 `{entity:"release",source,external_id}`。MusicBrainz 接受发行编号或地址；插件接受该来源的专辑编号。预览返回 `target,edition,level,changes`，MusicBrainz 带 `matched_mbid`，插件带 `source,external_id`。`changes` 为字段改动数组。执行要求 UUID 幂等键，返回 `ExternalMatchResult` 并登记来源 `web`。点名发行直接写到所选版本，层级为 `release`。MusicBrainz 同时保存其发行组编号。还没查、线索不足、查询出错、未匹配和有冲突的发行都可以点名；MusicBrainz 已匹配、正在选定候选或已确认不匹配时返回 `409 item_stale`。撤销拥有该对应的操作后恢复先前的冲突或未匹配结论，原来没有结论的重新排队识别。

管理员可在聊天或 MCP 中用 `match_release_external` 选定候选。MusicBrainz 输入为 `{release_id,entity,mbid}`，`source` 缺省或为 `musicbrainz`。插件输入为 `{release_id,entity:"release",source:"plugin:<id>",external_id}`，读取曲表后按碟号与曲序写入能对位的曲目，不核对整张结构。程序入口是 `ModelMatcher.PreviewExternal(ctx, in ExternalMatchInput, actor string)` 和 `ModelMatcher.SelectExternal(ctx, in ExternalMatchInput, actor, key string, origin operations.Origin, requestID string)`，分别返回 `ExternalMatchPreview`、`ExternalMatchResult` 和错误。预览按当前证据展示目标版本的标题、艺人、碟曲数、对应层级和可补字段。执行在事务外重新取详情，请求前记下工作状态代次、状态与在库文件摘要；进入与人工选候选相同的发行锁后先与之核对，不符即返回 `item_stale`（先于 `already_matched` 等按当前证据的判断），再绑定文件摘要、发行证据摘要、工作状态及代次。

| 条件 | 拒绝码与处置 |
| --- | --- |
| 发行不存在或不可见 | `not_found` |
| 发行可见但没有整理资格 | `not_eligible` |
| 已有版本或组级对应，或单轨散曲已有录音对应 | `already_matched`，先用 `revert_operation` 撤销 |
| 所选编号的外部对应已被撤销并标记 | `suppressed`，到自动整理设置的“不再提出”中清除 |
| UUID 无效、类型无效、专辑选录音或散曲选发行 | `invalid_input` |
| 所选编号查无详情 | `not_found` |
| 已确认不对应，或点名期间文件、发行证据、资格或工作结论变化 | `item_stale`，重新读取 |
| 同一操作者用同一幂等键请求其他目标 | `idempotency_conflict` |

### 7.3 状态、错误码和测试锚点

自动整理错误码包括 `curation_disabled`、`curation_paused`、`scan_running`、`source_disabled`、`batch_closed`、`nothing_to_apply`、`revert_conflict`、`invalid_input`、`invalid_id`、`invalid_json`、`invalid_pagination`、`not_found`、`source_unavailable`、`database_unavailable`、`exception_stale`、`exception_decided`、`item_stale`、`insufficient_corroboration`、`revision_conflict`、`manual_override`、`out_of_batch`、`no_strong_evidence`、`manual_structure`、`artist_scope_too_large`、`release_merged`、`merge_chain`、`release_too_large`、`merge_changed`、`same_artist`、`not_unlisted`、`evidence_changed`、`artist_catalog_not_ready`、`contradictory_evidence`、`approval_required`、`key_missing`、`key_invalid`、`plugin_changed`、`search_unconfigured`、`artist_web_disabled`、`model_not_configured`、`artist_already_linked`、`artist_redirected` 和 `artist_out_of_scope`。外部封面和歌词会返回 `local_present`、`occupied` 或 `suppressed` 的跳过原因，艺人图片资料另可返回 `license_missing`。未登录、非管理员、跨源、分页和数据库错误沿用治理合同错误映射。

集成测试直接调用 `curation.Writer.Apply`、`ApplyArtwork`、`ApplyLyrics` 和撤销器；`match-selection` HTTP 接口也会写入第 4 级自动值和对应。固定样本回归覆盖扫描输入、查找顺序、结构判定、自动层优先级、撤销顺序、源闸门、模型额度、艺人身份和各管理员接口。全量真实轮不作为验收门槛。

### 7.4 测试锚点

| 断言范围 | 测试锚点 |
| --- | --- |
| 发行字段显示顺序、自动值和人工值隔离、重扫不改自动层、自动写入并发与撤销顺序 | `TestPostgreSQLCurationFieldPriority`、`TestPostgreSQLCurationRescan`、`TestPostgreSQLCurationIndependentRevisions`、`TestPostgreSQLCurationRevertOrder` |
| 曲目字段同来源更新、人工优先、自动撤销、按批和按来源撤销、发行与曲目版本独立 | `TestPostgreSQLTrackAutoApply`、`TestPostgreSQLTrackAutoRevert`、`TestPostgreSQLTrackAutoBatchRevert`、`TestPostgreSQLTrackAutoIndependentRevisions` |
| 外部对应、封面、歌词的读取优先、文件回滚、重扫保持和 `AfterCommit` 清理 | `TestPostgreSQLExternalArtworkPriority`、`TestPostgreSQLExternalArtworkRescan`、`TestPostgreSQLExternalArtworkApply`、`TestPostgreSQLExternalArtworkRevert`、`TestPostgreSQLExternalLyricsPriority`、`TestPostgreSQLExternalConcurrent` |
| 程序六步查询、单曲查询、相反证据、曲目数和时长边界、命中即停 | `TestAlbumCorroboration`、`TestAlbumMethodRequirements`、`TestSingleRules`、`TestAlbumContraryEvidence`、`TestFirstHitStopsLookup` |
| 识别结论每源一行、冲突分页、快照选择、幂等和陈旧项 | `TestPostgreSQLProgramMatchResultsAPI`、`TestPostgreSQLJudgeConflictSelectionRevalidatesSnapshot`、`TestPostgreSQLProgramModelMatchSameKeyKeepsNewerConclusion` |
| 强证据归组、同外部发行整张并入、链式和人工结构冲突、撤销抑制 | `TestPostgreSQLCurationCJoinGroup`、`TestPostgreSQLCurationReleaseMergeProposed`、`TestPostgreSQLCurationMergeBlocked`、`TestPostgreSQLCurationMergeRevert` |
| 艺人署名拆分、MusicBrainz 对应、同 MBID 自动合并和已匹配发行回填 | `TestPostgreSQLCurationArtistLinks`、`TestPostgreSQLCurationAutoMergeSameMusicBrainzArtist`、`TestPostgreSQLCurationArtistLinksBackfill` |
| AcoustID 请求、缓存有效性、密钥状态、源闸门、指纹工具不可用和升级重开 | `TestLookupFingerprintRequestMappingAndCache`、`TestLookupFingerprintErrors`、`TestPostgreSQLB3AcoustIDKeyAPI`、`TestPostgreSQLB3FingerprintToolUnavailable`、`TestPostgreSQLB3LegacyWorkReopenedOnce` |
| 旧版本地辅助回归夹具（结构分工变化见[第 5 节](./curation-model-contracts.md#5-模型的工作与调用规则)） | `TestPostgreSQLLocalAssistStructuralReasons`、`TestPostgreSQLLocalAssistGroupingRevert`、`TestPostgreSQLLocalAssistDoesNotBlockRecognition`、`TestPostgreSQLCurationModelRulesDirectoryAndPriority` |
| 模型五类错误、空答、分批、共享日账、按程序查组的额度、名字否定对和艺人联网额度 | `TestPostgreSQLCurationModelDailyLimit`、`TestPostgreSQLCurationModelRulesBatch400`、`TestAlbumGroupBudget341FirstFifteen`、`TestPostgreSQLJudgeNameKeepUncertainAndLateCorrection`、`TestPostgreSQLArtistWebSearchOrderedQueue` |
| 总开关、开启者、暂停、扫描、源开关、进度、接口样本、分页、回退迁移和过滤执行计划 | `TestPostgreSQLCurationEnabler`、`TestPostgreSQLCurationSourcesGate`、`TestPostgreSQLCurationCProgress`、`TestPostgreSQLAPIResponseSamples`、`TestPostgreSQLMigrationRollbackRoundTrip`、`TestPostgreSQLCurationFilterPlans` |
