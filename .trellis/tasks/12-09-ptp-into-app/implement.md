# 执行计划：PTP 对时合入 app

分工：后端、部署、测试脚本与文档由 Codex 实现代理（gpt-6.2-astra，high）完成；新增与改写的测试由另一个 Codex 测试代理（gpt-6.2-sol，high）完成；前端文案由主代理完成。用 Orca 编排（实现 → 测试，有先后依赖），工作目录用 `orca worktree create` 建在分支 `feat/ptp-into-app`（基线 main）。子代理不提交 Git。

## 1. 实现代理（不写新测试，只改被改动打破的已有测试的注入方式）

1. `backend/internal/ptp`：`Start`/`Clock.Status`/`Clock.PeerStatus`；删 HTTP 服务、`Client`、`DefaultAddress`、`loopback`；`EACCES` → `permission_denied`；`raiseBindCapability`（linux 与其他平台两个文件）。
2. `backend/internal/devices`、`devices/airplay`：时钟改为接口；删 HTTP 失败的 `clock_unavailable` 分支。
3. `backend/internal/app/app.go` 与构造参数、`platform/config` 删 `PTPAddress`；集成测试辅助函数默认注入不可用假时钟；`devices/output_airplay_test.go`、`app/airplay_integration_test.go` 改注入方式。
4. `platform/diagnostics/httpapi`：`GET /api/v1/admin/diagnostics/ptp`；`steward/apitools/exclusions.go` 登记。
5. 删 `backend/cmd/roomusic-ptp`；`deploy/production/Dockerfile` 按 design §4。
6. `compose.prod.yaml`、`deploy/nas/compose.yaml`、`.env.prod.example`、`scripts/check-production-compose.sh`。
7. `scripts/test-airplay.sh`、`scripts/airplay/{clock,production,compose}.yaml`、`check-clock.py`、`test-group.sh`、失去时钟侧车。
8. 文档与合同（prd R8）；`docs/releases/` 新建下一版草稿的升级注意（删 ptp 服务、加 NET_BIND_SERVICE、`--remove-orphans`、不改时的表现、降级需恢复旧 Compose）。
9. `12-08-fnos-fpk` 规划文档同步（prd R9）。

实现代理验证（只跑改动涉及的）：
- `cd backend && mise exec -- go build ./... && mise exec -- go vet ./internal/ptp/... ./internal/devices/... ./internal/app/... ./internal/platform/...`
- `cd backend && mise exec -- go test ./internal/ptp/... ./internal/devices/... ./internal/platform/diagnostics/... ./internal/steward/apitools/...`
- 依赖门禁：`cd backend && mise exec -- go test ./internal/app/ -run TestDependencyRules`（按 `dependency_rules_test.go` 实际用例名）
- `scripts/check-production-compose.sh`
- `rg -n 'ROOMUSIC_PTP_ADDR|roomusic-ptp|55440' --glob '!docs/releases/v*' --glob '!.trellis/tasks/archive/**'` 无运行配置引用（A7）

## 2. 测试代理

- `ptp` 单测：`PeerStatus` 取值规则（原 `status_test.go` 迁移）、`EACCES` 分类、提权函数在 permitted 无该能力时不报错。
- 诊断接口：管理员可读、非管理员 403、peer 非法 400；管家路由覆盖测试通过。
- 镜像实测（A2、A3）：本地构建生产镜像到唯一标签，独立网络命名空间加 `--sysctl net.ipv4.ip_unprivileged_port_start=1024`，三种身份组合跑 app 并读日志、`/readyz`、诊断接口；结束删除镜像与容器。
- `sg docker -c 'scripts/test-airplay.sh --ptp'`（A4）与 `sg docker -c 'scripts/test-airplay.sh --production <镜像>'`（A5）。
- AirPlay 相关集成用例：`ROOMUSIC_TEST_RUN` 收窄到 `TestPostgreSQLAirPlay` 与 Cast 用到时钟的用例。

## 3. 主代理

- 前端文案（design §7）；`cd frontend && npm run typecheck` 与 lan-devices 相关单测。
- 验收：审阅 diff 有无越界、核对 A1–A7；新诊断接口不需要前端样本。
- 合入前门禁（memory）：依赖门禁 + 改动包整包单测已由子代理跑过的沿用。

## 回滚点

- 后端与部署在同一分支，整体回退；镜像层回滚须同时恢复旧 Compose（见 design §6）。

