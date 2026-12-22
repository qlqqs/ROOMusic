# 管家运行时合同：共享写入与确认

> 从[管家运行时合同（C2–C10：对话、MCP、治理、审查、联网与后台运行）](./steward-runtime-contracts.md)拆出，章节编号不变。

## C6 共享写入与确认合同

### 范围与签名

适用 `catalog/governance/stewardtools`、`operations/stewardtools`、`tool`、`runtime`、`httpapi` 与 MCP。
治理适配器只调用现有 Executor；撤销通过已登记的 `operations.Kind`，修正与认领另实现可选 `operations.RevertPreviewer`，
分别读取当前扫描值和投影多目标人工意图。`Preview(ctx,caller,input)` 返回 `{target,changes:[{field,before,after}],summary}`，只读、不替代最终校验。
新增包依赖 `catalog`、`catalog/governance`、`operations`、`platform/uuid`、`steward/tool`，在 app 依赖登记与工具装配中同步注册。

迁移 `0054_steward_plans.sql`（带 down）：`operations.origin jsonb`；会话 `auto_approved_tools text[]`；工具调用
`idempotency_key uuid`（数据库生成并保存）与 `awaiting_confirmation` 状态；以下两表随会话删除：

- `steward_plans`：id、conversation_id、user_id、status（pending/applied/declined/expired/superseded）、digest、expires_at、created_at、updated_at；每个会话至多一条 pending；conversation_id 另有普通索引，覆盖历史查询与级联删除。
- `steward_plan_items`：id、plan_id、tool_call_id、position、tool_name、input（jsonb）、preview、revertible、idempotency_key、decision（pending/accepted/declined）、result（jsonb）、operation_id。

### 工具与输入

以下治理工具均要求管理员、输出含不可信资料；read 两项，其余 shared。路径 ID 变成下面列出的工具字段。
接受可选展示依据 `basis={source:local|external|mixed,note}` 的 shared 工具可带改法选择。模型输入只允许工具支持的 `kind` 和可选来源选择 `source`（1 至 40 字）；`step` 使用步骤文字 `step`（1 至 80 字）和可选 `then`（至多 80 字）。提交 field、current、other 或 next 会使输入无效。

方案项创建时将完整改法存入 `steward_plan_items.preview.outcome`。事件和会话详情把同一快照投影为 `items[].outcome`。旧方案可从原输入恢复 step 文字；没有字段值快照或适用改法的其余项返回 null。方案摘要绑定原始输入；操作指纹与幂等沿用业务参数和调用标识。

| kind | 后端填入确认卡的内容 |
| --- | --- |
| keep | 核对问题的中文字段名、完整现值，以及选中有效外部层的 other 和 source。归组与缺曲核对分别展示当前组和缺曲数。 |
| adopt | 单字段修正可选择有效外部来源，后端填写 current 和作为 next 的外部值。采用 MusicBrainz 名称接口按生效的目标、字段与依据操作自动生成。 |
| set | 单字段设值或留空、指定艺人主名和设置默认版本按实际预览的 before、after 填写 current、next。 |
| step | 保留模型提出的 step 和 then。 |

值没有展示长度上限，空字符串代表空值。需要选择来源时，按实际字段、曲目和有效外部层匹配。未指定来源时按后端层序读取。清除修正和恢复自动艺名沿用 changes 展示，多字段改动在 changes 中逐项展示；歌词正文沿用送审省略规则。这些情况仅接受 step 或省略改法。认领、并入、拆分、归组调整、忽略候选、匹配外部对应及撤销同样仅接受 step 或省略。

