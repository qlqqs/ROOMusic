# scan-fix-deploy 测试报告（测试代理，2026-12-20）

工作目录 `scan-deploy`，分支 `fix/scan-deploy`。未提交 Git，没有派生子代理。没有修改实现代码。

## 1. 改动文件

| 文件 | 说明 |
| --- | --- |
| `backend/cmd/roomusic/startup_test.go`（新） | startupHandler 的阶段值、/healthz、/readyz、/api 错误信封与 Retry-After、说明页、HEAD 无正文、切换到完整处理器、并发更新；listenHTTP 只建 IPv4；runServer 端口占用时立即失败；数据库不可达时端口已能应答 |
| `scripts/tests/test_fnos_package.py` | 合成应用改为应答 `/healthz`，`/readyz` 一直回 503，模拟迁移中；“unready”标记改为“not-live”，表示存活端点不通；新增 start 超时用例与签名缺摘要用例；默认镜像断言改为 GHCR；收窄 stop 测试桩（见第 4 节） |
| `scripts/tests/test_production_deployment.py` | 新增 PUID=1000 低端口能力用例与入口标记文件四步用例 |

## 2. 各验收项的用例

每条都能在改动前失败、改动后通过。

### R4：先监听，后迁移

Go 单测在 `cmd/roomusic/startup_test.go`：

- `TestStartupHandlerHealthAndReadinessFollowPhase`
  - `/healthz` 为 200。
  - `/readyz` 在 database、restoring、migrating、starting 四个阶段都为 503，带 `status=not_ready` 和当前阶段。
- `TestStartupHandlerAPIReturnsUnavailableEnvelope`
  - `/api`、`/api/`、`/api/v1/me`，以及 POST 请求，都回 503 的 `database_unavailable` 信封。
  - 响应头带 `Retry-After: 5`、`Cache-Control: no-store` 和 `application/json`。
- `TestStartupHandlerServesAutoRefreshPageForOtherPaths`
  - 页面路径（含 `/api-example` 这种只是前缀像 api 的路径）回 503 说明页。
  - 说明页是 `text/html`，中英两段，带 5 秒自动刷新。
  - HEAD 请求回 503，不带正文，仍带 Retry-After。
- `TestStartupHandlerCompleteSwitchesEveryPathToFullHandler`：complete 之后，`/healthz`、`/readyz`、`/api`、`/` 全部交给完整处理器，不再带启动期的 Retry-After。
- `TestStartupHandlerConcurrentPhaseUpdatesAndSwitch`：请求与阶段更新、切换同时进行。本机没有 gcc，跑不了 `-race`，这个用例留给 CI 的 `-race` 发现数据竞争。
- `TestListenHTTPUsesIPv4SocketForIPv4Wildcard`：`0.0.0.0` 只建 IPv4 套接字。这是从旧代码挪过来的行为。
- `TestRunServerFailsImmediatelyWhenAddressInUse`
  - 端口已被占用时，runServer 在 2 秒内返回 1。
  - 日志里有 `platform.server.listen_failed` 和地址。
  - 日志里没有 listening、starting 和任何 `platform.database*` 事件。
  - 用例把外部库地址设为不可达，所以如果监听失败后程序还往下走，会卡在等待数据库，用例就会失败。
- `TestRunServerAnswersBeforeDatabaseIsReachable`
  - 生产模式下外部库不可达时，端口已经能应答：`/healthz` 200，`/readyz` 503 且 `phase=database`，`/` 回 503 说明页。
  - 发 SIGINT 后，runServer 以 0 退出。

切换后进入完整处理器、恢复后重启，由下面两个定向用例在真实进程或容器里覆盖：

- 集成用例 `TestPostgreSQLWebRestoreBlockedStartupAndCLIRecovery`：用真实的 main 子进程，覆盖被阻止的启动（日志里不出现 `platform.server.starting`）和恢复后 `/readyz` 变为 ready。
- 部署用例 `test_embedded_web_restore_restarts_app`：统计 `platform.server.starting` 的次数。

### 飞牛 start 与 status：只看存活

用例在 `scripts/tests/test_fnos_package.py`：

