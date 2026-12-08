# 扫描提速第三轮：读取不逐条等写盘、暂存不写日志、保存按专辑合并写入

## 目标

10 万首的首次全量扫描从 19 分 10 秒降到约 6–7 分钟，再全量从 21 分 06 秒降到约 8 分钟，改 1% 的增量从 2 分 36 秒降到约 1 分 40 秒。扫描结果与改动前完全一致。

用户 2026-12-08 给出的原则：“只要有明显优势的都可以做，必要时允许重构”。范围按这个原则确定，改完先测量效果，再决定下一轮。

## 背景（上一轮 10 万首实测，归档在 `temp/archive/2026-12-07/scan-save-profile/results/`）

| 场景 | 总用时 | 读取 | 整理 | 保存 |
|---|---|---|---|---|
| S1 首次全量（`s1-full`） | 19:10 | 约 680 秒 | 65 秒 | 约 418 秒 |
| S2 再全量（`s2b-full`） | 21:06 | 639 秒 | 132 秒 | 497 秒 |
| S3 改 1% 增量（`s3b-incr`） | 2:36 | 56 秒 | 18 秒 | 93 秒 |

- **读取阶段**：每个文件写两次并各自提交，一次是暂存 `scan_observations`，一次是解析缓存 `library_parse_cache`，每次都等写盘。S1 前台写盘 200,652 次，共 570 秒；S2 为 551 秒。语句本身只用了 31.5 秒。写入在有序工作池的 `apply` 里串行执行（`backend/internal/library/scan_pipeline.go`）。
- **封面查重查询**：`ingest.StageObservation`（`backend/internal/catalog/ingest/staging.go:37`）每个文件做一次 EXISTS，查同一封面范围是否已经暂存过内嵌封面。没有合适的索引：S2 合计 11.9 秒，S3 平均 1.62 毫秒、合计 20.1 秒。
- **整理阶段**：对暂存表做 5 次整表 UPDATE，S2 合计约 80 秒、1.66 GB 预写日志。
- **保存阶段**：S2 共 135 万条语句，其中库内计算占 53%，程序侧占 19%。persistCandidate 对每首歌执行十几条语句（`backend/internal/catalog/ingest/persist.go:115-180`、`persist_track.go`）：
  - 腾位检查、写曲目；
  - 观察值、编号、文件 ID、署名、艺人标签证据，这些都是先 DELETE 再逐行或整组 INSERT。
  - 再全量时，`track_observations` 先删后插 80 万行，共 61 秒、470 MB 日志，而内容基本不变。
- **目录签名发布**：`publishDirectories`（`backend/internal/library/scan_dir_states.go:392`）中，`UPDATE library_directory_states … FROM jsonb_each_text($3)` 在 S1 用了 12.3 秒，只写 9801 行。
- 借鉴来源：Navidrome、Lyrion 把读标签与写库分开、按批提交（见已归档任务 `12-07-scan-save-profile/research/navidrome-gonic-lyrion.md` 第四节）。

## 决定

| 编号 | 决定 | 理由 |
|---|---|---|
| D1 | 暂存表 `scan_observations` 改为 UNLOGGED（新迁移 0167） | 只写不写日志的表的事务，提交时不等写盘。读取阶段的暂存写入、整理阶段的整表改写、保存阶段对暂存的更新，都不再产生预写日志。暂存只在一次扫描里有用：异常重启后表被清空，与现有的“扫描中断后清暂存”（`clearInterruptedStaging`）结果相同 |
| D2 | 解析缓存写入 `parseCache.write` 包进短事务，事务内 `SET LOCAL synchronous_commit = off` | 缓存要跨扫描保留，不能改成不写日志的表。异步提交断电时最多丢约 0.6 秒的缓存行，下次扫描重新解析即可。缓存按大小、修改时间、解析器版本校验，丢失不会产生错数据 |
| D3 | 封面查重查询加部分表达式索引（随 0167） | 现在每次都要翻同一目录的暂存行 |
| D4 | 修正目录签名发布语句的查询方式 | 9801 行用了 12.3 秒，查询方式明显有问题；先取执行计划再改 |
| D5 | 保存阶段按候选（专辑）合并写入：曲目、观察值、编号、文件 ID、署名、艺人标签证据，每类每张专辑一到两条集合语句 | 用户允许重构。语句数从约 135 万条降到十几万条 |
| D6 | 子表按差异写入：只删除不再存在的行，只插入新出现的行，内容相同的行不动 | 再全量时绝大多数行不变 |
| D7 | 不做“重扫整张跳过没变的专辑” | 会改变全量重扫的含义，留给用户以后单独定 |
| D8 | 不做多张专辑并行保存 | 处理顺序会影响结果，还会增加写锁等待 |
| D9 | 规范 I8 新增“解析缓存写入”例外；暂存表 UNLOGGED 的理由写进扫描流水线规范 | I8 原文禁止扫描写入使用异步提交 |

