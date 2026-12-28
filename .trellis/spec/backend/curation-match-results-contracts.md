# 自动整理合同：识别结论与读取

> 从[自动整理合同](./curation-contracts.md)拆出，章节编号不变。

### 2.5 识别结论的存储

`curation_work_states` 以 `(subject,target_id)` 为主键。`subject` 可为 `release`、`plugin_release`、`artwork`、`lyrics`、`artist_media` 或 `fingerprint`，并保存 `needs_work`、`manual_requested_at`、`queue_release_id`、`queue_class`、`queue_has_id`、`queue_gap`、`queue_artist_unlinked`、`queue_added_at`、`queue_identity`、`patrol_revision`、`local_rule_version`、`match_rule_version`、`identity_digest`、`gap_digest` 和 `requery_match_version`。发行结果原因还包括 `request_limit`、`ambiguous_editions`。其中 `artwork` 目标为发行，`lyrics` 目标为曲目。表保存 `rule_version`、`input_digest`、`file_digest`、`status`、`attempts`、`generation`、`retry_count`、`next_attempt_at`、`result`、`queue_release_id` 和 `updated_at`。发行状态约束包含 `pending`、`matched`、`uncertain`、`no_match`、`try_later`、`done`、`unlisted`、`no_usable_candidates`、`unmatched`、`conflict` 和 `query_error`。`file_digest` 由 SQL 函数 `curation_release_file_digest()` 计算，包含成员根、相对路径、字节数、微秒修改时间和 `releases.curation_member_signature`，使用 CUE 的上级路径。视图 `curation_eligible_releases` 只包含有 present 音频且不含播客或有声书标记的发行。

`curation_release_match_results` 每个发行和来源一行，保存 `release_id`、`source`、`status`（`matched`、`unmatched`、`conflict`）、`checked_at`、`reason`、`conflicts`、`snapshot_id`、`candidates`、`selection`、`accepted_differences`（软差异码数组）、`found_via_hint`（是否按模型线索找到）、`multiple_editions`（同组多版通过后认组）和 `match_operation_id`（产生当前版或组对应的操作）。`selection` 只在状态为 `matched` 且对应仍属于这次选择时返回。`release_match_credit_parts` 保存 `release_id`、可空 `track_id`、`role`（`release_artist`、`album_artist`、`track_artist`）、`position`、`local_text`、`name`、`artist_mbid`、可空 `artist_link_id`、`basis_link_id` 和 `operation_id`。角色为 `track_artist` 时必须有曲目标识，位置从 1 开始，组合键保证每一段唯一。删除最后一条拆名段时，仅删除由 `split_credit` 方法建立且不再被其他段引用的艺人对应。

整理读取 MusicBrainz 发行详情时，同一次查询包含碟片、录音、ISRC、流派、标签及录音与作品的关系。精确光盘命中提供曲序，光盘接口不支持深层关系，需核实的版本沿用候选详情队列。发行与发行组的结构化流派进入 `genre`，自由标签保留在快照。作品的艺人关系同时进入作品的 `credits` 与曲目的 `role_credits`，角色采用来源关系类型的小写名。局部日期保留来源精度。

`external_snapshots` 以 `(source, entity_type, entity_id, request)` 唯一标记一次请求形状，保存原始 JSON 对象及对应的 `fetched_at`。命中有效的 HTTP 缓存沿用条目的存储时间，后一次取回同一请求时更新原行。结论写入事务按当前发行对应登记快照编号。冲突结论的 `snapshot_id` 仍是候选集校验键，管理员确认后由 `selection.snapshot_id` 保留原校验键供重放；若该次选择缺少发行原文，匹配结论的 `snapshot_id` 也沿用候选校验键。仅认到发行组或录音的结论没有具体发行快照。降级 0121 会移除原文并恢复人工选择的候选编号。

`curation_match_names` 保存通过外部对应核实的 MusicBrainz 名称。字段为 `release_id`、`target_type`（`release` 或 `track`）、`target_id`、`field`、`mb_value`、`external_id`、`basis_link_id` 和 `basis_operation_id`。匹配名巡检只选至少有一首在场曲目的发行。`curation_artist_negative_pairs` 以无序规范化名字对为主键，保存 `reason`、`model`、`legacy` 和 `decided_at`。名字否定对永久阻止重复询问。

