# 受治理操作合同：撤销与操作记录

> 从[受治理操作合同](./governance-contracts.md)拆出，章节编号不变。

### 4.3 撤销与操作记录

- `POST /api/v1/operations/{id}/revert`（没有请求体）：先在事务外读一次记录只为按类型找到 `Kind`（不存在 `404 not_found`；类型未注册或本身是撤销
  `409 not_revertible`），其余判断都在 `Run` 里锁住原记录之后做：本身是撤销 `409 not_revertible`，已被撤销 `409 already_reverted`，
  目标的人工修改版本号（发行或专辑各自的 `edit_revision`）不等于记录的 `result_revision` `409 revert_conflict`，目标当前不可见 `404 not_found`。
  成功写一条 `revert` 记录（`reverts_operation_id` 指向原记录），返回 `{operation_id, reverts_operation_id, target_type, target_id, revision}`
  （M4 起；原来的 `release_id` 只适用于发行，开发阶段不做兼容）。指纹是 `{type: revert, operation_id}`。
- `GET /api/v1/operations?page=&page_size=&release_id=&group_id=`：按时间倒序（再按 ID 倒序）分页，默认 50、最大 100（`400 invalid_pagination`），
  可按发行（`release_id`）或专辑（`group_id`，M4）筛选，非 UUID 都是 `400 invalid_id`；**两个都给时取并集**（这个版本的记录加上这张专辑的记录，
  分页与 `total` 针对并集），`operations.List` 的参数相应是目标列表 `Targets []Target`。每条：`{id, type, created_at, actor:{id, username},
  release:{id, title, group_id, visible}|null, album:{id, title, visible}|null, changes:{kind, …}|null, reverts, reverted_by, revertible, origin}`。
  发行目标的记录 `release` 是目标**当前**的有效标题、所在组与可见性、`album` 为 `null`；专辑目标的记录反过来（目标已不存在时两者都是 `null`）。
  `changes` 是改动摘要（`release_correction`：每个字段的前后修正意图与当时的有效值；`release_group_change`：前后组 ID 与当时的组标题；
  `release_group_default`：前后的默认版本快照，见[默认版本合同](./default-version-contracts.md)；`release_issue_review`：问题与前后是否有核对，
  见[核对合同](./issue-review-contracts.md)；`release_claim`：来源版本与迁移、保留的各类，见[认领合同](./claim-contracts.md)），
  撤销记录的前后状态与它所撤销的操作相反；记录里的状态损坏时 `changes` 为 `null`，不让列表失败。
  `revertible` = 未被撤销 ∧ 本身不是撤销 ∧ 目标可见 ∧ 目标的 `edit_revision` 等于记录的 `result_revision`
  （`release_auto_correction` 看每个字段的当前写入者；艺人合并、改名、忽略候选按第 6 节判断）。展示信息由 `Kind.Describe` 按类型批量查询，不逐条查询；
  操作者用户名经 `identity.Guard.Usernames` 批量取。响应不含请求体、前后状态原文、路径与密钥。
- M7 A：列表另接受 `source=curation`、`provider`、`batch_id`，与目标筛选之间是“并且”（无效值 `400 invalid_input`，`batch_id` 非 UUID `400 invalid_id`）；
  属于批次的记录带 `batch_id`，不属于的省略这个键，所以既有样本不变。
- 列表经 `operations.Reader` 读取，`app` 建一份，网页接口与管家的 `list_operations` 共用。不带任何筛选时，`total` 取自它持有的缓存：
  键是 `catalog_read_versions` 的 `indexes`，每次写入 `operations` 都推进它，所以总数与现算一致，后台持续写入时每次读取仍重新统计；
  有效期 1 分钟只用来清掉旧键，共用的统计不随发起请求取消。带筛选的总数每次现算。
  包级 `operations.List` 供在事务里读取的调用方使用，不经过缓存。测试 `TestPostgreSQL(ReaderCountsAllRecordsOncePerRevision|ListInTransactionKeepsReaderCacheClean|ReadersKeepSeparateTotals)`。
- 记录永久保留，没有清理，不提供“回滚到某点”。

### 4.4 操作分组与按发行撤销批次

