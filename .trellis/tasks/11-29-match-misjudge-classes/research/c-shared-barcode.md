# C 同条码多版只认组：代码原因（2026-11-29 调研）

行号相对 `backend/`，基线 main `0c237112`。

- 条码查询先于目录号查询（`internal/curation/program/match_search.go:173-198`），条码有结果就不再查目录号。
- `compareRelease` 的 `exactEdition`（`match_album.go:125-130`）：目录号命中或真实条码命中都记 true。CUE 条码来源 `cue_sheet` 算 Real（`catalog/metadata/curation_authenticity.go:35-44`），所以共用条码的 CD 版和数字版都是 exact；目录号命中没有单独记录。
- `compareAlbumEditions` 选版（`match_album.go:518-543`）：只处理 `len(exact)==1` 与 `len(exact)==0 && len(versions)==1`。两个 exact 时都不进，落到 `matchedEditions`（`:571-596`）合并所有通过版的接受差异，于是数字版的 `media_format_mismatch` 进了结果，`groupMatch` 认组（`:668` 设 `MultipleEditions`）。
- `version_uncertain` 由视图 0112 计算：`multiple_editions OR accepted_differences && {barcode_mismatch,catalog_mismatch,media_format_mismatch}`。
- 证据里都有：介质 CD（`rip_log`，`curation_evidence.go:161-167,236-237,291,314`）；模型层目录号 FBAC-274 进 `e.CatalogNumber`（`:229-232,327`）。`versionCandidates`（`match_differences.go:66-116`）用 `LocalVersionClues().Medium` 能唯一选中 CD 版，但只在 `len(exact)==0` 时调用。
- 同类问题还在：
  - `summaryGroup`（`match_snapshot.go:349`）的 `unique_group` 提前认组条件；
  - `checkModelEditions`（`model_editions.go:125-127`）同组另一版 exact 时退回合并；
  - 换版复核 `edition_review.go:101-103` 条码歧义时直接 `return nil`，不再试目录号。

## 建议修法

- `comparison` 单独记目录号精确命中（如 `catalogExact`）。
- `len(exact)>1` 时依次收窄：去掉 `groupOnly()` 的 → 取目录号精确命中的唯一版 → 在 exact 子集上调 `versionCandidates` 取唯一。收窄到唯一且非 groupOnly 才认版，否则维持认组。
- `summaryGroup`、`checkModelEditions`、`edition_review` 用同一收窄规则。
- 不把目录号塞进 `versionCandidates`（会改 `ScanVersionTerms` 门槛，`:99`）。
- 测试缺口：`match_media_test.go:134-196` 只覆盖无 exact 路径。
