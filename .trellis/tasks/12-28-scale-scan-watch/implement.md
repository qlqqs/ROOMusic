# 实施

通用约定见父任务的 `agent-guide.md`（`.trellis/tasks/12-28-scale-200k/agent-guide.md`）。

## 顺序

1. 实现代理：R3（纯函数，先做）→ R2 → R4 → R1 → 规范。
2. 测试代理（另一个）：对照 prd 验收补用例，修因有意变化而失败的旧用例。

## 注意

- 读 `max_user_watches` 用 `/proc/sys/fs/inotify/max_user_watches`；读不到时按原逻辑直接注册（不额外兜底）。
- 监视相关的系统调用已经通过 `system`（可替换的系统接口）注入，测试用假实现，不依赖真实内核上限。

## 验证

```bash
cd backend
mise exec -- go build ./...
mise exec -- go vet ./internal/library
mise exec -- go test ./internal/library -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1
python3 ../scripts/check-specs.py
```

## 回退

无迁移。回到旧版本即可。
