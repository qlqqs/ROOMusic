# 数据库：内置库锁表、操作记录查询、艺人入队、缺失索引

- 父任务：../12-20-scan-fixes/prd.md
- 通用约定：../12-20-scan-fixes/agent-guide.md
- 行号基于扫描基线，动手前重新核对。
- 新增迁移编号为 0193：0192 由 scan-fix-curation-values 占用（父任务决定 D26）。迁移必须连续，所以本子任务在 curation-values 与 playback 都合入集成分支之后开工，基线已含 0192。

## 需求

### R5 旧版本大库直接升级时锁表耗尽

- 原因：
  - 迁移 0125、0128、0134、0137、0139、0162 用旧函数逐个发行取事务级 advisory 锁，并执行 `catalog_refresh_attention(ARRAY(SELECT id FROM releases))`；
  - migrate.go 把全部待执行迁移放在同一个事务里；
  - 内置库的启动参数（embedded/process.go 的 postgresCommand，约 119-124 行）没有设 max_locks_per_transaction，生产默认 64，提交 ea7b300d 已记载会耗尽；
  - CI 用 512，测不到这个问题。
- 后果：v0.8.17 及更早、约 8 千发行以上的实例直接升级时报 53200 并回滚，每次启动都失败。
- 要求：
  - 内置库启动参数加 max_locks_per_transaction。数值按“共享锁表槽位 = max_locks_per_transaction ×（max_connections + max_prepared_transactions）”核算，覆盖合理的最大曲库规模，例如 5 万发行；数值和核算写进报告与规范。
  - 外部库部署（两容器）在升级说明或部署文档里提醒：大库从旧版本升级前，需要调高这个参数。
  - 不改旧迁移文件本身，已执行的迁移有校验。

### R13a 操作记录按发行筛选时，每次都扫整张表

- 位置：`operations/records.go:159-180`，写法是 `EXISTS (...) OR (target_type, target_id) = ...`，合不成 BitmapOr。
- 规范 database-guidelines.md 约 299 行已经把这种写法列为反模式。
- 后果：每次 List（计数加分页）都扫整张 operations；管家每审一项至少调 4 次。
- 要求：改成两路都能走索引的 UNION 取 ID，再连回主表。用合成数据 EXPLAIN 确认走了索引。

### R13b 全库“开始艺人网页查找”在一个请求事务里逐个艺人入队

- 位置：`curation/artist_web_queue.go:85-170`，全程持有队列单例行的锁。
- 后果：期间停止请求要等它；若撞上全库重做的清扫，会连带卡住 CATP 和所有目录写入。
- 要求：
  - 请求里用短事务把状态置为运行中，然后立即返回；
  - 后台按页分批入队，每批单独提交；
  - 停止请求能在批与批之间生效；
  - 进程重启后，未完成的入队能继续或被正确收尾，按现有队列状态机设计。

### 新迁移：缺失索引

- 0190 的两张专辑介绍表，operation_id 外键没有索引。全库重做收尾时在 CATP 内逐条整表扫描。
- `curation_pending_items.conversation_id` 外键没有索引（0064:11，0177 也漏补了）。
- 歌曲页按“最近添加”“艺人”排序没有可用索引，每页都要全量连接、排序再计数。
  - 用合成数据看查询计划，加能被用上的索引；
  - 若查询本身写法让索引用不上，就一起改查询；
  - 报告里附改前改后的计划摘要。
- 同一个迁移删除 `zones.imported_at` 列（决定 D19）。
  - 播放子任务已删掉读写它的代码，本子任务在播放子任务合入集成分支之后开工。
  - 动手前 grep 确认代码里已没有 `imported_at` 的引用（`personal/` 下歌单导入的同名字段无关）。
  - 回滚方向按现有迁移约定恢复该列。
- 迁移的同步事项都要做齐：
  - rollbackFixtures 补上新迁移；
  - 接口样本里的迁移号三处：
    - `diagnostics/admin.json` 的 migration_version；
    - `inbox/` 下 open-report、report-opened、report-fix、report-closed 四个报告的诊断文本；
    - `system/backup-restore-preview-newer-version.json`，等于当前迁移号加一。
  - 先 `grep -rn migration_version backend/internal/app/testdata/api-samples` 找全。

### L5 目录图片作封面时，在 CATP 锁内读文件并解码

- 位置：`curation/release_artwork.go:249-261`。上传和外部来源都在锁外做。
- 要求：与它们一致，先在锁外读文件、解码，锁内只写结果。

### L6 在已开的事务里请求 MusicBrainz

- 位置：`curation/program/match_external.go`、`match_selection.go`。违反 database-guidelines.md 约 294 行。
- 要求：网络请求移到事务外，之后用短事务写入；写入前核对状态没被并发改掉，沿用现有的 revision 或锁定方式。

### L8 “相似曲目”按钮的显示条件，靠全库分析进度聚合

- 位置：`catalog/track_analysis.go:210-238`。任何用户的缓存 30 秒过期后，都会重跑一次全库聚合。
- 要求：改成进程级共享的缓存，或改用更便宜的判定，例如 EXISTS 或维护好的计数。显示语义不变。

### L9 Subsonic getAlbumList2 的 recent、frequent 每次都重聚合本人全部播放历史

- 位置：`listening/albums.go:19-80`。
- 要求：用索引友好的写法，把分页下推到聚合之前，必要时加索引并写进同一个新迁移。用 EXPLAIN 确认。

### L10 上传分块在批次行锁内写盘

- 位置：`library/upload/chunks.go:53-100`。在批次行锁内写盘、fsync，末块还要整文件算哈希。
- 要求：
  - 锁只用来预留和提交状态，写盘、fsync 和哈希在锁外；
  - 哈希按块增量计算，或在末块时于锁外计算；
  - 并发上传同一批次时，状态一致性不变。

### 其他

- `library/httpapi/root_operations.go` 的 rows.Err 属于扫描子任务，本子任务不改。

## 范围

- 允许改：
  - `backend/internal/platform/postgres/embedded/`、`backend/internal/platform/postgres/` 里与启动参数相关的部分
  - `backend/internal/operations/`
  - `backend/internal/curation/artist_web_queue.go`、`curation/release_artwork.go`、`curation/program/match_external.go`、`match_selection.go`
  - `backend/internal/catalog/track_analysis.go`
  - `backend/internal/listening/`，不含 httpapi 里删除 POST /me/plays 的部分，那属于播放子任务
  - `backend/internal/library/upload/`
  - 迁移目录与迁移相关的测试夹具、接口样本
  - 对应规范与部署文档

## 验收

- [ ] 内置库启动参数含 max_locks_per_transaction，核算写进规范；外部库的升级提醒已写。
- [ ] 操作记录按发行筛选走索引，有 EXPLAIN 依据。
- [ ] 全库艺人网页入队不再长事务：请求立即返回，后台分批提交，停止能生效。
- [ ] 新迁移加齐所需索引、删除 zones.imported_at，并完成样本迁移号三处同步与 rollbackFixtures。
- [ ] 目录图片在锁外解码；MusicBrainz 请求在事务外。
- [ ] 相似曲目的判定不再按用户重复全库聚合；getAlbumList2 的 recent、frequent 分页下推。
- [ ] 上传分块的磁盘 IO 不在行锁内。
