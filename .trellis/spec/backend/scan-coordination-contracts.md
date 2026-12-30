# 扫描协调合同

本合同来自原运行合同的“场景：持久化扫描取消与跨进程协调”，并并入扫描状态枚举、扫描记录接口的测试与 `canceled` 终态条目。
扫描内容本身（遍历、暂存、身份、CUE、封面）见 [目录与扫描流程合同](./library-scan-contracts.md)。

## 1. 范围与触发

当代码创建、恢复、查询、取消或结束全库扫描，或改路径事务需要与扫描互斥时，必须遵守本场景。其目标是在同一 schema 的多个
ROOMusic 进程之间只允许一个扫描执行器，并保证取消、停机、数据库故障或执行权丢失
不会触发错误的 `missing` 对账。PostgreSQL 同时是扫描状态和执行资格的权威；进程内
mutex 只保护本进程的 worker 引用。

## 2. 接口与数据库签名

- 扫描状态枚举：`running | succeeded | failed | canceled | incomplete`。
- `POST /api/v1/scans`：管理员启动扫描；新建时返回 `202`，已有本进程或其他进程的
  活动扫描时返回该活动 DTO 和 `200`，不改变原扫描模式。
  空请求体（无请求体或 `Content-Length: 0`）和空对象 `{}` 均等价于 `{"mode":"incremental"}`；非空对象严格解码单字段对象 `{"mode":"incremental"}` 或 `{"mode":"full"}`，未知或重复字段、mode 非法值、非对象、无效或尾随 JSON 返回 `400 invalid_input`。
- `Service.StartScan(ctx, options ...StartOptions)` 接受零个或一个 `StartOptions{Mode string, Trigger string}`，省略时默认手动增量，空 `Trigger` 默认为 `manual`；HTTP 固定 `manual` 并传显式模式，再传至 worker、root 与 `ingest.PlanOptions`。`scanRoot` 保留默认增量入口，转调 `scanRootWithOptions`，避免其他线调用处的无谓变更；full 与 incremental 共用协调锁，不另开 HTTP 入口。
- `0041` 增加 `scan_runs.scan_mode TEXT NOT NULL DEFAULT 'incremental' CHECK (scan_mode IN ('incremental','full'))`；历史记录默认增量，下行删除列。
- `GET /api/v1/scans`：管理员查询扫描记录（F3），`page`（默认 1）、`page_size`（默认 20，最大 100），按
  `started_at DESC, id DESC` 排序；响应 `{ "items": [ScanDTO], "pagination": { "page", "page_size", "total" } }`。
- `GET /api/v1/scans/active`：已登录用户查询活动扫描，返回
  `{ "scan": ScanDTO | null }`。
- `GET /api/v1/scans/{id}`：已登录用户查询指定扫描。
- `POST /api/v1/scans/{id}/cancel`：管理员持久化取消意图；请求不等待 worker 结束。
- `scan_runs.cancel_requested_at TIMESTAMPTZ NULL`：`NULL` 表示未请求取消，首次取消写入
  数据库时间，重复取消用 `COALESCE(cancel_requested_at, NOW())` 保留原时间。
- 扫描锁使用两个 `int4` 键：固定类别 `0x5343414e`（ASCII `SCAN`，十进制
  `1396916558`，可放入 `int4`）和 `hashtext(current_schema())`。专用
  `database/sql.Conn` 调用 `pg_try_advisory_lock(0x5343414e::int, hashtext(current_schema()))`
  获取 PostgreSQL session advisory lock；作用域为当前 schema，与受保护的 `scan_runs`
  一致，不同 schema 的扫描互不阻塞。生产只有一个 schema 时，扫描互斥行为不变。
- `library.TryLockScanCoordination(ctx context.Context, tx *sql.Tx) (bool, error)` 位于 `library/scans.go`，供改路径事务调用：
  `SELECT pg_try_advisory_xact_lock($1::int, hashtext(current_schema()))`，参数复用该文件的 `scanAdvisoryLockClass`。
  与扫描执行器使用完全相同的两键和 schema 作用域，handler 不得复制常量或另建键；session 锁与事务锁在此互斥。
  返回 false 时改路径入口返回 `409 scan_running`（“正在扫描，稍后再试”），不写操作记录；SQL 失败按 `503 database_unavailable` 回滚。
  返回 true 时由同一改路径事务持有到提交或回滚，不在更新根路径之前释放；这是短写事务用途，不能据此把扫描执行器的 session holder 改成事务锁。
