# 技术设计：后台处理页与模型分层开关

设计稿（已获 qlqq 认可，v3）：https://claude.ai/artifact/1zyiafCSHfGgtaiztLQX2D，源文件 `temp/background-switches-preview/index.html`。

## 1. 数据：迁移 0184

`backend/migrations/0184_curation_model_layers.sql` / `.down.sql`

```sql
ALTER TABLE curation_settings
  ADD COLUMN correction_enabled boolean NOT NULL DEFAULT false,
  ADD COLUMN correction_paused  boolean NOT NULL DEFAULT false,
  ADD COLUMN judgement_enabled  boolean NOT NULL DEFAULT false,
  ADD COLUMN judgement_paused   boolean NOT NULL DEFAULT false;
-- 已有实例：自动整理启用过的保持开启，与升级前行为一致（D4）
UPDATE curation_settings SET correction_enabled=true, judgement_enabled=true WHERE enabled_at IS NOT NULL;
```

- down 删四列。迁移号 0184 已与另一会话约定（0185 归它）。
- 不碰 `curation_pending_items`，所以不会和 0183 的生成列重名。
- 加迁移要同步诊断样本里的迁移版本号（记忆：合入前跑依赖门禁）。
- 修正的自动暂停仍记在 `curation_model_state.correction_pause`，和手动暂停（`correction_paused`）分开存。
  - 「继续修正」只清除自动暂停。
  - 暂停按钮只改手动暂停。

## 2. 后端行为

### 2.1 设置读写（`curation/settings.go`、`curation/httpapi/handlers.go`）

- `Settings` 加四个字段：`correction_enabled`、`correction_paused`、`judgement_enabled`、`judgement_paused`。`loadSettings` 一并读取。
- `ModelSettingsPatch` 加四个可选布尔值，`PUT /api/v1/admin/curation/settings` 的请求体可以带这些字段。
- 某层从关到开时，清除该层的暂停，与自动整理总开关的现有做法一致。
- 总开关从关到开时，各层的值不动。首次启用对话框里勾选的层，和 `enabled:true` 在同一请求里提交。
- 改动后调用 `model.Wake()`。

### 2.2 调度闸门（`curation/model/status.go`、`model/queue.go`）

`schedulingConditions.allows(kind)` 是唯一的分层闸门：

| 任务种类 | 允许条件（在现有条件之外再加） |
|---|---|
| `correction` | `correction_enabled && !correction_paused` |
| `select`、`verify`、`rejudge` | `judgement_enabled && !judgement_paused` |
| `local`（本地归组） | 不变，随自动整理（D2） |
| `artist_web`（整理艺人） | 不变，不受自动整理控制 |

- 设置随 `modelConditions` 读取后放进 `schedulingConditions`。
- `correctionsOnly` 模式下，如果修正也被关了，就没有可做的事，调度器空闲。
- 管理员手动发起的单项操作（`WithManualSourceActor`、重新修正单张）不受分层开关限制，与总开关的现有例外一致。
- 全库处理行的“重新修正/全部重新修正/重新判断/全部重新判断”在对应层关闭或暂停时停用，原因见 2.4。

### 2.3 全库重扫（`curation/redo_stages.go`）

- 模型修正、模型判断两步：
  - 对应层**关闭**时跳过，与没配置模型时的现有跳过做法相同。运行结果里写“模型修正已关闭，已跳过”。
  - 对应层**暂停**时等待，原因写“模型修正已暂停”，与自动整理暂停时的等待做法相同。

### 2.4 全库处理行的停用原因（`redo-actions.tsx` 的 `modelBlock`）

新增两条原因，各带“前往开启”链接，指向 `/settings/background`：
- “模型修正已关闭”/“模型判断已关闭”
- “模型修正已暂停”/“模型判断已暂停”

### 2.5 队列汇总接口（新增）

`GET /api/v1/admin/background/queues`，仅管理员可用。在 app 层组合，不新增包之间的依赖方向。

**精确合同**（2026-12-11 实现时定稿，前后端以此为准）：

```json
{ "items": [
  { "id": "release", "state": "running", "reason": null, "remaining": 3880, "eta_seconds": 18000, "retry_at": null }
] }
```

