# 设计

## 1. 编号合并

**外部事实**：条目合并后，按旧编号查询返回 301，`Location` 指向同类条目的新编号并保留 `inc`、`fmt`，一次跳转到位。正文里嵌套的编号（发行里的发行组、录音、艺人）总是现用编号。搜索结果也是现用编号。

**规则一处**：在 `sources/musicbrainz` 里定义，外面不再比较编号。

- 客户端允许跳转一次，只限配置的 MusicBrainz 地址：同主机、同端口，路径在 `BaseURL` 之下。其余跳转照旧拒绝。
- 发行、录音、艺人：条目沿用**请求的编号**。正文编号与请求不同时：
  - 是合法 UUID：视为已合并，把条目编号改回请求的编号。缓存命中没有跳转信息，自建镜像可能自己跟随跳转，所以只看正文，不看是否经过跳转。
  - 不是合法 UUID：仍是坏响应（现有用例 `TestLookupReleaseIncompleteAndWrongEntity` 用 `"other"`，应继续通过）。
- 发行组：返回**现用编号**。调用方要拿它和发行里嵌套的组编号比。需要对照本地登记的调用方，用自己手里请求时的编号。
- 发行快照按请求的编号保存，数据库里 `external_links.external_id = external_snapshots.entity_id` 的关联保持成立。
- 适用入口：`Lookup`、`ReleaseByID`、`LookupRelease`（缓存、快照、联网三处）、`CachedRelease`、`RecordingByID`、`ArtistLinks`、`ReleaseLinks`、`ReferenceLinks`、`releaseGroupDetails`。

**删掉的比较**（合并后不会再成立，或会把合并误当坏响应）：

- `program/`：`match_search.go:145`、`match_lookup.go:371,463`、`match_isrc.go:30`、`match_snapshot.go:277`、`edition_review.go:83`、`model_recheck.go:58,69,81,107`、`match_selection.go` 的 `selectedDetailError`、`release_route.go:157,166`、`track_fields.go:149-160`、`snapshot_backfill.go:45`、`name_verification.go:240-247`、`fill_probe.go:97,109`、`model_matcher.go:200,219`。
- 其他：`app/curation_musicbrainz.go:38`、`app/steward_references.go:143` 的编号部分、`sources/musicbrainz/artist_links.go:26,47`、`release_group.go:41`。
- 逐处看清再删：比较的若是两件不同的事（例如曲目数是否读全），保留那一部分。
- 涉及发行组的地方改用返回的现用编号比较嵌套组：`match_search_groups.go` 的 `groupEditionsByShape`、`readGroupEdition`，`model_recheck.go` 的组分支，`name_verification.go` 的 `currentGroupTitle`。`groupTitleCandidate`、`RefreshMatchNames` 对照的是本地登记的组，用登记时的编号。

**已经对应好的发行**（`e.ExternalID == r.ID`）：

- 发行组和登记的不同：MusicBrainz 移动或合并了组，不算冲突。撤销标记（`suppressed`）照旧生效。
- 曲目对应的录音和这个位置的录音不同：
  - 登记的录音还在这张发行的其他位置：本地曲目换了位置，仍是冲突。
  - 登记的录音已不在这张发行里：MusicBrainz 换了录音，不算冲突，旧的曲目对应保留。

**是不是现有对应的组**：登记的是旧组号，候选带的是现用组号。两者不同时先读一次原对应（有发行读发行，只有组读组），取它现在的组再比；相同就按同组处理。只在出现分歧时多这一次请求，一次处理最多读一次。下面几处共用这一个判断：

- 全部重新查询：同组不写 `requery_disagrees`。
- 版次复核：组级对应换成组内的确切版本；版本存疑的发行对应认到同组另一版，算没有结论。
- 按条码、版本线索命中的版本（`exactEdition`）。

组级对应认到合并后的组号时照旧撤回重排，下一轮登记的就是现用编号。

## 2. 空介质

`hasReleaseTracks` 和 `completeDiscRelease` 改用 `completeReleaseTracks` 的规则：介质没有 `tracks` 时，只有声明曲数为 0 才算完整。声明了曲数却没给曲目、连声明都没有的，仍是坏响应。三处合成一个判断，光盘接口额外要求的位置、录音编号保留。

核对时空介质不参与碟数比较，沿用 `orderedMatchMedia` 对视频介质的处理；先确认它对“曲数为 0 的非视频介质”（下载卡）也成立，不成立就在同一处补上。