规则 111 起，识别结论由程序给出，不再登记识别项，模型队列也跳过库里留下的识别项。升级投影将这张发行两种未结清的识别项置为 `resolved/superseded`，包括在途和搁置项；之后落下新结论时，仍未结清的识别项按结论结清（`resolveLegacyMatchItems`）。

`curation_pending_items` 的历史识别项 `kind` 为 `release_match` 或 `recording_match`，状态为 `waiting_model`、`in_progress`、`resolved`、`shelved` 或 `waiting_route`。表还保存 `id`、`target_type`、`target_id`、可空 `artist_id`、`kind`、`rule_version`、`input_digest`、`identity_digest`、`route`、`evidence`、`candidates`、`conflicts`、`resolution`、`created_at`、`updated_at`、`resolved_at`、`conversation_id`、`claimed_at`、`next_attempt_at`、`attempts`、`review_retries`、`shelved_reason`、`match_rule_version`、`item_tool_calls`、`item_tokens`、`source_retry_count`、`claim_source_recovery_at`、`empty_count`、`single_request`、`reset_item_usage_on_claim`、`model_stop_code`、`artist_web_generation`、`artist_web_actor`、`artist_web_suspended` 和 `artist_web_priority`。每个目标和种类至多一条未结束项，`evidence`、`candidates` 和 `conflicts` 均为 JSON。模型和管理员读取时把外部文本按不可信文本处理。

### 2.6 识别接口与结论读取

`GET /api/v1/admin/curation/conflicts?page=&page_size=&category=&state=` 只返回可见且仍有整理资格的冲突结果，每个发行和来源一项。响应含 `items`、`pagination`、`summary`。每项包含发行标识、所属专辑组 `group_id`（UUID）、发行目录 `directory`（相对路径字符串，无目录时为空字符串）、标题、有效专辑艺人 `artist`（空时取艺人）、`artwork`、来源、状态、查询时间、原因、冲突代码、去重后的 `categories`、候选、`snapshot_id` 和置空的 `selection`。`group_id` 和 `directory` 均为必填的只读字段，分别取自 `release_effective.group_id` 和 `release_effective.relative_directory`。冲突、放宽匹配、模型修正列表的 `artwork` 均与专辑摘要相同，含 `resource_id`、`mime`、`width`、`height`，无封面时为 `null`。

冲突列表、分页、分类、进度和历史识别待办均纳入缺少本地版本标识的发行。进度按工作状态分别统计冲突和未匹配。两个列表的未处理计数均只统计尚未确认不对应的项。

类别由 `conflicts` 与非空的 `reason` 一起决定。可选参数 `category` 按冲突代码所属类别筛选，命中任一代码即列出。类别按 `structure`、`duration`、`text`、`identifier`、`grouping`、`other` 排列，映射见 `backend/internal/curation/conflict_categories.go`，未列出的代码归 `other`。省略类别返回当前状态下的全部类别。状态取值为 `open`（默认）和 `dismissed`，后者的每项带 `dismissal:{operation_id,reason,created_at,by}`，未处理项的 `dismissal` 为 null。重复传入参数或值无效时返回 `400 invalid_input`。`pagination.total` 是筛选后的结果数；`summary.total` 是全部未处理项数，`summary.dismissed` 是生效的不对应项数，`summary.categories` 只统计未处理项，始终含六个类别及其去重发行数，跨类发行在每个命中的类别计一次。摘要覆盖全部页。

`GET /api/v1/admin/curation/unmatched?page=&page_size=&state=` 按当前外部识别规则列出可见、有整理资格且工作状态和来源结论均为 `unmatched` 的发行。分页与冲突列表相同，默认每页 20 项，上限 100。状态取 `open`（默认）或 `dismissed`。响应含 `items`、`pagination:{page,page_size,total}`、`summary:{total,dismissed}`。登记的只读工具是 `api_list_unmatched`，可用 `find_api` 在“外部匹配”页检索。

