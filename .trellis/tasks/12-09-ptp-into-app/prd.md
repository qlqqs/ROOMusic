# PTP 对时合入 app 容器

## Goal

去掉独立的 `ptp` 服务，app 进程内直接在 UDP 319/320 运行 PTP 时钟。生产部署从三个容器减为两个（app、postgres），
NAS 安装和飞牛打包少一个容器、少一个本地端口 55440。AirPlay 2 精确对时的行为不变。

## Background

- 现状：app 与 ptp 用同一镜像 `qlqqs/roomusic`，ptp 入口 `/app/roomusic-ptp`，root + `NET_BIND_SERVICE` 绑 319/320；
  app 经 `ROOMUSIC_PTP_ADDR`（默认 `127.0.0.1:55440`）的回环 HTTP 读时钟状态（`backend/internal/ptp/service.go:65`、
  `backend/internal/ptp/status.go:33`、`backend/internal/devices/service.go:72`）。拆分来自 11-24 AirPlay 提交 `865d2272`，
  当时 app 以 1000:1000 运行、拿不到低端口权限。
- 12-06 起 app 默认 root 运行（`compose.prod.yaml` `user: "${PUID:-0}:${PGID:-0}"`），PUID 非 0 与飞牛包仍以普通用户运行。
- PTP 代码除绑定 319/320 外没有其他特权需求（`backend/internal/ptp/network.go:34`）。

### 实测（Docker 29.9.2，独立网络命名空间、`ip_unprivileged_port_start=1024`，脚本在 `temp/ptp-cap-test/`）

| 二进制 | root、无 NBS（现 app 配置） | root + NBS + NNP | 1000 + NBS + NNP | 1000、无 NBS + NNP |
| --- | --- | --- | --- | --- |
| 无文件能力 | 绑定失败 | 成功 | 绑定失败 | 绑定失败 |
| `cap_net_bind_service=+ep` | **exec 失败，进程起不来** | 成功 | 成功 | **exec 失败** |
| `cap_net_bind_service=+p` + 程序启动时把它提到 effective | 绑定失败 | 成功 | 成功 | 绑定失败 |

NBS = `cap_add: NET_BIND_SERVICE`，NNP = `no-new-privileges`。结论：

- `+ep` 在容器没有 NBS 时让整个 app 启动失败；老用户只换镜像不改 Compose 正是这种情况，不能用。
- `+p` 加运行时提权：有 NBS 时 root 与普通用户都能绑，**不必去掉 no-new-privileges**；没有 NBS 时只是绑不上，app 照常启动。
- 多阶段构建 `COPY --from` 保留文件能力（最终镜像 `getcap` 可见）。

## Decisions（2026-12-09，选择框）

| 决定 | 选择 |
| --- | --- |
| 非 root（设了 PUID、飞牛包）怎么绑 319/320 | 给主程序加绑低端口的文件能力（实现用 `+p` 加运行时提权，见上表；保留 no-new-privileges） |
| 老 Compose 还带 `ptp` 服务 | 不兼容：镜像不再带 `roomusic-ptp`，升级说明要求删除 ptp 服务并给 app 加 `NET_BIND_SERVICE` |
| 任务组织 | 独立任务先做；`12-08-fnos-fpk` 去掉 ptp 容器与“ptp 文件能力”一项，改为依赖本任务 |

不兼容的影响（已告知并选定）：只换镜像不改 Compose 的老用户，旧 ptp 容器因入口不存在反复重启；app 缺 NBS 绑不上 319/320，
HomePod、Sonos Era 等必须 PTP 的设备显示“精确对时不可用”，兼容设备改用 NTP；其余功能不受影响。按升级说明改 Compose 后恢复。

## Requirements