| 工具 | 输入要点 | 可撤销 |
| --- | --- | --- |
| correct_release | release_id、expected_revision、changes，与 HTTP 修正体相同 | 是 |
| change_release_group | release_id、expected_revision、action=join/detach；join 带 group_id | 是 |
| set_default_release | group_id、expected_revision（组版本）、release_id（UUID 或 null，必须出现） | 是 |
| review_release_issue | release_id、expected_revision、issue、action；review 带 basis_token，unreview 不带 | 是 |
| preview_release_claim（read） | release_id、source_release_id；返回 token、revision、source_revision 与逐项去向 | — |
| claim_release | release_id、expected_revision、source_release_id、source_revision、preview（预览返回的 token） | 是 |
| merge_artists | artist_id、expected_revision、source_artist_id、source_expected_revision | 是 |
| preview_artist_split（read） | artist_id、mode、name_key_ids、可选 group_ids；返回 basis 与范围 | — |
| split_artist | artist_id、expected_revision、mode、name_key_ids、group_ids、basis_token、target，与 HTTP 拆分语义相同 | 否 |
| rename_artist | artist_id、expected_revision、mode=set/auto；set 带 name，auto 省略 | 是 |
| ignore_artist_candidate | artist_id、expected_revision、other_artist_id、other_expected_revision、key_pairs、ignored | 是 |
| revert_operation | operation_id | 否 |
| regroup_local_files | root_id、directory、albums[].files[]；普通文件给根内相对路径 path、disc、track，CUE 父音频给 path 和 tracks[].{track_id,disc,track} | 是 |

HTTP 的问题核对与艺人拆分原有 `basis` 是令牌；工具为避免与展示对象重名，令牌改叫 `basis_token`，进入既有命令前映射回去。
`get_release_issues` 现在保留 fields/grouping/missing_tracks 的 basis；核对人仍不外发。
模型不提供幂等键；对话直接调用与方案项复用调用上保存的键。MCP 每次调用由入口生成键，成功操作保存在 operations。
shared 输入在预览与执行前检查解码后的键和值，含空字符时返回 `validation_failed`，避免写 jsonb 时变成存储错误；字面量 `\\u0000` 仍是合法文本。

### 运行、接口与事件

鉴权先于审批：成员工具列表没有 shared，直接调用也返回 permission_denied，模式不改变这个结果。
assistant 下本步未免确认的 shared 先鉴权、schema/业务输入校验并 Preview，合成一份方案；其他 read/personal 调用照常按顺序执行。
方案与调用的 awaiting_confirmation 在同一事务保存，24 小时到期；摘要是按 position 排列的
`(tool_name,规范化 JSON input,position)` 序列的 SHA-256。发 plan 后以 awaiting_confirmation 结束，不继续调用模型。
operator 或 assistant 下可撤销工具命中会话 auto_approved_tools 时直接经 Invoke 执行；不可撤销工具在 assistant 模式每次确认。
一步结束时若已取消，不创建方案；已预览的待确认调用以 cancelled 收尾并补齐工具结果，done.reason 为 cancelled。
直接执行遇到 database_unavailable 时，按原幂等键再调用一次，由 operations.Run 对账；仍不确定时结束本轮，不把确定失败的工具结果回给模型。

`POST /api/v1/me/steward/conversations/{id}/plans/{plan_id}/decision` 只接受已登录用户（同源守卫），请求：

```json
{"digest":"摘要","accepted_item_ids":["方案项 UUID"],"auto_approve_tools":["correct_release"]}
```

检查顺序：会话归属 → 方案属于会话且 pending → 未过期 → digest 一致 → 会话空闲。随后验证选择的 ID 属于方案、
auto_approve_tools 属于方案工具且无重复，每个工具必须可撤销且本次至少接受一项；否则 400 invalid_input，确认事务整体回滚。
同一事务记录逐项取舍、保存免确认工具名并占用会话。
逐项执行 accepted，每项独立进入 operations.Run（revision、幂等和记录）；业务失败保存其错误码，不阻止后续项。
同一方案按 position 执行。前项成功收据中的连续版本变更只属于该目标对象；后项的预期版本若位于这段连续变更内，执行前把对应参数推进到末端版本。主目标、认领来源、合并来源、候选另一方和拆分恢复目标分别匹配；曲目修正使用曲目版本，曲目级问题核对使用发行版本。执行器仍在事务内核对实际版本、预览令牌和业务条件。中断恢复与重审从本方案较早位置的成功收据重建版本链，沿用原幂等键。存储的 input、方案摘要与审查快照使用原始参数。逐项复核仅接受本轮已提交操作能解释的目标版本变化与最近操作计数增量，字段值、问题状态、外部证据、预览或其他绑定内容变化时要求重审。
核对问题的预览保留完整问题键。曲目级问题的目标显示“专辑名 · 曲序 曲名”，多碟发行的曲序显示为“碟号-序号”。
未选项保存 `declined_by_user`；空 accepted_item_ids 表示不修改。结果写进方案项、工具调用与工具消息的同一事务，之后继续模型循环。
数据库暂不可用导致提交结果不确定时，自该项起保留未完成的项，等待按原顺序对账。
已处理方案再次提交 decision 被拒；中断后 continue 只恢复已经由确认事务批准而尚无结果的项，复用原幂等键。
只有确认接口与显式 continue 恢复执行；普通新消息在追加事务内收尾 applied 方案中尚无结果的 accepted 项：
按原幂等键只读查询 operations，有记录则写回操作结果与 operation_id，无记录则记 not_executed；未选项补 declined_by_user。
方案项、工具调用、工具结果消息与用户新消息一起提交，查询失败则整体回滚，不重新执行旧项。查询由 app 注入 operations.LookupResult，runtime 不访问业务私有表。

