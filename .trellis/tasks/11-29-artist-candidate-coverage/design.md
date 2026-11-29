# 设计：重复艺人覆盖

## 接口

- 沿用 `GET /api/v1/admin/artist-candidates`（路由以 `catalog/httpapi/artist_governance.go` 为准）。
- 加参数 `kind=name|same_external|identity`，默认 `name`，即现有行为。
- `summary` 给三类计数，前端标签栏用。
- 每项加：
  - `kind`；
  - `same_external`：`external_id`、`artists[]`（id、名字、专辑数）、`blocked`（拒绝原因码与中文说明）；
  - `identity`：
    - 网页身份建议：`exception_id`、`artist`、`external_id`、`note`、`citations`；
    - 署名核对：`pending_item_id`、`artists[]` 或 `release`。
- `key_pairs` 对新类别为空数组。

## 同一外部艺人

- 查询：
  - `external_links(source='musicbrainz', object_type='artist')` 按 `external_id` 分组，取规范艺人（`catalog.CurationCanonicalArtists` 或等价 SQL），数量不少于 2；
  - 排除已忽略（现有忽略表以组合为键，按两两组合判断）和 `curation_suppressions subject='artist_merge'` 的组合。
- 拒绝原因：
  - 现场调用 `curation` 包中合并前的证据检查（`artist_merge.go` 的 `artistEvidence` / `checkArtistSeparation`，以实际函数为准），只读，不写；
  - 若 governance 包不能依赖 curation 包（依赖门禁），在 curation 侧暴露只读函数，由 httpapi 层组装，或把原因计算放在 curation 的只读接口里。
- 规模：只计算当前页的原因。

## 身份建议

- 网页身份：`curation_model_exceptions(tool='resolve_artist_identity', status='open')`，艺人取关联 `curation_pending_items.artist_id`。
- 署名核对：`curation_pending_items(kind IN ('verify_artist_credit','verify_artist_merge'))`，结论为拿不准（`resolution='undetermined'`）或搁置，且相关艺人仍可见。
- 合并为一个列表，按时间倒序。

## 管家

- `steward/apitools/endpoints.go` 的 `list_artist_candidates` 加 `kind`。
- `admin-queues.md` 重复艺人一节加两类的处理。

## 前端（主代理）

- `features/governance`：
  - `api/decoders.ts` 放宽 `key_pairs`，加新字段；
  - `components/artist-candidates-view.tsx` 加分区标签与两类行：合并、忽略、采纳、拒绝、打开；
  - 搜索参数加 `kind`。

## 规范与回滚

- `artist-contracts.md` 候选列表一节；接口样本录三类。
- 无迁移；回退提交。
