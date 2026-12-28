# Component Guidelines

## Component Responsibilities

Components render typed state and emit user intent. Pages/routes compose feature
components and hooks. Components do not decode raw REST payloads, issue arbitrary
requests, enforce backend authority, or contain database/filesystem vocabulary.

Prefer small composition by responsibility:

```text
ReleaseRoute
  -> useReleaseDetail
  -> ReleaseHeader
  -> MediumList
       -> TrackRow
  -> EvidenceSummary
```

这是目标组合模式；M1a 的页面（扫描目录、扫描详情、成员、概览）按它实现：路由组件只组合 feature 内容，数据与命令在 feature
hook 里，展示在组件里。按 [Classical 设计依据](../../../frontend/DESIGN.md)
组织组件与状态；新组件库或样式依赖仍须在对应子任务及 ADR 中批准，不能因原型包含某个
控件而假定其业务能力已实现。

已实现组件（共用组件、专辑、受治理操作、收藏与歌单、歌词）的逐项约定见 [component-catalog.md](./component-catalog.md)。

## Props And Contracts

- Define the smallest props at the component owner. Pass stable IDs and display
  models, not whole cache records or global stores.
- Use discriminated unions for mutually exclusive states instead of unrelated
  booleans such as `isLoading`, `hasError`, and `isEmpty` that can conflict.
- Prefer callbacks that express intent: `onRetryScan`, `onDisableRoot`, not
  `setData` or a raw dispatch function.
- Keep server mutation and invalidation in feature hooks; keep input focus,
  disclosure, and selection state local to the component.
- Do not mirror props into local state unless editing requires a deliberate
  draft lifecycle.

Planned state example:

```ts
type ReleasePanelState =
  | { status: "loading" }
  | { status: "error"; error: ApiError }
  | { status: "empty" }
  | { status: "ready"; release: ReleaseDetailView };
```

## Required Workflow States

Every data surface explicitly handles loading, empty, error, and ready states.
Add stale/retrying where the selected server-state mechanism can distinguish
them. Administrative mutations also show pending, success, revision conflict,
permission loss, and failure without losing the user's context.

扫描视图区分后端的 `running | succeeded | failed | canceled | incomplete`；提交中的
`pending` 如需展示，只是本地请求状态，不是新增远端扫描枚举。诊断计数不是百分比进度，也不能用来推算进度。
不把不完整扫描标为成功，也不暗示失败扫描做了全部目录的缺失对账；停下之前已经保存的变化（包括确认被新文件替换的旧曲目）会保留，
所以失败与取消说“没扫到的曲目保持原样”，不完整说“有目录没扫完，那里的曲目保持原样。”，不说“已有的曲目不受影响”。
S ① 起单个文件或文件夹读不了不再让扫描不完整：成功且 `skipped_files>0` 时扫描详情的文件段写“跳过 N 个”（把焦点带到诊断），扫描记录里写“跳过 N 个文件”并进入详情，不解释原因。

Use stable entity IDs as React keys. Track numbers, titles, array indexes, and
file names are not stable identities.

## Operation And Agent Surfaces

Future operation screens must render the backend's durable Change Set and
Operation Journal state; they must not infer completion from a button click or
from a log message. Display the operation mode and approval state separately:

- `assistant`: show the pending user-approval step and keep the exact proposal
  available for review before submitting approval.
- `steward`: show Review Subagent status and distinguish approved, rejected,
  reviewer unavailable, and `needs_human_confirmation`.
- `operator`: show that no approval/review step was required, while still
  displaying validation, execution, failure, recovery availability, and any
  irreversible marker.

The UI may hide controls for usability, but it never turns a local role flag
into permission. A dangerous action dialog must show target scope, impact,
before/after summary where available, current revision, operation status, and
whether an inverse action or checkpoint exists. Natural-language Agent output
is explanatory content, not an executable command or proof of approval.

## Security And Authority

A hidden or disabled control is user guidance only. The backend rechecks role and
resource authority. Components must handle 401 by returning to session recovery,
403 as denied, and 409 revision/idempotency conflicts as refresh/reconcile flows.

The browser never constructs a host file URL. Cover components consume an
authorized resource ID/URL returned by the API and show deterministic fallback,
loading, and broken-image states.
封面与艺人图的地址只经 `artworkPath(resourceId, size)` 生成，`size` 必填，按显示尺寸的 2 倍选档：不超过 64px 的小图、
模糊背景与取色用 128，卡片、页头与详情页封面用 512，全屏唱片用 1024；Media Session 同时给 512 与 1024 并写 `sizes`。
只用这三档（`ArtworkSize`），不用 `srcset`，同一张封面在各处共用缓存；界面上不请求原图。
Ordinary screens do not display raw NAS paths
or sensitive scan diagnostics.

## Accessibility

- Use semantic HTML before custom roles: buttons for commands, links for
  navigation, headings in order, lists/tables for structured collections.
