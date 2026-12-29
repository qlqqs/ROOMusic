# 备份管理合同

> 来源任务：`.trellis/tasks/archive/2026-11/11-06-settings-page-and-user-menu`（`design.md` §1、§1b、§1c）。备份的生成、调度、校验与恢复见
> [部署环境与 CI 合同](./deployment-environment-contracts.md)“环境与资产”。

## 1. 范围与触发

- 管理员在“设置 › 备份”删除单份或多份备份，并设置自动清理规则（保留天数、保留份数）。
- 触发：新增三个写接口、Overview 增加 `retention` 字段、备份目录新增规则文件。改动这些接口、规则文件格式或清理算法时更新本文件。

## 2. 接口签名

| 方法与路径 | 说明 |
| --- | --- |
| `DELETE /api/v1/system/backups/{name}` | 单删；200 返回最新 `Overview` |
| `POST /api/v1/system/backups/deletions` | 批量删；体 `{"names": [...]}`，1–500 个 |
| `PUT /api/v1/system/backups/retention` | 保存规则；体 `{"keep_days", "keep_count", "confirm"}` |
| `GET /api/v1/system/backups` | 现有接口；`Overview` 多 `retention` |

三个写接口都先 `RequireSameOrigin` 再 `RequireAdmin`（跨源的匿名请求得到 403 `origin_*` 而不是 401）。Service 入口：
`DeleteBackup(ctx, name, actorID)`、`DeleteBackups(ctx, names, actorID)`（`files.go`），`SaveRetention(ctx, rule, confirm, actorID)`、`retain()`（`retention.go`）。

## 3. 合同

- **文件安全**：名字先过 `FileNamePattern` 白名单，再经 `os.OpenRoot(备份目录)` + `root.Lstat`；不是普通文件（符号链接、目录、FIFO）一律按不存在处理，链接与目标都不动。
  `.partial` 临时文件、状态文件、规则文件的名字不匹配白名单，删不到。
- **批量响应**：`{"deleted": [...], "missing": [...], "failed": [...], "overview": {...}}`，每个名字（去重后、保持请求顺序）恰好进一个名单；
  `missing`（不合规、不存在、非普通文件）按成功处理；部分或全部失败仍是 200。
- **规则**：`Retention{keep_days *int (1–3650), keep_count *int (1–1000)}`，`null` 表示不限；两项都是上限。
- **规则文件**：备份目录里的 `.roomusic-backup-retention.json`（`{"version": 1, "keep_days", "keep_count", "saved_at"}`，0600，临时文件 + rename 原子替换）。
  不放数据库：恢复数据库不会把规则改回旧值；迁移前备份时新表可能还没建。不存在时有效规则是 `{keep_days: ROOMUSIC_BACKUP_KEEP_DAYS, keep_count: null}`。
  文件损坏（JSON 错、版本错、缺键、超范围、超 4096 字节、非普通文件）时**不回退**环境变量：Overview 的 `retention` 为 `null`，自动清理跳过并记 `backup.retention_unreadable`。
- **清理算法** `retentionPlan(files, rule, now)`：文件按新到旧；第一份永远保留；其余“严格早于 now − N 天”或“下标 ≥ M”任一成立就删；所有来源一起计。
  `retain()` 与 `SaveRetention` 共用它，并由 `retentionMu` 串行；与手动删除、CLI 进程不加锁，`ENOENT` 静默跳过。
- **清理时机**：每次导出前（取得备份锁、确认目录与工具可用之后）和备份或上传成功后各调用一次 `retain()`。只在成功后清理时，磁盘写满会让备份一直失败、过期文件一直不删。
  因此导出失败时过期文件也已删除，最新一份仍在。恢复前备份在导出前的那次清理里另外保留正要恢复的文件：这次备份失败时恢复不会进行，不能先把它删掉。
