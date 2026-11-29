# 设计：外部匹配列表覆盖

## 去掉无版本标识闸门

- `curation/match_results.go:223`：`AND (d.operation_id IS NOT NULL OR LocalEditionIdentifierSQL)` 删除。
- `curation/progress.go:74`：冲突计数改为 `count(*) FILTER (WHERE s.status='conflict')`。
- `curation/pending_items.go:81`：`PendingReviewItemSQL` 去掉 `release_match`、`recording_match` 的闸门，直接等于 `PendingTargetVisibleSQL`。
- 删除后若 `catalog.LocalEditionIdentifierSQL` 无其他调用方，一并删除。
- 若“本地有版本标识”还用于后台自动识别的判断，另有函数，不受影响，实现时核实。

## 未匹配列表

- 接口：`GET /api/v1/admin/curation/unmatched?state=open|dismissed&page=&page_size=`，与冲突列表同一处注册、同样的管理员权限。
- 查询：
  - 范围：`curation_release_match_results m JOIN visible JOIN curation_eligible_releases`，`m.status='unmatched'`；
  - 与 `curation_work_states` 连接取 `result` 的 `method`、`mode` 与声纹是否走到（字段名以 `result` 实际键为准）；
  - 规则版本条件与进度一致（`COALESCE(s.match_rule_version,s.rule_version)=当前`）；
  - 确认不对应用 `activeMatchDismissalSQL` 判断。
- 每项：
  - 本地信息：`release_id`、`group_id`、`title`、`artist`、`directory`、曲数、碟数；
  - 本地版本标识：条码、目录号、有无光盘编号；
  - 查询经过：`method`、`checked_at`；
  - 状态：`dismissal`；
  - 封面：沿用 `pageWithArtworks`。
- `summary`：`total`（未处理）、`dismissed`。
- 确认不对应：
  - 沿用现有确认不对应接口与表；
  - 现有实现若要求 `status='conflict'`，放宽为 `conflict` 或 `unmatched`；
  - 快照为空时以文件摘要为准（`curation_match_dismissals` 有 `file_digest`、`snapshot_id`，snapshot 可空与否实现时核实，需要时迁移放宽，编号在 main 最大之后）。
- 点名：沿用 `external-match`。现有实现若要求冲突状态，放宽为 `unmatched` 也可点名。撤销点名恢复到 `unmatched`。

## 管家

- `steward/apitools/endpoints.go`：加 `api_list_unmatched`（只读，页面“外部匹配”）。
- `admin-queues.md` 外部匹配一节：
  - 第 1 步不再写“本地有版本标识的”；
  - 加未匹配的处理步骤。

## 前端（主代理）

- `matches-search.ts` 加 `unmatched` 标签。
- `matches-view.tsx` 标签栏加“未匹配”（图标，计数取列表 summary）。
- 新组件 `unmatched-view.tsx`：
  - 左侧列表加右侧详情，结构与 `conflicts-view.tsx` 一致；
  - 详情给本地信息、查询经过、外部编号点名框（复用 `conflict-detail.tsx` 中点名的部分，抽成共用组件）和确认不对应。
- 解码器与接口函数。

## 规范

- `curation-contracts.md`：无版本标识的冲突进列表与计数；未匹配列表合同。
- 接口样本：未匹配列表、确认不对应后的列表。

## 回滚

- 回退提交。如加了放宽约束的迁移，附 down 文件。
