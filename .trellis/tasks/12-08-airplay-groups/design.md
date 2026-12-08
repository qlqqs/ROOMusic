# AirPlay 多台同步编组：技术设计

## 1. 核心思路

AirPlay 接收端按发送端给的锚点（PTP 主钟时刻或 NTP 时刻对应的 RTP 时间戳）自己对齐出声。单台推流里，`Sender.transmit`（`backend/internal/devices/airplay/sender.go:146`）按本机时刻 `s.next` 发包，`rtp.Transport` 再把这个时刻映射到 PTP 主钟（`SetPTPClock`）或 NTP（自带的 timing 应答以本机时钟为准）。所以 PTP 和 NTP 两类设备的时间都源自同一个本机时刻。

所以同组同步只需要三件事：
1. 所有成员用**同一条发包时间线**（同一个起点，按帧推进）；
2. 所有成员用**同一个延迟**（`Transport.SetLatency`）；
3. 喂**同一段 PCM**。

接收端各自完成对齐和漂移处理，服务端不需要 SlimProto 那套漂移补偿和拉伸（`slimproto-device-contracts.md` §8）。PTP 设备（AirPlay 2）和 NTP 设备（AirPlay 1、原生会话回退 NTP 的设备）可以同组（用户决定：新老设备都能入组）。

## 2. 编组模型按协议分派（zones / devices）

- `zones.checkGroupChange`（`backend/internal/zones/groups.go:52`）：把写死的 `slimproto` 判断改为 `groupProtocol(kind)`，主设备与成员的协议必须相同，`ok=false` 或不同时返回 `ErrGroupUnsupported`。本任务支持 `slimproto`、`airplay`。
- 设备行 `capabilities.group_protocols: string[]`：SlimProto 为 `["slimproto"]`，AirPlay 为 `["airplay"]`，其他为 `[]`。用数组是为 Sonos 子任务预留：合并后的 Sonos 行为 `["sonos","airplay"]`。前端 `device-picker.tsx:149` 的 `canGroup` 改为“候选设备的协议与组内现有设备的协议有交集”，不再判断 `kind`。
- `devices.Service.AcquireMember`（`backend/internal/devices/group.go:13`）与 `outputManager.leader`：放开 `airplay`，成员占用仍走 `owners`、接管规则不变。
- `renderHandle.groupIDs`（`render_events.go:133`）照常记录成员；`ManagedGroupStream` 仍只给 `slimproto`。AirPlay 组不使用 FLAC 分发器，主输出经 `OpenAirPlayPCM` 读一路 PCM，在进程内分发。
- 组音量、单台音量、成员区 `device_grouped` 守卫、持久化（`playback_group_members`）、重启恢复、上限 8 台：沿用现有 zones 逻辑，不分协议。
- `sync_delay_ms`：放开给 `airplay` 行，含义一致（正值让这台晚出声），实现为该成员发包时刻整体偏移。用于不同音箱自身处理延迟不同的情况。

## 3. AirPlay 组输出（devices）

新增 `airplayGroup`（`backend/internal/devices/airplay_group.go`），由主设备的 `airplayOutput` 持有，单台播放时不创建，行为不变。

```text
OpenAirPlayPCM ──► airplayOutput.source（按 RTP 包读块）
                      │
                      ▼
                 airplayGroup.pacer（共享时间线 next，按帧推进）
                 ├─► member[leader]  ─► Sender.SendAt(pcm, at)
                 ├─► member[A]       ─► Sender.SendAt(pcm, at + delayA)
                 └─► member[B]       ─► Sender.SendAt(pcm, at + delayB)
```

