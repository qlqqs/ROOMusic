# 介质按家族比对、数字版参与选版、介质显示正式名称

## 目标

- 本地标了介质的专辑，在同组多版都通过时，能借介质选到确切版本。web 副本尤其如此：现在 web 永远选不中版本。
- 界面上的介质用正式名称，不再显示扫描内部的小写值。

## 背景与已确认的事实

- **扫描已能识别介质：**
  - 目录名里的 `WEB`、`WEB-DL`、`webdl`、`download`、`digital` 归一成 `web`；`CD` / `compact disc` 归一成 `cd`；`VINYL` / `LP` 归一成 `vinyl`；`SACD` 归一成 `sacd`（`backend/internal/catalog/ingest/folder_metadata.go:147`、`:274`）；
  - 归一后的值同时写入来源类型和介质类型（`folder_metadata.go:140`、`:161`）；
  - 标签 `SOURCE`/`SOURCETYPE`、`MEDIA`/`MEDIATYPE` 读入的是原文（`backend/internal/library/parser/tags.go:112`）。
- **冲突判断只看 CD：** 本地是 CD 而外部没有任何格式名含 CD 的介质时，记 `media_format_mismatch`（`backend/internal/curation/program/match_album.go:165`）。web、vinyl、sacd 不产生冲突。
- **选版时逐字比对，缺口在这里：** `localVersionMatches` 用 `sameText(e.MediaType, m.Format)`（`backend/internal/curation/program/match_differences.go:81`）。
  - 本地 `web` 对不上 MusicBrainz 的 `Digital Media`；
  - 本地 `vinyl` 对不上 `12" Vinyl`，本地 `cd` 对不上 `Enhanced CD`。
  - 结果是本地标了这几种介质时，即使版本词指向某一版，也选不中，只能停在发行组。
  - 调用处：`match_album.go:478`（详情核对后多版通过）、`match_snapshot.go:269`（摘要直接认组前的判断）、`model_editions.go:104`、`:119`（模型线索换版，只读保留）。
- **显示原样输出：** 侧栏“此版本”（`frontend/src/features/catalog/format.ts:103`）、版本切换标签（`frontend/src/features/catalog/components/version-nav.tsx:33`）、对比版本（`frontend/src/features/catalog/comparison.ts:78`）。web 副本的来源类型和介质类型同为 `web`，侧栏显示两行一样的值。
- **版本说明已在侧栏“此版本”里显示：** 来源有本地标签或目录名、修正层抄出的版本词，以及认到确切版本、本地没写时 MusicBrainz 的版本说明（`backend/internal/curation/program/enrich.go:89`）。本任务不改它。
- **修正层的介质值不参与识别：** 修正层抄出的 `WEB`、`Web`、`WEB-DL` 只存在 `curation_correction_values`，进入识别的只有目录号和条码（`backend/internal/catalog/curation_evidence.go:320`）。扫描已从同一目录名拿到 `web`。
- **ADR 0010 第 7 节**写着“版本线索暂不用于选版”。本任务让介质先参与选版，ADR 要相应注明。

## 需求

- **R1 介质家族：** 本地介质与外部介质格式按家族比对，冲突判断和选版共用一张对照表。
  - 本地值不区分大小写归一：扫描值，以及 `Digital Media`、`Digital`、`WEB`、`WEB-DL` 等标签原文；
  - 家族：数字（外部 `Digital Media`）；CD（格式名含 CD，SACD 系除外）；黑胶（格式名含 Vinyl）；SACD（`SACD`、`Hybrid SACD`、`SHM-SACD` 等）；
  - 不在表里的本地原文，仍按现在的文字比对。
- **R2 冲突不变：** 只有本地 CD 而外部没有 CD 介质时才记 `media_format_mismatch`，其余介质不产生冲突。
- **R3 数字版只缩小范围：** 同组多版通过、需要选版时：
  - 本地是数字：通过的版本里有数字版，就只在数字版里选，剩一版才认到确切版本，剩几版留在组级；一个数字版都没有，就忽略介质这一条，按其余版本线索选；
  - 本地是 CD、黑胶或 SACD：保持“所有给出的条件同时指向一版”的严格做法，只是比对改按家族。
