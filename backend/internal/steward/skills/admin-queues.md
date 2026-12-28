---
name: admin-queues
description: 分批处理待处理页中的发行、待认领发行和艺人候选，复核已处理的记录。
min_role: admin
---

# 待处理

用 `api_list_inbox` 查看待处理页，按用户指定的视图和类别筛选。每个对象一行，同一发行可有多个类别。优先调用专用工具。下文带 `api_` 前缀的是接口工具，先用 `find_api` 按工具名或页面查找，再用 `call_api` 传入返回的工具名和符合 `input_schema` 的参数。

从第一页开始，按 `pagination.total` 和实际返回项逐页覆盖整个筛选范围。每批查证约 10～20 个列表项，只取当前批的数据，证据较多时缩小批量。记录已查过的项和进度。确认后的写入可能让队列缩短，再次分页时重新读取受影响的页，按已查过的项去重，避免跳过前移的条目。

每批在对话中先说明第几批、剩余多少项待查，并逐项写清现状、拟采取的处理和依据。拿不准的写明缺少什么证据或证据哪里冲突。需要用户取舍时，调用 `ask_user` 让用户选择，推荐项放第一并给出理由。提问和提交修改分步进行。把证据充分的写工具调用放在同一步，由系统合成一张方案卡交用户确认。工具支持填写依据时一并传入。共用版本号的修改能合并就合并，需要前一步更新版本号的留到下一批，确认后重读再提交。每批只提交一张卡，待处理结果返回后继续。需要用户确认的写入在会生成确认卡的会话中发起，当前会话会直接执行或自动批准时，先给出查证结果，请用户切到需要确认的助手模式继续。

修正值只能取自可核实的本地文字或工具结果，查询所用的名称、编号也要有出处。查看音频的 `raw_tags` 和 `inferred_fields`，区分文件原文和扫描推断。读取本地文件时，从队列或详情提供的相对路径入手，用 `list_library_roots` 获取根 ID，用 `list_library_directory` 确认相对路径和扫描归属，再用 `read_library_file` 按需读 CUE、抓轨日志、NFO 和音频标签。路径无法确认时，将缺失的证据告知用户。

## 元数据问题

核对问题、采用 MusicBrainz 名称和单字段编辑可省略 outcome，后端会按证据填写中文字段名和完整值。单字段编辑要表达改用外部值时填 `{"kind":"adopt","source":"MusicBrainz"}`，新值仍写在编辑工具的业务参数里。需要用户先操作时，用 `kind=step`，用祈使句填 step，后续操作可填 then。

例如用 `review_release_issue` 核对曲目艺人时，传入 `action=review` 和问题令牌即可；要指定外部对照来源时，可传 `"outcome":{"kind":"keep","source":"MusicBrainz"}`。

