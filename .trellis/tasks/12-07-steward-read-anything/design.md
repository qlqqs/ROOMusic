# 设计：管家只读诊断

## 1. 新增工具

五个管理员工具都只读，`Scope: read`，`Untrusted: true`，放在 `backend/internal/platform/diagnostics/stewardtools`，由 `backend/internal/app/steward.go:148` 现有位置注册。

| 工具 | 输入 | 输出 |
| --- | --- | --- |
| `query_database` | `sql`（单条语句），`limit`（默认 100，最多 500） | `columns`、`rows`、`truncated`、`row_count`、`elapsed_ms`；出错时返回 PostgreSQL 错误码和消息 |
| `get_runtime_snapshot` | `filter`（可选，按函数名或包名筛选调用栈），`limit` | 运行时长、goroutine 总数、按相同调用栈归并的组（数量、状态、最长等待时间、调用栈），内存统计，两个数据库连接池的统计 |
| `list_instance_directory` | `area`（`data` 或 `deploy`），`path`（区域内相对路径），分页 | 子项名称、类型、大小、修改时间 |
| `read_instance_file` | `area`，`path` | 文本文件返回至多 64 KiB 正文；其他文件只返回大小、修改时间、类型，图片另给尺寸 |
| `get_runtime_environment` | `paths`（可选，要检查权限的容器内路径，至多 10 个） | `ROOMUSIC_*` 等环境变量（密钥样式的值屏蔽）、挂载表、运行身份与权限能力、每个路径的存在性与读写权限 |

`MaxOutputBytes` 调到 256 KiB（`registry.go:71` 允许只读工具调高）。

音乐目录继续用现有的 `list_library_directory`、`read_library_file`，不重复做。

## 2. 数据库：只读账号

### 为什么不用应用账号加 `SET ROLE`

在应用账号（超级用户）的连接上执行 `SET LOCAL ROLE`，管家写的 SQL 可以用 `RESET ROLE` 或 `set_config('role', ...)` 切回超级用户。边界必须在连接身份上，所以另开一个用只读账号登录的连接池。

### 账号与权限（启动时同步，不写进迁移）

应用启动、迁移完成后，用应用账号执行一次幂等同步：

1. 账号名按数据库名和 schema 派生（`roomusic_read_<短哈希>`），同一集群上的多个实例、集成测试的多个 schema 互不冲突。`CREATE ROLE ... LOGIN` 遇到 `duplicate_object` 视为已存在。
2. 每次启动生成随机密码，`ALTER ROLE ... PASSWORD`，只放在内存里，不落盘、不进日志。
3. 账号属性：`NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT`，`default_transaction_read_only=on`，`statement_timeout=5s`，`idle_in_transaction_session_timeout=10s`，`CONNECTION LIMIT 2`。
4. 授予 `pg_read_all_stats`，能看到 `pg_stat_activity` 里所有连接的状态、等待事件和语句文本（语句只有 `$n` 占位，不含参数值）。`pg_locks` 本来所有人可读。
5. 对应用 schema：先撤销全部权限，再 `GRANT USAGE`，对“屏蔽表”以外的所有表和视图 `GRANT SELECT`。每次启动重算，新加的表自动可读。
6. 屏蔽表不直接授权，改为授权同名加 `_masked` 后缀的视图。视图保留其余列，屏蔽列替换成布尔列 `<列名>_present`。

视图是普通 schema 对象，用迁移创建（随整库备份、迁移往返测试一起走）；以后给屏蔽表加列要同步改视图，合同测试负责发现遗漏。
账号和授权不写进迁移：角色是集群级对象，迁移按 schema 重复执行，集成测试的并发 schema 会互相冲突；放在启动同步里，账号名可以带 schema 哈希。

### 屏蔽清单

清单写在 Go 代码里（`maskedColumns`），按表列出：

| 类别 | 列 |
| --- | --- |
| 凭据 | `users.password_hash`、`sessions.token_hash`、`steward_access_tokens.token_hash`、`steward_user_settings.key_ciphertext`/`search_key_ciphertext`、`curation_source_keys.ciphertext`、`subsonic_api_keys.ciphertext`、`subsonic_credentials.sealed`、`airplay_pairings.credentials_ciphertext`、`scrobble_lastfm_settings.custom_key`/`custom_secret`、`outbound_proxy_settings.password_ciphertext`，以及实现时按迁移全量核对补齐的其他密文、哈希、会话类列 |
| 私人正文 | `steward_messages.content`/`context`、`steward_memories.content`、`steward_conversations.title`、`steward_tool_calls.input`/`output` |