- `items` 固定 12 行，顺序固定：`release`、`artwork`、`lyrics`、`artist_media`、`fingerprint`、`plugin_release`、`local`、`correction`、`judgement`、`artist_web`、`sonic`、`loudness`。没有数据的行也要返回，用 `disabled` 等状态。
- `remaining`：非负整数，单位由前端按 `id` 决定（张、首、位、个目录、项）。
- `eta_seconds`：非负整数或 null。只在 `running` 且有速度样本时给出。
- `retry_at`：时间戳或 null，只在暂停或等待且知道何时恢复时给出。
- `state` 与 `reason` 的组合只能是下表这些（`reason` 为 null 的写作 —）：

| state | reason | 含义 |
|---|---|---|
| `running` | — | 正在处理 |
| `done` | — | 没有剩余 |
| `idle` | — | 有剩余但没有在跑，例如整理艺人未开始或已停止 |
| `disabled` | `curation_off` / `layer_off` / `sonic_off` / `source_off` / `key_missing` | 自动整理关、模型层关、声音分析关、所需来源都关（含没有启用插件）、缺密钥 |
| `stopped` | `enabler_unavailable` | 开启者不可用 |
| `unconfigured` | `model_missing` | 没配整理模型 |
| `paused` | `curation_paused` / `layer_paused` / `sonic_paused` / `model_paused` / `daily_limit` / `rate_limited` / `source_unavailable` | 自动整理暂停、本层暂停、声音分析暂停、模型层整体暂停（配置、额度、临时故障、空回复）、到每日上限、来源限流、来源连不上 |
| `auto_paused` | `correction_rejections` | 修正拒绝率过高自动暂停 |
| `waiting` | `waiting_for_scan` / `waiting_for_identification` / `waiting_for_retry` | 等扫描结束、声纹等识别稳定、等退避重试 |

各行来源与判断优先级：

| 行 | 数据来源 |
|---|---|
| 六个程序队列 | 现有 `program` 的 `QueueProgress`，原样映射 state、remaining、ETASeconds |
| `local` | `curation_pending_items` 里待模型处理的 `local_cleanup` 项数 |
| `correction` | `curation_correction_scopes` 满足 `correctionReady` 的数量 |
| `judgement` | 待模型处理的 `select`/`verify`/`rejudge` 项数（按 `modelKindSQL` 分类计数） |
| `artist_web` | 现有 `ArtistWebQueue` 状态 |
| `sonic`、`loudness` | 现有 `AnalysisProgressProvider`；声音分析带 `remaining_seconds` |

- 模型三层的预计时间是新算的，用最近一小时完成的数量估算，和声音分析同一个思路：
  - `local` 和 `judgement` 取 `resolved_at`。
  - `correction` 取 `finished_at`，已有索引 `correction_scope_recent`。
  - 最近一小时完成数为 0 时，`eta_seconds=null`。
- 状态的优先级：
  1. 总开关关闭为 `disabled`，`reason=curation_off`（整理艺人、声音分析、响度分析三行不看自动整理）。
  2. 启用者不可用为 `stopped`。
  3. 自动整理暂停为 `paused`，`reason=curation_paused`。
  4. 没配置模型为 `unconfigured`，`reason=model_missing`（只对 `local`、`correction`、`judgement`）。
  5. 本层关闭为 `disabled`，`reason=layer_off`。
  6. 自动暂停为 `auto_paused`。
  7. 本层暂停为 `paused`。
  8. 模型层整体暂停为 `paused`，`reason=model_paused` 或 `daily_limit`，带 `retry_at`。
  9. 都不是时：剩余为 0 是 `done`，否则 `running`；整理艺人没在跑时是 `idle`。
- 程序队列沿用 `QueueProgress` 已有的判断，把它的 `inactive_reason`/`pause_reason` 映射到上表：`source_disabled` 映射为 `source_off`，`key_missing`/`key_invalid` 映射为 `key_missing`，`rate_limited` 和 `source_unavailable` 原样保留，`waiting_for_stability`/`waiting_for_fingerprint` 映射为 `waiting_for_identification`，专辑级的重试（`invalid_response` 等）映射为 `waiting_for_retry`。
- 状态和数字只在后端判断，前端只负责显示（产品目标：后端权威）。
- 新接口要有 API 样本和前端契约测试。
- 现有 `curation/progress`、`model/status` 接口保留，曲库页的流程条和其他地方还在用。

