# 设计：本地元数据字段覆盖补全

## S 扫描器

### 键表统一

- 在 `parser` 内建一张"字段 → 有序键表"（显式名在前、同义名在后），Vorbis/APE 的 `setAudioTag`、ID3 的帧与 TXXX、MP4 的 `\xa9` 原子与 `----:`、WAV INFO 都把原始键归一到这张表的规范键，再统一取值。
- 取值规则：按键表优先级，取最高优先级的第一个非空值；与文件中出现的顺序无关。目录号、厂牌、条码、版本说明都用这条规则（目录号原为后者覆盖）。
- 原始标签收集（`collectScanTag`、`RawAtoms`、原始标签视图）不变，所有键照常保留。

### 新键

按 research A 全表接入。ID3 帧过滤（`mp3.go:137`）与 TXXX 允许清单（`mp3.go:550-551`）、MP4 `----:` 开关（`m4a.go:670-681`）改为由键表派生，避免再出现“某格式少一个键”。WAV INFO 的 `mergeWAVInfo` 合并全部已映射字段。

### 日期

- 发行日期：DATE / TDRC / TDRL（ID3v2.3 用 TYER+TDAT 合成）。
- 原始日期：ORIGINALDATE / TDOR / ORIGINALYEAR / TORY。
- 年份取发行日期的年；没有发行日期时沿用现有年份键。修 `scan_tags.go:209` 的键序和 `:227-231` 的缺 `break`。

### 新的发行扫描值（S2）

- 观察结构加 Country、Status、Language、Script（ReleaseDate、OriginalReleaseDate 已有）。
- `organizer` 用 `chooseValue` 产生 `FieldDecision`（多数决、不一致为 `uncertain_apply`）。
- 存储：新迁移建 `release_scan_values(release_id, field, value jsonb, PRIMARY KEY(release_id, field))`，由 `ingest/persist` 与现有扫描列在同一事务写入；`catalog_layer_values` 扫描分支并入该表（字段名用统一名）。不往 `releases` 加列，后续新增扫描字段同样落这张表。
- 介质标题：标签 TSST/DISCSUBTITLE 在同碟各曲一致时作为介质标题；碟目录名推出的标题优先（目录结构比单曲标签更能代表实体碟），二者都无时为空。

### 生效

`CommonVersion` 9→10。下一次扫描全部重新解析标签；声纹、时长缓存不受影响（另有缓存键）。`fieldlayers.Version` 加 1 以重算取值表。

## M 模型修正

- 提示词 `app/fill_trial.go:28` 字段清单加 label、genre、release_date，曲目加 isrc；写明引文来源可为版权行、出版方标签、目录名、CUE/NFO。
- 核对：`fillAlbumFields`/`fillTrackFields` 加字段；`verifyFillField`：
  - label、release_date、isrc 引文须含值；label 不经 `fillValues` 的连字符/括注拆分。
  - release_date：`YYYY`、`YYYY-MM`、`YYYY-MM-DD`，与同一范围内 year 修正或扫描年份矛盾时拒绝。
  - isrc：`^[A-Z]{2}[A-Z0-9]{3}\d{7}$`（去连字符后）。
  - genre：一值一行，同字段多行不判 `duplicate_field`，视图按 `sequence` 合并成去重列表。
- 写入：`correctionDisplay` 覆盖全部显示字段（含 album_type→album_types、region→country、medium→media_type）；`correctionIntent` 支持 list（genre）与 date；新迁移放宽 `curation_correction_values.field` CHECK，重定义 `catalog_layer_values` 模型分支（genre 列表合并、release_date 日期编码、isrc 曲目列表），`catalog_refresh_attention` 的字段清单同步。
- 修正列表接口（`correction_api.go:15-21`）与撤销（`correction_revert.go:113-127`）按显示字段处理三个旧字段。
- 前端 `CORRECTION_FIELDS`、`modelCorrectionFieldLabels` 加新字段；删去过时的 `correctionForMatchingOnly` 说法。

## 兼容与回滚

- 迁移只新增表、放宽 CHECK、重定义视图与函数；down 恢复原定义。回滚后 `release_scan_values` 数据弃用，解析缓存版本回落会再触发一次重新解析。
- 重新扫描可能让部分专辑出现新的"拿不准"（各曲发行日期、地区不一致），这是规则使然，上线核对时逐项归因。
