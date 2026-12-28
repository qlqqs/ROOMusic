# 自动整理合同：艺人资料与介绍

> 从[自动整理合同](./curation-contracts.md)拆出，章节编号不变。

## 6. 整理艺人

艺人身份联网是管理员手动触发的独立功能，不依赖自动整理总开关，也不创建专辑整理项。单艺人入口为 `GET /api/v1/artists/{id}/web-search` 和 `POST /api/v1/artists/{id}/web-search`。全量队列为 `GET /api/v1/admin/curation/artist-web-search`、`POST /api/v1/admin/curation/artist-web-search` 和 `DELETE /api/v1/admin/curation/artist-web-search`。

队列状态为 `idle`、`running` 或 `stopped`，单项状态为 `none`、`queued`、`running`、`shelved` 或 `waiting_human`。输入摘要包含艺人有效姓名、别名、发行结构、文件摘要、规则版本和来源配置。摘要未变化且已有结论或候选时不重复入队。停止只阻止尚未发出的项，恢复继续当前代次。

模型只能提交 `source=musicbrainz`、合法 MBID、候选名称、说明和 1–5 个引用 URL。程序读取候选艺人及其发行，用曲数、碟曲数、曲序和时长与本地发行逐张核对。结构吻合时通过现有治理入口写入艺人、发行和曲目对应，并唤醒图片和简介投影。没有结构吻合时写入 `curation_model_exceptions` 的 `open` 候选，由管理员通过 `POST /api/v1/admin/curation/exceptions/{id}/accept` 或 `/decline` 决定。候选过期时返回 `exception_stale`。

艺人已存在对应、已重定向或未配置模型与网页来源时，单艺人接口返回相应冲突。艺人图片和简介只在 MusicBrainz 对应建立后由资料队列补齐，排在专辑识别之后。

### 6.1 艺人联网队列字段

`curation_artist_web_queue` 是固定单行表，`state` 为 `idle`、`running` 或 `stopped`，保存 `generation`、`actor_id`、`started_at`、`stopped_at`，以及全库入队进度 `fill_actor`、`fill_after`（迁移 0193）。全库 POST 只在短事务里把队列置为运行中、取消本代次挂起并登记 `fill_actor`（发起人）与空的 `fill_after`，随即返回；模型调度器每轮先调用 `Writer.FillArtistWeb`，按艺人 UUID 升序每页 200 位：证据在事务外计算，短事务锁住队列行、核对 `fill_actor`、`fill_after` 未变后写入待定项并推进 `fill_after`，最后一页清空两列；还有下一页时立即再领一轮。候选列表在进程内缓存，重启后按 `fill_after` 重新取候选并从其后继续。入队进行中重复 POST 复用当前代次并从头重新入队（已入队且输入未变的跳过）；DELETE 清空两列，入队在页与页之间停止。入队未完成时队列状态为 `running`，可停止。艺人待定项 kind 为 `artist_identity`，保存 `artist_web_generation`、`artist_web_actor`、`artist_web_suspended` 和 `artist_web_priority`，并按代次、优先级和艺人标识建立索引。艺人状态响应为 `{configured,can_start,can_stop,queue,usage,state,candidates}`。`queue` 含 `generation`、`position`、`total`，`usage` 含 `tool_calls`、`tokens`、`tool_call_limit=10` 和 `token_limit=50000`。候选项含 `exception_id`、`source`、`external_id`、`name`、可空 `description`、`note` 和 `citations`。

单艺人 POST 未配置网页搜索返回 `409 search_unconfigured`，未配置模型返回 `409 model_not_configured`，已有对应返回 `409 artist_already_linked`，已重定向返回 `409 artist_redirected`，不在主署名范围返回 `409 artist_out_of_scope`。重复 POST 复用当前代次，不创建重复项。全量队列 POST 返回 `202` 和 `{state,generation,total,queued,running,processed,configured,can_start,can_stop,retry_at}`（入队在后台进行，返回时 `total` 可能尚未包含全部艺人），DELETE 将当前代次处于 `waiting_model`、`waiting_route` 或 `in_progress` 的项挂起并标记 `artist_web_suspended=true`，GET 返回队列统计。接受或否掉只接受手动队列 `resolve_artist_identity` 候选，其他项返回 `404`。艺人候选接受和否掉沿用 `POST /api/v1/admin/curation/exceptions/{id}/accept` 与 `/decline`，接受响应为 `{exception,operation_ids}`，否掉响应为 `{exception}`。

### 6.2 艺人资料投影

