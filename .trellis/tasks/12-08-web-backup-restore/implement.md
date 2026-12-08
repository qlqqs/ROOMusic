# 网页恢复备份：实施计划

## 分工与工作目录

- 用 Orca 编排（`orchestration` skill）：一个 Run，三项任务。
- 工作目录：`orca worktree create --repo path:<主仓库> --branch task/web-backup-restore --base-branch main --name web-backup-restore --setup skip`，后端实现、后端测试、前端依次在同一分支工作，测试代理在实现完成后开始。
- 任务说明开头写 `Active task: .trellis/tasks/12-08-web-backup-restore` 和“你是已授权的子代理，不创建 Trellis 任务、不询问，直接执行”；不允许提交 Git。

| 任务 | 执行者 | 依赖 | 允许修改 |
| --- | --- | --- | --- |
| T1 后端实现 | Codex `gpt-6.2-astra` high | — | `backend/internal/backup/**`、`backend/cmd/roomusic/{main,restore_command}.go`、`backend/internal/app` 中接线、`backend/internal/steward/apitools/exclusions.go`、`deploy/production/README.md`、`README.md`、`README.en.md`、`.trellis/spec/backend/backup-management-contracts.md` |
| T2 后端测试 | Codex `gpt-6.2-sol` high | T1 | `*_test.go`、测试替身、`backend/internal/app/testdata/api-samples/**`（录样本） |
| T3 前端 | 主代理 | 接口按 design.md §4，可与 T1 并行起步，联调待 T1 | `frontend/src/features/system/**`、`frontend/src/features/steward/tool-labels.ts`、`frontend/src/test/**`、应用壳中的恢复结果提示 |

## T1 后端实现清单

1. `files.go`/`types.go`/`state.go`：`SourceUploaded` 与 `-uploaded` 文件名；新增恢复状态文件 `.roomusic-restore-state.json` 与阶段写入。
2. `restore.go`：`InspectBackup`（含 “Archive created at” 解析）、预览查询、无安全备份的退回变体、连接等待 30 秒。
3. `RunPendingRestore`：design.md §2 阶段机；blocked 时返回错误并记日志（含命令）。CLI `restore` 成功后清除 blocked。
4. 上传会话：建立、分块、完成、取消、30 分钟过期；单会话；`statfs` 空间检查。
5. `httpapi`：§4 六个接口、概览 `last_restore`、错误码与中英文案；`requestRestart` 注入。
6. `main.go`：迁移前调用 `RunPendingRestore`；停机末尾按标记 `syscall.Exec`。
7. 文档与规范：design.md §7。
8. 验证（只跑改动涉及的包）：
   - `cd backend && mise exec -- go build ./... && mise exec -- go vet ./internal/backup/... ./cmd/roomusic/...`
   - `mise exec -- go test ./internal/backup/... ./cmd/roomusic/... -count=1`（现有单元测试不回归）

## T2 后端测试清单（对应 prd 验收）

- 单元：文件名解析含 `-uploaded`；恢复状态文件读写与非法值；阶段机各转换（用 Runner 替身让 `pg_dump`/`pg_restore` 在指定阶段失败）；“Archive created at” 解析；上传偏移、超长、过期、单会话。
- 集成（真实 PostgreSQL，`backup` 包）：A1 成功恢复并有 pre-restore 文件；A5 安全备份失败数据库不变；A6 导入失败自动退回、数据与恢复前一致；A7 退回也失败 → blocked，再启动仍拒绝、CLI 恢复后清除；A4 新版本备份被拒；连接等待超时。
- 集成（`internal/app` 系统接口）：A2/A3 上传合法与非法文件、分块、取消无残留；A8 授权与来源矩阵、`backup_busy`、`restore_pending` 只执行一次。
- 录接口样本：备份概览（含 `last_restore` 三种结果与 `uploaded` 来源）、预览（正常与 `newer_version`）。
- 验证命令：
  - `cd backend && mise exec -- go test ./internal/backup/... -count=1`
  - `ROOMUSIC_TEST_RUN='<新增与改动用例名正则>' ./scripts/test-integration.sh`（只跑新增和 backup/system 相关用例）
  - `mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestStewardAPIRouteCoverage|TestAPISamples.*Backup.*)$' -count=1`

## T3 前端清单

1. `api`：端点、解码器（`last_restore`、`uploaded`、预览、上传）。
2. 组件：行内恢复按钮、上传按钮与进度、恢复确认框、全屏等待层、状态区“最近一次恢复”、恢复结果顶部提示。
3. 文案中英双语。
4. 验证：`cd frontend && npx vitest run src/features/system src/test/api-contract.test.ts && npm run typecheck && npm run lint`。
5. 用 Playwright e2e 接口模拟截图（构建到临时目录、自起端口），在 Orca 内嵌页面给用户看确认框、上传进度、等待层、结果提示，确认后再合入。

## 合入前

- 合并结果上：`go build ./...` 与 `go test ./internal/app -run '^TestPackageDependencyDirections$'`；改动包整包单元测试 `go test ./internal/backup/... ./cmd/roomusic/...`。
- 前端契约测试与 typecheck（重录样本后）。
- 真实验收（按记忆“验收用真实目录”，部署前先问）：开发环境里从列表恢复、上传恢复各一次；用 `kill` 模拟恢复中途崩溃，确认自动退回。
- 合入 main 前通知共用工作区的其他会话；推送需用户开口。

## 回滚点

- 持久格式只新增恢复状态文件和 `-uploaded` 文件名；回滚代码后旧程序忽略两者，不影响数据库。
- 无数据库迁移。