每项含 `release_id,group_id,title,artist,directory,artwork,source,status,checked_at,snapshot_id,file_digest,dismissal`。本地曲表给出 `track_count,disc_count,discs:[{position,track_count}]`，按碟号列出在库曲数。版本信息取本地字段层的 `barcode,catalog_number` 和在库文件标签的 `has_disc_id`。查询经过取工作结论的 `method,mode,fingerprint`，历史结论缺少的字段为 null。声纹状态沿用 `not_reached,unavailable,used`。确认信息和封面形状与冲突列表相同。

`GET /api/v1/admin/curation/releases/{id}/match-results` 返回 `results`、`sources` 数组与 `recheckable`。`sources` 先按识别顺序（0157 起 MusicBrainz 可移动）列出已安装的识别来源，每项含 `id,name,enabled,active,inactive_reason`。有该发行结论的已删除插件按来源编号升序追加，`enabled` 和 `active` 均为 false，`inactive_reason` 为 `removed`，名称取结论的 `source_name`（插件搜索快照名称），缺少名称时用来源编号。

`results` 按 `source` 与来源表关联，保留已删除插件的结论。未执行的来源和仍安装但已关闭开关的来源没有结果行。每项含 `source`、`status`、`checked_at`、`reason`、`conflicts`、`candidates`、`snapshot_id`、`selection`、`accepted_differences`、`found_via_hint` 和 `operation_id`。所有来源的 `matched` 行都返回当前对应绑定的操作 UUID，无绑定或其他状态返回 null。删除插件后仍可用该编号撤销自动对应。不存在或不可见的发行返回 `404 not_found`，无效标识返回 `400 invalid_input`。

`status: "matched"` 的结果还带 `release_summary: {external_id,title,artist,label,date,country,disc_count,track_count,local_disc_count,local_track_count,method}`，各键均可为 JSON null。优先读取当前对应所绑定的 `external_link` 操作，外部字段缺失时查该结论保存的发行快照；核对时的本地碟曲数取操作记录，历史无记录时为 null。`external_id` 为已对应的具体发行编号。仅认到组或录音时没有此编号，也没有外部发行碟曲数。属于一张唱片的数个标签条目指向同一厂牌时给该厂牌，厂牌有歧义时给 null。`method` 沿用对应原来的标识，例如 `acoustid` 或 `artist_credit`。其他状态省略 `release_summary`。

冲突结果写入 `curation_release_match_results.candidates` 时最多保留 50 条，与前端 `matchCandidateDecoder` 的上限一致。单组按原顺序截取，多组按组首次出现的次序轮流取，每组内部保留原顺序。超过 50 组时展示前 50 组的各一条。快照标识按完整的可选候选计算。管理员从显示的候选中挑选，程序核对 `snapshot_id` 和已保存的候选，再按选中的编号读取详情。

冲突列表与发行匹配结果接口返回候选简表。候选带有 `entity`（`release`、`release_group` 或 `recording`）、`external_id,release_group_id,title,artist,date,country,track_count,barcode,catalog_numbers,method,source,status` 和快照已有的 `medium,counts,conflicts,score`。冲突列表的 `local` 含本地字段 `fields` 及逐碟曲数 `discs:[{position,track_count}]`。管家可另用 `get_release` 读取本地曲序。候选外部文本按不可信资料处理，空候选为数组。`snapshot_id` 没有快照时为 null。`selection` 含 `external_id,selected_by,selected_at,operation_ids,operation_id,by`，未选择时为 null。插件的 `external_id` 为来源自己的字符串编号。`operation_id` 为可撤销的对应操作，`by` 与[待处理合同](./inbox-contracts.md)相同。

`GET /api/v1/admin/curation/releases/{id}/match-candidates/{external_id}?source=musicbrainz&snapshot_id=…&disc=…&page=…&page_size=…` 读取当前冲突保存的同一候选。管理员通过 `api_get_match_candidate` 传入列表的本地发行、来源、快照、候选编号。可指定正整数碟号；默认每页 20 首，上限 100。响应含版本和核对依据、碟数明细、录音及按碟曲序排列的 `items` 与 `pagination`。分页总数指本次筛选范围内已存的曲目数；`tracklist_status` 标示整张发行快照曲表的 `complete,partial,unavailable`。录音候选单独返回其录音依据。资格、状态或快照已变更返回 409 `item_stale`；候选不在指定快照内返回 404。

