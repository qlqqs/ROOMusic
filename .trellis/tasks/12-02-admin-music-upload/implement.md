# 实施计划：管理员网页上传音乐

分工（全局约定）：后端实现与后端测试分别交给不同的 Orca Codex 子代理；前端由主代理实现；主代理负责审阅、验收与提交。
任务分支 `feat/admin-music-upload`，子代理工作目录用 `orca worktree create --base-branch main` 创建，并核对基线是本地 main。
子代理不提交 Git，只改各自允许的目录。

## 顺序与依赖

1. **B1 后端实现**（Codex `gpt-6.2-astra` high，跨模块并涉及协议）
   - 迁移 `0145_library_uploads.sql` / `.down.sql`：`library_roots.kind`、部分唯一索引、三张上传表。
   - `backend/internal/library/upload`：上传根的登记与校验、可写与剩余空间检测、路径规则、分块写入与 SHA-256、冲突判定、发布、取消、过期清理、批次查询。
   - `backend/internal/library/httpapi/uploads.go`：design §6 的接口与路由装配；上传根禁止改路径（在 relocate 路径上返回冲突）。
   - 扫描触发：整批结束后用 `StartScan` 的范围 `prepare` 扫描已发布目录，并把 `scan_id` 写回批次。
   - 根列表 DTO 增加 `kind`（`apicontract` 与样本同步）。
   - 允许修改：`backend/`（测试文件除外，测试归 B2）、`.trellis/spec/backend/library-scan-contracts.md`（新增上传根一节）、新建 `.trellis/spec/backend/library-upload-contracts.md` 并登记到 `.trellis/spec/backend/index.md`；不得修改 `frontend/`、`docs/`、README 与 Compose 文件（由 D1 负责）。
   - 验证：`go build ./...`；`go vet` 改动包；依赖门禁 `go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`。
2. **B2 后端测试**（Codex `gpt-6.2-sol` high；在 B1 完成后，于同一分支的工作目录进行）
   - `upload` 包的单元测试：路径规则（`..`、点开头、控制字符、超长、符号链接）、扩展名白名单、偏移续传与 409、SHA-256 相同则跳过、冲突后覆盖或跳过、取消后清理暂存、超时批次清理、文件权限 0644 与目录 0755。
   - 集成测试（`ROOMUSIC_TEST_RUN` 只跑新增用例）：建批次 → 分块上传 → 发布 → 范围扫描入库 → 最近上传；非管理员 403；上传根改路径被拒；迁移的 up/down 往返。
   - 接口样本：要录到冲突、失败、中断、扫描中、上传根停用、不可写这些状态（合入门禁记忆）。
   - 允许修改：`backend/**/*_test.go`、`backend/testdata/`、接口样本目录。
3. **F1 前端**（主代理；B1 的接口确定后即可开始，与 B2 并行）
   - `features/library/upload/`：接口与解码、`upload-queue.ts`、`upload-tab.tsx`（拖放区、清单、上传中、最近上传、不可写与已停用两种提示）、完成提示。
   - `library-page.tsx` 新增 `tab=upload`（排在“目录与扫描”之后）；`root-table.tsx` 对上传根隐藏“改路径”。
   - 测试：组件测试覆盖 ①–⑤ 五个状态、分组规则、冲突菜单、失败重试、`beforeunload` 提醒；解码器测试使用 B2 录的样本。
   - 验证：`npm run typecheck`、`eslint` 改动文件、`vitest run` 改动的测试文件。
4. **D1 部署与文档**（主代理）
   - `compose.prod.yaml`、`deploy/nas/compose.yaml`、`.env.prod.example`（design §8）。
   - `docs/install-nas.md`、`README.md`、`README.en.md`、ADR 原则第 5 条、`deployment-environment-contracts.md`、library 扫描合同。
   - 验证：`docker compose -f compose.prod.yaml config` 两次，分别设置与不设置 `ROOMUSIC_UPLOAD_DIR`；用独立的 Compose 项目名和临时目录起一个测试实例，检查准备脚本能修正 `./data/uploads` 的属主、`./data` 是 0755、`secrets` 和 `backups` 仍是 0700，并在网页上传一张合成专辑、确认能入库。结束后只清理这个测试实例。

## 合入前门禁

- 在合并结果上跑 `go build ./...` 与依赖门禁。
- 改动的 Go 包各跑一次整包单元测试（`go test ./internal/library/...`）。
- 子代理已经跑过、且之后没有改动的用例不复跑。

## 回滚点

- 迁移 0145 可以执行 down。
- Compose 改动独立成一个提交，可以单独回退。
- 前端标签页挂在 `tab=upload` 上；回退时从 `library-page.tsx` 的标签表里去掉即可。

## 验收（部署后）

- 按照 `real-folders-for-acceptance` 记忆，在生产实例上验收：从本机真实音乐目录挑一个文件夹上传，确认入库，检查“最近上传”和扫描链接，再在 NAS 侧确认文件权限。部署前先按 `local-build-lacks-acoustid-app-key` 记忆核对密钥。部署需要用户另外授权。