- **导出前的空间检查** `checkExportSpace`：清理之后、建临时文件之前，备份目录所在文件系统的可用空间低于最近一份备份大小的 1.5 倍时直接失败，阶段 `pg_dump`、原因 `disk_full`，与导出中途写满相同。
  最近一份只算本库导出的备份，不算上传的（可能来自别的库，大小没有参考价值）；没有这样的备份时不检查。恢复前备份遇到没有迁移记录的库（上次命令行恢复失败后清空的库）也不检查，否则空间不宽裕时无法用恢复前备份还原。
  与上传共用 `Service.hasSpace`，测试可替换。
- **保存语义（D6）**：在同一临界区内算计划；计划非空且 `confirm` 不是 `true` 时返回 `{"confirmation_required": true, "deletions": n}`，
  **不写规则文件、不删任何文件**；否则写规则文件，再按那一刻的计划清理，返回 `{"confirmation_required": false, "deleted", "failed", "overview"}`。
  确认后的实际删除数可能与确认框里的数不同，以响应为准。
- **日志**：`backup.deleted`（`file`、`actor_id`）、`backup.delete_failed`（`file`、`reason`）、`backup.retention.saved`（`keep_days`/`keep_count`，不限记 `unlimited`，`actor_id`）、
  `backup.retention.deleted`（`file`、`trigger`=`backup`|`saved`，导出前与成功后都记 `backup`）、`backup.retention_failed`、`backup.retention_unreadable`。不进“操作记录”。

## 4. 校验与错误矩阵

| 情形 | 结果 |
| --- | --- |
| 未登录 / 无 Origin / 跨源 / 非管理员 | 401 `unauthorized` / 403 `origin_required` / 403 `origin_forbidden` / 403 `forbidden`，不删任何文件、不改规则 |
| 单删：名字不合规、不存在、非普通文件、目录不存在 | 404 `backup_not_found` |
| 删除或写规则时文件系统报错（不可写、只读） | 503 `backup_directory_not_writable`（批量时进 `failed`，仍 200） |
| 批量：非数组、空、超过 500、含 `null` 或非字符串 | 400 `invalid_input` |
| 保留规则：缺 `keep_days`/`keep_count` 键、`0`、`3651`、`1001`、`1.5`、`"3"`、`confirm` 非布尔 | 400 `invalid_input`；JSON 不合法 400 `invalid_json` |
| 请求已取消（读 Overview 失败） | 503 `database_unavailable` |

## 5. 正确、基准与错误案例

- 正确：规则“30 天 / 3 份”，保存时先回 `confirmation_required`，用户确认后带 `confirm: true` 重提，只剩最新 3 份。
- 基准：从未保存规则，行为与 0.1.0 相同（只按 `ROOMUSIC_BACKUP_KEEP_DAYS` 天清理）。
- 错误：规则文件损坏时退回环境变量——设过“不限”的管理员会被按 14 天删备份。

## 6. 必需测试

- 单元（`backend/internal/backup/deletion_test.go`、`retention_test.go`）：非法名与链接 / 目录 / FIFO 原物仍在；去重保序与三名单；`retentionPlan` 的天数边界、份数、不限、最新一份；导出前清理（含导出失败、正要恢复的文件）与空间检查的边界；规则文件损坏的各形态不回退且跳过清理；未确认时规则文件与备份都不变。
- 集成（`backend/internal/app/system_api_integration_test.go`）：三接口的授权 / 来源矩阵且文件不变；路径安全；校验矩阵；重启（新 Service 读同一目录）与真实数据库恢复后规则不变；非 root 时不可写 503（root 跳过）。
- 样本：`system/backup-deleted`、`backups-deleted`、`retention-confirmation-required`、`retention-saved`、`retention-saved-unlimited`，`errors/backup-deletions-invalid`、`backup-retention-invalid`。

## 7. 错误与正确写法

#### 错误

```go
// 先预览、再单独保存：两次请求之间来了新备份，预览说删 0 份，保存时却删了一份，用户没确认过。
plan := preview(rule); /* …返回前端… */ save(rule); applyRetention(currentPlan())
```

#### 正确

```go
s.retentionMu.Lock()
plan := retentionPlan(files, rule, s.now())
if len(plan) > 0 && !confirm {
	return RetentionResult{ConfirmationRequired: true, Deletions: len(plan)}, nil // 什么都不改
}
// 写规则文件，再按这一刻的 plan 清理
```

