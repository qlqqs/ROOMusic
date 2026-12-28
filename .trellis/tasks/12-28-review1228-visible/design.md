# 设计

## 1. 为什么还没有结论

来源对照的每个来源加一个字段 `unresolved`，说明这个来源为什么还没有结论。已匹配、已忽略、有冲突、已停用或还没轮到时为 null；旧结论是“没认出”，而最近一次重新查询出错或在等重试时照样给出。

```json
"unresolved": {
  "state": "query_error",
  "source": "musicbrainz",
  "source_name": "MusicBrainz",
  "reason": "source_unavailable",
  "failed_at": "2026-12-28T02:20:00Z",
  "retry_at": "2026-12-29T02:20:00Z"
}
```

| `state` | 含义 | 从哪里来 |
| --- | --- | --- |
| `query_error` | 查询出错，已停下，每天再试一次 | MusicBrainz 看 `release` 工作行，插件看 `plugin_release` 里它自己的游标 |
| `try_later` | 失败过或来源连不上，正在等重试 | 同上 |
| `unidentified` | 本地线索不足，没法查 | `release` 为 `done` 且没有 MusicBrainz 结论，不论是查过一轮还是入队时就跳过；插件游标为 `skipped` |

- `source` 是真正出错的来源，识别 MusicBrainz 时可能是 AcoustID。`source_name` 由后端给，前端不猜插件名。
- `reason` 取 `source_unavailable`（来源连不上）、`request_failed`（来源正常，这张专辑的请求一直失败）、`rate_limited`、`invalid_response`、`invalid_query`、`fingerprint_failed`、`internal_error`，集中定义在 `apicontract`；`unidentified` 时原因和两个时间都是 null。
- 插件的坏响应现在只记状态不记原因，“调度”任务让游标在 `query_error` 时也保留 `retry`，这里直接读。
- `match-results` 之外，`apitools` 的 `get_match_results` 用同一个响应，管家不需要另一套。

响应顶层再加 `dismissible`：这张专辑现在能不能“确认都不匹配”，与忽略入口用同一个判断（第 4 节）。只有“线索不足”而没有其他结论的专辑没有可以确认的东西，现在网页上的按钮点了必然报 409。

前端据此不再从“无法识别”问题推断 MusicBrainz 的状态，`SourceTable`、`SourcePills`、`sourcesVerdict` 的 `unidentified` 参数删掉。

## 2. 待处理列表

`InboxOpenSourcesSQL` 在现有的来源结论之外，再并入这样的发行：`release` 或 `plugin_release` 工作行为 `query_error`，可见、可整理、没有任何来源已匹配、没有生效的忽略。

- `source.state` 多一个取值 `query_error`。同一张专辑有几种状态时，按“分不出版本 → 查询出错 → 没认出 → 线索不足”取第一个：能立即选的排最前，结论不全的排在没认出前面。
- 排序时间用这一轮第一次失败的时间（`retry.since`，由“调度”任务写入），没有时用工作行的更新时间。每天重试不会把它顶到最前。
- 类别仍是 `source`，计数、分页、已处理视图不变。

## 3. 重新查询

- `recheckEligibleSQL` 的状态加上 `query_error`。批量重新查询、进度里的可重查数、单张重查都用它。
- 单张重查另有插件分支，加上“`plugin_release` 为 `query_error`”。批量的插件分支已经包含。
- 确认框和提示的说法改成“未匹配、有冲突、查询出错和已搁置”。

## 4. 确认都不匹配

忽略记录要依附在一条来源结论上，查询出错的来源没有结论。确认时在同一个事务里：

1. 把 `query_error` 的来源记成“没认出”，原因 `query_error`，时间取现在。已有的冲突或未匹配结论保留不动。
2. 工作行改为 `unmatched`，清掉重试信息和下次时间。
3. 之后走现有的忽略流程，不加分支。

操作的前态记下哪些来源是这样补的。撤销时删掉补的结论，工作行改回待处理并立即排队，重新查一次。

“有没有可以确认的来源”抽成一个函数，忽略入口和 `match-results` 的 `dismissible` 都用它。

管家的 `dismiss_match_conflict` 放开 `scope`：

- `scope=release` 对整张专辑生效，不传 `source`、`snapshot_id`、`file_digest`；
- 省略 `scope` 时 `source` 仍然必填，行为不变。

方案卡核对（`app/steward_review.go`、`catalogtools.ReviewAPIInput`）按现有路径取证据，补上没有 `source` 的情况。