## 需求

- R1（D1、D3）：新增迁移 0167，把 `scan_observations` 改为 UNLOGGED，并给封面查重加部分索引；down 迁移恢复原状。同步更新诊断样本 `backend/internal/app/testdata/api-samples/diagnostics/admin.json` 里的 `migration_version`。
- R2（D2）：`parseCache.write` 使用异步提交事务。失败时的行为不变：`cache.warn("write")`，不计数。其他写入保持同步：进度、诊断、保住的来源、`flushSeen`、`cleanup`、终态、目录签名发布。
- R3（D4）：目录签名发布的语句在 S1 规模下不超过 1 秒。
- R4（D5、D6）：`persistCandidate` 的逐曲目循环改为按候选集合写入，行为不变：
  - 腾位规则（`vacateSourceIdentity` 的语义，包括只在确有持有者时才跑带暂存子查询的更新）；
  - 新建、沿用曲目的编号分配；
  - 署名拆分（`splitKnownCredits`）及位置编号；
  - 编号和文件 ID 的 ordinal；
  - `feedback` 回调、可见性列表与 `Changes`。
- R5（D6）：子表差异写入。`track_observations` 内容不变的行保留原来的 `scan_run_id`、`observed_at`。前提是先确认没有代码依赖这两列表示“最近一次扫描”；如果有依赖，就改成只更新这两列，不删不插。
- R6（D9）：更新规范。包括 I8 例外、暂存表 UNLOGGED 的理由与条件、保存阶段集合写入和差异写入的约定。

## 验收标准

- [ ] AC1：小库正确性。2000 首合成库上，main 与任务分支的首次全量、再全量、改 1% 增量三种扫描的目录内容摘要（沿用 `digest.sh`）完全一致。
- [ ] AC2：新增集成测试：
  - 解析缓存写入事务内 `synchronous_commit` 为 off，进度与终态写入为 on，连接回池后恢复原值（沿用 `TestPostgreSQLScanBatchSynchronousCommitScope` 的触发器做法）。
  - `scan_observations` 是 UNLOGGED（查 `pg_class.relpersistence`）。迁移往返用例通过。
  - 保存集合写入：腾位、互换文件名、CUE 虚拟轨、多碟、署名拆分、编号 ordinal 的行为与改动前相同。复用现有用例，缺的补上。
  - 差异写入：再扫一次不变的曲目，`track_observations` 行的系统列 `xmin` 不变；改一个标签后，只有对应的行变化。
- [ ] AC3：改动包整包单测、依赖门禁 `TestPackageDependencyDirections`、受影响的定向集成测试、前端契约测试（诊断样本变了）都通过。
- [ ] AC4：10 万首测量，沿用归档的 bench 脚本，跑 S1、S2、S3、S4：
  - S1 读取阶段前台写盘次数低于 1 万次。
  - S1 总用时不超过 10 分钟，目标 6–7 分钟。S2 不超过 11 分钟。S3 不超过 2 分钟。S4 不变差。
  - 暂存峰值和应用内存不变差。
  - 保存阶段同时抓 pprof，给出剩余耗时的分布，作为下一轮的依据。
- [ ] AC5：规范已更新；发版说明的待写事项已记入记忆。

## 不做

- 重扫整张跳过没变的专辑（D7）、多张专辑并行保存（D8）。
- 字段层刷新的差异写入。先看本轮的 pprof 结果再定。
- 增加解析线程数。

## 规划决定记录

- 路线：人工批准。2026-12-08 用户先说“只要有明显优势的都可以做，必要时允许重构”，看过范围（读取修复、①–③、目录签名修复、⑤）后回复“可以，先修然后看看效果”。