专辑详情的修改记录使用管理员接口 `GET /api/v1/operations/groups?release_id=&group_id=&limit=`。`release_id` 与 `group_id` 沿用单条列表的并集语义，包括该发行关联的操作、以该发行为来源的认领及该专辑组的操作。先筛选再按 `batch_id` 合组。无批号的记录各成一组。组按组内最新时间倒序，同一时间按组标识倒序。`limit` 默认为 8，接受 1 至 50 的整数。非 UUID 的筛选值返回 `400 invalid_id`，`limit` 无效返回 `400 invalid_input`。管理员权限校验先于参数校验。

响应为 `{items,total}`，`total` 是应用 `limit` 前的组数。`items` 每项为 `{batch_id,release_id,item,created_at,earliest_at,actor:{id,username},origin,type,types,count,field_summary,revertable,not_revertible_reason}`。无组时返回 `{items:[],total:0}`。无批号时 `batch_id` 为 null。`created_at` 与 `earliest_at` 分别为组内最新和最早时间，`actor`、`origin` 取最新记录，`type` 在类型不同时为 `mixed`，`count` 是筛选后组内操作数。任一记录当前可撤销时 `revertable` 为 true，`not_revertible_reason` 为 null。其余组显示当前原因，例如全部操作已撤销时为 `已撤销`。

`types` 为筛选后的组内操作类型汇总 `[{type,count}]`，按条数降序，同数时按类型名升序。单一类型的组也有一项，各项的条数之和等于组的 `count`。

`release_id` 取组内最新记录的发行主目标，包括以发行作为主目标的曲目操作。最新记录的主目标为专辑组或艺人时为 null。`count` 等于 1 时，`item` 返回与 `GET /api/v1/operations` 的 `items` 元素同形的操作，可用于单条撤销确认框。组内有多条记录时 `item` 为 null。

`field_summary` 是 `{field,target,count,shown_count}` 数组，`target` 取 `release` 或 `track`。字段写入的次数计入 `count`；只有有效值确实改变的条目才计入 `shown_count`。写入自动值时还要求结果有效值等于该次写入的自动值，明确清空按 null 判定。多次写入同一字段分别计数。没有逐字段投影的操作返回空汇总。例如续写三首曲目的自动标题，其中两首展示新标题，返回 `{field:"title",target:"track",count:3,shown_count:2}`。

批量操作按 `POST /api/v1/admin/curation/reverts` 撤销，请求为 `{scope:{kind:"batch",id:<batch_id>,release_id:<release_id>},cursor?}`，要求管理员、同源和 UUID 型 `Idempotency-Key`。提供 `release_id` 时，仅选该批次里主目标为此发行的操作（包括其曲目操作）及该发行当前所属专辑组的操作。只在记录中过滤关联到该发行的其他目标不会进入撤销。省略 `release_id` 时按原有范围处理整批。`release_id` 只接受 UUID，不能随 `kind:"provider"` 传入，否则返回 `400 invalid_input`。每段按时间倒序撤销最多 100 条，响应为 `{reverted,skipped:[{operation_id,code}],next_cursor}`。继续同一范围时传 `next_cursor`，等于 null 表示结束。已不能撤销的操作沿用单操作的错误码进入 `skipped`；其他可撤销的项继续处理。

迁移 0130 扩展 `curation_batches.tier`，手动整组采用创建一条已关闭的 `manual` 批次。参与的人工修正记录使用现有 `operations.batch_id` 外键，并与整批幂等收据在同一事务提交。自动整理的批次列表仍只列程序与模型批次。手动整组采用在专辑详情使用同一个 `curation/reverts` 入口，既有单条人工修正撤销器负责每个目标回退。降级清除人工批次关联与批次行，保留人工值和操作记录。

验证须覆盖混合类型、组时间顺序、无批号、总数和字段可见计数；按发行撤销须覆盖同批的其他发行保持原值、同组的默认版本、部分冲突跳过和人工批次撤销。单条记录先进 `limit` 会截掉组内的其余曲目，分组接口须先确定最近的组，再读取选中组的完整记录。

### 4.5 新增操作类型要改哪里

后端：

