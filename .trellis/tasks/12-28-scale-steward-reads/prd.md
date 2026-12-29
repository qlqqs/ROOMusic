# 管家列表与诊断的整库读取

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。依据：`temp/scale-review-20261228/reports/governance-ops.md` 与 backlog G8、G9（问题与艺人候选计数）、G11、G12。

## 目标

管家常用的分页工具、问题与艺人候选列表、操作记录，以及诊断页，不再为同一份结果反复整库计算。返回内容、分页语义与接口不变。

## 现状（集成分支 `qlqqs/scale-200k`，路径省略 `backend/internal/`）

- `steward/apitools/invoke.go:82-128` `fitPage`：结果超过 64 KiB 时每次把页长减半（再对齐到原页首项）并重跑整个接口，`page_size=100` 时最多再跑 6 次以上；整库计算的列表单次 5 s 会变成 15–35 s。
- `catalog/governance/artist_candidate_queue.go:30-60` `ReadArtistCandidateQueue`：每页先在同一快照里执行三个 `count(*)`（同一外部艺人、身份、名字），再算当前页；没有缓存。
- `catalog/governance/issue_read.go:168` `ListIssues`：`summaryQuery` 与列表查询各自拼接 `issueCountsCTE`，全部可见发行与关注项聚合两遍；没有缓存。
- `operations/records.go:198-212` `List`：每页 `SELECT COUNT(*) FROM operations o` 加筛选条件；不带筛选时统计全表（100–300 万行）。
- `app/diagnostics_features.go:172`：诊断为读“是否开启”调用 `d.insights.Status(ctx)`，`Status` 必定现算整个匿名统计上报内容（`insights/service.go:113-122`），返回值只用了 `Enabled`。
- `platform/shortcache` 已有：合并并发读取，短暂保存成功结果，按键区分。

## 要求

### R1 管家分页按首次结果估算页长

- `fitPage` 用首次结果的字节数与条数估算能放下的条数，在“新页从原页首项开始”的约束下取最近的页长，一般只重查一次；仍超出时再按原规则减半。返回的 `pagination.page_size` 仍是实际页长，`result_too_large` 的条件与文字不变。

### R2 艺人候选计数按修订号缓存

- 三个计数用 `shortcache` 按读取修订号缓存（键取计数读到的表所属域之和；逐表核对 0179 清单，`artist_candidate_ignores` 等不在清单里的表要确认是否与清单里的表同事务写入，结论写进报告）。当前页的计算不变。

### R3 问题列表不聚合两遍

- `ListIssues` 的汇总与列表共用一次 `issueCountsCTE`（同一语句，或汇总按修订号缓存），排序与返回不变。

### R4 操作记录无筛选总数缓存

- 不带任何筛选时，`List` 的总数用 `shortcache` 按 `indexes` 修订号缓存（`operations` 属于 `indexes` 域）；带筛选时不变。分组接口（`operations/groups.go:22`）不改。

### R5 诊断只读分析开关

- `insights` 增加只读开关状态的方法，诊断改用它；`Status` 与匿名统计设置页不变。

## 主代理决定

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| SR-A1 | 计数缓存用已有的 `shortcache` 按修订号做键，不依赖 governance-claims 的共享缓存 | 修订号不变时管家翻页、缩页都能命中；后台写入期间与现在一样现算，没有退步；本子任务可以独立排期 |
| SR-A2 | 问题列表不改排序方式 | 改成按发现时间排序会改变管家看到的次序，属于行为变化 |
| SR-A3 | 操作记录分组接口不加必填筛选 | 会改管家工具的参数 |


## 主代理决定（实现后）

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| SR-A4 | 两份计数缓存由对象持有，不放包级变量：艺人候选计数放进 `governance.Store`，操作记录总数放进新的操作记录读取对象，由 `app` 装配后交给网页与管家共用（返工 1） | `quality-guidelines.md` 禁止包级可变状态；对象随应用实例创建，测试之间天然隔离，键里不必再带数据库名与表编号 |
| SR-A5 | `shortcache` 的共用读取不随发起者取消，统一用 `context.WithoutCancel`；本次的两份缓存和既有的曲库统计（`catalog/httpapi`）、扫描状态计数（`subsonic/httpapi`）一并改（返工 1） | 第一个请求断开会让同时等待的请求一起失败；整理进度那两处已经这样写，规则放在一处 |
| SR-A6 | 艺人候选的键另加待决定的身份建议编号摘要 | `ClaimException`、`ReopenException` 只改 `curation_model_exceptions`，不推进修订号；身份计数读的正是这些建议 |
| SR-A7 | 缩页保留原来的减半序列，只用首次结果的各项字节数跳过放不下的档 | 返回的页长与改前相同，满足“逐页相同”；一般从 5 次重查降为 1 次 |
| SR-A8 | 计数缓存有效期 1 分钟 | 管家两次翻页之间常超过 5 秒；键里带修订号，写入后立即换键 |
| SR-A9 | 接受诊断的一处行为差别：上报内容算不出来时，诊断仍给出匿名统计的开关状态 | 诊断要的只是开关；改前把它报为不可用反而误导 |

## 验收

- R1：构造单条较大的接口结果，首次超限后只重查一次即落在上限内；仍超限时继续减半；返回内容与改前逐页相同（相同的原页首项、相同的项）。
- R2、R4：修订号不变时连续读取只算一次计数；修订号变化后重算；计数与现算相同。
- R3：问题列表的汇总与列表与改前相同，一次读取中 `issueCountsCTE` 只出现一次（语句文本或计划核对）。
- R5：诊断返回的开关状态与 `Status().Enabled` 相同，且不触发上报内容的计算（计数手段自定）。
- 现有管家工具、艺人候选、问题列表、操作记录、诊断相关用例通过。
- 规范：`steward-tool-contracts.md`（缩页规则）、`governance-operation-records.md`（总数缓存）、`diagnostics-contracts.md` 或 `insights-contracts.md`（只读开关）。

## 不做

- 不改操作记录的永久保留、OFFSET 翻页与分组接口。
- 不改问题列表、艺人候选列表的内容与次序。
