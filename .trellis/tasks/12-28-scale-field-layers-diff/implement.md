# 字段层按差异刷新：执行计划

## 前置

- 基线：集成分支 `qlqqs/scale-200k`。分支 `qlqqs/scale-200k-field-layers-diff`。无迁移。
- 这是扫描与整理共用的写入核心，改动只限 `refresh.go` 的写入部分；计算部分（`resolveObjects` 及以前）不动。

## 次序（实现代理）

1. 在测试库里列出 `catalog_field_layers` 的触发器与效果，写进报告。
2. 写差异写入，替换两条 DELETE 与 `insertRows` 的全量插入。
3. 小样本 `EXPLAIN`：范围条件走索引，没有整表扫描。
4. 规范。

## 验证（实现代理）

```bash
cd backend
gofmt -l <改动的文件>
mise exec -- go build ./...
mise exec -- go vet ./internal/catalog/... && mise exec -- go vet -tags integration ./internal/catalog/...
mise exec -- go test ./internal/catalog/internal/fieldlayers/... -count=1
python3 ../scripts/check-specs.py
```

经 `scripts/test-integration.sh` 跑字段层与扫描投影相关的定向集成用例。

## 测试代理要补的用例

见 prd 验收一节。

## 回滚点

- 写入部分改回整删整插即恢复。
