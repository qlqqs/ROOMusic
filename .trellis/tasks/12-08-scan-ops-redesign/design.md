# 设计

## 边界

只动 `frontend/`：`features/library`（扫描详情）、`features/governance`（操作记录）、`shared/lib/time.ts`（按日分组与时:分）。接口、解码器、查询键不变。

## 扫描详情

- `scan-detail.tsx` 只做页面拼装：`Page` 的 `title` 用开始时间，`description` 放页头信息行，`actions` 放取消按钮。
- 新组件：
  - `scan-header-meta.tsx`：阶段标签（保留 `role="status"` 的礼貌播报）、触发方式、完整重扫标签、用时（`formatSpokenDuration`）、阶段说明。
  - `scan-flow.tsx`：三段与进度条。文件数优先取报告 `files`，没有报告时取 `scan.progress`。报告用现有 `useScanReport`（只在 `ready`/`partial` 时请求）。
    进度条复用 `Meter` 与 `scan-progress.ts` 的文字函数。
  - `scan-added-albums.tsx`：新增专辑列表（收起 5 张，展开后整页加分页，翻页时焦点回到小标题）。
- `scan-report.tsx` 拆掉：数字进 `scan-flow`，列表进 `scan-added-albums`；没有别的使用者时删文件和样式。
  `scan-progress.tsx` 仍有别的使用者就保留，只在详情不用它；没有使用者就删。
- `scan-diagnostics.tsx` 改成分组列表；按 `summary.counts` 的顺序出组，组里是这一页明细里同类的条目，组头数目用 `summary` 的数。

## 操作记录

- `operations-view.tsx`：去掉 `SettingsGroup` 卡片；列表标题行（`h2`，保留 `headingRef` 给撤销后的焦点）加 `LinkSegments`（`segments`）筛选。
- `operation-ledger.ts`（纯函数，可单测）：
  - `foldReverts(items)`：同页撤销记录并入原记录。
  - `groupByDay(items, now)`：按本地日历日分组。
- `operation-list.tsx` 改成账簿：`OperationEntry`（时间列、来源圆标、正文、动作列）、`OriginMark`（四种来源图标加 `useTooltip`）、`ChangeLines`（两行后折叠）。
- `shared/lib/time.ts` 加 `formatTime`（`HH:mm`）、`calendarDayKey`、`formatDayLabel`（今天、昨天、日期），文字放 `libMessages`。

## 样式

只用现有变量：细线 `--color-accent` 混入透明，圆标 1px 边框、纸面底；人工用金色描边，其他来源用控件灰。
窄屏（<560px，与现有断点一致）隐藏时间列，时间进操作者那一行；撤销按钮的文字用视觉隐藏，读屏名不变。

## 兼容

没有接口、地址参数或存储格式的变化，旧地址（`?source=curation&provider=…&batch=…`）照常可用。