- 取得锁时将实际的两个键值保存在 `scanExecution` 中；worker 或恢复路径结束时，按保存的
  键调用 `pg_advisory_unlock(int, int)`，再关闭专用连接。解锁不得重新计算
  `current_schema()`，即使 holder 的 `search_path` 改变，也必须释放原先取得的锁。

## 3. 请求、响应与生命周期合同

> 全库重扫的第一步经 library 端口在同一事务里开始全量扫描并登记运行；已有扫描时启动返回 `409 scan_running`，取消重扫时同时取消扫描。见[全库重做合同](./curation-redo-contracts.md)第 6 节。

`ScanDTO` 的基础 JSON 字段如下（M5 进度/报告字段见下文）：

```json
{
  "id": "uuid",
  "scan_run_id": "uuid",
  "status": "running | succeeded | failed | canceled | incomplete",
  "mode": "incremental | full",
  "trigger": "manual | scheduled | upgrade",
  "started_at": "RFC 3339 timestamp",
  "finished_at": "RFC 3339 timestamp | null",
  "cancel_requested_at": "RFC 3339 timestamp | null",
  "diagnostics": { "total": 0, "counts": [] },
  "skipped_files": 0
}
```

- `mode` 是所有入口、所有角色的必需字段，只接受 `incremental` 或 `full`；列表、详情、活动、启动、取消响应使用同一 presenter，历史记录为 `incremental`。完整重扫绕过解析缓存读取和指纹借用，仍写缓存；其余语义见[增量扫描](./library-scan-incremental.md)。
- `trigger` 是所有入口、所有角色的必需字段，后端发出 `manual`、`scheduled` 或 `upgrade`，前端把其他合法来源码解码为 `unknown`；迁移前的历史扫描为 `manual`，定时扫描为 `scheduled`。
- `skipped_files` 是所有角色共用 presenter 的必需字段：非负 JS 安全整数或 null；历史扫描为 null，新扫描从 0 起，按文件/目录/CUE 保住登记计数，不受诊断上限影响。随进度及终态写入，大于零不改变 succeeded 与 missing 收口规则。
- `diagnostics` 是必需摘要，`total` 为诊断条目数，`counts` 为 `{ "kind": string, "count": integer }`
  数组；示例为零诊断状态。它不表示已扫描文件数或完成百分比。
- `id` 与 `scan_run_id` 当前必须相同；新增字段和状态必须同时更新后端 presenter、前端
  decoder、状态文案和测试，前端不得将未知状态强制转换为已知状态。
- `GET /api/v1/scans` 的条目与 `GET /scans/{id}` 的 `ScanDTO` 完全相同（含诊断汇总）。诊断汇总对整页只用一次
  `scan_run_id=ANY($1::uuid[]) GROUP BY scan_run_id,kind` 查询读取，列表与详情共用同一个读取函数，所以计数一致；
  单次扫描的诊断种类超过 100 视为数据异常，读取失败而不是截断。总数与当前页是两次查询，不保证同一快照；
  超出末页返回空 `items` 而 `total` 照常。`scan_runs` 每次扫描一行，表很小，不为列表另建索引。
- 启动和取消是同源、session、管理员授权的状态变更；活动/指定状态查询要求有效
  session；扫描记录列表要求管理员（唯一的使用方是管理员的扫描目录页）。前端权限只控制按钮可见性，不能代替后端鉴权。
- worker 的父 context 属于应用生命周期，不得使用 HTTP 请求 context。取消端点只提交
  意图；worker 每 500 ms 轮询一次，并在 root、目录遍历和文件处理边界协作式停止。
