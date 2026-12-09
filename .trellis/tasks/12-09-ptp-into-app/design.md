# 设计：PTP 对时合入 app

## 1. 进程内时钟

`backend/internal/ptp/service.go` 的 `Run(ctx, addr, logger)` 拆成：

```go
// Clock 是进程内的 PTP 时钟，Start 后在后台绑定 UDP 319/320。
type Clock struct { state *state; ... }
func Start(ctx context.Context, logger *slog.Logger) *Clock
func (c *Clock) Status() Status
func (c *Clock) PeerStatus(peer netip.Addr) (Status, error) // 非局域网 IPv4 返回错误，语义同原 /status?peer=
```

- 原 UDP 循环（openWire → engine.serve → 失败分类 → 3 秒重试）原样保留在 Start 的 goroutine 里；去掉 TCP 监听与 `http.Server`。
- `state.ServeHTTP` 的取值逻辑（peer 存在取 peer，否则 Available 时返回 `peer_unknown`）移到 `PeerStatus`，HTTP 外壳删除。
- `Client`、`DefaultAddress`、`loopback`、`localHTTP` 删除；`Status` 结构与 `CanNegotiate` 不变。原 `Client.read` 里对 Available 状态的完整性校验（ClockID、GrandmasterID、Role）不再需要：数据由本进程产生。
- 失败分类：`syscall.EADDRINUSE` → `port_in_use`；新增 `syscall.EACCES` → `permission_denied`；其余 `network_unavailable`。
- 提权：`ptp` 包内新增 `raiseBindCapability()`，Start 时调用一次：`capget` 读当前线程，permitted 含 `CAP_NET_BIND_SERVICE`(10) 时用 `syscall.AllThreadsSyscall(SYS_CAPSET, ...)` 把它加进所有线程的 effective；不含则直接返回。只在 linux 编译（`_linux.go` + 其他平台空实现，保持本地 `go test` 在非 linux 可编译）。`AllThreadsSyscall` 要求无 cgo，生产构建 `CGO_ENABLED=0` 满足；返回 `ENOTSUP` 时记 Warn 后继续（绑定会以 `permission_denied` 失败）。
- 已验证的实测与选型理由见 prd “实测”表。

## 2. 接入 app

- `backend/internal/app/app.go`：在创建 `devices.NewService` 前 `clock := ptp.Start(lifecycle, logger)`，传给设备服务；生命周期结束时 goroutine 随 ctx 退出。
- `devices.NewService(..., clock ptpSource)`：`ptpSource` 为设备包内的小接口（`Status() ptp.Status`、`PeerStatus(netip.Addr) (ptp.Status, error)`），airplay `SenderConfig.PTP` 同样改用该接口；`devices/service.go:258` 的 `clock_unavailable` 分支（HTTP 失败）随之删除。
- 测试注入：原来用 `httptest` 假时钟的 `devices/output_airplay_test.go:44`、`app/airplay_integration_test.go:81` 改为注入实现该接口的假时钟。app 构造增加时钟来源参数（沿用仓库现有的测试注入方式，不新增环境变量）：生产入口传 `ptp.Start` 的结果；集成测试辅助函数默认注入“不可用”假时钟，不在宿主机上绑 319/320，AirPlay 集成测试按需注入可切换的假时钟。
- `config.Server.PTPAddress` 删除。

## 3. 诊断接口

- `GET /api/v1/admin/diagnostics/ptp`，可选 `?peer=`；挂在 `platform/diagnostics/httpapi`（已有管理员鉴权），返回 `ptp.Status` JSON；peer 非法返回 400。
- 管家：在 `steward/apitools/exclusions.go` 登记排除（理由：对时排障接口，供测试与人工排查），通过管家路由覆盖测试。
- 前端不调用。

## 4. 镜像与部署

- `deploy/production/Dockerfile`：删除 `roomusic-ptp` 构建与复制。新增一个基于已固定 alpine 摘要的 `caps` 阶段：`apk add --no-cache libcap-utils`，复制 `/out/roomusic` 后 `setcap cap_net_bind_service=+p`，最终阶段从该阶段复制 `/app/roomusic`（运行镜像不新增包）。最终阶段加一行 `getcap /app/roomusic | grep -q 'cap_net_bind_service=p'` 校验。
- `compose.prod.yaml`、`deploy/nas/compose.yaml`：删 `ptp` 服务和 `ROOMUSIC_PTP_ADDR`；app `cap_add: [CHOWN, DAC_OVERRIDE, NET_BIND_SERVICE]`，注释说明 NET_BIND_SERVICE 用于 AirPlay 对时端口；保留 `no-new-privileges`。
- `.env.prod.example` 删 `ROOMUSIC_PTP_ADDR`、`ROOMUSIC_PTP_CONTAINER_NAME`。
- `scripts/check-production-compose.sh`：删 ptp 断言与 55441 用例，加 app cap_add 断言与“无 ptp 服务”断言；NAS 单文件等价性同步。

## 5. AirPlay 真实接收端测试

- `scripts/test-airplay.sh`：只构建 `./cmd/roomusic`（及 probe、fake-cast）。本地构建的二进制没有文件能力，`scripts/airplay/clock.yaml` 里的 app 改为对应生产默认的 root 方式：`user: "0:0"`、`cap_drop: [ALL]`、`cap_add: [NET_BIND_SERVICE]`、`no-new-privileges`（原 compose.yaml 的 65534 只在无时钟的轮次使用）。`--production` 轮用生产镜像以 1000:1000 运行，覆盖文件能力加运行时提权的非 root 路径。
- `check-clock.py`、`test-group.sh` 读时钟改为登录后调 `/api/v1/admin/diagnostics/ptp`（沿用 `playback.py` 的登录方式）。
- 端口占用：`collision.yaml` 的 port-holder 在 app 启动前占住端口，不变。
- 播放中失去时钟：原来 `stop ptp`；改为在首曲输出后用 app 网络命名空间里的 NET_ADMIN 侧车丢弃 UDP 319/320 报文（镜像固定摘要），使 peer 过期（`ptp/clock.go` 的 `remoteUntil`/`expires`）后发送端回退 NTP；结尾断言改为侧车已生效，不再检查 ptp 容器退出。
- `--production`：`production.yaml` 删 ptp 段；权限检查改为 app `["ALL"]`、cap_add 含 `NET_BIND_SERVICE`、用户与只读根，并确认时钟就绪（`ptp.ready` 日志）。

## 6. 兼容与回滚

- 不兼容旧 Compose（已选定）：升级说明写明删 `ptp` 服务、给 app 加 `NET_BIND_SERVICE`，执行 `docker compose up -d --remove-orphans`；不改时的表现见 prd。
- 回滚：退回上一版镜像需同时恢复旧 Compose（旧版 app 需要 ptp 容器提供 55440）。写进升级说明的降级段落。

## 7. 前端

- `frontend/src/features/lan-devices/messages.ts` 增加 `timingPermissionDenied`（中：`缺少绑定对时端口（UDP 319/320）的权限`；英：`Missing permission to use the timing ports (UDP 319/320)`），`lan-devices-settings.tsx` 的 `timingReasons` 加 `permission_denied`。
- `timingClockUnavailable` 文案“对时服务未运行”改为“精确对时尚未就绪”（英 `Precise timing isn't ready yet`），因为已没有独立服务。由主代理实现。