- Every form control has a programmatic label and associated error/help text.
- Keyboard focus remains visible and returns predictably when a dialog closes.
- Dialogs keep focus inside while open, have an accessible name, and support escape/cancel when
  cancellation is safe（原生 `<dialog>` 的行为见[组件目录](./component-catalog.md)）。
- Status changes and scan progress use appropriately restrained live regions;
  do not announce every file.（M5 ⑥：只播报计数/正式处理、目录序号与阶段的变化及终态，换目录即使阶段相同也播报。）
- Icon-only controls have accessible names and tooltips where meaning is not
  obvious.
- Do not rely on color alone for scan, evidence, error, or permission status.
- Test narrow and wide viewports; text and controls must not overlap or rely on
  hover.

## Styling And Composition

Use the design/styling system selected by the initial frontend task and record
that decision. Do not introduce a second component or styling framework in a
feature patch. Keep compact operational panels readable; reserve large display
type and decorative layout for contexts that warrant it.

Extract a shared component only after multiple real consumers need the same
semantics. Prefer feature-local composition over a mega-component controlled by
many flags. Do not nest decorative cards simply to create spacing.

Large libraries require pagination or bounded rendering from the API. Add
virtualization only after the list size and interaction need are demonstrated;
never render 100,000 tracks in one component.

## Tests

Component tests assert visible behavior, keyboard interaction, accessible names,
and emitted intent across important states. Avoid snapshot-only tests. A catalog
test should prove Medium/Track hierarchy and empty/error states rather than the
exact incidental DOM tree.

`shared/ui` 的组件有各自的组件测试（Testing Library，按角色与可访问名称查询）；页面行为由 `src/app/*.test.tsx` 的整页测试
覆盖；浏览器里的键盘路径、焦点、五种宽度与 axe 由 Playwright 覆盖（见[质量规范](./quality-guidelines.md)）。

## Anti-Patterns

- `useEffect(() => fetch(...))` inside presentational components.
- Casting `response.json()` in a component.
- Checking `user.role === "admin"` and assuming a mutation is authorized.
- Using absolute source paths as image URLs or element keys.
- A single Release component that fetches, mutates, handles scan polling, maps
  errors, and renders every child.
- Restoring V0's visual dependencies without a current design decision.

See [Hook Guidelines](./hook-guidelines.md),
[Type Safety](./type-safety.md), and the
Core 0 UI requirements（本机归档 `.trellis/tasks/archive/2026-09/08-31-roomusic-core-0-rebuild/prd.md`）.