- session advisory lock 必须由贯穿扫描生命周期的专用连接持有；扫描读取、观察、诊断
  和终态写入使用该 holder。holder 上的 SQL 使用不随扫描取消而取消的调用上下文，避免
  driver 因查询中取消而关闭持锁连接；文件遍历与标签读取仍响应扫描取消，短 SQL 随后收口。
  整理阶段的语句（对齐前的 ANALYZE、CUE/碟/方案三步对齐和 `ingest.PlanStagedRoot`）耗时随曲库增长，不能只等它跑完：
  它们经 `interruptibleScanExecutor`（`library/scan_interrupt.go`）执行，扫描取消或停机时从连接池另取连接，对 holder 后端
  `pg_cancel_backend`，每秒重发到语句返回；中断协程退出后才把 holder 交给下一条语句。连接与协调锁保持可用，由原 holder 收尾。
  只有 `runScan` 构造它，后端 pid 在取锁语句中一并取得。中断引起的失败不写 `staging_write_failure`、`catalog_write_failure`；
  中断请求失败记一次 WARN `library.scan.interrupt_failed`，语句照旧跑完。
  连接池 `MaxOpenConns=1` 无法同时容纳 holder 与控制查询，必须拒绝启动而不是进入死锁。
- 只有持有同一协调锁的恢复路径可以把遗留 `running` 改为 `incomplete`；锁竞争时必须
  保持活动行不变。例外是 worker 收口自己的扫描，见下方收尾失败补写。正常停机先取消 worker、有限等待，再关闭数据库。
- 收尾期限 `scanFinalizeTimeout` 为 120 分钟，从 `context.Background()` 起算（2026-12-07 前是 30 秒，大曲库收尾来不及做完）。
  停机只等 10 秒，进程退出时收尾事务回滚，由重启恢复收口。
- `finalizeScan` 返回错误时，worker 先记 ERROR `library.scan.terminal_write_failed`（带原始错误），再经连接池另开
  10 秒短事务调用 `markScansInterrupted`，只把本扫描 ID、仍为 `running` 且非 `upgrade_pending` 的行改为
  `incomplete` / `finalize_failed` / 报告 `unavailable`，提交后再按暂存清理预算单独清本扫描暂存（失败只记 WARN `library.scan.staging_cleanup_failed`，不影响补写结果）；命中零行记 `library.scan.finalize_recovery_skipped`，
  成功记 `library.scan.finalize_recovered`，失败记 ERROR `library.scan.finalize_recovery_failed` 并留给后续恢复。
  这个补写不取协调锁：扫描不会被其他实例接管或续扫，ID 只属于本 worker；原 holder 存活时锁仍在它手里，另一连接取锁必然失败。
  补写只收口状态，不写 missing、报告或任何扫描数据。不记失败步骤，也不加扫描诊断。
- `StartScan` 提交扫描行返回错误时，数据库可能已提交而客户端未收到确认。释放原锁后用事务级协调锁探测，取得锁才把该 ID
  的 `running` 行改为 `incomplete` / `start_failed`；取不到锁就保持原状，由后续恢复处理。
- `finalizeScan` 先 `SELECT ... FOR UPDATE` 锁定扫描行。持久化取消优先收敛为
  `canceled`；只有完整 `succeeded` 才能在同一事务执行所有 root 的 `missing` 对账和
  终态更新。`canceled`、`failed`、`incomplete` 与协调故障均禁止负向对账。
- 改路径在幂等回放检查之后、锁目录行之前探测协调锁；禁止用 `scan_runs.status='running'` 查询或进程内 mutex 代替，避免检查与更新之间新扫描读到旧路径。
  改路径事务持锁期间 `StartScan` 仍沿用未获锁分支：可确认活动扫描则 `200` 返回该 DTO，否则 `503 scan_coordination_unavailable`，不得创建扫描。
  前端在改路径提交后才发起扫描；定时扫描若撞上这个短窗口，按本次跳过、下一计划时刻再触发处理（当天不重试），不把锁竞争视为已启动。
- session advisory lock 没有 TTL，不能据本地时间推断锁已失效；发布或回滚时不得让
  不认识该锁的旧扫描器与新扫描器同时运行。
- `canceled` 是已落地的 wire 终态；取消意图持久化在
  `scan_runs.cancel_requested_at`，扫描 worker 由应用生命周期 context 管理，
  不继承启动或取消请求的 HTTP context。