已建立 MusicBrainz 艺人对应后，`artist_media` 队列按艺人家族的有效对应查询图片和简介。图片与每种语言的简介分别比较等级。家族内同项的手动行或同级及以上自动行使写入返回 `occupied`，只替换同语言的低等级行。采纳简介建议也只按该语言判断过期。资料操作目标为艺人，表为 `artist_external_artworks` 和 `artist_external_bios`，图片与简介分别使用 `artist_external_artwork` 和 `artist_external_bio`，保存 `basis_source`、`basis_id`、许可和资源或文本快照。图片大小和格式先由受管图片存储校验，简介最多 4000 个 Unicode 字符。来源条目被抑制时返回 `suppressed`，缺少许可名时返回 `license_missing`，通过 `nothing_to_apply` 结束并返回跳过原因。

资料读取按来源等级和可见身份家族合并。默认图片源依次为 Fanart.tv、TheAudioDB、Commons、插件。默认简介先查中文维基百科、TheAudioDB 中文、英文维基百科、TheAudioDB 英文，再按语言和安装顺序查插件。自定义顺序时按来源依次查询，每个简介源先查中文再查英文。同一语言首次写入成功或返回 `occupied` 即算命中，本轮不再查询该语言的后续来源，另一种语言继续独立查询。`suppressed` 不算命中。资料队列也处理只有 Wikidata 对应的艺人以及插件来源。图片和中英文简介均达许可等级才跳过，三者都没有才记 `no_match`。艺人对应变化时按依据清理，恢复简介时按 `(artist_id,lang)` 核对归属和冲突。

`artist_link` 把 MusicBrainz 编号换成另一个、新条目没有给出 Wikidata 时，撤下与旧编号由同一操作写入的 Wikidata 对应，以它为依据的图片和简介随之清理；只看这位艺人自己的行，不动并入方的对应。只换 Wikidata 时保留 MusicBrainz 编号。撤销时整行写回被撤下的对应及其资料，原来那次对应仍可继续撤销。撤销前又填了别的 Wikidata 时保留后填的，旧对应和以它为依据的图片、简介都不恢复，也不算冲突；其余要恢复的资料位置已被后来的内容占用时仍返回 `409 revert_conflict`。

艺人图片和简介操作支持单条、按批次和按来源撤销，撤销标记主题为 `artist_image` 或 `artist_bio`，标记值为 `{source,external_id}`。提交后清理图片前按内容寻址存储键统计引用。

### 6.3 外部来源先后

按 [ADR 0012 D6](../../../docs/architecture/adr/0012-plugin-sources-in-curation.md) 分别存放 `identification`、`cover_art`、`lyrics`、`artist_image`、`artist_bio`、`album_description` 的先后。`Sources.Order(ctx, capability)` 返回有序来源 ID 和读取错误。封面、歌词和艺人资料查询依次尝试，调用时仍走来源闸门。网页搜索由模型流程取用。识别组默认先列 `musicbrainz`，再列声明 `album_search`、`track_search` 或 `file_id_lookup` 的插件；MB 可与插件一样移动（0157），它的位置只影响外部字段显示先后，插件识别执行方只取插件的相对先后。

迁移 `0150` 建立 `curation_source_order(capability,source,position)`（来源和位置各自在能力内唯一）与 `curation_source_order_versions(capability,version)`（初始版本为 `0`）。默认先列内置来源，再按安装时间及插件 ID 排序。保存覆盖该能力的整列。读取过滤不再支持该能力的来源，再按默认规则补齐新来源。注册集合变化推进相关能力版本，删除插件同时删除它的全部先后行，同 ID 替换保留位置。

- `GET /api/v1/admin/curation/source-order` 返回 `200` 和 `{items:[{capability,version,sources:[{id,name}]}]}`。未调整的能力也返回默认列表。
- `PUT /api/v1/admin/curation/source-order/{capability}` 接收 `{version,sources:[id,…]}`。返回 `200` 和更新后的单个 `{capability,version,sources:[{id,name}]}`。同序提交复用版本。两者均要求管理员会话，写入另校验同源。
- 请求 JSON 无效返回 `400 invalid_json`。缺少或无效版本、能力无效、来源缺漏、未知或重复返回 `400 invalid_input`。有效请求的版本过期返回 `409 order_conflict`。会话失效返回 `401 unauthorized`，成员或同源校验失败返回 `403 forbidden`、`403 origin_required` 或 `403 origin_forbidden`，数据库故障返回 `503 database_unavailable`。

识别先后由 `curation_identification_order`（0157 起 MB 与插件按保存的位置同表排序，未保存时 MB 在前）提供给 `fieldlayers`，再通过 `fieldresolve.Object.ExternalOrder` 传给字段规则。外部层按该先后取值，未列出的来源靠后且按来源 ID 字母序。识别先后变更与 `catalog_external_order_refresh` 标记同事务提交。发行或单首曲目的同一字段至少有两个外部来源时才标记其发行。目录维护按批刷新字段及相关投影，每批完成后删除已处理标记。

