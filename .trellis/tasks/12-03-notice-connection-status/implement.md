# 实施计划

## 工作目录与分工

- 用 Orca 新建工作目录，分支 `task/notice-connection-status`，基线是本地 `main`。
- 前端实现由主代理自己做。测试交给一个 Codex 子代理（`gpt-6.2-sol`，high），在同一个工作目录里补测试。实现代理不写新测试。
- 不改后端。不提交到别的任务的工作目录。

## 步骤

1. 错误与请求层
   - `shared/api/errors.ts`：`network` 失败加 `notSent`，并更新 `isOutcomeUncertain`。
   - `failure-text.ts`：加离线没有提交时的文案。
   - `request.ts`：写请求在离线时拦截；加 `setConnectionReporter` 并在各处上报。
2. `shared/api/connection.ts`：实现 ConnectionMonitor（注入时钟、定时器和探测函数）。
3. `app/runtime.ts`：创建 monitor，接上 onlineManager，设置 mutations 的 `networkMode: "always"`，`dispose` 时清理。runtime 通过 context 对外提供 monitor。
4. `shared/ui/toast.tsx`：`ToastViewport` 加 `top` 槽位，提示摞相应下移。`app/shell/connection-pill.tsx` 加上胶囊，`app/router.tsx` 接线。
5. `notice.module.css` 改状态颜色。新增 `shared/ui/load-failure.tsx`（含样式）并在 `index.ts` 导出。`QueryContent` 改用它。
6. 按 D4 的范围逐个替换直接写的读取失败。
7. 播放器：`event-stream.ts` 加 `onConnection`，`controller.ts` 和 `model.ts` 加快照字段，`device-picker.tsx` 加圆点，进度线加虚线样式。
8. 管家：`thread.tsx` 加“正在接回”一行。
9. 更新规范：`.trellis/spec/frontend/component-catalog.md`（Notice 颜色、LoadFailure、ConnectionPill），`state-management.md` 或 `session-lifecycle.md` 记连接状态，`player-design-guidelines.md` 记断线标识。

## 验证（只跑改动直接涉及的）

- 类型检查：`cd frontend && npx tsc -b --noEmit`，或用仓库已有的 typecheck 脚本。
- 定向单测（由测试代理补写，然后只跑这些文件）：
  - `shared/api/connection.test.ts`：状态机、宽限期、退避、恢复。
  - `shared/api/request.test.ts`：离线拦截、上报。
  - `shared/api/errors.test.ts`、`failure-text.test.ts`：`notSent`。
  - `shared/ui/load-failure.test.tsx`、`query-content` 的相关测试。
  - `app/shell/connection-pill.test.tsx`。
  - `features/player/zones/event-stream.test.ts`：`onConnection`。
  - `device-picker` 和 `thread` 的相关用例。
  - 被替换文件里已有的、断言旧 `FailureNotice` 结构的测试：只跑这些。
- lint：只对改动的文件跑 `npx eslint <files>`。
- 不跑前端全套测试。
- 在本机开发实例上用浏览器 DevTools 的离线开关目测胶囊、离线写操作、播放栏圆点和读取失败。不碰生产实例。

## 回滚点

- 第 1–4 步（连接状态）和第 5–6 步（提示外观）可以分成两个提交，第 7–8 步再一个提交，任何一组都能单独回退。
