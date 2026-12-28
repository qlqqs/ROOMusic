# 播放记录汇总表：执行计划

## 前置

- 基线：集成分支 `qlqqs/scale-200k`。分支 `qlqqs/scale-200k-listening-stats`。迁移临时编号 0200。

## 次序（实现代理）

1. 核对三处读取有没有过滤条件、`play_history` 的全部写入方（含迁移里的函数），写进报告。
2. 迁移：表、索引、触发器函数与三个语句级触发器、回填；`.down.sql`。
3. R2 三处读取改写。
4. 表归属登记、规范。

## 验证（实现代理）

```bash
cd backend
gofmt -l <改动的文件>
mise exec -- go build ./...
mise exec -- go vet ./internal/listening/... && mise exec -- go vet -tags integration ./internal/listening/...
mise exec -- go test ./internal/listening/... -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1
python3 ../scripts/check-specs.py
```

经 `scripts/test-integration.sh` 跑 listening 与 Subsonic 常听相关的定向集成用例，确认迁移能执行。往返用例和写死迁移号的样本交给测试代理。

## 测试代理要补的用例

见 prd 验收一节。

## 回滚点

- `.down.sql` 删表与触发器；读取改回原 SQL 即恢复。
