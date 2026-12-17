# 设计：署名核对项依据失效后收尾

## 边界

后端改动都在 `backend/internal/curation`（含 `stewardtools`、`model/scheduler.go`）；前端只改 `features/governance` 的判定解码和提示。不加迁移，不改提案生成。

## 1. 前提判定（规则一处）

文件 `verification.go`。

- 在 `creditCandidate` 完成提案与署名位置校验后，读取 A（`p.Local.ArtistID`）当前的 MusicBrainz 艺人对应：`external_links WHERE object_type='artist' AND object_id=A AND source='musicbrainz'`。
  - 等于 `p.External.ArtistID`（MBID 比较忽略大小写）：返回候选和新错误 `operations.Conflict("already_linked", "本地艺人已对应此 MusicBrainz 艺人。")`。
  - 是其他 MBID：返回 `staleVerification()`。
- 删除 `verificationWrite.check` 里人工路径专用的已对应检查（第 510–518 行）。`check` 会在写入事务内重算 `verificationPlan`，这一步已经覆盖同样的判断，而且模型路径也会经过它，所以写入前就能发现，不会走到 `applyLinks` 的 `nothing_to_apply`。
- 新增 `creditPremise(ctx, q, item) (VerificationCandidate, premise, error)`，供清扫、人工判定和过期处理共用。它判断的是“依据本身是否失效”：
  - 提案必须存在且为 `open`、来源对应仍有效、署名位置仍一致；否则为 `stale`。
  - 不要求待定项的 evidence 与提案 evidence 相等。evidence 不同但提案有效的项，属于程序刷新了依据，交给 `HandleStaleVerification` 重排。
  - 再按上一条检查 A 的对应，结果为 `already_linked` 或 `stale`。
  - 优先和 `creditCandidate` 共用查询，只把 evidence 相等校验做成可选，不另写一套 SQL。

## 2. 收尾

新文件 `credit_superseded.go`，提供 `closeSupersededCredit(ctx, tx, item, premise, candidate)`，调用方负责加锁：

- `already_linked`：
  - 待定项改为 `status='resolved'`、`resolution='already_linked'`；
  - 清空 `shelved_reason`、`shelved_reason_en`、`model_stop_code`、`conversation_id`、`claimed_at`、`next_attempt_at`；
  - `evidence` 去掉 `rejudge`，写入双语 `decision_reason`；
  - 提案改为 `accepted`；
  - 调用 `queueCreditMerges(ctx, tx, item, candidate)`。
- `stale`：待定项改为 `resolution='stale'`，其余字段同上；提案为 `open` 时改为 `stale`。
- 两种都把该项 `status='open'` 的 `curation_model_exceptions` 标为 `superseded`，写法与 `work_states.go:215` 一致。
- 更新语句带状态条件，只处理传入时的状态，避免重复收尾；改动 0 行时返回 `item_stale`。

## 3. 三个入口

1. 清扫 `Writer.CloseSupersededCreditItems(ctx) (int, error)`
   - 粗筛 SQL：`kind='verify_artist_credit' AND artist_web_generation IS NULL`，状态为 `waiting_model`、`waiting_route`、`shelved` 或 `resolved/undetermined`，并且满足下列任一条件：
     - A 有 MusicBrainz 艺人对应；
     - A 已重定向（`artist_overrides.redirect_artist_id`）；
     - 提案缺失或不是 `open`；
     - 不满足 `proposalSourceExists`；
     - 发行工作状态的 `identity_digest` 与提案不同。
   - 逐项在独立事务中 `FOR UPDATE SKIP LOCKED` 重读，用 `creditPremise` 复核，失效的交给第 2 节收尾。
   - 在 `model/scheduler.go:236` 的 `MaterializeVerificationItems` 之后调用（同一条件块内），这样领取前就能清掉。
2. 人工判定 `DecideVerification`（`verification_decision.go`）
   - 对 `verify_artist_credit`：
     - 如果项已是 `resolved` 且 `resolution` 为 `already_linked` 或 `stale`，直接返回该结果（幂等）；
     - 否则在状态校验和 `LockAutoRelease` 之后调用 `creditPremise`。失效时收尾，不写 `curation_verification_decisions`，返回 `{pending_item_id, resolution}`，不带 `operation_id`。
   - `VerificationDecisionResult.OperationID` 改为 `omitempty`。
   - 两种情况都不经过 `runMatchOperation` 和幂等键记录，重发靠“已结案即返回原结果”保证结果一致。
3. 模型路径
   - `stewardtools/verification.go`：
     - `prepareVerification` 遇到 `already_linked` 时设 `v.superseded`；
     - `submitVerification` 在 `stale` 分支之前处理它，调用新的 `Writer.CloseSupersededCredit(ctx, item, conversation)`：校验该项仍归本会话领取，然后收尾，返回 `{"status":"already_linked"}`；
     - `ApplyVerification` 返回 `already_linked` 时同样处理，覆盖预检和写入之间才建立对应的情况。
   - `HandleStaleVerification` 的署名分支先调用 `creditPremise`：
     - 失效时收尾，返回不重排；
     - 有效但 evidence 不同时，沿用原来的重排逻辑。
   - 模型路径的收尾也要计入模型答复次数，与 `ResolvePendingItem` 一致：`stale` 不计，`already_linked` 计。

## 4. 前端

- `api/decoders.ts:1215`：`resolution` 增加 `already_linked`、`stale`，`operation_id` 改为可选；类型随之更新。
- `artist-candidate-pane.tsx:173`：成功提示按 `resolution` 选择文案。`already_linked` 和 `stale` 不显示 `UndoOperationButton`。列表刷新沿用现有的失效处理。
- 文案进 i18n 消息表（中英），按 `ui-copy-guidelines.md` 的规范来写。

## 兼容与回退

- 不改表。旧版本不认识 `already_linked`，但只有新代码会写这个值。回退到旧版本后，这类项保持已结案，不会重新出现。
- `operation_id` 缺省只出现在新增的两种结果里，原有结果的响应不变。
- 回退方式：还原提交即可，不需要处理数据。

## 取舍

- 不在提案生成时过滤：清扫已经覆盖，生成端还要处理离线和对应尚未建立的时机，改动面更大。
- 清扫放在调度器里：模型没配置时，署名核对项本来也不会进入模型；这种情况下人工判定会按 R4 收尾，不会卡死。