1. `operations.Type*` 加常量，写迁移放宽 `operations` 表对 `operation_type` 的约束。
2. 拥有业务表的包实现 `Kind`，由 `app` 注册；`Describe` 给出带 `kind` 的改动摘要。
3. 更新 `TestAPIEnums` 的清单，新类型与改动种类会自动出现在里面。
4. 操作记录的样本里录一条，连同它的撤销记录。

前端（`features/governance`）：

1. `OPERATION_TYPES` 加类型，`operationChangeDecoders` 加改动的解码。
2. `change-summary.ts` 补类型名、改动说明和撤销记录的说明。撤销记录带着原操作内容的，把 `kind` 加进 `undoneContentKinds`，说明才会反过来写。
3. `revert-operation-dialog.tsx` 的 `titles` 补撤销确认的标题。

前端漏改时，取值由 `api-enums.test.ts` 拦下，名称由类型检查拦下。前端遇到不认识的类型或改动，只有那一条写成“其他操作”“无法显示修改内容”，其余照常。

## 6. 撤销规则

> 强制撤销：只由全部重判方式二经 `Reverter.RevertForced` 进入（上下文标记 `operations.WithForcedRevert`，任何 HTTP 处理器都不设置），各执行器按[全库重做合同](./curation-redo-contracts.md)第 5 节选择越过哪些检查；非强制路径不变。依据见 [ADR 0011](../../../docs/architecture/adr/0011-library-redo-forced-revert.md)。

- 撤销是一次新操作，恢复的是前态的**意图**（没有修正、设值或设空；归组回到原组），不把历史有效值写回扫描列：因此撤销“从没有修正到设值”之后，
  显示的是**现在**的自动值，没有自动值时是现在的扫描值（重扫之后可能已不是修改前那一刻的值）。
- 只能撤销发行最近一次修改（`edit_revision` 相等）；撤销本身也递增版本号、写一条记录，**不能再被撤销**，需要时重新修改。没有链式恢复。
- 撤销只恢复这条记录改动过的字段，不碰其他字段。
- 自动层的写入与撤销不递增 `edit_revision`，所以不占用“最近一次修改”：自动写入之后，之前的人工修改仍可撤销。自动修改自己的撤销规则
  （按写入者判断、按批与按来源、撤销后不再提出）见[自动整理合同第 3.3 节](./curation-write-contracts.md#33-撤销与不再提出)。
- 归组的撤销仍按版本号规则；M7 C 起 `GroupChangeOperations(suppressions)` 必须传入“不再提出”的写入器：撤销来源为 `curation` 的归入时，
  同一事务里写 `group_join` 标记，后台不再把这个发行归入同一个专辑；人工归组的撤销不写。归组记录的后态多了 `action`（`join | detach`），之前的记录没有它。

- 艺人合并、改名及忽略候选按意图和涉及艺人的后续操作判定，支持倒序撤销。列表批量判断与事务内的检查共用同一规则。撤销时先锁原记录，为将重新引用的历史操作取 `FOR KEY SHARE`，再取 CATP 和 UUID 升序的艺人行锁。迁移 0066 将 `operations.created_at` 默认值改为插入时的 `clock_timestamp()`，使持 CATP 写入的操作按实际写入顺序比较。回退恢复 `now()`。恢复细目与自动合并标记见[艺人合同](./artist-contracts.md)。

## 本地推断的撤销

`local_model_grouping` 操作保存原分配与新分配。仅现持有者可撤销，恢复旧分配后请求重扫；撤销标记绑定根、目录和规范化成员位次。本地署名沿用字段撤销，段依附当时的 operation_id；恢复字段 owner 时同时恢复该 owner 的署名段。

整理队列的批量重查与搁置重试沿用按管理员和 UUID 幂等键重放的约定。排队与返回数量的收据在同一事务提交，重放返回第一次的数量。接口和重试范围见[自动整理合同](./curation-contracts.md)。


## 自动匹配与派生操作

`operations_match_writes(operation_id,match_operation_id)` 将自动认到版本或发行组后的派生治理操作关联到主对应操作。写入与操作日志共用事务。按范围撤销只取仍有效的对应及其关联操作，完整请求收据存于 `curation_match_revert_receipts`。版本字段分步、筛选、重放和程序换版的合同见[自动整理合同](./curation-contracts.md)。
