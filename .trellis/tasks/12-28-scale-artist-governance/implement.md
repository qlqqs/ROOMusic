# 艺人治理按需刷新与核对走索引：执行计划

## 前置

- 基线：集成分支 `qlqqs/scale-200k`。分支 `qlqqs/scale-200k-artist-governance`。无迁移。
- 先读 `catalog/internal/artistgraph/`（`refresh.go`、`credits_sql.go`、`refreshFacts`、`refreshCandidates`）确认哪些输入会影响路由与事实，再动 R3。

## 次序（实现代理）

1. R1：改写 `CheckArtistSeparation`，小样本 `EXPLAIN` 对比前后计划。
2. R2：批量核对，替换收件箱逐对调用。
3. R3：先写一个临时比对（新范围执行后再按原范围全量刷新，比较投影表），确认每个操作都相同再改调用；比对结果写进报告。临时比对不留在仓库，留给测试代理正式化。
4. R4：拆分先计数。
5. 规范。

## 验证（实现代理）

```bash
cd backend
gofmt -l <改动的文件>
mise exec -- go build ./...
mise exec -- go vet ./internal/catalog/... ./internal/curation/ && mise exec -- go vet -tags integration ./internal/catalog/... ./internal/curation/
mise exec -- go test ./internal/catalog/governance/ ./internal/catalog/internal/artistgraph/ ./internal/curation/ -count=1
python3 ../scripts/check-specs.py
```

经 `scripts/test-integration.sh` 跑艺人治理（改名、合并、撤销、拆分）、收件箱艺人候选、自动合并与模型核对相关的定向集成用例。

## 测试代理要补的用例

见 prd 验收一节。

## 回滚点

- R1/R2 改回原 SQL 即恢复；R3 改回原刷新范围即恢复。
