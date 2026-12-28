# 标签、署名与古典作品（⑥⑦⑧）

从[目录与扫描流程合同](./library-scan-contracts.md)拆出：§3 的标签多值、署名与合辑（⑥⑦），古典作品与乐章（⑧）；章节编号沿用原合同。

### 音频流与 CUE 文本

- ID3v2 后紧跟 `fLaC` 时，从实际 FLAC 流起点读取 STREAMINFO、Vorbis 注释、封面和音频指纹。前置 ID3v2 只用于定位。估算码率使用 FLAC 流大小。
- CUE 比较 GBK、Shift-JIS、Big5、Windows-1252 解出的 FILE。引用有异时优先整套可在根内找到的解码，支持同主干换扩展名。其余按评分，Big5 假名无加分，西文排末位。

### 标签多值、署名与合辑（⑥⑦）

- 曲目艺人、专辑艺人及六类曲目署名共用 `metadata.CanonicalArtistNames`：
  按换行、NUL、分号（半角或全角）、` / `、` feat. `、` ft. `、` with ` 和顿号分段。半角分号两侧无需空格。曲目艺人、专辑艺人保留其余斜杠。作词、作曲、编曲、指挥、演奏、制作人的紧凑斜杠保留到入库：整串的规范化键命中库内已有艺人名或别名时保留整串，否则按括号外两侧紧贴姓名的 `/`、`／` 分开，继承工种、细分和来源，再去重。半角逗号和 &（含全角写法）保留。
  按原写法精确去重，不按别名改写事实。曲目展示以 ` / ` 连接，含括号外独立的 feat.、ft.、featuring、with 时保留标签顺序，其余按名字排序。
  解析署名先拆原文、再逐名 `BoundedText`，不得先删除换行。原始证据经 `metadata.AppendArtistTagEvidence` 收下（解析器、CUE、CUE 与物理轨合并共用），规则与人工意图见[艺人合同](./artist-contracts.md)。
- `metadata.JoinArtistValues(values ...string) string` 只展开换行/NUL，逐值 `BoundedText`、丢空、原写法去重并保留首次顺序，以 ` / ` 拼接。
  专辑艺人在 `finalizeTags` 中按级取首个非空级的全部值，之后才调用 `applyFilenameFallback`：
  Vorbis 为 `ALBUMARTIST → ALBUM_ARTIST → ALBUM ARTIST`；ID3 为 `TPE2 → TXXX:ALBUMARTIST → TXXX:ALBUM_ARTIST/TXXX:ALBUM ARTIST`；
  M4A 为 `aART → ----:ALBUMARTIST → ----:ALBUM_ARTIST/----:ALBUM ARTIST`；三种入口最后均回退到 `ALBUMPERFORMER`（ID3/M4A 保留 `TXXX:`/`----:` 前缀）。同级合并，全部键记入 `album_artist` 原文证据，`ALBUMPERFORMER` 不当署名。
  `ARTISTS` 和 `FEATURING` 在三种入口记为 `track_artist`，与 `feat.` 拆出的艺人共用姓名拆分、去重及曲目艺人路径，不归 performer。
