# 本地元数据字段覆盖补全

## 目标

本地标签和文件信息是元数据的主体：用户 2026-11-28 说过，MusicBrainz 优先级低，重要的是自身元数据和文件信息。本任务按一类问题补全，不只修被点名的那一处，要做到三点：

- 凡是文件里有、页面能显示（或已存储）的字段，扫描都要读出来；
- 同一个字段在各种格式下按同一条先后规则取值；
- 凡是本地文字能支撑的显示字段，模型修正都能依据引文提出。

## 起因

- M4A 的 `©pub`，以及自定义标签 `PUBLISHER`、`ORGANIZATION`，没有读成厂牌，导致《White Light/White Heat (Deluxe Edition)》的厂牌为空。这一处已单独修复（367ceacc）。
- 模型可修正的发行字段里没有厂牌、流派（`backend/internal/curation/fill_verify.go:51`）。
- 用户原话："再看看还有没有漏掉的，之前的扫描器也看看还有没有漏掉的……要做通用的"。

## 调研

- 扫描器：`research/scanner-tags.md`，对照 MusicBrainz Picard 标签映射表，找到 A 类缺口 15 项、B 类 5 项、先后规则不一致 D 类 8 处。
- 模型：`research/model-fields.md`，发行字段模型可提 11/23 个，曲目 3/11 个。

## 需求

### S 扫描器（`backend/internal/library/parser`、`catalog/ingest`）

- **S1 补齐已有字段的未读键**（research A 全部）：
  - ID3：TPE4、TMED、TIT3、TDAT，以及 TXXX 的 MEDIA / MEDIATYPE / SUBTITLE / EDITION / VERSION / LABEL / PUBLISHER / ORGANIZATION / SOURCE / ARTISTS；
  - MP4：`----:` 的 MEDIA / SUBTITLE / EDITION / VERSION / SOURCE / ARTISTS / DISCSUBTITLE，以及 `gnre`；
  - WAV INFO：IGNR、ICRD、ITRK、IMED、IMUS、IENG、ICNT、ILNG；
  - 通用：RELEASESTATUS=bootleg 作为盗版标记；TSST / DISCSUBTITLE 读成介质标题（目录名推出的介质标题仍然保留，规则见设计）。
  - 原则：各格式能接受的键，与 `setAudioTag` 能接受的键集合一致。
- **S2 新增扫描层来源**（research B）：country、status、language、script、release_date、first_release_date。
  - 发行级取值走 `chooseValue` 多数决，各曲不一致时产生"拿不准"，与现有字段相同。
  - 显示规则不变：status、language、script 只存不显示（2026-11-28 已定）。
- **S3 统一先后规则**（research D）：
  - 同一字段在一个文件内只按键的优先级取值，不依赖出现顺序：显式字段名 > 同义名（例如 LABEL > PUBLISHER / TPUB / ©pub > ORGANIZATION），同级取第一个非空值；目录号改为先者为准。
  - 发行日期取 DATE / TDRC / TDRL；原始日期取 ORIGINALDATE / TDOR；两者不再互相顶替，年份与发行日期出自同一来源。
  - M4A 的总数为 0 视为没有；MEDIA 只有值是数字或"n/m"时才当碟号，否则当介质类型；TXXX:ISRC 和 `----:ISRC` 与 TSRC 一样写入 ISRC。
- **S4 生效方式**：`parser.CommonVersion` 加 1，使全部格式的解析缓存失效；下一次扫描重新解析，只读标签，不重算声纹。

### M 模型修正（`backend/internal/curation`、`app/fill_trial.go`、迁移、前端）

- **M1 新增可修正字段**：
  - 发行：label、genre、release_date；
  - 曲目：isrc。
  - 每个字段都要求引文出自本地文字（标签原文、版权行、目录名、CUE / NFO），并经核对器核对：
    - genre 一值一行，由视图合并成列表；
    - release_date 校验格式与精度，与年份不能矛盾；
    - label 不按连字符或括注拆分；
    - isrc 校验格式。
- **M2 给模型的扫描值补全**：`fill_input.go` 的 `fillSeeds` 加上 label、genre、日期、album_type、region 的现值，让"是否不同"的判断准确。
- **M3 修正已有不一致**：
  - album_type、region、medium 已经进入显示，但修正列表和撤销仍按"只用于识别"处理：`correctionDisplay` 返回空（`correction_write.go:32-40`）、生效判断跳过取值层（`correction_api.go:17`）、撤销抑制的主题不对（`correction_revert.go:127`）；
  - 前端文案 `correctionForMatchingOnly` 已过时。
- **M4 范围**：track_number、disc_number 仍不交给模型（提示词明令不填）；language、script、source_type 不交给模型，因为它们不是引文能直接给出的值。

## 验收标准

- [ ] 合成文件覆盖 research A 中每一个新键：各格式读到相同字段，原始标签照常保留。
- [ ] 同一文件同时带 LABEL 和 PUBLISHER（或 TPUB、©pub）时，各格式都取 LABEL；目录号先者为准；M4A 总数为 0 时取 `----:TRACKTOTAL`；文字型 MEDIA 不当碟号。
- [ ] 带 DATE 和 ORIGINALDATE 的文件：发行日期 = DATE，原始日期 = ORIGINALDATE，年份与发行日期一致。
- [ ] 扫描层出现 country、release_date、first_release_date 时显示在专辑页；各曲不一致时进入"拿不准"；status、language、script 入库但不显示。
- [ ] 升级后重新扫描：只重新解析标签。生产上《White Light/White Heat (Deluxe Edition)》显示厂牌 Polydor；其余 55 张专辑的变化逐项可以归因。
- [ ] 模型修正能提出 label、genre、release_date、isrc 并通过核对；引文不含值或格式错时被拒；genre 多值能合并显示。
- [ ] album_type、region、medium 的修正：生效状态与取值层一致，撤销后抑制的是显示用的那一项。
- [ ] 迁移往返通过，依赖门禁通过，改动包整包单测通过。

## 不做

- 没有对应字段的标签：grouping、copyright、asin、movementtotal。版权行仍可作为模型引文的来源。
- 新增显示字段或改变显示规则。
- 模型修正碟号、曲号、language、script、source_type。

## 规划结论

- 路线：人工选择。用户 2026-11-28 批准（“一起开始”），与“冲突收尾”“艺人手动别名与默认名称”一起实施、一起上线。
- 决定：厂牌、流派都加；扫描器按一类问题全部补齐（用户原话见“起因”）。
