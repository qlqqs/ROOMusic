# A0 并行合同（三条工作流共用）

A0 分三条并行工作流，在集成分支 `task/field-provenance` 上合并：

- **S1 分层存储**：迁移 0120，加上所有写入与撤销路径。
- **S2 `fieldresolve` 纯包**：不连库。
- **S3 MusicBrainz 全量字段与原始快照**：迁移 0121。

三方只通过本文件约定的名字和格式对接。谁要改这些约定，先在报告里提出，由主代理统一改。

## 1. 统一字段名（字段表的键）

值的种类见第 2 节。

### 发行字段

| 字段 | 种类 | 说明 |
|---|---|---|
| `title` | text | 完整原名 |
| `album_title` | text | 显示名：人工 > 模型归组入口标题 > 程序剥后缀 |
| `album_artist` | text | |
| `year` | int | |
| `release_date` | date | |
| `genre` | list | |
| `label` | text | |
| `catalog_number` | text | |
| `barcode` | text | |
| `edition` | text | |
| `album_types` | list | |
| `media_type` | text | |
| `source_type` | text | |
| `country` | text | 地区 |
| `status` | text | |
| `packaging` | text | |
| `language` | text | |
| `script` | text | |
| `release_group_title` | text | |
| `first_release_date` | date | |
| `media_formats` | list | 每张碟一个，按碟序 |
| `disc_ids` | list | |
| `artwork` | artwork | |

### 曲目字段

| 字段 | 种类 |
|---|---|
| `title` | text |
| `artist` | text |
| `role_credits` | credits |
| `track_number` | text |
| `disc_number` | int |
| `duration_ms` | int |
| `lyrics` | text |
| `isrc` | list |
| `artwork` | artwork |
| `recording_title` | text |
| `works` | works |

### 各层原有的字段名

字段表要声明各层原有字段名与统一名的映射：

| 层 | 原有字段名 | 对应统一名 |
|---|---|---|
| 模型层 | `album` | `title` |
| 模型层 | `album_type` | `album_types` |
| 模型层 | `medium` | `media_type` |
| 模型层 | `region` | `country` |
| 人工层 | `album_type` | `album_types` |

模型层 `group` 和 `alias` 只供识别，不进显示字段，但值表照存。

## 2. 值的 JSON 编码（jsonb）

| 种类 | 编码 |
|---|---|
| text | JSON 字符串 |
| int | JSON 数字 |
| list | 字符串数组 |
| date | 字符串，格式为 `YYYY`、`YYYY-MM` 或 `YYYY-MM-DD` |
| credits | 数组 `[{"role":"composer","name":"…","mbid":"…可省"}]` |
| works | 数组 `[{"title":"…","mbid":"…","credits":[同上]}]` |
| artwork | 对象 `{"ref":"…"}`，由各层自己的封面表给出 |

- `role` 使用 MusicBrainz 关系类型名的小写形式，如 `composer`、`lyricist`、`arranger`、`performer`、`producer`。
- 人工“清空”是有效的人工值，编码为 JSON `null`。

## 3. 外部值表（S1 建，S3 将来写入）

- 迁移 0120 把 `release_auto_values` / `track_auto_values` 改名为 `release_external_values` / `track_external_values`。
- 主键为 `(release_id | track_id, field, source)`。`source` 取 `musicbrainz` 等外部来源名。
- 值存为 `value jsonb NOT NULL`，按第 2 节编码；原有的 text/year/list 三列迁成 jsonb 后删除。
- 保留以下列：`mode`、`operation_id`、`scan_basis`、`writer_level`。
- 新增 `snapshot_id uuid NULL`，指向外部原始快照。外键在集成时加，S1 只建列。
- 不再限定字段名，字段名由字段表校验。
- 只存外部值。模型第 1 级的行迁走，见 design.md 2.1 的“迁移”一条。

## 4. 外部原始快照表（S3 建）

迁移 0121 建 `external_snapshots`，列如下：

| 列 | 说明 |
|---|---|
| `id uuid` | 主键 |
| `source` | 外部来源名 |
| `entity_type` | `release` 或 `recording` 等 |
| `entity_id` | 外部 ID |
| `request` | 请求路径与 inc 参数 |
| `body jsonb` | 原始返回 |
| `fetched_at` | 取回时间 |

同一 `(source, entity_type, entity_id, request)` 只保留最新一份。

## 5. `fieldresolve` 接口（S2 定义，S1 与 S3 不依赖）

- 输入为同一发行或曲目的各层候选，每条包含 `{ReleaseID, TrackID, Field, Layer, Source, Value, Evidence, ScanBasis, OperationID, ValidContext}`。值、出处和扫描依据使用 `json.RawMessage`。当前扫描依据按第 1 节统一字段名提供。模型或外部候选的已存依据为 SQL NULL 或缺失时，按升级前的旧值跳过过期判断。已记录的依据须与当前扫描依据相符，其中 JSON `null` 表示明确观察到字段为空。
- 模型的 `valid_context` 包含 `scope_valid`（当前修正范围有效）、`withdrawn`（已撤回）和 `sequence`（修正记录的递增编号）。模型要求 `scope_valid=true` 且 `withdrawn=false`。范围修正按目录键、文件摘要和发行在 `release_ids` 中判定范围归属。同范围重跑沿用的值保留原写入操作编号。
- 模型的 `evidence` 使用原修正记录的 `sources` 数组。同一字段有多个有效模型候选时，优先取数组中含非空 `tag` 的引文，同级取 `sequence` 最大者。
- 输出行包含 `{Field, Layer, Source, Rank, Value, Valid, Shown, Evidence, OperationID}`。物化行按「对象、字段、层、来源」唯一，同一字段的每个外部来源各保留一行。显示取到外部层时，按来源名字典序升序选第一个有效来源。无候选的层省略。
- 层名固定为 `manual`、`model`、`scan`、`external`、`program`。