## 4. 校验与错误矩阵

| 条件 | HTTP/状态行为 |
| --- | --- |
| 未登录访问扫描 API | `401` 安全错误 envelope |
| 普通用户启动或取消 | `403`，不创建扫描、不写 `cancel_requested_at` |
| 普通用户读取扫描记录列表 | `403 forbidden`；未登录为 `401` |
| 扫描记录的 `page`/`page_size` 非法（非整数、小于 1、`page_size` 超过 100、偏移溢出） | `400 invalid_pagination` |
| 扫描记录读取失败（计数、分页、诊断汇总任一步） | `503 database_unavailable`，不回显 SQL |
| mode 非法、未知或重复字段、非对象、无效或尾随 JSON（空对象 `{}` 合法） | `400 invalid_input`，不启动扫描 |
| 启动获得锁且无活动任务 | 插入一个 `running`，返回 `202` 和新 DTO |
| 本进程已有活动任务 | 返回同一 DTO 和 `200`，不创建第二行 |
| 未获锁但可读取其他实例的活动任务 | 返回该 DTO 和 `200`，不等待、不接管 |
| 未获锁且无法确认活动任务 | `503 scan_coordination_unavailable`，不创建扫描 |
| 改路径探测扫描锁失败（任意进程持锁） | `409 scan_running`，不改路径、不递增版本、不写操作记录 |
| 改路径取得事务级扫描锁 | 持有至提交/回滚；期间扫描启动未获锁且无活动记录时 `503 scan_coordination_unavailable` |
| 改路径锁 SQL 失败 | `503 database_unavailable`，回滚目录操作事务 |
| holder 会耗尽唯一连接池槽位 | `503 scan_coordination_unavailable`，不启动 worker |
| 查询未知扫描 | `404 not_found`；其他数据库错误为 `503 database_unavailable` |
| 首次或重复取消 `running` | `202`；时间戳非空且重复请求保持不变 |
| 取消已是终态的扫描 | `200` 和原 DTO；不得改写终态或取消时间 |
| 恢复时协调锁正被持有 | 跳过恢复，其他实例的 `running` 保持不变 |
| 恢复取得锁并发现遗留 `running` | 收敛为 `incomplete`，不自动接管或续扫 |
| 取消、停机、协调/数据库故障 | 不执行 `missing` 对账；终态按已持久化证据收敛 |

## 5. 正确、基准与错误案例

- 正确：管理员连续两次取消同一 `running` 扫描，两次均返回 `202`，DTO 中的
  `cancel_requested_at` 完全相同；worker 随后写入 `canceled` 和 `finished_at`。
- 基准：刷新管理页面后调用活动查询，从 PostgreSQL 恢复“正在扫描”或“取消请求中”，
  不依赖旧页面内存；没有活动任务时返回 `{ "scan": null }`。
- 正确：第二实例未取得 advisory lock，读取并返回第一实例的 `scan_run_id`，不插入
  排队行，也不启动替代 worker。
- 正确：扫描专用连接持锁时改路径返回 `409 scan_running`；无扫描时改路径短事务持同键锁，提交后新扫描读取新路径。
- 错误：启动时无条件把所有 `running` 改为 `incomplete`；用事务级 advisory lock、
  本地 mutex 或 HTTP context 代替 session holder；先逐 root 提交 `missing` 再更新终态。

## 6. 必需测试与断言点

- PostgreSQL/HTTP：首次与重复取消均返回 `202`，时间戳持久且幂等；终态取消返回
  `200` 且终态不可逆；未知 ID、匿名和普通用户分别验证错误 envelope 与无副作用。
- PostgreSQL 同 schema 并发：两条独立物理连接竞争
  `(0x5343414e::int, hashtext(current_schema()))` 时只有一个成功；失败实例的 `StartScan`
  复用活动扫描 ID，不创建替代扫描；unlock/close 后另一独立连接可重新获取；
  `MaxOpenConns=1` 快速失败而非等待超时或阻塞，且不启动 worker 或创建扫描行。