- 存活后成功：`test_start_returns_zero_when_live_and_writes_pid`，以及其他调用 `start_live` 的用例。合成应用的 `/readyz` 一直是 503，所以这些用例同时证明 start 不等就绪。
- 进程退出：`test_start_reports_log_tail_after_repeated_failures`。断言临时日志第一行改为新文案“ROOMusic 启动失败或等待端口响应超时。”，其余断言（附 30 行日志）不变。
- 超时：新增 `test_start_times_out_when_liveness_never_answers`。
  - 合成应用用 wait 模式：进程一直在运行，但不监听端口。
  - 测试桩只在 start 函数里的 `sleep` 中把 SECONDS 加 100，并且先等合成应用装好 TERM 处理器，避免竞态。
  - 断言退出码为 1，合成应用收到了 TERM，pid 文件已删除，合成应用已退出，临时日志里有超时文案和应用日志。
- status：`test_status_requires_running_supervisor_and_live_http_response`。`not-live` 标记让 `/healthz` 回 503 时，status 返回 3。

### 签名时必须指定镜像摘要

- 新增 `test_cli_signing_requires_source_image_digest`。
- 签名文件齐全时，以下三种情况都退出码为 1，错误提示里有 `FNOS_SOURCE_IMAGE` 和 `@sha256:`，并且没有调用 docker 和 curl，也没有建输出目录：
  - 没设 `FNOS_SOURCE_IMAGE`；
  - 设成 GHCR 标签；
  - 标签里含 “sha256” 字样但不是 `@sha256:`。
- 带摘要时能通过这项检查，下一步调用的外部命令是 curl。
- `test_copy_release_uses_default_source_image_or_explicit_override` 的默认镜像改为 `ghcr.io/qlqqs/roomusic:<版本>`。

### R3：PUID≠0 时的低端口能力

部署套件新增用例 `test_puid_keeps_bind_capability_under_no_new_privileges`：

- 用真实的 `compose.prod.yaml`，覆盖为 bridge 网络，并加 sysctl `net.ipv4.ip_unprivileged_port_start=1024`。cap_drop、cap_add 和 no-new-privileges 沿用主文件。
- 断言：
  - 容器内 sysctl 为 1024，用来证明用例不是空验：Docker 默认把它设为 0；
  - 1 号进程 Uid 为 1000，NoNewPrivs 为 1；
  - CapEff 与 CapAmb 都含 NET_BIND_SERVICE；
  - 日志里先出现的是 `ptp.ready`，不是 `ptp.unavailable`。

另外，用唯一标签 `roomusic-scanfix-deploy-test:local` 构建镜像，并手工 `docker run` 核对，参数为 bridge 网络、sysctl 1024、PUID=1000、no-new-privileges、只读根文件系统、与 Compose 相同的能力。结果如下：

```
Uid: 1000 1000 1000 1000
CapInh/CapPrm/CapEff/CapAmb: 0000000000000400   CapBnd: 00000000000004eb   NoNewPrivs: 1
udp 00000000:013F uid 1000   udp 00000000:0140 uid 1000      ← 319、320 由 uid 1000 绑定
事件顺序：platform.server.listening → ptp.ready → platform.server.starting；/readyz 最终为 ready
```

### L6：入口改属主的标记文件

部署套件新增用例 `test_entrypoint_owner_mark_limits_data_rescan`。在镜像里直接跑入口加 `version`，PUID:PGID 为 1026:100，与宿主用户不同。分四步：

1. 首次启动：data 和 backups 里归 root 的文件都改为 1026:100，并写入标记 `1026:100`。
2. 同一身份再次启动：data 里新加的 root 文件不改，backups 里的照常改回。
3. 以 PUID=0 启动：删除标记。
4. 换回 1026 启动：data 再次递归改属主，标记恢复。

## 3. 实际运行的验证

以下命令本轮都实际运行过。Go 命令都在 `backend/` 下用 `mise exec --` 执行，Docker 命令经 `sg docker`。