## 实现备注（第 1–8 项）

### 改动文件

以下路径相对于仓库根目录。同一行中的文件共用左侧目录前缀。

| 目录 | 文件 | 改动 |
| --- | --- | --- |
| `backend/internal/ptp/` | `service.go`、`clock.go`、`status.go`、`capability_linux.go`、`capability_other.go` | 进程内 Clock、按接收端查状态、分类绑定错误。Linux 使用 capget 和所有线程的 capset 启用已授予的低端口权限。 |
| `backend/internal/ptp/` | `network_test.go`、`status_test.go` | 已有网卡变化、快照测试直接驱动时钟，移除回环 HTTP 专属断言。 |
| `backend/cmd/` | `roomusic/main.go`、删除 `roomusic-ptp/main.go` | 服务进程启动时钟并绑定应用生命周期，CLI 子命令按原入口执行。 |
| `backend/internal/app/` | `app.go`、`airplay_integration_test.go`、`dependency_rules_test.go` | 以 Option 注入共享时钟，默认用未启动的 Clock，集成夹具可切换状态。登记 app 和诊断接口的 PTP 依赖，撤销 PTP 包的 HTTP 依赖许可。 |
| `backend/internal/devices/` | `service.go`、`output_airplay.go`、`output_sonos.go`、`output_airplay_test.go` | 设备快照和托管输出共用本地时钟来源，失钟测试使用可切换的假时钟。 |
| `backend/internal/devices/airplay/` | `media.go`、`clock.go`、`sender.go`、`sender_test.go` | 协商和心跳读取进程内状态，保留按对端选钟与失钟后重建会话。 |
| `backend/internal/platform/config/` | `config.go` | 删除时钟 HTTP 地址配置。 |
| `backend/internal/platform/diagnostics/httpapi/` | `handlers.go`、`handlers_test.go`、`client_events_test.go`、`probes_integration_test.go` | 增加管理员 PTP 诊断，适配已有测试的注册参数。 |
| `backend/internal/steward/apitools/` | `exclusions.go`、`routes.json` | 将 PTP 路由排除在管家工具之外，按覆盖测试生成实际路由清单。 |
| 部署 | `compose.prod.yaml`、`deploy/nas/compose.yaml`、`.env.prod.example`、`deploy/production/Dockerfile`、`scripts/check-production-compose.sh` | 两服务部署，app 增加 NET_BIND_SERVICE。独立构建阶段设置文件能力，最终阶段临时挂载 getcap 工具及其库核对复制后的能力。 |
| `scripts/` | `test-airplay.sh` | 编译单一应用入口，按轮次装配夹具，检查生产权限、就绪事件、丢包命中与会话回退。 |
| `scripts/airplay/` | `compose.yaml`、`clock.yaml`、`production.yaml`、`collision.yaml`、`loss.yaml` | 测试网络强制低端口权限，端口占用者先就绪，失钟轮侧车按首曲信号开始丢包。 |
| `scripts/airplay/` | `check-clock.py`、`playback.py`、`group-playback.py`、`test-group.sh` | 复用播放夹具的管理员会话，核对 nqptp 共享区、诊断与音频，编组保存当前时钟快照。 |
| 用户文档 | `README.md`、`README.en.md`、`deploy/production/README.md`、`docs/install-nas.md`、`docs/development-environment.md`、`docs/releases/v0.8.23.md` | 更新服务数、端口归属、诊断、升级与降级。当前最新标签和说明均为 v0.8.22，下一版草稿为 v0.8.23。 |
| `.trellis/spec/backend/` | `deployment-environment-contracts.md`、`diagnostics-contracts.md`、`upnp-device-contracts.md`、`airplay-device-contracts.md`、`index.md` | 同步权限、状态和原因码。原局域网合同已超过单文件大小约定，将 AirPlay 章节迁至单独合同，保留原章节链接入口。 |

### 实际验证

前五项在 `backend/` 执行，Compose 与引用扫描在仓库根执行。

