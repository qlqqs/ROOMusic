# 设计：自动整理查询 CPU

## 1. 规模诊断（R1，已完成基线）

`backend/internal/curation/program/curation_scale_explain_integration_test.go` 与 `curation_scale_fixture_integration_test.go`。`ROOMUSIC_CURATION_EXPLAIN=1` 才运行，报告写 `ROOMUSIC_CURATION_EXPLAIN_OUTPUT`。三轮：370KB evidence、3KB evidence、变体（2% 曲目带播客/有声书标签、本地项 3–12 个关联发行、`work_mem=16MB`）。pgx QueryTracer 捕获被测入口的实际 SQL，逐条计时并 `EXPLAIN (ANALYZE, BUFFERS)`。修复后同一测试重跑出 `after.md`。R5 之后测试连接同样经应用的连接配置关闭 JIT，变体轮里原先的 jit on/off 对照改为确认计划中无 JIT 段。

## 2. 艺人家族按需展开（R2）

现状：`ArtistMediaFamilyCTE` 第一支 `FROM artists a WHERE NOT EXISTS(重定向)`，调用方随后 `JOIN page USING(canonical_id)`，限定条件没有推进 UNION ALL 两支，每次整表扫 `artists`。

改法：在 `catalog/artists_media.go` 增加按身份集合展开的构造，限定条件写进两支内部：

- 第一支：`FROM artists a WHERE a.id IN (<集合>) AND NOT EXISTS(重定向)`（走主键）；
- 第二支：`FROM artist_overrides o WHERE o.redirect_artist_id IN (<集合>)`（已有 `artist_overrides_redirect_idx`）；
- 合并时间子查询不变。

`artistMediaPage` 的 `family` 改用该构造，以 `page` 为集合来源。其余引用文件中按单个或一页艺人调用的一并改；整库调用保留原 CTE。两种构造共用同一段分支 SQL，规则只写一处。

## 3. 可整理性检查按编号走索引（R3）

四处都把逐项检查写成"每项一个小集合对全量集合"，并用 `::text` 比较，导致规划器为每条待处理项重建全库集合：

| 位置 | 现写法 | 改为 |
| --- | --- | --- |
| `pending_items.go:83-84` | `NOT EXISTS (SELECT FROM jsonb_array_elements_text(p.evidence->'release_ids') m(id) WHERE p.kind='local_cleanup' AND NOT EXISTS (SELECT FROM curation_eligible_releases e WHERE e.id::text=m.id))` | 内层比较改 `e.id=m.id::uuid` |
| `pending_items.go:82`、`:62` | `EXISTS(SELECT FROM curation_eligible_releases e WHERE e.id::text=p.candidates->0->>'release_id')` | `e.id=(p.candidates->0->>'release_id')::uuid` |
| `model_queue.go:24` | `NOT EXISTS(SELECT jsonb_array_elements_text(...)::uuid EXCEPT SELECT id FROM curation_stable_releases)` | `NOT EXISTS(SELECT FROM jsonb_array_elements_text(...) m(id) WHERE NOT EXISTS(SELECT FROM curation_stable_releases s WHERE s.id=m.id::uuid))` |

`curation_eligible_releases` 与 `curation_stable_releases` 都是 `releases` 上的视图，按 `id` 等值连接时可走主键，内部的媒介与曲目 EXISTS 按 `media_release_position_uq`、`tracks_release_index` 逐发行查。语义不变：同样的发行集合判定。

`release_ids` 与候选编号由程序写入，均为合法 uuid；转换失败说明数据已损坏，按报错处理，不加兜底。

实施时用 `grep -rn "::text *= \|::text=" backend/internal/curation backend/internal/catalog` 复核同类写法；凡出现在调度循环、进度或领取复核路径上的一并改，其余列入汇报。

## 4. 删除死分支（R4）

`modelKindItems` 中 `kind=="lookup"||"web"` 的 credits、release_artist、album_counts 拼接全部删除；`albums` 恒为 0 后去掉 `eligible`、`seed`、`picked` 与最终排序中的 `albums` 列，其余排序保持不变。

## 5. 应用连接关闭 JIT（R5）

- `backend/internal/platform/postgres/migrate.go:74-81` 建主连接池时 `settings.RuntimeParams["jit"]="off"`；`steward_reader.go:116` 的只读池 RuntimeParams 同样加 `jit: off`。
- 删除 `catalog/read_transaction.go:44`、`personal/service.go:82`、`curation/program/queue_artists.go:97`、`queue_projection.go:139` 四处 `SET LOCAL jit=off` 及其注释。
- 其他直接 `pgx.ParseConfig` 的一次性连接（备份恢复、scrobbling 通知监听）不走查询热路径，不改。
- 合同：`.trellis/spec/backend/database-guidelines.md` 记一条“应用连接统一 jit=off，不再在事务内单独关闭”。

## 6. 慢查询记录（R6）

`compose.prod.yaml` 与 `deploy/nas/compose.yaml` 的 postgres 启动行追加 `-c log_min_duration_statement=5s`，与 `wal_compression=lz4` 一样固定写死。日志进容器 json-file（已有 10MB×5 轮转）。`check-production-compose.sh` 增加断言；`deployment-environment-contracts.md:63` 补一句。

## 兼容与回退

- 无迁移、无表结构变化。查询改写不改变筛选与排序语义，由现有与新增集成测试保证。
- JIT 关闭只影响应用自己的连接；回退即删掉 RuntimeParams 一行。
- 慢查询记录只对更新了 compose 的部署生效。