`POST /api/v1/admin/curation/releases/{id}/match-selection` 接受 `{source,snapshot_id,external_id}`，要求 `Idempotency-Key`。后端在发行锁内重新读取快照、候选、外部发行和本地证据，选择必须仍是当前候选。摘要、文件、来源结果或候选发生变化，或已确认不对应时，返回 `409 item_stale`。已标记为“不再提出”的对应返回 `409 suppressed`。成功响应是更新后的匹配结果并包含实际 `operation_ids`。

管理员用 `POST /api/v1/admin/curation/releases/{id}/match-dismissal` 确认不对应。冲突提交 `{source:"musicbrainz",snapshot_id,reason}`。未匹配须另传列表返回的 `file_digest`，快照为空时可省略 `snapshot_id` 或传 null。理由去除首尾空白后须为 1～1000 字。服务端在治理事务中校验匹配结论、快照、整理资格和当前文件摘要。过期返回 `409 item_stale`，不同键重复确认返回 `409 conflict`。`Idempotency-Key` 必填，同键同义回放原收据 `{operation_id}`。单来源撤销删除该操作拥有的确认记录。整张形式 `{scope:"release",reason}` 在发行锁内记录 MusicBrainz 和仍安装插件中尚未忽略的 unmatched/conflict 来源及文件摘要，同时核对当前未核对的 `unidentified`。MusicBrainz 沿用单来源表；插件来源清单归属本次操作，同一文件摘要且结论仍为未匹配或冲突时生效。已有忽略保持原归属。一次 `POST /api/v1/operations/{id}/revert` 恢复整组，原有过期核对或忽略行一并恢复。后续操作已接管需要恢复的核对或 MusicBrainz 忽略时返回 `409 revert_conflict`，整笔回滚。

待处理页用 `POST /api/v1/admin/curation/releases/{id}/external-match/preview` 预览，用同路径去掉 `/preview` 确认。两者接收 `{entity:"release",source,external_id}`。MusicBrainz 接受发行编号或地址；插件接受该来源的专辑编号。预览返回 `target,edition,level,changes`，MusicBrainz 带 `matched_mbid`，插件带 `source,external_id`。`changes` 为字段改动数组。执行要求 UUID 幂等键，返回 `ExternalMatchResult` 并登记来源 `web`。点名发行直接写到所选版本，层级为 `release`。MusicBrainz 同时保存其发行组编号。撤销拥有该对应的操作后恢复先前的冲突或未匹配结论。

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

人工或管家选定 MusicBrainz 编号后，以该编号的最新详情建立对应，规则记为 `selected`。点名发行始终对应到该发行，版本字段按现有规则补空。曲名、艺人、时长、ISRC、声纹、碟曲数及文件中的发行或发行组标签差异均不影响点名。

已有发行或发行组对应（散曲为录音对应）的专辑再次识别时，不论工作状态，先按对应的归属处理；版次复核、模型复核和全部重新查询仍排在前面。

- 人工、管家或模型线索建立的对应不再核对。同一事务登记新的文件与输入摘要，工作状态为已匹配，对应不变。来源结论已是已匹配时不动；不是已匹配时按现有对应写回已匹配，清掉冲突和候选。这条路线没有查询来源，`checked_at` 保持原值。
- 程序写的发行或录音对应按编号核对，吻合就照常匹配。只到发行组的对应没有版本可核对，带着它做一次普通识别：认到就照常匹配，没认到也没有候选因 `existing_link` 被挡时采用这次的结论。编号核对不吻合，或组级对应挡住了候选时，排除本操作写的对应，重新识别一次：
  - 认回同一个发行或录音，采用这次识别的结果照常匹配，不撤回对应。登记的录音对着这张发行的另一个位置时除外，按下一条重写。
  - 认到别的且结果确定（已匹配、非 `unverified`、不是只认到共同署名），在同一事务撤回旧对应并重新排队，依据「原对应与现有曲目不再吻合」，下一轮按普通识别写入新对应。旧对应不能整笔撤回（`revert_conflict`）时保留，按没有确定结果处理。
  - 没有确定结果，保留旧对应，记按编号核对的冲突；组级对应记带着它识别的那次结论。