- 物理文件和 CUE 虚拟轨已有曲目艺人标签时，从曲名的 `()`、`[]`、`（）` 括注开头，或正文两侧有空格的独立 `feat.`、`ft.`、`featuring` 取嘉宾，忽略大小写；`with` 不作曲名嘉宾标记。嘉宾按上述姓名规则拆分，保留逗号和 `&`，按出现顺序去重。原署名已有的名字（含逗号列出的同名嘉宾）不重复补入。
- 有新增嘉宾时，`scan_tags.title_featured_artist` 保存“原展示署名 feat. 嘉宾”，多位嘉宾以 ` / ` 连接；曲名及原始署名证据照录。曲目展示和艺人链接使用补全的署名。专辑艺人推断、目录艺人核对、合辑投票与发行分组仍用原标签。`CommonVersion=11` 使下次扫描重读各格式。
- 整理侧对曲名补入的嘉宾：模型试填与核对按原标签署名或补全署名比较，两者之一相同即无改动；模型确实修正曲目艺人时，写入值补上模型值中缺少的曲名嘉宾（`metadata.MissingFeaturedArtists`），拆分结果追加 ` feat. ` 连接。录音搜索、单曲与录音比对、插件反查和部分配对使用 `matchingTrackCredit`：从展示署名末尾去掉不在第一条原始艺人标签中的曲名嘉宾，外部署名中的同名嘉宾同样去掉后再比较。`verify_name` 的曲目艺人按原署名与外部比较，候选 `after` 保留本地曲名嘉宾。已知局限：多条独立艺人标签中后一条恰与曲名嘉宾同名时，匹配阶段也会把它当嘉宾去掉，展示不受影响。
  ID3 文本帧保留全部 NUL 值；TXXX 按编码解出描述与值，描述去空白转大写后交给通用标签入口。
- **署名角色表**：`metadata.Credit{Role,Name,Detail,Source}` 的 `detail/source` 随暂存 JSON 保存（空 source 等于 tag）。
  `MapCreditRole` 与 `MapInstrument` 的表版本为 `CreditRoleTableVersion=1`；匹配先去首尾空白、小写、压连续空白，再去结尾 ` by`，不做相似度匹配。
  作词/剧本归 lyricist，作曲归 composer，编曲/配器归 arranger，指挥归 conductor，制作人/监制归 producer；
  `词曲/songwriter/writer` 等一人双产出 lyricist 与 composer。混音、母带、录音、重混、DJ混音、编程归 producer，
  detail 分别为 `mix/mastering/recording/remix/dj_mix/programming`；剧本为 `libretto`，声乐/和声及乐器归 performer。
  乐器写法和别名只取 `metadata/credit_roles.go` 的小表，不搬外部大表、不展开方括号修饰。
- **署名来源**：Vorbis、M4A `com.apple.iTunes` freeform、ID3 TXXX 支持
  `COMPOSER/LYRICIST/WRITER/ARRANGER/CONDUCTOR/PRODUCER/MIXER/ENGINEER/REMIXER/MIXARTIST/DJMIXER/PERFORMER/PERFORMERS/SOLOIST/SOLOISTS/ENSEMBLE/ORCHESTRA/LIBRETTIST/LIBRETTO/VOCALS/VOCALIST/REMIXED BY/AUTHOR`；
  `ENSEMBLE/ORCHESTRA` 为 performer + orchestra，`LIBRETTO` 为 lyricist + libretto，`VOCALS/VOCALIST` 为 performer + vocals，`REMIXED BY` 为 producer + remix，`AUTHOR` 在键入口归为 lyricist；未知键忽略。
  ID3 `TCOM/TEXT/TPE3/TPE4` 分别为作曲/作词/指挥/重混；M4A `©wrt/©con/©prf` 分别为作曲/指挥/演奏；WAV RIFF INFO `IPRO/IWRI/IMUS/IENG` 分别为制作人/作词/作曲/录音工程。
  `PERSONNEL`（Vorbis/freeform/TXXX）每值逐行依次找制表符、两个空格、` - `，前段人名、后段工种/乐器去首尾空白且均非空才保留；工种先查角色表、再查乐器表，都不中归 performer + 原写法，不按逗号拆工种。
  `INVOLVEDPEOPLE`（Vorbis/freeform/TXXX）与 ID3 `TIPL/IPLS/TMCL` 保留 NUL 成对读取（工种/乐器在前、人名在后，落单尾值丢弃）。非 NUL 值逐行依次尝试：`名字(工种)` 取首个匹配并保持顺序；字面串 `0x00` 分隔且段数为偶数；分号分段且每段含冒号（首个冒号前工种、后人名）；分号分段且段数为偶数（工种、人名成对）。不展开方括号语义。
  TIPL/IPLS/INVOLVEDPEOPLE 走角色表，TMCL 走乐器表；未知前者归 producer，未知后者归 performer，detail 保留原写法（≤256字节）。
  署名键原文照常记艺人证据，多角色取第一个；人员表的 tag_key 为 `<来源键>:<工种/乐器>`（保留 `TXXX:`/`----:` 前缀，≤128字节），歌词不写标签证据。
