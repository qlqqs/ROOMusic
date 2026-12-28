# 实施

通用约定见父任务的 `agent-guide.md`（`.trellis/tasks/12-28-scale-200k/agent-guide.md`）。

## 顺序

1. 实现代理：R1、R2（同一套“攒批再写”的写法，放在一处）→ R3 → R7 → R5 → R6、R8、R9 → R4 → 同步规范（`library-scan-pipeline.md` 里关于暂存和保存批事务的描述、`database-guidelines.md` 扫描保存路径一节如有涉及）。
2. 测试代理（另一个）：对照 prd 验收补用例，修因有意变化而失败的旧用例。

## 注意

- 暂存的批大小、什么时候必须先写入缓冲：以“后续步骤读到的暂存表与逐条写入时一致”为准。逐条写入时每条观察是一个独立的异步提交事务；改成批量后，取消、停机、出错时缓冲里没写入的观察的去向要与原来一致（原来在出错那条之前的都已落库）。
- 解析缓存写失败只记告警，不影响扫描结果；批量写失败时也只记告警。
- R3：分类必须用扫描记录本身（`existed_before`、`present_before`、`present_after`）算出，不通过现在的归组反推，这是原合同。

## 验证

```bash
cd backend
mise exec -- go build ./...
mise exec -- go vet ./internal/library/... ./internal/catalog/...
mise exec -- go test ./internal/library/... ./internal/catalog/... -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1
python3 ../scripts/check-specs.py
# 测试代理：定向集成用例，名字用 go test -list 核对
sg docker -c "TMPDIR=$PWD/../temp/it ROOMUSIC_TEST_RUN='<用例名>' mise exec -- ../scripts/test-integration.sh"
```

## 回退

无迁移，数据形状不变。回到旧版本即可。