| 命令 | 结果 |
| --- | --- |
| `mise exec -- go build ./...` | 通过。 |
| `mise exec -- go vet ./internal/ptp/... ./internal/devices/... ./internal/app/... ./internal/platform/... ./internal/steward/...` | 通过。 |
| `mise exec -- go test ./internal/ptp/... ./internal/devices/... ./internal/platform/diagnostics/... ./internal/steward/apitools/... ./internal/platform/config/...` | 通过。最终用同范围的 `go test -json` 确认 20 个有测试的包通过。宿主机的 UDP 319/320 已被占用，网卡变更重开端口测试跳过。未配置隔离测试库，涉及 PostgreSQL 的测试跳过，含诊断、管家只读查询、SlimProto/UPnP 与 Sonos。 |
| `mise exec -- go test ./internal/app/ -run '^TestPackageDependencyDirections$'` | 按源码确认实际用例名。初次报告 app 新增 PTP 依赖未登记，更新依赖合同后通过。 |
| `mise exec -- go test ./internal/app/ -run '^TestStewardAPIRouteCoverage$'` | 初次发现路由清单过期，使用 `ROOMUSIC_UPDATE_API_ROUTES=1` 运行同一用例更新清单，再以常规模式运行通过。 |
| `sg docker -c 'scripts/check-production-compose.sh'` | 通过。主配置和 NAS 配置等价，仅有 app 和 postgres，校验 app 的三个能力。 |
| `rg -n 'ROOMUSIC_PTP_ADDR\|roomusic-ptp\|55440' --glob '!docs/releases/v*' --glob '!.trellis/tasks/archive/**' --glob '!.trellis/tasks/12-0*/**'` | 正则的三个选项用竖线分隔。无匹配，退出码 1。额外包含隐藏文件扫描同样无匹配。 |

### 与设计的实现差异

- 生产入口通过 `WithPTPClock(ptp.Start(...))` 注入真实时钟。多个既有测试和 CLI 测试直接用 `app.New/Open`，这些调用默认持有未启动的零值 Clock，均不会在宿主机创建监听。设备层与发送端共用定义在 airplay 包的两方法接口。
- 原占用夹具借用 app 网络命名空间，app 先启动时会先绑定端口。现由 port-holder 持有网络命名空间及 app DNS 别名，绑定两端口通过健康检查后才启动 app。
- shairport-sync 通常由发送端充当主钟；PTP 丢包之后，mDNS 公告仍会为该接收端续期。因此失钟侧车还暂停发往组播地址的 mDNS 入站报文，保留单播探测与播放。演练等对端到期、输出发出 NTP 回退事件，再采集第二曲新 PCM。
- 单机演练在已登录的播放脚本中读取接口，共享接收端 IPC 以同步读取 nqptp。编组使用已登录的 group-playback 会话直接写出 clock.json。
- 本次保留运行镜像的软件包集合，用构建挂载提供 getcap。生产镜像和真实接收端效果由下一阶段验证。

### 交给测试代理

- 用合成快照补充 PeerStatus 的本机不可用分支、LAN/非法 IPv4 边界、EACCES 和无 permitted 绑定权限的行为。已有可用本机、已知/未知接收端和公网拒绝断言已迁移。
- 诊断接口补充管理员、未登录、普通成员、非法 peer（含空字符串、公网与 IPv6）及成功结果的 HTTP 状态、JSON、缓存头断言。
- 在独立网络命名空间且 UDP 319/320 空闲时验证网卡变化重开、停止后释放端口。构建生产镜像验证文件能力、单一二进制、root/非 root 有 NBS 的就绪和缺 NBS 时应用就绪及 permission_denied。
- 运行 `scripts/test-airplay.sh --ptp`、`scripts/test-airplay.sh --production <本地镜像>`，核对失钟轮 mDNS 到期、包计数、回退会话及恢复的 PCM；核对编组会话保存的 clock.json。执行任务计划中的 AirPlay/Cast 隔离库集成测试。
- 本派工完成第 1–8 项。第 9 项与前端由主代理处理，本派工未运行整包集成、真实接收端、生产镜像构建或前端测试。

## 测试记录

### 新增和扩充的用例

- `backend/internal/ptp/status_test.go`：已知和未知对端继续使用真实快照逻辑。补测本机不可用时各对端返回相同快照，接受链路本地 IPv4，拒绝公网、回环、IPv6 和无效地址。以包装后的系统错误测试 `port_in_use`、`permission_denied` 和 `network_unavailable`。
- `backend/internal/ptp/capability_linux_test.go`：Linux 子进程在固定线程内确保 permitted 集合没有绑定能力，调用 `raiseBindCapability` 应返回 nil。
- `backend/internal/ptp/network_test.go`：扩充网卡变化用例，取消时钟后重新绑定 UDP 319/320，确认两个端口均已释放。
- `backend/internal/platform/diagnostics/httpapi/handlers_test.go`：沿用合成会话夹具，覆盖管理员本机和局域网对端 JSON、匿名 401、成员 403、空 `peer`、公网、IPv6 和乱码 400。所有响应均应带 `Cache-Control: no-store`。
- `frontend/src/app/lan-devices-settings.test.tsx`：复用 AirPlay 设备样本，将 `timing_reason` 设为 `permission_denied`，验证中英文设备行分别显示对应提示。

