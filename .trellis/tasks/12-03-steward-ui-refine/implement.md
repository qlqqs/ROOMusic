# 实现计划：管家界面细化

工作目录：Orca 工作目录 `steward-ui-refine`（分支 `task/steward-ui-refine`，基线是 2026-12-03 本地 main 46809ff6）。前端由主代理实现；测试由另一个 Codex 子代理补写与更新（实现者不写新测试）。所有命令在 `frontend/` 下用 `mise exec --` 运行；本机有代理变量，起预览与 Playwright 前去掉 `HTTP_PROXY` 等变量，并补 `LD_LIBRARY_PATH`（见 docs/development-environment.md）。

## 顺序

1. 设计变量与差异计算
   - `styles/tokens.css`：两套颜色加 `--diff-*`，布局加拖宽范围。
   - `features/steward/diff-text.ts`：`diffText`。
2. 卡片（design 3）
   - `plan-card.tsx`：容器、对齐、`Basis`、`Changes` 的差异底色、底部排法、`variant="embedded"`。
   - `review-result.tsx`：分组、`CompactRow`、规则标签、头部 meta。
   - `question-card.tsx`：键帽与推荐样式。
3. 回合（design 4、5）
   - `run/reduce.ts`：`splitTurnTexts`。
   - `steps.tsx`、`thread.tsx`：话进过程、收起后改动行、进行中的摘要行与“正在想…”行。
   - `sources.tsx`：来源小标签与“+N”；`run-ended.tsx`：账簿样式。
   - `UsageRing`／`ContextRing` 替代仪表图标。
4. 输入区（design 6）：`composer.tsx` 的 `context` 进框与 `meter`，上下文标签图标，模型下拉框样式，提示行只留状态，窄屏模式按钮。
5. 会话列表与卡片下拉（design 7）：分组与记号，`ConversationSwitcher`。
6. 空白对话的建议（design 9）：`suggestions.tsx`、`conversation-view.tsx` 空白状态；把“交给管家”的提示词抽成共享常量。（R9 的建议表等用户确认后再做。）
7. 拖宽与状态记号（design 8、10）：`dock-store.ts`、`app-shell.tsx` 与样式、`use-steward-activity.ts`、`top-bar.tsx`、`tab-bar.tsx`。
8. 自查：`npm run lint`、`npm run typecheck`、`npm run build`；用 e2e 接口模拟截图（临时 spec 放 `e2e/zz-*.spec.ts`，用完删），与设计稿对照宽屏、390px、深色。
9. 派测试代理（Codex，`gpt-6.2-sol`，high，同一工作目录，用 Orca `agent launch --surface terminal`）：
   - 范围：`frontend/src/features/steward/**` 的单元与组件测试、`src/app/steward.test.tsx`、`src/app/tab-bar`/`top-bar` 相关用例、`e2e/steward*.spec.ts` 与 `e2e/support/steward.ts`。
   - 内容：按 prd 的 AC1–AC10 更新过时断言、补新行为的用例（`diffText`、`splitTurnTexts`、分组、下拉切换、拖宽键盘操作、圆环阈值、建议点了不发送、状态记号的读屏说明）。
   - 验证命令（只跑这些）：
     - `npx vitest run src/features/steward src/app/steward.test.tsx src/app/agent-settings.test.tsx src/app/shell`
     - `npm run typecheck`
     - `npx playwright test e2e/steward.spec.ts e2e/steward-plan.spec.ts e2e/steward-review.spec.ts e2e/steward-web.spec.ts`
   - 不允许提交 Git；只改测试与测试夹具。
10. 审阅测试代理的改动（核对没有越界改产品代码），只重跑它失败或改动过的用例。
11. 规范：按 design 11 改 `frontend/DESIGN.md` 与 `steward-guidelines.md`。
12. 提交到任务分支；合入前：
   - 用 SendMessage 通知其他会话，等回复；
   - rebase 到当时的 main，冲突只按文件处理受影响的用例；
   - 在合并结果上跑 `cd backend && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`；
   - 前端：lint、typecheck、上面的 Vitest 范围、构建。
   - 快进合入本地 main；推送等用户开口；之后清理分支与工作目录。

## 风险点与回退

- `review-result.tsx` 与 `plan-card.tsx` 牵动最多页面级测试；先做卡片再做其余，便于测试代理一次更新。
- e2e 的管家用例在 main 上本来就红（“用时 1 秒”的断言，另一个会话在修）；合入前以 main 当时的状态为基线。
- 回退：任务分支整体回退。
