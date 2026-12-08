# 网页恢复备份：技术设计

## 1. 总体流程

```
网页确认 ──POST restore──▶ 校验、写恢复请求（备份目录状态文件）──▶ 202
                                     │
                                     ▼
                         触发有序停机（main.go 现有流程）
                                     │
                                     ▼
                     syscall.Exec 重新执行自身（失败则 exit 1，由容器重启）
                                     │
                                     ▼
启动：config → backups.RunPendingRestore（在 openDatabase/迁移之前）
        │ 无请求 → 跳过
        │ 有请求 → 等连接清空 → 安全备份 → 重建 → 导入 → 校验
        │          失败且已改动 → 用安全备份再恢复（不再做安全备份）
        │          退回也失败 → 标记 blocked，exit 1
        ▼
openDatabase（按需升级结构）→ 正常启动 → 概览带 last_restore
```

选择“下次启动、迁移之前执行”的理由：

- 运行中的应用持有连接池、扫描、播放、管家等大量连接；现有停机流程已能把它们全部有序关闭，复用即可，不在运行态里逐个暂停模块。
- 迁移之前执行，旧备份恢复后由正常的启动迁移升级结构（升级前照常自动备份），与 CLI 恢复后 `up` 的行为一致。
- 请求持久化在备份目录：`exec` 失败、容器被重启、进程中途崩溃，下一次启动都能接着处理。
- 重启用 `syscall.Exec` 而不是依赖重启策略：用户没配重启策略（部分 NAS 图形界面）时也能回来；生产 `unless-stopped` 与 `make dev` 退避重启作为 `exec` 失败的兜底。Go 的套接字默认带 close-on-exec，旧连接随 `exec` 关闭。

## 2. 恢复状态文件（备份目录 `.roomusic-restore-state.json`）

现有备份状态文件 `.roomusic-backup-state.json`（`backend/internal/backup/state.go:12`）不改。恢复状态单独放一个文件，旧版本不认识它、也不会读，降级无影响：

```json
{
  "version": 1,
  "name": "roomusic-20261201-030000-uploaded.dump",
  "requested_at": "…", "actor_id": "…",
  "phase": "requested | restoring | finished | blocked",
  "safety_backup": "roomusic-…-pre-restore.dump",
  "result": "restored | failed | rolled_back",
  "reason": "connections | safety_backup | permission | invalid_backup | newer_version | restore | rollback_failed",
  "finished_at": "…"
}
```

- 文件不以 `.roomusic-` + `.partial.` 结尾，不会被 `cleanPartials` 误删；读取限长、字段校验同现有状态文件。
- 阶段转换（每次写入都走现有的临时文件 + rename + 目录 fsync）：
  - 网页请求：写 `requested`。已有 `requested`/`restoring` 时拒绝（409 `restore_pending`）。
  - 启动处理 `requested`：先校验与连接检查（失败 → `finished/failed`，数据库未改动）；安全备份成功后写 `restoring` + `safety_backup`，再动数据库。
  - 启动时遇到 `restoring`（上次中途崩溃）：直接按“已改动后失败”处理，走退回。
  - 成功 → `finished/restored`；改动后失败且退回成功 → `finished/rolled_back`；退回失败 → `blocked`。
  - `blocked`：每次启动都在迁移前拒绝，日志输出 `docker compose run --rm app restore <safety_backup>`，exit 1。CLI `restore` 成功后清除为 `finished/restored`（CLI 复用同一状态写入）。

## 3. backup 包改动

- `restore.go` 拆分：
  - `InspectBackup(ctx, name) (BackupInspection, error)`：只读文件——`verify`、`archiveMigrations`、从 `pg_restore --list` 头部取 “Archive created at” 作为备份时间、大小；`NewerVersion = 备份迁移 > postgres.LatestMigrationVersion()`。预览接口与恢复请求都用它，不连库做重建权限检查以外的事。
  - 预览再查一次当前库：`current_migrations`、用户是否有建库权限（复用 `PrepareRestore` 里的查询）。
  - `PrepareRestore` 保持给 CLI 和启动路径用；启动路径的连接检查改为最多等待 30 秒（每秒重查），等旧进程连接在服务端退出；仍有连接则 `failed/connections`。
  - `Restore` 增加不做安全备份的变体，供退回使用（退回用的文件就是安全备份本身）。
- `RunPendingRestore(ctx) error`：§1、§2 的启动处理；数据库尚未就绪时按 `openDatabase` 相同的方式等待。返回非 nil 表示必须退出（blocked）。
- 新来源 `SourceUploaded`，文件名后缀 `-uploaded`；`FileNamePattern`、`parseName`、`fileName`、`validSource` 同步；时间戳用上传完成时刻，文件 mtime 即上传时间，自动清理按它计算。降级到旧版本后，旧程序不认识 `-uploaded`，这些文件不显示、不被清理、仍在磁盘上。
- 上传会话（内存，单进程）：
  - 建立：声明 `size_bytes`（>0），检查目录可写与剩余空间（`statfs` 可用 ≥ 声明大小），建 `.roomusic-upload-<id>.partial.dump`（命中现有 `partialPattern`，由 `cleanPartials` 清理过期残留）。同时只允许一个上传会话，已有会话时 409 `backup_upload_busy`。
  - 分块：`offset` 必须等于已写长度，单块 ≤ `upload.MaxChunkSize`（32 MB，直接引用常量），累计不超过声明大小。
  - 完成：长度相等 → `verify`（`pg_restore --list`）→ fsync → `publish` 为 `roomusic-<ts>-uploaded.dump`；校验失败删除临时文件，返回 `invalid_backup`。
  - 取消或 30 分钟无新块：删除临时文件、释放会话。