- **演奏括号**：`PERFORMER(S)/SOLOIST(S)` 先用 `metadata.SplitExplicitArtistValues` 按换行/NUL及⑥明确分隔符列表切段（与 `artist.go` 共用来源），再逐段解析末尾中英文圆括号，最后对拆出的名字执行完整姓名拆分。第1步按中英文圆括号 `()`/`（）` 的深度只切括号外的明确分隔符，括号内内容完整交给第2步按逗号、顿号、` & `、` and ` 拆乐器或角色；不使用占位符、不扩展多段括号语法，TMCL 的 NUL 成对规则保留，文本形态见上条。括号内按原乐器规则切段，
  先查乐器表，再查角色表；未知且只含拉丁字母、空格、连字符时保留为 performer 的原写法细分。
  任一段未知且含其他文字则整串保留为姓名（如 `测试艺人（测试别名）`）；成功拆出的人名再按共用姓名规则拆分。
- **歌词开头署名**：全部标签读完、歌词规范化后在 `finalizeTags` 读取最多前30行，不改变歌词原文或显示。
  每行去行首连续 LRC 方括号标签及首尾空白，空行/纯标签行跳过；其余须为1–16字符标签加中英文冒号和值。
  署名块开始前最多跳过一行媒体题头作为元信息：去标签及首尾空白后，行等于解析出的非空 `Title`，或以 `Title + 空白 + - + 空白` 开头（也接受 `–`、`—`，标题比较忽略大小写）；`Title` 为空不跳过，不使用文件名补位，已读到署名行后不再跳过题头，其它非署名行仍结束署名块。
  标签按 `/、&` 拆子标签，先整体查角色/乐器表，未命中再按连续中文段、拉丁段查表；至少一项命中才是署名行，首次非署名行结束整个块。
  所有命中项均产出；没有细分的角色 detail 为空，带细分的工种与乐器保留命中子标签原文（如“混音工程师”“Guitar”），不改成标签来源的规范键。
  名字按共用规则拆分。名字中恰有一个半角或全角冒号且两侧去空白均非空时，只取右侧成员；再去掉 `@` 起的团体/工作室后缀（去后为空则保留原文）。成员名命中扫描艺人占位词（`metadata.FieldAuthenticity`），或等于“无”“暂无”“N/A”“None”（英文忽略大小写）时丢弃。其余记为 `Source="lyrics"`；某角色已有 tag 署名时，该角色全部歌词署名丢弃。
  署名随生效的歌词走：外置 `.lrc` 生效时，scanner 在缓存之外的观察副本上调用 `parser.ApplyExternalLyrics`，删除从内嵌歌词抽出的 `Source="lyrics"` 署名，按同一规则从 `.lrc` 开头重新抽取；`InferredFields["title"]` 为真时视作空标题（见[歌词合同](./lyrics-contracts.md) §3a）。
  ④ 首次合入以全部 M/O/T 规则为版本 1 基线；从尚无解析缓存的 main 升级后首扫重新解析。艺人图/搜索投影版本为4/2，不改 textnorm.Version。
