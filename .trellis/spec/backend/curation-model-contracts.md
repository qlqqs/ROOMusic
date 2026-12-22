# 自动整理合同：模型的工作

> 从[自动整理合同](./curation-contracts.md)拆出，章节编号不变。

## 5. 模型的工作与调用规则

规则 111 起，识别不再交模型（ADR 0010）。整理模型通过以下入口工作。

1. 本地辅助。只做结构：核对目录内完整的文件归组及碟曲顺序，将符合 `checkedGrouping` 约束的分配写入可撤销的 `local_model_groupings` 和 `local_model_grouping` 操作，由扫描应用。归组可调整标为推断的碟号和曲号，真实标签仍须相符。文字、编码与艺人拆分交模型修正。
2. 收尾核对。保留 `verify_*`、`release_merge` 和 `artist_identity`。对上 MusicBrainz 后比较名字差异，或在手动艺人联网功能中提出 MusicBrainz 艺人候选。结构核对通过才写对应，不能核对的候选进入人工确认。
3. 模型修正。零工具文本调用按目录填写带出处的文字和版本线索，见[第 5.5 节](./curation-correction-contracts.md#55-模型修正层)。

模型不进行巡检、独立审查或整理链内网页联网。模型未配置时程序照常执行可确定步骤，需要选择时保持原样。

模型错误分为配置缺失、额度达到上限、临时提供方错误、请求被拒和空返回五类。配置缺失不创建会话，额度达到上限保留待定项并记录下一次可用时间，临时错误暂停整个模型段，请求被拒的单项搁置，空返回按项规则结束或重试但不写成未匹配。SSE 流内错误帧未判出明确类别且不属于配置类错误时，按临时错误处理。请求被拒的单项搁置，`temporary` 暂停整个模型段。模型日用量由 `curation_model_usage` 合并记录，单次请求默认最多发送 272000 输入 token，设置值允许 1–10¹²。艺人联网单项最多 10 次工具调用和 50000 token。每次新项和重试前检查共享额度，实际 usage 通过 `RecordItemUsage` 记账。

本地辅助待定项状态为 `waiting_model`、`waiting_route`、`in_progress`、`shelved` 或已结束状态。结构项沿用原会话领取。提交时复核规则版本、会话、输入摘要和扫描稳定性，过期项不写入。

本地辅助使用 `LocalRuleVersion=5`，以目录范围建项。不能识别碟片子目录时使用 `unknown_disc_directory`，同一目录混入多张发行时使用 `mixed_directory`，缺少或无法确定曲号、碟号时分别使用 `missing_position`、`missing_disc`。范围内全部发行稳定后才能领取。规则变化后结清未完成的旧项。识别独立取项，归组后的重扫产生新的发行输入。

管理员可通过聊天或 MCP 调用 `regroup_local_files`。预览和 `Writer.SubmitStewardGrouping` 按 `root_id` 与目录内的已扫描音频构造同一个目录连通范围。所选目录只有子目录时，其下的发行仍须属于同一连通范围。库根目录（`""` 或 `"."`）下的文件不产生连通键，自动整理不会把库根发行连在一起；显式归组时改以 `albums` 提交的文件反查所属发行作种子并合为一个范围，提交的文件须都在库根下，库根其他发行不进范围。保存方案时，方案目录内不属于本次分配的现存文件写入 `other_paths`，扫描时不会因这些文件丢弃方案。库根可独立存放散曲，新增方案外音频按普通扫描处理，仅方案中的子目录会因新增方案外音频而让整份方案失效。文件路径相对于根，CUE 以父音频路径及各分轨的 `track_id/disc/track` 提交。预览列出现有发行 ID、标题和分组后的文件位次。执行在治理事务内重新核对管理员、范围和扫描状态，允许在自动整理关闭时运行。

| 拒绝码 | 条件 |
| --- | --- |
| `scan_running` | 有扫描进行中，稍后重试 |
| `not_stable` | 范围内有发行尚未进入 `curation_stable_releases` |
| `protected` | 列出有外部对应、人工合并、调整专辑组或管家归组的发行 ID、标题及原因，提示先用 `revert_operation` 撤销 |
| `invalid_grouping` | 范围不连通（列出各范围的发行 ID、标题、目录与连通依据）、库根归组提交了子目录文件、夹带范围外文件、文件重复或遗漏、同张同碟曲号重复、碟轨与真实观察冲突、CUE 分轨不完整或散曲与其他文件合并；返回具体冲突 |
| `not_found` | 目录没有已扫描音频 |
| `idempotency_conflict` | 同一管理员用同一键提交不同请求 |

管家归组沿用 `local_model_grouping`、来源快照和撤销执行器。操作记录以确认管理员为操作者，origin 记录 chat/mcp、会话或令牌来源和服务端确认的管理员 `confirmed_by`；公开操作列表的来源摘要省略确认者。相同键和输入重放原响应。写入和撤销后将相关发行标为未确认，并把变化时间设为已满 60 秒；提交后请求确认扫描。文件和 CUE 区间由扫描再次核对，下一次扫描完成后可用 `list_library_directory` 确认。非整理来源的有效归组按分配文件的当前归属保护拆分后的每张发行，本地辅助不会改写这些发行或覆盖其目录分配；撤销后解除这份保护。

### 5.1 模型状态、额度和批次

模型进度 `state` 为 `idle`、`running`、`paused`、`disabled`、`waiting_for_scan`、`limit_reached` 或 `unavailable`，不会产生 `waiting_review`。`pause_kind` 的取值与错误类别一一对应。

| 错误类别 | `pause_kind` | 后续处理 |
| --- | --- | --- |
| 配置或模型能力拒绝 | `configuration` | 暂停到配置修改或手动探测成功 |
| 上游余额或账户额度用尽 | `provider_quota` | 暂停，每小时最多一次小探测 |
| 临时 429、5xx、超时或断流 | `temporary` | 单步短重试（`provider.BackgroundRetry`：最多五次、十秒内发起）后按 5 秒起倍增，最长 180 秒，`Retry-After` 较长时按它 |
| 回复为空 | `empty_replies` | 单项按 5、10 秒重试，三次后记 `no_result`，十项连续空答暂停 |
| 请求被拒或 JSON 字段无效 | 无独立 `pause_kind`，被拒单项搁置，十项相同拒绝后为 `configuration` | 整批 HTTP 400 拆成单项，单项记搁置原因；修正范围整批被拒都拆成单项 |

模型段还返回 `configured`、`reason_detail`、`retry_at`、`can_retry`、`context_hint`、`unavailable_reason`、`model`、`today`、`daily_token_limit` 和 `items`。`unavailable_reason` 包括 `not_configured`、`key_needs_reentry`、`tool_unsupported`、`tool_unsupported_override`、`enabler_unavailable`、`source_disabled`、`configuration`、`provider_quota`、`empty_replies` 和 `provider_error`，其中 `configuration`、`provider_quota`、`empty_replies` 是模型暂停时带出的暂停类别。暂停类别 `temporary` 对外写成 `provider_error`，达到日上限时 `pause_kind` 为 `daily_limit`。整理和手动艺人联网共用 `curation_model_usage` 的服务器本地日账。主模型、模型摘要和艺人联网都计入，管家普通对话不计入。`model_concurrency` 默认 4，允许 1–16。调低并发时在途项继续，运行数降到上限以下才补位。

调度顺序为本地辅助、收尾核对、模型修正，其中手动艺人联网项优先于其他项。会话批次最多领取五个到期项，修正文本批次最多八个范围。完整请求输入按 JSON 估算，`max_request_tokens` 只计输入，默认 272000，允许 1–10¹²。`max_output_tokens`（0185，单次最多回复）可空，空为不限，允许 1–10¹²；修正、判断、诊断和试填的每次请求最大输出取它与日余量、本项余量（各减去估算输入）中的最小者，都没有时由模型决定。有日上限时，调度器发修正或会话请求前按“输入加此前未记账的用量加回复上限”预留日余量：可用余量为日上限减已记账用量减其他在途预留，按尚未预留的并发槽位（`model_concurrency` 减在途预留数，至少为 1）均分；返回后按上游报告记账并释放预留。预留只在进程内（整理和手动艺人联网都由本进程调度器发出），不落库。余量不足而有其他在途预留时，本项放回、不延到次日，调度器等在途请求结算后再领取；没有在途预留时按日额度不足处理。本地模型发送与回复之和要在服务加载的上下文以内，界面用 `context_hint` 提示。实际单次上限 `curation.EffectiveRequestBudget(设置, 窗口, 回复上限)`：窗口取开启者端点探测结果里整理模型的 `context_length`（`BackgroundContextWindow`，协议不符或没有为 0），为 0 时就是设置值；否则取设置值与“窗口 − 回复额度”中较小者，回复额度为 `max_output_tokens`，未设时 `min(8192, max(1, 窗口/8))`，回复额度占满窗口时为 0。分批、裁剪候选、停为内容过长和后台诊断都按这个值；停项原因写实际上限。`StopLongInputs` 带快照（设置、窗口、回复上限、模型覆盖值），事务内设置变了或重取的窗口变了就放弃本次停项，下一轮按新上限重判。日余量容不下输入时将未完成项延至次日，本项余量不足时按本项限额收尾。回复上限由日余量压低（比 `max_output_tokens` 小或未设）且上游报告的回复用量写满这个上限时，回复截断按日额度不足处理，修正范围延至次日，不记 `output_limit`；上游没报回复用量时，只有配置了更大的 `max_output_tokens` 才按日额度不足处理。其余截断（配置的 `max_output_tokens`，或回复没写满日余量上限、由上游自身上限截断）记 `output_limit`。调高或取消日上限时，因额度延到次日零点的待定项和修正范围立即可以领取。试填按同一输入估算拆批。放不下的项留到下一批，单项继续超限则逐步保留最多三个候选并搁置为内容过长。修正文本批次估算超限（`request_budget`）、上游以超长拒收（`content_too_long`，按 `request_budget` 处理，不暂停模型）、回复截断（`output_limit`）或格式不对时对半拆批，单个范围仍失败则只搁置该范围。模型请求前检查日额度，每次实际使用按上游报告记账，艺人联网每位最多 10 次工具调用和 50000 token。

请求成功决定或明确的 `undetermined` 才增加项级回答次数。失败、来源等待和缓存命中不增加次数。空返回只累计空答次数，5 秒、10 秒后重试，第三次结案为模型没有结果，不写成 `unmatched`。连续十个不同项被同一拒绝或空答时暂停当前模型段。“同一拒绝”指 HTTP 状态和错误码相同；错误码缺失或为 `error`、`invalid_request_error` 时比较去掉请求编号的上游原文（`curation.RejectionKey`）。连续空答的暂停说明为“模型没有按要求的格式提交结果”。模型批次 400 错误先拆成单项发送，单项仍被拒才按安全原因搁置。待定项的连续计数在 `curation_model_state.streak_key/streak_items`；修正范围的计数在调度器进程内，换了拒绝或有范围成功写入时清零，重启后重新计。

临时错误重试用尽后，会话路径的调度器另有进程内冷却：没有 `Retry-After` 时从 5 秒起翻倍，最长 3 分钟（ADR 0009 第 6.1 节），同一冷却期内的失败只延后恢复时刻，有项成功完成后下一轮从 5 秒起。管理员手动重试（`POST admin/curation/model/retry`）在探测前清除这段冷却。日额度达到上限时保留项和计数，进入下一日或提高额度后继续。

调度器按本次会话中工具的失败码 `item_stale` 与输入 `item_id` 识别过期提交，只处置仍归本会话领取的项。本地辅助项重建目录证据。该项跳过空答和连续失败统计，同批实际漏答的项继续计数。匹配规则版本变化时，本地辅助与收尾核对的 `no_result` 搁置项按新版本重开一次，清空空答次数并保存版本。

### 5.2 历史识别判断

规则 111 起保留已建立的 `method=model` 对应、`found_via_hint` 标注及其只读展示。识别判断的线索查证和管家工具保留一个版本。以下为 110 及以前的识别路径。

旧版只在程序完成 MusicBrainz 查询后对 `unmatched` 或 `conflict` 项建立 `release_match` 或 `recording_match` 待定项。一次模型调用通过文本 JSON 给出候选线索，程序再查询和结构核对。版本线索 `version.year` 接受四位数字（如 `2018`）或原有字符串（如 `"2018"`），统一按字符串保存和核对。每个答案最多 5 组线索、3 个编号。线索可含标题、艺人、条码、目录号、版本词、媒体类型及 MusicBrainz 发行或发行组 UUID。编号格式在本地校验，查询所得候选按名字查询规则核对。每项最多 15 次实际首发请求，游标和次数保存在 `curation_work_states.result.judge`。缓存、429/503 短重试和跳转不扣次数，预算用尽记 `request_limit`；按发行组线索查证时，两版通过即认组，预算用尽时已有一版通过也认组，这两种情形均标为版本存疑。候选列表截断只跳过本组。短专辑逐轨吻合时仍须核对本地专辑名，外部录音相同不能覆盖同文字的异名反证。无效响应连续三次后将该项记为 `query_error` 并保留原因。成功候选由程序保存 `snapshot_id`、`candidates` 和 `curation_release_match_results`，模型不会保存 `selection` 或直接建立对应；选择由管理员接口完成。

### 5.3 名字差异与艺人身份

`verify_name` 的决定为 `typo`、`keep` 或 `undetermined`。只有已对上 MusicBrainz 且本地名字与外部名字为同一文字、相差 1–2 处时才建立核对项，版本后缀和 `feat.` 不计入差异。`keep` 保留本地原文，`undetermined` 不写入。

`typo` 以本地原文为底。程序分开文字与分隔段（标点、符号、空白，含按撇号处理的 U+02BC），按 `textnorm.Text` 的单字键计算 Levenshtein 对齐。相同字保留本地字形，替换或插入的字取外部字形，删除的字省略。相邻输出字对应相邻本地字时保留本地分隔段，其余位置取外部分隔段。首尾输出字对应本地首尾字时保留本地首尾分隔段。若合成结果与外部原文的 `normalizedName` 不同，则采用外部原文。结果再按常规修正写入的 `metadata.NormalizeValue` 规范化（如折叠连续空白）后作为最终写法。曲目艺人带曲名嘉宾后缀（`title_featured_suffix`）时，只对补入嘉宾前的原署名按上述规则合成，接上 ` feat. 嘉宾` 后缀再规范化；`before` 仍是当前存储的完整署名，近名判断用外部署名加后缀按姓名拆分比较。候选证据的 `external_value` 保留 MusicBrainz 原文，`after` 保存最终写法；模型提示、预览、模型写入、人工采纳、拒绝抑制和历史改写使用同一值。首次调度时，旧版未决名字项在领取前按 `before` 与 `external_value`（缺失时取旧 `after`）重新合成并登记 `rule_version=3`。模型按第 2 级写入，撤销按操作记录恢复原值。名字核对不建立艺人对应，也不写 `curation_match_names` 或人工层。

程序整理每轮在修正范围复核后检查至多八个旧版 `model_verified` 名字项。按历史证据的 `before` 和 `after` 重新合成；只有仍由原决定操作持有、当前显示的模型层值与历史 `after` 完全相同且新写法有变化时，才沿用原来源、依据及级别执行一次可撤销的字段写入。原项在证据的 `typo_rewrite_operation_id` 记录此次操作。复核和登记 `rule_version=3` 在同一事务提交，人工覆盖的值保持原样，撤销改写后也不会再次改写。

相同无序名字对只询问一次，否定结果永久写入 `curation_artist_negative_pairs` 并阻止重复询问。艺人身份 `same` 才建立 MusicBrainz 艺人对应或合并，`different` 写否定对，`undetermined` 保持原样。独立审查不再介入这些决定。

### 5.4 只读试填与修正层出处核对

容器内执行 `roomusic curation fill-trial [--limit 50] [--batch 8] [--out 文件] [--probe-hints]`。CLI 通过数据目录的私有 Unix 套接字 `.runtime/fill-trial.sock` 使用运行中实例的整理模型。选样、配置与探测证据在同一只读快照内领取，随后关闭事务。模型调用零工具，认证由实例处理；试填不写业务表、会话、每日用量或来源缓存。可选 MusicBrainz 探测共用实例的限速器，相邻 MusicBrainz 请求至少相隔 1.1 秒，结果随 JSON 报告输出。

模型行以短项号 `iN` 和真实来源 `digest` 双重绑定。发行 `rN`、曲目文件 `fN` 和目录 `dN` 在项内独立编号，从 1 开始；文件号跨本项所有发行连续，目录号按输入目录顺序。报告的 `albums[].input.id_map` 保存短号到真实项号、发行号、文件号或目录路径的对照。还原字段目标、出处文件或目录和线索的发行号后才核对，未知出处编号分别记 `unknown_source_file` 或 `unknown_source_directory`。解码错误 `invalid_source`、`invalid_split`、`invalid_target_or_field`、`unknown_source_file`、`unknown_source_directory` 保留在对应字段，记 `accepted=false`。姓名或连接词数组的类型错误记 `invalid_split`；有效数组不能还原署名记 `split_mismatch`。记忆只用于查询线索。

`backend/internal/curation/fill_verify.go` 的 `CheckFillFields(item FillItem, fields []FillField) []FillCheck` 要求逐字引文位于指定文件的标签、音频或 CUE 路径段或指定目录的路径段中。专辑名、曲名和署名按完整来源及引文重建。真实标签只允许删除式清理，同一出处片段不能同时填专辑名和艺人。

- 引文从标签、音频路径段 `segment`、CUE 路径段 `cue_segment`、目录路径段 `directory_id + segment` 或旧编码读法 `encoding + tag` 取得，段号从零开始。括注包括半角、全角圆括号、方括号、【】和花括号。厂牌、目录号、条码、地区、介质、版本、类型、流派和四位年份须是引文中的连续片段，比较按 `GenreKey` 折叠，真实标签也按片段核对。片段须落在词边界上：命中段首尾是字母或数字时，相邻字符不能也是字母或数字，中日韩文字处不要求边界，所以 `US` 不能由 `Music`、`1999` 不能由 `VICL-61999` 通过。边界规则只在 `curation.BoundedIndex` 定义，核对证据的片段匹配都用它：本条的引文与真实标签、别名括注前的姓名、本地文字修正、名字纠正的网页引文（`web_name`，标点改作分隔后比较）、介绍出处页、管家艺人出处页，以及修正版本线索的本地出现核对。识别里比较外部发行标题与版本词属于选版打分，不走这条规则。条码去空格和连字符后须为 8–14 位数字。介质按[第 2.3 节](./curation-identification-contracts.md#23-结构判定和发行组)的分词规则核对 web、cd、vinyl、sacd、dvd、bluray、cassette 家族。提示词与核对器共用 `FillNoiseWords`。
- 普通字段的文件出处格式有效、所引标签或路径段找不到引文时，在同一 `file_id` 的 CUE 路径和音频路径中逐段查找引文原文。只有一个路径段命中时，将出处改为该段的 `cue_segment` 或 `segment`，按该段核对引文、值和真实标签。没有命中或多段命中时仍记 `quote_not_found`。越界段号仍记 `unknown_path_segment`。
- 专辑名和曲名共用[第 5.5 节](./curation-correction-contracts.md#55-模型修正层)的标题清理规则。年份可取日期开头的四位年。
- 署名按扫描层实际存储的艺人集合比较。同一标签值内的多行拆分须按序定位并重建连接符。同一文件、同一标签有多条值时，行数须等于值数，每行按原顺序引用一整条；按模型顺序保存姓名，值间连接词为空串，显示时用 ` / ` 分隔。可以去掉同一人的括注别名，在同一艺人格内以 `kind=alias` 提交。引用路径时，引文须含完整括注，括注前紧邻扫描、真实标签或同批通过的艺人名，之间可有空白；带 CV、Vo.、feat.、with 等角色标记的括注不作别名。碟号、曲号由扫描处理。曲目角色署名只接受基于原始角色标签的完整列表拆分，见[第 5.5 节](./curation-correction-contracts.md#55-模型修正层)。
- 只读试填保留按范围选样、短编号还原、可选的查询线索探测、拆批以及每次调用的原答和用量报告。临时错误与修正共用短重试，一次调用内各次出站的用量合计报告。