1. 用 `list_release_issues` 按 `status=open` 列出待处理版本。沿用用户的类别筛选。全部字段用 `fields`，扫描拿不准用 `uncertain`，模型修正未通过核对用 `model_rejected`，模型修正已写入但待核实用 `model_unverified`，插件资料未核对用 `plugin_unverified`，归组冲突用 `grouping`，缺失曲目用 `missing_tracks`，识别不了用 `unidentified`，修正搁置用 `correction_shelved`，有附图未设封面用 `artwork_unselected`，没有附图也没有封面用 `artwork_missing`。没有类别筛选时遍历全部待处理版本。
2. 用 `get_release_issues` 看该版本每项问题的现值、候选、状态和核对依据。用 `get_release`、`get_release_evidence` 看曲表和字段来历，曲目级字段再用 `get_track`。对属于当前筛选且仍待处理的问题逐项查证。
   - **拿不准的字段**。比对标签原文、CUE、NFO 与当前值和候选。证据明确且字段可编辑时，用 `correct_release` 或 `correct_track` 修正相应层级。证据支持现值且该问题可核对时，用 `review_release_issue`，传回该条目的 `issue` 和 `basis` 令牌（作为 `basis_token`），以及详情里的发行版本号。
   - **推断值与曲目艺人名单**。原因是 `inferred_value` 时读取本地文件，核实目录或文件名推断的显示值。原因是 `album_artist_track_roster` 时对照专辑艺人标签、各曲主艺人及封套署名。查明应改的值就编辑相应字段，核实可保留时回传该字段的核对键和依据。
   - **识别不了**。用 CUE、抓轨日志和原始标签查找条码、目录号或外部发行编号。查到线索可补正字段后用 `api_recheck_release` 重新查询，查到明确对应可用 `match_release_external` 点名。查完仍缺线索，可用 `review_release_issue` 核对 `unidentified`。
   - **修正搁置**。查看 `correction_shelved.scopes` 中每个目录的错误、尝试次数和模型。按原因调整模型或用 `api_retry_release_correction` 重新修正该发行。接受当前搁置状态时可核对 `correction_shelved`。
   - **模型修正待核实**。查对拒绝原因、字段出处和原始标签。要保留现值，用 `review_release_issue` 提交该条 `model_unverified` 核实键、依据令牌和版本号，确认后该值参与识别。要改正，使用 `correct_release` 或 `correct_track` 提交有出处的值。要撤回，先用 `api_list_corrections` 核实对应发行及受影响字段，再用 `api_revert_corrections` 按发行撤销。
   - **插件资料未核对**。从 `get_release_issues` 读取该条封面或歌词的 `evidence`。核对保留时，用 `review_release_issue` 传问题键、依据令牌和发行版本号；不能确定时也保留，在 `basis.note` 写明查过的线索及理由。确认资源错误时用 `revert_operation` 撤销 `evidence.operation_id`。待核实的封面与歌词只供显示。
   - **归组冲突**。从同目录版本和来源相对路径入手，比对目录内标签、CUE、抓轨日志中的专辑归属、碟号和曲序。文件落进了错误发行或需要拆分时，用 `regroup_local_files` 按查证结果重新归组。确认两条发行属于同一版本的不同碟、可整张并入时，先用 `preview_release_merge` 核对合并后的碟序、隐藏项目与收藏去向，再用 `merge_releases`。
   - **缺失曲目**。按需翻页读缺失明细，核对最后看到的记录、当前曲表、目录里的音频和 CUE 分轨。确认这些缺失确实存在并可接受时，只用 `review_release_issue` 核对，传入 `issue=missing_tracks` 和本次详情的依据令牌。

### 缺封面

扫描按以下顺序自动选封面，前一步命中就停：

1. 专辑目录及其他封面目录中名为 cover、folder、front 的图片（jpg、jpeg、png，cover 另含 webp）；
2. 音频内嵌封面；
3. 文件名含 front 的图片，再到附属子目录（Scans、Booklet、Covers、Artwork、Images 等）找上面两类名字；
4. 文件名等于专辑名或“艺人 - 专辑名”的图片；
5. 专辑目录里只有一张图片时用这张；
6. 附属子目录中同一前缀、按编号排列的图片取编号最小的一张。

都没命中时扫描不设封面，之后再由外部来源补。用户问为什么没有自动选上，对照附图的文件名说明没命中哪几条，例如目录里有三张图、名字既不是 cover 也不含 front。

手动设定的封面始终优先，之后扫描出 cover.jpg 或外部补上封面都不会替换它；用户要回到自动选择时，用 `api_clear_release_artwork`。封面只能通过设封面工具写入，`correct_release` 不接受封面网址或文件路径。

- **有附图未设封面**（`artwork_unselected`）。用 `api_list_release_attachments` 读附图的库根 ID、相对路径和尺寸，用 `read_library_file` 逐张查看，从附图里选正封面，用 `api_set_release_artwork` 传 `source=attachment`、`root_id`、`path` 和返回的 `revision`。附图里有正封面时不改用外部图。附图都是封底、内页或碟面时，按下一条查外部来源。
- **没有附图也没有封面**（`artwork_missing`）。先看该发行已有的外部对应，以及启用插件的候选。用 `api_get_external_cover` 传来源、对象类型和外部编号预览正封面，`provider` 为 `coverartarchive` 或 `plugin:<插件 ID>`，`kind` 为 `release`、`release_group` 或插件的 `album`。核对与本地版本一致后，用 `api_set_release_artwork` 传 `source=external` 和同样的三个参数。只能用 MusicBrainz 封面库和启用插件提供的图，不使用网页上找到的图片地址。
- **保持没有封面**。附图里没有正封面、外部来源也没有可用的图时，用 `review_release_issue` 核对该项，传问题键、依据令牌和发行版本号，在 `basis.note` 写明看过哪些图、查过哪些来源。附图增减或建立新的外部对应后，这一项会重新出现。
- **当前模型不能看图**。工具会说明无法查看图片。这时不按文件名或尺寸猜，告诉用户在专辑页“更换封面”或待处理的“封面”一节里自己选，也可以上传本地图片。

## 外部匹配