- `AudioObservation.Compilation bool` 经 scanner 原样传给 `SourceObservation.Compilation`（JSON `compilation,omitempty`）。
  Vorbis 的 `COMPILATION/ITUNESCOMPILATION`、ID3 的 `TCMP/TXXX:COMPILATION`、M4A 的 `----:COMPILATION` 按键优先级取首个非空值，去空白、小写后为
  `1/yes/true/compilation` 即为真；M4A `cpil` 为单字节非零整数时为真，0为假。
  组织器先检查下节的艺人分布条件。其余候选保留真实专辑艺人；否则发行艺人是合辑占位词或实际曲目的合辑标志严格过半时，决定 `artist="群星"`、清除专辑艺人决定，
  保留原 artist 候选，写 `source=compilation`、`rule_id=compilation_v1`、`confidence=high`、`action=auto_apply`。不改变 partition/分组。
- 年份取发行日期的年；本版缺年份时可从原始发行日期取年。曲目的两种日期分别保留原精度。流派的拆分与去重见[多流派合同](./genre-contracts.md)。
- CUE CATALOG 全零忽略。通过 UPC-A/EAN-13 校验的 12/13 位数字保留前导零进 `barcode`，其余进 `catalog_number`，来源 `cue_sheet`。严格多碟的 MCN 碟内一致、碟间有别时按票显示，平票留空；`per_disc_mcn_v1` 记确定，全部候选供识别。

### 旧编码、占位词和合辑推断

- MP3 没有 ID3v2 或 APE 标签时从末尾 128 字节读取 ID3v1 的曲名、艺人、专辑、年份、标准流派以及 v1.1 的曲号。标签来源记为 `mp3_id3v1`，播放使用原有 MP3 物理格式键。
- ID3v1 和 ID3v2 编码字节 0 的标题、艺人、专辑与专辑艺人按 Latin-1 读取。遇到连续高位字节或 C1 字节时，先检查西文读法。只要有 ASCII 字母，每段连续高位字节至多两个，且这些字节在 Windows-1252 中均为拉丁字母或标点，就保留扫描值。其余疑似旧编码的值依次尝试 GBK、Big5、Shift_JIS，只保留含汉字或假名、无替换字符或控制字符且能还原原字节的不同结果。
- 没有编码声明的文本块：WAV `LIST/INFO`、AIFF `NAME`/`AUTH`、DFF `DIIN` 的 `DITI`/`DIAR`。合法 UTF-8 原样读取；否则按 ID3 编码字节 0 处理，走上条的 Latin-1 读取和旧编码证据，由 `parser.setUndeclaredTextTag` 统一入口。原始标签记录 Latin-1 读出的值。WAV INFO 的署名先存在 INFO 观察里，Latin 标记按角色、标签键和出现次序定位（证据满额时会挤掉中间的项，不能用下标），补进主观察时换成新的出现次序；ID3 优先、INFO 补缺的规则不变。不能因为这类字节不是 UTF-8 让署名证据校验失败、导致整个文件解析失败。格式版本因此升为 `.wav`=3、`.aif`/`.aiff`=3、`.dff`=4。
- 扫描按同一发行候选内疑似字段的原字节求可无损往返的编码交集。唯一编码时按该编码重建标签值及署名，来源为 `legacy_encoding`。交集为空或含多个编码时标 `garbled`，保留原文、原字节和候选编码名，整理搜索跳过该字段。CUE 显式覆盖的字段使用 CUE 自己的来源。
- 艺人、专辑和曲名按整串识别 Unknown Artist、Unknown Album、Unknown、`<unknown>`、未知、未知歌手／艺人／艺术家／专辑、带编号的 Track、Audio Track 和音轨，接受大小写、全半角、空格和常用分隔符。占位可进入本地整理，Untitled 是普通标题。
- 每曲首位真实艺人按标签出现序号、键名取值。至少五人且无人过半时，唯一明确的 ALBUMARTIST 名单按下条分隔、折叠后与全部曲目主艺人相符，两项艺人均取 Various Artists，`album_artist_roster_v1` 写 high/auto_apply。同样的分布缺明确 ALBUMARTIST 时，发行艺人显示群星，专辑艺人取 Various Artists；占位与推断不投票，分母为整张曲数。
- 缺少明确专辑艺人而有普通目录艺人决定时，按出现序号、标签键取每首的首条曲目艺人原文；全部曲目均有真实且逐字一致的署名才与目录艺人核对。比较时折叠大小写与全半角，按 `& , ; / 、 ×`、换行、NUL 及独立的 feat.、ft.、featuring、with、x 切分，逐段折叠空白并按原次序比较。也接受将标签中的文件名非法字符（`/ \ : * ? " < > |`）统一替换为空格、下划线或删除后三者之一与目录艺人相同。
  目录艺人恰为两个非空的逗号分段时，也按“名 姓”与标签核对，例如目录 `Bush, Kate` 对标签 `Kate Bush`。
  核对成功时，发行艺人和专辑艺人均用标签原文，来源为 `artist_distribution`，规则为 `artist_distribution_v3`。目录印证时写 `high/auto_apply`，原因留空；仅依据艺人票数推断时写 `low/uncertain_apply` 和 `inferred_value`。实际建署名仍用保守拆分规则：目录 `A & B` 对标签 `A; B` 得到两人，对标签 `A & B` 得到一人；目录 `22 7` 对标签 `22/7` 得到一人 `22/7`。
