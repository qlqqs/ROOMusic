# 实施

通用约定见父任务的 `agent-guide.md`（`.trellis/tasks/12-28-scale-200k/agent-guide.md`）。

## 顺序

1. 等 `12-28-scale-browse-cache` 合入集成分支后，从集成分支开工作目录。
2. 实现代理：R1（复用 browse-cache 的通用缓存）→ R3 → R2 → 同步规范。
3. 测试代理（另一个）：对照 prd 验收补用例，R2、R3 写改前改后的对照用例。

## 验证

```bash
cd backend
mise exec -- go build ./...
mise exec -- go vet ./internal/catalog/ ./internal/subsonic/...
mise exec -- go test ./internal/catalog/ ./internal/subsonic/... -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1
python3 ../scripts/check-specs.py
sg docker -c "TMPDIR=$PWD/../temp/it ROOMUSIC_TEST_RUN='<歌词、艺人专辑、统计相关用例>' mise exec -- ../scripts/test-integration.sh"
```

## 回退

无迁移；回到旧版本即可。