`steward_tool_calls` 的 `tool_name`、`status`、`error_code`、`duration_ms`，对话的 `mode`、`status`、`kind`、时间和用量都可读，足够查“哪次运行卡在哪个工具”。

### 防漏合同测试

测试从迁移后的库里读取所有列，列名匹配 `password|secret|token|cipher|sealed|credential|_key$|hash` 的必须出现在 `maskedColumns` 或一份逐条写明理由的放行表里（如 `content_hash`、`sort_key`、`key_hash`（艺人名归一化键）、`token_tail`）。以后新加的凭据列没登记，测试就失败。同一测试还核对：每张屏蔽表都有 `_masked` 视图，视图里没有屏蔽列，且屏蔽表的其余列在视图里都有。

### 执行

- 用 pgx 扩展协议执行，一次只能一条语句；不加任何语句前缀检查，安全靠账号权限。
- 每次查询在只读事务里执行，取至多 `limit + 1` 行判断是否截断。
- 单元格转成 JSON：`bytea` 显示为长度和十六进制前 32 字节，过长文本截到 2000 字符并标注。
- 权限错误（`42501`）原样返回，并在消息后附一句“屏蔽表请查询 `<表>_masked` 视图”。

## 3. 程序运行现场

- `runtime.Stack(buf, true)` 取全部 goroutine，按“状态 + 调用栈”归并计数，状态里的等待时间（如 `semacquire, 5 minutes`）解析出来，按等待时间和数量排序。
- 调用栈里的源码路径是构建机路径，不涉及实例目录；参数地址值去掉。
- 附带 `runtime.MemStats` 的常用项、`NumGoroutine`、应用池与只读池的 `sql.DBStats`。

## 4. 数据目录与部署目录

- 用 `os.OpenRoot(数据目录)` 打开，路径越界和符号链接逃逸由 `os.Root` 拒绝。
- 拒绝读取 `steward/instance.key`（列目录时显示存在和大小，不给内容）。
- 备份目录默认在 `<数据目录>/backups`（`backend/internal/platform/config/backup.go:37`）。备份是 `pg_dump` 自定义格式的二进制文件，按“非文本只给元数据”规则不读内容；整库备份里有密码哈希，这条规则不能放松。
- 文本判断：前 8 KiB 是合法 UTF-8 且没有 NUL。
- 输出只含区域内的相对路径。
- 部署目录：发布的 `compose.prod.yaml` 与 `deploy/nas/compose.yaml` 给 app 加一行 `- .:/deploy:ro`，并设 `ROOMUSIC_DEPLOY_DIR: /deploy`。目录不存在时 `area=deploy` 返回“未挂载部署目录”。拒读部署目录下的 `secrets/`、`postgres/`、`data/`、`backups/`（前两个是凭据和数据库文件，后两个已由 `data` 区域和备份工具覆盖）。
- `.env` 与 compose 文件按行处理：`KEY=VALUE` 和 YAML 映射中，键名匹配 `PASSWORD|SECRET|TOKEN|KEY|CREDENTIAL` 的值替换成 `[redacted]`。

## 4a. 运行环境

- 环境变量：读取进程环境，只列 `ROOMUSIC_*`、`TZ`、`PUID`、`PGID` 等与部署相关的键；值经同一屏蔽规则和 `Redactor` 的网址凭据规则处理。
- 挂载：解析 `/proc/self/mountinfo`，给出挂载点、文件系统类型、只读与否、来源（宿主机路径按 mountinfo 原样给出，不再脱敏，按用户决定可读）。
- 身份：`/proc/self/status` 的 Uid、Gid、Groups、CapEff（解析成能力名）。
- 权限检查：`unix.Access`（`R_OK`、`W_OK`、`X_OK`），不创建文件。

## 5. ADR 0005 修订

- 第 4 节第 2 条“没有 shell、任意 SQL 和任意路径入口”改为：没有 shell 和任何写入型通用入口；只读 SQL 以独立只读账号执行，只读文件限于音乐目录、数据目录与部署目录。
- 第 3 节：数据库内容（含绝对路径、其他成员的播放记录与歌单）对管理员的管家可读；凭据与对话、记忆正文屏蔽。
- 第 7 节：增加剩余风险“管理员的管家能读到整库的非屏蔽内容，并发给其模型服务商”。
- 决策记录加 2026-12-07 条目。

## 6. 回滚

功能在启动同步与工具注册两处，去掉注册即停用；只读账号留在库里无害，可在下个版本的启动同步中 `DROP ROLE`。迁移只新增视图，down 迁移删除视图，不动数据。
