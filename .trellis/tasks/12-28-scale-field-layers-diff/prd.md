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

## 主代理决定（实现后）

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| FD-A4 | 接受并发核对的一处放宽：先提交的一方只新增了本方快照里没有的层行、既没改已有层行也没改发行行时，后提交的一方不再报 40001 | 本方不会删除看不到的行，对方的新行保留；对方若改变显示行，必然改动原显示行，仍报 40001，所以最终内容与依次刷新相同。完全堵住要每次改写一行没变的行，与 R1 冲突。发行级写入都会推进发行行，扫描也更新发行行 |
| FD-A5 | 接受取值按 jsonb 语义比较，`1` 与 `1.0` 这类写法差异不触发更新 | prd 指定 `IS DISTINCT FROM`；与提醒依据的比较口径一致，同一输入算出的写法稳定 |
| FD-A6 | 接受 `RefreshLyrics` 一并改为差异写入 | 它共用被替换的 `insertRows`，同一写法放在一处 |
| FD-A7 | 主代理把 `catalog-summary-contracts.md` 第 100 行改为指向扫描批末投影的写法说明 | 原句“替换全部行”“插入行数不符时报错”已与代码不符，不在实现代理允许改的范围 |
| FD-A8 | 接受测试代理把“标脏结果相同”改为：差异写入标脏的发行恰好是归组输入有变化的发行，这些发行整删整插也都标到 | 整删整插连没有变化的发行也标脏，不标它们正是 R1 的目的；归组键的输入（字段层内容）已逐行相同，不另跑归组重算 |
| FD-A9 | 接受 `TestPostgreSQLScanProjectionMixedInputs` 的一处变弱：不该刷新的来源触发了多余刷新时，行版本看不出来 | 多余的刷新现在不写行，只多花读取，不影响结果；刷新次数另由每次恰好一条 `INSERT` 的语句级计数核对 |
| FD-A10 | 主代理在 `library-scan-projections.md` 的字段层写法后补验证用例名 | 规则与对照、并发、执行计划三组用例放在一处，以后改写法先跑它们 |

## 验收

- 集成：
  - 对照：同一夹具下跑一组刷新场景（新增、删除、改值、只改 `shown`/`valid`、`equals_shown` 变化、曲目在发行间移动、同一批多个发行、字段层版本升级的全库重算），改后与改前（参照实现写在测试里：原来的整删整插）的表内容逐行相同，提醒结果相同。
  - 写入量：没有变化的再次刷新不写任何行（`pg_stat_user_tables` 的 `n_tup_ins/n_tup_upd/n_tup_del` 前后差为 0，或语句的影响行数），也不推进读取修订号；只改一个字段时只更新对应的行。
  - 并发：两个刷新同一发行的事务，后提交的一方仍按现有规则得到 40001 并重试成功。
  - 现有字段层、扫描投影、整理识别相关用例通过。
- 规范：`library-scan-projections.md`（字段层刷新写法）、`database-guidelines.md`（若有整删整插的约定）。

## 不做

- 不改字段层的计算规则、版本号、表结构与索引。
