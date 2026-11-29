# 重复艺人：同一外部艺人、身份建议进列表

父任务：`11-29-queue-coverage`。依赖：另一会话的 0137 合入 main 后再开始，因为两边都改管家接口工具与 `admin-queues.md`。

## Goal

系统发现但没有处理掉的艺人重复与身份问题都出现在“重复艺人”页，管家能读到并处理。

## 背景与证据（2026-11-29 代码调研）

- 现在 `/artist-candidates` 只来自名字键配对：
  - 信号表 `artist_candidate_signals`、`artist_alias_signals`；
  - 读取在 `backend/internal/catalog/governance/artist_candidates.go:40`、`:83`；
  - 前端解码要求至少一组 `key_pairs`（`frontend/src/features/governance/api/decoders.ts:906`）。
- 同一外部艺人：
  - 两个本地艺人都对应同一个 MusicBrainz 艺人时，自动合并（`backend/internal/curation/program/artist_links.go:295`）；
  - 被拒（`no_strong_evidence`、`manual_structure`、同曲同署、用户抑制、`artist_scope_too_large` 等，`:306`）时静默跳过，不留记录。
- 身份建议：
  - 网页查证的身份候选存在 `curation_model_exceptions(tool='resolve_artist_identity')`，只在单个艺人页显示（`GET /api/v1/artists/{id}/web-search`）；
  - 署名核对 `verify_artist_credit` / `verify_artist_merge` 判为“拿不准”或搁置的，只算进重判计数。

## 决定（2026-11-29）

- 用户在选择框里选定：同一外部艺人、身份建议进重复艺人。
- 以下由主代理按用户授权（“接下来你自己做决定直到任务完成”）定：
  - 同一外部艺人现场推导：
    - 按 MusicBrainz 艺人编号分组，组里不止一个本地艺人就列出；
    - 拒绝原因现场重算，不加新表。
  - 重复艺人页加两个分区：“同一外部艺人”和“身份建议”，排在名字相近之后。用同一个标签栏，不另开页。
  - 处理方式沿用已有入口，不新增写操作：
    - 同一外部艺人：合并（已有的人工合并）或忽略（已有的忽略）；
    - 身份建议：采纳或拒绝（已有的 `admin/curation/exceptions/{id}`）；
    - 署名拿不准：打开专辑或艺人页处理。
  - 被用户抑制（`curation_suppressions subject='artist_merge'`）或已忽略的组合不再列出。

## Requirements

- R1 同一外部艺人列表：
  - 范围：可见的规范艺人、`external_links(source='musicbrainz', object_type='artist')` 同编号、不少于两个；
  - 每项给外部编号、各本地艺人（名字、专辑数）、这次不能自动合并的原因（中文说明）；
  - 排除已忽略与被抑制的组合。
- R2 身份建议列表：
  - 来源一：`resolve_artist_identity` 状态 `open` 的例外，给艺人、建议的外部编号、依据与引用；
  - 来源二：`verify_artist_credit` / `verify_artist_merge` 结论为拿不准或搁置的待定项，给相关艺人或专辑。
- R3 接口：
  - 沿用 `/artist-candidates` 加类别参数；
  - 或在同一资源下加分区，接口形状由设计定；
  - 分页、计数与现有列表一致；
  - `key_pairs` 对新类别可为空。
- R4 前端：
  - 重复艺人页加两个分区；
  - 解码器放宽 `key_pairs`；
  - 行内动作沿用已有的合并、忽略、采纳、拒绝；
  - 结果用顶部提示，可撤销的带撤销。
- R5 管家：
  - `list_artist_candidates` 工具加类别；
  - `admin-queues.md` 重复艺人一节写明两类怎么处理：
    - 同一外部艺人看拒绝原因，证据够就提合并，否则忽略；
    - 身份建议核实引用后采纳或拒绝。
- R6 规范：艺人治理合同与 `curation-contracts.md` 相关条文；接口样本录到两个新分区。

## Acceptance Criteria

- AC1 合成库：两个本地艺人对应同一外部艺人且自动合并被拒（证据不足），出现在“同一外部艺人”，带原因；人工合并后消失；忽略后消失，撤销忽略后回来。
- AC2 合成库：一条 `open` 的身份例外出现在“身份建议”；采纳或拒绝后消失。
- AC3 合成库：署名核对拿不准的待定项出现在“身份建议”。
- AC4 管家能按类别读到两个新分区。
- AC5 后端改动包整包单测、依赖门禁、`go build ./...`、定向集成通过；前端受影响测试、tsc、eslint 通过。

## Out of Scope

- 自动合并的证据规则本身。
- 网页查证的发起与额度。
- 部署。