- PostgreSQL 改路径互斥：独立连接持有扫描 session 锁时改路径返回 `409 scan_running` 且无收据/状态变更；反向由改路径事务取得同键锁时，扫描不能取得执行权，无活动行则 `503 scan_coordination_unavailable`。
  提交或回滚释放事务锁后可重新启动扫描；已成功操作的有效同键回放先于锁探测，不重复改路径。
- PostgreSQL schema 隔离：用两次 `postgrestest.NewSchema` 创建不同 schema，两边可以
  同时取得并持有各自的扫描锁，作用域与各自的 `scan_runs` 一致。
- PostgreSQL 解锁键：验证 holder 保存实际的两个 `int4` 键；改变 holder 的 `search_path`
  后，close 仍释放原键，原 schema 的独立连接可以重新取得锁。
- PostgreSQL 恢复：活 holder 存在时遗留行保持 `running`；释放后恢复为
  `incomplete`，且不创建替代扫描。
- PostgreSQL 收尾失败（`TestPostgreSQLScanFinalizeTimeoutPersistsIncomplete`、`TestPostgreSQLScanInterruptionOnlyUpdatesTarget`）：
  另一事务持投影写锁并缩短 `service.scanFinalizeTimeout`，收尾超时后行为 `incomplete` / `finalize_failed`、暂存清空、
  活动查询为空；等协调锁可取（pgx 异步关闭超时连接）后能启动新扫描。补写不改其他 `running`、终态或 `upgrade_pending` 行。
- PostgreSQL 整理语句中断（`library/scan_organizing_interrupt_integration_test.go`）：方案对齐与身份规划语句停住 60 秒时，取消后 5 秒内
  `canceled`、停机后 10 秒内 worker 退出并为 `incomplete`；期间锁始终在同一后端，终态由它写入，暂存清空、没有写入失败诊断，随后能完成新扫描。
- PostgreSQL 终态：取消请求覆盖成功候选并得到 `canceled`；取消、失败和不完整均保持
  旧来源 `present`；成功扫描的所有 root 对账与 `succeeded` 更新一起提交或回滚。
- 后端并发与生命周期：取消轮询、停机等待、holder 释放和本进程 worker 引用通过
  适用的 `go test -race`；数据库/holder 故障不得继续 stale write。
- 完整重扫 HTTP：空请求体、空对象 `{}` 与显式 incremental 等价；full 写入并在全部 DTO 入口返回；非法请求 400；已有活动扫描不因所请求模式不同而创建新行或改模式。
- 前端 decoder/UI：上述 DTO 字段必需（含 `mode`、`trigger`），严格校验时间、状态与诊断摘要；活动空值、取消请求中、
  `canceled`/`failed`/`incomplete` 文案以及取消失败后的重试入口均有覆盖。
- 扫描记录（F3，`internal/app/scan_history_integration_test.go`、`internal/platform/httpserver/pagination_test.go`）：401/403、
  分页参数的各种非法值、排序与翻页覆盖全部扫描、条目与 `GET /scans/{id}` 逐项相同、超出末页、读取失败（改名表）返回 503；
  `catalog/httpapi` 的分页合同测试证明共用解析器后行为不变。

## 7. 错误与正确示例

### Wrong

```go
go runScan(request.Context(), scanID) // 客户端断开会成为业务取消
_, _ = db.Exec("UPDATE scan_runs SET status='incomplete' WHERE status='running'")
```

这既没有跨进程执行资格，也会在另一实例仍健康时破坏其活动状态。

### Correct

```go
execution, acquired, err := acquireScanExecution(app.scanContext, app.database.connection)
if err != nil || !acquired {
    // 返回活动任务，或以 scan_coordination_unavailable 安全失败。
    return
}
go app.runScan(scanID, execution) // worker 由应用生命周期和持久化取消共同驱动
```

终态仍必须在 holder 连接上的单个事务中锁定 `scan_runs`，并仅在判定为
`succeeded` 后执行 `missing` 对账。

## 8. M5 进度、报告与恢复补充

`ScanDTO` 增加 `progress/root_progress/report_status`，所有入口统一角色presenter。普通成员可看阶段、进度百万分比与根序号，省略根id/name；管理员有身份快照但无绝对路径。历史扫描为null/null/legacy；报告仅管理员，完整字段/错误矩阵见 [扫描反馈合同](./scan-feedback-contracts.md)。

