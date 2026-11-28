# 模型可修正字段对照（2026-11-28 调研）

路径相对 `backend/internal/`，除非以 `migrations/` 或 `frontend/` 开头。

## 现状

- 范围修正（整理链模型）可提发行 11/23 个显示字段、曲目 3/11 个。模型拿不到 JSON schema，唯一的字段清单是提示词 `app/fill_trial.go:28`。
- 管家自动修正工具另有一条路径（`stewardtools/correct.go:44-67`，允许清单 `catalog/fields.go:30-40`），能写 label、genre，写入 `release_unscoped_model_values`。

### 发行（`catalog/fieldresolve/fields.go:85-111`）

| 字段 | 模型可提 | 说明 |
|---|---|---|
| title | 是 | 模型名 `album` |
| album_artist、year | 是 | year 四位校验 `fill_verify.go:514-519` |
| release_date | 否 | 现在只从日期里取年份 `fill_verify.go:249-252` |
| genre、label | 否 | 不在 `fill_verify.go:51`、`correction_write.go:36`、CHECK `migrations/0116:3` |
| catalog_number、barcode、edition | 是 | 引文须含值 `fill_verify.go:566` |
| album_types | 是（单值） | `album_type` |
| album_title | 是 | 经 `group` |
| media_type、country | 是 | `medium`、`region` |
| source_type、status、packaging、language、script、release_group_title、first_release_date、media_formats、disc_ids、artwork | 否 | 多数来自外部或扫描 |

### 曲目（`fields.go:113-124`）

| 字段 | 模型可提 | 说明 |
|---|---|---|
| title、artist | 是 | `fill_verify.go:52` |
| role_credits | 仅拆分 | `fill_role_credits.go:35-73` |
| track_number、disc_number | 否 | 提示词明令不填（`fill_trial.go:28`） |
| isrc | 否 | 观察里有（`ingest/observation.go:98`） |
| duration_ms、recording_title、works、lyrics、artwork | 否 | |

## 本地文字能支撑的缺口

label、genre、release_date、isrc；language、source_type 待定。

## 加一个字段要改的位置

1. 提示词字段清单与括注规则：`app/fill_trial.go:28`。
2. 核对允许清单：`fill_verify.go:51-52`（`FillFieldNames` `:89` 跟随）。
3. 给模型的扫描值：`curation/fill_input.go:65-66` 的 `fillSeeds` 没有 label、genre、日期、album_type、region；缺扫描值时 `Different` 恒为 true（`fill_verify.go:346`），album_type、region 已有此问题。
4. 值规则 `verifyFillField`：引文含值开关 `:565-568`；标签名映射 `:572-575`；真实标签替换护栏 `:579-593`；拆分 `fillValues` `:181-193,225-227`。
5. 显示映射 `correctionDisplay`（`correction_write.go:32-40`）决定抑制主题、哈希（`:251-262`）与撤销（`correction_revert.go:113-127`）；值类型 `correctionIntent`（`:232-242`）只特判 year。
6. 存储名映射 `writeCorrectionValue`（`correction_write.go:264-275`）。
7. 新迁移：放宽 `curation_correction_values.field` CHECK（`0116:2-4`）；重定义 `catalog_layer_values` 模型分支（`0123:88-101`，名映射 `:89-90`、编码 `:92-93`）；`catalog_refresh_attention` 的发行字段清单与映射（`0125:40-43,60`）。
8. 修正列表接口 `curation/correction_api.go:15-21`。
9. 前端 `CORRECTION_FIELDS`（`frontend/src/features/curation/api/decoders.ts:265`，未知字段会让整页解码失败）、`modelCorrectionFieldLabels`（`curation-text.ts:406-426`）。
10. 测试，如 `app/corrections_api_integration_test.go`。

## 需要特殊核对的字段

- genre：列表。扫描用 `"; "` 连接；需要像 album_type 那样一值一行再在视图合并，或像角色署名那样的拆分机制；`correctionIntent` 与视图要列表编码；两条通过的行合并还是判 `duplicate_field`（`fill_verify.go:394-396`）。
- release_date：日期格式与精度校验（已有 `fill_date` `:86`），Date 编码，与 year 的关系。
- label：纯文本，但真实标签护栏适用；`fillValues` 的连字符、括注拆分可能误切 “Sony Music - Japan”，需在 `:566` 开关里加规则。
- isrc：标识符集合，需格式校验和曲目级列表。

## 顺带发现的不一致

- 前端 `correctionForMatchingOnly`（`curation-text.ts:434-437`）仍说 album_type、region、medium 只用于识别，0119/0123 之后它们已进显示。
- `correctionDisplay` 对这三个字段返回空，`correctionActive` 因此跳过取值层有效性检查（`correction_api.go:17`），层值失效时仍显示为生效；撤销时抑制的是 `correction_<field>` 而不是显示主题（`correction_revert.go:127`）。
- `fact_suggestions.go:30-40` 接受 label，但只存为模型例外，不写取值层。
