# 艺人计数与可见性缓存：执行计划

## 前置

- 基线：集成分支 `qlqqs/scale-200k`，在 browse-cache 合入之后开工作目录（复用 `platform/revisioncache`，并改 `browse_search.go`）。分支 `qlqqs/scale-200k-artist-counts`。无迁移。

## 次序（实现代理）

1. 核对 `artistCountsCTE`、`selectedArtistsCTE` 读到的表与所属域，写进报告。
2. R1 整库聚合与缓存结构。
3. R3 摘要计数改读缓存。
4. R2 艺人列表三种情况。
5. R4 `search3` 空查询艺人栏。
6. 规范。

## 验证（实现代理）

```bash
cd backend
gofmt -l <改动的文件>
mise exec -- go build ./...
mise exec -- go vet ./internal/catalog/... && mise exec -- go vet -tags integration ./internal/catalog/... ./internal/subsonic/...
mise exec -- go test ./internal/catalog/ ./internal/catalog/httpapi/ ./internal/subsonic/... -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1
python3 ../scripts/check-specs.py
```

经 `scripts/test-integration.sh` 跑艺人列表、艺人摘要、建议框、`search3` 相关的定向集成用例。

## 测试代理要补的用例

见 prd 验收一节。

## 回滚点

- 缓存去掉即回到逐页现算。
