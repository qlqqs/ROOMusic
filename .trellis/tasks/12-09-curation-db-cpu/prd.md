# 自动整理查询压垮 Postgres CPU：合成复现与修复

## Goal

另一台部署（v0.8.22 `7c69c472`，约 2.4 万艺人、6,543 张发行、98,534 首曲目、976 条待处理项，模型并发 4）开启自动整理后 postgres 持续占满 CPU，管理页请求超时被取消。拿不到那台的日志与诊断，改为按同等规模合成数据在本机复现，修掉自动整理热路径上的高 CPU 查询，并让以后的部署自带慢查询记录，下次能直接拿到查询原文。

## Background（已核实）

报告来源：那台部署的管家只读查库结果与问题报告原文（用户 2026-12-09 转述）。v0.8.22 与当前 main 在本文引用的查询文件上无差异（`git diff --stat 7c69c47 HEAD` 为空）。

- 远端现象：`artists` 被整表读 733,644 次、累计 181.7 亿行；`tracks` 整表读 159,704 次、累计 76.8 亿行；临时文件累计 9.3GB；`curation_pending_items` 976 行，堆 488kB，TOAST 与索引共 361MB；以 `WITH visible AS (...)` 开头的待处理队列查询纯 CPU 跑 346→381 秒仍未结束，2–3 条同类查询并发重发。
- 报告说"artists 无索引导致按名字找艺人整表翻"不成立：`artists` 只有 id、initial_name、edit_revision、created_at（`backend/migrations/0026_artist_catalog.sql:6`），按名字查走 `artist_name_keys` 的唯一索引。

### 规模诊断结论（`temp/curation-db-cpu/before.md`，任务工作目录内）

诊断测试：`backend/internal/curation/program/curation_scale_explain_integration_test.go`、`curation_scale_fixture_integration_test.go`（`ROOMUSIC_CURATION_EXPLAIN=1` 才运行）。合成 2.4 万艺人、6,500 发行、98,500 曲目、976 条待处理项。

- **根因（变体轮复现）**：约 2% 曲目带 podcast/audiobook 标签、本地辅助项各关联 3–12 张发行、`work_mem=16MB` 时，`ReadyModelKinds` 与 `PeekModelKind('local')` 超过 90 秒（关 JIT 后约 10.5 秒），`Progress` 约 9 秒。热点是本地辅助项"关联发行都还可整理"的检查：
  - `PendingTargetVisibleSQL`（`backend/internal/curation/pending_items.go:83-84`）`NOT EXISTS (SELECT FROM curation_eligible_releases e WHERE e.id::text=m.id)` 把 uuid 转成文字比较，无法按主键查，规划器在相关子计划里每条本地项都重建一遍全库可整理发行集合（`curation_eligible_releases` 视图，`backend/migrations/0098_scan_file_tags.sql:3`，需整表扫 tracks 找排除标签）。Gather 循环 357 次、Parallel Seq Scan on tracks 361–368 次；Progress 中同一子计划 682 次、一次读 6,777 万行曲目。
  - 同类写法：`pending_items.go:62`、`:82`（`e.id::text=p.candidates->0->>'release_id'`），`backend/internal/curation/model_queue.go:24`（`SELECT jsonb_array_elements_text(...)::uuid EXCEPT SELECT id FROM curation_stable_releases`，每项算一遍全量集合）。
- **JIT 放大**：基线轮进度统计 5.7 秒中 3.3 秒是 JIT 编译；变体轮并行工作进程逐个编译，队列查询从 10 秒放大到 90 秒以上。仓库已有局部做法 `SET LOCAL jit=off`：`backend/internal/catalog/read_transaction.go:44`、`backend/internal/personal/service.go:82`、`backend/internal/curation/program/queue_artists.go:97`、`queue_projection.go:139`。应用主连接池在 `backend/internal/platform/postgres/migrate.go:74-81` 建立，管家只读池在 `steward_reader.go:41-118`。
- **艺人家族整表扫（已复现）**：`catalog.ArtistMediaFamilyCTE`（`backend/internal/catalog/artists_media.go:13`）第一支从 `artists` 全表出发；`artistMediaPage`（`backend/internal/curation/program/artist_media_pass.go:73`）每次调用都 `Seq Scan on artists` 2.4 万行，单次 18–25ms，累计调用次数大，与远端 181 亿行吻合。该 CTE 被 13 个文件引用。
- **evidence 大小不是主因**：同样 976 项，evidence 3KB→370KB 只让耗时增加 4%–26%；同目录同伴查找（`model_queue.go:31`）走 hashed SubPlan，只扫一遍，未出现平方级解压。
- 专辑分组：`Worker.refreshChanged → ReconcileLocalAlbumGroups → catalog.LocalAlbumTitleBuckets / LocalAlbumCandidates`，启动、投影标记变化与 6 小时巡检触发，合成规模下各 25ms 内，不需要修。
- `modelKindItems` 中 `kind=="lookup"||"web"` 分支（`pending_items.go:144`）全库计算主署名，当前无调用方。
- 生产 postgres 参数由 `compose.prod.yaml` 与 `deploy/nas/compose.yaml` 入口脚本以 `-c` 传入，`scripts/check-production-compose.sh` 校验两文件等价（`.trellis/spec/backend/deployment-environment-contracts.md:63`）。