| 命令 | 结果 |
| --- | --- |
| `gofmt -l cmd/roomusic`、`go vet ./cmd/roomusic/` | 通过（gofmt 无输出） |
| `go test ./cmd/roomusic/ -run 'TestStartupHandler\|TestListenHTTP\|TestRunServer' -count=1 -v` | 8 个用例全过 |
| `go test ./cmd/roomusic/ ./internal/platform/config/ ./internal/ptp/ -count=1` | 三个包都 ok |
| `go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1` | ok |
| `python3 scripts/tests/test_fnos_package.py`，在一次性容器里跑（见下） | 30 个用例全过，没有跳过；改完测试桩后连跑 3 次都是 OK |
| `ROOMUSIC_TEST_RUN='^TestPostgreSQLWebRestoreBlockedStartupAndCLIRecovery$' ./scripts/test-integration.sh` | PASS（36.98 秒）。测试库用的是新钉死的 `postgres:18.7-alpine3.23@sha256:339a86bf…`，顺带验证了 D16 的镜像可用 |
| `python3 scripts/tests/test_production_deployment.py -v` 只跑 6 个用例：两个新增，加上 `test_embedded_web_restore_restarts_app`、`test_embedded_install_restart_puid_1000`、`test_change_puid_reassigns_deployment_ownership`、`test_nas_owner_1000_10` | 6 个全过（115 秒）。套件自建一次性镜像，结束时删除 |
| 用 `roomusic-scanfix-deploy-test:local` 手工核对 R3 | 通过，结果见第 2 节 |

飞牛测试的容器跑法：

- 镜像 `python:3.13-slim`，参数 `--network none --init`，仓库只读挂载。
- 容器内先以 root 把 `scripts/` 和 `deploy/` 复制到 `/work`，再把 `/usr/local/bin/python3` 链接到 `/usr/bin`。测试用 `os.defpath`，而这个镜像的 python3 不在其中。
- 然后用 `setpriv` 降到 uid 1000 运行测试。
- 容器有独立的网络命名空间，38988 不受本机生产实例影响。

没有运行：

- `-race`：本机没有 gcc，交给 CI。
- 整包集成测试和全套部署测试：按约定只跑定向用例。

沿用实现代理的结果，本轮没有复跑：

- shellcheck、actionlint；
- `docker compose config -q`；
- dependabot 的 schema 校验；
- `bash -n`；
- `go build ./...`。

清理情况：

- 已删除：镜像 `roomusic-scanfix-deploy-test:local`、`python:3.13-slim`，以及 temp/ 下本任务建的目录和脚本。
- 本任务的容器都在测试结束时删除了，核对后没有残留的容器、卷和网络。
- 集成脚本拉下来的 `postgres:18.7-alpine3.23` 没有删。它是新的钉死镜像，开发和测试都要用。
- 没有执行任何 prune，也没有连接、停止或读取生产实例。

## 4. 遗留与发现

### 改了既有测试代码里的一个缺陷（不是实现缺陷）

- 问题：`FNOS_TEST_EXPIRE_STOP` 的测试桩会让 main 里的每一次 `sleep` 都把 SECONDS 加 60，包括 KILL 之后的 `sleep 0.1`。进程只要晚一点退出，就会被误判为“KILL 后等待 5 秒仍有进程存活”。
- 后果：`test_stop_kills_process_group_after_term_timeout` 在容器里稳定失败。用基线提交的脚本和测试复跑，同样失败，所以和本次改动无关。本机直跑时这个用例因端口被占用而跳过，CI 上目前碰巧通过。
- 修改：桩只在 `sleep 1`（等 TERM 的循环）时加 SECONDS。用例的原意不变：TERM 等待到期后发 KILL。

### 实现

- 没有发现需要修的实现缺陷。
- 注意一处行为：启动期间 `/rest/…`（Subsonic）也会拿到 HTML 说明页，不是 Subsonic 的 XML 或 JSON 错误。客户端看到的是 503 加 Retry-After，属于可接受范围，没有改。

### 测试覆盖说明

- `test_production_deployment.py` 不在 CI 里跑，新增的两个部署用例只能在本机手动跑，命令见第 3 节。
- 飞牛生命周期用例在 CI 上照常执行；本机 38988 被占用时会跳过，可以用第 3 节的容器跑法。

### 沿用实现报告的遗留项，本轮没有处理

- TODO.md 需要在主仓库修改（L10）。
- 下一版更新说明要写两容器部署的 PG 升到 18.7。
- 飞牛 `migrate-legacy-db` 不受 300 秒的限制。
- dependabot 不会同步 pg-client-pinned.sh 等非 Compose 位置的 PG 镜像。