## 8. 网页恢复与启动

以下路径相对于 `/api/v1/system/backups`。六个接口均要求管理员，五个写接口先校验同源。六个路由全部登记到管家排除表，并同步路由清单。

| 方法与路径 | 成功响应 |
| --- | --- |
| `GET /{name}/restore` | 200，含 `name`、`created_at`、`size_bytes`、`backup_migration`、`current_migration`、`blocked_reason` |
| `POST /{name}/restore` | 202 `{"requested_at":"…"}`，写出响应后触发有序停机与进程重启 |
| `POST /uploads` | 体 `{"size_bytes":正整数}`，201 `{"id":"…","chunk_size":33554432}` |
| `PUT /uploads/{id}?offset=N` | 原始分块字节，204 |
| `POST /uploads/{id}/complete` | 200，已发布的 `File{name, source, created_at, size_bytes}` |
| `DELETE /uploads/{id}` | 204，取消会话并删除临时文件 |

- 网页只接受白名单中的普通文件。预览的创建时间取自 `pg_restore --list` 的归档头。迁移摘要为 `{version, rows}`，来自归档内的 `public.schema_migrations` 和当前数据库。时间以 UTC 的 RFC 3339 格式返回。预览的 `blocked_reason` 为 `null`、`newer_version` 或 `permission`。后者涵盖权限不足和维护库不可作为恢复目标。
- 确认时重新检查文件、版本与权限，后台或 CLI 备份持锁时返回 409 `backup_busy`，已有请求时返回 409 `restore_pending`。请求写入备份目录后，当前进程关闭新备份入口，再关闭 HTTP 与数据库，通过 `syscall.Exec` 重新执行自身；内置库模式下先停止内置数据库再重新执行，新进程重新启动它（ADR 0015）。
- 备份目录的 `.roomusic-restore-state.json` 是独立的版本 1 状态文件。0600 临时文件写入后 fsync，rename 原子替换，再 fsync 目录；只读取普通文件，上限 64 KiB。阶段、结果、原因、文件名和时间须有效。状态文件不可读或无法持久化时停止启动，以免迁移覆盖现场。
- 状态字段为 `version`、`name`、`backup_created_at`、`actor_id`、`requested_at`、`phase`、`safety_backup`（文件名，未生成时为 `null`）、`result`、`reason`、`finished_at`。新请求写 `requested`，同时将本次请求预览中的 `created_at` 保存为 `backup_created_at`。启动在迁移和监听 HTTP 前处理请求。进程内重启也等待 PostgreSQL 可连接，每次探测限时 3 秒，失败后隔 2 秒重试；取消启动会保留原阶段。校验文件，检查建库权限，每秒重查其他客户端连接，最多等 30 秒；检查的期限比等待晚 10 秒，否则两者同时到期时会把 `connections` 误记成 `restore`。完成安全备份后先持久化 `restoring` 和安全备份名，再删除旧库。
- 成功记 `finished/restored`。改库前失败记 `finished/failed`；原因可为 `connections`、`safety_backup`、`permission`、`invalid_backup`、`newer_version` 或 `restore`。改库后失败，或启动时读到 `restoring`，使用安全备份直接重建（包括目标库已删除的情形）；成功记 `finished/rolled_back`、原因 `restore`。退回失败写 `blocked/failed`、原因 `rollback_failed`。此后每次启动都在迁移前退出，日志给出 `docker compose run --rm app restore <safety_backup>`（内置库模式下前面带 `docker compose stop app && `，因为运行中的应用持有数据目录锁）。人工恢复须输入数据库名确认，复用已有安全备份。这次人工操作没有新生成的安全备份，完成记录的 `safety_backup` 为 `null`。导入及核验成功后才以 `actor_id=cli` 和实际使用的文件名写入 `finished/restored`，`backup_created_at` 取此次命令行恢复所用归档内的创建时间。
- 导入用 `pg_restore --exit-on-error --jobs=min(4, GOMAXPROCS)`，归档路径为 `/proc/self/fd/0`，标准输入就是确认时已打开的文件。并行的各个进程经它各自重开同一个文件，归档在确认后被删除或替换不影响导入；标准输入不能是管道。
  把工具包一层（如经 `docker run -i` 转发）时，包装要先把归档落成工具所在环境里的普通文件。旧库迁移（`RestoreLegacy`）走同一条路径。
