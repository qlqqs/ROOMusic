# 播放区队列省读与省写：执行计划

## 前置

- 基线：集成分支 `qlqqs/scale-200k`。分支 `qlqqs/scale-200k-zones-queue`。无迁移。

## 次序（实现代理）

1. R1：先按 0179 的“表 → 域”清单核对摘要来源，定修订号键，写进报告；再在 `zones/service.go` 实现缓存，`loadSummaries` 签名不变。
2. R2：`SaveClientQueue` 判定同一序列；走一条不替换条目的路径（复用现有命令结构，按需加内部命令），只更新当前条目、位置与保存时间。
3. R3：`writeZoneState` 按数组是否变化决定写哪些列。
4. 规范。

## 验证（实现代理）

```bash
cd backend
gofmt -l <改动的文件>
mise exec -- go build ./...
mise exec -- go vet ./internal/zones/... ./internal/subsonic/...
mise exec -- go vet -tags integration ./internal/zones/... ./internal/subsonic/...
mise exec -- go test ./internal/zones/... ./internal/subsonic/... -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1
python3 ../scripts/check-specs.py
```

经 `scripts/test-integration.sh` 跑 Subsonic 播放队列与 zones 命令相关的定向集成用例。

## 测试代理要补的用例

见 prd 验收一节。

## 回滚点

- 三处改动互不依赖，可分别回退；缓存去掉即恢复每次查库。
