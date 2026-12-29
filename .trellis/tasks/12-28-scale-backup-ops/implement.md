# 备份清理与恢复提速：执行计划

## 前置

- 基线：集成分支 `qlqqs/scale-200k`。分支 `qlqqs/scale-200k-backup-ops`。无迁移。
- 先读 `backup/` 的导出、校验、发布、清理、恢复（网页的待恢复流程与命令行）与 `Command` 运行器。

## 次序（实现代理）

1. R3 先做可行性实测：用测试库导出一份合成归档，经额外文件描述符与 `/proc/self/fd/N` 跑 `pg_restore --jobs`，确认成功、结果与单线程一致；结论写进报告。不可行就跳过 R3。
2. R1、R2。
3. R3：运行器支持额外文件描述符，恢复改参数；核对两条失败路径都会先重建数据库。
4. 规范。

## 验证（实现代理）

```bash
cd backend
gofmt -l <改动的文件>
mise exec -- go build ./...
mise exec -- go vet ./internal/backup/... && mise exec -- go vet -tags integration ./internal/backup/... ./internal/app/
mise exec -- go test ./internal/backup/... -count=1
python3 ../scripts/check-specs.py
```

经 `scripts/test-integration.sh` 跑备份导出、清理、恢复（网页与命令行）、上传相关的定向集成用例。

## 测试代理要补的用例

见 prd 验收一节。

## 回滚点

- R1、R2、R3 互相独立，各自改回即恢复。