## 4. 接口（均在 `backend/internal/backup/httpapi`）

| 方法与路径 | 说明 |
| --- | --- |
| `GET /api/v1/system/backups/{name}/restore` | 预览。200 `{name, created_at, size_bytes, backup_migration, current_migration, blocked_reason}`；`blocked_reason` 为 `null`、`newer_version`、`permission`。文件不可用 422 `invalid_backup`，不存在 404。 |
| `POST /api/v1/system/backups/{name}/restore` | 同源 + 管理员。重新 Inspect；`blocked_reason` 非空 409；备份进行中 409 `backup_busy`；已有待处理恢复 409 `restore_pending`。写 `requested` 后返回 202 `{requested_at}`，响应写出后触发重启。 |
| `POST /api/v1/system/backups/uploads` | 同源 + 管理员。`{size_bytes}` → 201 `{id, chunk_size}`；空间不足 507 `insufficient_storage`。 |
| `PUT /api/v1/system/backups/uploads/{id}?offset=N` | 原始字节，`MaxBytesReader` 限 32 MB。204；偏移不符 409 `offset_mismatch`。 |
| `POST /api/v1/system/backups/uploads/{id}/complete` | 200 返回 `File`（来源 `uploaded`）；不可用 422 `invalid_backup`。 |
| `DELETE /api/v1/system/backups/uploads/{id}` | 204。 |

- 概览 `Overview` 增加 `last_restore`：`null` 或 `{name, requested_at, finished_at, result, reason}`（`phase` 为 `finished` 时给出）。
- `migration` 字段用 `{version, rows}`，与 CLI 的 `MigrationSummary` 一致。
- 重启触发：`httpapi.New` 增加 `requestRestart func()` 参数；`main.go` 传入“置重启标记 + `stopApplication()`”的闭包。HTTP 关闭用 `server.Shutdown`，202 响应会先写完。
- 管家：备份工具（`backend/internal/backup/stewardtools`）不新增恢复；列表里出现 `uploaded` 来源要能正常解码与显示。新增路由登记进 `steward/apitools/exclusions.go`（管家不能调用）。

## 5. main.go

- `RunPendingRestore` 放在 `backup.NewService` 之后、`openDatabase` 之前；返回错误时记日志并 `os.Exit(1)`。
- 停机流程末尾：若重启标记已置，`database.Close()` 之后 `syscall.Exec(os.Executable(), os.Args, os.Environ())`；失败则记日志 `os.Exit(1)`。
- `defer reader.Close()` 等不会在 `exec` 前执行，依赖 close-on-exec 与 §3 的 30 秒连接等待。

## 6. 前端（`frontend/src/features/system`）

界面以 `research/ui-mockup.html` 为准（D6、D7），下列条目是行为要点。

- 行“⋯”菜单首项“恢复…”；区头“上传”图标按钮（带提示与读屏名），也可把文件拖到备份文件卡片上；上传进度作为列表首行（文件名、计量条、百分比、取消）。
- 恢复确认框：打开即请求预览，加载中显示占位；展示备份时间、大小，三条说明（R3）；`blocked_reason` 非空时说明原因、按钮不可用。
- 上传完成：刷新列表，自动打开该文件的恢复确认框。
- 提交恢复：202 后显示全屏等待层（“正在恢复数据库，完成后自动刷新”），每 2 秒请求 `/readyz`；就绪时，见到过失败、或概览里这次恢复已有 `finished_at`（或返回 401）就整页刷新，60 秒仍未确认也刷新。验收发现小库重启一两秒就完成，单靠“先失败再成功”常要等满 60 秒。提交前把 `requested_at` 存 `sessionStorage`。
- 刷新后（管理员进入应用时）读概览 `last_restore`：`requested_at` 与存的值一致时弹顶部提示（成功 / 失败已退回 / 失败未改动），然后清掉存值。备份状态区常驻显示最近一次恢复的时间、文件和结果。
- 来源标签增加“上传”；管家工具标签同步。文案中英双语，遵循 `ui-copy-guidelines`。

## 7. 文档与规范

- `deploy/production/README.md` §4 “恢复”：先写网页恢复（列表、上传），命令行作为应用起不来时的备用；写明 blocked 时的处理。
- `README.md` 功能行加“网页上恢复和上传备份”。
- `.trellis/spec/backend/backup-management-contracts.md` 增加恢复、上传、恢复状态文件的合同；`frontend` 相关规范按需补充。
- 发版注意追加：降级后旧版本看不到上传的备份（文件仍在磁盘上）。

## 8. 风险

- 大库恢复时间长：等待层不设超时，只持续轮询；容器健康检查只标记不健康，不会杀进程。
- 当前数据库用户没有建库权限（外接自建 PostgreSQL）：预览即给出 `permission`，按钮不可用。
- 其他客户端（例如手工 psql）占着连接：30 秒后放弃，未改动数据库，结果为失败（原因 `connections`），应用照常启动。