- 重新识别中途来源出错时保存断点，下次先核对旧对应，再从断点接着识别。组级对应的断点带着第一次识别的结论，下次不重做第一次。

配对时按碟号和曲序排列本地曲目与外部音频曲目。碟数相同时逐碟处理，曲数相同的碟按位置配对，其余碟按放宽曲名的最长公共子序列配对。碟数不同时先将两侧按全局顺序拉平，再按同一曲名规则配对。本地占位曲名只参与位置配对。未配上或外部缺少录音编号的曲目只随专辑建立发行对应。计划中的对应遇到抑制或已被其他编号占用时拒绝写入。

管家按用户选定的版本要求核对「有冲突」和「未匹配」的专辑。找到符合要求的发行时，用 `match_release_external` 提议关联。外部资料库收录有限，查完仍找不到符合要求的版本，就用 `api_dismiss_match_conflict` 提议忽略这张发行在当前来源的匹配。`reason` 写明查过什么、为什么没对上。只认出了专辑或录音、严格核对后仍分不清具体版本，也按此处理。查询失败导致核查没完成时保留待处理。遇到“不再提出”时先用 `api_list_operations` 按 `release_id` 查明撤销操作及被撤销的对应，再向用户说明。只有本地证据表明确有错时才请用户修正。

管家点名无需冲突待定项。`recording` 仅用于 `loose_unknown` 的单轨散曲，按所选录音编号直接对应到本地曲目，结果层级为 `recording`。

对应、自动字段、归组和结案在同一事务提交，各治理步骤保留独立的可撤销操作。聊天或 MCP 来源保留会话、方案或令牌标识，写入方为 `source/steward`，依据为“管家选定”。页面来源使用 `source/musicbrainz`，依据为“人工选定”。返回实际对应的 `matched_mbid`、首条 `operation_id` 及全部 `operation_ids`，同键同输入回放原收据。结案把发行状态置为 `matched`，代次加一，使用当前 `MatchRuleVersion`，结束等待的发行与录音识别项。在途识别提交时仍须核对原摘要。

管家操作没有程序批次，`LoadProgramProjectionChanges` 的 `OtherOperation` 会触发队列重新投影。程序维护按现有对应补署名、艺人和适用的封面、歌词；管家写入的自动署名字段按版本对应操作派生的键核对来源，复用字段署名回填。管理员点名执行独立于后台总开关，仍须通过 MusicBrainz 来源开关和扫描闸门。后台运行后才执行后续补齐。

`POST /api/v1/admin/curation/releases/{id}/recheck` 不带请求体，对可见且可整理的未匹配、冲突、搁置或因线索不足而识别不了的发行登记程序重查，返回 `202`。识别不了的发行也计入批量重查未定范围和进度的可重查数。单张重查也接受启用插件留下的未匹配或冲突。与 MusicBrainz 在同一语句中重排该发行共用的 `plugin_release` 工作行，工作器依识别先后逐个运行启用的插件，绕过人工请求之前的否定快照。同一张的待执行请求合并。已匹配或尚未处理的发行返回 `409 not_unlisted`。`POST /api/v1/admin/curation/model/retry` 触发当前模型失败段重试并返回模型进度。

`POST /api/v1/admin/curation/recheck` 批量登记相同范围的发行。进度的 `releases.recheckable` 是按发行去重的可重查数，单张的 `match-results` 返回布尔值 `recheckable`。已撤销候选的抑制标记继续生效。

`GET /api/v1/admin/curation/shelved` 使用标准分页，按搁置时间倒序、同一时间按项编号返回。每行有 `id, release_id, title, artist, reason, detail, shelved_at`。与模型进度共用可见性条件，独立的手动艺人批次另行统计。`POST …/shelved/{id}/retry` 重试单项，`POST …/shelved/retry` 重试全部。重试清除该项的停止原因、空答次数和退避时间，重新进入对应模型队列。批量重查与搁置重试都要求管理员、同源和 UUID 型 `Idempotency-Key`，返回 `{count}`。同一操作者重放同键同范围取得原数量，改变范围返回 `409 idempotency_conflict`。

#### 采用 MusicBrainz 写法

