# 管家问题报告合同

迁移 0164 新增 `steward_reports`。报告正文以 JSON 存储，按结论选择脱敏范围；签名是事件、错误码、模块的摘要。表内的报告、状态、时间、关联会话与版本可由管理员的诊断只读账号读取。未脱敏的模型输入仍在原有工具调用记录的屏蔽范围内。

## 报告与工具

`search_project_issues({query})` 只向 GitHub 搜索项目仓库（`buildinfo.ProjectURL`）的 issue，返回 `{items:[{number,title,state,url}]}`，结果标记为不可信。接受公开关键词，实例公开地址、账号、凭据样式或额外筛选限定符会被拒绝。开发 mock 对应 `/github/search/issues`。

`file_issue_report` 只在管理员的对话与后台调查中可用，范围为 `personal`。必填字段为 `title`、`what_happened` 和 `verdict`。可填 `steps`、`environment`、`request_id`、`duplicates`、`fix`。工具返回报告资源本身；卡片用顶层 `id` 刷新。后台工具自动填写已预留的报告；复查时带 `report_id` 更新同一会话内的报告，确认已解决后带 `state:"closed"`。

| 资源字段 | 类型及取值 |
| --- | --- |
| id、conversation_id | UUID 字符串；会话被删除后 conversation_id 为 null |
| origin、state | chat 或 background；investigating、ready 或 closed |
| app_version | 发现时的版本字符串，开发构建为 dev |
| verdict | bug、environment 或 undetermined；调查中为 null |
| created_at、closed_at、opened_on_github_at | 带时区的时间字符串；后两项在相应动作前为 null |
| rechecked_at | 带时区的最近一次复查时间，初始为 null。file_issue_report 显式传入 report_id 并更新 ready 报告时，数据库在同一条 UPDATE 中记时。复查后仍为 ready 表示问题仍在，复查后变为 closed 表示已解决。手动关闭或打开 GitHub 表单保留原值 |
| report | 以下 JSON 对象；调查中为 null |

| report 字段 | 类型及来源 |
| --- | --- |
| title、what_happened、steps、request_id、environment | 字符串。缺省的选填栏返回空串 |
| version | 字符串，当前版本及可用的构建提交 |
| diagnostics | 多行字符串，后端生成版本、提交、迁移版本、features.runtime 与最多十条同特征的 WARN 及以上日志。对话中可通过 request_id 或可选的 log_feature（event、module、error_code）关联日志 |
| duplicates | 数组，元素含 number（正整数）、title（字符串）、state（open 或 closed）、url（按项目仓库与编号生成）。无匹配时返回空数组 |
| fix | 可省略，仅适用于 environment。in_app 附 tools、changes 两个非空字符串数组；on_server 附 steps 非空字符串数组，可附 commands 字符串数组 |

所有报告通过 diagnostics 的整段文本入口屏蔽凭据赋值及其多行值、裸令牌、私钥块和网址里的认证信息。bug 报告与公开 issue 搜索共用公开文本过滤器，另对路径、网址、实例主机名、用户名和邮箱脱敏。用户名及配置的实例主机名按完整词匹配，ASCII 字母、数字、下划线、点、连字符均属词内字符。例如“用户qlqq的”中的 qlqq 会被屏蔽，短用户名 music 与专辑名 Musical 可以区分。

environment 和 undetermined 报告供管理员处理，保留路径、普通网址、用户名、主机名和邮箱，便于直接使用修复命令。相同规则覆盖各栏正文、修复内容、重复 issue 标题及后端生成的 diagnostics；日志取自环的白名单投影 `time/level/fields`。复查按本次 verdict 处理传入的全文。项目 issue 链接均由后端按编号构造。

## 调度与续聊

诊断日志处理器将 ERROR 记录的白名单 `fields` 及可选的凭据脱敏 `detail` 复制后，尝试写入容量为 32 的通道。满时丢弃通知；日志输出与日志环沿用原行为。调查上下文中的 ERROR 仅记日志。带调查会话编号的其他 ERROR 由消费者识别。

调度要求整理开启者仍是启用的管理员，整理处于活动状态、模型可用且有每日余量。按整理用量使用的本地自然日最多预留三个后台报告；数据库事务同时预留报告与会话，`UNIQUE(app_version,signature)` 跨状态去重。每次模型请求复查开关和剩余额度，提供方返回的用量写入整理日账。结束或进程重启恢复时，尚在 investigating 的报告转为 ready、undetermined，标题为“调查未完成”。

调查会话保存为 `kind=diagnosis,mode=assistant`。后台运行使用 steward 模式与独立工具注册表，按 `ScopeRead` 自动纳入已注册的只读工具，另外放行 `file_issue_report`。个人范围的 `call_api` 可转发写入，单有 `ReadOnly` 标记无法进入后台注册表；逐次调用仍检查角色和可用性。调查提示词位于 `backend/internal/app/diagnosis-prompt.md`，由 app 嵌入。后台调查与 diagnosis 会话的互动续聊共用这份系统提示词后缀。后台启动时将触发日志 JSON 放在首条用户消息中，续聊沿用会话历史。

`GET /api/v1/admin/curation/conversations` 对启用的管理员同时列出本人的 `kind=curation` 会话和全部 `kind=diagnosis` 调查会话。列表每条都带 `item_counts`，调查会话没有领取的待定项，固定为 `{}`；`mode` 取会话当前模式。普通聊天列表不带 `item_counts`。管理员从后台会话列表打开调查后，经原消息接口续聊。前台运行使用发消息者的凭据、模型设置、权限与实时运行名额，按会话当前模式生成方案。调查消息正文里的 actor_id 记录发起者，可与同条助手消息的用量对应。互动运行不占后台调查名额，不计入整理日账。

## 管理接口

`GET /api/v1/admin/steward/reports/{id}` 读取报告资源。普通聊天报告按会话归属检查；后台调查与调查会话中的报告由管理员共享。

`POST /api/v1/admin/steward/reports/{id}/opened` 记录 bug 报告首次打开 GitHub 表单的时间。`POST /api/v1/admin/steward/reports/{id}/close` 记录首次关闭时间并将状态设为 closed。两个操作均返回更新后的报告资源，重复执行保留原时间。前端仅在 verdict 为 bug 时显示 GitHub 按钮。

HTTP 样本在 `backend/internal/app/testdata/api-samples/inbox/` 的 `open-report.json`、`report-fix.json`、`report-opened.json`、`report-closed.json`。
