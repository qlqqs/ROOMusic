# 搜索与搜索页重做：实施计划

## 分工与工作目录

- 实现：主代理（Claude）负责全部前端实现，不写新测试。
- 测试：交给一个 Codex 子代理（`gpt-6.2-sol`，high）补写和更新测试，不改产品代码。
- 分支 `feat/search-redesign`，基线是本地 main 的 c8b98591（未推送，需显式指定 `--base-branch main`）。工作目录用 `orca worktree create` 建。
- 不提交 Git；合入前由主代理审阅改动。

## 步骤

1. 地址与查询：改 `search-params.ts`（type/page 及旧参数处理）、`use-search-results.ts`（总览查询与类别查询、各类每页条数），新增 `bestMatchOf`。
2. 最近搜索：新增 `recent-searches.ts` 和 hook。
3. 建议浮层：重写 `global-search-box.tsx` 及样式，包括缩略图、左侧类别窄栏、底部固定的“全部结果”、按键提示、进度线、最近搜索、曲目播放插槽、`layout` 属性和聚焦展开。
4. 外壳：顶栏传入 `onPlayTrack`；`app-shell` 的窄屏搜索层改成整屏版式。
5. 结果页：重写 `search-results-view.tsx`，包括类别切换、“全部”总览（最佳匹配、曲目、专辑书架、艺人书架）、单个类别的网格和表格，以及图标分页；`search-page.tsx` 组合播放插槽；空查询页显示最近搜索。
6. 文档：更新 `frontend/DESIGN-components.md` 中“全局搜索”一行和 `.trellis/spec/frontend/component-catalog.md` 的搜索条目。
7. 测试（Codex）：更新 `global-search-box.test.tsx`、`search-params.test.ts`、`use-search-results.test.tsx`、`app/search-results.test.tsx`、`app/search-playback.test.tsx`、`app/search-track-location.test.tsx`、`app/artist-links-search-step5.test.tsx`、`e2e/search-step4.spec.ts`、`e2e/keyboard.spec.ts`、`e2e/shell.spec.ts` 中受影响的用例。新增 `bestMatchOf`、`recent-searches` 单测，以及 Shift+Enter 播放、Delete 删除最近搜索、类别切换写地址的用例。

## 验证命令（范围上限，按改动收窄）

- `cd frontend && mise exec -- npx tsc -b --noEmit`，以及仓库的 lint 命令（以 `package.json` 为准）。
- `cd frontend && mise exec -- npx vitest run src/features/search src/app/search-results.test.tsx src/app/search-playback.test.tsx src/app/search-track-location.test.tsx src/app/artist-links-search-step5.test.tsx`
- `cd frontend && mise exec -- npx playwright test e2e/search-step4.spec.ts e2e/keyboard.spec.ts e2e/shell.spec.ts`
- 合入 main 前：跑依赖门禁和改动包的整包单测（`src/features/search`）。
- 视觉验收：在开发环境用合成数据截图，看宽屏和窄屏、浅色和深色；在生产上只读查看。

## 风险与回退点

- `GlobalSearchBox` 同时用在顶栏和窄屏搜索层，`/` 快捷键依赖 `data-global-search` 属性，改结构时要保留。
- `/search` 的旧地址参数取决于兼容选择。
- 回退：撤回前端提交即可，不涉及后端和数据。