SSE 沿用公共信封：

```text
event: plan
data: {"type":"plan","step":1,"plan":{"plan_id":"…","digest":"…","expires_at":"…","status":"pending","items":[{"id":"…","call_id":"模型调用 ID","tool":"correct_release","target":"显示名","changes":[{"field":"title","before":"旧","after":"新"}],"revertible":true,"basis":null,"outcome":{"kind":"set","field":"标题","current":"旧","next":"新"},"decision":"pending"}]}}
event: done
data: {"type":"done","step":1,"end":{"reason":"awaiting_confirmation"}}
```

待确认调用在生成方案时先发一次 tool_started、无 tool_finished；确认后同一 call_id 再发 tool_started/tool_finished。
应用方案的工具事件和 continue 重发 plan 时，这些事件不带 step；output 是现有 HTTP 写接口结果，含 operation_id。
方案结果消息的来源标记同时保留 Untrusted 与 Truncated，与普通调用一致。
`GET` 会话详情增加 `pending_plan`（无则 null）及 `plans`（按创建顺序，含历史状态；项另有 result、operation_id）。
方案不向前端暴露执行输入、持久化工具调用 ID、幂等键；call_id 是模型协议 ID，用于匹配已有事件。

GetConversation 使用 READ COMMITTED 事务与 FOR UPDATE 会话锁，读取与确认都会判定过期并保存收尾结果。
用户新消息在追加事务内将未过期 pending 方案 superseded，已经过期的保持 expired。两类失效都为项保存 not_executed 工具结果。
ReleaseConversation 和启动恢复只中断 running 调用，不中断 awaiting_confirmation。普通 continue 遇到 pending 时重新发 plan/done，
不请求模型；重放在尚有 awaiting_confirmation 的助手步骤之前停止，避免缺少工具结果。
新建时省略模式或传空字符串，使用个人设置的 `default_mode`。新建/PATCH 接受 assistant/operator/steward。PATCH 模式需要会话空闲且无 pending 方案。

### 错误矩阵

| 条件 | 响应或工具结果 |
| --- | --- |
| 会话/方案不属于本人、方案不在此会话或已处理 | 404 plan_not_found |
| 方案过期 | 409 plan_expired |
| 摘要不同 | 409 plan_digest_mismatch |
| 正在运行，或带 pending 方案切换模式 | 409 conversation_busy |
| 选择了未知/重复项、未知/重复/不可撤销/本次未接受任何项的免确认工具 | 400 invalid_input，确认事务回滚 |
| 未知模式 | 400 invalid_request |
| 成员调用 shared | permission_denied，任何模式均不执行 |
| 未选择项 / 过期或新消息作废 | declined_by_user / not_executed |
| 执行时版本、令牌、撤销状态变化 | 沿用对应 Executor 错误码，如 revision_conflict、issue_changed、claim_changed、revert_conflict |

### 正确、基线、错误与测试要求

正确：用户仅勾选一项，只有那项进入 Run，其他项成为 declined_by_user；其中一项 revision 冲突仍执行后续项。
基线：旧 HTTP Spec 不传 Origin，来源为 null，指纹和结果不变；operator 仅跳过审批。
错误：将模型参数 `approved=true` 当许可，或在重放里把 awaiting_confirmation 当 interrupted。正确做法是只消费后端会话策略与确认事务保存的取舍。
测试断言：生成方案无曲库写入；各拒绝分支无 Executor 调用；新消息/到期补齐工具结果；只读令牌隐藏且拒绝 personal 写入/shared；
读写令牌直接执行并记录 token_id；断开后复用键，不重复写入；来源字段与 JSON/SSE 形状；成员各模式权限一致；注入内容不能批准方案。