### 2.6 管家工具（`steward/apitools/endpoints.go`）

- `update_curation_settings` 增加 `correction_enabled`、`correction_paused`、`judgement_enabled`、`judgement_paused` 四个可选参数，说明文字同步更新。
- 不新增声音分析和每日推荐的工具，不在本任务范围内。

## 3. 前端

### 3.1 路由与导航

- 新增 `/settings/background`，名称“后台处理”，属管理分组，排在“曲库”后面。图标用 lucide `Activity`。
- 撤掉 `/settings/recommendations` 栏目。以下旧地址用现有的 `legacyRedirectRoute` 做法转到 `/settings/background`：
  - `/settings/recommendations`
  - `/settings/library?tab=curation`（在 `library-page` 的 search 校验里处理）
- 所有链接到 `{ tab: "curation" }` 的地方改为新地址：
  - `curation-flow-steps`
  - `curation-summary`
  - `curation-process-rows`
  - `getting-started`
  - `legacy-curation.ts`
- 曲库页去掉“自动整理”标签，只留四个标签。

### 3.2 页面组件（`features/background/`，新建）

`BackgroundPage` 用 `Page` + `SettingsGroup`，从上到下：

| 区块 | 内容与来源 |
|---|---|
| 页头操作 | “全部暂停/全部继续”。设置自动整理和声音分析两项的暂停，分两次请求；任一失败就弹提示并重新读取。有项在运行时显示“全部暂停”，否则若有项暂停则显示“全部继续”，都没有时不显示。 |
| 自动整理 | 由 `curation-switch-section` 改造：暂停按钮移到开关左侧，暂停时前面加“已暂停”字样。子行“外部来源 N 个已开启 ›”链到曲库的外部来源标签。首次启用的确认框加两个勾选（R5）。 |
| 模型整理 | 模型修正、模型判断两行，带开关和暂停。自动暂停时，说明里加红字，控件位置换成“继续修正”。下面是“整理模型”行（铅笔展开原有表单）、“今日用量”行（原用量条），组标题右侧是“测试模型连接”。原来的“后台会话”列表放在本组最后一行，可折叠。 |
| 声音分析 | 由 `audio-analysis-settings` 改造：去掉进度行，暂停移到开关左侧；线程数不变。 |
| 每日推荐 | 由 `recommendation-settings` 移来，文案加“关闭后会删除所有人的每日推荐歌单”。 |
| 队列 | 一张表，读 2.5 的接口，分自动整理、模型、音频分析三段，列为队列、状态、剩余、预计。窄卡片时堆叠显示。只在页面可见时刷新，间隔 10 秒。 |

- 原“进度”分组（已处理计数、结果、当前批次）去掉：已处理和匹配情况看曲库页的流程条，批次看曲库 › 记录。
- 原“模型判断”分组里的待定项计数由队列表代替。
- 界面文字按 `ui-copy-guidelines`，中英文都要有。图标按钮要有提示和读屏名。
- 结果用顶部提示（toast）。

### 3.3 删除

以下组件和测试改为放进新页，或删除：
- `features/curation` 中只给原“自动整理”标签用的组件：`curation-tab`、`curation-progress-section`、模型分组里被拆掉的部分
- `recommendations-page.tsx`

旧代码不保留。改完后用 `rg` 确认没有残留引用。

## 4. 兼容与风险

- 旧地址转到新页（设计稿已写明，qlqq 已认可）。不保留旧页面。
- 升级后，自动整理启用过的实例模型两层保持开启，行为不变。从没启用过的实例两层默认关闭，首次启用时在确认框里勾选。
- 调度闸门在 `allows`，只有一处判断。总开关关闭和自动整理暂停的现有路径不变。
- 回滚：down 迁移删四列。前端旧标签页已删除，回滚需要整体回退提交。