## 3. 声纹

- `decode_failed` 与 `too_short` 同样是文件内容决定的：文件没变就不再重算，返回 `FingerprintPermanent`，那首不参与抽样统计。`LoadFingerprintSource` 的缓存条件一起加上。
- 超时、源文件暂时读不到仍是 `FingerprintTransient`。前两次按原来的间隔重试；第三次把断点移到按名字查（`Step=name`、`Fingerprint=unavailable`），立即重新到期，不再落 `query_error`。
- 已有 `query_error` 里原因为 `fingerprint_failed` 的专辑，随规则升级重新排队。

## 4. 编号差异

在 `classifyDifferences` 判断，条件是**发行已经确定**：文件里唯一的 `mb_release` 就是这张，或者它就是现有对应。

- `group_tag_mismatch`、`artist_tag_mismatch`、`disc_tag_mismatch`、`recording_tag_mismatch`、`track_tag_mismatch` 归入可接受的差异。其余条件（曲数一致、文字下限、四首及以下要求全部时长吻合）沿用现有判断。
- 本地只有发行的一部分曲目时（`tag_id` 的子集），只放宽这五个编号差异，其他差异照旧是冲突。
- 录音或曲目编号指向同一发行的**另一个位置**：记 `position_conflict`，不可接受。
- 前端的差异文字已经和冲突共用一张表（`curation-text.ts`），不用改。

## 5. 已有对应与文件变化

`searchRelease` 的 `fixed` 分支分两种：

1. **不是程序的结论**（`requeryOwner` 为空：人工、管家、靠模型线索）：不核对，只登记新的文件与输入摘要，状态保持已匹配。登记摘要的语句和 `requeryLinkedRelease` 收尾那段共用一个函数。提交后返回 `errReleaseChanged`；登记过后条件已变，不会反复领取。
2. **程序的结论**：核对现有对应。
   - 仍装得下：照旧。
   - 装不下，且文件变了：排除本操作写的对应（`editionUpgradeEvidence`），按普通顺序重新识别。结果确定（已匹配且非 `Unverified`）就撤回旧对应并重新排队，下一轮按普通识别写入新对应。撤回并重排的写法与 `finishEditionUpgrade` 末尾相同，抽成一个函数共用；`lockEditionEvidence` 里“按归属核对”的条件改由调用方传入。
   - 装不下，也没有确定结果：保留旧对应，进冲突，与现在一样。

只对应到发行组的专辑走同一段代码。没有版本可以按编号核对，程序的结论先带着现有对应做一次普通识别，认到就用；只有候选被现有对应挡住时，才排除它再识别一次，结果确定才撤回重排。第二次识别从新的断点开始，第一次的结论存在断点里，中途来源出错后接着做第二次。

## 6. 占位写法

在 `catalog/metadata` 放一个判断：目录号或厂牌归一后等于 `none`、`[none]`、`n/a`、`[no label]`、`no label` 时视为没有。证据装载、写入 MusicBrainz 字段、匹配摘要、比较四处共用。`sources/musicbrainz` 目前不依赖 `catalog`；依赖门禁不允许时，把词表放在两边都能引用的叶子包。

条码装载时去掉不含数字的值，`setCurationBarcodes` 和候选条码两处共用一个入口。

## 7. 名字比较

- 比较键为空时，退到 `textnorm.MatchText` 后的原文；两边都为空才算无法比较。`sameText`、`artistNameKeys` 共用一个取键函数，放在 `textnorm`。
- `curation` 的 `normalizedName` 也用它（R31），艺人否定对因此能记下只有符号的名字。已有的否定对不受影响，名字能取到键时结果不变。`curation/` 里只改这一个函数，其余部分由“模型”任务在改。
- 放宽查询时，去掉格式词后艺人名为空就用原名。
- 收窄后没有结果时，把收窄前的那一页留作最后一页，发行组兜底照常判断。

## 8. 规则版本

`MatchRuleVersion` 升到 122。`recheckOnUpgrade` 会让未匹配、冲突、查询出错的专辑重新排队一次，和以往规则升级一样。R3 单独需要的补救也由它覆盖，不加迁移。

## 风险

- 删编号比较时，若某处的 `ID == ""` 分支代表“没找到”，不能一起删掉。
- `errReleaseChanged` 在条件不变时返回会让队列空转（合同第 4.2 节），第 5 节两条路径都必须先提交改变。
