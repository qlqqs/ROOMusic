# 实施

通用约定见父任务的 `agent-guide.md`（`.trellis/tasks/12-28-scale-200k/agent-guide.md`）。

依赖：与“扫描写入批量化”（`12-28-scale-scan-batch`）都改 `library/` 和 `catalog/ingest/`，但不改同一批函数；后合入的一方合并时核对 `staging.go`、`scanner.go`、`scan_feedback*.go`。

## 顺序

1. 实现代理：先读完观察时间与确认的全部读写处（prd 现状一节列出的位置，再用 grep 补全）→ R3 → R4 → R1 → R2 → R5 → R6 → 迁移与规范。
2. 测试代理（另一个）：对照 prd 验收补用例，修因有意变化而失败的旧用例；加迁移的样本与回退用例按 agent-guide 处理。

## 注意

- R1 的关键是等价：先把“原来哪些曲目在什么时候被写了 observed_at”列成表，再对照新写法逐项说明；报告里附这张表。
- 迁移在单事务里执行，大表只加列（不带易变默认值）或建索引，不要回填 240 万行；需要初值时用一条集合语句更新目录状态表（约 22 万行）。

## 验证

```bash
cd backend
mise exec -- go build ./...
mise exec -- go vet ./internal/library/... ./internal/catalog/...
mise exec -- go test ./internal/library/... ./internal/catalog/... -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1
python3 ../scripts/check-specs.py
```

## 回退

迁移的回退 SQL 删掉新增列或索引。回退后旧代码按 `tracks.observed_at` 判断：无改动目录里的曲目时间停在最后一次改动时，下一次整根增量扫描会把它们重新写上（旧写法），不会误判缺失（缺失对账只看本轮覆盖的目录）。
