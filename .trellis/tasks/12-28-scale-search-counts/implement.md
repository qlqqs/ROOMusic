# 筛选计数有界：执行计划

## 前置

- 基线：集成分支 `qlqqs/scale-200k`，在 browse-cache 合入之后开工作目录（两边都改 `search_lists.go` 与 `catalog/httpapi/groups.go`）。
- 分支：`qlqqs/scale-200k-search-counts`。

## 实现次序（实现代理）

1. R4：常量与所有字面量；跑 `go test ./internal/catalog/ -count=1` 确认单测里断言 SQL 文本的用例（如有）随之更新的范围，记入报告交测试代理。
2. R1：歌曲候选谓词（规范化与旧搜索两处）；歌曲计数传播；小样本 `EXPLAIN (ANALYZE, BUFFERS)` 对比改前改后，关键计划行写进报告。
3. R2 后端：三个列表与播放全部的计数分流、`TotalRelation`/`HasMore`、早停条件、HTTP 的 `pagination`、管家 `list_albums` 的输出与说明（说明原文见 design.md，照抄）。
4. R3：两路取页 + `loadSearchGroups`；`EXPLAIN` 确认密集路是增量排序接索引扫描。
5. R2 前端：解码器、数量文字、分页、越过末页的提示。
6. 接口样本：按样本用例的失败重录涉及的列表样本（不改迁移号）。
7. 规范：`search-contracts.md`、`catalog-rest-contracts.md`、`steward-tool-contracts.md`、前端相关规范。

## 验证（实现代理）

```bash
cd backend
gofmt -l <改动的文件>
mise exec -- go build ./...
mise exec -- go vet ./internal/catalog/... ./internal/app/...
mise exec -- go vet -tags integration ./internal/catalog/...
mise exec -- go test ./internal/catalog/... -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1
python3 ../scripts/check-specs.py
cd ../frontend && npx tsc -b --noEmit && npx vitest run src/features/catalog src/features/search src/test/api-contract.test.ts
```

## 测试代理要补的用例

- R1：稀疏词、发行命中展开、曲目命中、两者重叠时歌曲页计数、播放全部总数、三种排序取页与改前一致（用改前的 SQL 在测试里算对照，或用固定夹具的期望值）；旧搜索模式同样覆盖。
- R2：超过 1000 时三个列表 `total=1000`、`gte`、`has_more` 正确；不足时 `eq`；越过末页返回空页且字段照常；不带词时字段齐全；管家 `list_albums` 透传。
- R3：稀疏与密集两路（在测试里构造原始命中超过与不超过阈值的词；阈值可在测试里经包内变量调小，或造足量命中）与改前逐项一致，含同一加入时间打平、组内有不可见成员、组最早的成员不可见、`attention=required`、越过末页。
- R4：原始命中介于 4096 与 65536 之间的词，计数与分层取页结果和改前一致。
- 前端：专辑页、歌曲页 `gte` 的数量文字、按 `has_more` 翻页、越过末页的提示与回第一页链接；`eq` 时夹页行为不变。

## 合入前

- 改动包整包单测、依赖门禁、规范检查、前端契约测试、`tsc`。
- 样本用例：`^TestPostgreSQL(DiagnosticsAPISamples|SystemAPIResponseSamples|InboxAPISamples)$` 与涉及列表样本的用例。

## 回滚点

- 全部是代码改动，回退提交即可，没有数据迁移。