- 导入不在一个事务里，中途失败会留下部分数据，所以重新导入前一律重建数据库：网页恢复的退回和用恢复前备份的命令行恢复都经 `rebuild` 先 `DROP` 再 `CREATE`。命令行恢复没有自动退回，导入失败或被中断后把目标库重建为空库，避免应用在缺数据、索引或约束的库上启动；清空失败记 `backup.restore.clear_failed`。
- 概览的 `last_restore` 只在 `finished` 时返回 `{name, backup_created_at, requested_at, finished_at, result, reason, safety_backup}`；其余情况为 `null`。“最近恢复”使用 `backup_created_at`（UTC，RFC 3339）显示备份时间，上传的备份也使用归档内的时间。成功时 `reason` 为 `null`。网页“撤销”使用 `safety_backup` 指定的文件重新打开恢复确认。网页返回的 `requested_at` 与状态里的值一致，可用于关联等待中的请求。
- 网页等待页不能只靠“先见到 `/readyz` 失败、再见到就绪”判断重启完成：小库重启只要一两秒，2 秒一次的探测常常碰不到停机。就绪后再读概览（`session: "none"`，不触发登出）：`last_restore.requested_at` 等于本次请求且 `finished_at` 非空，或返回 401（库已换成备份里的样子，会话不在了），都按完成处理并刷新；60 秒仍未确认时也刷新。

## 9. 备份上传

- 每进程一个上传会话，随机 ID；建会话时检查 `statfs` 的可用空间。临时文件为 `.roomusic-upload-<id>.partial.dump`。未发布的文件不出现在列表。过期或取消时删除文件，进程异常退出后由现有的 24 小时临时文件清理规则处理。
- 每块必须非空、最多 32 MiB、与已接收偏移一致，累计长度不得超过声明值。完整接收当前块后才推进偏移，传输中断可按原偏移重试。连续 30 分钟无新块则会话过期。
- 完成时核对总长度、归档头和有效的 ROOMusic 迁移记录，校验失败删除文件。发布文件名为 `roomusic-<时间>-uploaded.dump`，来源 `uploaded`；列表下载、删除和保留规则使用上传完成时间，预览仍显示归档创建时间。上传文件参与保留份数与天数计算；上传成功不会推迟下一次数据库备份。旧版本忽略这些文件。
- 信任边界（2026-12-20）：上传的备份经网页恢复时，与其他恢复一样由应用的数据库账号执行 `pg_restore`，内置库模式下这是内置超级用户。
  归档里的内容（函数、触发器、扩展等）因此以超级用户身份进入数据库，能读写整个实例乃至主机上数据库进程可及的文件。
  这是接受的设计：管理员等同主机所有者，本来就能登记任意目录、配置插件和模型端点。只把管理员身份给信任的人；
  不改为非超级用户角色执行，因为那要迁移已安装的实例。

| 错误情况 | 接口响应 |
| --- | --- |
| 文件不存在或名字非法、文件无效 | 404 `backup_not_found`、422 `invalid_backup` |
| 网页恢复版本过新、无建库权限 | 409 `newer_version`、409 `permission` |
| 备份进行中、恢复请求已提交 | 409 `backup_busy`、409 `restore_pending` |
| 上传会话忙、会话不存在或过期 | 409 `backup_upload_busy`、404 `backup_upload_not_found` |
| 空间不足、备份目录不可写 | 507 `insufficient_storage`、503 `backup_directory_not_writable` |
| 分块超过上限、偏移不匹配 | 413 `chunk_too_large`、409 `offset_mismatch` |
| 未收齐即完成、大小或偏移无效 | 409 `upload_incomplete`、400 `invalid_input` |
| 请求 JSON 不合法、应用未提供重启回调 | 400 `invalid_json`、503 `restart_unavailable` |
