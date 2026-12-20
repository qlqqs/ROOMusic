# 播放链路：PTP 网卡变化、封面并发、锁内重建、旧直出接口

- 父任务：../12-20-scan-fixes/prd.md（决定 D7）
- 通用约定：../12-20-scan-fixes/agent-guide.md
- 只按 host 网络部署考虑。行号基于扫描基线，动手前重新核对。

## 需求

### R6 网卡集合一变，PTP 引擎就整体重开，必须用 PTP 的设备被结束播放

- 位置：
  - `playback/ptp/clock.go:325-328`：网卡集合一变就返回 errLinksChanged，整体重开引擎、清空对端；
  - `service.go:77-78`：重开时发布空的对端表；
  - `network.go:66-89`：lanLinks 把所有 UP 且 MULTICAST、带私网 IPv4 的网卡都算进来；
  - `devices/airplay/sender.go:574-576`：心跳里的 refreshClock 一次失败就调 clockLost；
  - `airplay/clock.go`：对 RequiredPTP 的设备（HomePod、Sonos Era）直接 finish，播放区离线暂停。
- 对比：RTSP 心跳要连续 3 次失败才判定。
- 触发：host 网络下，宿主上 Docker 网桥增删、VPN 起停。
- 要求：
  - 网卡集合变化时只增删组播成员。未变的网卡保留对端和同步状态，不发布空表。
  - 时钟检查失败与 RTSP 心跳一样给宽限：连续 3 次失败才判定失去时钟，单次失败不结束播放。
  - 不按网卡名字猜虚拟网卡。

### R12b Subsonic 封面缩放不限并发

- 位置：
  - `subsonic/httpapi/browse_cover.go:94` 只按 id 和尺寸档做 singleflight；
  - `platform/imagefit/fit.go:19` 的像素预算是 64Mi。
- 后果：大图首次解码一次约 1 GiB，多张并发时，单容器下 OOM 会连带内置 PG 一起被杀。
- 要求：
  - 所有走 imagefit 解码和缩放的路径，共用一个进程级并发上限（1–2）。用 grep 找全调用方，不只改 Subsonic。
  - 核算单次解码的峰值内存，必要时下调像素预算，使“上限 × 单次峰值”可控（约 512 MiB 以内）。报告里写明数值和超预算时的现有行为。

### L3 单台失去 PTP 后，在 Sender.mu 锁内同步重建 NTP 会话

- 位置：`devices/airplay/clock.go:72-97/178-209`。重建最长约 13 秒，期间 WritePCM、Close 都在等锁。
- 要求：与编组路径的做法一致，在锁外后台重建；锁内只交换结果。

### L4 Subsonic 音频流不用 LifecycleReader

- 位置：`subsonic/httpapi/audio.go:103/116-128`。
- 现象：
  - 停机时要等满 10 秒；
  - 之后 WaitFor* 拿到的是已过期的 ctx，select 随机选中，可能误记“退出超时”日志。
- 要求：与主音频路径一样用 `playback.LifecycleReader`，并修正这个 select 竞态。

### L5 卷积每块都重新分配 FFT 临时缓冲

- 位置：`dsp/internal/fft/fft.go:90/116`。65536 抽头立体声每秒约分配 40 MiB。
- 要求：每个卷积器或 FFT 计划持有自己的临时缓冲并复用，不改变输出结果。

### L6 编组漂移补偿的检查点只增不减

- 位置：`render/drift_frames.go:123`。连续播放数天，会涨到几十到上百 MB。
- 要求：只保留计算所需窗口内的检查点，超出的丢弃，不改变补偿结果。

### D7 删除旧直出接口

- 要删的接口：
  - `GET /api/v1/tracks/{id}/playback`（preflight）
  - `GET`、`HEAD /api/v1/tracks/{id}/audio`
  - 两者都在 `playback/httpapi/handlers.go:51-52`
  - `POST /api/v1/me/plays`（`listening/httpapi/handlers.go:31`）。其他 /me/plays 路由保留。
- 删掉只为这些接口服务的代码。服务层的 Prepare 若 `playback/stewardtools` 仍需要，就保留；若删掉接口后只剩管家工具在用，看能否改用现行的渲染、播放区路径，以清晰为准，在报告里说明。
- 同步处理：
  - `playback-contracts.md`：删除 §0 里的“旧直出接口只保留到下一版”说明和 §2–§7 中只描述这些接口的合同，保留仍有效的部分，比如 /api/v1/playback/formats。
  - `listening-contracts.md` 里 POST /me/plays 的部分；
  - 路由清单（routes.json 等）、管家接口工具目录或 `steward/apitools/exclusions.go`；
  - 相关接口样本。
