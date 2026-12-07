---
name: diagnostics
description: 排查程序本身的问题：任务卡住、报错、结果不对、页面显示异常，界面和专用工具看不出原因时，按顺序读日志、浏览器端记录、运行现场、数据库和文件，必要时现场检查用户开着的页面。
min_role: admin
---

# 排查程序问题

用于界面和专用工具看不出原因的问题，例如扫描停在某个进度不动、后台任务报错、结果与预期不符、页面上显示“无法加载”“无法识别”。只读，不改任何东西；查明后要修改的，回到相应的专用工具或接口工具，按会话模式确认。

## 读取顺序

由浅到深，前一步能说明原因就停：

1. **现象**。先用专用工具确认用户说的现象：扫描用 `get_scan_status`、`list_scans`，整理和操作用 `list_operations`，整体状态用 `get_system_status`、`get_disk_usage`。记下出事的对象编号、开始时间和最后一次有进展的时间。
2. **浏览器端**。用户说的是页面上看到的问题（报错提示、加载失败、按钮没反应、播放不了、显示不对）时，先按下一节查浏览器端记录，再回到后端。
3. **日志**。用 `list_recent_logs` 看出事前后的 WARN、ERROR，按时间对齐，`detail` 里是错误原文和其他字段；日志环只存最近 1000 条，更早的或重启前的日志在数据目录的 `logs/roomusic.log`（旧文件 `.1`、`.2`），用 `search_files` 搜、`read_file` 读上下文。
4. **运行现场**。任务看起来卡住时，用 `get_runtime_snapshot` 看调用栈。按包名或函数名筛选（如 `library`、`catalog`），重点看等待时间长的组：等锁（`semacquire`、`sync.Mutex`）、等数据库（`pgx`、`database/sql`）、等网络（`net/http`、`netpoll`）。
5. **数据库运行状态**。调用栈停在数据库上时，用 `query_database` 查 `pg_stat_activity`（`state`、`wait_event_type`、`wait_event`、`now() - query_start`、`now() - xact_start`）和 `pg_locks`（`granted = false` 的行，`locktype = 'advisory'` 的行与持有者），找出谁在等、谁在占、占了多久。
6. **数据**。再查业务表核对记录状态，例如任务记录是否停在运行中、关联行是否缺失。
7. **文件与环境**。怀疑配置、挂载或权限时，用 `get_runtime_environment` 看生效的环境变量、挂载表、运行身份，并对相关路径做读写检查；用 `list_files`、`read_file`、`search_files` 按绝对路径读数据目录和部署目录里的配置文件；音乐目录用 `list_library_directory`、`read_library_file`。

## 浏览器端的问题

每个登录用户的页面都在记录，保留 30 天，用 `query_database` 查三张表：

- `client_diagnostic_pages`：一行一个标签页。`page_id`、`user_id`、`started_at`、`last_seen_at`、`frontend_build`（页面加载的前端产物）、`backend_version`、`user_agent`、`origin`（页面的访问地址）、`origin_trusted`（这个地址是否被实例信任）、`environment`（JSON：浏览器、屏幕、语言、时区、`build_match` 等）。
- `client_diagnostic_events`：`page_id`、`user_id`、`occurred_at`、`kind`、`route`（页面路径）、`request_id`、`status`、`data`（JSON）。`kind` 的含义：
  - `request`：失败的请求（`data.outcome` 为 `failed`、`network_error`、`timeout`、`invalid_response`），带 `url`、`response_headers`、`response_body`、`request_body`；`invalid_response` 另有 `reason` 与 `decode_path`（页面解不开的字段）。
  - `request_summary`：成功请求按 60 秒合并的计数与耗时。
  - `stream`：事件流的打开、断开与原因。
  - `error`、`console`：脚本错误与调用栈、控制台的错误与警告。
  - `resource`、`media`：图片、脚本、样式加载失败；音频的错误、卡顿与状态。
  - `action`：页面切换、点击（按钮的读屏名）、对话框、页面隐藏与显示。
  - `notice`：用户在页面上看到的报错与提示文字，`request_id` 指向对应的请求。
  - `environment`：环境快照与变化；`build_match = false` 表示页面停在升级前的旧版本，让用户刷新。
  - `dropped`：浏览器或服务器因数量上限丢掉的条数。
- `client_diagnostic_probes`：现场检查的审计记录。

查法：

- 用户给了错误编号（`web-` 开头）时，按 `request_id` 查，`notice` 和 `request` 两类都会有。
- 没有编号时，先在 `users` 的可读列里找到用户，再按 `user_id` 和时间取最近的 `notice`、`request`、`error`，按 `occurred_at` 排列，同时看前后的 `action`，还原用户做了什么。
- 后端日志里没有这次请求、而浏览器记录里有失败的请求时，问题在用户与服务器之间（反向代理、网络）。看 `response_headers` 里的 `server`、`via` 和 `response_body` 开头：HTML 页面通常是反向代理或网关返回的。
- 有 `decode_path` 时，问题在返回的数据不符合页面的要求：用 `call_api` 或现场检查取同一接口的原始数据，看这个字段的实际值。

### 现场检查

记录不够时，检查用户正开着的页面：

1. `list_client_pages` 找到页面。只有 `probeable` 为真的页面能检查；隐藏超过 30 秒的页面不在线，请用户切回该页面。
2. `probe_client_page` 一次可做多项检查：
   - `fetch`：经用户的浏览器和实际的反向代理重发本站 GET 或 HEAD，拿到原始状态码、响应头和响应体。查反向代理、缓存、浏览器端看到的内容与后端不一致时用它。
   - `page`：页面结构与文字，元素的位置和尺寸。
   - `screenshot`：当前视口截图，查排版、遮挡、显示错乱。
   - `cache`、`storage`、`player`、`resources`、`console`、`environment`：前端缓存的数据、本地存储、播放器与音频状态、资源加载记录、控制台、环境。
3. 页面 20 秒内没有回应时，页面可能已关闭或休眠。

检查别人的页面时对方没有提示，但每次检查都会留下记录（检查者、页面主人、时间、检查项）。只在排查需要时检查，先查记录，能说明原因就不检查。`[private]` 和灰块是屏蔽的私人内容，不要尝试用别的检查项绕过。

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
