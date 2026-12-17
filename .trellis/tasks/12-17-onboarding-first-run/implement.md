# 执行计划

分工按全局约定：后端实现交 Codex（gpt-6.2-sol，边界清楚的单点改动），测试交另一个 Codex 代理；前端由主代理实现；提交由主代理做。分支 `onboarding-first-run`，在独立工作目录里做（主仓库多会话共用）。

## 顺序

1. **设计稿（R4，先做）**
   - 主代理出交互稿：清单（新装 / 目录已加 / 扫出 0 张 / 只差开始听）、文件夹浏览器（飞牛根目录、Docker 根目录、空文件夹、路径被拒）。用 e2e 模拟接口截图或 Orca 内嵌页面给用户看。
   - 用户确认后再往下走。
2. **后端字段（Codex 实现）**
   - `backend/internal/library/folders.go`：`deployment`、`empty`；抽出部署方式判断，权限错误共用。
   - 合同 `.trellis/spec/backend/library-folder-contracts.md` 同步。
   - 验证：`go test ./internal/library/ -run 'Folder'`、`go vet ./internal/library/...`（经 mise）。
3. **后端测试（另一个 Codex）**
   - 覆盖：空文件夹、只有文件、只有隐藏条目（算空）、根目录、浏览根文件首层、截断、两种部署方式。
4. **前端实现（主代理）**
   - 解码器 → 文件夹浏览器提示与空文件夹 → 添加目录的拒绝说明 → 清单（steps 拆分、listen 步、可选小节）→ 设置首页跳转。
   - 文案中英两份；规范 `interface-layout-guidelines.md` 清单条目、相关前端规范同步。
5. **前端测试（Codex）**
   - `getting-started-steps.test.ts` 改写；`folder-browser.test.tsx`、`library-roots.test.tsx`、`overview-page.test.tsx`、`settings.test.tsx` 中受影响的用例；接口样本加新字段。
   - 验证：`pnpm vitest run <受影响的测试文件>`、`pnpm typecheck`；动了接口样本跑前端契约测试 `src/test/api-contract.test.ts`。
6. **合入前**
   - 依赖门禁、改动包整包单测（`go test ./internal/library/...`）；前端只跑受影响的测试文件，不跑全套。
   - e2e 若写死了清单或设置首页的行为，只跑相关用例。
   - 用户看过实现后的截图再合入 main。

## 回退点

- 后端字段、文件夹浏览器、清单、设置首页各自一个提交，可单独回退。