### 验证命令与结果

| 命令 | 结果 |
| --- | --- |
| `cd frontend && mise exec -- npm ci` | 通过，安装 358 个包。npm 报告 2 条已有依赖漏洞提示，本次单测和类型检查随后通过。 |
| `cd frontend && mise exec -- npx vitest run src/app/lan-devices-settings.test.tsx` | 通过，1 个文件、22 个用例。 |
| `cd frontend && mise exec -- npm run typecheck` | 通过。 |
| `cd backend && mise exec -- go test -v ./internal/ptp ./internal/platform/diagnostics/httpapi` | 两包通过。宿主机在 UDP 319 绑定时报权限不足，网卡变化用例跳过，改在隔离容器执行。需要数据库的页面诊断往返在此命令中跳过，后续集成测试通过。 |
| `cd backend && CGO_ENABLED=0 mise exec -- go test -c -o ../temp/ptp-worker.GowvPaJc/ptp.test ./internal/ptp`，再以 `docker run --rm --network bridge --sysctl net.ipv4.ip_unprivileged_port_start=1024 --user 0:0 --cap-drop ALL --cap-add NET_BIND_SERVICE --security-opt no-new-privileges --read-only` 挂载并执行 `ptp.test -test.v -test.run '^TestPTPRunReopensBothPortsAfterLANAddressChange$'` | 通过。两次就绪事件之间收到网卡变化事件，停止后可重新绑定 UDP 319/320。 |
| `sg docker -c 'docker build -f deploy/production/Dockerfile -t roomusic-ptp-test:gowvpajc .'` | 通过。最终构建阶段输出 `/app/roomusic cap_net_bind_service=p`。 |
| `docker run --rm --read-only --entrypoint sh roomusic-ptp-test:gowvpajc`，用只读挂载的临时 Go 程序读取 `security.capability`，并执行 `test ! -e /app/roomusic-ptp` | A2 通过。最终镜像内读到 `permitted=0x400 inheritable=0x0 effective=0`，`/app` 只列出 `entrypoint.sh` 和 `roomusic`。 |
| `sg docker -c 'scripts/test-airplay.sh --ptp'` | A4 失败。原生轮的播放锚点和 nqptp 同选 `8ad04f82ae4a4d9e`。端口占用轮采用 RAOP/NTP，PTP 专用设备报告 `port_in_use`。失钟轮已等到对端时钟不可用，随后等待 NTP 会话超时，捕获 5,303,412 帧。 |
| `sg docker -c 'scripts/test-airplay.sh --production roomusic-ptp-test:gowvpajc'` | A5 失败。容器权限配置断言通过，但首轮的非 root app 记录 `ptp.unavailable`、`permission_denied`。`playback.py:229` 收到 `timing_protocol=NTP`，因此未进入生产镜像端口占用轮。 |
| `AIRPLAY_CAPTURE_DIR="$PWD/temp/ptp-worker.GowvPaJc/group-capture" scripts/test-airplay.sh --group-only`（经 `sg docker -c`） | `clock.json` 保存成功，内容为 `{"available":true,"role":"master","clock_id":4228286192309074011,"grandmaster_id":4228286192309074011,"offset_ns":0}`。编组演练退出 1，接收端未记录原生播放锚点或 nqptp 选钟。 |
| `ROOMUSIC_TEST_RUN='^TestPostgreSQL(AirPlay\|ZonesAirPlay\|Diagnostics\|ClientDiagnosticPage\|C9Diagnostics\|Cast\|StewardReportDiagnostics\|SubsonicDiagnostics\|SonosPairingUsesAirPlayKey)' mise exec -- ./scripts/test-integration.sh` | 首次失败。宿主机 TCP 3483 已被占用，`TestPostgreSQLCastAPISamples` 的 `cast-settings` 样本因此多出 `slimproto_unavailable=port_in_use`。首次执行与写入测试文件重叠，PTP 包还出现一次 `could not import fmt (open : no such file or directory)`，后续编译正常。 |
| `ROOMUSIC_TEST_RUN='^TestPostgreSQL(AirPlay\|ZonesAirPlay\|Diagnostics\|ClientDiagnosticPage\|C9Diagnostics\|CastPlayback\|CastSharingAndFormats\|StewardReportDiagnostics\|SubsonicDiagnostics\|SonosPairingUsesAirPlayKey)' mise exec -- ./scripts/test-integration.sh` | 独立 Compose 项目重试通过，16 项顶层测试通过，含 AirPlay 编组、Cast 播放与共享、Sonos 配对、管理员诊断和页面诊断往返。受宿主机端口影响的 Cast 样本用例未纳入这次重试。 |

