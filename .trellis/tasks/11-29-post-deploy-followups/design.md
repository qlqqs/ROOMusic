# 技术设计：部署验收后续修复

需求见同目录 `prd.md`。行号以 main `ed1e8218` 为准。

## R1 格式错误自动重试

### 判定

- 新函数 `curation.fillFormatError(reason string) bool`，覆盖解码阶段的五个原因码：`invalid_source`、`invalid_split`、`invalid_target_or_field`、`unknown_source_file`、`unknown_source_directory`。
- `CheckFillFields`（`fill_verify.go`）一开头就处理解码错误：`p.Source.DecodeError != ""`（约 360 行）。改为：
  - 这五个原因码记 `Reason=<码>`、`Accepted=true`、`Different=false`；
  - 做法和 `album_type_unknown` 相同：不写修正，`0128` 的 `rejected` CTE 读不到它，不需要迁移改关注项函数。
- 约 365 行的 `!p.Source.Valid()` 在解码已校验过之后才会命中，同样按格式错误处理。

### 重试

- 迁移 0136 给 `curation_correction_scopes` 加 `format_retried boolean NOT NULL DEFAULT false`，带 down。
- `storeCheckedCorrection`（`correction_write.go`，即 `CompleteCorrection` 与 `ReverifyCorrections` 共用的写入主体）在写完结果之后：
  - 结果里有格式错误行、且 `format_retried=false` 时，在同一事务里置 `redo_requested_at=now(), format_retried=true`。重做沿用现有机制：保留已通过的值，重做完成时按值和出处比较。
  - 结果里有格式错误行、且 `format_retried=true` 时，不再请求，格式错误行静默丢弃。
- `ProjectCorrectionScopes` 因来源摘要变化重置范围时，`format_retried=false`。
- 重做完成写入的 UPDATE（`correction_write.go:255`）把 `redo_requested_at` 清空，`format_retried` 保持 true。
- 选取条件 `correctionNeedsVerify`（`correction_reverify.go:17`）排除 `redo_requested_at` 非空的范围，所以重试和重新核对不会互相抢同一行。

### 已存的 3 个范围

- `FillVerifyVersion` 2 → 3。
- `ReverifyCorrections` 用已存结果重新核对时，已存的无效出处（`{"quote":""}`）会按 `correction_reverify.go` 现有逻辑把 `DecodeError` 设为原因码，于是走到上面的重试分支，请求一次重做。重新核对本身不调用模型，真正的模型调用由重做队列发起。

## R2 编号命中时少数 ISRC 不符

- 位置：`match_album.go:314-323` 的逐曲核对。
- 方法是 `barcode`、`catalog_number` 时：
  - `compareISRCs` 判出 `mismatch` 的曲目，同时满足曲名吻合（沿用这段代码已有的放宽曲名判断）和时长在严格线内（同一循环里已有的 `strictMatch`），就记一个软差异：本曲不调 `c.conflict("isrc_mismatch")`，在 `c.accepted` 里加 `isrc_mismatch`（去重）。
  - 任一首 ISRC 不符的曲目曲名或严格时长对不上，照旧记冲突。
- `isrc_mismatch` 不进 `editionDifference`（`match_differences.go:117`），也不进 0112 视图的版本存疑数组，所以认到具体版本、不算版本存疑。
  - `groupOnly` 的地区版例外列表（`match_differences.go:121-124`）要加上 `isrc_mismatch`，否则“条码不同 + ISRC 软差异”的地区版会退成只认组。
- 点名入口：
  - `match_selected_subset.go:29` 的 `selectedGroupDifference` 已经放行 `isrc_mismatch`；
  - `match_selected_rejection.go:217,278` 的拒绝说明要和后台一致，用 `match_selected_parity_test.go` 验证。
- `MatchRuleVersion` 118 → 119（`program/worker.go:19`）；在 `curation-contracts.md` 第 79 行补一句：编号精确命中时，ISRC 不符但曲名与严格时长吻合的曲目记作软差异。

## R3 逐碟 MCN 放宽

- `hasPerDiscMCN`（`catalog/ingest/multidisc_metadata.go:83`）按碟汇总：
  - 一张碟所有曲目都没有条码（规范化后为空）时，跳过该碟；
  - 一张碟内有空有值，或任一值不来自 `cue_sheet`、或为推断值，返回 false；
  - 有编号的碟每碟内一致，合计至少两个不同值才成立。
- 共用值本来就接受，不改。值按现有投票，平票仍为空；候选总是保存，全部交给识别。
- `GroupingVersion` 12 → 13。

## 测试位置

- R1：
  - `curation/fill_verify_test.go`：五个原因码；
  - 集成用例照 `app/curation_correction_reverify_integration_test.go` 和 `app/curation_correction_redo_integration_test.go` 的写法：完成即请求重做、重做后不再请求、版本 3 升级后请求重做且模型零调用；
  - 迁移 0136 往返。
- R2：
  - `program/match_selected_parity_test.go` 加条码命中加 ISRC 软差异的用例；
  - `program/match_isrc_test.go` 或 `match_rules_test.go` 加正反例（时长超线、名字查询方法）。
- R3：`catalog/ingest/multidisc_metadata_test.go`。

## 部署

- 升级会再触发一次全库增量重扫（归组版本 13），以及未匹配和冲突专辑的重查（规则 119）。
- 已存的格式错误范围会请求重做，各调用一次模型（目前 3 张）。
