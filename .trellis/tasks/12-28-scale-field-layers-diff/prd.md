# 字段层按差异刷新

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。依据：`temp/scale-review-20261228/reports/db-schema.md`“catalog_field_layers 是最大的表，每次刷新整删整插”一条与 backlog D3。

## 目标

`catalog_field_layers`（20 万张时 1700 万–2800 万行、7 个索引）刷新时只动真正变化的行：一张 20 曲专辑的一次刷新不再删掉重插约 130 行、改 7 份索引；字段层版本升级的全库重算不再把没变的 2000 万行全部重写（约 8–12 GB 预写日志与一倍膨胀）。刷新后的表内容、提醒与一切派生状态与改前完全相同。

## 现状（快照 0197dae7，路径省略 `backend/internal/catalog/internal/`）

- `fieldlayers/refresh.go:121-131`：`DELETE FROM catalog_field_layers WHERE release_id=ANY($1)`，再 `DELETE … USING tracks,media` 删掉已移入本批发行的曲目在旧发行上的行，然后 `insertRows`（`:160-180`）用 `jsonb_to_recordset` 全量插入，`ON CONFLICT (release_id,track_id,field,layer,source) DO NOTHING` 并核对插入行数（快照外的冲突以 40001 返回由调用方重试）。最后 `catalog_refresh_attention($1)`。
- 表上有读取修订号等语句级触发器，以及本地范围标脏的触发器（审查记录同一事务把同一发行标两次）。

## 要求

### R1 比对差异写入

- 本批新行集合 N 与现有范围 S（`release_id` 属于本批的行，加上曲目已属于本批发行、但行上 `release_id` 还是旧发行的行）按键 `(release_id, track_id, field, layer, source)` 比对：
  - S 中键不在 N 里的行删除；
  - 键相同但 `rank, value, valid, shown, evidence, operation_id, equals_shown` 任一不同（`IS DISTINCT FROM`）的行更新；
  - N 中键不在 S 里的行插入，保留现在的冲突核对与 40001 语义。
- 键与值都相同的行不写。
- 不用 `MERGE … WHEN NOT MATCHED BY SOURCE`：它要把目标整表与来源做外连接，在 2000 万行的表上每次刷新都会全表扫描。用限定范围的数据修改 CTE 或几条语句完成，范围条件走现有索引。
- 先列出 `catalog_field_layers` 上的全部触发器（在测试库里查 `pg_trigger`）及其效果，确认“没变的行不写”在每个触发器上的结果与改前相同（例如没有变化时不推进读取修订号、不标脏，下游重算的结果本来就不变），结论写进报告；有触发器依赖“每次刷新都写”的，按它的语义保留必要的写入，并在报告里说明。
- `catalog_refresh_attention` 的调用与参数不变。

## 主代理决定

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| FD-A1 | 不删 `catalog_field_layers_track_short_display` 索引 | 是否被选用要在大库上看 `idx_scan`，静态推断不够 |
| FD-A2 | 不改表的 `fillfactor` | 最大的表再多 15% 页面换 HOT 更新，按差异写入后更新本来就少，不划算 |
| FD-A3 | 扫描层 `evidence` 的存放格式不改 | 提醒的依据包含层行，改格式会让已审阅的问题重新打开 |

## 验收

- 集成：
  - 对照：同一夹具下跑一组刷新场景（新增、删除、改值、只改 `shown`/`valid`、`equals_shown` 变化、曲目在发行间移动、同一批多个发行、字段层版本升级的全库重算），改后与改前（参照实现写在测试里：原来的整删整插）的表内容逐行相同，提醒结果相同。
  - 写入量：没有变化的再次刷新不写任何行（`pg_stat_user_tables` 的 `n_tup_ins/n_tup_upd/n_tup_del` 前后差为 0，或语句的影响行数），也不推进读取修订号；只改一个字段时只更新对应的行。
  - 并发：两个刷新同一发行的事务，后提交的一方仍按现有规则得到 40001 并重试成功。
  - 现有字段层、扫描投影、整理识别相关用例通过。
- 规范：`library-scan-projections.md`（字段层刷新写法）、`database-guidelines.md`（若有整删整插的约定）。

## 不做

- 不改字段层的计算规则、版本号、表结构与索引。
