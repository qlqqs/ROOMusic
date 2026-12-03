# 第 2 批执行计划

分工、工作目录与截图对照同第 1 批（`../12-03-ui-polish-components/implement.md` 第 0、7、8、9 步），分支 `task/ui-polish-pages`，基线取第 1 批合入后的 `main`。

## 步骤（每项一个提交）

1. [ ] 共用组件：`EmptyState` 的 compact 档、`StatusPage`、`DetailPlaceholder`、`PathList`；`FailureNotice` 改样式，换复制图标。
2. [ ] 状态页：`not-found-page`、`forbidden-page`、专辑不存在、`service-unavailable-page`。
3. [ ] 整页空状态：专辑空库与筛选无结果、概览左栏。
4. [ ] 卡片空状态：插件、局域网设备、来源先后、操作记录、“我的”页歌单。
5. [ ] 主从页空详情：元数据、待认领、外部匹配的两个视图。
6. [ ] 编辑发行信息对话框（字段表、分组、窄屏两行）。
7. [ ] 取值来历的“N 项一致”。
8. [ ] 详情里的列表：路径行与其他版本行。
9. [ ] 操作记录与修改记录：列表行组件、设置栏目改宽版。
10. [ ] 登录与初始化卡片。
11. [ ] “我的音乐”页头：收藏、评分改用合集页头，评分页播放键。
12. [ ] 文档：`DESIGN-components.md` 第 5 节（空状态两档、状态页、详情占位、路径列表）、`.trellis/spec/frontend/component-catalog.md`、`interface-layout-guidelines.md`。
13. [ ] 交付说明列出新写或改动的界面文字。

## 验证

- `cd frontend && mise exec -- npm run lint && mise exec -- npm run typecheck`
- Vitest 只跑改动相关的：`albums`、`app`、`overview-page`、`me-page`、`release-corrections`、`operations`、`issues`、`claims`、`matches`、`unmatched`、`plugins-settings`、`lan-devices-settings`、`favorites`、`ratings`、`login-throttle`、`settings`，以及新组件旁的测试。
- e2e 只跑相关 spec：`albums`、`auth`、`governance`、`issues`、`claims`、`matches`、`plugins`、`lan-devices`、`personal`、`a11y`。其中 `a11y` 覆盖状态页与空状态的 axe 检查。
- 截图对照：工具同第 1 批，输出到 `temp/ui-polish/shots-pages/`，与第 1 批合入后的截图对照，交 qlqq 目测。
- 合入前跑依赖门禁：`cd backend && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`。

## 回滚点

每项一个提交，可以单独回退；编辑发行信息对话框（第 6 项）改动最大，单独评审。