验证包括默认查询顺序、调整后插件优先、识别的首位锁定、旧版本并发冲突、插件安装追加与替换保位、插件删除清行，以及同字段竞争的发行按新先后重算。

### 6.4 专辑介绍（0190、0191）

每个发行版本按 `zh`、`en` 各存一份介绍。外部表 `release_external_descriptions`、手动表 `release_manual_descriptions`，等级与艺人简介共用 `catalog.MediaRank`：手动 4、有许可的外部来源 3、插件 2、`web_search` 1。外部行保存 `basis_source`/`basis_id`（`musicbrainz` + 发行组 MBID，或插件按名字时 `plugin` + `plugin:<id>`）；写入前用 `catalog.CurrentReleaseGroupMBID` 复核，发行组已变返回 `stale`。改 MB 对应或撤销对应时由 `withdrawLinkedFields` 同事务撤下旧依据的介绍，不写屏蔽；只有单独撤下时才单独推进 `auto_revision`，随对应一起撤下时整个操作只推进一次。

- 程序主题 `album_description`（`ProgramQueueSubjects`、后台队列与来源先后同名）：识别未结束时 `waiting`；沿用艺人简介的来源与语言顺序，跳过同语言内不高于现有等级的来源。每种语言首次写入成功或返回 `occupied` 即算命中，本轮不再查询该语言的后续来源。`suppressed` 不算命中。两种语言都已达到许可等级、命中或查完来源后结束本轮。判断重试时，已命中的语言只看排在命中来源之前、等级更高的来源有无可重试的失败。未命中的语言按原有等级判断。任一语言需要重试就记 `try_later`，否则记 `done`。摘要含发行组、规范化标题与艺人、两种语言的来源与依据、插件摘要、屏蔽与来源配置。
- 迁移 0191 将上述两表和 `artist_external_bios`、`artist_manual_bios` 的主键改为对象编号加 `lang`，保留原数据。回退时每张表为每个对象各留一行。手动表优先保留中文，外部表保留最高等级的一行，同级取中文。移除手动行后仍能显示外部介绍。完整恢复须用升级前备份。
- 两种队列按中英文较低等级投影。升级靠证据摘要变化重跑一次，不改 `resourceRuleVersion`。单语来源耗尽后摘要不变就不再重跑。写入与崩溃恢复共用 `description/<provider>/<lang>/<ID>`、`bio/<provider>/<lang>/<ID>`，只用来源和编号会使 TheAudioDB 两种语言的写入互相冲突。
- 操作类型：`release_external_description`（`{kind,source,external_id,text,lang}`）与 `release_manual_description`（`{kind,before,after}`，快照为 null 或 `{text,lang,operation_id}`）。手动写入、标错和撤销按对象与语言定位。撤销外部介绍写屏蔽，主题 `album_description`，值 `{source,external_id}`。简介同理。维基百科按各语言网址屏蔽，TheAudioDB 和模型共用编号时两种语言均被屏蔽，已存的另一语言保留。
- 接口：`PUT /api/v1/releases/{id}/description`（`{expected_revision,text,lang}`）与 `POST /api/v1/releases/{id}/description/reject`（`{expected_revision,lang}`），都要求 Idempotency-Key，返回 `{operation_id,release_id,revision,layer}`；`expected_revision` 是发行详情的 `revision`。发行详情 `description` 为 `{text,lang,source,source_url,license,license_url,citations}` 或 null，手动行的 source 为 `manual`。
- 管家精确读取用 `api_get_release_description`、`api_get_artist_bio`，保存用 `api_update_release_description`、`api_update_artist_bio`，标错用 `api_reject_release_description`、`api_reject_artist_media`。介绍和简介都要求 `lang` 为 `zh` 或 `en`，图片标错不传语言。

### 6.5 模型补全介绍（艺人与专辑共用）

模型整理的一层，有自己的开关与暂停（`curation_settings.description_enabled`、`description_paused`，默认关闭），打开后自动运行，没有手动入口与单独额度。待定项 kind 为 `release_description` 或 `artist_description`，走自动通道，不使用 `artist_web_*` 列；模型任务类型与后台队列 id 为 `description_model`。