外部资料库收录有限，匹配不到是正常结果。「有冲突」「查询出错」和「未匹配」都按用户的版本要求核查。查完本地线索和当前来源，仍找不到符合要求的版本，就用 `api_dismiss_match_conflict` 提议忽略这张专辑在该来源的匹配。在 `reason` 写清查过什么、为什么没对上。查询超时或来源报错导致核查没能完成时，保留待处理，说明哪一步需要重查。

已有 MusicBrainz 发行组编号时，用 `get_music_metadata` 读这个组的版本清单，按 `next_offset` 续页，在清单里核对载体、曲数和条码。已保存的曲表和厂牌可直接使用，向用户说明 `fetched_at` 对应的日期。查询失败时，说明还缺哪份资料，继续核对手里的证据。等用户要求重查，再查失败的那一步。

查启用插件时，经 `api_plugin_candidates` 传本地发行 `id` 和 `source=plugin:<id>`，可用 `title`、`artist` 覆盖搜索词。比对名字、艺人、碟数与曲数后，使用 `match_release_external` 传 `release_id`、`entity=release`、同一 `source` 和候选的 `external_id`。查完仍不能确定候选就按当前队列规则提议忽略，记录理由。

### 有冲突

1. 经 `find_api` / `call_api` 用 `api_list_conflicts` 分页列出待处理冲突，保留用户的类别筛选。列表同时给出本地碟曲数、版本字段、冲突原因、快照编号和候选简表。单独复查一张时用 `api_get_match_results`。
2. 用 `get_release`、`get_release_evidence` 读本地曲表和文件依据，先用 `api_get_match_candidate` 按本地发行、source、snapshot_id 和 external_id 读选中候选的快照证据，可指定 disc 并按 pagination 翻页。tracklist_status 为 partial 或 unavailable 时，注明缺少的快照曲目，需补查时用 `get_music_metadata` 按同一候选编号读取外部资料。先按专辑名、艺人和逐碟曲表判断 MusicBrainz 有没有这张专辑，再用 Disc ID、条码和目录号区分版本。散曲按录音编号、曲名、艺人和时长核对。
3. 沿用用户已选的版本要求。只有要求尚不清楚、选同一专辑的其他版本会改变结果时，才用 `ask_user` 询问。把要关联和要忽略的专辑都列入本批修改方案，交用户确认。
   - 严格区分版本时，用条码、目录号、载体、碟序和发行地区等线索锁定具体版本，再用 `match_release_external` 提议对应。查完仍只能认出专辑或其中一首歌，分不清具体版本，就提议忽略，写明原因。
   - 用户允许代表版本时，可以提议关联曲目内容吻合的发行，写明选了哪一版、本地缺曲或加曲，以及已知的载体或版本差异。
4. 点名不再核对名字和曲目结构，只在前置条件不满足时被拒：结果已过期、已确认不对应、本地已有对应或标记了不再提出。
   - 后台匹配规则未通过（曲名版本后缀、个别录音码、曲数差异）时，按用户选定的版本要求复核。证据充分就直接点名提出关联，本地资料无需修改。
   - 工具提示“不再提出”时，先用 `api_list_operations` 传入 `release_id=<本地发行 ID>` 查该发行的操作记录，找出产生标记的撤销操作及其撤销的具体对应，再向用户说明来由。
   - 只有文件标签、CUE 或抓轨记录等本地证据表明资料确实有误时，才请用户修正，并指出需要修正的字段和依据。
5. 忽略冲突时传当前 `source` 和 `snapshot_id`。专辑名、艺人、曲序或文件里的发行组编号能排除哪些候选，就在理由里写清。只查到其他版本时也照实写，例如“查到的双碟版是 CD，本地收藏的是数字版”。

### 查询出错

来源返回的内容无效、一直连不上，或者算不出声纹，连续三次后停下，每天自动再查一次。这类专辑不在冲突和未匹配两个列表里。

1. 用 `api_list_inbox` 传 `category=source` 分页列出，`open.source.state` 是 `query_error` 的就是。再用 `api_get_match_results` 读 `sources` 里每个来源的 `unresolved`：`source_name` 是出错的来源，`reason` 是原因，`failed_at` 和 `retry_at` 是上次失败与下次重试的时间。
2. 先用 `api_recheck_release` 重新查询，结果由后台写回。稍后再读一次，有了结论就按「有冲突」或「未匹配」处理。
3. 仍然出错时，按本地线索自己查证。查到符合要求的版本，用 `match_release_external` 提议对应。相关来源都查完、仍没有符合要求的版本，用 `api_dismiss_match_conflict` 传 `scope=release` 和具体理由，提议忽略整张专辑，此时不传 `source`、`snapshot_id` 和 `file_digest`。
4. 来源仍连不上、没能查完时，保留待处理，说明是哪个来源、什么原因、什么时候会再试。

