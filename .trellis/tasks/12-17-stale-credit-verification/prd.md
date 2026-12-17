# 艺人署名核对项前提失效后自动收尾（issue #4）

来源：GitHub issue #4（0.8.30，飞牛安装）。

## 目标

艺人署名核对项（`verify_artist_credit`）要问的是“这条署名里的本地艺人 A 是否就是 MusicBrainz 艺人 X”。如果 A 已经有 MusicBrainz 对应，或者 A 被合并、署名改了、提案失效，这个问题就不再成立。这类项要由程序自动收尾，不能永远留在待处理里，也不能让管理员无论怎么操作都失败。

## 现状与根因

- 人工点“同一身份”：`verificationWrite.check` 发现 A 已有对应后返回 `409 item_stale`“请重新核对”（`backend/internal/curation/verification.go:510`）。可是没有任何路径能把这一项重新核对完，所以每次都报错。
- 重试后交给模型：`creditCandidate`（`verification.go:226`）不检查 A 的现有对应。模型提交“同一身份”后，`applyLinks` 发现对应已存在，结果为 `unchanged`，没有写入任何内容，于是返回 `409 nothing_to_apply`（`external_link.go:368`）；A 对应的是另一个 MBID 时返回 `occupied`。`submit_verification` 只处理 `item_stale`（`stewardtools/verification.go:122`），遇到这两个码直接失败。模型没交出结果，这一项被重新搁置成“模型没给出结果”（`model_failures.go:344`）。
- 重试搁置项（`RetryCuration`，`recheck.go:33`）只把项重新排进队列，不检查依据。
- 生成提案时也不检查 A 是否已有对应（`program/artist_links.go` `identifyArtists`），所以不需要管理员先操作，也可能产生这种前提失效的项。
- A 被合并、署名改了、发行重新识别导致提案变为 `stale` 时，`creditCandidate` 会返回 `item_stale`。人工判定同样是 409 死路；搁置项不会被任何程序处理。

## 已定决策（用户 2026-12-17 选择）

1. 依据失效时自动收尾：程序发现后直接移出待处理，不再交给模型；管理员此时点判定也不报错，顶部提示这一项已移出。
2. A 已对应的正是该项建议的同一个 MBID 时，按“已确认同一身份”结案，并像正常确认一样排查库里其他同名、同对应的艺人要不要合并（`queueCreditMerges`）。
3. 建 Trellis 任务，按流程派 Codex 实现和测试。

## 需求

- R1 前提规则只写在一处：署名核对项的依据判定统一检查 A 当前的 MusicBrainz 艺人对应。结果分三种：
  - 依据有效；
  - 已对应同一 MBID（`already_linked`）；
  - 依据失效（`stale`）：A 对应的是其他 MBID，A 被合并或署名位置变了，提案不再是 `open`，或来源对应已撤销。
  - 提案仍为 `open`、只是程序刷新了 evidence 的项，不算依据失效，仍按现有逻辑用新依据重排一次。
- R2 收尾结果：
  - `already_linked`：待定项结案，`resolution=already_linked`；提案标为 `accepted`；按同一身份排查合并（`queueCreditMerges`）。
  - `stale`：待定项结案，`resolution=stale`；提案还是 `open` 时标为 `stale`。
  - 两种结案都清掉搁置原因与领取信息，该项的未决模型例外一并结束。不产生外部对应写入，也不写人工判定记录。
- R3 自动收尾：模型调度器每轮在物化核对项之后执行一次清扫。对象是未在处理中的署名核对项（`waiting_model`、`waiting_route`、`shelved`，以及 `resolved/undetermined`），用 R1 判定后按 R2 收尾。清扫先用低成本的 SQL 粗筛，再逐项用 R1 判定。
- R4 人工判定：`POST /admin/curation/verifications/{id}/decision` 遇到依据失效的署名核对项，无论选的是同一身份还是不同身份，都按 R2 收尾并返回 200，`resolution` 为 `already_linked` 或 `stale`，不带 `operation_id`。已经按这两种结果结案的项，再次提交时返回同样的结果，不报 409。
- R5 模型路径：`submit_verification` 在预检或写入时遇到 R1 的两种失效结果，都按 R2 收尾并返回成功状态，不再以 `nothing_to_apply` 或 `occupied` 失败。署名核对项的过期处理（`HandleStaleVerification`）遇到依据失效时直接收尾，不再重排给模型。
- R6 前端：判定接口的解码器接受 `already_linked` 和 `stale`，`operation_id` 可以缺省。收尾后用顶部提示告知结果，不带撤销按钮，列表随之刷新。提示文字：
  - `already_linked`：“本地艺人已对应这个 MusicBrainz 艺人，已按同一身份结案。”
  - `stale`：“这一项的依据已变化，已移出待处理。”
  - 英文写法按界面文字规范。

## 验收标准

- A1 搁置的署名核对项，A 后来对应到同一 MBID：经过一轮调度器清扫后，该项变为 `resolved/already_linked`，提案为 `accepted`，其他关联同一 MBID 的本地艺人出现对应的 `verify_artist_merge` 项，待处理列表不再显示该项。
- A2 A 对应到其他 MBID，或 A 被合并、提案变为 `stale`：清扫后该项变为 `resolved/stale`，提案为 `stale`。
- A3 依据有效的署名核对项不受清扫影响；在处理中（`in_progress`）的项不被清扫。
- A4 人工对 A1、A2 两类项提交判定，返回 200 和对应的 `resolution`，不带 `operation_id`；同一请求重发仍返回 200。
- A5 模型对 A 已对应同一 MBID 的项提交 `same`，工具返回成功，该项按 A1 结案，不出现 `nothing_to_apply`。
- A6 前端判定这两类项后显示对应的顶部提示，列表刷新，没有撤销按钮。
- A7 原有的人工判定、模型核对、重判相关用例不回归。

## 不做

- 不修改提案生成规则（`identifyArtists`）。前提失效的提案由清扫收尾，不在生成时提前过滤。
- 不修改 `verify_artist_merge` 和 `verify_name` 的过期处理。
- 不加迁移：`resolution` 只有格式约束，不需要改表。
- 不在 issue 上回复。修复合入后另外询问是否回复、怎么写。

## 决策记录

- 路线：人工选择；选择人：qlqq。2026-12-17 先用选择框定了上面三项决策，随后批准了最终规划摘要（回复“开始”）。理由：方案只沿用现有的核对与收尾路径，判断规则集中在一处，不加迁移。