专辑详情依据 `musicbrainz_names` 的当前名称项调用管理员接口。写入要求同源和 UUID 型 `Idempotency-Key`。

- `POST /api/v1/admin/curation/releases/{id}/adopt-name` 接受 `{target_id,field,basis_operation_id,expected_revision}`，写人工层并返回 `{field,effective_value,revision,operation_id}`。
- `POST /api/v1/admin/curation/releases/{id}/adopt-names` 接受 `{items:[{target_id,field,basis_operation_id,expected_revision}]}`，返回 `{batch_id,count,items:[{target_id,field,effective_value,revision,operation_id}]}`。`count` 为字段项数，`items` 按请求顺序返回。同一目标的不同字段共用目标人工版本，写成一条现有的发行或曲目人工修正，因此相应响应项的 `operation_id`、`revision` 相同。
- 发行或其曲目是合法目标。每项依赖仍生效的 MusicBrainz 对应，字段由对应提供（发行 `title`、`album_artist`，曲目 `title`、`artist`）。批量接口接受 1 至 500 项；同一目标和字段仅可出现一次。同键同义重放完整原收据。

| 情形 | 响应 |
| --- | --- |
| JSON 损坏或含未知键 | `400 invalid_json` |
| 标识或幂等键非 UUID、版本号小于 1，或批量的字段无效、重复、为空或超限 | `400 invalid_input` |
| 目标当前不可见 | `404 not_found` |
| 名称值无法通过人工修正字段的校验 | `400 invalid_correction` |
| 依据过期或并非此发行的名称项 | `409 item_stale` |
| 目标人工版本变化 | `409 revision_conflict` |
| 幂等键已用于不同请求 | `409 idempotency_conflict` |
| 修正执行器没有可写入的内容 | `400 no_changes` |

