# 实施

通用约定见父任务的 `agent-guide.md`（`.trellis/tasks/12-28-scale-200k/agent-guide.md`）。

## 顺序

1. 实现代理：盘点忽略记录的全部目标类型与写入方 → R1 → R2 → 同步规范。
2. 测试代理（另一个）：按不变量 1、2 写对照用例，写法照 curation-queue 的 `queue_incremental_integration_test.go`。

## 注意

- 这是整理调度的核心路径，任何让现有 `curation/program` 用例失败的改动先查是不是改变了结论或顺序。
- 判断“只有新增”要同时看条数与新增行，不能只看最新时间。
- 日志沿用现有事件名，整轮回退的原因只记一次。

## 验证

```bash
cd backend
mise exec -- go build ./...
mise exec -- go vet ./internal/curation/...
mise exec -- go test ./internal/curation/... -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1
python3 ../scripts/check-specs.py
sg docker -c "TMPDIR=$PWD/../temp/it ROOMUSIC_TEST_RUN='<调度与投影相关用例>' mise exec -- ../scripts/test-integration.sh"
```

## 回退

无迁移；回到旧版本即可。
