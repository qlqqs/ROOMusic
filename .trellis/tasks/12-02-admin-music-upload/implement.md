# 实施计划：管理员网页上传音乐（第二版返工）

分工（全局约定）：后端实现与后端测试分别交给不同的 Orca Codex 子代理；前端、部署与文档由主代理做；主代理负责审阅、验收与提交。
任务分支 `feat/admin-music-upload`，工作目录沿用第一版的 Orca 工作目录。子代理不提交 Git，只改各自允许的范围。

第一版已完成：B1 后端实现、B2 后端测试与 21 份样本、F1 前端大部分、D1 部署改动与准备脚本验证。第二版按 `design.md` 返工如下。

## 顺序与依赖

1. **B3 后端返工**（Codex `gpt-6.2-astra` high：涉及迁移、根操作回退、文件系统发布语义与范围扫描）
   - 撤回第一版对根目录的改动，回到 main：`library_roots.kind` 与部分唯一索引、`RegisterUploadRoot`、改路径的拦截与 `upload_root_fixed`、`RootLocation.Kind/AllowedRoots`、排除规则里的 kind 分支、`apicontract` 里的 kind 常量与根列表 DTO 的 `kind`、`library-roots/list.json` 样本里的 `kind`。用 `git diff main -- <文件>` 核对，撤回后这些文件与 main 无差异（`attachments.go` 抽出的扩展名函数若仍被上传使用可以保留）。
   - 迁移 0145 改写为 design §5。
   - `upload` 包：批次带 `root_id`/`root_path`；暂存移到 `<根目录>/.roomusic-staging/`，结束后删干净；`/targets`；清单的零散文件组（`name: null`）；去掉冲突处理（`Resolve`、`/resolution` 路由、`conflict`/`overwrite` 状态），内容不同记 `skipped`；发布永不替换（含发布时目标刚出现的情况）；停用或移除目录时拒绝建批次与后续块；完整批次与最近上传加 design §6 的字段。
   - 范围扫描：文件夹组按文件夹扫；零散文件只扫根目录顶层的这些文件，不能退化为整根递归扫描。先读现有的 scan scope 实现，确认能怎么表达，在报告里说明。
   - `steward/apitools/exclusions.go`：与新路由一致（去掉 status、resolution，加 targets）。
   - 规范：改写 `.trellis/spec/backend/library-upload-contracts.md` 为第二版合同；`library-scan-contracts.md` 去掉上传根一节，必要时补零散文件的范围扫描。
   - 允许修改：`backend/`（`*_test.go` 与样本除外，测试归 B4）、上述两份规范与 `.trellis/spec/backend/index.md`。不得修改 `frontend/`、`docs/`、README、Compose 与脚本。
   - 第一版测试文件会编译失败，B3 不修，留给 B4；B3 用 `go build ./...` 与 `go vet` 改动包验证，并跑依赖门禁。
2. **B4 后端测试**（Codex `gpt-6.2-sol` high；B3 完成后）
   - 按第二版合同改写 `upload_test.go` 与两个集成测试：路径规则（含零散文件组）、扩展名、偏移续传、`same`/`skipped`、发布不替换（预先放一个同名不同内容的文件、以及两批同路径竞争）、取消后暂存清空且 `.roomusic-staging` 不残留、停用目录被拒、权限 0644/0755、零散文件的范围扫描只覆盖顶层文件、迁移往返、非管理员 403。
   - 接口样本：删除第一版的 `library-uploads/` 样本后重录，覆盖 targets（含只读、空列表）、创建、分块 pending/same/skipped、批次失败/中断/扫描中/含跳过、取消、最近上传（含零散文件）、错误（offset_conflict、upload_unwritable、目录停用）。`library-roots/list.json` 回到 main。
   - 允许修改：`backend/**/*_test.go`、`backend/internal/app/testdata/api-samples/`。
3. **F2 前端返工**（主代理；B3 的合同确定后即可开始，与 B4 并行）
   - 去掉 `kind` 相关改动（解码器、`root-table.tsx`、测试 fixture）；接口改为 targets；队列加 `rootId`、零散文件组、去掉冲突处理；标签页加“上传到”选择器、跳过文件列表、⑤ 的两种情况；最近上传显示目录与零散文件数。
   - 测试：更新 `upload-files.test.ts`、`upload-queue.test.ts`；新增页面级测试覆盖 ①–⑤、目录选择、跳过列表、重试、`beforeunload`；解码器用 B4 录的样本登记到契约测试。
   - 验证：typecheck、eslint 改动文件、vitest 改动的测试文件。
4. **D2 部署与文档**（主代理）
   - design §8：部署文件与 `.env.prod.example` 回到 main 后去掉 `/music` 只读；校验脚本断言；安装文档、README、ADR 原则 5、部署合同。
   - 验证：`scripts/check-production-compose.sh`；用独立 Compose 项目与临时目录起测试实例，在网页上往一个合成音乐目录上传合成专辑与零散文件，确认入库、权限与无暂存残留。结束后只清理这个测试实例。

## 合入前门禁

- 迁移号：main 上 0145（12-02-scrobble-loves）、0146（12-02-subsonic-gaps）已被其他任务占用（2026-12-02 协调）。合入前把上传迁移改为 main 当前最大号加一，同步测试与规范里的编号，重跑迁移往返用例；合入前先通知其他会话。

- 合并结果上跑 `go build ./...` 与依赖门禁 `go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`。
- 改动的 Go 包各跑一次整包单元测试（`go test ./internal/library/...`）。
- 子代理已经跑过、且之后没有改动的用例不复跑。

## 回滚点

- 迁移 0145 可以执行 down。
- Compose 改动独立成一个提交，可以单独回退。
- 前端标签页挂在 `tab=upload` 上；回退时从 `library-page.tsx` 的标签表里去掉即可。

## 验收（部署后）

- 按 `real-folders-for-acceptance` 记忆，在生产实例上验收：部署前生产 Compose 的 `/music` 需要改为可读写，属于部署授权的一部分；从本机真实音乐目录挑一个文件夹上传，确认入库、“最近上传”与扫描链接，再在 NAS 侧确认文件权限。部署前按 `local-build-lacks-acoustid-app-key` 记忆核对密钥。部署需要用户另外授权。