- **时间线与定速**：现在由每个 `Sender` 在 `transmit` 里自己睡眠定速。拆出 `Sender.SendAt(pcm []byte, at time.Time, content int) error`，只负责定锚和发包，不睡眠；单台路径继续用 `WritePCM`（内部仍做定速，再调用 `SendAt`），保持原行为。组路径由 `pacer` 统一睡眠，每个包算出 `at` 后投给各成员。
- **成员隔离**：每个成员一个 goroutine 和有界队列（约 1 秒的包）。队列满或 `SendAt` 出错时只把该成员标为 `dropped`（`ReportGroupMember`），其余成员和主设备继续。主设备的 `Sender` 出错时沿用现有单台的中断处理。
- **统一延迟**：组延迟 `L = max(各成员 Transport 协商出的延迟)`，打开或加入成员后对全部成员 `SetLatency(L)`。全部是原生 AirPlay 2 时保持原生的低延迟；加入延迟更大的 AirPlay 1 设备时 `L` 变大，全组在下一个包边界重新定锚（主设备与已有成员 `Flush` 后从同一位置续发），此时会有一次约等于延迟差的短暂停顿。成员离开时 `L` 不缩小，到下一次开流再重算，避免无谓的停顿。
- **格式**：全组同一 PCM 格式。全部成员都是原生 AirPlay 2 且都设为 48000/24 时用 48000/24，否则用 44100/16。格式在开流时协商（`render_events` 已按组成员取格式上限，补 AirPlay 的取值）；成员中途加入、格式不兼容时，在下一次开流接入并标 `waiting`。
- **中途加入**：新成员打开 `Sender`（含配对与 PTP 等待），就绪后从 `pacer` 的下一个包开始接收，不影响正在播放的设备。
- **暂停 / 继续 / 跳曲 / 接续流**：`pacer` 对全部成员同时 `Pause`、`Resume`、`Flush`；继续后从同一个新起点续发。接续流（跨曲无缝）沿用单台的 PCM 连续读取，组内天然一致。
- **位置回报**：以主设备的 `PlayedFrames` 为准，沿用 `heardPosition`；主设备掉线时整组暂停，与 SlimProto 一致。
- **接管**：任一成员被其他发送端接管（控制连接关闭、454）时，只把该成员移为 `dropped`；主设备被接管时沿用现有单台逻辑暂停播放区。
- **PTP 失效回退**：单台的“播放中失去 PTP 时钟，用 NTP 重建会话”沿用。在组里，该成员重建后按当前时间线和 `L` 重新接入。主设备失去 PTP 时由组层协调：网络握手不占用公共发包路径，回退前冻结实际播放头与在途 PCM，回退后从确定的源帧恢复（独立审查第 5 项）。

## 4. 测试

- 单元：`Sender.SendAt` 的锚点与单台 `WritePCM` 行为一致；`pacer` 的统一延迟、重新定锚、成员隔离（慢成员不拖住主设备）、暂停继续后各成员起点一致；`checkGroupChange` 的协议判断。用 `testing/synctest` 驱动时钟，沿用 SlimProto 组测试的做法。
- PostgreSQL 集成：编组接口对 AirPlay 行生效、协议不同返回 `409 group_unsupported`、`sync_delay_ms` 对 AirPlay 生效、重启恢复。
- 真实接收端：扩展 `scripts/test-airplay.sh`，起两到三台 shairport-sync（AirPlay 2 + nqptp，以及 classic），接按计划出声时刻计时的读取程序（参照 `scripts/slimproto/sync-clock.py`），比较每秒脉冲时刻差：
  - 两台 AirPlay 2：稳态 p95 ≤ 1 ms、峰值 ≤ 2 ms；
  - AirPlay 2 + classic：稳态 p95 ≤ 5 ms、峰值 ≤ 10 ms（NTP 对时精度较低）；
  - 中途加入、移出、杀掉一台接收端再恢复，其余接收端的脉冲不中断。
- 前端：`device-picker` 的候选判断改用 `group_protocols`，补组件测试；动到 API 样本时跑前端契约测试（`merge-run-dependency-gate` 约定）。

## 5. 兼容与回退

- 接口只加字段（`capabilities.group_protocols`），`sync_delay_ms` 出现在 AirPlay 行上。旧前端仍只对 SlimProto 显示编组入口，不出错。
- 不加迁移：`playback_group_members` 与 `playback_devices.sync_delay_ms` 本就与协议无关。
- 回退：旧版本恢复组关系时不检查协议，会把已持久化的 AirPlay 组原样载入，成员也无法单独激活。回退到不支持 AirPlay 编组的版本前，先在当前版本解除所有 AirPlay 组（移出全部成员），再降级。

## 6. 规范更新

- `playback-zone-lan-contracts.md` §11：标题与不变式改为“同协议编组”，新增 `group_protocols`，`sync_delay_ms` 适用范围。
- `upnp-device-contracts.md` AirPlay 节：新增“编组”条目（时间线、统一延迟、格式、成员隔离、测试阈值）。
