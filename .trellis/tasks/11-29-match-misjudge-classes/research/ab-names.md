# A 古典署名、B 罗马字标题：规则位置（2026-11-29 调研，只读代码推导）

行号相对 `backend/internal/curation/program/`，基线 main `0c237112`。

## 共同卡点
- `compareRelease`：AcoustID 方法下标题、艺人严格比对都不成立就记 `title_artist_mismatch`（`match_album.go:108-112`）；`matchesSearchArtist` 只在 search、model 方法放宽（`:478-479`）。
- `classifyDifferences`（`match_differences.go`）三道关：`strict && bothNamesDiffer` 直接返回（`:168`）；`textOK` 为假返回（`:166-167`）；标题、艺人各自须“跨文字”或“放宽同名”（`:178-188`）。
- `corroborated`（`:162`）只用于 `duration_missing`、`tag_text_mismatch`，声纹或 ISRC 逐首吻合不能放宽名字差异。规范 `curation-contracts.md:77`：“同文字的两个不同标题仍算反证”。
- `acoustidAgree`、`isrcAgree` 只统计有结果的曲目（`match_album.go:340-344,450-455`），“逐首证实”须等于曲数。

## A
- Nelsons：标题 `beethovencomplete symphonies` 对 `complete symphonies`，`relaxedTitle`（`match_search.go:526-554`）不去作曲家前缀；艺人 `artistKey` 按 `[&、/;×]` 拆后按序拼接（`match.go:99,111-117`），外部 `Beethoven; Andris Nelsons, Wiener Philharmoniker` 拆成 `[beethoven, andris nelsons wiener philharmoniker]`。
- Egorov：标题 relaxedName 推导为真；艺人外部多作曲家，且 Yuri/Youri 拼法不同。
- 外部署名无角色（`sources/sources.go:180`、`musicbrainz/project.go:5-11`），“分号前是作曲家”只是 MusicBrainz 惯例。本地角色（`catalog/curation_artist_credits.go:41-66`）不进识别（规范 `curation-contracts.md:241`）。
- 可复用：`creditCommas`（`artist_links.go:172-180`）、`selectedSubsetTitle`（`match_selected_subset.go:58-74`，包含判断）、`selectedSubsetArtist`（`:78-98`，本地不拆逗号）。

## B
- MAD HEAD LOVE：3 首，`strict` 为真（`match_differences.go:15`），`:142-145` 记 `title_mismatch`。`crossScript` 只比整串主要文字（`:19-51`），外部 11 个拉丁字母多于 7 个片假名，判同文字；没有罗马字转换。艺人 `師`→`师` 字表统一后相等。
- Kyouiku 对 教育：整串跨文字，多半可接受（实际已认到组）。

## 建议修法
- 新条件“逐首身份已证实”：方法为 isrc 或 acoustid，`countEqual`，`acoustidAgree==n` 或 `isrcAgree==n`，无 `acoustid_mismatch`、`isrc_mismatch`。
- 成立时：标题去前缀后放宽或包含判断；艺人按成员找共同成员（本地按逗号等拆，外部按 `r.Artists[i].Name`）；共同成员不能只是作曲家（分号前）。
- 改 `match_differences.go:168`、`:178-188`；点名拒绝说明 `match_selected_rejection.go:111-116,204-207`；独立复核 `model_verification.go:74-87`；规范第 77 行；`MatchRuleVersion` 120。
- 接受后 `catalog_mismatch`、`barcode_mismatch` 让结果只认组；`title_mismatch` 不进地区版例外。
- 风险：曲表完全相同的合辑（可排除外部 Compilation 副类型而本地非合辑）、录音误合并、`Earth, Wind & Fire` 类逗号名（只在已证实时放行）。