集成命令均通过 `sg docker -c` 启动，首次 Compose 项目名为 `roomusic-compose-test-ptp-gowvpajc`，重试为 `roomusic-compose-test-ptp-gowvpajc-retry`。表中的 `\|` 表示 Markdown 转义，实际正则以 `|` 分隔选择项。

### 镜像身份组合（A3）

Docker 29.9.2。每组使用独立容器网络命名空间，指定 `--sysctl net.ipv4.ip_unprivileged_port_start=1024 --read-only --tmpfs /tmp --cap-drop ALL --security-opt no-new-privileges`。PostgreSQL 使用项目固定镜像，位于本次专用 bridge 网络，数据采用 tmpfs。

| `docker run` 的身份和额外参数 | `/readyz` | 关键证据 |
| --- | --- | --- |
| `--user 0:0 --cap-add CHOWN --cap-add DAC_OVERRIDE --cap-add NET_BIND_SERVICE` | 200 | `{"event":"ptp.ready","interfaces":1,"clock_id":16574643890385069885}`。`CapPrm=CapEff=0000000000000403`。 |
| `--user 1000:1000 --cap-add NET_BIND_SERVICE` | 200 | **失败**。`{"event":"ptp.unavailable","reason":"permission_denied","error":"listen udp4 :319: bind: permission denied"}`。`CapBnd=0000000000000400`，`CapPrm=CapEff=0`。 |
| `--user 0:0 --cap-add CHOWN --cap-add DAC_OVERRIDE` | 200 | `{"event":"ptp.unavailable","reason":"permission_denied","error":"listen udp4 :319: bind: permission denied"}`。初始化管理员 201，登录 200。诊断返回 HTTP 200、`no-store`、`{"available":false,"clock_id":8268638037443966564,"grandmaster_id":0,"offset_ns":0,"reason":"permission_denied"}`。 |
| 排查对照，`--user 1000:1000 --cap-add NET_BIND_SERVICE --entrypoint /app/roomusic` | 200 | `{"event":"ptp.ready","interfaces":1,"clock_id":4496233130697183436}`。`CapPrm=CapEff=0000000000000400`。保持同一个数据库和安全参数。 |

每组 `/proc/1/status` 的 `NoNewPrivs` 为 1。镜像默认先执行未携带该文件能力的 `/app/entrypoint.sh`，再由 shell `exec /app/roomusic`。非 root 容器在这条路径中仅有 bounding 位，`no-new-privileges` 下后续 exec 无法通过主程序文件能力增加 permitted。建议将等待数据库的逻辑移到主程序启动流程，或者由镜像直接执行带文件能力的主程序并保留等库行为，随后复测 A3、A5。

### 接收端失败排查

- **A4 失钟夹具。** 单独复用 `scripts/test-airplay.sh` 的 `run_fixture airplay2 ROOMusic-AirPlay2 "$receiver2" lost`，同时用 `docker logs -f` 采集 app 全程日志，`docker exec <本次 clock-filter> iptables -nvxL` 采集规则计数。第二次也先连上 `airplay2` 和 `PTP`，最后一次采样记录侧车丢弃 2,331 个出站 UDP 319/320 包和 79 个入站 mDNS 包。进入等待 NTP 阶段时，应用记下 `{"event":"airplay.output.disconnected","error":"AirPlay 接收端已离线"}`，随后脚本超时，捕获 5,293,880 帧。失钟轮的入站 mDNS 过滤同时影响 `ptp` 浏览和设备注册。手动目标在公告仍有效期间通常不刷新，公告到期后也要等下一次手动探测。建议先让测试接收端实际提供远端时钟，再只阻断 PTP，使时钟失锁期间设备仍在线。复测应同时核对设备在线、出站丢包命中、`airplay.output.fallback` 和第二曲新 PCM。
- **编组启动时序。** `--group-only` 的 app 记录 `ptp.ready`，主输出却以 `{"event":"airplay.output.connected","protocol":"raop","timing":"NTP","fallback":null}` 起播。双原生组与混合组的稳态脉冲 p95 分别为 0.005 ms 与 0.605 ms，但 `group-playback.py:165` 的原生锚点检查失败。编组夹具现按设备名和在线状态放行，RAOP 公告可先于完整 AirPlay 2 状态出现。建议在启动编组前，等待两台原生接收端的 AirPlay 2 地址、PTP 能力和对应诊断快照均可用，再检查主输出和接收端实际选钟。

