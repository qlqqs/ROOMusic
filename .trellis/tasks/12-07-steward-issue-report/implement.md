# 实施：管家问题报告卡片与 GitHub 提交

前提：`12-07-steward-read-anything` 已合入。

## 顺序

1. 主代理：卡片与待处理条目的界面预览（Orca 内嵌页面），用户确认后再实现前端。
2. 后端实现（Codex，复杂任务模型）
   - 迁移：`steward_reports`、会话 `kind` 加 `diagnosis`；down 迁移；诊断样本 `migration_version`。
   - `search_project_issues`、`file_issue_report`、公开脱敏。
   - ERROR 旁路、调查调度器（去重、每日 3 次、整理开关与用量）、调查运行的工具集、未收尾时补 `undetermined` 报告。
   - `report.fix` 与报告更新（带编号重写、解决即关闭）；调查会话可续聊（`kind=diagnosis` 会话接受用户消息）。
   - 收件箱 `report` 分支与分类；关闭、已打开两个接口及管家接口登记；重录受影响的 API 样本。
3. 后端测试（Codex，另一个子代理）
   - 脱敏：路径、凭据、实例地址、用户名、邮箱都被去掉，专辑名保留。
   - 调度：同版本同特征只调查一次；当天第 4 次不发起；整理未开启时不发起；用量用尽时不发起；调查没收尾时补报告。
   - 收件箱：只列 `ready`；关闭后消失。
   - 搜索：用 upstreammock 模拟 GitHub 搜索接口。
   - 续聊：调查会话可发消息；复查后更新同一份报告；解决后关闭，未解决保持打开。
4. 主代理：`bug-report.md` 技能、后台调查提示词、工具描述；前端卡片（含“按方案修复”“已处理，重新检查”）、收件箱面板、预填链接与截短（前端测试覆盖链接长度与字段映射）。
5. 审阅合入：越界检查、合入门禁；生产验收（部署需用户授权）。

## 验证命令（范围上限）

- `cd backend && mise exec -- go test ./internal/steward/... ./internal/inbox/... ./internal/platform/diagnostics/... ./internal/curation/model/... -count=1`
- `ROOMUSIC_TEST_RUN='<新增集成用例名前缀>|^TestPostgreSQL.*Inbox' ./scripts/test-integration.sh`
- `cd backend && mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestStewardAPIRouteCoverage|TestAPISamples.*)$' -count=1`
- 前端：改动组件与收件箱解码器的测试、`npx vitest run src/test/api-contract.test.ts`、`npm run typecheck`、`npm run lint`

## 风险与回滚点

- ERROR 旁路不能阻塞日志写入：只用非阻塞发送。
- 调查本身出错又产生 ERROR 日志，可能循环：调查运行期间来自调查会话的 ERROR 不触发新调查，特征去重兜住其余情况。
- 回滚点：停用调度器；down 迁移。
