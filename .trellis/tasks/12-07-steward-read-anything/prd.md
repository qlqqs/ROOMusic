# 管家只读诊断：数据库查询、程序现场与文件读取

## 目标

管家遇到界面和现有工具看不到原因的问题时（例如扫描停在 99%），能自己读到所需信息并说出原因，不再为每类问题单独加工具。
写入继续走现有路径：专用工具，加上 `find_api`/`call_api` 通用接口工具。不新增通用写入能力。

上级任务是 `12-07-steward-self-report`；兄弟任务 `12-07-steward-issue-report` 依赖本任务。

## 用户决定（2026-12-07）

- 不做能改任何东西的通用工具，但要做能读任何东西的。
- 范围：数据库、程序运行现场、音乐目录与实例数据目录都能读。
- 凭据仍然屏蔽：密码哈希、会话与访问令牌哈希、各类密文、实例密钥文件，只显示有没有值，不显示原值。
- 私人内容：所有人的对话消息正文和记忆正文屏蔽，只显示有没有值；状态、时间、用量、错误码可读；播放记录、歌单、收藏可读。
- 部署：发布的 compose 把部署目录只读挂到 `/deploy`，管家能读 `compose.yaml` 与 `.env` 原文（密钥样式的值屏蔽）；部署目录里的 `secrets/`、`postgres/`、`data/`、`backups/` 拒读。没挂时只用实际生效的环境变量。

## 背景事实

- 99% 是进度上限，扫描成功才到 100%（`backend/internal/library/scan_progress.go:123`）。到 99% 后，剩下的收尾步骤既不刷新进度，也不记日志。结束扫描要先排队拿曲库写锁（`pg_advisory_xact_lock`，`backend/internal/catalog/internal/writegate/gate.go:16`）；30 秒超时失败后，扫描记录仍是 running（`backend/internal/library/scanner.go:212-224`）。
- 现有诊断工具有三个：`get_system_status`、`get_disk_usage`、`list_recent_logs`。日志存在内存环里，共 1000 条，重启即丢（`backend/internal/platform/diagnostics/stewardtools/tools.go`）。
- 音乐目录已经能读：`list_library_directory`、`read_library_file`（`backend/internal/library/stewardtools/browse.go`）。本任务只补实例数据目录。
- ADR 0005 第 4 节第 2 条写明“没有 shell、任意 SQL 和任意路径入口”，第 3 节规定其他成员的私人内容和绝对路径不发给模型。本任务修订这两节。
- 所有部署（生产、NAS、smoke、开发、测试）都用自带的 PostgreSQL 容器，应用账号 `roomusic` 是超级用户。仓库里还没有用过数据库角色和 GRANT。
- 实例密钥文件在 `<数据目录>/steward/instance.key`（`backend/internal/app/steward.go:79`）。备份默认放在 `<数据目录>/backups`（`backend/internal/platform/config/backup.go:37`），内容是整库导出，含密码哈希。

## 需求

- R1 只读数据库查询：
  - 用独立的只读数据库账号执行，权限边界在账号上，不靠检查语句。
  - 能读 `pg_stat_activity`、`pg_locks` 等运行状态。
  - 凭据列和私人正文列只能通过屏蔽视图读到“有没有值”。
- R2 程序运行现场：goroutine 按调用栈归并，带等待时长；另给内存与连接池统计。
- R3 数据目录：
  - 能列目录，能读文本文件（至多 64 KiB）。
  - 非文本文件只给元数据，实例密钥文件不给内容。
  - 不能越出数据目录。
- R6 运行环境：程序实际生效的 `ROOMUSIC_*` 环境变量（密钥样式的值屏蔽）、挂载表（`/proc/self/mountinfo`：哪些目录挂上了、文件系统类型、是否只读）、运行身份（用户、组、权限能力），以及对指定路径的读写权限检查（只检查，不实际写入）。
- R7 部署目录：同 R3 的读法，读 `/deploy` 下的文件，按上面的拒读清单。
- R4 防漏：新增凭据样式的列，如果没有登记到屏蔽或放行清单，测试失败。
- R5 按用户决定修订 ADR 0005。

## 验收

- 只读账号：
  - 不能写入，不能改结构。
  - 用 `RESET ROLE`、`set_config('role', …)`、`SET SESSION AUTHORIZATION` 都拿不到更高权限。
  - 不能一次执行多条语句，超时生效。
- 屏蔽：直接查屏蔽表返回权限错误；查 `_masked` 视图只能看到 `*_present`。
- 锁等待：一个连接持有曲库写锁、另一个在排队时，管家用 `query_database` 能看到排队的连接、等待事件和等待时长。
- 运行现场：`get_runtime_snapshot` 能看到正在等待的 goroutine 和等待时长。
- 数据目录：`read_instance_file` 拒绝读 `steward/instance.key`、越界路径和指向外部的符号链接；读备份文件只返回元数据。
- 运行环境：环境变量里的密钥样式值被屏蔽；`/music` 的挂载与文件系统类型可见；对只读挂载的路径检查写权限，结果是不可写，且没有产生任何文件。
- 部署目录：能读 `/deploy/compose.yaml`，`.env` 中密钥样式的值被屏蔽；读 `/deploy/secrets/`、`/deploy/postgres/` 被拒绝；没挂 `/deploy` 时工具说明“未挂载部署目录”，其余照常。
- 生产只读验收：管家能查到扫描记录与 `pg_stat_activity`；查 `users` 报权限错误。

## 不做

- 不做通用写入，包括 SQL、shell 和文件。
- 不修 99% 收尾本身的问题（结束扫描失败后记录仍是 running）。这套工具上线后，交给管家查出来，再走问题报告。
- 不持久化日志，日志环仍在内存。

## 规划决定方式

人工确认：方案摘要交 qlqq 确认后再开始实施。

- 2026-12-07 qlqq 确认最终规划摘要（“开始实现”）。选定方式：人工确认；理由：涉及数据边界与 ADR 修订，须由用户拍板。
