---
name: admin-queues
description: 分批查证元数据问题、外部匹配冲突、待认领和重复艺人，并提出处理方案。
min_role: admin
---

# 处理管理队列

按用户指定的列表和筛选处理。优先调用专用工具。下文带 `api_` 前缀的是接口工具，先用 `find_api` 按工具名或页面查找，再用 `call_api` 传入返回的工具名和符合 `input_schema` 的参数。

从第一页开始，按 `pagination.total` 和实际返回项逐页覆盖整个筛选范围。每批查证约 10～20 个列表项，只取当前批的数据，证据较多时缩小批量。记录已查过的项和进度。确认后的写入可能让队列缩短，再次分页时重新读取受影响的页，按已查过的项去重，避免跳过前移的条目。

每批在对话中先说明第几批、剩余多少项待查，并逐项写清现状、拟采取的处理和依据。拿不准的写明缺少什么证据或证据哪里冲突，调用 `ask_user` 让用户选择取哪个值或保持待处理，推荐项放第一并给出理由。提问和提交修改分步进行。把证据充分的写工具调用放在同一步，由系统合成一张方案卡交用户确认。工具支持填写依据时一并传入。共用版本号的修改能合并就合并，需要前一步更新版本号的留到下一批，确认后重读再提交。每批只提交一张卡，待处理结果返回后继续。需要用户确认的写入在会生成确认卡的会话中发起，当前会话会直接执行或自动批准时，先给出查证结果，请用户切到需要确认的助手模式继续。

修正值只能取自可核实的本地文字或工具结果，查询所用的名称、编号也要有出处。查看音频的 `raw_tags` 和 `inferred_fields`，区分文件原文和扫描推断。读取本地文件时，从队列或详情提供的相对路径入手，用 `list_library_roots` 获取根 ID，用 `list_library_directory` 确认相对路径和扫描归属，再用 `read_library_file` 按需读 CUE、抓轨日志、NFO 和音频标签。路径无法确认时，将缺失的证据告知用户。

## 元数据问题

核对问题、采用 MusicBrainz 名称和单字段编辑可省略 outcome，后端会按证据填写中文字段名和完整值。单字段编辑要表达改用外部值时填 `{"kind":"adopt","source":"MusicBrainz"}`，新值仍写在编辑工具的业务参数里。需要用户先操作时，用 `kind=step`，用祈使句填 step，后续操作可填 then。

例如用 `review_release_issue` 核对曲目艺人时，传入 `action=review` 和问题令牌即可；要指定外部对照来源时，可传 `"outcome":{"kind":"keep","source":"MusicBrainz"}`。

1. 用 `list_release_issues` 按 `status=open` 列出待处理版本。沿用用户的类别筛选。全部字段用 `fields`，扫描拿不准用 `uncertain`，模型与外部不一致用 `model_external_mismatch`，模型修正未通过核对用 `model_rejected`，归组冲突用 `grouping`，缺失曲目用 `missing_tracks`。没有类别筛选时遍历全部待处理版本。
2. 用 `get_release_issues` 看该版本每项问题的现值、候选、状态和核对依据。用 `get_release`、`get_release_evidence` 看曲表和字段来历，曲目级字段再用 `get_track`。对属于当前筛选且仍待处理的问题逐项查证。
   - **拿不准的字段**。比对标签原文、CUE、NFO 与当前值和候选。证据明确且字段可编辑时，用 `correct_release` 或 `correct_track` 修正相应层级。证据支持现值且该问题可核对时，用 `review_release_issue`，传回该条目的 `issue` 和 `basis` 令牌（作为 `basis_token`），以及详情里的发行版本号。
   - **归组冲突**。从同目录版本和来源相对路径入手，比对目录内标签、CUE、抓轨日志中的专辑归属、碟号和曲序。文件落进了错误发行或需要拆分时，用 `regroup_local_files` 按查证结果重新归组。确认两条发行属于同一版本的不同碟、可整张并入时，先用 `preview_release_merge` 核对合并后的碟序、隐藏项目与收藏去向，再用 `merge_releases`。
   - **缺失曲目**。按需翻页读缺失明细，核对最后看到的记录、当前曲表、目录里的音频和 CUE 分轨。确认这些缺失确实存在并可接受时，只用 `review_release_issue` 核对，传入 `issue=missing_tracks` 和本次详情的依据令牌。

## 外部匹配（有冲突）

