# 管家列表与诊断的整库读取：执行计划

## 前置

- 基线：集成分支 `qlqqs/scale-200k`。分支 `qlqqs/scale-200k-steward-reads`。无迁移。

## 次序（实现代理）

1. R1 `fitPage`。
2. 核对 R2、R4 计数读到的表与域，写进报告；加缓存。
3. R3 问题列表。
4. R5 诊断。
5. 规范。

## 验证（实现代理）

```bash
cd backend
gofmt -l <改动的文件>
mise exec -- go build ./...
mise exec -- go vet ./internal/steward/... ./internal/catalog/governance/ ./internal/operations/ ./internal/insights/ ./internal/app/ && mise exec -- go vet -tags integration ./internal/steward/... ./internal/catalog/governance/ ./internal/operations/ ./internal/app/
mise exec -- go test ./internal/steward/apitools/ ./internal/catalog/governance/ ./internal/operations/ ./internal/insights/ -count=1
python3 ../scripts/check-specs.py
```

经 `scripts/test-integration.sh` 跑管家分页工具、艺人候选、问题列表、操作记录、诊断相关的定向集成用例。

## 测试代理要补的用例

见 prd 验收一节。

## 回滚点

- 五项互相独立，各自改回即恢复。
