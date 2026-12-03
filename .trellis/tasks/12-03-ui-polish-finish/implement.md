# 第 3 批执行计划

分工、工作目录与截图对照同第 1 批（`../12-03-ui-polish-components/implement.md` 第 0、7、8、9 步），分支 `task/ui-polish-finish`，基线取第 1 批合入后的 `main`（与第 2 批并行时，开工前确认两边没有同一文件的改动）。

## 步骤（每项一个提交）

1. [ ] L1 封面对齐。
2. [ ] L2 `useLineStarts` 与窄屏元信息、评分星居中。
3. [ ] L3 流程条（宽屏折行、窄屏横排）。
4. [ ] L4 外部来源网格。
5. [ ] L5 页头说明行宽。
6. [ ] L6 字母分组标题的字体变量。
7. [ ] C3 删没人用的类（按目录分提交）。
8. [ ] C4 散值并档；C5 写死颜色；C6 整理页警示。
9. [ ] 文档：`frontend/DESIGN.md` 第 3 节写明例外；`interface-layout-guidelines.md` 补流程条窄屏与元信息分隔的约定。

## 验证

- 检索：
  ```bash
  cd frontend/src
  grep -rn "font-family" --include=*.css . | grep -v "var(--font\|inherit"        # 应为空
  grep -rnE "border-radius:\s*[0-9]+px" --include=*.css .                           # 应为空（0 与 50% 除外）
  grep -rnE "line-height:\s*[0-9.]+(px)?;" --include=*.css . | grep -v "line-height: 1;"   # 只剩注释说明的例外
  grep -rnE "(transition|animation)[^;]*[0-9.]+m?s" --include=*.css . | grep -v "var(--duration"   # 只剩旋转与进度
  grep -rnE "#[0-9a-fA-F]{3,6}\b|rgba?\(" --include=*.module.css .                   # 只剩注释说明的例外
  ```
  没人用的类：重跑审查记录里的扫描脚本，结果应为空（`composes` 误报除外）。
- `cd frontend && mise exec -- npm run lint && mise exec -- npm run typecheck`。
- Vitest 只跑改动相关的：`album-detail`、`curation-settings`、`library-*`、`artists-step5`，以及改到的组件旁测试。
- e2e 只跑相关 spec：`albums`、`library`、`curation`、`responsive`、`artists`。
- 截图对照，交 qlqq 目测。
- 合入前跑依赖门禁：`cd backend && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`。
