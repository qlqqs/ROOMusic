# 技术设计：新样本匹配误判三类修复

需求见同目录 `prd.md`，调研见 `research/`。行号相对 `backend/`，以 main `0c237112` 为准。

## R1 逐首证实时名字差异记软差异（A、B）

### 逐首证实
- 在 `comparison` 上新增判断 `trackIdentityProven(n)`，同时满足：
  - 方法是 `acoustid` 或 `isrc`；
  - `c.countEqual`；
  - `c.acoustidAgree == n` 或 `c.isrcAgree == n`（两个计数只统计有结果的曲目，`match_album.go:340-344,450-455`，必须等于曲数）；
  - 冲突里没有 `acoustid_mismatch`、`isrc_mismatch`、`isrc_recording_mismatch`。
- 外部发行组副类型含 Compilation、而本地不是合辑时不成立，防止曲表完全相同的合辑。

### 名字关联
- 标题：去掉开头的“名字: ”前缀（冒号前不超过一段署名长度）后再做 `relaxedName`；或者按 ` / ` 分段，每段相同、放宽后同名或 `crossScript`；或者复用 `selectedSubsetTitle`（`match_selected_subset.go:58-74`）的包含判断。三者任一成立即可。
- 艺人：按成员找共同成员。
  - 本地按 `creditCommas`（`artist_links.go:172-180`）加现有分隔符拆；外部逐个比 `r.Artists[i].Name`，用现有的规范化与 `relaxedName`。
  - 外部第一个 `JoinPhrase` 含 `;` 的署名及其之前的视为作曲家部分。共同成员只落在作曲家部分时不算。
  - 外部没有分号时，任一共同成员即可。

### 接入
- `classifyDifferences`（`match_differences.go`）：
  - `:168` 的 `strict && bothNamesDiffer` 门槛，在“逐首证实且标题、艺人都有关联”时放行；
  - `:178-188` 的 `title_mismatch`、`artist_mismatch`、`title_artist_mismatch` 分支，逐首证实且对应名字有关联时接受。
- 接受后照旧把冲突移进 `accepted`（`:198`）。`title_mismatch` 等不进 `editionDifference`，也不进地区版例外列表；有 `catalog_mismatch` 或 `barcode_mismatch` 时 `groupOnly` 让结果只认组。
- 点名入口：拒绝说明 `match_selected_rejection.go:111-116,204-207` 与后台一致；独立复核里单曲的同类判断 `model_verification.go:74-87` 同步。
- 规范 `curation-contracts.md:77`“同文字的两个不同标题仍算反证”补例外。

## R2 共用真实条码的多版选版（C）

- `compareRelease`（`match_album.go:117-130`）单独记 `catalogExact`（真实目录号精确命中），不被条码项覆盖。
- `compareAlbumEditions`（`match_album.go:518-543`）新增 `len(exact) > 1` 分支，依次收窄：
  1. 去掉 `groupOnly()` 的版本；
  2. 仍多于一个时，取 `catalogExact` 的唯一版；
  3. 仍多于一个时，在 exact 子集上调 `versionCandidates`，取唯一下标。
  - 收窄到唯一且非 `groupOnly` 才认版，否则维持现有合并认组。
- 不把目录号放进 `versionCandidates`：它的计数顺序决定 `ScanVersionTerms` 门槛（`match_differences.go:99`），而且另有两处调用。
- 同一收窄规则用在：
  - `summaryGroup`（`match_snapshot.go:349`）的 `unique_group` 提前认组条件；
  - `checkModelEditions`（`model_editions.go:125-127`）；
  - 换版复核 `edition_review.go:101-103`：条码查询歧义时继续试真实目录号，而不是立刻 `return nil`。
- 单一 exact 时的原有优先级不变（`match_differences_test.go:456-457`）。

## R3 介质按词识别（D，2026-11-29 审阅时扩大）

- 现状两份整串白名单：`metadata.MediaFamily`（`catalog/metadata/text.go:42-58`）和 `program.localMediaFamily`（`match_media.go:22-36`）。SHM-CD、Blu-spec CD2、UHQCD、HQCD、SACD Hybrid、SACD/CD Hybrid、12" Vinyl、Cassette 等常见写法归不出类，核对器判 `invalid_value`。
- 改为 `metadata.MediaFamily` 按词识别，`localMediaFamily` 调用它，不再维护第二份清单：去前置碟数后切词；含 sacd → sacd；blu-ray/bd → bluray；dvd → dvd；vinyl/lp/12"、10"、7" → vinyl；cassette/tape → cassette（新增族须与 fill_verify、match_media 的族值一致）；cd 词或以 cd 结尾的词（含 shm-cd、uhqcd、hqcd、hdcd、xrcd、mqa-cd、blu-spec cd、cd-r）及 k2hd → cd；web、web-dl、download、digital、digital media → web。
- 核对器沿用 `MediaFamily`，不另改 `fill_verify.go`。已存的 `invalid_value` 行靠 `FillVerifyVersion` 升版重新核对改判（见下节）。

## 版本与部署

- `MatchRuleVersion` 119 → 120（`curation/program/worker.go:19`）。升级后按规范重查未匹配和冲突的专辑（`curation-contracts.md:221`）。
- R3 让已存的 `invalid_value` 行在重新核对时改判，所以 `FillVerifyVersion` 3 → 4：重新核对不调用模型。
- 没有迁移。回滚用上一版镜像。
