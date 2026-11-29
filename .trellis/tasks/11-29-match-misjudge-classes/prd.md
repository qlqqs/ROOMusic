# 新样本匹配误判三类修复

来源：2026-11-29 18:00 前后导入的新样本，本机生产只读核对（生产版本 `local-97a44117`，规则 119）。调研见 `research/c-shared-barcode.md`、`research/ab-names.md`。

## Goal

声纹或 ISRC 已逐首证实、名字又有关联时，不因外部写法不同判冲突。本地有足够证据区分共用条码的版本时，认到具体版本。核对器不因介质词序错拒。

## 背景与证据

### A 古典作曲家署名（生产 3 张）
- Nelsons《Beethoven: Complete Symphonies》：外部 b0208cd1 标题 `Complete Symphonies`，艺人 `Beethoven; Andris Nelsons, Wiener Philharmoniker`，目录号 UCCG-40091（日版），本地 `483 7071`。结论 `conflict [title_artist_mismatch, catalog_mismatch]`。
- Egorov《Beethoven Piano Concerto No. 5 'Emperor' & Mozart Piano Concerto No. 20》：外部同名发行有三版（如 8af9d0c5），标题 `Beethoven: Piano Concerto no. 5 "Emperor" / Mozart: Piano Concerto no. 20`，艺人 `Beethoven, Mozart; Philharmonia Orchestra, Wolfgang Sawallisch, Youri Egorov`。本地目录号 `7243 4 83303 2 1`，外部是 `CDE 7 67764 2` 等。结论同上。
- Liszt《The Complete Music for Solo Piano, Vol 24 - Beethoven and Hummel Septets》：外部 `The Complete Music for Solo Piano, Volume 24: Beethoven and Hummel Septets`，结论 `conflict [title_artist_mismatch]`。
- Nelsons、Egorov 是 AcoustID 方法、声纹逐首吻合。Liszt 现行结果走目录号方法（`catalog_number`，规则 119，候选 507c43c7，模型补了目录号 CDA66761/2 后改走编号查询），不在“逐首证实”范围；2026-11-29 另一会话核实，交给后续“识别名字校验精简”任务。

### B 日文罗马字标题（生产 1 张）
- 米津玄师《MAD HEAD LOVE / POPPIN' APATHY - Single》（数字版）：外部 34007b31、3acf744d 标题 `MAD HEAD LOVE / ポッピンアパシー`，3 首 ISRC 全吻合，艺人一致。结论 `conflict [barcode_mismatch, title_mismatch]`。
- 对照：《LOSER / ナンバーナイン》写法相同，认到组；《Kyouiku - Education》整串跨文字，已认到组。

### A、B 的共同原因
- `classifyDifferences`（`backend/internal/curation/program/match_differences.go:166-188`）里，声纹或 ISRC 逐首吻合不能放宽任何名字差异，`corroborated`（`:162`）只用于时长与标签文字。规范 `curation-contracts.md:77`：“同文字的两个不同标题仍算反证”。
- 外部署名没有角色（`backend/internal/sources/sources.go:180`），“分号前是作曲家”只是 MusicBrainz 惯例。
- `crossScript`（`match_differences.go:19-51`）只比整串主要文字，不认一段相同、一段转写。

### C 共用真实条码的多版（生产 1 张）
- 《TVアニメ「クレバテス」シリーズ オリジナルサウンドトラック》3 碟 97 首：本地条码 4573697695614（CUE），介质 CD（抓轨日志），模型据文件夹名补了目录号 FBAC-274。外部同组两版共用这个条码：dff7b51b（CD×3，FBAC-274，JP）、2d019951（Digital Media×3，XW）。
- 结论：认到发行组 9ecc2ad3，`version_uncertain=true`、`multiple_editions=true`、接受差异 `media_format_mismatch`。
- 原因：两版都算精确版本，`compareAlbumEditions`（`match_album.go:518-543`）只处理零个或一个精确版本，介质与目录号线索没有用上；`summaryGroup`（`match_snapshot.go:349`）、`checkModelEditions`（`model_editions.go:125-127`）、换版复核 `edition_review.go:101-103` 有同样问题。
- 其余 17 张多版认组都分不出版本，应维持认组：如 Hounds of Love 两版条码、目录号都相同只差地区，Kyouiku 两版都是数字版。

### D SACD Hybrid（2026-11-29 18:10 新导入）
- 《Beethoven Sonatas (2006 RCA Living Stereo SACD Hybrid)》：模型给介质 `SACD Hybrid`（出处为文件夹名），核对器判 `invalid_value`，进“模型被拒”。
- `metadata.MediaFamily`（`backend/internal/catalog/metadata/text.go:42-58`）与 `match_media.go:29` 只认 `hybrid sacd`、`shm-sacd`。

## 决定（2026-11-29，选择框）

