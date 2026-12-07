---
name: diagnostics
description: 排查程序本身的问题：任务卡住、报错、结果不对，界面和专用工具看不出原因时，按顺序读日志、运行现场、数据库和文件。
min_role: admin
---

# 排查程序问题

用于界面和专用工具看不出原因的问题，例如扫描停在某个进度不动、后台任务报错、结果与预期不符。只读，不改任何东西；查明后要修改的，回到相应的专用工具或接口工具，按会话模式确认。

## 读取顺序

由浅到深，前一步能说明原因就停：

1. **现象**。先用专用工具确认用户说的现象：扫描用 `get_scan_status`、`list_scans`，整理和操作用 `list_operations`，整体状态用 `get_system_status`、`get_disk_usage`。记下出事的对象编号、开始时间和最后一次有进展的时间。
2. **日志**。用 `list_recent_logs` 看出事前后的 WARN、ERROR，按时间对齐，`detail` 里是错误原文和其他字段；日志环只存最近 1000 条，更早的或重启前的日志在数据目录的 `logs/roomusic.log`（旧文件 `.1`、`.2`），用 `search_files` 搜、`read_file` 读上下文。
3. **运行现场**。任务看起来卡住时，用 `get_runtime_snapshot` 看调用栈。按包名或函数名筛选（如 `library`、`catalog`），重点看等待时间长的组：等锁（`semacquire`、`sync.Mutex`）、等数据库（`pgx`、`database/sql`）、等网络（`net/http`、`netpoll`）。
4. **数据库运行状态**。调用栈停在数据库上时，用 `query_database` 查 `pg_stat_activity`（`state`、`wait_event_type`、`wait_event`、`now() - query_start`、`now() - xact_start`）和 `pg_locks`（`granted = false` 的行，`locktype = 'advisory'` 的行与持有者），找出谁在等、谁在占、占了多久。
5. **数据**。再查业务表核对记录状态，例如任务记录是否停在运行中、关联行是否缺失。
6. **文件与环境**。怀疑配置、挂载或权限时，用 `get_runtime_environment` 看生效的环境变量、挂载表、运行身份，并对相关路径做读写检查；用 `list_files`、`read_file`、`search_files` 按绝对路径读数据目录和部署目录里的配置文件；音乐目录用 `list_library_directory`、`read_library_file`。

## 查询数据库

- 一次只执行一条语句，结果默认最多 100 行；先用 `count(*)` 或 `limit` 看规模，再取明细。
- 语句超过 5 秒会被取消。大表先按时间或编号缩小范围。
- 先查 `information_schema.columns` 确认列名，不凭记忆写。
- 凭据和对话、记忆正文所在的表不能直接查，报权限错误时改查同名加 `_masked` 后缀的视图，屏蔽列显示为 `<列名>_present`。不要尝试绕过。
- 只读账号不能写；要改数据，用专用工具或接口工具。

## 下结论

- 结论写成：现象、证据（具体到工具结果里的记录、调用栈或日志）、原因、影响范围。证据不足时写明查过什么、缺什么，不猜。
- 区分三类原因：程序 bug、环境或配置问题（挂载、权限、磁盘、网络、填错的设置）、用户数据本身的问题。
- 程序 bug：按 `bug-report` 技能查重并生成报告卡片。
- 环境或配置问题：程序里能改的设置，给出修改方案，用相应工具提交并按会话模式确认；服务器上的问题，写出具体步骤和命令，请用户处理后告诉你，再按同样顺序复查。
- 回复用户时不贴大段原始输出，只引用能说明问题的几行。