- 前端若还有调用这些接口的 API 函数、解码器或测试：不在本子任务里改，在报告里逐个列出文件和符号，交给前端子任务。

### D8 删除播放区协议里的旧队列导入命令

- 前端已在 scan-fix-frontend 删除旧队列导入，legacy-import.ts 是 import 命令唯一的调用方。
- 删除 zones 里只为 `import` 命令服务的部分：
  - 输入解析：`zones/httpapi/input.go` 约 160 行；
  - 校验：`zones/validation.go` 约 55 行；
  - 状态与持久化里的“已导入过”标记，若有的话。
- `zones/settings_peq*.go` 里的 `"import"` 是 PEQ 来源类型，与本项无关，保留。
- 一并删除只为 import 服务的协议部分（决定 D19）：
  - 命令结果的 `Imported` 字段（`zones/types.go` 的 CommandResult）；
  - `queue_restored` 事件种类，以及 ZoneEvent 里只有它用的字段；
  - `PersistedZone.ImportedAt`，以及 store.go、store_read.go 里对 `imported_at` 列的读写。列本身保留，由数据库子任务的新迁移删除。
- 删除样本，以及 `app/zones_api_samples_integration_test.go` 里生成它们的部分：
  - `backend/internal/app/testdata/api-samples/playback-zones/requests/import.json`、`import-unchanged.json`；
  - `responses/import.json`、`responses/import-unchanged.json`；
  - `events/zone-queue-restored.json`。
- 前端已在 scan-fix-frontend 删除对应的契约表登记、`imported` 解码、`queue_restored` 事件与文案。
- 同步改 playback-zone-contracts.md 等规范里的 import 命令、imported 字段和 queue_restored 事件说明。

### 死代码

删除前确认没有调用方：

- `devices/cast/registry.go:55` NewRegistry
- `devices/mdns/query.go:160` Lookup
- `dsp/sdm/sdm.go:163` Latency
- `dsp/internal/refdata` 的 Dir
- `dspsettings/opra/embedded.go:53/58` SourceNotice、LicenseText。署名已经写在界面和 THIRD-PARTY-NOTICES.md 里，删除前确认署名不依赖这两个函数。
- `playback/sonic/patch.go:47/55`
- `zones/queue/state.go:21` PlayModes
- 测试里的 SA4006 死存储：`playback/formats_test.go:105`

## 范围

- 允许改：
  - `backend/internal/playback/`
  - `backend/internal/devices/`
  - `backend/internal/dsp/`
  - `backend/internal/dspsettings/`
  - `backend/internal/render/`，或漂移补偿所在的包
  - `backend/internal/zones/`
  - `backend/internal/subsonic/httpapi/` 里的 browse_cover、audio
  - `backend/internal/platform/imagefit/`
  - imagefit 的其他调用方，只改到接入并发上限为止
  - `backend/internal/listening/httpapi/`
  - 路由清单、管家接口工具的排除表、接口样本
  - 对应规范
- 不改：
  - `subsonic/auth`，属于身份子任务；
  - `playback/ptp/capability_linux.go`，属于部署子任务；
  - 前端。

## 验收

- [ ] 增删一个无关网卡时，PTP 引擎不清空现有对端；单次时钟检查失败不结束 HomePod 类设备的播放，连续 3 次才判定。
- [ ] 图片解码有进程级并发上限，所有调用方都接入；峰值内存核算写进报告。
- [ ] 单台重建 NTP 时不持有 Sender.mu 做阻塞操作。
- [ ] Subsonic 音频流停机时不等满 10 秒，不再误记“退出超时”。
- [ ] 卷积不再每块分配 FFT 缓冲，输出逐样本不变；漂移检查点有上界。
- [ ] 三个旧接口已删除，规范、路由清单、管家工具目录、样本同步；前端引用清单写进报告。
- [ ] 播放区的 import 命令、imported 字段、queue_restored 事件及其样本、规范已删除；代码不再读写 zones.imported_at。
- [ ] 列出的死代码已删除。
