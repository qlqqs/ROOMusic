# 执行计划：管家前端诊断

## 前置

- 依赖 `12-07-steward-read-anything` 已合入 main：本任务用它的只读账号和启动授权开放新表，修订同一份 ADR 和技能文件。
- 在独立任务分支和 Orca 工作目录中实施（`qlqqs/steward-client-diagnostics`，基线 main）。
- 后端交给 Codex，前端由主代理实现；测试由另一个 Codex 子代理编写。

## 步骤

1. 后端存储（Codex 实现）
   - 新增迁移 0165（0164 已被问题报告任务占用），建三张表和索引；down 迁移删表；同步诊断样本的 `migration_version`。
   - `platform/diagnostics/clientevents`：上传校验、按 §3 二次屏蔽、额度、批量写入、WARN 日志、每小时清理。
   - 路由 `POST /api/v1/diagnostics/client-events`；删除 `client-errors` 路由（按用户的兼容决定）。
2. 探测中转与推送（Codex 实现）
   - 内存中转：按用户和页面订阅，下发指令，等待结果，超时，写审计表。
   - `zones/httpapi/events.go` 接 `page` 参数，并入中转信道，写出 `diagnostics.probe` 事件。
   - 路由 `POST /api/v1/diagnostics/probes/{id}/result`（JSON 与 multipart）。
   - 工具 `list_client_pages`、`probe_client_page`，在 `backend/internal/app/steward.go` 注册；截图走图片通道。
   - `/api/` 响应加 `X-RooMusic-Frontend` 头（从内嵌 index.html 解析入口脚本名）；新路由登记进 `exclusions.go`。
3. 前端采集层（主代理）
   - `shared/diagnostics/`：环、屏蔽、各采集器、上传、登录前缓存；`vite.config.ts` 注入构建号。
   - `apiRequest` 把解码失败的路径和原因补进记录；删除 `features/system/client-errors.ts` 及其挂载。
   - 给管家对话正文、记忆正文的元素加 `data-diagnostics-private`。
4. 前端探测执行器（主代理）
   - 处理 `diagnostics.probe` 事件，按检查项执行；`fetch` 只允许 GET 和 HEAD。
   - 截图库按需加载；核对许可证，更新 `THIRD-PARTY-NOTICES.md`。
   - 被检查的页面不弹提示（用户看过提示截图后决定不显示）。
5. 文档
   - `diagnostics-contracts.md` 写新合同；`steward/skills/diagnostics.md` 增加浏览器端一节；修订 ADR 0005。
6. 测试（另派 Codex 子代理）
   - 后端：上传校验与屏蔽、额度、清理、探测中转（超时、页面归属、只允许 GET 和 HEAD）、审计、工具输出。
   - 集成：只读账号能查新表；推送通道下发探测；防漏合同测试通过。
   - 前端：各采集器、屏蔽规则、聚合、登录前缓存、执行器各检查项、私人元素遮挡。
   - e2e：一个经模拟反代返回 HTML 的接口，页面出现“无法识别”，记录里有响应头和响应体开头；探测 `fetch` 能拿到原始响应。

## 验证命令（只跑改动相关的部分）

- `cd backend && mise exec -- go build ./... && mise exec -- go test ./internal/platform/diagnostics/... ./internal/zones/httpapi/... ./internal/steward/apitools/... -count=1`
- `cd backend && mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestStewardAPIRouteCoverage)$' -count=1`
- `ROOMUSIC_TEST_RUN='^TestPostgreSQL(ClientDiagnostic|StewardReader)' ./scripts/test-integration.sh`
- 迁移往返相关用例按名字前缀定向跑（新表会被旧迁移结构的往返用例读到）。
- `cd frontend && npx vitest run src/shared/diagnostics src/shared/api src/test/api-contract.test.ts && npm run typecheck`
- e2e 只跑新增用例。

## 验收前

- 本任务没有新的界面：检查提示已按用户决定取消。
- 生产只读验收：部署后在生产上制造一次请求失败，确认管家能用 `query_database` 查到它，并能对管理员自己的页面执行 `fetch` 与 `screenshot`。

## 回滚点

- 步骤 1、2 完成后各提交一次；前端采集层单独提交，出问题可以只回退前端。