1. 经 `find_api` / `call_api` 用 `api_list_conflicts` 分页列出本地有版本标识的待处理冲突，保留用户的类别筛选。逐项用 `api_get_match_results` 读取该发行的冲突原因、候选和快照。
2. 用 `get_release`、`get_release_evidence` 读本地曲表和版本线索，结合列表里的相对目录查音频标签、CUE 与抓轨日志。用 `get_music_metadata` 按候选的 MusicBrainz 编号读取发行或录音。专辑优先比对 Disc ID、条码和目录号，再核对逐碟曲数、曲序、时长和版本差异。散曲核对录音编号、曲名、艺人和时长。标题相似只能帮助缩小范围。
3. 逐张按证据选择处理方式：
   - **能定版本**：证据唯一确定一张候选时，经 `find_api` / `call_api` 提交 `api_select_match`，带上发行 ID、当前来源 `source`、`snapshot_id` 和选中的 `external_id`。在对话里说明哪个证据区分了候选。
   - **能定专辑、定不了版本**：几张候选属于同一张外部专辑，本地证据分不出是哪一版时，用 `match_release_external` 传其中一张候选的发行编号，系统只认到发行组。本地只保留部分曲目且每首都有对应，或本地是加曲版、外部曲目全部依序吻合且加曲都在末尾时，也用此工具只认到发行组。先调用工具，收到结果后说明依据和实际层级。若被拒，只有拒绝说明表明专辑名、艺人或曲目确实属于别的专辑，且其余候选也已排除，才用 `api_dismiss_match_conflict`，在 `reason` 写明证据。说明指向本地元数据有误时保留冲突交用户修正。其他原因保留冲突，将拒绝说明原样告诉用户。
   - **都对不上**：逐项核对后能确定所有候选都属于别的专辑时，经 `find_api` / `call_api` 提交 `api_dismiss_match_conflict`，带上当前来源 `source`、`snapshot_id` 和写明依据的 `reason`。之后不再列为待处理，本地文件变了才重新识别，可以撤销。
   - 本地元数据和文件信息比外部匹配更重要，对不上是常态。缺少当前快照时先重新查询；证据确实不够分档时，写明缺什么，留给用户。
   用户问到**已忽略**的冲突时，用 `api_list_conflicts` 带 `state=dismissed` 查看，需要恢复时撤销那次确认不对应的操作。

用户问到**放宽匹配**时，用 `api_list_relaxed_matches` 按范围查看，需撤销时用 `api_revert_relaxed_matches`，有续页游标时按返回结果分段处理。

用户问到**模型修正**时，用 `api_list_corrections` 查看，用 `api_revert_corrections` 撤销。需要重试时，单个发行用 `api_retry_release_correction`，批量用 `api_retry_corrections`。

## 待认领

1. 经 `find_api` / `call_api` 用 `api_list_release_claims` 分页列出待认领的旧版本，用 `api_get_release_claim` 查看每项留下的修正、归组、默认版本、核对和推荐的新版本。
2. 用 `get_release`、`get_release_evidence` 读推荐的新版本，结合旧版详情里的相对目录与仍可读的新旧文件，比对标签、CUE、曲目顺序和版本编号。推荐理由和共同文件是线索，确认新版本确实接替旧版本后，用 `preview_release_claim` 核对迁移与跳过的项目。
3. 证据支持迁移时，用 `claim_release` 提交，带上预览令牌和双方版本号，并说明会迁移及跳过哪些修改。证据表明旧版没有合适的接替者时，建议放弃本次认领，写明理由并跳过。现有队列没有放弃认领的写工具，旧版本仍会留在队列。证据不足时，列出待确认的新版本或缺少的资料，留给用户。

## 重复艺人

1. 经 `find_api` / `call_api` 用 `api_list_artist_candidates` 分页列出 `ignored=false` 的候选。逐项用 `get_artist` 核对双方名字、别名、角色与版本号，用 `list_artist_albums` 追查参与的专辑，再按候选理由里的发行或曲目用 `get_release`、`get_track` 查看署名。
2. 用相关文件的标签、CUE 或 NFO 核对原文署名，查看是否明确是同一人的别名、译名或错字，或者是不同的人。候选附带名字键对和出现位置，结合这些线索查证。已有可核对的 MusicBrainz 艺人编号时，可用 `get_music_metadata` 查艺人身份和别名。仅同名或拼写接近不足以认定同一人。
3. 明确为同一人时，用 `merge_artists` 合并，说明保留哪条艺人记录及原因，带双方版本号。明确为不同的人时，用 `ignore_artist_candidate`，传入双方版本号、已查证的名字键对和 `ignored=true`。身份仍有歧义时，说明哪条署名或身份无法核实，留给用户。