全根先计数，之后逐根读取/整理/保存，阶段可随换根回到reading_tags而全局百分比不减。256单位或1秒安全边界刷新；服务端短语句超时不主动中断holder；running+version+seq拒绝迟到写。成功终态才10000，报告可能unavailable，非成功冻结。

终态事务先锁scan_runs，取消意图优先；仅succeeded做一次全根missing。missing的catalog锁序为全部既有发行升序FOR UPDATE→独立锁后重读→组升序FOR SHARE，不能持组再加发行锁；扫描不取治理操作锁。报告savepoint失败不得回滚核心missing。

RecoverInterruptedScans与StartScan遗留恢复在取得协调锁后同一事务分批读取至多256个running ID，经 `markScansInterrupted`（原因 `process_restarted`）改incomplete/unavailable；终态事务只改状态，提交后再经 `ingest.ClearScansStaging` 尽力清对应暂存（服务端预算，失败记 WARN `library.scan.staging_cleanup_failed`）。每次 `runScan` 开头在持锁连接上回收所有非 `running` 扫描遗留在 `scan_observations`/`scan_held_sources` 的行（`ingest.StagedScanIDs` 列出后由 library 按 `scan_runs.status` 筛选），失败只记 WARN、不阻断本次扫描。不得清理其他活扫描，也不重算进度或missing。若取消正在执行的SQL使holder断连，worker退出且连接/锁释放后由此恢复路径收口，而不是借另一个连接继续stale write；worker 对自己扫描行的状态补写（见第 3 节收尾失败补写）不属于 stale write。


## 9. 定时扫描

### 9.1 范围、存储与入口

- `library` 拥有设置与调度；`0042_scheduled_scan.sql` 新建 `scan_schedule` 单行表：`id SMALLINT PRIMARY KEY CHECK(id=1)`、`enabled BOOLEAN NOT NULL`、`hour SMALLINT NOT NULL CHECK(hour BETWEEN 0 AND 23)`、`updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP`。初始 `{enabled:true,hour:4}`；设置随数据库备份恢复。
- 同迁移新增 `scan_runs.trigger_kind TEXT NOT NULL DEFAULT 'manual' CHECK(trigger_kind IN ('manual','scheduled'))`；同名 `.down.sql` 删除列与设置表。0042 为合入编号，接增量扫描迁移 0041。
- 服务签名：`LoadScanSchedule(ctx) (ScanSchedule,error)`、`SaveScanSchedule(ctx, ScanSchedule) (ScanSchedule,error)`；`ScanSchedule{Enabled bool, Hour int, UpdatedAt time.Time}`。`UpdatedAt` 不进入 JSON；只在值实际改变时写 `NOW()`，重复保存相同值保留原时间。
- 调度只调用现有 `StartScan(ctx, StartOptions{Mode:ScanModeIncremental, Trigger:ScanTriggerScheduled})`，共用扫描协调锁；没有另一套扫描执行路径、排队或失败重试。内部 `scheduledSlot` 随选项传入，取得锁后再读该时刻之后的扫描；若其他实例已快速完成，返回原扫描且 `Started=false`，关闭快照到获取锁之间的重复触发窗口。HTTP 不接收 trigger 或时刻字段。

### 9.2 触发规则与生命周期

纯函数 `PlanScheduledScan(ScheduledScanPlanInput) ScheduledScanPlan`：输入 `Now/Location/Settings/LastStartedAt/LastHandledSlot`，返回 `Due/Slot/Next`。
`Slot` 是配置时区内不晚于 now 的最近一个 `hour:00`，`Next` 是严格晚于 now 的下一整点；用 `time.Date` 按日历跨日，夏令时缺失或重复钟点由 Go 规范化。
`Due` 当且仅当：开启、`Slot >= UpdatedAt`、任何发起方的最近全库扫描开始时间 `< Slot`、本进程尚未处理该 Slot。没有历史扫描时 `LastStartedAt` 为零值。

