# 待认领集合缓存：执行计划

## 前置

- 基线：集成分支 `qlqqs/scale-200k`。分支 `qlqqs/scale-200k-governance-claims`。无迁移。
- 先读浏览缓存的实现与用例（`catalog/browse_cache.go`、`browse_cache_test.go` 等），R1 只搬家加参数，不改语义。

## 次序（实现代理）

1. R1：移出 `revisionCache`，浏览缓存改用共享包；跑浏览缓存的单测与定向集成用例确认不变。
2. 核对“表 → 域”，写进报告。
3. R2：集合的构建（一次只读快照）与复核查询；`Store` 或 `ArtistGovernance` 持有缓存，随应用生命周期取消重建。
4. R3：四个使用方改用集合。
5. 规范。

## 验证（实现代理）

```bash
cd backend
gofmt -l <改动的文件>
mise exec -- go build ./...
mise exec -- go vet ./internal/catalog/... ./internal/platform/... ./internal/library/ && mise exec -- go vet -tags integration ./internal/catalog/... ./internal/library/
mise exec -- go test ./internal/catalog/ ./internal/catalog/governance/ ./internal/platform/... -count=1
python3 ../scripts/check-specs.py
```

经 `scripts/test-integration.sh` 跑认领（提示、批量提示、列表、执行认领）、扫描报告、浏览缓存相关的定向集成用例。

## 测试代理要补的用例

见 prd 验收一节。

## 回滚点

- R3 改回直接用谓词即恢复；R1 的搬家与 R2/R3 独立。