- 共用歌词署名规则将 `parser.CommonVersion` 从 6 升至 7，重扫重新读取各格式标签。

### 古典作品与乐章（⑧，迁移 0039）

- `catalog/classical` 只依赖标准库；`ParseCatalogs` 返回 `CatalogEntry{System,Number,Partial,Start,Length}`，位置按 rune。内置 Op/Opus/作品、WoO、H/Hob、BWV、KV/K、D、RV、HWV；无数字不解析，串首不匹配，每体系只留首条，共享抹白数组。编号与左边界只认 ASCII 字母数字，避免吞中文“号”；卷号保留 `I:94` 形式。
- `AudioObservation` 与暂存 `SourceObservation` 新增 `Work/MovementName/MovementNumber`，JSON 为 `work/movement_name/movement_number,omitempty`。文本经 `BoundedText`，同级取首个非空值，读完全部标签后按优先级选取，不受文件内键顺序影响。

| 容器 | 作品 | 乐章名 | 乐章号 |
| --- | --- | --- | --- |
| Vorbis、通用扩展标签 | WORK | MOVEMENTNAME，其次非数字 MOVEMENT | MOVEMENTNUMBER，其次数字或 n/m 的 MOVEMENT |
| ID3 | TIT1，其次 TXXX:WORK | MVNM | MVIN（n/m 取 n） |
| M4A | ©wrk，其次 ----:WORK | ©mvn | ©mvi（16 位整数） |

