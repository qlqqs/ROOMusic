# 待认领：带其他人工改动的旧专辑可认领

父任务：`11-29-queue-coverage`。不依赖 0137（不改 governance 的问题读取、管家工具清单）。

## Goal

旧版本（文件被替换后不可见的发行）上只要留有人工改动，就出现在“待认领”里；认领时把这些改动一起迁到新版本，撤销认领照样还原。

## 背景与证据（2026-11-29 代码调研）

- 认领判定 `releaseClaimablePredicate`（`backend/internal/catalog/governance/claims.go:30-37`）只认四类：
  - 发行修正；
  - 组里有别的发行；
  - 默认版本；
  - 四种专辑级核对。
- 扫描保护旧版本的谓词 `hasSourceUserData`（`backend/internal/catalog/ingest/replaced_sources.go:9-38`）认得更多。差出来的这部分让旧版本和它的曲目一直留着，但永远不进待认领，也迁不走：
  - 曲目修正 `track_corrections`：在缺失的旧曲目上，连撤销都做不了，因为 `lockTrackCorrectionState` 要求曲目在场；
  - 人工选定的外部对应 `external_links`：发行级、曲目级；
  - “不再提出” `curation_suppressions`：发行级、曲目级；
  - 字段级核对 `release_issue_reviews`：键为 `uncertain:*`、`model_rejected:*`，含曲目级的 `<track_id>:<field>`。
- 认领没有曲目配对。扫描判定“原地替换”用视图 `replaced_missing_sources`（`backend/migrations/0107_scan_rules.sql:9-17`）：同根同相对路径，CUE 曲目再加同一张 CUE 与同一帧。这是现成的旧曲目到新曲目的对应。
- 前端认领解码只接受 `CORRECTABLE_FIELDS` 的 15 个字段（`frontend/src/features/governance/api/decoders.ts:474,726,775`）。后端的发行修正字段更多（`album_types`、`status`、`packaging` 等），带这些修正的旧版本可能在列表、详情、预览上解码失败。条目上限 `MAX_CLAIM_ITEMS = 32` 也可能被超过。

## 决定（2026-11-29）

- 用户在选择框里选定：带其他人工改动的旧专辑进待认领。
- 以下由主代理按用户授权（“接下来你自己做决定直到任务完成”）定：
  - 新增四类，都可认领、可迁移：
    - 曲目修正；
    - 人工外部对应；
    - 不再提出；
    - 字段级核对。
  - 曲目级的改动按 `replaced_missing_sources` 同一规则配到新曲目。配不上的跳过，原因 `no_matching_track`。
  - 人工外部对应的认定沿用外部对应撤销的判断（`external_link_revert.go:42-43`：写入操作来源不是整理程序、有确认人或人工判定）。程序自动写的对应不算人工改动。
  - 确认不对应（`curation_match_dismissals`）只对旧版本当时的文件有效，计划里列为跳过，原因 `not_transferable`，不让旧版本单凭它可认领。
  - 范围封顶：
    - 艺人拆分范围（`artist_assignment_overrides`）、撤回的模型修正、手动独立成专辑、整张并入的目标不在本任务内；
    - 个人数据照旧留在旧曲目（合同第 134 行）。

## Requirements

- R1 判定：`releaseClaimablePredicate` 加四类。旧版本仍须不可见；整张并入的来源照旧排除。
- R2 计划 `buildClaimPlan` 加四种项：
  - `track_correction`（`track`、`field`）：
    - 配上的新曲目没有同字段修正时迁移；
    - 已有的跳过 `target_has_correction`；
    - 配不上的跳过 `no_matching_track`。
  - `external_link`（`object`：`release` 或 `track`，`source`）：
    - 新版本或配上的新曲目没有同来源对应时迁移；
    - 已有的跳过 `target_has_link`；
    - 曲目配不上的跳过 `no_matching_track`。
  - `suppression`（`object`、`subject`）：
    - 新版本或配上的新曲目没有同一条时迁移；
    - 已有的跳过 `target_has_suppression`。
  - `review` 扩展到字段级键：
    - 曲目级键改写成新曲目的编号；
    - 规则与现有核对一致（`target_has_review`、`effect`）。
- R3 令牌把新项的 `kind` 与键（曲目、字段、对象、来源、主题、去向、原因）纳入。
- R4 执行：
  - 锁顺序：操作记录、两个发行、组，最后是涉及的曲目（UUID 序）；
  - 迁移写入新版本或新曲目，原操作号保留（修正改写为本次认领的操作号，与发行修正一致）；
  - 然后删除旧版本上已迁走的行；
  - 涉及曲目的 `edit_revision` 加一。
- R5 撤销：
  - 记录新四类的前后状态，撤销时清掉新侧、恢复旧侧；
  - 任何一侧的版本号变过就返回 `revert_conflict`，与现有一致。
- R6 前端：
  - 认领解码接受全部发行修正字段与曲目修正字段，提高条目上限到计划可能的最大值；
  - `holds` 加四类计数；
  - `claim-text.ts` 加新项与原因的文案；
  - 预览行的键加曲目。
- R7 规范：`claim-contracts.md` 第 3、4、6、7 节；接口样本录到带新四类的预览与执行结果。

## Acceptance Criteria

- AC1 合成库：只有曲目修正的旧版本出现在待认领；认领后修正出现在配上的新曲目，旧曲目上没有；撤销后还原。
- AC2 合成库：只有人工外部对应（发行级）的旧版本可认领，认领后新版本带这个对应；程序自动写的对应不让旧版本可认领。
- AC3 合成库：曲目级的“不再提出”与字段级核对随配对迁移；配不上的曲目跳过 `no_matching_track`。
- AC4 新版本已有同类改动的保留新版本的，旧的跳过并在预览里写明。
- AC5 预览后有扫描或改动，令牌不符，返回 `claim_changed`；撤销遇到版本号变化返回 `revert_conflict`。
- AC6 带 `album_types`、`status` 等修正的旧版本在前端列表、详情、预览正常显示。
- AC7 后端改动包整包单测、依赖门禁、`go build ./...`、定向集成（`claim_integration_test.go` 相关用例）通过；前端受影响测试、tsc、eslint 通过。

## Out of Scope

- 艺人拆分范围、撤回的模型修正、手动独立、并入目标的迁移。
- 个人数据迁移。
- 部署。
