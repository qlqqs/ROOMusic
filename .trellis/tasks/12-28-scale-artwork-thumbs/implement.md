# 封面缩略图：执行计划

## 前置

- 基线：集成分支 `qlqqs/scale-200k`。分支 `qlqqs/scale-200k-artwork-thumbs`。无迁移。
- 与 personal-reads 都改 `subsonic/httpapi/browse_cover.go`（personal-reads 改 `pl-` 的封面定位，本任务改生成与缓存），后合入的一方解决冲突。

## 次序（实现代理）

1. R3 像素信号量（`platform/imagefit`）。
2. R1 把分档、生成、缓存移到 `catalog/artwork`，Subsonic 改用它，输出不变。
3. R4 目录分片、`Discard` 清理、每周清扫（接进现有的后台维护循环，不新开调度器）。
4. R2 网页接口 `size` 与 304 快路径。
5. R5 前端 13 处调用定档。
6. 规范。

## 验证（实现代理）

```bash
cd backend
gofmt -l <改动的文件>
mise exec -- go build ./...
mise exec -- go vet ./internal/catalog/... ./internal/subsonic/... ./internal/platform/imagefit/...
mise exec -- go vet -tags integration ./internal/catalog/... ./internal/subsonic/...
mise exec -- go test ./internal/catalog/artwork/... ./internal/catalog/httpapi/... ./internal/subsonic/... ./internal/platform/imagefit/... -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1
python3 ../scripts/check-specs.py
cd ../frontend && mise exec -- npm run typecheck && mise exec -- npm run lint && mise exec -- npx vitest run <改动组件的测试文件> && mise exec -- npm run build
```

经 `scripts/test-integration.sh` 跑封面相关的定向集成用例。

## 测试代理要补的用例

见 prd 验收一节。

## 回滚点

- 前端改回不带 `size` 即恢复原图；后端 `size` 参数可单独保留。
