# 实施

工作目录：Orca 工作目录，分支 `feat/scan-ops-redesign`，基于本地 `main`。主代理写前端；测试交 Codex（gpt-6.2-sol，high）。

1. `shared/lib/time.ts` 与 `messages.ts`：`formatTime`、`calendarDayKey`、`formatDayLabel`。
2. 扫描详情：`scan-header-meta`、`scan-flow`、`scan-added-albums`、`scan-diagnostics` 改分组，`scan-detail` 拼装；删掉不再用的 `scan-report`（和 `scan-progress`，如果没有别的使用者）；中英文文字。
3. 操作记录：`operation-ledger.ts`、`operation-list.tsx` 账簿、`operations-view.tsx` 标题行与筛选；中英文文字。
4. 自检：`npm run lint`、`npm run typecheck`，构建后用截图脚本（`temp/redesign-scan-ops/`）截宽屏浅色、深色与窄屏。
5. 派 Codex：更新受影响的 Vitest（`src/app/scan-feedback.test.tsx`、`library-scans.test.tsx`、`operations.test.tsx` 等）与 e2e（`scan-feedback.spec.ts`、`governance.spec.ts`、`curation.spec.ts`、`responsive.spec.ts`、`a11y.spec.ts` 中涉及两页的用例），
   给 `operation-ledger.ts` 与时间函数补单测；只跑改动相关的用例。
6. 截图给 qlqq 看；确认后在工作目录提交、合入本地 `main`（合入前按门禁要求跑依赖门禁与改动包单测）。

回滚：分支未合入前直接丢弃；合入后 `git revert` 合入提交。