## 6. 统一的读写入口（用户 2026-11-28 定：代码统一，表按层保留）

- **公共视图 `catalog_layer_values`（A1 建）：** 四层转成同一种行，列为 `(release_id, track_id, field, layer, source, value jsonb, evidence jsonb, scan_basis, operation_id, valid_context jsonb)`。`fieldresolve` 的加载只读这个视图，其他代码不再直接读各层的表。
  - 人工层：读人工值表。
  - 模型层：读 `curation_correction_values`，字段名按第 1 节映射；另读 S1 新建的 `release_unscoped_model_values` / `track_unscoped_model_values`（旧本地整理与模型参考写入，有操作、无目录出处），按其扫描依据与操作构造有效上下文。
  - 扫描层：读 `releases` / `tracks` 的列，以及候选值。
  - 外部层：读外部值表。
- **写入与撤销入口：** Go 里只有一个写入入口，各层按同一个约定实现。
  - 只写本层自己的行。
  - 撤销按 `operation_id` 删除或恢复本层的行。
  - 抑制检查在入口里统一做。
  - S1 先把外部层接上这个入口，并把接口设计成人工层、模型层将来能直接接入。模型层的修正记录仍由整理链自己写。
- **人工表改形（A1 做）：** `release_corrections` / `track_corrections` 改成和外部值表同形，即一字段一行、`value jsonb`、不再限定字段名。表仍然分开放，保证外部值的批量清理删不到人工值。

## 7. 集成时补记（S1、S3 交付后）

- 外部值表中来源未知的历史行，`source` 为空字符串。
- `curation_release_match_results.snapshot_id` 有两种用途：冲突时存候选校验键，匹配时存原文快照引用，所以整列不加外键；`*_external_values.snapshot_id` 只有一种用途，加外键。
- MusicBrainz 多厂牌、多编号：按返回顺序用“; ”连接。碟片格式未知时，该碟位置留空字符串，保住碟序。
- MusicBrainz 曲目映射的键：发行曲目 MBID（不用录音 MBID，避免同一录音出现在多个曲位时互相覆盖）。

## 8. A1 并行合同

A1 分三条并行工作流：

- **A1a 公共视图与取值表：** 迁移 0123。
- **A1b 人工表改形：** 迁移 0122。
- **A1c MusicBrainz 接线：** 不建迁移。

### 人工表新形状（A1b 在 0122 改）

- `release_corrections(release_id, field, mode, value jsonb, operation_id, …原有其余列)`，主键 `(release_id, field)`。
  - `mode` 取 `set` 或 `null`。
  - `mode='null'` 时 `value` 为 SQL NULL，表示人工清空。
  - 原有的 text/year/list 三列迁成 `value` 后删除。
- `track_corrections` 同形，主键 `(track_id, field)`。
- 字段名用第 1 节的统一名，旧名 `album_type` 迁成 `album_types`。不再用 CHECK 限定字段名，由字段表（`fieldresolve` 的可人工修改字段）在 Go 写入口校验。
- 0122 同时更新所有读人工表的现有视图（S1 的过渡视图、`release_effective` / `track_effective` 等），显示结果不变。

### 公共视图与取值表（A1a 在 0123 建）

- `catalog_layer_values` 按第 6 节建，人工层按上面的新形状读取。
- `catalog_field_layers` 按 design.md 2.2 建。
- `release_effective` / `track_effective` 改为读取值表的显示行，列名不变。
- 退役 `release_governed_values`、S1 的过渡视图、0119 的 `display_value` 与 `catalog_model_display_values`。
- `*_external_values.snapshot_id` 加外键，指向 `external_snapshots`。

### 取值表重算入口（签名由主代理定，A1a 实现，A1b、A1c 调用）

- 沿用 `searchindex.RefreshRelease(ctx, tx, id)` 的做法，在写入事务内同步重算。取得目录写锁后，按发行编号升序锁住本批发行行，再读取候选并替换取值。新包 `backend/internal/catalog/internal/fieldlayers` 提供以下函数：
  - `RefreshRelease(ctx context.Context, tx *sql.Tx, releaseID string) error`：重算该发行与它所有曲目的全部字段。
  - `RefreshReleases(ctx context.Context, tx *sql.Tx, releaseIDs []string) error`
  - `RefreshTracks(ctx context.Context, tx *sql.Tx, trackIDs []string) error`：按曲目找到所属发行后重算。
- 可重复读事务的快照可能早于取得目录写锁，插入时快照外的冲突以 `40001` 返回并由调用方重试，插入行数与待写入行数不符时返回取值行重复错误。
- 取值表变化会影响搜索投影：调用方先刷新取值表，再刷新搜索。A1a 写清楚这个顺序由谁保证。
- A1a 合入前，A1b、A1c 在 `fieldlayers` 包里先放一个同签名、什么都不做的函数（各自分支里自建该文件）。合并时以 A1a 的实现为准，桩文件丢弃。
