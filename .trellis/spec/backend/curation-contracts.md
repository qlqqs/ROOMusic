# 自动整理合同

本合同描述当前自动整理链。决定与规则依据 [ADR 0009](../../../docs/architecture/adr/0009-curation-chain-review.md)，通用事务、幂等和管理员鉴权依据 [受治理操作合同](./governance-contracts.md)。外部 HTTP 请求的重试和缓存依据 [外部源合同](./sources-contracts.md)。

## 1. 扫描交来的输入

### 1.1 扫描范围与稳定性

手动扫描和每天定时扫描覆盖活动曲库根。首次成功的整根扫描建立目录监听，文件新建、删除、修改和改名按目录合并，最后一次事件后安静 2 秒再处理。正在写入的文件持续推迟。监听不到的根按 15 分钟、1 小时、4 小时、12 小时或每天增量扫描，默认 1 小时。网络共享和监听注册失败由程序识别，监听资源用尽也归为 `registration_failed`，程序不修改系统监听上限。确认扫描只读取发生变化的专辑目录及其碟片子目录，并在成员稳定 60 秒后提交整理输入。

读文件前后各读取文件大小和原始修改时间，两次任一不同就丢弃本次结果，等待下一次事件。微秒截断只用于保存值。目录根不可用、子目录不可读、文件损坏或移动有歧义时保留旧数据。

### 1.2 标签、文件名和附属文件