- TXXX 与 `com.apple.iTunes` freeform 复用通用键入口；原生键优先。TIT1 只有同文件存在非空 MVNM/MVIN，或能解析出作品编号时才作作品，否则用 WORK 回退。MOVEMENTTOTAL、©mvc、分母不保存；非正数或超出 INTEGER 的乐章号不保存。
- `AssignWorks(OrganizedCandidate) map[string]WorkAssignment` 在 `ingest.PrepareCandidate`（事务外准备）中计算一次，按碟号、轨位排序；键为规范化相对路径。`WorkAssignment{Title,Catalog,Index,MovementNumber,MovementTitle,Source}` 交给 `persist_track.go` 中的 `plannedTrackRow` 填入曲目行，规划阶段不计算，不改变发行/曲目身份或 organizer。
- 有 WORK 总按标签写 `Source="tag"`，不受流派限制；乐章名缺失时只剥曲目标题开头的“作品名 + `: `、`：`、` - `、`, `、`，`”。其余连续无 WORK 段，仅扫描候选流派经 `GenreKey` 等于 `classical/classic/classique/klassik/clásica/clasica/classica/クラシック/클래식` 或精确等于“古典”“古典音乐”“古典乐”时调用 `SplitWorks`，来源为 `title`；人工修正流派不触发重算，Classical Crossover、Neo-Classical 不在名单。
- `SplitWorks` 返回 `WorkSplit{Work,Movement,Group}`。括号归一化只用于判定，切分取原文；保留空格闸门、调性/缩写/时间戳例外，补全角分隔符闸门及罗马、阿拉伯、“第N乐章”的反向定位。`Concerto: 1. Allegro / 2. Adagio` 由已确认的原文前导定位作品，不放宽公开 `Segments` 的闸门。单曲推断组不产出任何字段。
- 相邻作品名去首尾空白、小写相同且来源相同才可成组；标签乐章号都有值时须递增，相邻非空乐章名重复则断组，`promenade` 除外；无名不算同名。标题来源以 `SplitWorks.Group` 为准。只给至少两轨的组分配发行内从 1 递增的 Index；单轨标签仍保存作品供搜索。CUE 虚拟轨按 CUE TITLE 参与。重复规则按相邻语义，不采用参考伪码仅首曲更新 lastPart 的错误。
- Catalog 取 `ParseCatalogs(Title)` 第一项的原文片段并裁首尾空白。六列 `work_title/work_catalog/work_index/movement_number/movement_title/work_source` 重扫整体替换，无作品全部 NULL；两个标题非空且≤4096字节，编号非空且≤256字节，序号正数，来源 `tag|title`。作品名与来源同空同有，无作品名不得有其他作品列；违反 CHECK 走既有候选写入失败路径。
- down 先删 `work_title/work_catalog` 搜索值、恢复字段 CHECK，再删作品约束与六列。④尚未合入，不新增或提升解析/归组版本；⑥已提升的 `ProjectionVersion=2` 不再升，`textnorm.Version=1` 不变。读取形状见[REST合同](./catalog-rest-contracts.md)，搜索见[搜索合同](./search-contracts.md)，验证内容见[扫描验证](./library-scan-verification.md)。

### 标签里的外部标识（M7 B1，迁移 0059）

扫描把标签里可以拿去和外部数据源比对的标识读出来，逐轨保存在 `track_identifiers`；它们不参与归组，也不出现在现有接口里，
只供自动整理读取。决策依据：[ADR 0006](../../../docs/architecture/adr/0006-auto-curation-and-sources.md) 第 8 节。

| 种类 `kind` | 归一化后的键名 | 值 |
| --- | --- | --- |
| `mb_release` | `musicbrainzalbumid` | MBID |
| `mb_release_group` | `musicbrainzreleasegroupid` | MBID |
| `mb_recording` | `musicbrainztrackid`、`musicbrainzrecordingid`；ID3 的 `UFID` 帧且 owner 为 `http://musicbrainz.org` | MBID |
| `mb_track` | `musicbrainzreleasetrackid` | MBID |
| `mb_artist` | `musicbrainzartistid` | MBID，多值 |
| `mb_album_artist` | `musicbrainzalbumartistid` | MBID，多值 |
| `mb_work` | `musicbrainzworkid` | MBID，多值 |
| `mb_disc` | `musicbrainzdiscid` | disc ID |
| `acoustid` | `acoustidid` | UUID，多值 |
| `isrc` | `isrc`；ID3 的 `TSRC` 帧 | ISRC，多值 |

- **键名归一化只用于这张表**（`metadata.IdentifierKindForTag`）：去掉所有非字母数字字符并转小写后比对，所以 `MUSICBRAINZ_ALBUMID`、
  `MusicBrainz Album Id`、`Musicbrainz_Albumid` 等价。其余标签键的匹配规则不变。
- **“Track Id” 是录音 ID**：这是 MusicBrainz 标签的历史命名；曲目 ID 用带 “Release Track” 的键。
- 值的规则（`metadata.AppendIdentifierValues`）：MBID 与 AcoustID 在值里用 UUID 外形的正则提取全部匹配（兼容 NUL、`/`、`; ` 与重复出现），
  转小写、丢弃全 0，不校验版本位；ISRC 按 NUL、`/`、`;`、`,` 与空白切分，去连字符转大写，必须是 `^[A-Z]{2}[A-Z0-9]{3}[0-9]{7}$`；
  disc ID 去首尾空白后必须是 `^[A-Za-z0-9._-]{27}-$`。不合规则的值丢弃，不让文件解析失败。同一种类内去重并保持出现顺序，每条曲目每个种类至多 32 个。