- 候选：登记时按 `curation_settings.enabled_by` 查 `users.locale`，`en` 取 en，其余取 zh，写入证据 `lang`。同语言的手动和外部行都算已有。发行为可见、缺该语言介绍、`album_description` 已 `done` 且不 `needs_work`、未被屏蔽、标题与艺人不是占位值；艺人为在库主署名的规范艺人、家族内缺该语言简介、`artist_media` 为 `done` 或 `no_match`（外部来源图片和简介都没查到时记 `no_match`，正是最需要补写的艺人）且不 `needs_work`、未被屏蔽（已有外部身份对应也可以补）。领取前重查候选与证据摘要，失效以 `input_changed` 结清。
- 登记：`SaveWorkState` 把这两个主题写成上述完成状态时同事务调用 `descriptionPage` 登记，状态 `waiting_model`；相同摘要的搁置项不重开，规则升级重开空答项时不包括介绍项。存量由调度器在整理首次可用时（进程启动、模型设置更新时间或开启账号目标语言改变后）`BackfillDescriptions` 分页补登一次（每页 200，跳过已有 open 项；已搁置项重新登记，摘要变化才重开，失败下轮重试）。若待补项的目标语言已变，领取前结清旧项，并在同一事务中检查新语言是否仍缺，缺则重新登记。搁置项被重开时置 `reset_item_usage_on_claim`，下次领取把单项调用、token 与来源重试计数归零（与人工重开一致）。
- 调度：`allows(DescriptionModel)` = 模型补全开启、未暂停，且 `web_search` 可用，不受模型修正开关与拒绝率自动暂停影响；顺序为本地、识别、核对、修正、模型补全、重判；每会话一项；actor 为整理开启者。全库重做的判断阶段不等待介绍项。
- 来源重试：与认人队列共用 `SourceUnavailable` 记录；本项因联网来源暂不可用而未提交也未搁置时，按恢复时间释放，不计空答。
- 额度：只受共用每日预算、单次请求上限和 StepLimit 25 约束，没有每项与每轮上限；单项额度只属于认人队列（`TaskKind.UsesWebTools` 表示需要联网工具，单项额度另判）。
- 模型只能用 `web_search`、`fetch_page`、`submit_description`、`shelve_pending_item`；提示词 `descriptionModelPrompt` 由主代理编写（`app/curation_model.go`）。首条消息字段：专辑 `item_id,title,artist,artists,year,album_type,local_track_count,local_tracks,labels,release_group_mbid,known_links,lang`，可选 `existing_description,reference_links`；艺人 `item_id,name,aliases,albums,known_links,lang`，可选 `existing_description,reference_links`。evidence 里曲目数仍叫 `track_count`，`artists` 为专辑署名拆分后的艺人名，`local_tracks` 只在本地曲目不多于 5 首时给曲名。`reference_links` 在领取时经 MusicBrainz 客户端取发行组或艺人（`known_links` 里的 musicbrainz 编号）的 url-rels，只留参考类类型、按类型排序、最多 12 条，只进题面不进摘要，来源关闭或失败时省略。`existing_description` 取证据 `existing`，为另一语言当前显示的那份。外部行给 `{lang,source,source_url}`，手写给 `{lang,source:"manual",text}`，没有则省略。该证据随摘要参与重开判断。
- `submit_description` 输入 `{item_id,text,lang,citations:[{url,title}] 1..5}`，`lang` 与本项目标不符、正文不是 20–4000 字纯文本时，返回 `validation_failed`（`tool.CodeInvalidInput`）。每个引用 URL 必须出现在本项的搜索结果或成功读取记录里（否则 `invalid_citation`，直接拒绝，不走“先写入、标待核实”）；至少一页含名称，专辑要求同一页同时含标题，以及完整艺人名或 `artists` 的每一位（否则 `no_evidence`）。若本项成功用 `fetch_page` 读取并引用了 `existing.source_url`，名字核对直接通过。仅搜索命中不豁免，手写正文也不能代替网页引用。比对用 `textnorm.DescriptionText`：在 `MatchText` 之上把日文新字形折回旧字形（内嵌 OpenCC `JPVariants.txt`）、`&` 视为 and、去掉标点符号与空格，只用于此处。不含汉字、假名、韩文的名字另可按词比对：同样规范化后按非字母数字切词，每个词都在该页的词集合里（整词相等）即算出现，不要求相连、不管顺序。被截断的 `fetch_page` 读取按调用输入的 url 记为已读，核对时重新抓取全文。写入与结清同一事务：专辑走 `ApplyReleaseDescription`，艺人走 `ApplyArtistBio`，source `web_search`、external_id `release`/`artist`、等级 1，首条引用作 `source_url`；撤销写屏蔽，之后不再进入候选。
- 后台队列表 `description_model` 行与 correction 行同形（`modelQueue`，开关与暂停取模型补全自己的），剩余数为等待模型、等待路线与处理中的介绍项。没有单项或队列接口，也没有管家启停工具。