- R1 app 进程启动时在后台运行 PTP 时钟，绑定 UDP 319/320，行为与原 `roomusic-ptp` 一致：网卡变化重开、端口占用或网络不可用时每 3 秒重试、日志事件 `ptp.ready` / `ptp.interfaces.changed` / `ptp.unavailable` 不变。
- R2 设备层直接读进程内时钟状态，不再经回环 HTTP；删除 `ROOMUSIC_PTP_ADDR`、`ptp.DefaultAddress`、`ptp.Client` 与 `cmd/roomusic-ptp`。
- R3 镜像里 `/app/roomusic` 带 `cap_net_bind_service=+p`；程序启动 PTP 前把 permitted 里已有的 `NET_BIND_SERVICE` 提到所有线程的 effective，没有则跳过。
- R4 绑定因缺权限失败（`EACCES`）时原因码为新的 `permission_denied`，网页给出对应说明；`port_in_use`、`network_unavailable` 行为不变。
- R5 生产 Compose（`compose.prod.yaml`）与 NAS 单文件（`deploy/nas/compose.yaml`）删除 `ptp` 服务与 `ROOMUSIC_PTP_ADDR`，app 的 `cap_add` 增加 `NET_BIND_SERVICE`，保留 `no-new-privileges`；`.env.prod.example` 删去 PTP 两行。
- R6 管理员诊断接口 `GET /api/v1/admin/diagnostics/ptp`（可带 `?peer=<局域网 IPv4>`）返回与原 `/status` 相同的 JSON，供 AirPlay 真实接收端测试与排障读取；不进管家工具（按管家路由覆盖测试登记排除）。
- R7 AirPlay 测试脚本（`scripts/test-airplay.sh` 与 `scripts/airplay/*`）改为单容器：端口占用、播放中失去时钟、生产镜像权限检查改用新方式，覆盖不减少。
- R8 文档与合同同步：README（中英）、`deploy/production/README.md`（含升级说明与入站端口表）、`docs/install-nas.md`、`docs/development-environment.md`、
  `.trellis/spec/backend/deployment-environment-contracts.md`、`.trellis/spec/backend/upnp-device-contracts.md`；下一版发版说明写升级注意。
- R9 `12-08-fnos-fpk` 的 prd/design/implement 去掉 ptp 容器、ptp 文件能力与“去掉 no-new-privileges”，注明依赖本任务。

## Acceptance Criteria

- [ ] A1 生产 Compose 只有 app、postgres 两个服务；`scripts/check-production-compose.sh` 通过并校验 app 的 `cap_add` 为 `CHOWN, DAC_OVERRIDE, NET_BIND_SERVICE`、无 ptp 服务。（R5）
- [ ] A2 生产镜像内 `getcap /app/roomusic` 为 `cap_net_bind_service=p`；镜像不含 `/app/roomusic-ptp`。（R2、R3）
- [ ] A3 生产镜像在独立网络命名空间（`ip_unprivileged_port_start=1024`）下：root + NBS + NNP、1000 + NBS + NNP 都能 `ptp.ready`；不加 NBS 时 app 正常启动、`/readyz` 通过，时钟原因码 `permission_denied`。（R1、R3、R4）
- [ ] A4 `scripts/test-airplay.sh --ptp` 通过：原生 PTP 锚点与 nqptp 选钟一致、端口占用回退 NTP、播放中失去时钟回退 NTP。（R1、R6、R7）
- [ ] A5 `scripts/test-airplay.sh --production <本地镜像>` 通过，权限检查对应单容器配置。（R5、R7）
- [ ] A6 局域网设备页对 `permission_denied` 显示中英文说明。（R4）
- [ ] A7 仓库内不再出现 `ROOMUSIC_PTP_ADDR`、`roomusic-ptp`、`55440` 的运行配置引用（发版历史说明除外）。（R2、R5、R8）

## Out of Scope

- 不改 PTP 协议实现、跟随端样本选择与 AirPlay 发送逻辑。
- 不为旧 Compose 保留过渡程序或回环状态接口。
- 飞牛包本身的实现（仍在 `12-08-fnos-fpk`）。
- 其他 Docker 版本（NAS 常见的旧版本）上的文件能力行为在飞牛验收时实测；失败只影响精确对时。

## Planning Decision Record

- Route: human selection。Selector：qlqq，2026-12-09 审阅规划摘要后回复“开始”批准。理由：实测证明 `+p` 加运行时提权在缺权限时不影响启动、且不必去掉 no-new-privileges，满足已选方案。