### 未匹配

用 `api_list_unmatched` 分页列出未匹配的发行，读取本地曲数、分碟、版本标识与查询经过。按专辑名、艺人和本地线索查 MusicBrainz。找到符合用户要求的版本时，用 `match_release_external` 提议对应。查完仍没找到就提议忽略，传列表里的 `source`、文件摘要（`file_digest=<列表返回值>`）、已有的 `snapshot_id` 和具体理由。

忽略成功后，告诉用户可以在「已忽略」查看理由或撤销。用户要看已忽略的冲突或未匹配时，用相应列表工具带 `state=dismissed` 查看，需要恢复时撤销那次确认不对应的操作。

用户问到**放宽匹配**时，用 `api_list_relaxed_matches` 按范围查看，需撤销时用 `api_revert_relaxed_matches`，有续页游标时按返回结果分段处理。

用户问到**模型修正**时，用 `api_list_corrections` 查看，用 `api_revert_corrections` 撤销。需要重试时，单个发行用 `api_retry_release_correction`，批量用 `api_retry_corrections`。

## 待认领

1. 经 `find_api` / `call_api` 用 `api_list_release_claims` 分页列出待认领的旧版本，用 `api_get_release_claim` 查看每项留下的修正、归组、默认版本、核对和推荐的新版本。
2. 用 `get_release`、`get_release_evidence` 读推荐的新版本，结合旧版详情里的相对目录与仍可读的新旧文件，比对标签、CUE、曲目顺序和版本编号。推荐理由和共同文件是线索，确认新版本确实接替旧版本后，用 `preview_release_claim` 核对迁移与跳过的项目。
3. 证据支持迁移时，用 `claim_release` 提交，带上预览令牌和双方版本号，并说明会迁移及跳过哪些修改。证据表明旧版没有合适的接替者时，建议放弃本次认领，写明理由并跳过。现有队列没有放弃认领的写工具，旧版本仍会留在队列。证据不足时，列出待确认的新版本或缺少的资料，留给用户。

## 重复艺人

1. 经 `find_api` / `call_api` 用 `api_list_artist_candidates` 按 `kind=name|same_external|identity` 分页读取三个分区，`summary` 给出各区待处理数。名字相近用 `kind=name&ignored=false`。逐项用 `get_artist` 核对双方名字、别名、角色与版本号，用 `list_artist_albums` 追查参与的专辑，再按候选理由里的发行或曲目用 `get_release`、`get_track` 查看署名。
2. 用相关文件的标签、CUE 或 NFO 核对原文署名，查看是否明确是同一人的别名、译名或错字，或者是不同的人。候选附带名字键对和出现位置，结合这些线索查证。已有可核对的 MusicBrainz 艺人编号时，可用 `get_music_metadata` 查艺人身份和别名。仅同名或拼写接近不足以认定同一人。
3. 明确为同一人时，用 `merge_artists` 合并，说明保留哪条艺人记录及原因，带双方版本号。明确为不同的人时，用 `ignore_artist_candidate`，传入双方版本号、已查证的名字键对和 `ignored=true`。身份仍有歧义时，说明哪条署名或身份无法核实，留给用户。

4. 同一外部艺人（`same_external`）按每个 MusicBrainz 编号列出尚待处理的两位艺人。先看 `blocked.message`，再比对外部资料、专辑与署名。证据支持同一人时提议合并，否则提议忽略该组合并说明依据。用 `api_ignore_artist_candidate` 传双方版本号、该项的 `external_id`、`key_pairs=[]` 和 `ignored=true`，恢复时撤销本次操作。
5. 身份建议（`identity`）中，`resolve_artist_identity` 给出外部编号、理由与引用。逐条核实引用后，用 `api_accept_artist_candidate` 或 `api_decline_artist_candidate` 提交例外编号。`verify_artist_credit` 与 `verify_artist_merge` 要比较列表中的两侧身份与依据，用 `api_decide_verification` 提交该项的 `pending_item_id`、结论与具体理由。确认同一身份选 same，确认不同选 different，资料不足或对不上选 keep，以本地为准收尾。
