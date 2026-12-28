# 待认领集合缓存

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。依据：`temp/scale-review-20261228/reports/governance-ops.md` 与 backlog G1、G9（认领列表）。

## 目标

管理员每打开一张专辑的认领提示、扫描报告的认领项、认领列表，不再每次对全部发行判断“是否待认领”；代价随待认领发行数（通常很少）增长。结果不变：已处理的项（认领、恢复可见、撤销人工状态后）立即消失；新出现的待认领项最多晚一个重建间隔出现（GC-A1）。

## 现状（集成分支 `qlqqs/scale-200k`，路径省略 `backend/internal/`）

- `catalog/governance/claims.go:44-60` `releaseClaimablePredicate`：`CASE` 先判断发行不可见（`releasesql.ReleaseVisiblePredicate`，每张发行一次 media→tracks 探测），再查七类人工状态。20 万张时每次约 20 万次探测。
- 使用处：
  - `claim_read.go:401-430` `LoadClaimHints`：前端 `features/governance/hooks/use-claims.ts` 三处 `staleTime: 0`，`release-admin-actions.tsx` 每进一次专辑详情就调用。
  - `claim_hints_batch.go:16,44`：批量提示，扫描报告每读一页调用一次（`library/scan_report.go:113`）。
  - `claim_read.go:171-176` `ListClaims`：COUNT 和取页各判断全库一次，按 `claimLastSeen DESC, releases.id` 排序；只有管家使用。
  - `inbox.go:14` `InboxClaimIndexSQL`：收件箱的认领项，留给 `12-28-scale-inbox-index`（GC-A3）。
  - `claim_read.go:281`、`claim.go:295`：按主键判断单张，不改。
- `releases` 上没有 `(source_root_id, relative_directory)` 索引（0003 建过，0010、0011 删除）。
- 谓词与排序读到的表都在 `catalog`、`indexes`、`merge`、`inbox` 四个读取修订号域里（0179 清单）；`release_grouping_evidence` 不在任何域，但只和 tracks、releases 同事务写入（`catalog/ingest/persist.go:204`），随 `catalog` 推进。收件箱已用 `catalog+indexes+merge_inputs+inbox` 之和做缓存键（`inbox/inbox.go:77`）。
- 浏览缓存的 `revisionCache`（`catalog/browse_cache.go:35-130`）：单飞重建、请求至多等 1 s、重建间隔 `max(250 ms, 2×耗时)`、首次构建要等；等待上限、间隔下限与日志事件名写死，只在 `catalog` 包内。

## 要求

### R1 共享的按修订号缓存

- 把 `revisionCache` 移到共享包（例如 `platform/revisioncache`），等待上限、重建间隔下限、名称（用于日志）由使用方给出。浏览缓存仍是 1 s 与 250 ms，行为与日志事件不变。现有浏览缓存用例只做编译所需的改动。

### R2 待认领集合

- 缓存一份待认领发行列表：发行 ID、`source_root_id`、`relative_directory` 与排序键（`claimLastSeen`、ID），键为上述四个域的修订号之和；按 0179 及以后迁移的“表 → 域”清单逐表核对谓词与排序读到的表，结论写进报告。核对发现有表不在任何域、也不随已在域里的表同事务写入时，停下并在报告里说明，不自行加迁移。
- 重建间隔下限 30 s，等待上限 1 s（GC-A1）。
- 读时复核：使用缓存时先对要用到的 ID 现查一次 `releaseClaimablePredicate`（`releases.id = ANY($1)`），只保留仍为真的。已处理的项因此立即消失；新出现的待认领项最多晚一个重建间隔。

### R3 使用方改用集合

- `LoadClaimHints` 与批量提示：先照旧确认目标发行可见，再只在集合内比对同目录（内存里比对根与目录）与路径集合（只对集合里的候选查库），然后复核命中的候选。结果、次序（最近看到的在前）与上限 3 不变。
- `ListClaims`：复核整个集合后计数并按缓存的排序键取页，页内条目照旧现读详情。总数、次序、分页与改前相同。
- 扫描报告经批量提示自然受益，不另改。
- 前端不改：`staleTime: 0` 保留，后端已经便宜。

## 主代理决定

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| GC-A1 | 重建间隔下限 30 s，等待上限 1 s | 提示是建议性的；扫描期间修订号一直变，30 s 把重建的 CPU 压得很低；已处理的项靠读时复核立即消失（父任务 A19） |
| GC-A2 | 复用浏览缓存的 `revisionCache`，移到共享包，不另写一套 | 规则一处；单飞、截止前等待、按耗时退避都已验证过 |
| GC-A3 | 收件箱的认领项留给 inbox-index | 收件箱 SQL 由那个子任务整体改，避免两边同时改 |
| GC-A4 | 扫描报告也走缓存集合：`library.Service` 注入连接池上的治理 Store，开事务前取集合，事务里只复核命中项 | prd 原写“自然受益”与代码不符：扫描报告用事务里的 Store，拿不到缓存，每页仍判断全库；复核在事务快照里做，报告的快照一致性不变 |
| GC-A5 | 治理 Store 由 `app.go` 统一构造并带应用生命周期，`catalog/httpapi` 经 `WithGovernance` 注入 | 停机时取消在途和排定的重建；扫描报告与接口共用一份缓存 |

## 验收

- 单测：共享缓存的等待上限与间隔下限按参数生效；浏览缓存原有用例通过。
- 集成：
  - 认领提示、批量提示、认领列表、扫描报告的认领项与改前结果相同（含次序、上限、计数、分页）。样本覆盖多根、同目录、同路径集合、七类人工状态、并入来源。
  - 认领一个旧版本后立即再读提示与列表，它已不在其中（不等重建）。
  - 新出现的待认领发行在修订号变化、过了重建间隔后出现（测试里把间隔设短）。
  - 缓存就绪时，一次提示请求不再对全部发行判断（`EXPLAIN` 或语句计数）。
- 规范：`claim-contracts.md` §4（“先按待认领过滤”改为“集合缓存加读时复核”）。

## 不做

- 不加 `releases` 的目录索引。
- 不改认领规则、提示命中条件、前端。
