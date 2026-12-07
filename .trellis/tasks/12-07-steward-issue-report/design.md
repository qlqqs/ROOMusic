# 设计：管家问题报告卡片与 GitHub 提交

## 1. 数据

新表 `steward_reports`（迁移）：

| 列 | 说明 |
| --- | --- |
| `id`、`created_at`、`closed_at` | |
| `origin` | `chat` 或 `background` |
| `signature` | 后台错误特征（事件名 + 错误码 + 模块），对话来源为空 |
| `app_version` | 发现时的版本；同版本同特征只调查一次（唯一约束） |
| `state` | `investigating`、`ready`、`closed` |
| `verdict` | `bug`、`environment`、`undetermined` |
| `report` | jsonb：标题与模板各栏（已脱敏），疑似重复的 issue 列表，环境问题的处理建议 |
| `conversation_id` | 调查运行或对话的会话，便于回看过程 |
| `opened_on_github_at` | 用户点过提交按钮的时间 |

## 2. 工具

| 工具 | 身份与来源 | 作用 |
| --- | --- | --- |
| `search_project_issues` | 管理员，对话与后台 | 经出站客户端调用 `api.github.com` 搜索项目仓库的 issue（`repo:qlqqs/ROOMusic`，仓库取 `buildinfo.ProjectURL`（`backend/internal/platform/buildinfo/buildinfo.go:26`）），返回编号、标题、状态、链接。结果是不可信文本 |
| `file_issue_report` | 管理员，对话与后台 | 校验并脱敏报告各栏，写入 `steward_reports`，返回脱敏后的内容和报告编号。对话中返回值驱动卡片；后台写入后进待处理 |

`file_issue_report` 只写报告表，不改曲库、不出站，`Scope: personal`，不需要方案确认。卡片按 `ask_user` 的做法由工具调用结果渲染（`frontend/src/features/steward/components/thread.tsx:21-27`），不新增事件类型。

脱敏复用 `diagnostics.Redactor`（`backend/internal/platform/diagnostics/redact.go:35-70`），另外去掉实例公开地址、所有用户的用户名和邮箱。诊断信息栏由后端生成：版本与提交、迁移版本、运行环境（`features.runtime`），以及与该特征相关的 WARN 以上日志；不让模型自己拼。

## 3. 后台调查

- 触发：`diagnostics.Handler.Handle` 对 ERROR 记录做非阻塞旁路，写入带缓冲的通道，满了就丢（`backend/internal/platform/diagnostics/logs.go:127`）。
- 调度器消费通道：算特征，检查同版本同特征是否已有报告、当天是否已满 3 次、自动整理是否开启且有模型、每日用量是否用完（`backend/internal/curation/model_queue.go:72-89`），都满足才发起调查。
- 调查用 `StartBackground`（`backend/internal/steward/httpapi/background.go:199`），会话 `kind` 新增 `diagnosis`（`steward_conversations` 的 CHECK 约束随迁移扩展）。身份是开启自动整理的管理员（`backend/internal/curation/model/status.go:103-116`）。
- 调查用的工具集：只读诊断五个工具、`get_scan_status`、`list_scans`、`list_recent_logs`、`get_system_status`、`search_project_issues`、`file_issue_report`、`web_search`、`fetch_page`。不含任何写曲库的工具。
- 提示词：背景提示词交代触发的日志记录和读取顺序，要求必须以 `file_issue_report` 收尾（结论三选一），由主代理撰写。
- 调查运行结束时没写报告，调度器补一条 `undetermined` 报告，说明“调查未完成”，保证待处理里总有结论。

## 4. 待处理

- 收件箱新增条目类型 `report`：`indexSQL` 加一个 `UNION ALL` 分支（`backend/internal/inbox/index.go:39-44`），分类加一项（`backend/internal/apicontract/inbox.go:3-6`），只列 `state='ready'` 的报告。
- 前端：解码器加分支（`frontend/src/features/inbox/api/decoders.ts:44-55`），`inbox-view.tsx` 加图标和面板；面板复用对话中的报告卡片组件。
- 关闭：`POST /api/v1/admin/steward/reports/{id}/close`；点“在 GitHub 上提交”时另调 `POST .../opened` 记时间，不自动关闭（用户可能在 GitHub 上放弃）。两个接口登记到管家接口表，供管家在对话中替用户关闭。

## 5. 对话中

- 新技能 `bug-report.md`（`backend/internal/steward/skills/`）：什么算程序 bug、排查顺序、先查重再写报告、各栏怎么写。由主代理撰写。
- 对话中的报告同样写进 `steward_reports`（`origin=chat`），卡片状态（已打开 GitHub、已关闭）刷新后保留，但不进待处理。

## 5a. 环境或配置问题的处理

- `report` 增加 `fix`：`kind` 为 `in_app`（附拟用的写入工具名与要改的项，供卡片展示）或 `on_server`（步骤与命令）。
- 后台调查不直接生成方案：后台方案有过期时间（`backend/internal/steward/runtime/plans.go:155`），管理员可能隔天才看。待处理里的按钮改为接着调查会话往下聊：
  - `in_app`：“按方案修复”。以点击的管理员身份，在调查会话里发一条固定消息，请管家按报告里的修复方案执行。管家生成普通方案卡片，按会话模式确认后执行，并留下操作记录。
  - `on_server`：“已处理，重新检查”。同样在调查会话里发固定消息，请管家复查。管家复查后用 `file_issue_report` 更新同一份报告（带报告编号）：问题已解决就关闭报告，没解决就更新内容并保持打开。
- 这两种续聊都是用户主动发起的对话运行，不占后台每天 3 次的额度，模型用量算在点击者名下。
- 调查会话 `kind=diagnosis` 在对话列表里和整理会话一样显示，可以打开回看。

## 6. 预填链接

- `https://github.com/<repo>/issues/new?template=bug_report.yml&title=…&version=…&what-happened=…&steps=…&request-id=…&diagnostics=…&environment=…`，字段 id 来自 `.github/ISSUE_TEMPLATE/bug_report.yml`。
- 由前端用 `projectLinks` 的仓库解析拼接（`frontend/src/features/insights/components/project-links.ts:40-57`）。整个链接控制在 8000 字符内，超出时按顺序截短诊断信息栏、复现步骤栏，并在卡片上说明。

## 7. ADR 与规范

- ADR 0005 第 3 节补充：出站到 `api.github.com` 的 issue 搜索只发关键词；报告内容不由服务器发出，由用户在浏览器里提交。
- ADR 0006 补充：后台调查计入整理用量，每天最多 3 次。
- 规范：`inbox-contracts.md` 加 `report` 条目；新建 `steward-report-contracts.md`。

## 8. 回滚

去掉 ERROR 旁路的消费者即停止后台调查；down 迁移删表并还原会话 `kind` 约束。