扫描补读总曲数、总碟数、完整发行日期和原始发行日期、单曲与现场等媒体标记、录制或演出日期、增益与峰值、同步歌词、播客与有声书标记及常见注释字段。注释可为模型修正提供有引文的编号线索，当前不直接用于显示、整理或播放。MP3 的 ID3v1 流派编号按编号表转换。`仅当 TCON 第一项为 `Podcast` 或 `Literature` 时设置对应媒体标记。`PCST`、`PCSP`、`ISPODCAST` 和 `ISAUDIOBOOK` 等键也会设置播客或有声书标记。扩展名仅预筛，音频和无扩展名文件按文件头确认格式，图片、文本和 CUE 不读文件头。未知格式与读文件错误分别记录。

艺人名只在括号外按半角或全角分号、两侧有空格的 `/`、两侧有空格的 `feat.`、`ft.`、`with`、顿号、换行和 NUL 拆分。`&`、逗号和紧贴的 `/` 保留。中文古典流派只按“古典”“古典音乐”“古典乐”名单识别。占位值如 `Unknown Artist`、`Track 01` 当作没有值。旧编码只有一种可解码时整张使用该编码，多种都可解码时保留原样，模型修正可引用程序给出的候选读法。

保留按文件名推断艺人、年份、专辑和格式词的扫描规则。没有标签且没有模型时不按连字符猜艺人，曲号和格式词去掉后作为标题，专辑名取目录名，艺人为“未知艺术家”。

### 1.3 归组与排序

同目录出现多个专辑名时，依次用标签碟号与曲号、文件名碟号与曲号、两者混合、仅文件名曲号且把碟号当 1 检查是否从 1 到 N 连续。连续则归为一张。不连续时按音频格式拆分并再次检查，仍不连续才按专辑名或“艺人 + 专辑名”拆分。不使用“过半合成一张”。

`disc`、`disk`、`cd` 加编号的子目录并入上一级。带名称的碟目录记录碟标题，Bonus 和特典碟排在正碟之后。专辑名比较忽略大小写、标点、空格和变音符号。文件中的 MusicBrainz 编号不参与归组。没有专辑艺人时按过半艺人、2–4 位并列或 5 位以上群星处理。Deluxe、Remastered 等版本词单独保存，不参与归组和身份。专辑目录及 Art、Artwork、Scans、Extras 子目录中的图片和文档绑定到专辑并保存图片格式和尺寸。排序键去标点、折叠变音，并将开头的英文 `The ` 移到末尾。

缺碟号、缺曲号、无法识别碟目录名和字段打平时不推断。明确写出的 `CD2`、`1-03` 和 `A1` 保留。没有编号的曲目按文件名顺序排列但不写曲号。

## 2. 识别查找顺序与结论

### 插件识别（0151）

在 `curation_eligible_releases` 中，已有插件认出的发行保留原对应。其余有发行工作行的发行都投影独立的 `plugin_release` 工作行，不论 MB 结论（ADR 0012 D16）。输入摘要包含发行识别与文件依据、文件编号集合、固定为真的名字路线位（0157 前 MB 已认出的发行此位为假，升级后摘要变化即自动补查）、按序排列的插件与 SHA-256、独立的 `PluginMatchRuleVersion=4`。插件工作行在 MB 启用且该发行的 MB 工作仍待处理（含全新重做未完成）时不可领取；MB 已有任一结论、停用或因来源暂不可用进入重试时即可领取，就绪计数同口径。编号变化后只重新识别尚未被插件认出的发行。

规则 4 重判旧的 `existing_link` 冲突。若候选指向另一条目，而本地发行已有该插件的有效发行对应，保留原对应、曲目和字段，结论恢复为 `matched`。结果行和发行摘要引用原对应的快照与操作。同源对应按本地发行编号核对；其他对象的占用仍沿用原处理。

每个插件先按文件编号的出现次数递减取至多三个不同的键值对，同频按键和值排序。`file_id_lookup` 命中时用 `album_tracks` 取曲表。编号定位专辑，艺人译名差异不阻止曲位、曲名、时长与版本核对。结构通过记 `matched`，结构不符记 `conflict`，均记路线 `file_id`。编号全部查空才退回名字路线。各路线共用该插件的八次调用额度、暂停与重试游标。已匹配的 MB 工作行或任一来源的匹配结论都会使该发行从未匹配和冲突列表中排除。

名字路线按来源先后表中识别一列里插件的相对先后，逐个询问已启用且具备专辑或曲目搜索能力的插件。专辑名与艺人可用时先按名查，空结果再去版本后缀；标题占位或缺艺人时取前两首有时长的真实曲名，用共同的专辑编号读曲表。每次至多核对三张、每张至多四页。散曲按曲名、艺人、严格时长核对，恰好一个通过才写曲目对应。宿主按 MB 的结构规则核对曲表，插件曲目编号用于曲位对应。多个通过的版本同组时取首张，异组或缺组编号时记冲突。

插件曲表不完整时，专辑名与艺人按部分覆盖规则核对通过，且本地每首都能按曲名和严格时长配到返回曲表中的不同曲目、没有反证，即认作部分覆盖并标为版本存疑，即使双方曲数相同、外部曲号有空缺或本地已重编曲号。

一个来源认出即结束。每个插件每轮每张发行至多八次能力调用，达到上限仍须请求时记 `request_limit`。工作行的 `result.plugins` 逐源保存路线、已用额度、已完成的请求和状态。暂不可用时接着问后续插件；最终仍有错误时 `result.retry.source` 与重试时间指向最早可重试的插件。响应结构错误记在该插件的 `query_error` 状态。快照按来源存储，未匹配到期九十天再查；插件或规则升级先用既有证据重判，已匹配的发行保留。

发行和曲目对应经写入器落在 `plugin:<id>` 下。只补缺失的专辑名（占位）、专辑艺人、厂牌、目录号、条码、年份、流派、专辑类型，以及占位或推断的曲名、占位的曲目艺人。版本存疑或部分覆盖时，只建立发行对应，只补年份、专辑艺人（及跟随对应的封面）。流派值照常写入但不显示（流派不由外部补空）。归一化曲表存于 `external_snapshots(source,'release',album_id,'album_tracks')`，字段关联快照与对应操作。该来源的对应撤下时，基于它的快照字段同步撤下，撤销的对应进入抑制记录。

进度的 `queues[]` 增加 `id=plugin_release`，字段与其他程序队列相同。发行详情的 `results[]` 保留各来源自身的结论；插件行的 `source` 为 `plugin:<id>`，`source_name` 为声明中的显示名，`version_uncertain=true` 表示仅认到大致版本。候选和发行摘要中的外部编号使用插件原始编号。未匹配、冲突列表、其汇总和交给管家的范围均排除任何来源已经匹配的发行。未匹配与冲突均只列 MusicBrainz 和仍安装的插件；已删除插件留下的已匹配结论仍算已认出。分页按来源结论，汇总数量按发行去重。

| 读取外部对应的位置 | 来源范围与原因 |
|---|---|
| `catalog/governance/release_merge.go`、`curation/release_merge_evidence.go` | 整张并入的发行对应统计、发行与曲目证据只认 MB，插件编号不能证明可以并入。 |
| `catalog/governance/claims.go`、`claim_link_dependencies.go` | 认领按来源和对象处理原对应；跳过的行按具体对应编号收集依赖，只有实际存在的名字、拆分与艺人依赖随之处理。 |
| `curation/match_results.go` | 保存、查询摘要和选择均限定到当前结论的来源；重检人工 MB 选择只认 MB。 |
| `curation/unlisted.go`、`match_dismissal.go` | 原来的人工重查保护与确认不对应入口属于 MB；全库重查与 MB 人工操作仍核对 MB 对应。 |
| `curation/external_link_revert.go`、`links.go` | 撤销按原操作的来源、对象和写入者核对，抑制键含来源。插件结论只在撤掉本来源对应时撤下。 |
| `curation/model_link_withdrawal.go` | 旧模型复核撤回的是 MB 证据，只读 MB 对应。 |
| `curation/snapshot_fields.go`、`catalog/governance/snapshot_fields.go` | 快照、有效发行对应与曲目对应必须属于同一来源；只撤该来源的快照字段。 |
| `catalog/ingest/replaced_sources.go` | 重扫保留的人工状态与旧对象清理对所有来源生效；清理被替换的发行时一并移除插件工作行。 |
| 艺人身份、归组和名字差异 | 插件只建立发行与曲目对应，识别路径不提交艺人对应、归组、整张并入或 `curation_match_names`。 |

### 插件媒体（0152）

插件媒体跟随已建立的对应（0152）。封面优先使用识别快照里发行作用域的正面图或 `cover_url`，下载仍受该插件的上游和密钥约束。没有快照图时按封面来源顺序查询，插件自己的对应携带 `album_id`，MusicBrainz 对应仍可查 Cover Art Archive。没有对应的发行不发请求。歌词优先用同一插件的曲目对应和快照中的歌词编号查询，其余按歌词来源顺序和既有名字规则询问。媒体引用进入各自队列的输入摘要。

专辑或曲目编号回显一致时精确接受；封面的名字回显按放宽的专辑名、艺人比对，歌词回显按 LRCLIB 的标题、艺人和两秒时长容差比对。回显不符跳过。无回显的插件资料正常显示，外部媒体行的 `unverified_plugin_version` 记录版本，核对与撤销见[问题合同](./issue-review-contracts.md)。媒体内容只供显示。

### 2.1 查找准入

识别字段从 `catalog_field_layers` 的有效人工、模型和扫描行中按 `rank` 取第一行。人工清空保留缺口。规则 116 从选中的模型行读取版本说明、介质和地区，介质按模型原文核对；介质冲突单独核对扫描行。已建立的外部对应只用于定位和复核流程。

已匹配且本地文件未变化的发行，仅在第 2.4 节规定的复核条件下重查。专辑名和艺人齐全，或存在 MusicBrainz 编号、光盘目录、条码、目录号、ISRC 或其他可检索编号时进入查询。有可检索编号时优先查询编号。名字只有一半且没有编号的不查。只有专辑名的合辑仍进入查询，散放单曲走标签、ISRC、AcoustID 和录音搜索路径。播客和有声书不查。占位标题和艺人同时存在且没有编号时不按名字查，启用声纹后使用声纹。候选无法区分时按程序规则认组或记录冲突。

### 2.2 查询顺序

同一发行按以下顺序查询，通常在某一步无结果时进入下一步，得到结构核对通过的结果立即停止。

1. 文件中的 MusicBrainz 发行编号。
2. CUE 的 TOC 光盘目录。
3. 条码。
4. 目录号和厂牌。
5. 四首曲目的 ISRC。
6. 四首曲目的 AcoustID 声纹。
7. 完整名字查询先用专辑名、艺人和曲数。艺人保留原写法，另查括号外、括号内的名字，或把恰好两段的“姓, 名”换成“名 姓”。无候选再去版本后缀和独立编码词，不限曲数查询。最后按艺人名查询，只有一个可证实的艺人时才按艺人编号继续。

放宽时可去掉豪华版、Deluxe、Single、EP、Remaster/Remastered（可带年份和 Edition）、Special Edition、Anniversary Edition、アニメver.、Instrumental Edition 和 Clean Version 后缀。扫描保存的 `scan_version_terms` 只与标题末尾圆括号或方括号中的整段文字按合并键比较，排除格式词、纯数字和两个字符以内的词。

录音与 ISRC 查询中的发行摘要可能只含命中碟。发行总曲数与所列各碟之和不符，或碟号没有从 1 连续排列时，同样按缺碟处理。只有已列音频曲数超过本地时才能据此排除完整吻合；其余候选读详情再判。部分吻合分支取得详情后，音频碟形相同的候选先按原识别方法核对整版。

发行名字查询每页 100 条。总数超过一页时用本地曲数和已有年份收窄，已有相同条件时直接翻页。最多再读两页，按偏移连续、总数稳定且候选编号无重复核实是否读全。专辑名字查询仍有候选未读全时，按触发截断的标题、艺人名或已证实的艺人编号改查发行组。

`ReleaseGroupFinder.SearchReleaseGroupPage(ctx, ReleaseGroupSearch{Title, Artist, ArtistID, Offset})` 查询 MusicBrainz 的 `release-group`，每页 100 个组。标题使用 `releasegroup`，艺人使用 `artist` 或 `arid`。每页须能接上前页、总数稳定、编号无重复，最后读到声明的总数。标题和艺人通过现有放宽比对的组最多 3 个。逐组用 `ReleaseGroupDetails` 读全版本，按本地碟数、每碟曲数筛选。摘要缺曲数时读取版本详情再判定。只有一个组的版本形态相符时，复用模型发行组线索的候选核对。先读本地条码或目录号命中的版本。目录号命中同时核对该条记录上的本地厂牌（如有），优先版本与其余版本各按来源顺序读取。两版通过就停止并认组，标为版本存疑。只有所有相符版本都核实、且恰好一版通过时，才按结构核对结果认到版本。结论记 `method=search`。

| 发行组查询结果 | 程序结论 |
| --- | --- |
| 组查询或组内版本清单未读全，或放宽比对通过的组超过 3 个 | 冲突 `list_truncated` |
| 至少两个组各有形态相符版本 | 冲突 `ambiguous_editions` |
| 一个组形态相符，例如同名单曲组被曲数排除 | 按上述顺序逐版核对 |
| 候选核对未结束时耗尽发行组路径的 15 次实际首发请求，已有一版通过 | 认组，标为版本存疑 |
| 请求耗尽且尚无一版通过 | `request_limit`，若清单尚未读全同时记 `list_truncated` |

发行组路径从首次改查发行组起单独计 15 次实际首发请求，计入组搜索、组内版本清单和该路径的版本详情。重试游标的 `requests_used` 保存已用次数。此前的编号、声纹、发行名字查询及随后独立进行的普通查询均不消耗这笔额度。模型线索查证有自己的 15 次额度。缓存命中、短重试和跳转沿用来源请求的计数规则。名字查询快照的 `pages` 保留收窄前的查询和各页依据。触发改查的发行页记 `release_truncated`，发行组查询记 `release_group`，保留查询参数、整体读全标志、各页依据 `parts` 和组编号，读过的组记 `release_group_editions` 并保留组编号、版本编号清单和读全标志。`group_requests_used` 记录本次发行组路径已花费的首发请求数。

名字查询使用扫描、人工修正、已有本地辅助和模型修正的有效文字。正常名字查找没有候选时，可使用本地引文支持的艺人括注别名再查一次。修正得到的条码、目录号参与编号查找和换版复核。第 1–6 步均无命中且名字满足准入条件时进入第 7 步。规则 111 起，ISRC 或声纹步骤的唯一冲突码为 `list_truncated`，且名字满足准入条件时，直接进入第 7 步。从 `list_truncated` 转查后，名字查询没有候选时保留原步骤的结论、候选和快照。

规则 117 起，专辑 ISRC 抽样命中且发行交集为空（`isrc_spread`）时，先在全部录音候选中核对多数录音。要求本地至少 4 首，候选完整曲表总曲数相同，至少 80% 的本地曲目在同碟同曲序有共同 ISRC 或对应同一录音。所需首数向上取整，12 首需 10 首，10 首需 8 首。用户“不再提出”和已有对应冲突的候选照常排除。达标发行须同属一个已知发行组，其他组仍有未核实的候选时继续原流程，文件标记的发行组也须与认到的组一致。认组记 `isrc_majority`，标记版本存疑。以达标版本中差异最少的一张为依据，同数时按发行编号升序取首张，逐个把未命中的碟号、曲序和录音码不同的原因写入 `accepted_differences`。

多数录音未能认组且名字满足准入条件时，`isrc_spread` 转查名字。采用名字查询的匹配或明确冲突结论，名字命中具体版本时只建立已知的发行组对应并标为版本存疑，缺少发行组时保留原 ISRC 结论。仅有录音命中、核对报 `track_count` 且所有候选曲数都与本地不同、专辑名也都不同时，同样按名字查询。以上两种情形，只有名字查询没有候选且全部录音候选的专辑名都已知并且与本地不同，才将本次发行识别记作未匹配，移出外部匹配冲突列表。专辑名沿用 `equivalentName` 的繁简、标点和大小写规范化，仅比较专辑名。存在同名候选时，空的名字查询保留原冲突。散放单曲与已有的逐曲录音对应沿用原规则。名字查询断点同时保留转查前的结果与声纹状态，恢复时从名字查询继续。条码、目录号截断及其他编号反证仍停在原步骤。程序不使用模型记忆中的事实。除上述转查情形外，某一步得到候选但编号、曲数、时长或发行组对不上时立即记为 `conflict`，不改用更弱线索。所有编号步骤没有佐证记 `insufficient_corroboration`，其余名字查询失败记 `unmatched`，同名候选跨组时记 `different_release_groups`，改查发行组时按上表记录冲突，结构核对仍保存具体冲突代码。查询错误不产生结论。

### 2.3 结构判定和发行组

所有候选先过结构核对，再叠加各方法的条件。已有冲突对应、撤销标记、伪发行、重复位置、方法要求的结构不合、文件编号或声纹反证阻止匹配。时长严格线为 `max(5 秒, 2%)`，硬线为 `max(10 秒, min(5%, 30 秒))`，百分比以外部时长为基数。名字、声纹、模型查证在本地单碟对外部多碟时可按碟序串接，曲号明确、总曲数相等且每首都在严格线内时接受 `flattened_discs`。五首以上非古典、非单曲发行只有一首超硬线且其余全在严格线内时可接受 `duration_outlier`。两线间的时长差记 `duration_soft`。专辑含推断曲号且有曲目缺时长或超严格线时产生硬冲突 `inferred_positions`。散曲对录音直接比较标题、艺人和时长。

接受软差异需要结构吻合，且专辑名、专辑艺人或过半真实曲名按位置吻合。标题、名字和曲名比对忽略紧邻汉字或假名的空格，保留西文词间空格。主要文字按拉丁、汉字、含假名日文、谚文、西里尔等区分。标题与艺人同时有差异时，`title_artist_mismatch` 要求两个字段各自跨文字或放宽后同名。跨文字且无文字吻合时，须多于四首并有全部时长。少于半数曲目有可比时长时，只能由真实条码或目录号、一致的 ISRC 或声纹、文件里的发行组编号，或八成真实曲名加上本地真实标题或艺人佐证。模型线索和推断文字不能充当独立佐证。四首及以下、外部组主类型 Single 或古典要求全部时长在严格线内；只有标题或艺人其中一项属于放宽后同名或跨文字译名时才接受该项差异。同文字的两个不同标题通常算反证。

规则 121 起，声纹或 ISRC 查询中，本地与外部曲数须相同。按查询方法抽样，抽样首数须等于本地曲数与 4 的较小值，ISRC 仅从有可查询 ISRC 的曲目中抽样。每首抽样曲目都须查到录音编号，且结果包含该曲目按位置配对的外部录音编号。没有 `acoustid_mismatch`、`isrc_mismatch` 或 `isrc_recording_mismatch` 时，可接受有关联的标题和艺人差异。外部组副类型含 Compilation 时，本地也须为合辑。标题关联可由放宽后一方包含另一方、去掉署名前缀后同名、或按 ` / ` 对位的各段同名或跨文字证实；前缀须与外部某条署名的全名或最后一个词放宽后同名，后接半角或全角冒号，或两侧带空格的横线。本地和外部标题均按此处理，比较时上述分隔符等价，带编号的 Vol 和 Volume 也按同一写法比较。艺人须至少有一位共同成员；本地允许逗号分隔，外部署名有分号时只核对第一个分号之后的成员。相应名字差异写入 `accepted_differences`，严格时长条件仍适用。该例外与条码或目录号差异并存时只认组并标记版本存疑。

名字查询按碟序和曲序比对，模型方法另核对明确的曲目位置。标签发行编号可用明确的碟号和曲号核实子集，按原编号对应到版本。完整的本地单碟对外部多碟时，编号类方法按顺序配对。条码要求曲数及标题、艺人、时长之一，目录号要求曲数及厂牌或时长，碟号要求曲数及标题或艺人，ISRC 和声纹分别要求逐位置核实相应编号。接受条码、目录号或介质差异时只认到组，最多补专辑名、公共艺人署名、首发年份和发行组类型。规则 119 起，条码或目录号精确命中时，ISRC 不符的曲目须各自满足曲名吻合且时长在严格线内，才能将 `isrc_mismatch` 记为已接受差异并认到版本，该差异本身不计版本存疑。任一不符曲目缺少上述佐证时保留 ISRC 冲突。严格地区版按位置配对、真实曲名全部吻合且至少一首 ISRC 一致时，条码差异可与上述已核实的 ISRC 差异并存；有本地 ISRC 的其余曲目也须通过逐曲核对。多于四首、非古典、非合辑且摘要结构齐全、无反证时，同组多版可直接认组。有曲目编号或摘要差异时进入详情核对，同组多个候选均通过时，先取真实条码或目录号精确命中的版本。精确命中多版时先排除只能认组的版本，余下一版即选中；仍有多版时优先取唯一的真实目录号命中，再在剩余精确版本中按本地版本线索取唯一版。没有精确命中时仍按本地版本线索选版。无法选出唯一版本时认组。摘要出现可区分的版本须读取详情，模型选版也按同一顺序复核。普通同组多版可由最早版本补推断曲名。

外部碟数多于本地且去掉视频碟后碟数一致时，后台识别、点名与管家按原顺序核对音频碟。DVD、DVD-Video、Blu-ray、Blu-ray-R、HD-DVD、VHS、Betamax、LaserDisc、VHD、VCD、SVCD、CDV、UMD 和标有 DVD-Video side 的介质算视频；DVD-Audio、SACD 仍作音频。通过后记已核实差异 `video_media_absent`，这一项本身不产生版本存疑。视频碟夹在中间时，曲目快照写入音频序号。

名字候选页已读全，且整版和部分核对都未认上时，按放宽后的专辑名和艺人筛选。所有同名候选须同属一个已知组，且无已有对应冲突、撤销标记或专辑级反证。文件若有具体发行编号则跳过，有组编号须一致。非古典、非合辑且本地超过四首时，按碟序比较放宽曲名的最长公共子序列。碟数和每碟曲数均相同时，跳过逐曲核对报时长硬冲突的候选。至少一版对齐四首及以上，且达到较短曲表的 80%，则以 `group_alignment` 认组，记录结构和版本差异并标为版本存疑。写入只采用组级资料。

规则 116 将有效的本地版本说明、介质、地区用于通过核对的同组候选。人工版本说明（含清空）优先于模型，模型值优先于同字段的扫描值。版本说明在 MusicBrainz 标题和消歧说明中按规范化文字查找，地区与发行的 `country` 按 `sameText` 比较，介质沿用规则 113 的家族与未知格式同名比对。本地选版与模型核对共用介质归一：去掉前置碟数，按空格、斜线、连字符或加号拆词。SACD（含混合 CD 层）、DVD、Blu-ray（含 BD）、Vinyl（含 LP 及 7、10、12 英寸标记）、Cassette（含 Tape）、CD（含 SHM-CD、UHQCD、Blu-spec CD2、K2HD 等）和 Web（含 Digital Media、Download）分别归入各家族。CD+DVD 等跨家族组合保留未归类。每个条件在候选中至少有一个命中才参与取交集；有人工或模型字段时，扫描括注继续在交集内细分。唯一命中才选版，各条件分别指向不同版本时仍认组。模型介质只用于缩小范围，模型抄出的 CD 不触发扫描 CD 的介质差异规则。多个版本已经通过核对且没有精确编号命中时，若修正介质与唯一选中版相符，可解除该版由扫描 CD 产生的介质软差异。确切编号与结构核对沿用原有判定。

条码比较只取数字并去掉全部前导 0，空串或全 0 视为缺少条码。`00888072093256` 与 `888072093256` 比较时相同。编号查询沿用现有查询键。

目录号查询结果、`catalog_mismatch`、候选精确命中和换版复核共用目录号比较键。先用 `textnorm.CatalogNumber` 做宽度、大小写、假名、字表及空白和横线规范化，再删除点和斜线。`H-011`、`h 011` 和 `H.0/11` 相同；`ＳＲＣＬ－１１４１３` 等于 `SRCL-11413`，与 `SRCL-11414` 不同。查询仍使用标签中的目录号。

厂牌名先按现有文字比对规则核对。若有差异，再从两端反复去除公司类词语及相邻的分隔标点；剩余主体须非空且相同。拉丁词须是整词，中日词串可紧接主体。词表和厂牌使用同样的规范化。这条规则用于厂牌相符、目录号查询结果核对和 `catalog_mismatch` 判定。目录号查询带本地厂牌时，目录号和厂牌须在同一条外部厂牌记录上相符。换版复核先查同组的真实条码和目录号。条码命中多版时，继续核对目录号和本地版本线索；目录号查询指向条码候选以外的版本时保留旧对应。

| 语种 | 公司类词语 |
| --- | --- |
| 中文 | 音乐、音樂、唱片、影音、文化、娱乐、娛樂、传媒、傳媒、传播、傳播、制作、製作、出版、发行、發行、有限、责任、責任、公司、股份、集团、集團、工作室 |
| 日文 | 株式会社、有限会社、レコード、レコーズ、ミュージック、エンタテインメント、エンターテインメント |
| 英文 | records、record、recordings、music、entertainment、label、inc、ltd、limited、co、corp、corporation、company、gmbh、llc |

「雨林」与「雨林音乐制作有限公司」、`Sony` 与 `Sony Music Entertainment, Inc.`、「ポニーキャニオン」与「株式会社ポニーキャニオン」相符。`EMI` 与 `EMI-Manhattan Records`、`Victor` 与 `JVC Victor`、`Poly` 与 `Polyco` 分别属于不同厂牌。

按曲名与时长核实部分覆盖时可使用曲号靠推断的曲目。部分覆盖要求配到同一版本的不同曲目，逐首曲名及严格时长相符，已有标识无反证。原子集规则为至少四首且覆盖一半，或有 AcoustID 命中。非古典发行的专辑名和艺人放宽后同名时，子集可从一首起。外部发行署名含 MusicBrainz 的 Various Artists 时，子集以逐曲艺人核对代替专辑艺人核对。每首本地曲目的艺人须与配对的外部曲目署名相符，外部曲目缺少署名时无法通过此核对。所有符合条件的候选须属于同一组，记 `partial_subset`，只建组级对应；完整前缀仍可记 `partial_superset`。两张本地专辑认到同一版本时，没有重复曲目且合起来正好覆盖各碟才合并，有重复曲目则放入同一版本组，其余交模型或保持原样。

### 2.4 结论、状态与重查

> 全部重新查询（已确定的也重查、排名 5、`requery_disagrees`）与全部重新判断（`kept`、方式一与方式二、`rejudge` 影子项）见[全库重做合同](./curation-redo-contracts.md)。

整理工作状态保存在 `curation_work_states`，模型待定项保存在 `curation_pending_items`。新结论状态如下。

| 状态 | 含义 | 重查条件 |
| --- | --- | --- |
| `matched` | 已与 MusicBrainz 发行、发行组、录音或艺人对应 | 本地文件变化或规则版本要求 |
| `unmatched` | 已查询的来源没有可核对结果 | 识别输入变化、规则升级或 90 天到期 |
| `conflict` | 查询结果与本地证据冲突 | 未处理时随本地变化、规则升级、手动重查或歧义版本到期重新识别。确认不对应后只随文件变化或手动重查重新识别 |
| `try_later` | 来源暂停或等待重试 | 来源恢复 |
| `query_error` | 该发行连续三次发生专属查询错误 | 本地变化或规则升级 |

历史记录仍可读 `uncertain`、`no_match`、`unlisted` 和 `no_usable_candidates`，这些值只读，不在本轮迁移。`unmatched` 记录查询过的平台和时间，90 天重查走完整程序步骤并包含声纹。`insufficient_evidence` 作为 `done` 结论保存，元数据页列为 `unidentified`，可核对、由管家点名外部编号或补正本地线索后在网页重新查询。原因是 `candidates_revoked` 的 `unmatched` 和原因是 `ambiguous_editions` 的 `conflict` 均按 90 天重查。撤销或被占用的候选归入 `unmatched` 并提示候选已撤销。规则升级默认重查未匹配、冲突、查询出错，以及自动认组或版本存疑的对应。规则 109 的方法门槛仍用于复核更早的 `method=model` 对应。规则 111 起，每次升级的投影都为已匹配且在 `curation_edition_matches` 中满足 `level='release_group' OR version_uncertain` 的发行登记 `requery_match_version`，即使离下次定期检查还有时间。复核只适用于当前已匹配、且有可复核对应（发行、发行组或散曲的录音对应）的发行，或正从复核游标恢复的发行。上一轮模型路由留下的 `method=model` 冲突和未匹配同样登记 `requery_match_version`，但按当前规则重新识别。仍通过时保留原对应，确定不通过时在同一事务撤回对应并重新排队，规则撤回不生成“不再提出”标记。来源故障保留原对应等待重试。

即使发行已登记当前 `match_rule_version`，只要 `requery_match_version` 等于当前版本，队列仍会重查 `query_error`；保存结果时清除重查标记，若结论仍为 `query_error`，则等待本地变化或下一次规则升级。

### 2.5 识别结论的存储

`curation_work_states` 以 `(subject,target_id)` 为主键。`subject` 可为 `release`、`plugin_release`、`artwork`、`lyrics`、`artist_media` 或 `fingerprint`，并保存 `needs_work`、`manual_requested_at`、`queue_release_id`、`queue_class`、`queue_has_id`、`queue_gap`、`queue_artist_unlinked`、`queue_added_at`、`queue_identity`、`patrol_revision`、`local_rule_version`、`match_rule_version`、`identity_digest`、`gap_digest` 和 `requery_match_version`。发行结果原因还包括 `request_limit`、`ambiguous_editions`。其中 `artwork` 目标为发行，`lyrics` 目标为曲目。表保存 `rule_version`、`input_digest`、`file_digest`、`status`、`attempts`、`generation`、`retry_count`、`next_attempt_at`、`result`、`queue_release_id` 和 `updated_at`。发行状态约束包含 `pending`、`matched`、`uncertain`、`no_match`、`try_later`、`done`、`unlisted`、`no_usable_candidates`、`unmatched`、`conflict` 和 `query_error`。`file_digest` 由 SQL 函数 `curation_release_file_digest()` 计算，包含成员根、相对路径、字节数、微秒修改时间和 `releases.curation_member_signature`，使用 CUE 的上级路径。视图 `curation_eligible_releases` 只包含有 present 音频且不含播客或有声书标记的发行。

`curation_release_match_results` 每个发行和来源一行，保存 `release_id`、`source`、`status`（`matched`、`unmatched`、`conflict`）、`checked_at`、`reason`、`conflicts`、`snapshot_id`、`candidates`、`selection`、`accepted_differences`（软差异码数组）、`found_via_hint`（是否按模型线索找到）、`multiple_editions`（同组多版通过后认组）和 `match_operation_id`（产生当前版或组对应的操作）。`selection` 只在状态为 `matched` 且对应仍属于这次选择时返回。`release_match_credit_parts` 保存 `release_id`、可空 `track_id`、`role`（`release_artist`、`album_artist`、`track_artist`）、`position`、`local_text`、`name`、`artist_mbid`、可空 `artist_link_id`、`basis_link_id` 和 `operation_id`。角色为 `track_artist` 时必须有曲目标识，位置从 1 开始，组合键保证每一段唯一。删除最后一条拆名段时，仅删除由 `split_credit` 方法建立且不再被其他段引用的艺人对应。

整理读取 MusicBrainz 发行详情时，同一次查询包含碟片、录音、ISRC、流派、标签及录音与作品的关系。精确光盘命中提供曲序，光盘接口不支持深层关系，需核实的版本沿用候选详情队列。发行与发行组的结构化流派进入 `genre`，自由标签保留在快照。作品的艺人关系同时进入作品的 `credits` 与曲目的 `role_credits`，角色采用来源关系类型的小写名。局部日期保留来源精度。

`external_snapshots` 以 `(source, entity_type, entity_id, request)` 唯一标记一次请求形状，保存原始 JSON 对象及对应的 `fetched_at`。命中有效的 HTTP 缓存沿用条目的存储时间，后一次取回同一请求时更新原行。结论写入事务按当前发行对应登记快照编号。冲突结论的 `snapshot_id` 仍是候选集校验键，管理员确认后由 `selection.snapshot_id` 保留原校验键供重放；若该次选择缺少发行原文，匹配结论的 `snapshot_id` 也沿用候选校验键。仅认到发行组或录音的结论没有具体发行快照。降级 0121 会移除原文并恢复人工选择的候选编号。

`curation_match_names` 保存通过外部对应核实的 MusicBrainz 名称。字段为 `release_id`、`target_type`（`release` 或 `track`）、`target_id`、`field`、`mb_value`、`external_id`、`basis_link_id` 和 `basis_operation_id`。`curation_artist_negative_pairs` 以无序规范化名字对为主键，保存 `reason`、`model`、`legacy` 和 `decided_at`。名字否定对永久阻止重复询问。

规则 111 起，识别结论由程序给出，冲突和未匹配的路由为空。模型队列跳过识别项。升级投影将这张发行两种未结清的识别项置为 `resolved/superseded`，包括在途和搁置项；新结论沿用空路由结清流程。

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

配对时按碟号和曲序排列本地曲目与外部音频曲目。碟数相同时逐碟处理，曲数相同的碟按位置配对，其余碟按放宽曲名的最长公共子序列配对。碟数不同时先将两侧按全局顺序拉平，再按同一曲名规则配对。本地占位曲名只参与位置配对。未配上或外部缺少录音编号的曲目只随专辑建立发行对应。计划中的对应遇到抑制或已被其他编号占用时拒绝写入。

管家按用户选定的版本要求核对「有冲突」和「未匹配」的专辑。找到符合要求的发行时，用 `match_release_external` 提议关联。外部资料库收录有限，查完仍找不到符合要求的版本，就用 `api_dismiss_match_conflict` 提议忽略这张发行在当前来源的匹配。`reason` 写明查过什么、为什么没对上。只认出了专辑或录音、严格核对后仍分不清具体版本，也按此处理。查询失败导致核查没完成时保留待处理。遇到“不再提出”时先用 `api_list_operations` 按 `release_id` 查明撤销操作及被撤销的对应，再向用户说明。只有本地证据表明确有错时才请用户修正。

管家点名无需冲突待定项。`recording` 仅用于 `loose_unknown` 的单轨散曲，按所选录音编号直接对应到本地曲目，结果层级为 `recording`。

对应、自动字段、归组和结案在同一事务提交，各治理步骤保留独立的可撤销操作。聊天或 MCP 来源保留会话、方案或令牌标识，写入方为 `source/steward`，依据为“管家选定”。页面来源使用 `source/musicbrainz`，依据为“人工选定”。返回实际对应的 `matched_mbid`、首条 `operation_id` 及全部 `operation_ids`，同键同输入回放原收据。结案把发行状态置为 `matched`，代次加一，使用当前 `MatchRuleVersion`，结束等待的发行与录音识别项。在途识别提交时仍须核对原摘要。

管家操作没有程序批次，`LoadProgramChanges` 的 `OtherOperation` 会触发队列重新投影。程序维护按现有对应补署名、艺人和适用的封面、歌词；管家写入的自动署名字段按版本对应操作派生的键核对来源，复用字段署名回填。管理员点名执行独立于后台总开关，仍须通过 MusicBrainz 来源开关和扫描闸门。后台运行后才执行后续补齐。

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

批量的 `item_stale` 和 `revision_conflict` 带 `error.details: {target_id,field}`，整个请求回滚。空列表示没有可提交的建议，详情只把有效值与 MusicBrainz 写法不同的项交给采用界面。一次请求采用同一曲目的两种写法时，两项都传读取到的同一个 `expected_revision`，一次递增该曲目的版本号。验证须覆盖多目标原子提交、同目标多字段、同键重放、过期与修订冲突定位、空列表和 501 项拒绝。按发行撤销批次见[受治理操作合同](./governance-contracts.md#44-操作分组与按发行撤销批次)。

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

规则升级、手动重新查询和 90 天到期均可重查自动认组或版本存疑的对应。查询使用本地真实条码、目录号，复核同组唯一命中版本的详情。旧对应和仍由旧匹配持有的字段、新版本对应及补值、来源结论与工作状态在同一事务内提交。程序替换沿用治理记录并跳过人工撤销的抑制标记。手动或到期复核无唯一命中时保留当前对应并安排下次检查。升级复核未换版时继续按当前规则识别。识别时排除这张发行的旧匹配操作仍持有的对应，保留其他对应与撤销标记；若所有候选仍仅因该操作的对应而被挡，保留旧对应并在 90 天后复核。规则 112 起，只有组级对应的发行被重新认到同组确切版本时，程序在一个事务里撤回旧组对应和仍归它的补值、建立版本对应、按发行和曲目写入同一详情快照的字段并更新识别结论，依据记为“规则升级后认到确切版本”。新工作状态记录当前规则并清除升级重查标记。组级结论仍通过时保留原组对应；已有版本对应在这一步不会因识别到同组另一版而切换。无法区分时保留原对应，确定不通过时在同一事务撤回并重新排队。来源失败保留原对应并从断点重试。`GET /releases/{id}/match-results` 的 `recheckable` 和现有手动重查入口共用资格判定。

### 2.7 规则版本、摘要和分类

扫描本地规则版本、外部识别规则版本和资料投影规则版本分别保存。当前外部识别版本为 `MatchRuleVersion=121`。110 引入名字查询截断后的发行组查询和目录号分隔符规则；111 增加 ISRC、声纹截断后的名字查询，关闭识别模型路由，并落实第 2.4 节的默认升级重查范围。112 沿用该范围，升级重查认到同组确切版本时可以替换原组对应。113 引入第 2.3 节的介质家族选版规则。114 在比较条码时去掉全部前导 0，允许专辑 ISRC 分散时转入名字查询。115 在 ISRC 分散转查将结为未匹配时保留原冲突，并把转查命中的具体版本记为版本存疑的发行组。116 将修正层三类版本线索用于选版。117 增加多数录音认组与异名录音候选的未匹配判定，升级沿用第 2.4 节的重查范围。118 引入视频碟核对、缺碟摘要的详情核对和名字查询的同组曲表对齐。119 增加编号精确命中时的 ISRC 软差异。120 增加逐首证实后的名字关联核对及共用编号选版，沿用第 2.4 节的默认重查范围。121 按声纹或 ISRC 查询的抽样结果判定逐首证实。声纹匹配和匹配后的同位艺人提案共用外部识别版本。升级到 108 时，仅对未匹配、冲突和查询出错的发行登记补查。已匹配发行保留原结论；同位艺人提案的新规则从后续新匹配起生效。本地辅助版本由 `LocalRuleVersion` 提供。发行工作状态同时保存 `local_rule_version`、`match_rule_version`、`identity_digest`、`gap_digest` 和 `file_digest`。外部识别摘要取扫描值、人工修正、已有本地辅助及模型修正提供的本地文字、编号、别名和版本线索，不读取外部资料写入的自动值，摘要变化才使当前项重新排队。人工修正、来源开关、抑制标记、扫描结束和过期重试会改变相应摘要。

程序整理在启动、设置或来源变化、抑制与其他治理写入变化，以及六小时巡检时重建投影。扫描按提交的变化记录刷新涉及的发行、本地同名桶及艺人，修正和程序本地归组在提交后登记受影响的发行。发行工作、媒体、插件和声纹共用该发行的投影，歌词和封面完成后仅更新媒体及发行队列。到期的未匹配发行在领取时按发行补投影声纹。领取按科目排序缓存最多 100 个目标编号，每次派活用主键复核可见性、稳定性、依赖和到期时间。仅版本落后的稳定发行在页事务中批量更新本地与匹配规则版本；待重查、回填和待定项沿用相应处理链。

已确认不对应且文件摘要相同时，队列、规则升级、到期时间、输入摘要与模型判定都跳过自动识别。手动重查仍可执行，结果仍为冲突或未匹配时原确认继续生效。文件摘要改变后恢复常规识别。

文件摘要不变时，未匹配或未处理的冲突发行的识别摘要、完整输入摘要有一项变化就登记当前版本的重查。发行完整摘要排除本地及外部封面、封面文件状态、逐曲歌词状态和 `artwork`、`artwork_source`、`lyrics`、`lyrics_source` 抑制记录。本地文字、模型修正、编号、版本线索及识别相关抑制记录仍参与判定。缺口摘要只保留本地补全字段与排队优先级；扫描发现本地封面可更新优先级。新程序结论替换原来源结论并结清旧识别项。已匹配发行继续按原有规则维护对应。

匹配保存和确认续写复核同一曲目时，扫描层署名从原值变为艺人投影按 `CanonicalTrackArtist` 得到的展示值可继续保存，文件摘要、人工署名、模型署名及计划外的外部对应变化仍按过期处理。

`GET /api/v1/admin/curation/classifications` 返回 `{versions:{local_rule,external_match_rule},releases}`，`releases` 按可见发行统计整理分类。分类和摘要用于稳定判定、队列优先级和升级重查，接口不把内部哈希暴露给普通曲库读取。

## 3. 写入、自动层和外部内容

### 3.1 自动字段层

`release_external_values` 按 `(release_id,field,source)` 保存外部值。字段名使用统一名，专辑类型为 `album_types`。模式、JSON 值、操作、写入级别、扫描依据和快照编号分别存入 `mode/value/operation_id/writer_level/scan_basis/snapshot_id`。文本、年份和列表对应 JSON 字符串、数字和数组。范围修正存入 `curation_correction_values`，缺少目录出处的本地整理及参考值存入 `release_unscoped_model_values`。自动写入与撤销使用发行的 `auto_revision`，人工修正使用 `edit_revision`。

发行和发行组匹配都可写入 MusicBrainz 的主类型和副类型。程序部分覆盖（`partial_subset`、`partial_superset`）可补组类型和首发年份。点名版本时，部分曲表的写入范围见第 2.6 节。组级候选缺日期或类型时，程序共用一次发行组查询。类型经 `catalog.NormalizeAlbumTypes` 规范化，空列表跳过。外部写入检查同值抑制。显示时，本地类型标签优先于完整的外部类型列表。具体发行的类型与其他发行字段共用快照和扫描依据。只认到组时沿用组类型操作，依据为“MusicBrainz 发行组类型”。

具体发行匹配、人工选版和艺人认定附带的发行对应在有原文时使用 `ReleaseFieldValues` 解析全部字段。只有已解析实体时，按旧规则分步写基本字段、版本字段、类型以及可核对的曲名和艺人，外部值行的 `snapshot_id` 为 SQL NULL。按 MusicBrainz 发行编号选取 `external_snapshots` 中 `fetched_at` 最新、同一时刻 `request` 字典序最小的发行详情。发行行和以发行曲目 MBID 对位的曲目行都记录这一快照编号、各自的字段操作编号和当时的扫描依据。文件摘要、发行对应、录音对应和快照取回时间在写锁内复核。关联操作写入 `operations_match_writes`，对应失效时按持有操作撤下该来源的快照字段。在事务内先重算发行及所属曲目的取值，再刷新艺人和搜索投影。

管理员可携带 UUID 格式的 `Idempotency-Key` 调用 `POST /api/v1/admin/curation/musicbrainz/fields/backfill`。响应的 `count` 是此次登记的发行数，同一请求键重放原计数。现有发行队列处理仍持有具体版本对应、尚未按当前字段规则完成补齐的发行。升级后用新请求键调用一次该入口即可从详情快照补回旧规则作废的字段，包括发行日期。每项调用一次 `ReleaseByID`，由同一 MusicBrainz 客户端执行请求限速并复用 30 天有效响应缓存。字段与完成标记同事务提交。来源暂时不可用时保留请求，上游明确返回未找到时记为 `unavailable`。组级类型回填在同一发行队列按组编号和 `AlbumTypeRuleVersion` 复用 `curation_album_type_groups`，包含上游类型为空的结果。

匹配成功且外部资料含有效年份时保存外部年份。扫描、模型和人工已提供的年份仍可用于显示。

`curation.Writer.Apply` 是进程内写入口。`Source.Kind` 为 `source` 或 `model`，`Provider` 符合 `^[a-z0-9._:-]{1,64}$`，`Basis` 最多 500 字节。请求含 `ReleaseID`、至少一个字段意图、可选 `BatchID`、幂等 `Key`、`RequestID` 和 `ConfirmedBy`。事务先锁幂等键、目录和发行，再核对总开关、开启者和批次，逐字段处理抑制和值相同情况，写自动层并刷新艺人投影、搜索值和操作记录。相同键和内容重放原结果。带 `ExpectedRevision` 的写入遇版本变化返回 `409 revision_conflict`。

治理入口 `governance.WriteLayerValue` 在调用方事务内按对象、字段、层和来源保存值，检查字段抑制，撤销按操作编号删除或恢复同一位置。模型范围修正由整理事务保存原文和出处。外部字段操作类型为 `release_auto_correction`，来源记录为 `origin={source:"curation",provider_kind,provider,basis}`。

`Apply` 的事务锁顺序为幂等键、目录写锁、发行行。事务外读取开启者作为 `Spec.ActorID`，锁内以 `FOR SHARE` 重新读取设置并比较开启者。总开关关闭或开启者失效返回 `409 curation_disabled`，批次不存在或已关闭返回 `409 batch_closed`。每个字段分别过滤 `suppressed` 和 `unchanged`，返回 `Applied{OperationID,Written,Skipped}`。过滤后为空返回 `409 nothing_to_apply`，不产生操作记录。操作前后态同时记录自动值、写入者和当时有效值，重放依赖操作类型、目标、规范化字段意图和 provider 的指纹。

单条自动撤销获取目录写锁和发行行锁，不要求发行可见。原操作写入的每一格都仍指向该操作时，逐格恢复本层同来源的前态和原写入者，自动版本加一并刷新派生投影，否则整条返回 `409 revert_conflict`。撤销响应的 `revision` 读取发行当前人工版本。撤销本身不是可再次撤销的候选，描述中的 `revertible` 由未撤销、非撤销操作和所有格仍归属原操作共同决定。

### 3.2 对应、封面和歌词

`external_links` 保存 MusicBrainz 的发行、发行组、录音和艺人对应。唯一键为 `(source, object_type, object_id)`，移动、重扫和认领不删除对应。生产代码可通过 `Writer.ApplyLinks` 及对应流程写入；`external_links` 还保存 Wikidata 艺人和 `release_group_match`。

`ApplyArtwork` 和 `ApplyLyrics` 只补空缺。封面存 `release_external_artworks`，歌词存 `track_external_lyrics`。本地封面和可显示本地歌词优先，外部内容只在本地缺失时使用。外部内容已有、对应抑制命中或本地已有时返回 `409 nothing_to_apply`。封面数据不超过 16 MiB 且格式为 JPEG、PNG、WebP 或 GIF。歌词规范化后须有可显示行且不超过 64 KiB。封面文件和本地封面使用同一内容寻址目录，并以存储键事务锁保证写入和删除互斥。

两个进程内请求的字段为 `ArtworkRequest{ReleaseID,Data,Source,ExternalID,BatchID,Key,RequestID}` 和 `LyricsRequest{TrackID,Text,Source,ExternalID,BatchID,Key,RequestID}`。返回 `ExternalApplied{OperationID,Skipped}`，`Skipped` 为 `local_present`、`occupied` 或 `suppressed`。艺人图片资料写入另可返回 `license_missing`。封面来源的 `Provider` 允许普通源标识或 `plugin:<id>`，长度和字符按实现校验。歌词操作的目标记录为曲目当时所在的发行。

### 3.3 撤销与不再提出

> 全部重判方式二的强制撤销（`RevertForced`，HTTP 不可达）见[全库重做合同](./curation-redo-contracts.md)第 5 节。

自动字段、对应、封面和歌词均通过治理操作撤销。自动字段只有当当前自动层仍由原操作写入时才整条恢复，否则返回 `409 revert_conflict`。撤销写入 `curation_suppressions`，键由目标、主题和规范化值哈希组成。清除抑制后同值可再次写入。按批次或来源撤销在分页前筛选模型修正操作，只有仍持有至少一条未撤回修正值的操作才进入候选。每次最多 100 条，使用 `(created_at,id)` 倒序游标和相同幂等键续做。

### 3.4 曲目字段自动层

`track_external_values` 使用 `(track_id,field,source)` 主键和发行外部值相同的 JSON 编码。曲目无范围本地及参考值进入 `track_unscoped_model_values`。原曲名和艺人整理入口继续校验非空文本和 4096 字节上限。操作类型为 `track_auto_correction`，目标仍为所属发行。

`Writer.ApplyTrack` 核对曲目及所属发行、人工版本和请求中的扫描依据，按幂等键、目录、发行、曲目顺序加锁。相同来源的值、级别和依据均相同时记 `unchanged`，命中抑制记 `suppressed`，全部过滤返回 `409 nothing_to_apply`。写入刷新曲目搜索与艺人署名。撤销时仅复核原操作持有的本层、本来源字段。

程序按配对的录音保存已取得的曲名和曲目艺人，幂等键从代次及曲目标识派生。无候选记 `none`，外部 404 记 `unavailable`，暂时错误保留原状态。曲目艺人变化后重新计算歌词查询摘要。

### 3.5 写入级别与扫描依据作废

写入级别记录资料的来历。程序外部资料为 4，模型从外部获得的资料为 3，模型参考值为 2，模型修正及本地辅助为 1。不同层和不同来源同时保存各自的值。同一层、同一来源的新操作更新自己的字段。具体版本快照字段由对应持有，扫描依据变化时保留原值。其余自动字段的扫描依据变化时，按旧操作归属写 `release_auto_invalidation` 或 `track_auto_invalidation`。撤销作废要复核该位置仍空且扫描依据未再变化，随后恢复原值、来源和操作。作废保留再次提议的资格。

发行和曲目的作废记录中，每个字段的前后态都带 `scan_value`，扫描值为空时为 `null`。

### 3.6 署名拆分、艺人对应和自动合并

`catalog.LoadCurationArtistCredits` 读取人工修正或扫描层的 `release_artist`、`album_artist` 和 `track_artist`。存在 `local_credit_parts` 时读取本地辅助自动层，并返回作曲、演奏和指挥署名；这些值不作为外部识别证据。程序按位置、规范化名字或同位 MusicBrainz MBID 对齐本地和外部署名。数量不等、公共 `Various Artists` 或 `[unknown]` MBID、外部 MBID 重复或同一身份出现多个 MBID 时跳过该组。对需要提交模型判断的同位异名，将本地署名按艺人分隔符切分（含逗号与 `&`）。分成两段以上且某一段与外部署名名、主名或别名规范化后相同的，跳过该位置的身份提案。例如本地 `A & B` 对外部 `A` 跳过，`Simon & Garfunkel` 对 `Simon and Garfunkel` 仍可提出。通过的拆分写 `release_match_credit_parts`，方法为 `split_credit`，每组独立操作并支持撤销。

#### 署名提案与核对项结案

模型调度器每轮在 `MaterializeVerificationItems` 之后、领取之前调用 `Writer.CloseSupersededCreditItems(ctx) (int, error)`。仅清扫 `artist_web_generation IS NULL` 的 `verify_artist_credit` 项，状态限于 `waiting_model`、`waiting_route`、`shelved` 和 `resolved/undetermined`。先用 SQL 筛出已有对应、艺人重定向、提案或来源失效、摘要不一致的项，再逐项在独立事务内用 `FOR UPDATE SKIP LOCKED` 重读。测试须确认锁定中、`in_progress` 和依据有效的项保持原状。

若清扫后、准备模型输入前才建立同一 MBID 的对应，`prepareItem` 遇到 `already_linked` 时继续本轮处理，由 `submit_verification` 在模型提交时复核并结案。

清扫、人工判定和模型提交共用署名依据检查。提案须为 `open`，发行工作状态、提案和核对项的身份摘要须一致，来源对应仍生效，本地署名位置的身份与名字仍和提案相同。满足这些条件后，按本地艺人当前的 MusicBrainz 对应判定，比较 MBID 时忽略大小写。

| 复核结果 | 待定项与提案 | 后续处理 |
| --- | --- | --- |
| 依据有效且本地艺人没有对应 | 保留待定项与提案 | 仅提案 `evidence` 刷新时，模型按新依据重排一次 |
| 本地艺人已对应提案中的 MBID | `resolved/already_linked`，提案改为 `accepted` | `queueCreditMerges` 排查同名或同 MBID 的其他艺人，生成合并核对项 |
| 本地艺人对应其他 MBID，或提案、摘要、来源、署名任一失效 | `resolved/stale`，仍为 `open` 的提案改为 `stale` | 直接移出待处理 |

两种自动结案均清除搁置、领取和重判标记，保存双语 `decision_reason`，将未决模型例外改为 `superseded`。不改外部对应，不写 `curation_verification_decisions` 或操作记录。`submit_verification` 在预检和实际写入时都要识别已有对应，复核领取会话后返回 `{"status":"already_linked"}` 或 `{"status":"stale"}`，只有前者计入模型答复。测试须覆盖已有相同对应时直接结案，避免重复建立对应导致 `nothing_to_apply`。

管理员调用 `POST /api/v1/admin/curation/verifications/{id}/decision`，带 UUID `Idempotency-Key` 和 `{verdict,reason}`。正常判定返回 `{pending_item_id,resolution,operation_id}`。遇到上述两种自动结案，无论提交 `same` 还是 `different`，均返回 HTTP 200 和 `{pending_item_id,resolution}`，省略 `operation_id`。再次提交返回已保存的 `already_linked` 或 `stale`，其他不可判定状态仍返回 `409 item_stale`。回归测试须核对重发结果、列表刷新和顶部提示，自动结案不显示撤销按钮。

#### 艺人自动合并

`Writer.MergeArtists` 只接受 MusicBrainz 程序来源。它锁目录、按 UUID 排序的两方艺人行及两方的对应闭包，双方都必须有未撤销的同一 MBID 对应，闭包内不能有其他 MBID。保留有效署名条数较多者，平局保留 UUID 较小者。无强证据返回 `409 no_strong_evidence`，已重定向返回 `409 artist_redirected`，人工结构返回 `409 manual_structure`，已有合并标记返回 `409 nothing_to_apply`，目标艺人相同返回 `409 same_artist`。撤销自动合并同时恢复身份并写 `subject=artist_merge` 的不再提出标记。

已匹配发行的艺人回填只按已有发行或录音对应执行一次，结果 `artist_links` 为 `done`、`none` 或 `unavailable`。回填复核输入摘要、规则版本和代次，不改变匹配次数。身份对应建立后，艺人资料投影才进入资料队列。

### 3.7 同一外部发行的整张并入

程序在当前 MusicBrainz 发行对应、字段补全和归组完成后，通过 `ObjectsLinkedTo` 找到同一外部发行的其他本地发行。以最小 `(disc_number,position)`、创建时间和 UUID 选目标，双方录音对应集合必须非空且不相交。仅在模型已配置时创建 `release_merge` 待定项，摘要包含双方发行摘要和对应操作标识。多于两张时同一目标按候选顺序排队。

`Writer.MergeReleases` 只接受 `Source.Kind="model"`，锁目录和双方发行，重新核对待定项摘要、对应佐证、发行可见性和治理令牌。程序也可经 `MergeProgramEdition` 直接写入 `release_auto_merge`。成功写 `release_auto_merge`，保存 `operations_release_targets`、来源、会话和批次，返回 `{operation_id,release_id}`。缺少同一发行对应或录音集合相交返回 `409 no_strong_evidence`，人工结构返回 `409 manual_structure`，待定项变化返回 `409 item_stale`，已并入、形成链或超过大小限制分别返回 `release_merged`、`merge_chain`、`release_too_large`，合并目标变化、超出批次或例外待定项陈旧分别返回 `merge_changed`、`out_of_batch`、`exception_stale`。撤销恢复 `release_merges`、媒体来源和操作快照，并写一个归并抑制标记。程序只做并入，不做移出。

### 3.8 外部资料读取和文件生命周期

器乐版本按当前显示曲名跳过歌词查询，并由曲目证据触发已有整理歌词的撤下。歌词队列用规则版本 102 重新排队仍缺歌词的旧版未命中和不确定项。查询顺序、候选核对和正文判重见[歌词合同](./lyrics-contracts.md#5a-自动整理查询)。

外部封面读取连接 `release_external_artworks`，本地封面存在时不连接外部行。外部歌词仅在本地歌词无法解析出可显示行时读取，读取来源标记为 `online`。搜索、最近添加、播放历史、待处理问题和图片接口共同使用本地优先结果。扫描、重扫、改名、移动和认领不写两张外部表。外部封面文件丢失时读取仍返回外部行，下一次写入可替换该行。

封面写入先 `Store.Describe`，在事务内获取存储键锁并落盘，再插入外部表。事务回滚或执行器失败时 `Discard` 已落盘文件。撤销提交后用 `AfterCommit` 再次统计本地封面、外部封面和艺人图片的引用，只有零引用才删除文件。封面或歌词任一抑制标记被清除时，同一事务删除同目标、同操作且非空的配对标记。歌词操作记录曲目当时所在的发行，曲目迁移后按新发行筛选时不可见。

### 3.9 分层存储和有效读取

人工、模型、扫描、外部按此顺序提供过渡期显示值。人工明确设空有效。范围内多条模型记录优先选有标签引文者，同类取最新。外部值在本地空缺时显示。认领和移动保持各层归属。`releasesql.FieldIssueRows` 继续按是否有修正或自动值统计字段问题，`catalog.LoadReleaseCredits` 使用有效专辑艺人。

自动专辑艺人生成 `artist_credits.layer='auto'` 和 `artist_names.origin='auto'` 的事实。有效署名层按 `correction`、`auto`、`scan` 依次选择。自动值为合辑占位艺人时，发行级有效署名为空。管家读取和审查证据读取视图的有效值，管家写工具只写人工层。自动值与操作记录都不影响已有人工撤销的版本判断。

### 3.10 开启者和源闸门

打开总开关的管理员 ID 写在 `curation_settings.enabled_by` 和批次 `actor_id`，不创建系统用户。写入事务用 `FOR SHARE` 锁设置行并以 `identity.IsEnabledAdmin` 检查开启者仍启用。开启者失效或事务外读取的 ID 与锁内不同均返回 `409 curation_disabled`。当前管理员配置没有停用最后一位管理员的入口，因此接口只报告 `enabler_unavailable`，不提供接手流程。

后台源调用都经过 `curation.Sources`。源 `Check` 在事务内读取总开关、开启者和源设置，随后在缓存读取前、排队后和每次出站前再次检查。总开关或开启者失效返回 `curation_disabled`，源开关关闭返回 `source_disabled`。闸门不返回缓存结果，也不调用适配器。管家对话的 MusicBrainz 工具直接持有适配器，不经过后台闸门。

## 4. 出错、限流与队列

429 和 503 请求在 10 秒内最多重试 5 次并遵从 `Retry-After`。来源连续失败从 5 秒起倍增，成功后清零。`Retry-After` 较长时等待可超过 180 秒。来源恢复时从失败步骤继续，前面结果使用缓存。专属于一张专辑的解析或声纹错误前两次间隔 5 秒、10 秒，第三次状态为 `query_error`。移除来源失败后的额外放慢间隔。

识别、封面、歌词、艺人资料和本地声纹各有一条队列，每条一次处理一项并行运行。识别一次处理一张专辑。来源闸门在排队后、缓存读取前和每次重试前检查总开关、开启者和源开关。总开关关闭、开启者失效或源关闭时不出站，也不返回缓存结果。

后台整理运行状态包括 `idle`、`running`、`disabled`、`paused` 和 `waiting_for_scan`。扫描进行中整理进入 `waiting_for_scan`。管理员可停止模型队列，已发出的请求按当前项完成后收尾。单项输入变化会使旧待定项失效。

### 4.1 AcoustID 与声学指纹

`track_acoustic_fingerprints` 以 `track_id` 为主键，保存 `pipeline_version`、`content_fingerprint`、`source_size`、`source_modified_at`、CUE 起止帧、`status`（`done` 或 `failed`）、`fingerprint`、`duration_seconds`、`failure_category`（`too_short`、`decode_failed`、`timeout`）、`attempts` 和 `computed_at`。`curation_source_keys` 以 `(source,name)` 为主键，保存加密密文、末四位、`status`（`unchecked`、`valid`、`invalid`）、更新者和时间。

没有标签编号、条码、目录号和 ISRC 的项先进入本地声纹队列。其余项走到声纹步骤时按曲目缓存。缓存有效要求管线版本、内容指纹、大小、微秒修改时间和 CUE 区间全部相同。音频分析使用已打开的安全句柄，ffmpeg 读前 120 秒、11025 Hz、单声道 s16le，单曲 60 秒超时。向 AcoustID 发送整首或 CUE 区间的真实时长。精确时长小于 10 秒记 `too_short`，永久解码失败和超时保留诊断，源读取失败、文件变化和未知时长不写缓存。

AcoustID 来源只有工具可用、密钥填写且密钥状态有效时才 active。源状态依次可能是 `curation_disabled`、`enabler_unavailable`、`source_disabled`、`fingerprint_unavailable`、`bundled_key_rejected`、`key_missing` 或 `key_invalid`。出站成功才把本次使用且密文未变化的 `unchecked` 密钥改为 `valid`。无效密钥按 compare-and-set 标记为 `invalid`，缓存命中不验证密钥。AcoustID 请求串行，最小间隔 334 毫秒，约每秒 3 次。429/503 和上游错误码按来源合同重试，声纹查询失败不会改写发行结论。

声纹结果按曲数、碟数、录音 ID、分数和时长过滤。具体版本需所有碟曲数一致、可比较曲目达到一半且没有 `acoustid_mismatch`、`acoustid_sparse`、`acoustid_spread`、`too_many` 或 `ambiguous` 冲突，得分低于 0.9 的匹配丢弃。各命中曲目共有的发行若曲数更多，按第 2.3 节核对子集。有发行候选但彼此不相交仍记 `acoustid_spread`；过滤后没有发行候选时继续正常查询顺序，名字符合第 2.2 节条件时按名字查。单曲要求唯一录音且时长在 `max(5 秒,2%)` 容差内，声纹或 ISRC 证实录音时可按第 2.3 节接受有关联的标题和艺人差异。声纹步骤提前查询后，识别队列直接消费缓存结果。来源停用而跳过的步骤保存在工作结果的 `skipped_sources` 中，键为来源 ID，值为步骤。来源开关或密钥使其恢复可用时，配置写入事务按标记重新排队。旧声纹结果 `fingerprint=unavailable` 也可触发补查；声纹从不可用变为可用时，可重开此前跳过声纹的遗留 `no_match` 或 `uncertain` 发行。指纹计算或本地读取失败按专辑专属错误计次。

### 4.2 队列取项、稳定确认和中断恢复

识别、封面、歌词、艺人资料和声纹各有一条队列，队列标识固定为 `release`、`artwork`、`lyrics`、`artist_media`、`fingerprint`。每条队列一次处理一项，彼此并行。优先级依次为手动触发、新入库、可检索编号、已有缺口和本地信息完整项，同档按入库时间倒序。封面和艺人资料只有识别建立对应后才进入队列，歌词不依赖外部对应。封面和歌词的写入、撤下只更新相应媒体主题。对已有外部歌词的器乐版本，队列优先执行规则撤下，再记录完成。

候选写入时保存发行成员签名和 `releases.curation_changed_at`。最近一次成功扫描的签名与上次一致且最后变化满 60 秒才稳定。确认扫描按发行成员的实际目录合并读取，同一变化窗口只领取一次。失败、取消或局部覆盖只能使确认失效，不能授予稳定资格。整理程序在取得稳定输入后重新计算 `file_digest` 和输入摘要，摘要变化则结束旧项并按新代次入队。

发行处理返回“输入已变化”（`errReleaseChanged`）时，队列只刷新这一项、不确认，随后可能立即重新领取同一张。因此只有确实检测到并发变化，或本轮已提交写入时，才能返回它。条件不变时每次都会返回的路径会让队列在同一张上空转。2026-11-27 的 109 升级就因此卡住整条发行队列。

程序批次首次写入时打开，满 500 条、运行 1 小时、轮次结束、暂停或关闭时结束。空批次删除。每一步的幂等键由目标、主题、规则版本、代次和步骤派生，重启后回放原结果。总开关关闭、开启者失效、暂停或扫描运行时不读取证据、不出站。

### 4.3 来源退避和进度字段

各来源独立限速。429 和 503 请求在 10 秒内最多重试 5 次并遵循 `Retry-After`。其他可重试错误在队列路径立即暂停来源。来源连续失败按 5、10、20、40、80、160、180 秒暂停，随后按 `Retry-After` 等待，成功一次清零。来源恢复后从记录的失败步骤继续，前序结果走缓存。专属于一张发行的解析、参数拒绝或本地声纹错误按项计次，前两次间隔 5、10 秒，第三次状态为 `query_error`。来源等待不增加发行失败次数。

`GET /api/v1/admin/curation/progress` 的 `queues` 固定五项，每项 `id`、`state`、`remaining`、`ready`、`successful_requests_per_second`、`completed_items_per_second`、`eta_seconds`、`pause_reason`、`source`、`retry_at`。队列状态为 `running`、`idle`、`paused`、`disabled`、`unavailable` 或 `waiting_for_scan`。暂停原因可为 `disabled`、`paused`、`waiting_for_scan`、`waiting_for_stability`、`waiting_for_fingerprint`、`source_disabled`、`rate_limited`、`source_unavailable`、`invalid_response`、`invalid_query` 或 `fingerprint_failed`。声纹预查的速度统计只计实际 AcoustID 请求。 队列对应的来源全部停用时，即使剩余为零也返回 `state=disabled`、`pause_reason=source_disabled`、`source`、`inactive_reason`。密钥不足时可返回首个缺失的 `missing_key`，停用期间无预计完成时间。

## 5. 模型的工作与调用规则

规则 111 起，识别不再交模型（ADR 0010）。整理模型通过以下入口工作。

1. 本地辅助。只做结构：核对目录内完整的文件归组及碟曲顺序，将符合 `checkedGrouping` 约束的分配写入可撤销的 `local_model_groupings` 和 `local_model_grouping` 操作，由扫描应用。归组可调整标为推断的碟号和曲号，真实标签仍须相符。文字、编码与艺人拆分交模型修正。
2. 收尾核对。保留 `verify_*`、`release_merge` 和 `artist_identity`。对上 MusicBrainz 后比较名字差异，或在手动艺人联网功能中提出 MusicBrainz 艺人候选。结构核对通过才写对应，不能核对的候选进入人工确认。
3. 模型修正。零工具文本调用按目录填写带出处的文字和版本线索，见第 5.5 节。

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

- 引文从标签、音频路径段 `segment`、CUE 路径段 `cue_segment`、目录路径段 `directory_id + segment` 或旧编码读法 `encoding + tag` 取得，段号从零开始。括注包括半角、全角圆括号、方括号、【】和花括号。厂牌、目录号、条码、地区、介质、版本、类型、流派和四位年份须是引文中的连续片段，比较按 `GenreKey` 折叠，真实标签也按片段核对。片段须落在词边界上：命中段首尾是字母或数字时，相邻字符不能也是字母或数字，中日韩文字处不要求边界，所以 `US` 不能由 `Music`、`1999` 不能由 `VICL-61999` 通过。边界规则只在 `curation.BoundedIndex` 定义，核对证据的片段匹配都用它：本条的引文与真实标签、别名括注前的姓名、本地文字修正、名字纠正的网页引文（`web_name`，标点改作分隔后比较）、介绍出处页、管家艺人出处页，以及修正版本线索的本地出现核对。识别里比较外部发行标题与版本词属于选版打分，不走这条规则。条码去空格和连字符后须为 8–14 位数字。介质按第 2.3 节的分词规则核对 web、cd、vinyl、sacd、dvd、bluray、cassette 家族。提示词与核对器共用 `FillNoiseWords`。
- 普通字段的文件出处格式有效、所引标签或路径段找不到引文时，在同一 `file_id` 的 CUE 路径和音频路径中逐段查找引文原文。只有一个路径段命中时，将出处改为该段的 `cue_segment` 或 `segment`，按该段核对引文、值和真实标签。没有命中或多段命中时仍记 `quote_not_found`。越界段号仍记 `unknown_path_segment`。
- 专辑名和曲名共用第 5.5 节的标题清理规则。年份可取日期开头的四位年。
- 署名按扫描层实际存储的艺人集合比较。同一标签值内的多行拆分须按序定位并重建连接符。同一文件、同一标签有多条值时，行数须等于值数，每行按原顺序引用一整条；按模型顺序保存姓名，值间连接词为空串，显示时用 ` / ` 分隔。可以去掉同一人的括注别名，在同一艺人格内以 `kind=alias` 提交。引用路径时，引文须含完整括注，括注前紧邻扫描、真实标签或同批通过的艺人名，之间可有空白；带 CV、Vo.、feat.、with 等角色标记的括注不作别名。碟号、曲号由扫描处理。曲目角色署名只接受基于原始角色标签的完整列表拆分，见第 5.5 节。
- 只读试填保留按范围选样、短编号还原、可选的查询线索探测、拆批以及每次调用的原答和用量报告。临时错误与修正共用短重试，一次调用内各次出站的用量合计报告。

### 5.5 模型修正层

> 全部重新修正（`redo_requested_at`、重做期间旧值仍生效、同值不换归属）与全库重扫见[全库重做合同](./curation-redo-contracts.md)。

发行页从同一份目录事实构造修正范围和本地清理范围。修正领取在一个只读可重复读快照构造至多八个范围及其旧答案，一条按目录键、出处摘要和待领取状态筛选的更新登记实际领取项。摘要或成员失配时整批合用一次写锁重投影；完成时仍在目录写锁内校验该项。迁移 0113 的 `curation_correction_scopes` 以 `directory_key` 为主键，存 `release_ids`、`source_digest`、`status`、`attempts`、`run_id`、`claimed_at`、`next_attempt_at`、`last_error`、`result`、`model`、`operation_id` 和 `finished_at`。源摘要按文件的路径、CUE、原标签、CUE 标签及旧编码原始字节计算。模型配置改变保留已完成的范围。迁移 0133 为范围登记 `verify_version`，历史范围默认为 1。程序整理在投影后用已存 `result` 重新核对旧版本的已完成范围（`FillVerifyVersion=7`），每轮最多八个，每个范围独立提交。复核后仍有格式错误、无法绑定字段值且未经过修复轮的范围，在同一事务登记 `redo_requested_at` 和新版本，由修正队列领取一次。其他范围仅在本地核对。可还原目标、字段和值的历史拒绝直接写为待核实修正，包括真实标签被替换、值不在引文等拒绝原因。迁移 0137 删除 0136 的 `format_retried` 列，降级恢复布尔列，默认假，并删除仍待核实的值；有过待核实值时，由维护任务重建派生投影。运行中或已请求重做的范围由原流程完成。成员或摘要变化交回范围投影。复核复用整轮替换，保留模型尝试次数与完成时间，适用于模型未配置或模型暂停的情况。旧值失效沿用范围归属，无需生成撤销抑制。

第 6 版复用同一核对器处理已存建议。旧单段原样角色署名和空答复从当前结果移除，原待核实值按整轮替换失效，被拒关注项随投影刷新移除。六位日期码和可唯一改锚的路径引文在本地复核生效。

第 7 版复核先从旧答复找出缺席的格，再按目录键和格取最近一次旧操作的未撤销值。带 `review_basis` 的值（含已核实的）取依据，普通字段取值与出处，流派保持行序。主署名按同操作、同目标的 `local_credit_parts.parts` 与出处逐一配对，没有拆分记录的多值按 ` / ` 配对，同目标别名随艺人格补回。角色格还须恢复该标签出现位置的 `parts/joins`。缺出处、段数不符的格跳过。重建项作为沿用项在当前文件上核对，使用 `fill-verify-v7/<目录键>` 派生操作键，补回过程不调用模型。

每个目录各用一个读已提交的短事务领取，先取 `LockCatalogWrites` 再读目录证据和锁范围行；投影、重核、批量重做、取消与释放也遵守目录写锁优先的顺序，投影按 `directory_key` 升序写入有变化的目录。

普通值的 `source` 必填 `kind/id/tag/encoding/segment/quote` 六键。`tag`、`encoded_tag` 使用文件短号与标签键，后者另给读法；`path`、`cue_path` 使用文件短号与零起段号；`directory_path` 使用目录短号与零起段号。不适用的字符串填空串，段号填 0。引文逐字取自所指标签或路径段。解码时还原文件号、目录路径及对应定位键。非法出处组合记 `invalid_source`，只影响该值。

首轮只给扫描层本地材料。发给模型的输入由 `fill_trial_input.go` 转换：各文件相同的标签提到发行的 `common_tags`，文件 `tags` 只列其余原文；文件给 `non_real_tag_keys`，不再给 `real_tag_fields`、`mb_*` 键和 `scan_tags` 里与标签重复的注释；角色条目以 `role`、`tag_key`、`value_index` 引用标签原文。核对器、报告和摘要仍用完整的 `FillItem`。引用公共标签时 `kind=tag`，曲目格的 `id` 写本文件号，发行格写本发行任一文件号。答复的 `items` 对象以每个短项号为必填键。每项含 `digest` 和全部发行、文件短号（只读试填另含 `hints`）；每个发行的 12 格、每个文件的 `title/artist/isrc` 及角色格均必填。该格现值（`scan`）有误或缺失、且本地文字能逐字给出正确值时填值；现值已经正确、与 `scan` 相同或找不到逐字出处时填 `无`。系统提示词由 `backend/internal/app/fill_trial_prompt.go` 的正文与 `fillPromptExamples` 固定例子拼成，正文按何时填、输入字段、出处、各字段、允许的清理、角色署名和答复格式分块，只读试填的文本入口另附 `fillTrialHintRule` 收名字线索；每个例子都须能按核对器给出的处置通过，由单测把关。普通格填 `{value,source}`；`genre` 填多行数组；`album_artist/artist` 填 `{kind,value,source}` 行数组，`kind=name` 为姓名，`alias` 为同目标别名。程序从格中展开核对项，填值记 `new`，占位记 `none`。文本缺格按占位处理并计数，缺整项记 `missing_row`。旧值只供后续冲突追问和写入。

迁移 0114 仅将 `shelved` 且 `last_error=invalid_row` 的范围放回 `waiting`，清零尝试次数并清除错误和下次尝试时间。其 down 为空操作，保留其后的领取和处理进度。

发行可另填厂牌 `label`、流派 `genre`、发行日期 `release_date`，曲目可填 `isrc`。引文可来自输入中的出版方标签、版权行、目录名及 CUE、NFO 文字。流派每值一行，可取斜线或逗号分隔的一项，值内禁止分号、全角分号和顿号。发行日期保留 `YYYY`、`YYYY-MM` 或 `YYYY-MM-DD` 的精度并校验公历日期，与本发行扫描年份或同批通过的年份不符时拒绝日期。ISRC 去掉连字符后须符合 `^[A-Z]{2}[A-Z0-9]{3}[0-9]{7}$`。试填按扫描层的厂牌、流派列表、日期、类型、地区及曲目 ISRC 比较差异。

目录、音频和 CUE 路径段中的引文可用独立的六位数字 `YYMMDD` 推出合法的完整发行日期。日期码必须完整包含在引文中，两侧在实际路径段里均不得紧邻数字。世纪取本发行扫描年份，扫描年份缺失时取本发行一致的真实标签年份，年份的后两位须为 `YY`。缺少或不匹配的年份证据时，完整日期建议仍待核实。路径日期码可补全只到年份精度的真实日期标签。此规则只用于 `release_date`。

介质按家族比较并写规范值，厂牌、版本、目录号、地区和条码按 `GenreKey` 比较。等价建议记为通过且无差异。类型按规范词与中日同义词归一，未知词按 `album_type_unknown` 拒绝并进入定向修复。最终仍无法归类的模型类型和介质以原文显示，大小写保留，空白按 `NormalizeValue` 处理。模型主类型优先，缺省取扫描主类型，副类型取并集并按词表排序。整组有变化时保存模型原文和合并后的类型数组。流派按同一目标全部通过项的流派键集合比较，忽略顺序与重复，集合有差异才写入各行。多行艺人署名另有姓名顺序和连接词，角色署名另有拆分结构，均按核对结果保存。别名作为识别线索保存。试填的通过数和差异数仍按核对结果统计。

修正与试填使用同一条标题规则。专辑名和曲名只可去首尾空白、文件名扩展名、整段均为噪声词的括注，以及两侧带空白的横线分开的、有艺人出处支持的一侧。曲名还可去掉文件名开头的碟曲编号。两者均保留版本括注和后缀，包括豪华版、Deluxe、Edition、Single、EP、Live、Instrumental、Remix、Acoustic、Remaster、Remastered、Edit、Version、Mix 等。带 feat.、ft.、with 等署名的括注也要保留。例如 `01 夜航 (Live) [FLAC].flac` 可提取曲名 `夜航 (Live)`。

发行和曲目的艺人字段按各自的扫描署名核对。如果完整出处与扫描存储的唯一署名相同，半角或全角斜线（`/`、`／`）属于该名字。沿斜线拆出的同组建议记 `stored_single_artist`，原样提交仍可通过。扫描已存多位艺人时可沿原斜线分隔；在 `&`、`、`、`feat.` 等其他分隔符处拆分仍按原规则核对。

文件输入 `role_credits` 列出本曲目原始角色标签。作词、作曲、编曲、指挥、演奏及制作人分别用 `lyricist/composer/arranger/conductor/performer/producer`。有角色的文件按 `role_credits` 数组下标逐格作答，单人填 `无`。多人拆分只给 `parts`（2 至 100 个非空姓名）和 `joins`（相邻姓名间的原文）。程序从该条目补齐本文件编号、角色、标签键、`occurrence_index` 和完整引文。没有角色条目的文件省略 `role_credits`。姓名与连接词须逐字顺序重建原文，连接词只允许艺人投影的角色分隔符和带空格的小写 `and`。圆括号内不得切分。错误按字段记录 `invalid_source/quote_not_found/invalid_split/split_mismatch/duplicate_field` 等原因。

角色答复只有一段且逐字等于引文时视为无修正。所有字段的值和引文去首尾空白后都为空时，也视为无修正。无修正答复保留核对位置以便关联原答复，保存时省略，不参与写入、待核实、被拒及拒绝率统计，也不会触发修复轮。

迁移 0116 扩展修正字段约束。角色拆分按当前范围的操作和源摘要取值，`local_credit_parts` 的目标为曲目，角色取原角色，`source_ref` 为曲目编号、标签键、出现次序以 `/` 连接。完成新修正、出处失效或撤销时在同一事务刷新受影响的艺人投影。按发行撤销只撤该发行，按目标、角色、段和连接词抑制同一建议。降级删除角色拆分、对应的修正值和抑制记录。既有范围通过手动重填入口采用模型拆分。

新范围进入 `waiting`。调度器按运行 UUID 领取为 `in_progress`，每次运行共用一个模型批次，通过配置的模型端点提交答案。支持工具时强制调用一次 `submit_corrections`，Schema 用项内短号作属性名，出处、值、艺人行、流派行、角色拆分和同形文件放在根级 `$defs` 由本地 `$ref` 引用，所有对象只允许声明的必填键，出处编号由程序还原核对。生产修正不收名字线索。端点以 400/422 拒绝时，先按错误里的参数名降输出上限、去掉工具选择或推理强度，认不出参数名的才按不支持严格模式处理。工具按本批 Schema 提交，程序按格解码和核对。工具能力未确认或不支持时使用文本格式说明；端点返回纯文本时按原文本入口解析。一次最多八个范围，沿用整理的暂停、日额度、并发槽位、稳定性和服务商退避。首轮修正与只读试填在发送前统计整个答复 Schema 的对象属性数与属性名、字符串枚举及常量的总字符数。超过 5000 个属性或 120000 个字符时记 `request_budget`，多项对半拆批，单项仍超限记内容过长。后续消息超限则结束本轮，保留首轮核对结果并对冲突格默认 `keep`。批次回包格式错误或多项输出截断逐级拆半，单个范围输出截断（`output_limit`）不重试，直接 `shelved`；整批被拒（`request_rejected`）拆成单项重发，单项仍被拒记 `request_rejected` 直接 `shelved`（全部重新修正中的已完成范围不改搁置，见重做合同），连续十个不同范围相同拒绝后模型暂停为 `configuration`（见第 5.1 节）；日额度不足（含额度压低的上限截断）先对半拆批，单项仍不足时延至次日零点；`curation.correction.usage` 日志带结果码 `code`；补答只发受影响的范围：该项输入、首轮答复和反馈，Schema 只含被拒格和同组艺人格；单项输入超过请求上限以 `request_budget` 搁置。缺行、重行、摘要不符只影响对应项。失败第一次、第二次分别延后 5、10 秒，第三次进入 `shelved`；服务商退避保留次数。修正范围均已完成或搁置时，元数据页展示原有问题，并按发行列一项 `correction_shelved`，可查看各目录的错误并重新修正。服务重启释放在途领取。范围出处变化时，已完成且有操作的范围保留结果、写入新摘要并置 `verify_version=0`，由复核用新输入核对旧答案：全部通过且没有新格子时沿用，有格子被拒或出现新曲目才回到 `waiting`；其他状态的范围直接回到 `waiting`。所有成员消失时删除。

首轮及后续修正请求在 Responses 与 Chat Completions 下使用固定缓存键 `curation-correction-v2`。Messages 下的修正请求也不标记 `system`，因为工具定义随批次变化，无法复用缓存前缀。只读试填不带键，在 Messages 下仍标记 `system`。

每范围至多一次后续调用，格式修复与冲突追问共用消息链与日额度。两轮的系统提示词及文本格式说明相同，后续工具 Schema 按本轮需求替换。最后一条用户消息开头说明首轮已结束、本轮只提交该消息要求的部分，文本入口在此补充 JSON 格式说明。值或出处不合格时，反馈指出项号、格、错误及原值。后续 `items` 以全部待修复项号为必填键，用首轮填空结构整项重交。程序按原修复分组替换待修建议，保留其余通过行。

每批实际发出模型调用时记一条 INFO 事件 `curation.correction.usage`，包含 `calls`（实际发出的轮数）、`items`（范围数）及两轮合计的 `input_tokens`、`output_tokens`、`cached_input_tokens`、`cache_write_tokens`。端点未给出的缓存读写用量按 0 累加。日额度和日账仍按输入、输出用量统计。

首轮填 `无` 的格与上一轮有效修正冲突时，用编号逐格列出旧值、拆分、出处、引文和本轮占位，要求在 `decisions` 中答 `keep` 或 `scan`，并给出判断标准：上一轮的值在本轮输入里仍有逐字出处、且与 `scan` 不同答 `keep`，否则答 `scan`。格式修复反馈要求与现值相同或缺乏依据的格填 `无`。后续只提交本次需要的部分。无效、缺失或未发出的决定按 `keep`；修复成 `new` 的格采用新值。日志事件 `curation.correction.reconcile` 按范围记录 `same/changed/kept/reverted/defaulted` 和两轮合计的 `missing_cells`。两轮实际用量合计记入日账。范围的每一条结果用 `repaired` 记录该范围是否经过修复轮。最终核对未通过的行保留 `accepted=false` 和中文原因对应的核对码。若目标、字段和值能还原为该目录字段的类型，则写入修正层，结果标 `unverified=true`，产生 `model_unverified`（模型修正待核实）。写入时记录原核对依据；识别读取本地字段时跳过待核实值，继续取有效人工、已核实模型或扫描值。无法还原字段值的建议产生 `model_rejected`，无法定位字段的归到范围首个发行的 `model_output`。新建议的核对拒绝计入正确率闸门。

关注项列表的类别、每版与全库的待处理及已核实计数均含 `model_unverified`。待核实条目的依据保留拒绝原因、引文与修正值编号。保留使用 `review_release_issue`，问题键为 `model_unverified:<field>` 或 `model_unverified:<track>:<field>`。核实在同一事务内按当前范围持有的值编号清除 `curation_correction_values.unverified`，更新识别队列与关注项。结果行保留当时的核对结论，不记核实状态；核实状态只记在值行上。范围整轮替换（模型重跑、本地复核、沿用上一轮）写入带复核依据的值时，若同一目录键、同一目标字段、同一值的最近一条未撤下值行已核实，新行继承已核实；值变了的仍按待核实写入。复核重建缺席的格时，带 `review_basis` 的值无论是否已核实都按依据带入，不再重新核对。核对行的改写在关注项刷新函数 `catalog_refresh_attention` 末尾完成（迁移 0192）：依据中修正值都已核实、且有旧核对行的待核实问题，核对行改到当前依据，管家列表仍为已核实；依据里还有待核实值时保留旧核对行，问题重新打开。“还有待核实值”从依据的值编号出发按主键查值行（同在 0192）；写成 `v.id IN (子查询)` 时规划器会对每个关注项整表扫描待核实值行，8 千发行的全库刷新约 71 秒。替换使识别证据变化时，发行重新排进识别，关注项要等识别结束才刷新，所以改写不放在修正写入事务里。取消或撤销核实时恢复对应值的待核实状态。改正使用发行或曲目字段改正，撤回使用模型修正撤回。

每个范围取得目录写锁，复核运行编号、出处和成员，在同一事务内写入逐字段结果及完成状态。一个 `model_correction` 操作关联范围内全部实际修正。只有 `(directory_key, operation_id, source_digest)` 与当前范围行一致、发行仍在 `release_ids` 中且 `withdrawn_by IS NULL` 的修正值才由该范围持有。本轮完成时整轮替换：持锁重读上一轮仍生效的值，将 `keep` 格的检查项标 `carried=true` 并入整轮核对。沿用通过的值随本轮写入，沿用的待核实项仍未通过时保留原核对依据，先前通过而当前失去依据的项静默丢弃。`scan` 撤回到扫描值，`new` 只采用本轮建议，名字查询线索与历史 `group` 不沿用；本轮无实际写入时，范围的 `operation_id` 为 NULL，该范围没有有效修正。署名拆分和别名依同一规则生效。发行 `album` 映射为 `title`，`album_type/region/medium` 分别映射为 `album_types/country/media_type`。曲目文字及编号用 `title/artist/isrc`。修正只写 `curation_correction_values`，署名拆分写 `local_credit_parts`。撤回只对范围仍持有的值按操作和目标设置 `withdrawn_by` 并写入抑制。换轮失效只保留历史记录。模型与外部来源的写入和撤回各自独立。

`curation_correction_values` 保存发行、可空曲目、字段、前值、值、出处数组、目录键、源摘要、显示槽位、操作和撤销操作。迁移 0128 补齐旧类型、地区和介质记录的显示字段。带显示字段的记录仅在范围仍持有该操作、模型取值行有效且没有人工覆盖时记为生效。撤销按显示字段和规范化值抑制；别名继续按线索处理。流派每条建议分别保存值与引文，视图在同一发行、范围和操作内按记录序号去重，保留首次拼写及全部引文。日期编码为保留精度的 JSON 字符串，曲目 ISRC 编码为去掉连字符的单项数组。降级删除这四个新字段的范围修正，恢复旧视图与关注项字段清单。

迁移 0119 为当前有效的类型和介质回填 `display_value`，新修正沿用同一显示规则。类型只取专辑类型词表中的规范值，可归类的介质沿用目录扫描的归一函数。专辑类型依次取人工修改、带真实标签或旧编码引文的模型修正、带目录名或文件名引文的模型修正、扫描到的文件类型标签、外部发行组类型。同类引文取最新有效记录。程序从标题后缀推断的类型排在最后。介质沿用通用显示顺序和标签引文优先规则，现有来源中模型值优先于扫描值。显示视图按发行、目录键、操作、出处摘要及撤销标记取值。撤销或本地文字变化使范围失效后，显示重新取现有各级值。显示值不进识别；识别使用的介质与地区线索见下段。

同一专辑的不同版本由程序核对本地曲表并保存归组关系。见[专辑归组合同](./correction-group-contracts.md)。专辑显示名和缺少有效修正范围时的只读兜底见[目录摘要合同](./catalog-summary-contracts.md#专辑显示名与发行信息)。有效标题、艺人、别名、编号和三类版本线索进入识别输入。`edition` 的模型操作须仍持有有效的版本说明自动字段。`medium`、`region` 须属于当前目录键、操作和源摘要对应的范围，且发行仍在成员中。已撤销的值退出识别。写入、撤销或范围失效改变识别摘要时，相关发行重新排队。已认到组或版本存疑的发行即时复核，先查确切编号；版本线索变化时可继续按当前规则识别，只有认到同组确切版本才升级原组对应，无法缩小范围时保留原对应。

0113 有损降级按修正操作的 ID 移除本层的自动字段、拆分、撤销、抑制及幂等收据，并恢复旧操作类型约束。后续外部写入的撤销快照若引用已删除的修正，则清除对应自动前态。回退后用旧版本完整重扫重建派生投影。

拒绝率窗口使用当前模型或手动恢复以来最近二十个完成范围，分子和分母都排除沿用项，分母是其余核对字段数。分母达到 100 且拒绝严格超过四分之一时，调度器在 `curation_model_state.correction_pause` 记录 `correction_rejections`，仅暂停修正调用。更换整理模型或显式重试后重新统计。

| 管理员接口（前缀 `/api/v1/admin/curation`） | 请求与响应 |
| --- | --- |
| `GET /progress` | `correction` 含 `waiting/redo_waiting/in_progress/shelved` 整数、可空 `rejection_rate` 比例及可空 `pause_reason/reason_detail`，均按范围计。进度不再含修正发行数和字段数，改由 `GET /corrections/summary` 读取。 |
| `GET /corrections/summary` | 返回 `{corrected_releases,written_fields}`，分别统计当前生效的修正所涉及的不同发行数和修正字段数，排除原样抄写。前端修正行单独请求，待修正和进行中的范围清零时刷新一次，不随进度轮询。 |
| `GET /corrections` | `page/page_size` 默认 1/50，最多 100。可选 `release_id`（发行 UUID）同时限定条目与修正摘要的范围。可选参数 `state` 取 `active` 或 `inactive`，默认 `active`，重复传入或值无效时返回 `400 invalid_input`。原样抄写指修正前后值相同（均为 `NULL` 时也相同）、`album_types` 为 `NULL`，且不存在同一操作、同一目标及对应角色的两段以上艺人拆分。拆分目标有曲目时取曲目，否则取发行。`artist` 对应角色 `track_artist`，其他署名字段对应同名角色。排除原样抄写后，至少有一条生效修正的可见发行归入 `active`，仅列生效字段。至少有一条修正且全部失效的可见发行归入 `inactive`，列出全部失效字段。仅有原样抄写的发行不算有修正，不进入列表、修正摘要或分页总数。响应 `items[{release_id,group_id,title,artist,artwork,fields[{track_id,field,before,after,sources,directory_key,operation_id,active,inactive_reason}]}]`、筛选后的 `pagination{page,page_size,total}` 和全体可见修正发行数 `summary{active,inactive}`。字段生效时 `inactive_reason` 为 `null`，失效时按顺序取首个成立的原因。`reverted` 表示已撤销。`manual` 表示同一字段已有人工修正。`local_changed` 表示目录范围已不存在、原文摘要不同或发行已移出范围。`basis_invalid` 表示范围仍由这一轮持有，但该轮已无对应的有效模型字段投影，涵盖扫描依据不符、旧值未通过现行字段校验、同一字段的另一模型候选胜出三种情形。`superseded` 表示目录原文摘要和发行成员资格仍匹配，但当前操作编号不同或为空，包括新一轮未写值的情况。文件出处含 `file_id/path/quote` 及相应定位键；目录出处为 `{directory,segment,quote}`，directory 是还原后的相对目录。 |
| `POST /corrections/revert` | `{"scope":"all","cursor"?}` 或 `{"scope":"release","release_id":"UUID"}`，返回 `{reverted,skipped:[{operation_id,code}],next_cursor}`。整批撤销首段在幂等收据里记下当时的操作清单，每段按清单顺序撤销最多 50 条；`next_cursor` 是已处理条数的十进制字符串，为 null 表示结束。续撤沿用同一 `Idempotency-Key` 并传回 `cursor`，同键同段重放返回保存的结果。`cursor` 只用于 `all`，不是正整数或与收据不符时返回 `400 invalid_input`。按发行撤销一次完成，跨发行操作仅撤目标成员的修正和署名拆分，识别线索按目标和值写抑制。 |
| `POST /corrections/retry` | 空请求体，将搁置范围放回待修正并解除拒绝率暂停，返回 `{"count":范围数}`。 |
| `POST /releases/{id}/correction` | 空请求体，令该发行所在范围重新等待领取，返回 `{"count":范围数}`。 |

已处理的「已修正」（`corrected`）要求发行至少有一条生效的模型修正，原样抄写不计入。

写请求带可信 Origin 及 UUID 格式的 `Idempotency-Key`。沿用整理错误信封 `{error:{code,message},request_id}`。分页无效为 400 `invalid_pagination`，JSON 无效为 400 `invalid_json`，不合法的范围、幂等键或发行号为 400 `invalid_input/invalid_id`，没有目标目录为 404 `not_found`，同键用于其他范围为 409 `idempotency_conflict`。撤销冲突以 `skipped[].code` 返回。认证、管理员和 Origin 校验沿用通用接口。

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

资料读取按来源等级和可见身份家族合并。默认图片源依次为 Fanart.tv、TheAudioDB、Commons、插件。默认简介先查中文维基百科、TheAudioDB 中文、英文维基百科、TheAudioDB 英文，再按语言和安装顺序查插件。自定义顺序时按来源依次查询，每个简介源先查中文再查英文。同一语言首次写入成功或返回 `occupied` 即算命中，本轮不再查询该语言的后续来源，另一种语言继续独立查询。`suppressed` 不算命中。资料队列也处理只有 Wikidata 对应的艺人以及插件来源。图片和中英文简介均达许可等级才跳过，三者都没有才记 `no_match`。艺人对应变化时按依据清理，恢复简介时按 `(artist_id,lang)` 核对归属和冲突。艺人图片和简介操作支持单条、按批次和按来源撤销，撤销标记主题为 `artist_image` 或 `artist_bio`，标记值为 `{source,external_id}`。提交后清理图片前按内容寻址存储键统计引用。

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

## 7. 进度、存储与接口

### 7.1 表和源闸门

整理使用 `curation_settings`、`curation_batches`、`curation_work_states`、`curation_pending_items`、`curation_model_exceptions`、`curation_model_usage`、`curation_model_state`、`curation_suppressions`、`external_links`、`release_external_values`、`track_external_values`、`release_external_artworks`、`track_external_lyrics`、`artist_external_artworks` 和 `artist_external_bios`。外部源设置在 `curation_source_settings`，源声明由应用装配注册。MusicBrainz、Cover Art Archive、LRCLIB 和 AcoustID 按注册顺序提供能力。AcoustID 还要求指纹工具和密钥可用。治理操作类型包括 `release_auto_correction`、`track_auto_correction`、`release_external_artwork`、`track_external_lyrics`、`external_link`、`release_group_change`、`release_merge`、`release_auto_merge`、`artist_merge`、`artist_link`、`artist_manual_image`、`artist_manual_bio`、`artist_external_artwork`、`artist_external_bio` 和 `local_model_grouping`。

源接口返回 `enabled`、`active` 和 `inactive_reason`。`inactive_reason` 还包括 `fingerprint_unavailable`、`bundled_key_rejected`、`search_unconfigured`、`key_missing` 和 `key_invalid`。后台调用统一经 `curation.Sources`，管家对话里的 MusicBrainz 工具直接使用适配器。

主要表的字段如下。

| 表 | 字段和约束 |
| --- | --- |
| `release_external_values`、`track_external_values` | 对象编号、字段和来源为主键，JSON 值、扫描依据、写入操作、级别和快照编号随行保存 |
| `releases` | `auto_revision BIGINT NOT NULL DEFAULT 1`、`curation_attempted_change_at` |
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

进度响应的 `releases` 含 `total`、`processed`、`matched`、`unmatched`、`conflict`、`try_later`、`query_error`，`pending` 含 `waiting_model`。发行统计使用当前规则的工作状态，已有版本记录的已匹配发行及当前文件摘要上确认不对应的发行也计入。有效确认跨规则升级继续计入已处理；`unmatched`、`conflict` 只算待处理，不含当前文件摘要上已确认不对应的发行，与未匹配列表、冲突列表的 `summary.total` 一致。文件摘要变化后确认失效，恢复按规则版本统计。每条队列含 `id`、`state`、`remaining`、`ready`、速率、`eta_seconds`、`pause_reason`、`source` 和 `retry_at`。模型进度含运行数、并发数、配置状态、暂停原因、重试时间、模型名、日用量和 `waiting_model`、`in_progress`、`shelved` 计数，`waiting_route` 计入 `waiting_model`。

### 7.2 管理员接口

所有管理员写接口要求同源请求。主要接口如下。

| 方法和路径 | 当前行为 |
| --- | --- |
| `GET /api/v1/admin/curation/settings` | 返回 `enabled`、`enabled_by`（`{id,username}`）、`enabled_at`、`active`、`inactive_reason` |
| `PUT /api/v1/admin/curation/settings` | 设置 `{enabled}`，打开时记录开启者 |
| `GET /api/v1/admin/curation/progress` | 返回程序与模型进度 |
| `GET /api/v1/admin/curation/sources` | 按注册顺序返回源能力和状态 |
| `PUT /api/v1/admin/curation/sources/{id}` | 设置源 `{enabled}` |
| `PUT /api/v1/admin/curation/sources/{id}/keys/{name}` | 设置源密钥 |
| `DELETE /api/v1/admin/curation/sources/{id}/keys/{name}` | 删除源密钥 |
| `GET /api/v1/admin/curation/batches?page=&page_size=` | 倒序分页返回批次 |
| `GET /api/v1/admin/curation/batches/{id}` | 只返回批次摘要，不包含操作明细 |
| `POST /api/v1/admin/curation/reverts` | 按批次或来源批量撤销，带 `Idempotency-Key` 和游标 |
| `GET /api/v1/admin/curation/suppressions?release_id=&page=&page_size=` | 倒序分页返回抑制标记 |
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

设置响应还包含 `model_concurrency`、`model`、`daily_token_limit`、`max_request_tokens`、`max_output_tokens` 和 `paused`，关闭状态的 `inactive_reason` 为 `disabled`。批次项目字段为 `{id,tier,opened_at,closed_at,operations,reverted}`。批量撤销请求为 `{scope:{kind:"batch",id,release_id?}|{kind:"provider",provider},cursor}`，响应为 `{reverted,skipped:[{operation_id,code}],next_cursor}`。`release_id` 限定撤销的发行范围，见[受治理操作合同](./governance-contracts.md#44-操作分组与按发行撤销批次)。源项目字段为 `{id,name,capabilities,enabled,active,keys,requirements,upstreams,inactive_reason}`。抑制项目字段为 `{id,target_type,target_id,subject,value_hash,value,operation_id,created_by,created_at}`。

设置 PUT 接受 `enabled`、`paused`、`correction_enabled`、`correction_paused`、`judgement_enabled`、`judgement_paused`、`model`、`daily_token_limit`、`max_request_tokens`、`max_output_tokens` 和 `model_concurrency` 的部分更新，至少提供一个字段。某一层从关到开时清除它的暂停。`model` 最多 200 字节，空串表示使用开启者管家模型。`daily_token_limit` 接受 null 或 1–10¹² 的整数，`max_request_tokens` 必须为 1–10¹² 的整数，`max_output_tokens` 接受 null 或 1–10¹² 的整数，`model_concurrency` 只能为 1–16。仅从关闭到开启 `enabled` 时记录调用者并清除 `paused`，关闭不清除已有自动层。提高 `max_request_tokens` 会重新打开因 `content_too_long` 搁置的待定项和因 `request_budget` 搁置的修正范围，提高或清除 `max_output_tokens` 会重新打开因 `output_limit` 搁置的修正范围，并给重做因 `output_limit` 放弃的已完成范围重新打上重做标记（由不限改为有值不重开），提高或清除 `daily_token_limit` 会让因额度延到次日的待定项和修正范围立即可领取，切换模型会重置已停下的项。模型 PUT 的字段变化不改变程序输入摘要。

`GET /api/v1/admin/curation/progress` 返回 `state`、`rule_version`、`releases`、`pending`、`batch`、`queues`、`model` 和 `last_pass_finished_at`。`model` 段包含 `running`、`concurrency`、`configured`、`pause_kind`、`reason_detail`、`retry_at`、`can_retry`、`context_hint`（封顶时写窗口与实际上限）、`context_window`（整理模型的上下文长度，未知为 null）、`request_budget`（实际单次上限，未封顶时等于 `max_request_tokens`）、`state`、`unavailable_reason`、`model`、`today`、`daily_token_limit` 和 `items`。`today` 含日期、输入 token 和输出 token。没有装配程序循环时程序 `state` 和队列状态为 `unavailable`。

后台整理会话的列表和详情使用管家会话接口，整理合同只约定会话 `kind=curation`、开启者、项计数和删除时的繁忙冲突。艺人图片、简介、链接等 HTTP 写接口属于 [艺人合同](./artist-contracts.md)。管家普通对话、网页工具和审查证据分别见 [管家运行时合同](./steward-runtime-contracts.md)、[管家联网合同](./steward-web-contracts.md) 和 [管家审查合同](./steward-review-contracts.md)，不在本合同重复定义。

修正接口 `GET /api/v1/releases/{id}/corrections` 和修正成功响应中的每个字段带 `auto`，其值为 `{mode,value?,operation_id,provider_kind,provider}` 或 `null`，`effective_value` 是人工、模型、扫描及外部候选的显示结果。发行详情和版本对比按字段返回 `field_layers`，显示值、被覆盖的值和管理员分层依据见 [Catalog REST 合同](./catalog-rest-contracts.md)。

发行详情的识别投影总带 `musicbrainz_names` 数组，每项为 `{target_type,target_id,field,local_value,effective_value,musicbrainz_value,basis_operation_id,external_id,revision,can_adopt}`，无项目时为空数组。艺人对应投影带 `judged_by_model`，只有 `model_identity` 建立的对应才为真，并带对应操作 `operation_id`。

模型两层（2026-12-11，0184）：`correction` 由 `correction_enabled && !correction_paused` 放行，`select`、`verify`、`rejudge` 由 `judgement_enabled && !judgement_paused` 放行，闸门只在 `schedulingConditions.allows`；`local` 归组不受影响。关闭不撤销已写入的修正。
管理员对单张专辑的手动重试（`POST .../corrections/retry` 带 `release_id`，在等待行记下 `redo_requested_at`）不受层开关限制，自动修正暂停（`correction_pause`）仍然限制。
全库重扫的模型两步：层关闭时跳过并在该阶段写 `reason`（按请求语言），层暂停时停在该阶段等待，`reason` 写已暂停。

`GET /api/v1/admin/background/queues`（管理员，app 层组合）返回 `{items:[{id,state,reason,remaining,eta_seconds,retry_at}]}`，固定 12 行、固定顺序，
顺序为 `release`、`artwork`、`lyrics`、`artist_media`、`fingerprint`、`plugin_release`、`local`、`correction`、`judgement`、`artist_web`、`sonic`、`loudness`。`eta_seconds` 只在 `running` 且有速度时给出。状态与原因只能是下表的组合：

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
模型三行按待处理项与修正范围计数、预计时间用最近一小时完成数估算，整理艺人用 `ArtistWebQueue`（全库入队未完成、还没有待处理项时 `ArtistWebQueue` 报 `running`，这一行也是 `running`、`remaining=0`，不按余量为零判为 `done`；其他行不受影响），声音与响度用 `LoadQueueProgress` 同一次快照。声音分析没开或不可用是 `disabled`+`sonic_off`，响度引擎不可用是 `disabled`+`source_off`（前端在这两行写“不可用”）。管家工具 `get_background_queues` 只读。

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
| 旧版本地辅助回归夹具（结构分工变化见第 5 节） | `TestPostgreSQLLocalAssistSevenReasons`、`TestPostgreSQLLocalAssistGroupingRevert`、`TestPostgreSQLLocalAssistBeforeMatch`、`TestPostgreSQLCurationModelRulesDirectoryAndPriority` |
| 模型五类错误、空答、分批、共享日账、识别查证预算、名字否定对和艺人联网额度 | `TestPostgreSQLCurationModelDailyLimit`、`TestPostgreSQLCurationModelRulesBatch400`、`TestPostgreSQLJudgeHTTPBudget`、`TestPostgreSQLJudgeNameKeepUncertainAndLateCorrection`、`TestPostgreSQLArtistWebSearchOrderedQueue` |
| 总开关、开启者、暂停、扫描、源开关、进度、接口样本、分页、回退迁移和过滤执行计划 | `TestPostgreSQLCurationEnabler`、`TestPostgreSQLCurationSourcesGate`、`TestPostgreSQLCurationCProgress`、`TestPostgreSQLAPIResponseSamples`、`TestPostgreSQLMigrationRollbackRoundTrip`、`TestPostgreSQLCurationFilterPlans` |


## 整理链与元数据待办

修正范围的逐字段核对保存在 `curation_correction_scopes.result`。只有通过的值进入修正值表；被拒的值及引用仍可从结果数组读取。识别工作状态与模型配置决定发行何时开始计入元数据待办；识别的名字软差异决定已匹配的发行名、专辑艺人能否得到核实。字段判定、条目编码和计数见[元数据问题与核对合同](./issue-review-contracts.md)。