- 不保存 AcoustID 指纹（`ACOUSTID_FINGERPRINT`）。
- Vorbis、APEv2、ID3 的 TXXX 描述与 iTunes `com.apple.iTunes` 自由格式名共用标签入口。ID3 的 `UFID` 只识别上述 owner。`ISRC`、`TSRC`、`TXXX:ISRC` 和 `----:ISRC` 均将首个非空原文写入文件浏览的 ISRC，同时把全部合法值按出现顺序加入标识集合。
- 链路：`AudioObservation.Identifiers` → `SourceObservation.Identifiers`（JSON `identifiers,omitempty`，随观察进入候选签名的元数据摘要；
  没有标识的观察摘要不变）→ 落库时与 `track_observations` 相同，按候选曲目集合写入差异，`ordinal` 是同一种类内的出现次序（从 0 起）。
- 多轨 CUE 的虚拟轨只带专辑级的种类（`mb_release`、`mb_release_group`、`mb_album_artist`、`mb_disc`）：父文件的录音、曲目、艺人、作品 ID、
  ISRC 与 AcoustID 属于整轨。CUE 轨自己的 ISRC 仍在 `tracks.cue_isrc`。
- 扫描反馈里“曲目有变化”的摘要不纳入标识。
- 这次改动把 `parser.CommonVersion` 升到 4：升级后的第一次扫描重新解析全部文件的标签并重写全部候选，曲目与发行的 ID 不变
  （见[增量扫描合同](./library-scan-incremental.md)）。

### 插件文件编号（迁移 0153）

扫描开始时读取所有已安装插件的 `file_ids`，按格式汇总、排序并去重。MP4 读取声明的原子名或 `----` 自由格式名，整数原子转为十进制文本；Vorbis 注释按键名忽略大小写匹配，ID3 按 TXXX 描述匹配。以清单中的键名保存，文本去首尾空白，空值或超过 256 字节的值丢弃。

每轨的 `AudioObservation.FileIDs` 经 `SourceObservation.FileIDs` 写入 `track_file_ids(track_id,key,value,ordinal)`。同一轨同一键的值去重，按原顺序保存，按候选删除消失或换位的行后插入新行。CUE 虚拟轨继承父音频的专辑编号。该表只供插件识别取证。

各格式的解析签名包含本格式声明键集合的摘要。安装、升级或卸载使集合变化时请求增量扫描；已有扫描在跑时，下一次定时扫描按新签名重读相关格式。已安装但停用的插件也计入集合，启停本身不引起重读。

### 跨格式文本键与优先级

`parser/tag_keys.go` 定义字段、原生键及有序同义键。Vorbis、APEv2、ID3 文本帧与 TXXX、iTunes 原子与自由格式、WAV INFO 复用这张表。标量按优先级取值，同档取第一个非空值。原始标签保留容器内的键名、顺序与多值。