| 场景 | 行为 |
| --- | --- |
| 每天 4 点，持续运行 | 4:00 发起一次增量扫描 |
| 到点有扫描在跑，或改路径占用协调锁 | 标记该 Slot 已处理，本次跳过、不排队 |
| 4 点之前手动扫描过 | 4:00 仍触发 |
| 9 点启动，最近 Slot 后没有任何扫描 | 补一次；升级当天迁移的更新时间晚于 Slot 则不补 |
| 最近 Slot 后已有手动或自动全库扫描 | 不补 |
| 15 点开启且仍设为 4 点 | 当前 Slot 早于保存时间，等明天 4:00 |
| 3:59 改成 4 点 | 4:00 触发 |
| 关闭 | 不触发 |
| 无 active 目录 | 消费本次 Slot，不创建空扫描 |
| 触发失败 | 消费本次 Slot，等下一计划时刻，不退避、不重试 |

`app.New` 以应用生命周期 context 启动 `Service.RunScanScheduler(ctx, settings.Backup.Location)`，不使用 HTTP 请求 context；未提供数据库的路由测试不启动调度器。
设置保存与本进程的“读取快照到启动”共用短临界区，保存成功后不会再按旧快照发起；跨进程仍以最长 10 分钟重读为界。每轮合并旧唤醒、读取设置及 `MAX(scan_runs.started_at)` 的同一数据库快照、计算计划、消费到点时刻并尝试启动；等待 `min(Next-now,10分钟)`，设置保存成功通过容量 1 的 channel 唤醒本进程，其他进程最迟 10 分钟重读。读设置失败只记 WARN 并等 10 分钟。
停机取消 context，等待 `App.WaitForScanScheduler(ctx)` 后再 `WaitForScans(ctx)`，最后关闭数据库。分析 worker 原有“扫描期间等待”的规则不变。

测试注入：`Service.WithScanSchedulerClock(clock)` 或 `app.WithScanSchedulerClock(clock)`，必须在启动前设置；`ScanSchedulerClock` 提供 `Now() time.Time`、`NewTimer(time.Duration) ScanSchedulerTimer`，后者提供 `C() <-chan time.Time` 和 `Stop() bool`，允许无真实等待地驱动完整循环。

日志不含路径、SQL 或数据库错误原文：INFO `library.scan.scheduled_started`（`scan_run_id/slot`）、`library.scan.scheduled_skipped`（`slot/reason`：`scan_running|coordination_unavailable|no_active_roots`）；WARN `library.scan.schedule_read_failed`；触发阶段数据库失败 WARN `library.scan.scheduled_failed`（`slot/reason=database_unavailable`），不重试。锁内发现 Slot 已有扫描时也使用 `scan_running` 跳过原因。

### 9.3 设置接口及错误矩阵

`GET /api/v1/scan-schedule` 仅管理员，200 返回 `{"enabled":true,"hour":4}`。
`PUT /api/v1/scan-schedule` 先同源再管理员校验，严格接收 `{"enabled":false,"hour":5}`，200 返回同形保存值；整份替换，不要求 `Idempotency-Key` 或 revision。

| 条件 | 响应 |
| --- | --- |
| 未登录 / 非管理员 | `401 unauthorized` / `403 forbidden` |
| PUT 来源缺失 / 跨源 | 既有来源守卫的 `403 origin_required` / `403 origin_forbidden`，先于登录校验 |
| 非对象、缺字段、未知或重复字段、null、非布尔 enabled、非 0–23 整数 hour、非法/尾随 JSON | `400 invalid_input` / “定时扫描设置无效” |
| 设置读取或保存失败 | `503 database_unavailable`，不回退默认值 |

### 9.4 案例与必需验证