## Requirements

- R1 合成复现：按需运行的规模诊断（已完成修复前基线，含变体轮）；修复后在同一测试上重跑，留 `after.md` 对比。
- R2 艺人家族按需展开：处理一个或一页艺人时只读取这些艺人及其合并来源，不整表扫 `artists`。`artistMediaPage` 必须改；其余调用方中按单个或一页艺人调用的一并改，整库浏览类不改。
- R3 发行可整理性检查按编号走索引：上述 4 处 uuid 转文字比较与 EXCEPT 全量集合改为按 uuid 逐个查（`e.id = m.id::uuid` 形式的 NOT EXISTS），不在每条待处理项上重建全库可整理发行集合。筛选语义不变。
- R4 删除 `modelKindItems` 中无调用方的 lookup/web 分支。
- R5 应用连接关闭 JIT：应用主连接池与管家只读池建立连接时设 `jit=off`；随后删除 4 处已冗余的 `SET LOCAL jit=off`。
- R6 生产 compose（`compose.prod.yaml`、`deploy/nas/compose.yaml`）的 postgres 增加 `log_min_duration_statement=5s`；`check-production-compose.sh` 与部署合同同步。

## Acceptance Criteria

- [x] A1（R1）诊断可重复运行，修复前报告复现：艺人家族每次整表扫 `artists`；变体轮队列查询超过 90 秒、可整理性子计划随本地项数反复整表扫 tracks。
- [x] A2（R2）修复后 `artistMediaPage` 单艺人与一页调用的计划不含 `Seq Scan on artists`，单次 < 100ms。
- [x] A3（R3）修复后变体轮（jit 按 R5 关闭）`ReadyModelKinds`、各类型 `PeekModelKind`、`ClaimPreparedKind`、`Progress` 每次 < 1s；计划中 tracks 顺序扫描次数不随本地待处理项数增长。
- [x] A4（R3、R4）现有待处理队列、领取、进度、本地辅助相关集成测试通过；新增用例覆盖：关联发行中有不可整理（播客标签、无在库曲目、未稳定）的本地项与 release_merge 项不被选出，全部可整理时被选出。
- [x] A5（R5）应用连接上 `SHOW jit` 为 `off`；报告中被测语句的计划不再出现 JIT 段。
- [x] A6（R6）`scripts/check-production-compose.sh` 通过；两份生产 compose 渲染出的 postgres 命令含 `log_min_duration_statement=5s`。

## Out of Scope

- 那台部署本身的处置（暂停整理、VACUUM、升级），由用户自行安排。
- evidence 队列键改存储生成列（诊断显示收益 4%–26%，不值得加迁移）；缩减 evidence 内容。
- 专辑分组查询（合成规模下 25ms 内）。
- 前端轮询频率调整；dev/test/smoke compose 的慢查询记录。

## Decisions

- 2026-12-09 用户选择：拿不到那台日志时，本机合成复现后修。
- 2026-12-09 用户选择：生产 compose 打开慢查询记录，阈值 5 秒。
- 2026-12-09 规划定稿路线：人工选择（qlqq），审阅规划摘要后明确批准实施。
- 2026-12-09 诊断后修订（人工选择，qlqq 批准）：放弃 evidence 生成列；新增可整理性检查走索引（R3）与关闭 JIT（R5）；JIT 在应用连接上关闭，不写进 compose，用户只升级镜像即生效。

## 验收结果（2026-12-09）

- 变体数据（2% 播客/有声书标签、本地项 3–12 个关联发行、work_mem=16MB）：判断可开工类型 >90s→767ms，取本地队列 >90s→891ms，进度统计 9.2s→575ms；三条查询 tracks 顺序扫描 360/511/688→6/0/7 次。单艺人 18ms、一页 43ms，无 `artists` 顺序扫描。两池 `jit=off`，计划无 JIT 段。报告：任务工作目录 `temp/curation-db-cpu/before.md`、`after.md`。
- 定向集成 84 个顶层用例通过（两条可整理性用例按现有语义修正期望后重跑通过）；`check-production-compose.sh` 通过；依赖方向门禁、`go build ./...`、`go vet` 通过。
- 本任务顺带修复 main 上已有的生产 compose 等价校验失败：`deploy/nas/compose.yaml` 显式写 `ROOMUSIC_SONIC_ANALYSIS: "on"`。