### 清理

- 使用 `docker ps -a`、`docker network ls` 和 `docker volume ls` 按本次项目名核对，测试容器、网络和测试卷均已清理。执行 `docker image rm roomusic-ptp-test:gowvpajc`，用 `docker image inspect` 确认该标签已删除。
- 清理临时构建程序、测试数据库、合成音频和抓包数据。命令日志和编组 `clock.json` 留在 Git 忽略的 `temp/archive/2026-12-09/ptp-worker-gowvpajc/`，供复核。前端本地依赖目录保留供后续验证复用。
- `git diff --check` 通过。此次验证只运行定向用例，未执行全量后端或前端测试，也未改生产代码、脚本或部署文件。

## 返工 1

### 生产入口、等库与 A3/A5

- 原入口先启动 shell。非 root 与 `no-new-privileges` 同时启用时，shell 的 permitted 集合为空，后续执行带 `cap_net_bind_service=p` 的文件无法获得该能力。镜像现直接执行 `/app/roomusic`，移除了应用入口脚本及其构建上下文例外；保留 PostgreSQL 18 客户端和镜像中的 `pg_dump` 版本检查。生产演练的 `entrypoint: !reset null` 仍需清除基础夹具的 `/roomusic` 覆盖，才能验证实际镜像默认入口。
- 服务模式按已有 `ROOMUSIC_ENV=production` 进入等待。主程序复用 `postgres.Connect`，每次探测最多 3 秒，失败后等待 2 秒，可响应停止信号。首次等待及此后约每 30 秒记录 INFO 事件 `platform.database.waiting`、`module=platform`、`waited_seconds`。首次安装时若密码文件尚在等待数据库容器生成，先用部署地址探测。服务接受连接后才读取完整配置、处理待恢复的备份、调用 `openDatabase`；迁移、认证和目录初始化的错误仍走原启动路径。带参数的 CLI 先行分派。生产说明、部署合同和 Compose 检查同步更新。
- `cd backend && mise exec -- go build ./... && mise exec -- go test ./cmd/roomusic/...` 通过。此命令使用当前开发环境，需隔离测试库的 CLI 用例未运行。本地没有前端 dist，真实内嵌资源哈希检查在生产镜像构建阶段执行通过。`sg docker -c 'scripts/check-production-compose.sh'` 通过，核对了使用生产模式和镜像入口，以及 NAS 与主配置等价。
- `sg docker -c 'docker build -f deploy/production/Dockerfile -t roomusic-ptp-rework:bb012968 .'` 通过；镜像的 `Config.Entrypoint` 为 `["/app/roomusic"]`。A3b 在专用 bridge 网络以 `docker run --user 1000:1000 --cap-drop ALL --cap-add NET_BIND_SERVICE --security-opt no-new-privileges --read-only --tmpfs /tmp --sysctl net.ipv4.ip_unprivileged_port_start=1024` 先起应用；第 0 秒、第 30 秒见等待事件，期间 HTTP 端口尚未接受连接。随后启动 PostgreSQL 18.1，数据放 tmpfs。应用无需重启即出现 `ptp.ready`，`/readyz` 返回 HTTP 200、`{"status":"ready"}`；PID 1 的 CapPrm、CapEff 均为 0x400，NoNewPrivs 为 1。
- 用同一镜像、独立的 `--network none` 容器指定 development 和无服务的本地数据库地址，见 `platform.database.unavailable` 和 `platform.server.starting`，`/readyz` 返回 503。`docker exec <测试应用> /app/roomusic --version` 正常返回。
- `sg docker -c 'scripts/test-airplay.sh --production roomusic-ptp-rework:bb012968'` 通过。非 root 原生轮中，播放锚点与 nqptp 同选 `96ada258a115e037`，曲间立体声 RMS 误差为零。占用轮以 RAOP/NTP 起播，必须 PTP 的设备报告 `port_in_use`，成员激活返回 409，Cast 实际拉流与暂停均通过。