批量的 `item_stale` 和 `revision_conflict` 带 `error.details: {target_id,field}`，整个请求回滚。空列表示没有可提交的建议，详情只把有效值与 MusicBrainz 写法不同的项交给采用界面。一次请求采用同一曲目的两种写法时，两项都传读取到的同一个 `expected_revision`，一次递增该曲目的版本号。验证须覆盖多目标原子提交、同目标多字段、同键重放、过期与修订冲突定位、空列表和 501 项拒绝。按发行撤销批次见[受治理操作合同](./governance-operation-records.md#44-操作分组与按发行撤销批次)。

#### 放宽规则匹配与版本保护

认到具体版本时，发行字段按两次 `release_auto_correction` 写入。第一步补 `title`、`album_artist`、`year`，第二步补 `label`、`catalog_number`、`barcode`、`edition`。版本说明取 MusicBrainz 发行的 `disambiguation`。各步检查本来源的同值及抑制标记，有实际写入才产生记录。管理员可单独撤销第二步，保留第一步及外部对应。

“放宽规则匹配”按当前可见发行去重。计入 MusicBrainz 自动匹配到版本或发行组、且接受过至少一项软差异、因同组多版均通过而认组，或因 ISRC 分散转查命中具体版本后只认组的发行。按模型线索自动查证的结果也计入。人工选定及管家聊天、MCP 点名的对应不计入“放宽规则匹配”。已撤销的对应从列表和计数中移除。“版本存疑”指接受的差异含 `barcode_mismatch`、`catalog_mismatch`、`media_format_mismatch` 中的至少一个、同组多版通过后认到组，或 ISRC 分散转查命中具体版本后只认组。只有文字差异的版本仍可列入“全部”。只有部分曲目吻合而认组时，也须满足上述纳入条件。

以下路径均在 `/api/v1/admin/curation` 下，成功返回 HTTP 200。读取需管理员会话，写入同时校验同源。

| 方法与路径 | 请求 | 响应 |
| --- | --- | --- |
| `GET /relaxed-matches/counts` | 无参数 | `{"all":12,"version_uncertain":4}`。两个整数均为发行数，可直接用于撤销前的确认提示。 |
| `GET /relaxed-matches` | `scope=all|version_uncertain`，默认 `all`。可选 `release_id`（发行 UUID）。标准 `page` 从 1 起，`page_size` 默认 50、范围 1–100。 | `{items,pagination:{page,page_size,total}}`，`total` 为筛选后的发行数。按 `checked_at` 降序，再按发行 UUID 升序。 |
| `POST /relaxed-matches/revert` | 头 `Idempotency-Key: <UUID>`，JSON 体 `{"scope":"all"}` 或 `{"scope":"version_uncertain"}`。 | `{"affected_releases":4,"reverted":9,"next_cursor":null,"skipped":[{"operation_id":"<UUID>","code":"revert_conflict"}]}`。`affected_releases` 是至少成功撤销一项的去重发行数，`reverted` 是成功操作条数。空结果为两个 0 和空数组。 |

列表的每行包含以下字段。

| 字段 | 类型与含义 |
| --- | --- |
| `release_id`、`title`、`artist` | 本地发行 UUID、有效专辑名、有效专辑艺人；无专辑艺人时使用艺人。 |
| `artwork` | 当前发行的摘要封面，无封面时为 `null`。 |
| `group_id` | 该发行当前所属的本地专辑组 UUID。专辑详情链接为 `/albums/{group_id}?release={release_id}`。 |
| `accepted_differences` | 字符串数组。同组多版通过且没有软差异时为 `[]`。 |
| `version_uncertain` | 布尔值，按上述版本存疑条件计算。 |
| `level` | `release` 为具体版本，`release_group` 为发行组。 |
| `checked_at` | 带时区的 RFC 3339 时间。历史无来源查询时间的对应取其治理操作时间。 |

首次请求固定这批发行的对应操作编号，每页最多处理 100 张发行，通过按来源撤销使用的治理执行器撤销对应及其派生操作。写入已被其他操作接管时按操作返回 `skipped` 和原因码，常见为 `revert_conflict`、`already_reverted`、`not_revertible`。请求体可带 `cursor`，首次省略。响应的 `next_cursor` 为字符串时，使用同一请求键、范围和该游标继续，直至返回 `null`。前端逐页累加两个计数；每张发行只分到一页。正常撤销会按现有各类操作的规则留下“不再提出”记录。回放以管理员和请求键为单位，同键同范围同游标返回该页首次的完整响应，包括首次计数及跳过清单。同键改范围返回 `409 idempotency_conflict`。无效续页游标、无效或缺少范围、键返回 `400 invalid_input`，无效分页返回 `400 invalid_pagination`，无法解码的撤销请求返回 `400 invalid_json`。无会话为 `401 unauthorized`，成员为 `403 forbidden`，写入来源不受信任为 `403 origin_forbidden`，数据库不可用为 `503 database_unavailable`，治理执行失败为 `500 operation_failed`。错误信封为 `{error:{code,message},request_id}`。

规则升级、手动重新查询和 90 天到期均可重查自动认组或版本存疑的对应。查询使用本地真实条码、目录号，复核同组唯一命中版本的详情。旧对应和仍由旧匹配持有的字段、新版本对应及补值、来源结论与工作状态在同一事务内提交。程序替换沿用治理记录并跳过人工撤销的抑制标记。换版按现用的发行组判断同组：MusicBrainz 合并组以后，本地登记的仍是旧编号，找到的组与登记的编号不同时读一次原对应取它现在的组，相同就算同组，一次处理最多读一次。规则升级时复核按模型线索建立的组级对应，同样用现用编号比较，登记的编号不改。手动或到期复核无唯一命中时保留当前对应并安排下次检查。升级复核未换版时继续按当前规则识别。识别时排除这张发行的旧匹配操作仍持有的对应，保留其他对应与撤销标记；若所有候选仍仅因该操作的对应而被挡，保留旧对应并在 90 天后复核。规则 112 起，只有组级对应的发行被重新认到同组确切版本时，程序在一个事务里撤回旧组对应和仍归它的补值、建立版本对应、按发行和曲目写入同一详情快照的字段并更新识别结论，依据记为“规则升级后认到确切版本”。新工作状态记录当前规则并清除升级重查标记。组级结论仍通过时保留原组对应；已有版本对应在这一步不会因识别到同组另一版而切换。无法区分时保留原对应，确定不通过时在同一事务撤回并重新排队。来源失败保留原对应并从断点重试。`GET /releases/{id}/match-results` 的 `recheckable` 和现有手动重查入口共用资格判定。