- 范围：三类都查并修（另加 D 小类）。
- 名字放宽：逐首证实且名字有关联。只记软差异，编号不同时只认到组。

## Requirements

- R1 逐首证实时的名字软差异（A、B）：
  - 逐首证实：方法为声纹或 ISRC，曲数相等，每首声纹或 ISRC 都吻合，没有录音反证；外部是合辑而本地不是时不成立。
  - 2026-11-29 部署后更正：声纹与 ISRC 查询按设计只抽样四首（`sampleFour`：首、三分点、末），生产上 Nelsons、Egorov 的吻合数只能到 4，原条件“吻合数等于曲数”永远不成立。改为：抽样的每一首都查到结果且全部吻合，抽样数等于 min(曲数, 4)；其余条件不变。由主代理按用户授权（“下来你自己做决定直到任务完成”）决定，比现有“声纹至少一首吻合即通过”更严。
  - 名字关联：
    - 标题：去掉开头的“名字: ”前缀后放宽同名，或按 ` / ` 分段后各段相同或跨文字，或放宽后一方包含另一方；
    - 艺人：至少有一位共同成员，且不能只和外部分号前的作曲家部分重合。
  - 两者都成立时，`title_mismatch`、`artist_mismatch`、`title_artist_mismatch` 记为已接受差异；有条码或目录号不同时只认到组，版本存疑。
  - 后台、点名、管家三个入口结论一致。
  - 名字查询方法的规则不变。
- R2 共用真实条码的多版选版（C）：
  - 多个版本都精确命中时，依次排除只认组的版本、取目录号精确命中的唯一版、在这些版本里按本地版本线索（介质等）取唯一版。
  - 收窄到唯一才认到具体版本，否则维持认组。
  - 摘要提前认组、模型选版复核、换版复核用同一规则。
- R3 介质按词识别（D）：核对器与识别共用一个按词识别的介质归类，覆盖 `SACD Hybrid`、`SACD/CD Hybrid`、`SHM-SACD`、`SHM-CD`、`Blu-spec CD2`、`UHQCD`、`HQCD`、`12" Vinyl`、`Cassette` 等常见写法（2026-11-29 用户追问后扩大，原只修 SACD 词序）。
- R4 版本与规范：
  - `MatchRuleVersion` 119 → 120，`FillVerifyVersion` 3 → 4；
  - `curation-contracts.md` 第 77 行补例外，识别选版与介质归一按实现改写。

## Acceptance Criteria

- AC1（R1）单元测试：
  - 按 Nelsons、Egorov、Liszt 三例的写法 → 不再冲突，差异含对应名字码；有编号差异的认到组，没有版本差异的认到具体版本；
  - 点名入口退到组级核对时沿用既有的宽松规则（8d193cae：有共同艺人即可，含作曲家），与后台“只和作曲家重合不放宽”不同，属既有契约，本任务不改；
  - MAD HEAD LOVE 写法 → 认到组；
  - 反例照旧冲突：
    - 少一首声纹吻合；
    - 有 `acoustid_mismatch`；
    - 艺人只和作曲家重合；
    - 标题无关联；
    - 外部合辑而本地非合辑；
    - 名字查询方法。
  - 点名入口与后台一致。
- AC2（R2）单元测试：
  - 共用真实条码的 CD 版与数字版，本地介质 CD → 认到 CD 版；
  - 本地目录号只命中一版 → 认到该版；
  - 两版条码、目录号、介质都相同 → 维持认组；
  - 单一精确版本的原有用例不变；
  - 换版复核在条码歧义时用目录号定版。
- AC3（R3）单元测试：上述写法各归到正确的族；`SACD Hybrid`、`SHM-CD` 的模型介质不再判 `invalid_value`；识别里本地介质归类与核对器一致。
- AC4：改动包整包单测、依赖门禁、`go build ./...` 通过；定向集成通过；接口样本录到规则 120。
- AC5（部署后，需授权）：生产上 Nelsons、Egorov、MAD HEAD LOVE 不再冲突（Liszt 除外，见背景）（有编号差异的认到组）；《クレバテス》认到 CD 版 dff7b51b、不再版本存疑；Beethoven Sonatas 的介质“模型被拒”清掉；其余多版认组的专辑不变。

## Out of Scope

- 本地显示标题是否带作曲家（父任务已定为产品取舍，不改）。
- 罗马字与假名的转写比对。
- Beethoven Sonatas 版本说明的 `value_not_in_quote`（拒得对）。
- 《クレバテス》这类多碟子目录里，上层文件夹名的目录号没被扫描读到（模型已补上，扫描系统只小修）。

## 规划决定记录

- 路线：人工选择。选择人：用户。结果：2026-11-29 在选择框里选“批准并实现”。依据：两个取舍（范围、名字放宽程度）都由用户定了，设计与执行计划齐全。部署需另行授权。
