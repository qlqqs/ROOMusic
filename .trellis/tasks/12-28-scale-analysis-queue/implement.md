# 后台分析调度与进度省读：执行计划

## 前置

- 基线：集成分支 `qlqqs/scale-200k`。分支 `qlqqs/scale-200k-analysis-queue`。
- 迁移临时编号 0199。

## 次序（实现代理）

1. R2 先做调查：列出 `merge` 修订号的全部消费方及读到的 `track_analyses` 列，写进报告；据此定触发器条件。
2. 迁移：显示时长函数、视图改为调用函数（结果不变）、`track_analyses` 的插入与更新触发器、`track_embeddings (model, analyzed_at)` 索引、波形存储参数；`.down.sql`。
3. R1：页大小、失效条件、扫描标记限频、派发前复核。页大小做成包内常量，测试里可调。
4. R3：工作者进度日志、缓存 TTL。
5. 规范。

## 验证（实现代理）

```bash
cd backend
gofmt -l <改动的文件>
mise exec -- go build ./...
mise exec -- go vet ./internal/playback/... ./internal/catalog/
mise exec -- go vet -tags integration ./internal/playback/... ./internal/catalog/
mise exec -- go test ./internal/playback/... ./internal/catalog/ -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1
python3 ../scripts/check-specs.py
```

经 `scripts/test-integration.sh` 跑分析调度与合并比较相关的定向集成用例，确认迁移能执行；往返用例与样本交给测试代理。

## 测试代理要补的用例

见 prd 验收一节。

## 回滚点

- 迁移的 `.down.sql` 恢复原触发器与存储参数、删索引；代码改动可单独回退（页大小回到 100 时行为与改前相同）。