全库范围的手动处理只放在“曲库 › 目录与扫描 › 全库处理”一张卡片里，是一张四列对齐的处理表（`shared/ui` 的 `ProcessTable`/`ProcessRow`：图标、名称、现状、操作；行用 subgrid 共享列宽，左右留边与列间距设在表上，否则会挤掉图标列；卡片窄于 640px 时现状换到名称下方）。按整理链的实际顺序：程序扫描（并排“全部重新扫描”（先确认，确认框文案是用户定稿：用程序重新扫描整个曲库，打开自动整理时只有内容有变动的专辑进入模型环节；单独让模型重做用“全部重新修正”“全部重新判断”）与“扫描改动”，进行中时现状是链到详情的百分比、操作是停止图标）、模型修正（重新修正，暂停时为继续修正；全部重新修正）、外部查询（重新查询，先确认；全部重新查询）、模型判断（重新判断；全部重新判断）、全库重扫（“已定的不动”与“已定的也重来”，进行中时现状写“第 N 步 某环节（剩 …）”与等待原因、操作是停止图标），最后是每天自动扫描这项设置。每行的操作是做法下拉加“开始”（`ProcessAction`，用户定，2026-11-29）：下拉默认选不是“全部”的那一项（扫描改动、重新修正或继续修正、重新查询、重新判断、已定的不动），可选全部重做（全部重新扫描、全部重新修正、全部重新查询、全部重新判断、已定的也重来）；下拉保持上一次的选择。全部重做都先确认，确认框只写涉及的数量（打开时读 `GET /admin/curation/redo/preview`，读出前确认按钮停用，`ConfirmDialog` 的 `confirmDisabled`），不估算 token；会改变已确定结果的（全部重新查询、全部重判、已定的也重来）在正文最后用红色警告（`Caution`：浅红底、细边、圆角，加警告图标）写明后果。确认框的主句用 `shared/ui` 的 `CountLead`：涉及的数量放大写在前面，单位与要做的事接在后面；全库重扫的四步是竖向时间线，每步一个小圆标（图标与表的行首一致）、细线相连，跳过的一步圆标虚线、文字次要色（2026-11-29）。全部重新判断是一个按钮，确认框里两种方式整块可点、各写项数。没配模型或模型层暂停（每日上限、临时退避除外）时两个模型的全部重做停用，悬停写原因；全库重扫进行中三个全部重做都停用并写“正在全库重扫”；全库重扫照常可开始，确认框按顺序列各步（“已定的不动”四步；“已定的也重来”即全新重做，下拉写“撤销全部整理，从头重做”，前面多备份 `ArchiveRestore`、撤销整理结果 `RotateCcw` 两步，共六步），模型不能用的两步写“跳过”与原因；全新重做的预览 `backup.available` 为假时确认停用、红色警告里写原因，警告写明会撤销全部整理结果（含手动修改）、收藏评分歌单播放记录不变、只能从备份恢复且恢复会退回备份之后的个人数据（2026-12-04）。全库重扫进行中的“第 n/总数 步”与各环节名、单位在 `features/curation/redo-flow.ts` 一处定义；运行结束后 `reset.failed` 非空时现状写“完成 · N 项未能撤销，已直接清除”。全库重扫进行中其他界面同步进度（2026-12-04）：顶部流程条的“扫描”（备份、撤销、扫描）或“识别”（修正、查询、判断）节点高亮：“扫描”一步两行写 `title`（“全库重扫 · 撤销整理结果”）与 `left`（剩余数，扫描时换成百分比），“识别”一步在已匹配数下面写 `brief`（“全库重扫 · 剩余 312 张”），完整的 `text` 进读屏名，不让长句在节点下折成三行；全库处理表里正在执行那一步对应的行，现状改写为 `redoRowStatus`；备份与撤销阶段 `ScanRows` 以 `expectScan` 每 10 秒轮询，以便扫描一开始就显示。`library` 不引用 `curation`，由 `app/routes/library-page.tsx` 调 `useRedoFlow` 后把文字以 props 传入 `LibraryFlowSteps`、`ScanRows`。下拉与“开始”（细框按钮 `variant="outline"`、`Play` 图标）同高同框；操作占表的最后两列（操作格是嵌套的 subgrid），各行的下拉与按钮分别落在同一列、同列等宽，只有一个控件（停止、重试、开关、链接）时放在最右一列；卡片窄于 640px 时下拉与按钮在现状下方平分整宽，单个控件留在名称那一行的行尾（2026-11-29）；行首图标各行不同、同一套简线风格（单线轮廓、疏密相近，2026-11-29）：程序扫描 `ScanLine`、模型修正 `PenLine`、外部查询 `Globe`、模型判断 `Scale`、全库重扫 `Repeat`、每天自动扫描 `Clock`，从未打开自动整理时那一行 `Wand`；不用 `FolderSync`、`Globe2` 这类细节密的图标。选中做法的作用写在“开始”的悬停提示里（文字按钮的 `tooltip`），读屏名是“开始”加做法名；选中的做法没事可做或被锁时“开始”停用（悬停仍有说明），选项本身不停用，现状一栏只写有内容的数目，不写“没有搁置项”之类的话。重新查询先确认张数并写明范围（没匹配上、有冲突、查询出错、搁置的，以及只认到专辑组或版本拿不准的；确定认到版本的不动）。外部查询的现状里，“有冲突 N”和“查询出错 N”要人处理，是链接，进“待处理 › 外部来源”；“等待重试 N”会自己接着查，只写数目。表由路由组合：`library` 导出 `ScanRows`，`curation` 导出 `CurationProcessRows` 与 `RedoRunRow`，各行的结果提示与对话框都放在自己的 `ProcessRow` 里。其他标签与外部匹配页只显示状态，不再放全库重做按钮（自动整理的结果行有链到全库处理的箭头）。单张专辑的重新查询与搁置列表里逐项的重试留在原处：在待定项计数处展开搁置详情，列出专辑、艺人、中文原因和时间，逐项重试使用带提示及读屏名的图标。停用的来源队列显示原因。

进度一节在“依据库内或网页写入”下面有“放宽规则匹配”一行（第 1 步，design 1.7）：约等号图标写全部张数、层叠图标写版本存疑张数，数字的读屏名写成“全部 N 张”“版本存疑 N 张”；行尾菜单是“查看这些专辑”（滚到列表一节并聚焦标题）、“撤销全部放宽规则匹配”“只撤版本存疑的”（张数为 0 时停用）。撤销确认框写出张数、撤掉的是外部对应与随它补上的资料，并写明之后不会再自动提出、可在“不再提出”里清除；撤销分段进行，同一个幂等键与范围带游标续做，中断时停在原处可“继续撤销”，结果在行下就近写“撤销了 N 张”及跳过的原因。有冲突的专辑下面是“放宽规则匹配的专辑”一节：标题右侧“全部”“版本存疑”两枚筛选（`relaxed_scope`，全部时没有参数），分页参数 `relaxed_page`；每行专辑名链到这一版的详情，版本存疑的加层叠图标（读屏名“版本存疑”），后面写艺人、认到版本或组、接受的差异（没有差异时写“同组几版都对得上”）与查询时间。
