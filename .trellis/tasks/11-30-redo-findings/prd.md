# 全库重做暴露的六类问题

## 目标

2026-11-30 本机生产全库重做（部署 `local-6e1467c6` 后）暴露几类问题。按类修复，不针对单张专辑。MusicBrainz 对不上是常态，本任务不以匹配率为目标。

## 背景（生产只读核对）

- 后台整理死锁 9 次（`curation.model.failed`，SQLSTATE 40P01），程序自动重试成功，88 个目录全部完成。两条语句：`backend/internal/curation/correction_scopes.go:95` 范围投影逐目录 upsert，`:296` 领取在一个事务里逐个领取多个目录，领取事务内还会调用 `ProjectCorrectionScopes`。两边锁同一批行的顺序不同；投影事务持续约 40 秒。
- 待核实 10 个值、被拒 2 条，归类如下：
  - 一个人名的“拆分”：作曲 `张简君伟`，parts 只有一项、值与原文相同，`validRoleSplit`（`fill_role_credits.go:113`）要求至少两段，判成 `split_mismatch` 后标待核实。值根本没变。
  - 空值空引文：《Paragon》《雪中悍刀行》各 1 条角色字段，value 和 quote 都为空，修复后仍 `invalid_source`，进了“模型修正被拒”。里面没有任何可处理的内容。
  - 目录名六位日期码：`[060930]`、`[021122]`、`[261118]` → `release_date`，`unsupported_transformation`。`fillReleaseDate`（`fill_verify.go:92`）只认四位年份开头。三张标签年份都与日期码年份一致。
  - cue 文件名里的编号：编号写在 cue 表文件名里（`KICM-3038.cue`、`CPCA-10161.cue`）。模型一条引成 `{tag:"cue"}`，一条引成音频文件路径 `segment:1`，都没用 `cue_segment`，结果 `quote_not_found`。修复轮也没纠正。
  - 标签年份与目录年份不一致（22/7 三张）、Etso：标待核实正确，不改。
- 之前留下的两个问题（见 `.trellis/tasks/archive/2026-11/11-29-match-misjudge-classes/implement.md` 后续项、`temp/archive/2026-11-29/match-misjudge-classes/sampled-identity-test-report.md:57`）：
  - 合署曲目署名被艺人投影 `CanonicalTrackArtist` 重排后，管家保存组对应中途在 `backend/internal/curation/program/model_matcher.go:509` 摘要比对失败，返回 `item_stale`。
  - `TestPostgreSQLCurationModelPlanAfterClaimRefresh` 在基线 `4ec29e67` 即失败。

## 需求

- R1 死锁：范围投影与领取并发时不再死锁。所有一次锁多个 `curation_correction_scopes` 行的事务按同一顺序加锁，与目录写锁（`LockCatalogWrites`）的先后也一致；或者领取改成每个事务一个目录。行为不变。
- R2 去掉多余提醒：
  - 角色字段只有一段、与引文原文相同：当作没有修正，不写入、不标待核实、不进被拒。
  - 值和引文都为空的答复：当作没有修正，不进被拒列表、不进待核实。
- R3 六位日期码：目录段或文件路径段里独立的六位数字 `YYMMDD`（两侧不是数字），在日期合法、且同一发行已有年份证据（扫描年份或真实标签年份）与 `YY` 展开后的年份一致时，可推出 `release_date` `YYYY-MM-DD`。没有年份证据或不一致时，照旧标待核实。不推年份字段。
- R4 cue 文件名引文：引文在所述位置找不到时，如果原文正好出现在同一文件的 CUE 路径（或文件路径）的某一段且只出现在一段，就改按那一段核对。出现在多段或都不出现时照旧判定。核对仍要求值能从原文推出。
- R5 合署顺序 `item_stale`：组对应写入本身引起的署名规范化（`CanonicalTrackArtist` 重排）不让同一次保存判定过期。真实的外部变化仍判过期。
- R6 基线失败用例：查清 `TestPostgreSQLCurationModelPlanAfterClaimRefresh` 失败原因。代码有错修代码；用例的预期过时则按现行合同更新用例。
- R8 已不再生效的原因逐条标出：`GET /corrections` 每项增加 `inactive_reason`（生效时为 null），取 `reverted`（已撤销）、`manual`（有人工修改）、`local_changed`（目录原文摘要变了、所在专辑成员变了或目录已不在）、`superseded`（原文没变，目录有了更新的一轮，含那一轮未写值）。多条同时成立时按此顺序取第一条。界面按原因显示各自的图标提示，不再用一句话列四种可能。
- R7 `FillVerifyVersion` 升到 6，部署后已存结果按新规则重核，不调用模型。

## 验收

- AC1 并发投影与领取的集成用例稳定通过，无 40P01。
- AC2 单段角色署名、空值空引文的答复不产生写入、待核实或被拒；多段拆分照旧。
- AC3 `[060930]` + 年份 2006 → `2006-09-30` 通过；年份缺失或不一致 → 待核实；`[2006]`、七位或嵌在长数字里的不触发。
- AC4 引用 `{tag:"cue"}` 或错段的 cue 文件名编号能按 CUE 路径段通过；原文在多段出现时不改判。
- AC5 合署曲目保存组对应不再 `item_stale`；外部或文件真实变化仍过期。
- AC6 `TestPostgreSQLCurationModelPlanAfterClaimRefresh` 通过，并写明原因。
- AC8 四种原因各有用例；界面每条修正的提示只写它自己的原因。生产上 1035 条旧轮次修正大多显示“后来又修正了一轮”，6 条显示“有人工修改”。
- AC7 部署后生产：88 个范围升到 v6、零模型调用；《まぼろし》《エリア88》《ウマ娘 WINNING LIVE 37》的日期与编号通过；`张简君伟` 和两条空答复不再出现在待核实或被拒列表。

## 不做

- 不改模型提示词与输出格式（R4 在程序侧确定性处理）。
- 不压模型多轮之间的波动。
- 不以 MusicBrainz 匹配率为目标。

## 决策记录

- 路线：用户选择（2026-11-30 选择框勾选全部四类，并加入两个旧问题）。规则细节由主代理按“按类修、不臆造值、待核实优先于拒绝”的既定原则确定。