- 基准：迁移后默认每天 4 点，历史 `trigger=manual`，新自动记录 `trigger=scheduled,mode=incremental`。
- 正确：值未变的 PUT 保持 `updated_at`，不取消本来应该补扫的 Slot；修改后唤醒调度器重读。
- 错误：忙时把 Slot 留到 10 分钟后重试，或 HTTP 保存请求直接启动后台循环。正确做法：先记录本次 Slot 已处理，统一调用生命周期调度入口。
- 单测：上述触发规则、跨日及时区换算、关闭不触发；注入计时器验证唤醒与取消退出。
- 隔离数据库集成：GET 默认值与权限；PUT 严格校验、来源及错误矩阵；相同值更新时间不变；并发关闭返回后不按旧快照启动；调度新增记录的 mode/trigger；已有扫描/协调锁竞争不新建；两个旧快照实例依次取得锁仍只创建一次。
- 迁移回退：`rollbackFixtures[42]` 覆盖 scheduled 历史及修改后的设置，上下行往返；所有扫描 API 样本与前端 decoder 同步必需 `trigger`。

## 10. 目录监听与按根轮询

- 首次成功遍历整个登记根的终态事务写入基线。默认增量也可建立基线；升级后的存量根在下一次成功的全树扫描后开始监听。已建基线的活动根在重启时恢复监听，停用会撤销监听；恢复或改址后的根重新建立基线。排除设置变更时更新实际监听集合。
- 本地目录递归注册 Linux inotify，同一专辑目录最后一次事件后安静 2 分钟，才提交目录增量扫描。新建、写完关闭、属性变化、删除和改名都会推迟截止时间；掩码不含 `IN_MODIFY`，一直打开着写的文件到关闭时才触发一次。移动两端共用身份规划；碟目录连同父目录和兄弟碟一起扫。忙时保留待扫请求；运行中再次发生的变化交给下一轮。
- 连续拷贝的验收样本每次写入间隔小于 2 分钟，拷完后整张出现。暂停超过 2 分钟算作两次变化，期间可见已经写完的部分。可见性与整理资格分开，整理仍需成员安静满 60 秒且已确认。
- 待处理批次的目录互不相交。新事件原地并入目录最多的批次，不整份复制；已交给扫描的批次（`claimed`）不再改动，新事件带上它的内容另起一批，提交成功后只移除旧批次，运行中到达的事件因此不丢。
- 队列溢出时仍实时监听。最后一次溢出后等 10 秒（`overflowQuiet`），期间的多次溢出只重新核对一次目录注册、通知一次整根，再安静 2 分钟整根增量补扫。
- 网络共享（NFS、SMB/CIFS）使用单根定时增量。卸载、监听数到上限或未能挂全时也改为单根定时；这些非网络原因在该根后续全树扫描成功后重新探测，挂全即恢复实时。程序不调整主机限额。
- 注册前先核对名额：目录数取该根的 `library_directory_states` 行数，加上本进程其他根已占的目录数，与 `/proc/sys/fs/inotify/max_user_watches` 比较，留出 `max(10%, min(8192, 上限的一半))` 给同一用户的其他程序。不够就不创建监听、不遍历目录树，直接改为单根定时。
  后续全树扫描成功时只重算这次比较，仍不够就保持定时，不试注册；目录数和上限都没变时不重复记日志。读不到上限时直接注册。目录状态的行在签名失效后仍保留，但因诊断或静默期没留签名的目录没有行，估计会略偏小，此时仍可能注册到上限才降级，下次全树扫描补齐目录状态后再按名额判断。
- 降级记 INFO `library.scan.watch_fallback`（`root_id`、`reason`：`network_mount|registration_failed`）；名额不足归 `registration_failed`，另带 `directories`、`max_user_watches`。
- 单根间隔可设置为 15、60、240、720 或 1440 分钟，默认 60 分钟，与每日整点独立。所有扫描共享现有 schema 扫描锁；每日时段只由全库记录消费。局部和按根任务的扫描记录为 incremental/scheduled。程序退出时先收回 watcher 和计时器，再等待扫描 worker。

## 规则升级

启动恢复在整理工作者启动前比对 `scan_schedule.parser_version/grouping_version`。有启用根和成功全库扫描记录的旧库缺版本或任一版本变化时，登记一条 `upgrade` 全库增量扫描。它从登记时起就出现在活动扫描中，已有执行者持锁时在原锁上等待。调度器接手同一记录，界面可取消。只有成功的全库扫描在终态事务内记下实际版本。页面给升级记录标“升级后”，报告有等待文件时显示“等待写完 N 个文件”。