| 字段 | 键与取值 |
| --- | --- |
| 厂牌 | `LABEL` 优先；其次 `PUBLISHER`、`TPUB`、`©pub`；最后 `ORGANIZATION`。 |
| 目录号、条码 | `CATALOGNUMBER` 优先于 `CATALOG/CATALOGNO`，`BARCODE` 优先于 `UPC/EAN`。重复键取首个非空值。 |
| 版本、来源、介质 | 版本按 `EDITION`、`VERSION/RELEASEVERSION`、`SUBTITLE/TIT3` 取值。来源读 `SOURCETYPE/SOURCE`。介质读 `MEDIATYPE/MEDIA_TYPE`、`MEDIA/TMED`、`IMED`。纯数字或 `n/m` 的 `MEDIA` 提供碟号及总数。 |
| 日期、年份 | 发行日期优先读 `DATE/©day`、`TDRC`、`TDRL`；兼容 `RELEASEDATE/RELEASED/TYER/YEAR/ICRD`。ID3v2.3 的 `TYER` 加有效 `TDAT`（日月）可还原完整日期。原始日期按 `ORIGINALDATE → TDOR → ORIGINALYEAR → TORY → ORIGINALRELEASEDATE` 取值。 |
| 地区、状态、语言、文字 | 地区读 `RELEASECOUNTRY`、MusicBrainz Album Release Country、`ICNT`；状态读 `RELEASESTATUS`、MusicBrainz Album Status（含下划线拼法）。取值为 `bootleg` 时标记盗版，显式 `BOOTLEG` 优先。语言读 `LANGUAGE/TLAN/ILNG`，文字读 `SCRIPT`。 |
| 介质标题 | `DISCSUBTITLE` 与 `TSST` 提供单曲观察，按碟取名见[归组合同](./library-scan-grouping.md)。 |

WAV INFO 的 `IGNR/ICRD/ITRK/IMED` 分别补流派、日期、轨号与介质；嵌入 ID3 有同一字段或署名角色时优先取 ID3。MP4 数字流派 `gnre` 按从 1 起的编号解码，文本流派优先。`trkn/disk` 的总数为零时，继续读取 `TRACKTOTAL/DISCTOTAL` 等总数键。

### 文件标签快照

`tracks.scan_tags` 随候选事务整体替换。物理轨保存文件事实，CUE 虚拟轨携带父文件快照。展示歌词、年份、播放参数沿用各自现有字段。文件名回退只清理开头编号和格式字，“01 甲 - 乙 [FLAC]”的标题为“甲 - 乙”，缺少艺人标签时使用未知艺人。

| 快照字段 | 读取规则 |
| --- | --- |
| track_total、disc_total | 读取编号分母和总数键，非零总碟数至少为最终碟号。与曲号、碟号一样只接受 32 位整数，超出的按没有写（`parser.tagInt`）。解析缓存里存着超范围值的文件按未命中重新解析，不升 `CommonVersion`。 |
| release_date、original_release_date、recording_date、recording_start_date、recording_end_date | 保留文件提供的年、月、日精度。 |
| single、live、bootleg、ep、soundtrack、primary_version | 缺键与显式假分别保存。 |
| track_gain、album_gain、track_peak、album_peak | 保留有效有限浮点数，包括零。 |
| synced_lyrics | 时间戳开头的非空行严格超过四分之三时保存。原生 SYLT 按编码和时间单位转换。 |
| comments | 按出现顺序保留键、正文及同名多值。 |
| podcast、audiobook | 按存在性标记或原始首个 TCON 的 Podcast、Literature 识别。整理分页与程序队列的取项和计数通过 `curation_eligible_releases` 排除含已标记现存曲目的发行。 |

## 专辑类型标签

`RELEASETYPE`、`RELEASE_TYPE`、`MUSICBRAINZ ALBUM TYPE`、`MUSICBRAINZ_ALBUMTYPE` 提供发行类型。ID3 的 TXXX 描述与 iTunes 自由格式标签名按大写匹配，多值逐项读取。单个值按分号、逗号、斜线拆分，保留完整的 `Mixtape/Street`。扫描器将词项交给 catalog 词表，不分大小写，丢弃未知词，主类型冲突时保留首项。标签 `Album/Live;bootleg` 得到 `["Album","Live"]`。原有 bootleg 标记按原标签整值判断。

物理文件及 CUE 虚拟轨均携带规范化列表。发行内各曲目的完整列表按 `edition` 相同的多数决处理，平票时扫描值为空并记录不确定决定。共用解析版本见[增量扫描合同](./library-scan-incremental.md)。