### 在线接收端失钟

- ShairportSync 的公告不要求它当主钟，nqptp 还会用短暂 Announce 唤醒发送端。只有本机自由运行主钟时，丢 PTP 包不会使它失锁；mDNS 又会延长接收端的 `expires`。原夹具阻断 mDNS 后设备也会过期，输出在重建 NTP 会话前断开。
- 增加仅用于失钟轮的 linuxptp 主钟容器，使用软件时间戳、只提供时钟、无系统校时权限。首曲期间先确认该接收端的诊断为可用 follower；侧车只丢发往主钟 UDP 319 的延迟请求。上游持续公告和同步，`remoteUntil` 续期，接收端发现与音频链路畅通；缺少 Delay_Resp 后 `lastSample` 超过 3 秒，`PeerStatus` 变为同一 grandmaster 的 `clock_unlocked`。夹具检查接收端在线、丢包计数、失锁原因、输出回退事件、Classic 播放会话以及回退后新增的第二曲 PCM。生产 PTP 和发送端逻辑沿用现有实现。

- `sg docker -c 'scripts/test-airplay.sh --ptp'` 最终退出 0。原生轮双方选钟 `663ea7100f61350e`；端口占用轮按 NTP 播放，HomePod 专用模型返回 409；失钟轮丢弃 23 个发往上游主钟的包，`grandmaster_id=6805889014985227410`，接收端在线。应用记录带 `clock_unlocked` 的 `airplay.output.fallback`，接收端记录 Classic 播放，回退后新收到的第二曲幅值为 12000.0，播放区也已切到第二曲。
- 夹具最初尝试的 Alpine 3.23 仓库没有 linuxptp，改用仓库已固定摘要的 Debian 12 slim 在测试镜像内安装。一次中间复测已通过失锁和音频断言，但运行期间编辑了 shell 脚本，解释器继续读取时退出 127；上面的最终验证在文件固定后重新完整执行。

### 编组基线与启动条件

- 在本工作目录的 `temp/` 下执行 `git worktree add --detach <临时目录> 8ccaef1a`，在检出中执行 `sg docker -c 'scripts/test-airplay.sh --group-only'`。main 基线退出 0。双原生和混合组稳态 p95 分别为 0.269、0.287 ms，通过原生锚点、在线成员变更、离线与恢复、新曲脉冲和抓包检查；已执行 `git worktree remove <临时目录>`。
- 旧失败记录为 `protocol=raop, timing=NTP, fallback=null`。`openMedia` 在原生握手失败后会保留错误，直接走 RAOP 才会得到这一组合。编组原先只凭名称和在线状态放行，先到的 RAOP 公告已可满足。夹具现对两台原生设备等待 `airplay_address`、`timing_protocol=PTP` 及对应 IP 的可用时钟，再设置音质、音量并激活编组。接收端锚点与稳态阈值沿用基线。
- 当前分支首次运行已确认主输出 `airplay2/PTP/fallback=null`，但双原生稳态 p95 为 7.993 ms，随后混合组等相同源脉冲超时。与其他演练错开后，使用独立采集目录再执行 `sg docker -c 'scripts/test-airplay.sh --group-only'` 退出 0；两台原生接收端的锚点和 nqptp 同选 `22ba5f480616da38`。双原生与混合组稳态 p95 分别为 0.007、0.072 ms，成员加入、移出、掉线恢复及新曲脉冲全部通过，三个接收端均记录零个过期包。首次超差的具体原因未证实，两轮使用相同阈值和生产代码。

### 清理与遗留

- 按本次 14 个独立 Compose 项目标签逐一检查容器、网络和卷，全部为空。A3b 与开发降级容器、专用网络、生产镜像标签、夹具预检标签及 Compose 创建的各轮主钟镜像均已清理。确认临时基线检出已移除。复核命令、日志及成功的编组时钟快照保存在 Git 忽略的 `temp/archive/2026-12-09/ptp-rework-bb0129/`，已清理合成音频和抓包。
- 指定验收项均已通过；编组测得的一次超差留作记录。本轮只改现有应用启动与部署、文档及演练夹具，未写新单测、未改测试代理的用例、未提交 Git。
