# 整理调度：新增忽略记录按目标增量投影

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。来源：curation-queue 测试代理发现，backlog Q-S1。

## 目标

管家成批处理列表、用户撤销自动修正时，每处理一项都会新增忽略记录（`curation_suppressions`），调度因此每轮整轮投影 20 万张发行。改成按新增记录的目标增量投影，结果与整轮投影一致。

## 依赖

在 `12-28-scale-curation-progress` 合入集成分支之后开工：两者都改 `curation/program/queue_worker.go`。沿用 curation-queue 的增量投影（`curation/projection_changes.go`、`queue_worker.go` 的 `refreshChangedInRound`），不另写一套。

## 现状（集成分支 `qlqqs/scale-200k`，路径省略 `backend/internal/`）

- `curation/work_states.go:31-48`：调度标记 `ProgramChanges` 含 `Suppression`（`max(created_at)`）与 `Suppressions`（`count(*)`）。
- `curation/program/queue_worker.go:93`：标记里扫描、写入、手动请求以外的字段一变（`previous != marker`）就整轮投影，忽略记录的增减都落在这里。
- 写入忽略记录的地方：
  - `curation/suppressions.go` 的 `insertSuppression`、`externalSuppression.insert`：撤销自动修正、曲目修正、署名修正、外部对应、艺人对应、发行并入，都在撤销操作的事务里写，带 `operation_id`；
  - `curation/model/exceptions.go:181` `Decline`：拒绝模型的艺人对应建议；
  - `catalog/governance/artist_candidate_ignore.go:168`：收件箱忽略同一外部艺人。
- 删除忽略记录的地方：`curation/suppressions.go:148`（移除一条已忽略记录）、`catalog/governance/artist_revert.go:451`（撤销艺人合并）、`catalog/ingest/remove_root_references.go:33`（移除音乐根）。
- `created_at` 默认 `now()`，是事务开始时间，不是插入时间（迁移 0058）。
- `curation/projection_changes.go` 的 `LoadOperationProjection` 把写入目标映射到发行与艺人，目前认 `release` 与 `artist` 两类目标，其余记为 `Unmapped`、整轮投影。

## 要求

### R1 新增记录增量投影

- 上一轮之后新增的忽略记录，按每行自己的 `target_type/target_id` 映射到发行与艺人，并入本轮的增量投影（与 `operated.Releases`、`operated.Artists` 一样处理），不再因 `Suppression`、`Suppressions` 变化而整轮。
- 映射复用 `LoadOperationProjection` 的规则；忽略记录特有的目标类型（如 `track`、`release_group_match`）先在代码里盘点实际写入的全部类型，再决定各自怎样找到发行。找不到发行的类型整轮投影。
- 回看与去重沿用 CQ-A4：读取时向前回看 10 分钟，按记录编号去重，同一窗口不重复投影。`created_at` 是事务开始时间，回看要覆盖这一点。

### R2 其余情况仍整轮

- 有记录被删除、条数对不上（新增数与条数差不一致）、目标无法映射时，整轮投影，记录一次 `curation.program.full_projection`，`reason` 分别写明。
- 巡检整轮（`FullPassInterval`）不变。

## 主代理决定（实现后）

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| SI-A1 | 映射与操作共用 `operationProjectionSQL`；`library_root` 类型经写下它的操作找到发行 | 实现代理盘点出 prd 没列到的 `library_root`（撤销本地归组）与认领时的迁移、删除；一套规则，新增类型默认整轮 |
| SI-A2 | 条数、最新时间与编号用一条语句读出，标记改用这次读到的值 | 分开读时，中间提交的记录会被误判成条数对不上 |
| SI-A3 | 忽略记录有变化的一轮也读操作 | 两者多在同一事务写下；操作时间早于标记时，只看操作标记会漏掉它牵涉的其他对象 |
| SI-A4 | 接受“删除数与早于回看的写入数正好相等时互相抵消”的漏判，由 6 小时巡检补上 | 要完全避免得在内存里记住全部编号；与 CQ-A4 的回看取舍相同 |
| SI-A5 | 不给 `curation_suppressions.created_at` 加索引 | 表只随撤销、拒绝、忽略增长；标记每轮本来就对它做 `max` 与 `count`，加索引要迁移，收益小 |

## 不变量

1. 对每种写入方，先走增量路径，再整轮投影一次，`curation_work_states` 各科目各列逐行相同（不比 `updated_at`、`queue_class_revision`，同 curation-queue）。
2. 增量路径只投影映射到的发行与艺人。

## 验收

- 集成：上面三类写入方各至少一例（撤销类挑三种不同目标类型），新增记录后走增量、不整轮，且与整轮投影一致（不变量 1、2）。
- 集成：删除一条忽略记录、写入一个无法映射的目标类型时整轮投影，日志 `reason` 正确。
- 集成：记录的 `created_at` 早于上一轮标记、仍在回看内时能读到且不重复投影；同一窗口连读两次不重复。
- 变异检查：去掉某类目标的映射、不去重、条数对不上时不整轮，各至少一个用例失败。
- 现有 `curation/program` 用例通过；规范 `curation-identification-contracts.md` §2.7 同步。

## 不做

- 不改忽略记录的写入方与表结构，不加迁移。
- 不改整轮投影本身和巡检间隔。

## 规划决定

- 路线：父任务 D7，用户授权主代理自定。选定者：主代理。
- 选定结果：按 R1、R2 实施。
- 理由：只改调度触发方式，投影结果不变；管家模式下成批处理列表是常态，每项一次整轮在 20 万张时代价最大。
