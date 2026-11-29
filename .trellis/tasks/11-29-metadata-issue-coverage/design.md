# 设计：元数据问题覆盖

## 迁移 0138（以 main 上最大编号之后为准）

- 就绪视图 `catalog_attention_release_state.ready`：
  - 匹配结论集合加 `done`（识别不了）；
  - 修正范围条件改为“没有 `waiting` / `running` 等进行中的范围”，`shelved` 算就绪。
  - 进行中的状态以 `curation_correction_scopes.status` 的实际取值为准，实现时核实。
- 两个 CHECK：
  - `catalog_attention_items.kind` 加 `unidentified`、`correction_shelved`；
  - `release_issue_reviews` 的核对键正则加 `unidentified`、`correction_shelved`（发行级，无字段）。
- `catalog_refresh_attention`：以 0137 的定义为底，加四个来源分支。
  - `unidentified`：
    - 条件：`curation_work_states(subject='release', status='done')` 且 `result->'conflicts' ? 'insufficient_evidence'`；
    - basis：`{mode, method}`。
  - `correction_shelved`：
    - 条件：`curation_correction_scopes.status='shelved'` 且 `release_ids @> ARRAY[release_id]`；
    - basis：`{directory_key, last_error, attempts, model}`。
  - `uncertain` / `inferred_value`：
    - 去掉 0137 里对 `reason='inferred_value'` 的过滤；
    - 曲目层取 `track_observations.inferred`，只出当前显示值仍是扫描推断值的字段（经 `catalog_field_layers` 的 shown 层判断，人工或模型层显示时不出）。
  - `uncertain` / `album_artist_track_roster`：
    - 条件：`curation_correction_scopes.result` 中 `reason='album_artist_track_roster'` 的元素，或 `release_field_decisions.rule_id='album_artist_roster_v1'`；
    - 字段 `album_artist`。
- 回填：`SELECT catalog_refresh_attention(ARRAY(SELECT id FROM releases))`。
- down 迁移恢复 0137 的定义与 CHECK（项目惯例有 down 文件）。

## 读取与核对

- `governance/issue_read.go`：
  - `issueCountsCTE`、`issueFilter`、`IssueCounts`、`IssueSummaryCounts`、`ListIssues` 加两个类别；
  - `loadFieldIssues` 不把两个发行级新类当字段项。
- `governance/issue_review.go` 的 `ReviewableIssue` 加两个发行级键。
- `apicontract.IssueListCategories` 加两个类别。
- 管家：
  - `catalog/stewardtools/tools.go` 的 `list_release_issues` 枚举；
  - `steward/apitools/preview.go` 的问题文案；
  - `steward/skills/admin-queues.md` 元数据一节。

## 前端（主代理）

- `features/governance`：
  - `issues-search.ts`、`api/decoders.ts`（kind 与核对键正则）、`issue-text.ts`、`labels.ts`；
  - `components/issues-view.tsx`：图标，“还在整理中”的说明。
- 详情动作：
  - `correction_shelved`：“重新修正”，调用按发行重试接口；
  - `unidentified`：链接到外部匹配页该专辑（点名与重新查询在那里）。
- `features/steward/plan-text.ts`：方案卡文案。

## 兼容与回滚

- 新类别只增不改，旧的核对键不变。
- 回滚：down 迁移恢复 0137 定义，并回退提交。
