# 进程内存上限、响应压缩与连接池：执行计划

## 前置

- 基线：集成分支 `qlqqs/scale-200k`（已含 `platform/sysmem`）。分支 `qlqqs/scale-200k-platform-runtime`。
- 不加迁移，不改接口内容。

## 次序（实现代理）

1. R3 连接池：改两行与日志字段。
2. R1 内存上限：`cmd/roomusic` 里加一个小函数，取值逻辑可单测（传入 `lookupEnv`、`readFile`）；部署说明补一句。
3. R2 压缩中间件：`platform/httpserver/compress.go`；在 `app.go:690` 接入；grep 全部 `Flush`/`text/event-stream`/`ServeContent`/`http.FileServer` 的用处，逐个确认排除或兼容，结果写进报告。
4. R2 静态文件预压缩：`frontend.go` 启动时压缩、请求时选择。
5. 规范：`core0-runtime-contracts.md`、`deployment-environment-contracts.md`；部署说明。

## 验证（实现代理）

```bash
cd backend
gofmt -l <改动的文件>
mise exec -- go build ./...
mise exec -- go vet ./internal/platform/... ./internal/app/... ./cmd/roomusic/...
mise exec -- go test ./internal/platform/... ./cmd/roomusic/... -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1
python3 ../scripts/check-specs.py
```

另起一次本地服务（临时数据目录、一次性数据库或内置库，端口自选），用 `curl -sS --compressed -D -` 各取一次：`/api/v1/…` 的 JSON、`/rest/ping.view?f=json`、一个 `assets/` 脚本、播放事件流（只看响应头后断开），确认压缩与排除符合要求；结果写进报告。用完停掉并删除临时目录。

## 测试代理要补的用例

见 prd 验收一节。

## 回滚点

- 中间件与预压缩各自独立，可分别回退；连接池与内存上限各一处改动。