- **R4 规则版本 113：** 升级后重查已认到组或版本存疑的匹配（沿用 P2 的升级重查）。确切版本的对应不受影响。
- **R5 显示名称：** 侧栏、版本切换标签和对比版本用 MusicBrainz 写法显示家族值：
  - 数字显示 `Digital Media`，CD 显示 `CD`，黑胶显示 `Vinyl`，SACD 显示 `SACD`；
  - 不在表里的原文原样显示。
- **R6 合并重复：**
  - 侧栏：来源类型与介质类型显示名相同时，只列一行“介质”；不同时分两行；
  - 对比版本：每个版本两者都相同时，只列一行“介质”。


## 验收标准

| 编号 | 标准 | 对应需求 |
|---|---|---|
| A1 | 合成样本：本地 web，同组两版通过，一版是 `Digital Media`、一版是 CD，认到 `Digital Media` 那一版（发行级） | R1、R3 |
| A2 | 合成样本：本地 web，同组两版都是 `Digital Media`，停在组级 | R3 |
| A3 | 合成样本：本地 web，同组只有 CD 版且版本词指向其中一版，按版本词认到那一版 | R3 |
| A4 | 合成样本：本地 vinyl，外部 `12" Vinyl` 与 CD 各一版，认到黑胶版；本地 cd，外部 `Enhanced CD` 与 `Digital Media` 各一版，认到 Enhanced CD 版 | R1、R3 |
| A5 | 本地 web 而外部只有 CD 版时，不记 `media_format_mismatch`；本地 CD 而外部只有数字版时，仍记 | R2 |
| A6 | 规则升级到 113 后，组级匹配会重查；发行级匹配的外部编号不变 | R4 |
| A7 | 前端：侧栏、版本标签、对比版本把 `web` 显示为 `Digital Media`，`cd`/`vinyl`/`sacd` 显示为 `CD`/`Vinyl`/`SACD`，其他原文原样显示 | R5 |
| A8 | 前端：web 副本的侧栏只有一行“介质 Digital Media”；来源 vinyl、介质 web 时分两行 | R6 |
| A9 | 生产验收：上线后核对组级匹配中 web 副本的选版结果，错连为 0 | R3、R4 |

实测（2026-11-28）：A1–A6 由合成用例覆盖并通过；A7、A8 由前端用例覆盖并通过；A9 已达成：Travis 一张由组级换成唯一的数字版，错连为 0。详见 `research/acceptance-2026-11-28.md`。

## 不在范围内

- 扫描怎么识别介质：不改，扫描系统只做小修。
- 修正层抄出的介质值参与识别：不做，扫描已经从同一出处拿到了。
- 地区、版本词等其他版本线索的选版规则：不动。
- 治理页、管家里出现的介质原文：不改显示。
- 显示网易云、QQ 音乐等平台名：不做，扫描现在不保存平台名。
- 单独的地区字段（MusicBrainz 的国家代码）：不做，按用户的说法显示“专辑版本”，地区写在版本说明里时随之显示。
- 页头概况、版本切换标签、专辑列表卡片：不加版本说明，避免与侧栏“此版本”重复。

## 决定

| 日期 | 决定 | 谁定 |
|---|---|---|
| 2026-11-28 | 按家族比对，web 永远不算冲突，只在选版时缩小范围；一个数字版都没有时忽略介质这一条 | 用户同意主代理的建议（“可以”） |
| 2026-11-28 | web 显示为 `Digital Media`；CD、黑胶、SACD 配套用 MusicBrainz 写法 `CD`、`Vinyl`、`SACD` | 用户选择 |
| 2026-11-28 | 来源类型与介质类型相同时合并成一行“介质” | 用户选择 |
| 2026-11-28 | 显示“专辑版本”而不是单独的地区；版本说明只留在侧栏“此版本”，页头与版本切换标签不加（先选了页头加标签，随后改为不加：与侧栏重复） | 用户选择 |

## 规划决定记录

- 路线：人工选择。选择人：用户。2026-11-28 用户批准最终规划摘要（“批准”），范围为 A1–A9；依据是用户逐项选定显示名、合并方式和显示位置。
