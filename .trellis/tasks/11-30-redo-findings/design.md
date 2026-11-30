# 设计

## 分工与边界

两条独立分支并行，文件不重叠：

| 分支 | 内容 | 主要文件 |
|---|---|---|
| `redo-findings-concurrency` | R1 死锁、R5 合署顺序过期、R6 基线失败用例 | `curation/correction_scopes.go`、`curation/program/model_matcher.go` 及其调用的摘要函数 |
| `redo-findings-verify` | R2、R3、R4、R7 | `curation/fill_verify.go`、`curation/fill_role_credits.go`、`curation/correction_reverify.go` |

## R1 死锁

现状：`ProjectCorrectionScopes` 在同一事务里按 `items` 的原顺序逐目录 upsert，需要重算时先拿 `LockCatalogWrites`。`ClaimCorrections` 在一个可重复读事务里按 `claims` 顺序逐个领取，某个领取摘要过期时又在同一事务里调用 `ProjectCorrectionScopes`。两个事务都持有一部分行锁，再去等对方持有的行，就成环了。

要求：凡是一次锁多行 `curation_correction_scopes` 的事务，都按 `directory_key` 升序加锁。目录写锁与行锁的先后在所有路径上保持一致。可选做法是领取改成每个目录一个短事务，彻底消除多行加锁。实现方在报告里说明选了哪种、为什么。

## R5 合署顺序过期

`model_matcher.go:509` 比对保存前后的证据摘要。组对应写入后，`CanonicalTrackArtist` 把合署曲目的署名重排（例如 `Wiener Philharmoniker / Andris Nelsons` → `Andris Nelsons / Wiener Philharmoniker`），摘要因此变了，被当成过期。要求：摘要或比对以规范化后的署名为准，或者扣除本次写入自己引起的变化。真实变化（文件、人工、外部）仍要判过期。

## R2–R4 核对

- R2 在 `checkFillRoleCredits` 和普通字段核对前识别“没有修正”的答复：单段且等于引文的角色署名；value 与 quote 皆空。这类答复不进 checks 的拒绝或待核实路径，也不触发修复轮。
- R3 在 release_date 推导里加六位日期码：`(?:^|[^0-9])([0-9]{2})([0-9]{2})([0-9]{2})(?:[^0-9]|$)`，世纪取自同一发行的扫描年份或真实标签年份（后两位必须等于 YY），日期须合法。
- R4 `quote_not_found` 前尝试改锚：同一 `file_id` 的 CUE 路径各段和文件路径各段里，原文恰好出现在一段时，按那一段（CUE 段或路径段）重新走 `verifyFillField`。改锚只换定位，不放宽值的推导规则。
- R7 `FillVerifyVersion` 5 → 6，沿用现有的零模型重核。

## 回滚

无迁移。回滚即回到上一镜像 `local-6e1467c6`；版本 6 的结果在旧版本下按旧规则重核。
