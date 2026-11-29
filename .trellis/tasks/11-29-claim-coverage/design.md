# 设计：待认领覆盖其他人工改动

## 边界

- 改 `backend/internal/catalog/governance/` 的认领：
  - 判定 `claims.go`；
  - 快照、计划、执行 `claim.go`；
  - 撤销 `claim_revert.go`；
  - 读取 `catalog/httpapi/claim_read.go`（如需）。
- 不改扫描的 `hasSourceUserData`，它已经保护这些状态。
- 不加迁移：只读写现有表。如果谓词需要索引才走得动，再加迁移 0138 之后的编号，与另一会话错开，以合入时 main 上最大的编号为准。

## 曲目配对

- 新函数 `claimTrackPairs(tx, oldRelease, newRelease)`：
  - 返回 `map[oldTrackID]newTrackID`；
  - 规则与 `replaced_missing_sources` 一致：
    - 同 `source_root_id` 与 `relative_path`；
    - CUE 曲目再要求 `cue_sheet_path`、`cue_parent_relative_path`、`cue_index_frames` 相同；
  - 旧曲目取旧版本名下全部曲目，新曲目取新版本名下 `present` 曲目；
  - 一对多时不配（跳过 `no_matching_track`）。
- 扫描原地改挂的同一 `track_id`（`persist_track.go:99`）已在新版本名下，不需配对：
  - 曲目级状态已随曲目走；
  - 只有发行键里带曲目编号的字段级核对需要改写键里的发行归属。

## 新的状态类

| kind | 快照来源 | 人工判定 | 迁移写法 | 删除旧侧 |
| --- | --- | --- | --- | --- |
| `track_correction` | `track_corrections` 中旧版本曲目的行 | 全部算 | 写新曲目，`operation_id` 用本次认领 | 经字段层写入清除（同 `clearClaimCorrections` 的做法，曲目版） |
| `external_link` | `external_links` 中 `object_type` 为 `release` 或 `track` 且对象属旧版本 | 写入操作 `origin.source<>'curation'`，或有 `confirmed_by`，或 `review_decision='human'`（抽出 `external_link_revert.go:42` 的判断共用） | 改写 `object_id`，保留 `operation_id` 与 `method`；外部字段值照现有补空规则由刷新重算 | 删除旧行 |
| `suppression` | `curation_suppressions` 中 `target_type` 为 `release` 或 `track` 且对象属旧版本 | 全部算 | 改写 `target_id`，保留其余列 | 删除旧行 |
| `review`（扩展） | `release_issue_reviews` 中旧版本字段级键 | 全部算 | 曲目级键里的曲目编号换成新曲目，保留原 `operation_id` | 删除旧行 |

- 外部对应改写 `object_id` 以后，原 `external_link` 操作的撤销会因“外部对应已移除”返回冲突。这与现有认领迁走修正后原操作的表现一致，撤销认领后恢复。
- 确认不对应只在计划里列为 `skip/not_transferable`，不进判定。

## 判定谓词

在 `releaseClaimablePredicate` 现有四项后用 `OR EXISTS` 加：

- 旧版本曲目上有 `track_corrections`；
- 旧版本或其曲目上有人工 `external_links`；
- 旧版本或其曲目上有 `curation_suppressions`；
- 旧版本有字段级核对键。

人工外部对应的判断要连 `operations` 表。写成一个共用的 SQL 片段，计划与谓词共用，保证“列出来的就能迁”。

## 令牌、执行与撤销

- 计划项加字段 `track`（旧曲目编号）、`to_track`、`object`、`source`、`subject`。
- 令牌按 `kind` 加上这些键与 `action`、`reason` 计算。
- 执行：
  1. 锁顺序：操作记录、两个发行、组、涉及的旧曲目与新曲目（UUID 序，`FOR UPDATE`），与扫描 `replaced_sources.go:52-56` 一致；
  2. 写新侧、删旧侧、涉及曲目的 `edit_revision+1`；
  3. 最后刷新关注项。
- `claimRecordState` 的 `claimSide` 加四个切片，`recordedOperationIDs` 加它们的操作号。
- `restoreClaimSide` 清新侧、写回旧侧。版本号核对加上涉及曲目的 `edit_revision`。

## 前端

- `decoders.ts`：
  - 认领的 `field` 改用发行全部可修正字段（与 `releaseManualFields` 同源）；
  - 新增 `track_field` 用 `TRACK_CORRECTABLE_FIELDS` 加后端曲目可修正字段；
  - `issue` 接受字段级键；
  - `MAX_CLAIM_ITEMS` 改为由字段数推出的上限；
  - `holds` 加 `track_corrections`、`links`、`suppressions` 计数。
- `claim-text.ts`：新项与原因的文案。曲目项写“第 N 碟第 M 首《曲名》的 X”。
- `claim-preview.tsx`：行键加 `track`。
- 不改页面布局。

## 兼容与回滚

- 旧接口字段不变，只加新项；旧的认领记录没有新切片，撤销时视为空。
- 单独提交，回退提交即恢复原判定，数据都在原表。
