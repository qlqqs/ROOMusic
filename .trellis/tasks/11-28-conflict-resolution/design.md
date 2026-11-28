# 设计：外部匹配冲突与元数据问题的处理入口

## 边界

- 只处理 `curation_release_match_results.status='conflict'` 的发行（来源 `musicbrainz`）。`unmatched`、放宽匹配、模型修正不动。
- 显示、关注项判定不变：冲突本来就不进待办数，收尾只影响外部匹配页列表、后台重查和管家流程。

## A 按组对应（复用现有入口）

- 程序入口已具备：`ModelMatcher.PreviewExternal` / `SelectExternal`（`program/match_external.go:142-212`）。传入同组任一版本的 MBID，结构核对通过且同组版本无法区分时写 `release_group_match`；能唯一区分时认到版本（更好的结果，不拦）。拒绝码沿用 `curation-contracts.md:139-156` 的表。
- 新增 HTTP（给外部匹配页用，管家继续用 `match_release_external` 工具）：
  - `POST /api/v1/admin/curation/releases/{id}/external-match/preview`，入参 `{entity:"release", mbid}`，返回 `ExternalMatchPreview`（层级、目标标题、可补字段）。
  - `POST /api/v1/admin/curation/releases/{id}/external-match`，同入参，`Idempotency-Key` 必填，来源 `web`，返回 `ExternalMatchResult`。撤销走现有单操作撤销。

## B 确认不对应

### 存储（迁移 0126）

`curation_match_dismissals`：

| 列 | 说明 |
|---|---|
| `release_id uuid` | 主键之一，引用 `releases`，级联删除 |
| `source text` | 主键之一，`musicbrainz` |
| `file_digest text NOT NULL` | 确认时的 `curation_release_file_digest(release_id)` |
| `snapshot_id uuid NOT NULL` | 确认时的冲突快照 |
| `reason text NOT NULL` | 1～1000 字 |
| `operation_id uuid NOT NULL UNIQUE` | 引用 `operations` |
| `created_at timestamptz` | |

“生效”= `file_digest` 等于当前文件摘要。文件变化后行失效，不删，由下一次结论覆盖。

### 操作

- 新操作类型 `curation_match_dismissal`，带自己的 `operations.Kind`；撤销删除该行（只删同一 `operation_id` 的行）。
- `POST /api/v1/admin/curation/releases/{id}/match-dismissal`，入参 `{source, snapshot_id, reason}`，`Idempotency-Key` 必填。要求当前 `status='conflict'`、`snapshot_id` 与当前一致、文件摘要一致，否则 `item_stale`；已生效时同键回放、异键 `conflict`。

### 后台重查（用户定：只在本地文件变化时）

生效的不对应发行在 `needsWork`（`program/pass.go:47-96`）和规则升级标记（`release_state.go:181-187`）中跳过：规则升级、90 天 `next_attempt_at`、识别/输入摘要变化、模型判定都不触发。文件摘要变化使其失效，按正常流程重新识别。手动“重新核对”仍可用；若结论仍为冲突且文件未变，保持不对应。

### 列表

- `MatchConflicts` 默认排除生效的不对应；新增 `state` 参数 `open|dismissed`（enum 进 `internal/apicontract`），`dismissed` 返回理由、确认时间、`operation_id`。`summary` 增加 `dismissed` 计数，类别计数只算 `open`。
- 管家工具 `list_conflicts` 同步 `state` 参数。

## 管家

- 新接口工具 `dismiss_match_conflict`（`reversible`，必填 `reason`），走确认卡。
- 技能 `admin-queues.md:25-33` 第 3 步改为三档：
  1. 能唯一确定版本 → `api_select_match`；
  2. 能确定发行组（同组版本分不清，或部分覆盖）→ `match_release_external`，在依据里写明为何只能到组；
  3. 都确定不了 → `dismiss_match_conflict`，理由写清缺什么证据。按“外部优先级低”原则，不把冲突留着不处理。
- 拿不准选第 2 还是第 3 档时，在方案卡里说明，由用户确认。

## 前端（外部匹配页）

- `ConflictDetail`（`conflict-detail.tsx:260-374`）：候选按 `release_group_id` 分组（缺组 ID 的按原标题+艺人分组）；有组 ID 的组头加“按组对应”图标按钮（`:213` 空位），点后先预览，确认框显示层级和可补字段。
- 详情底部加“确认不对应”按钮，弹出填写理由的确认框。
- 冲突视图加“未处理 / 已忽略”切换（`matches-search.ts` 的 URL 参数），已忽略列表显示理由与时间，行内“撤销”。
- 遵循图标优先、文字进提示与读屏名。

## 元数据页手动编辑（R6，只改前端）

- `release-issues-detail.tsx` 字段行操作：可核对字段在核对按钮旁加铅笔；不可核对字段沿用现有铅笔。
- 发行字段：`correctableFieldOf(field.field)` 非空时打开 `EditReleaseDialog` 并定位（现有 `useFieldIssueActions.field`）。
- 曲目字段（`track_id` 非空）：字段在 `TRACK_CORRECTABLE_FIELDS` 内时打开 `EditTrackDialog`，新增可选 `focus` 参数定位并高亮该字段（与发行对话框的金色框一致）；保存后 `refresh` 重读问题。
- `issues-view.tsx` 页头“编辑发行信息”不再依赖是否有不可核对字段。
- 无后端改动：曲目修正接口 `GET/POST /api/v1/tracks/{id}/corrections` 已有。

## 兼容与回滚

- 迁移只新增表与操作类型；down 删表。回滚旧版本后不对应记录失效，发行恢复原冲突行为，不丢数据。
- 无数据回填：现有 11 条冲突保持原状，由用户或管家逐步收尾。
