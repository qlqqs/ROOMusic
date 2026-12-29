# 规模优化收尾小修

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。依据：`temp/scale-review-20261228/backlog.md` 的“交付时要列的遗留”中 scan-batch、platform-runtime、personal-reads 三条，以及第五轮候选的“日志量”。四项互不依赖，放在一个子任务里一起实现、一起测试。

## 目标

收掉审查中发现、改动很小的四处：一条已经没有查询使用、扫描时仍要维护的暂存索引；播放区 HLS 列表的压缩判断与全站规则不一致；Subsonic 收藏里不可用专辑的名字为空；客户端整库同步时访问日志把内存里的警告挤掉，管家和诊断页看不到较早的问题。

## 现状（集成分支 e57bf0a1，路径省略 `backend/`）

- 暂存索引：`migrations/0168_scan_staging_unlogged.sql:3-5` 建了部分索引 `scan_observations_artwork_scope_idx (scan_run_id, root_id, organization_scope, md5(observation->>'artwork_scope')) WHERE observation ? 'artwork' OR observation ? 'artwork_deferred'`。scan-batch 把“同一封面范围只留第一份内嵌封面”改成内存集合后，生产代码不再按它查（scan-batch 测试代理核实）；每次扫描写入带内嵌封面的暂存行时仍要算 md5、写索引。`internal/platform/postgres/migrations_rollback_integration_test.go:1630-1650` 核对 0168 前后的索引存在。
- HLS 压缩：`internal/zones/httpapi/stream.go:140` 的 `acceptsGzip` 只看 `Accept-Encoding` 里是否出现 `gzip`，`gzip;q=0` 也压缩。全站压缩中间件 `internal/platform/httpserver/compress.go:233` 的 `acceptsGzip` 已按 q 值判断（q 为 0 不压缩）。两处规则不一致。
- 不可用收藏专辑：`internal/personal/favorite_collection.go:82` 起 `collectFavoriteAlbums` 给已不可用的收藏专辑造占位，只填 `ReleaseSummary.Title` 与 `Artist`；`internal/subsonic/entities.go:104` 的 `Album` 取 `Representative.AlbumTitle` 作 `name`/`sortName`，于是 `getStarred2`（及 `getStarred`）里这些专辑的名字是空串。personal-reads 当时要求输出逐字节不变，没修（PR-C4）。
- 日志环：`internal/platform/diagnostics/logs.go:14` 内存环容量 1000 条。每个 HTTP 请求一条 Info 访问日志，客户端整库同步 20 万张的封面就有约 20 万行，几秒内把环换一遍。按“警告以上”读取的三处（`platform/diagnostics/httpapi/handlers.go:49` 诊断页 `problem_logs`、`steward/reports/redaction.go:72` 管家报告、`platform/diagnostics/stewardtools/tools.go:59` 管家日志工具带级别筛选时）因此只看得到最近 1000 条里的警告。

## 要求

### R1 删掉不再使用的暂存封面索引

- 新增迁移 0201 删除 `scan_observations_artwork_scope_idx`，回退迁移按 0168 的定义重建。
- 先核实：生产代码（含 `internal/catalog/ingest`、`internal/library` 与 EXPLAIN 用例）没有按 `md5(observation->>'artwork_scope')` 或这组列查询暂存表；如果有，停下并在报告里说明，不删。
- 同步迁移号样本：`internal/app/testdata/api-samples/diagnostics/admin.json` 与 `inbox/open-report.json`、`inbox/report-closed.json`、`inbox/report-fix.json`、`inbox/report-opened.json` 为 201，`system/backup-restore-preview-newer-version.json` 为 202。

### R2 HLS 列表的压缩判断与全站一致

- 播放区 HLS 列表复用全站中间件的 `Accept-Encoding` 判断（导出一个函数，删掉 `zones/httpapi` 里那份），`gzip;q=0` 时不压缩。其他情况（列出 gzip、带正 q 值、不列）结果与现在相同。

### R3 不可用收藏专辑在 Subsonic 里带上名字

- `collectFavoriteAlbums` 的占位同时填 `AlbumTitle`（取收藏时保存的标题），`getStarred2`、`getStarred` 里这些专辑的 `name`/`sortName` 不再是空串。可用的专辑与网页收藏页的输出不变。

### R4 警告以上的日志单独留一个环

- 日志处理器把级别为警告及以上的记录另存一个环（容量与主环相同），不被 Info 访问日志挤掉。
- `Recent` 的筛选最低级别为警告或以上（或指定的级别是警告、错误）时读这个环，其余筛选条件照旧；不筛级别时仍读主环，输出与现在相同。
- 主环满了以后，警告环里的较早警告仍能按级别读到；两环都在内存，重启清空，与现在相同。

