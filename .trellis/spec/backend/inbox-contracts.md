# 待处理列表合同

`GET /api/v1/admin/inbox` 仅管理员可读。无会话返回 401，普通成员返回 403。
`view` 缺省为 `open`，另可取 `done`。`category` 可省略，只接受当前视图的单个类别；非法筛选返回 `400 invalid_filter`。
`page` 从 1 起，`page_size` 默认 50、最大 100；非法分页返回 `400 invalid_pagination`。

响应包含 `items`、`pagination:{page,page_size,total}` 和 `summary:{open,done}`。
两份摘要各自包含 `all` 和下表列出的全部类别，空类别返回 0。一个对象在每个命中的类别计一次，在 `all` 中只计一次。
`total` 是本次筛选的对象数。摘要覆盖全库，与当前视图、筛选和页码无关。摘要、`total` 与次序来自缓存的索引，本页详情现查，两者的差别见“索引与复核”。

| 视图 | 类别 | 纳入条件 |
| --- | --- | --- |
| open | source | 可见且有整理资格的发行没有任何来源认出，且 MusicBrainz 或仍安装的插件有尚未忽略的当前未匹配或冲突，或启用的来源查询出错且尚未忽略；或发行有未核对的 unidentified 问题 |
| open | fields | 未核对的字段问题，含插件资料 |
| open | artwork | 未核对的封面问题，缺少封面或有封面待选 |
| open | grouping、missing_tracks、correction_shelved | 分别有未核对的归组、缺失曲目、修正搁置问题 |
| open | claim | 满足旧发行认领条件 |
| open | artist | 已发布的艺人资料中有未忽略的名称候选、同一外部艺人或待决定的身份建议 |
| open | report | 已有调查结论的后台报告（origin=background、state=ready） |
| done | reviewed | 有与当前依据相符的核对；缺失曲目按逐曲依据判断 |
| done | ignored | 当前文件摘要对应的来源忽略仍生效，或名称候选仍被忽略 |
| done | relaxed | 当前仍生效的 MusicBrainz 放宽匹配 |
| done | corrected | 有生效中的模型修正值 |

每项含 `key,kind,at,open,done`。发行使用 `release:<id>`，带与问题列表相同的 `release,group_id,edition`；认领使用 `claim:<id>`，带与认领列表项相同的完整 `claim`；艺人使用 `artist:name:<left>:<right>`、`artist:same_external:<外部编号>`、`artist:identity:<exception|pending>:<id>`，带原队列项 `artist`。同一艺人键有多个可操作的名字分块或艺人对时，显示最新的一项；同时间按原队列先后取首项。处理后可继续处理该键下的其余候选。艺人索引正在重建时，只统计其余已可读的对象。

同一外部艺人的 `blocked` 按自动合并的次序取首个原因：外部对应、并列署名与分开决定、范围预算。并列署名与分开决定对当前页一次批量核对，只包含外部对应成立的艺人对，不逐对查询。

问题报告的键为 `report:<id>`，时间取报告创建时间。独立的 `report` 属性是与按编号读取接口相同的完整报告资源，`open` 与 `done` 均为 null。关闭后从列表和计数中移除。字段见[管家问题报告合同](./steward-report-contracts.md)。

待处理发行的 `open` 含 `source,artwork,fields,plugin,grouping,missing_tracks,correction_shelved`。`source` 为空或 `{state,candidates}`，状态按 conflict、query_error、unmatched、unidentified 的优先顺序选取：能立即选版本的在前，结论不全的排在未匹配之前。候选数为尚未忽略来源的候选条数之和。`artwork` 为空、`artwork_missing` 或 `artwork_unselected`。`plugin` 是 `fields` 中 plugin_unverified 的子计数。归组和搁置为布尔值，字段和缺失曲目为条数。其余对象的 `open` 为 null。已处理对象的 `done` 按类别给出 `{category,count,at,by}` 数组；待处理对象的 `done` 为 null。

已删除插件的有效对应仍算已认出。它留下的未匹配或冲突结论仅在详情可见，不计入 open 列表、摘要、候选数或整张忽略。撤销最后一个对应后，有已安装来源的待处理结论时，该发行才因该结论重新进入来源类别。

全表按 `at` 降序、`key` 按字节升序排列后分页。时间为 RFC 3339。

## 索引与复核

`inbox.Reader` 把两个视图全部对象的键、时间与类别存成有序索引，过滤、分页与计数都在内存里做，翻页与切换类别不执行整库查询。

- **缓存**：由 `platform/revisioncache` 保存，修订号是 `catalog_read_versions` 的 `catalog+indexes+merge_inputs+inbox`。等待上限 1 秒，重建间隔下限 30 秒。来源开关（`curation_source_settings`）不推进修订号，开关变化时换一份新缓存，本次请求等首次构建完成。应用级测试用 `app.WithIndexRefreshGap` 缩短间隔，它同时作用于待认领集合。
- **认领项**：不进索引，每次请求取 `governance.Store` 的[待认领集合](./claim-contracts.md)，按同样的次序并入。
- **复核**：一页的键确定后，在一个只读可重复读事务里按键现查详情，并重新判断是否仍属于当前视图与类别。各项的内容、类别与时间都取现查结果。
- **滞后**：已处理的项立即从页内消失，后面的项不往前补，所以一页可能不足 `page_size`。新出现的项、次序、`total` 与摘要最多晚一个重建间隔（重建较慢时为耗时的两倍）。重建失败时继续用旧索引，记录 `inbox_index_rebuild_failed`。
- **上限**：索引超过 20 万项时不缓存，每次在同一事务里现算本页的键与计数，再走同样的按键读取，此时没有滞后。
- **新增种类**：整库语句与按键语句共用同一段判断，不各写一份。整库语句读取新的表时，确认它的写入推进上面四个域之一。

- 待处理发行取尚未忽略来源的 `checked_at`、查询出错来源这一轮首次失败的时间（`retry.since`，没有时用工作行的更新时间）与未核对问题的 `detected_at` 的最大值。每天自动重试不会让出错的发行重新排到前面。历史来源结论无时间且没有问题时取发行创建时间。
- 认领取原列表的 `last_seen_at`。名称候选用证据发行的归组观测时间，缺少归组证据时用发行创建时间。同一外部艺人用该编号最近建立艺人对应的时间。身份例外用创建时间，待核实项用更新时间。
- 已处理发行取最新有效操作的创建时间。同一类别有多项时，`count` 为有效条数，`by` 属于最新操作；时间相同时优先操作 UUID 升序。名称候选取所示分块最近忽略操作的时间和处理者。

`by:{kind,user,model}` 从操作记录推断。网页用 `user`，返回 `user:{id,username}`；早期未写 origin 的网页核对、忽略同样按操作者记录展示。聊天或 MCP 用 `steward`。整理来源的 `provider_kind=model` 用 `model`，模型名取 `provider`。其余自动处理和放宽匹配用 `program`。对应类型之外的 `user` 和 `model` 均为 null。
