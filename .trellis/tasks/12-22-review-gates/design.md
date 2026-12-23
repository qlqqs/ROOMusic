# 设计

本文按实际做法写。

## 一、取值一致

**后端导出**：`backend/internal/app/api_enums_test.go` 的 `TestAPIEnums`，不连数据库。来源的种类、源码索引与收集器单测分别在 `api_enums_sources_test.go`、`api_enums_text_test.go`、`api_enums_index_test.go`、`api_enums_collect_test.go`，平时只改名称表。

- 一张表：对外名称 → 取值来源。来源的优先顺序：现有的取值函数（多在 `apicontract`）→ 按类型名或前缀从源码读常量 → 用语法树收集字面量（含 SQL 文本里的 `THEN '…'`、`ELSE '…'`）→ 最后才补常量。新增取值自动进清单，不靠人记得。
- 来源写错、收到 0 个值、遇到看不懂的写法都失败，免得清单悄悄变短。多出来的取值写明来自哪个文件或哪张表。
- 迁移约束只认单独限定一列取值的写法；同一条约束还带别的条件时不当作取值清单，否则后加的组合约束会让清单误报缺值。
- 结果与 `internal/app/testdata/api-enums.json` 比对，更新用 `ROOMUSIC_UPDATE_API_SAMPLES=1`。文件放在 `api-samples/` 外面：那里的每个文件都要对应一个响应样本。

**前端核对**：`frontend/src/test/api-enums.test.ts`

- `linked`：后端名称 → 前端用到它的常量。断言名称和取值两边都一致：后端多出的要补，后端停用的要删。
- `extra`：前端确实要多出的取值，各写理由，目前三处。
- `fixed`：不会单独增长的取值（两值开关、请求的回显、浏览器自己存的等），按取值本身登记并写理由，相同的只写一次；没人用的登记也失败。
- 用 TypeScript 语法树找出 `src` 里全部 `d.oneOf`、`d.oneOfOrOther` 以及包了一层的 `mediaSourceOf`、`manualFields`，不在 `linked` 也不在 `fixed` 的失败并给出位置。没有用运行时拦截：拦截要先加载全部解码器，漏加载的不会报错。

**只用于显示的字段**改用 `d.oneOfOrOther`，不认识的读成 `other`，显示函数给通用说明或不写。判断标准：代码只拿它查文案，不拿它决定流程。已知清单仍由 `linked` 核对，保证新取值有专门文案。

| 字段 | 不认识时 |
|---|---|
| 后台队列的原因 | 写状态本身 |
| 外部源与程序队列的停用原因 | “暂时无法使用。” |
| 整理模型的不可用原因 | “整理模型当前不可用。” |
| 代理测试的结果 | “代理连接失败。” |
| 模型检测的步骤 | “其他检查” |
| 操作的来源 | “其他来源” |
| 搜索命中的字段、署名角色 | 不写说明；署名角色写“署名” |
| 程序队列的暂停原因、匹配途径、备份失败阶段、撤销移除后的位置、歌词来源、修正的失效原因 | 不显示这些值，只是不让整块读不出来 |

播放区协议的 `lenient` 不在范围：协议规定客户端忽略不认识的取值。

**首次核对查出的差异**

| 取值 | 情况 | 处理 |
|---|---|---|
| “已忽略”的对象 `library_root`、`release_group_match` | 撤销模型归组或只认到专辑的匹配之后，“已忽略”整页打不开 | 前端补上。顺带发现值的形状也对不上（字符串、数组都有），改为原样收下、按类别显示 |
| 外部源的停用原因 `hash_changed`、`invalid_manifest` | 只写“暂时无法使用” | 写出具体原因 |
| 问题种类 `model_external_mismatch` | 迁移 0134 起不再产生，查询条件里还留着 | 后端四处条件合成一个常量并去掉它 |
| 队列原因 `waiting_retry` | 只写进内存，到不了接口 | 后端删掉 |
| 模型状态 `waiting_review`、模型不可用原因 `source_disabled` | 后端从不给出 | 前端删掉 |

## 二、表归属

`backend/internal/app/table_ownership_test.go` 的 `TestTableOwnership`，不连数据库。

- 读迁移得到现存的表，用语法树读非测试 Go 源码里的字符串（含拼接），找 `INSERT INTO`、`UPDATE … SET`、`DELETE FROM`、`MERGE INTO`、`TRUNCATE`。
- 归属按顶层能力包划分，`catalog/ingest`、`catalog/governance` 这类子能力单列。
- `sharedTables`：由一个以上能力写的表，写明负责方，其余写入方各一句理由，共 61 张。多一个、少一个写入方都失败。
- `dynamicTableWrites`：表名靠拼接得到的写语句，按“包.函数”登记写到哪些表和理由，共 16 处，这些表与其他写语句一起核对归属（写同一流程所建临时表的 1 处除外）。同类新增也失败。

## 三、前端边界

规则 `roomusic/module-boundaries` 在 `frontend/eslint/module-boundaries.js`，`eslint.config.js` 接入。

- 按解析后的真实路径判断，管静态导入、再导出和动态 `import()`。
- 功能之间只能引用对方的 `index` 与 `api/decoders`，另开放 `catalog/api/artist-summary`、`catalog/api/track-summary`、`steward/chat`；功能不引用 `app`；`shared` 不引用 `app` 和功能。
- 功能目录名从文件系统读，不写死名单。测试与 `src/test` 不受限。

现有 7 处都已改掉：governance 的 5 处与 `steward/components/suggestions.tsx` 改从对方的 `index` 引用；多个功能共用的 `utf8ByteLength` 从 `auth/account-rules` 移到 `shared/lib/bytes.ts`。

## 四、CI

- 新作业 `Backend analysis` 并行跑 `staticcheck` 与 `govulncheck`，版本写死，用 `go run <模块>@<版本>`。单独成作业，不拉长 `Backend`。
- `backend/staticcheck.conf` 关掉 ST1000、ST1003、ST1005、ST1016、ST1020、ST1021、ST1022，理由写在文件里。其余 28 条提示改代码清掉。
- `Configuration checks` 作业加 `bash scripts/playback-e2e-isolation.test.sh`。

`govulncheck` 依赖在线漏洞库，新公布的漏洞会让无关的改动也失败。这是想要的效果：发现后升级依赖。

## 五、后续候选

核对写表归属时看到、本轮不改的：

- `releases`、`release_groups`、`tracks`、`artists` 按列分属扫描写入与治理，现在只能登记成一方负责、另一方例外。
- `library_directory_states` 归 `library`，删除它的函数却在 `catalog/ingest`。
- `curation` 与 `catalog/governance` 在 `operations.Run` 之后直接补写 `operations`，可以由 `operations` 提供函数。
- 拼表名的写法跨归属最多，都已登记：`curation` 的全库重做清扫清空治理的 13 张表，`tagwriteback` 更新三张分析结果表，认领的两个函数移动、写回整理的四张表。