## 主代理决定

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| SF-A1 | R2、R3、R4 是行为变化（修正与诊断改进），按父任务 D7 由主代理决定、交付时汇报 | R2 让 `gzip;q=0` 的客户端拿到未压缩的列表，符合 HTTP 语义；R3 把空名字改成收藏时的标题；R4 只让按级别筛选的读取看到更早的警告 |
| SF-A2 | 艺人摘要计数改读艺人缓存（artist-counts 的 AC-A8 遗留）不做 | `catalog.NewStore` 每次新建一套缓存，事务内或临时创建的存储一读缓存就会整份构建全部艺人的计数，要区分共享存储得改装配；收益只在收藏、评分了“群星”这类超大艺人时才有 |
| SF-A3 | 合并巡检按组跳过没有变化的“同一外部发行”组不做，列入交付遗留 | 预览的输入分散在扩展链接、发行结构、整理证据、并入记录、待处理项与封面文件是否存在，要逐项做指纹，漏一项就会留下过期的并入建议；只影响手动模式下积压大量未处理组的库 |
| SF-A4 | 警告环容量取 1000（与主环相同），不做按模块分环 | 警告在正常运行时很少，1000 条足以覆盖一次排查；按模块分环增加读取规则，收益不明 |

## 主代理决定（实现后）

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| SF-A5 | 接受实现代理改了允许清单外的 `platform/httpserver/frontend.go`（同包调用随函数导出改名）与 `platform/diagnostics/logs_c9_test.go`（两处内部字段名） | 不改编译不过；都只改名字，断言与行为不变 |
| SF-A6 | 接受 HLS 列表对 `x-gzip` 这类只含子串的写法不再压缩 | 与全站中间件、静态文件同一个判断；旧写法按子串匹配本来就不对 |
| SF-A7 | 收藏时保存的标题为空的不可用专辑，`name` 用网页收藏页同一句占位文字 | 占位取自同一个 `personalAlbum`，两边一致 |
| SF-A8 | 主代理把 ADR 0005 第 93 行的“日志环最近 1000 条”补上警告环 | docs 不在实现代理的允许范围 |
| SF-A9 | `TestPostgreSQLSubsonicStarred2MatchesPagedReads` 的参照 `legacyStarred2` 由测试代理补上 `AlbumTitle`，并注明是 R3 的有意变化 | 这条用例逐字节对照改前写法，R3 正是要改掉空名字；只改占位一处，其余输出仍要逐字节相同 |

## 验收

- 单元：
  - R2：`gzip`、`gzip;q=0`、`gzip;q=0.5`、`br, gzip`、`identity`、不带头、多个 `Accept-Encoding` 头，播放区 HLS 列表与全站中间件判断相同。
  - R4：主环被一千多条 Info 挤满后，按警告以上读取仍能拿到更早的警告；不筛级别时输出与改前逐条相同；`Level` 指定为 `warn`、`error` 与 `MinLevel` 的组合；`Limit`、`Start`/`End`、`Module`、`Detail` 照常生效。
- 集成：
  - R1：迁移到 0201 后索引不存在，回退到 0200 后索引按 0168 的定义恢复（含部分索引条件）；暂存写入与现有扫描用例照常通过（只跑与暂存、封面范围相关的定向用例）。
  - R3：收藏一张专辑后让它全部曲目缺失，`getStarred2` 与 `getStarred` 里它的 `name` 等于收藏时的标题；可用专辑的输出不变。
  - 接口样本：迁移号样本按 R1 更新；涉及的 Subsonic 收藏样本（若有）重录；前端契约测试通过。
- 门禁与规范：依赖方向、取值对照、表归属、管家路由覆盖门禁通过；`check-specs.py` 通过。规范：`library-scan-pipeline.md` 或暂存相关规范里提到这条索引的地方、`subsonic-endpoints-contracts.md` 的收藏一行（若写了占位字段）、诊断日志相关规范（警告环）。

## 不做

- 不改暂存表的其他索引与持久性。
- 不改全站压缩中间件的类型白名单与排除规则。
- 不改网页收藏页、评分页的输出。
- 不改日志的磁盘轮转、访问日志的级别与内容。

## 规划决定

- 路线：父任务 D7，用户授权主代理自定。选定者：主代理。
- 选定结果：按 R1–R4 实施，接受 SF-A1–A4。
- 理由：四处都是审查时核实过的小问题，改动面小、各自可测；R1 去掉扫描时无用的索引维护，R2–R4 修正规则不一致、输出缺字段和大曲库下诊断信息丢失。
