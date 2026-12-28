# 实施

通用约定见父任务的 `agent-guide.md`（`.trellis/tasks/12-28-scale-200k/agent-guide.md`）。

## 顺序

1. 实现代理：先改索引结构为连续数组（R1 的进程内部分，暂不落文件）并让 R2 的部分选择与并行就位，跑现有 `similar` 单测确认结果不变 → 再加文件层（R1 其余）→ R3 后台刷新 → R6 → R5 → R4 → 同步规范（`sonic-similarity-contracts.md`、`recommendation-contracts.md`）。
2. 测试代理（另一个）：对照 prd 验收补用例；重点是“新旧实现逐位一致”的对照用例——在测试里保留一份按旧写法实现的参考选曲（整表排序）做对照。

## 注意

- 不改选曲、配额、抽样规则；任何让现有 `similar`、`recommend` 单测失败的改动，先检查是不是改变了结果。
- 文件目录从 app 装配时传入（`backend/internal/app/app.go:538` 一带），沿用 `DataDirectory`。
- 并行度用 `runtime.GOMAXPROCS(0)`，单次查询内的协程在函数返回前全部结束。

## 验证

```bash
cd backend
mise exec -- go build ./...
mise exec -- go vet ./internal/similar/... ./internal/recommend/... ./internal/catalog/...
mise exec -- go test ./internal/similar/... ./internal/recommend/... -count=1
mise exec -- go test ./internal/catalog -run 'Similar' -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1
python3 ../scripts/check-specs.py
# 测试代理：定向集成用例，名字用 go test -list 核对
sg docker -c "TMPDIR=$PWD/../temp/it ROOMUSIC_TEST_RUN='<相似与推荐相关用例名>' mise exec -- ../scripts/test-integration.sh"
```

## 回退

无迁移；回到旧版本即可，`<DATA_DIR>/cache/similar/` 可删除。