## 5. 粘贴编号

`checkOpenMatchResult` 现在要求来源结论是冲突或未匹配，改为只挡两种情况：MusicBrainz 已有对应或已有选定；有生效的忽略。文件、工作状态是否变过由 `externalBaseline` 和 `lockExternalState` 核对，不重复检查。

撤销这样建立的对应时没有旧结论可以恢复，沿用管家点名后撤销的现有做法，重新排队识别。

## 6. 队列写明来源

`GET /api/v1/admin/background/queues` 每行加 `source_name`（字符串或 null），取自 `QueueProgress.Source`，插件用登记的名字。只在原因是限流或连不上时有值。

## 7. 界面

预览在 `temp/curation-review-20261228/ui-preview/`：`tree/frontend` 是改过的前端副本，`shots/` 是三种情形的截图，`shoot.sh` 重新截图。以用户确认的版本为准，正式实现从副本搬过来，再补测试。

- **状态判断只有一处**：新文件 `features/curation/identification-state.ts`，由来源、结论和 `unresolved` 得出状态和说法，来源对照与专辑页共用。顺序是已匹配 → 停用 → 已忽略 → 有冲突 → `unresolved` → 没认出 → 还没查。
- **列表标记**：查询出错用云加感叹号图标（`CloudAlert`），与“没认出”的放大镜区分，色调相同。读屏文字“外部来源查询出错”。
- **来源对照**：
  - 结论一栏第一行写“查询出错”或“等待重试”，第二行写原因和下次时间，例如“返回的内容无效 · 明天 10:20 重试”。出错的是别的来源时写出名字，例如 MusicBrainz 一行写“AcoustID 返回的内容无效”；
  - 来源名下面写“上次查询 2026-12-28 10:20”；
  - 操作与没认出相同：MusicBrainz 粘贴编号，插件找候选，头部“重新查询”；“确认都不匹配…”按 `dismissible` 显示；
  - “还没查”补上沙漏图标，与上下行对齐，头部小标签也不再用“没认出”的图标。
- **标题里的结论**：按“已认出 → 分不出版本 → 查询出错 → 等待重试 → 还没有结论 → 都没认出 → 线索不足”取第一个。有一个来源还没查完，就不写“都没认出”。
- **专辑页“外部识别”**：没有结论的来源也占一行，写状态、原因和下次时间；折叠时标题旁写“MusicBrainz 查询出错”。
- **曲库页**：“查询出错 N”与“有冲突 N”一样是链接，进“待处理 › 外部来源”，放在“等待重试”前面。
- **后台队列**：“来源暂时无法连接”改成“无法连接 MusicBrainz”，“来源限流”改成“MusicBrainz 限流”。
- **以后的时刻**：`shared/lib/time.ts` 加 `formatUpcomingTime`，当天写“10:50”，第二天写“明天 10:20”，再往后写日期和时间。来源对照、专辑页和后台队列都用它。
- 新文字中英文都写，遵守 `ui-copy-guidelines.md`。

## 8. 管家

- `admin-queues.md` 的“外部匹配”加“查询出错”一节：用 `list_inbox` 按 `category=source` 找 `state=query_error`，用 `get_match_results` 读原因；来源恢复了就 `recheck_release`；查得到版本就点名对应；确认没有才按 `scope=release` 忽略。来源仍连不上时留着，写明原因。
- 现有的“查询超时或来源报错导致核查没能完成时，保留待处理”不变。
- `list_unmatched`、`list_conflicts` 不加这些专辑，它们没有结论可列。

## 9. 合同

- `curation-match-results-contracts.md`：第 33 行起的 `match-results` 响应、第 76 行的重查范围、忽略与撤销。这份文件现在 28,906 字节，上限 32,768；写不下时把忽略与点名一段移到 `curation-admin-contracts.md`。
- `inbox-contracts.md`：`source.state` 的取值与优先级、排序时间，补上漏写的 `artwork` 类别。
- `curation-admin-contracts.md` 第 7.2 节：队列行数由 12 改为实际的 14 行，加 `source_name`。
- `steward-tool-contracts.md`：忽略的 `scope`。
- 前端 `component-catalog-features.md` 的 `SourceTable`。

## 风险

- 列表查询多扫一次工作行。`TestPostgreSQLCatalogIndexesCorrectionSummaryAndInboxParity` 固定了旧 SQL 的结果，没有查询出错的数据时两边应当一致。
