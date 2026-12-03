# 第 2 批技术设计：简陋页面重做

外观值都用设计变量，组件来自第 1 批（`../12-03-ui-polish-components/design.md`）。设计稿源文件：`../12-03-ui-polish/research/batch2-mock-template.html`。

## 1. 新增与改动的共用组件

| 组件 | 位置 | 说明 |
| --- | --- | --- |
| `EmptyState` 的 `compact` 档 | `shared/ui/empty-state.tsx` | 横排：36px 圆角 `--radius-lg` 的浅金图标块，标题 14px、字重 500，说明 12px 次要色，`action` 在右侧；没有虚线框，放在卡片里用。窄屏时入口换到下一行。整页档保持现在的样式。 |
| `StatusPage` | `shared/ui/status-page.tsx` | `icon`、`title`（页面唯一的 h1，并设置文档标题）、`description`、`action`。内容区居中，上下留白 56/48px；图标放在 64px 圆形线框里（1px `--color-divider`，次要色）。取代 `not-found-page.tsx`、`forbidden-page.tsx`、专辑不存在。`service-unavailable-page.tsx` 在登录卡片里用同样的结构（`variant="card"`）。 |
| `DetailPlaceholder` | `shared/ui/detail-placeholder.tsx` | 主从页详情区的空状态：居中的 28px 淡图标、原句（13px）、方向键提示（`kbd`，12px）。用于 `issues-view`、`claims-view`、`conflicts-view`、`unmatched-view`。 |
| `FailureNotice` 改样式 | `shared/ui/failure-notice.tsx`、`notice.module.css` | 去掉左侧色条和深色描边，改为 `--color-surface` 底，加警示色图标与正文；请求 ID 按钮的图标由 `Hash` 改为 `Copy`，读屏名与提示不变。 |
| `PathList` | `shared/ui/path-list.tsx` | 文件路径行：`FileAudio`（或 `Folder`）15px 次要色图标，路径用 `--font-mono` 12.5px，行间细线。用于元数据详情的归组冲突文件（`release-issues-detail.tsx:128`）和缺失曲目的文件列。 |

## 2. 页面改动

- **专辑与概览空状态**：
  - `catalog/components/library-empty-state.tsx` 改用 `EmptyState`，入口用第 1 批的 `buttonClassName("primary")` 链接；
  - `album-list-view` 的筛选无结果用 `EmptyState`，带“清除筛选”入口；
  - 概览（`app/routes/overview-page.tsx`）在最近播放与最近新增都为空时，左栏渲染 `EmptyState`。
- **卡片空状态**：
  - `curation/components/plugins-section.tsx:5`、`source-order:80`、`lan-devices:1` 三份一样的“细框一句话”样式删除，改用 compact 档；
  - 操作记录与“我的”页歌单（`app/routes/me-page.tsx`）同样处理。
- **编辑发行信息**（`governance/components/edit-release-dialog.tsx`）：
  - 外壳：`ModalDialog size="lg"`，用 `DialogHeader`（含关闭）、`DialogBody`、`DialogFooter`（左侧显示已修改项数）。
  - 字段表：每个字段一行，网格列为 `88px minmax(0,1fr) auto`；字段名 13px、字重 500；现在的值 13px 次要色、单行省略，完整值放悬停提示。
  - 每行的选择用第 1 批的分段（`segment.module.css`），读屏上仍是一组单选（`role="radiogroup"`，名称为字段名）。
  - 选“自定义”时下一行展开 `Input`，被替换的值加删除线；选“留空”时同样加删除线。
  - 分组小标题按字段类别（名称与艺人、日期、编号与介质等）。分组只是展示，字段顺序与表单数据不变。
  - 窄屏（<560px）：字段名与值一行，分段与输入框一行。
  - 校验错误用 `FieldError` 放在对应行下方；冲突、保存失败的提示位置不变。
- **取值来历**（`catalog/components/evidence-section.tsx`）：“N 项一致”改为 `Disclosure` 的行内档，靠左，展开后两列列出一致字段名；删掉灰色实心条的样式。
- **详情里的列表**：
  - `release-issues-detail.tsx:128` 改用 `PathList`；
  - `:136` 与 `claim-detail.tsx:59` 的其他版本改成带 `Cover thumb` 的链接行；
  - 删掉 `paths`、`siblings`、`bullets` 的圆点列表样式。
- **操作记录**（`governance/components/operations-view.tsx`、`operation-list.tsx`）：
  - 由表格改为列表：每项两行，第一行是改动标题加对象链接，第二行是时间、操作者与来源 `StatusTag`，右侧是撤销；
  - 读屏结构用 `ul/li`，每项的可访问名称包含改动与对象；
  - `settings-sections.ts` 里“操作记录”加 `wide: true`；
  - 专辑页的“修改记录”（`release-history.tsx`）同步成同样的行结构，两处共用一个行组件。
- **登录与初始化**（`app/routes/auth-layout.tsx` 与 `.module.css`）：
  - 卡片底色 `--color-raised`，阴影 `--shadow-sm`，圆角 `--radius-xl`；
  - 用 `::before` 画顶部 2px `--color-accent` 细线；
  - 品牌区：图标 30px，“ROOMusic”19px、字重 650、正文色；
  - 页脚用 1px `--color-divider` 隔开，12px 次要色。
- **“我的音乐”页头**：
  - `personal/components/collection-hero.tsx` 支持图标封面（已有播放历史的图标封面，补星形与徽章）；
  - `favorites-view.tsx`、`ratings-view.tsx` 的页面改用合集页头，页签放在页头下方；
  - 评分页的“播放全部”改为页头里的播放键；
  - 收藏页不加播放。

## 3. 不变

路由、查询键、接口调用、表单数据与校验逻辑、键盘行为、读屏名（新增或改动的文字列在交付说明里）。

## 4. 测试影响

- 编辑发行信息：现有 Vitest（`release-corrections.test.tsx` 等）按角色与名称查找元素。分段改用 `radiogroup` 后名称不变，断言语义不变；凡依赖 `fieldset`/`legend` 的查询改为 `radiogroup` 的名称。
- 操作记录由表格改为列表：`operations.test.tsx` 与 e2e `governance.spec.ts` 里按 `row`、`cell` 查找的断言改为 `listitem`。
- 状态页与空状态：`app.test.tsx`、`albums.test.tsx`、`me-page.test.tsx`、e2e `a11y.spec.ts` 的标题与文字断言按新结构更新（文字以界面文字任务改写后的为准）。
