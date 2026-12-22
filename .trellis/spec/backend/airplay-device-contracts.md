# AirPlay 设备合同

与 UPnP、Google Cast 共用设置、可见性、分配、占用与托管输出规则，以下只列不同之处。参考实现的许可边界与逐条来源见任务调研笔记（本机归档 `.trellis/tasks/archive/2026-11/11-24-airplay-output/research/airplay-notes.md`）。

- 设置：`upnp_settings.airplay_enabled`（默认 true）。迁移 `0076_airplay_devices`（手动设备、配对凭据加密存库）、`0077_airplay_output`（音质设置、播放设备种类 `airplay`）。设备键 `airplay:<deviceid>`。
- 发现：mDNS `_airplay._tcp` 与 `_raop._tcp`，按 deviceid 合并。设备行 `capabilities.airplay`（非 AirPlay 设备为 `null`）给出公告信息、`requires_pin`、`paired`、`fairplay`、`ptp_required`、`timing_protocol`（`PTP`/`NTP`/`null`）、`timing_reason`（`port_in_use`、`permission_denied`、`clock_unavailable`、`missing_airplay_service` 等原因码或 `null`）、`unsupported` 与 `unavailable_reason`（给人看的文字或 `null`）。
- 回退端点：自动发现只收到原生公告时，手动单播探测得到的 RAOP 端点与认证信息仍并入注册表，原生 SETUP 返回 501 等可回退错误时据此改走 AirPlay 1。
- 配对：transient 配对；需要屏幕 PIN 的设备经 `POST …/devices/{udn}/pair/start`（204）与 `POST …/pair/finish {"pin"}`（204；过期 `409 pairing_expired`），长期凭据加密保存。
- 协议：原生 AirPlay 2（加密 RTSP、二进制 plist、加密 RTP/ALAC），PTP 可用时用 PTP 并以 `SETRATEANCHORTIME` 定锚；不需要 PTP 的设备可用 NTP；接收端不接受原生会话时回退 AirPlay 1（RAOP）。`User-Agent` 使用兼容版本号。
- 推流：应用从渲染会话进程内读取连续 PCM（跨曲无缝），ALAC 未压缩帧，支持重传；暂停时持续发静音，暂停超过 10 分钟断开会话，继续时重建。被其他发送端接管时暂停播放区并发出 `source:"device"` 的 pause 事件。接收端拒绝调音量或曲目信息时继续播放，规则见[设备拒绝一条命令](./upnp-device-contracts.md#设备拒绝一条命令)，编组成员相同。
- 音质：`PUT …/devices/{udn}/format {"codec":"alac","max_sample_rate","max_bit_depth"}`，44100/16（默认）或 48000/24（仅 AirPlay 2）；其他 `400 invalid_input`。
- 对时：应用内的 `ptp.Clock` 在 UDP 319/320 上运行 PTP，设备列表读本机状态，发送端按接收端 IPv4 读取对时状态。端口占用、绑定缺少权限和网络不可用分别报告 `port_in_use`、`permission_denied` 和 `network_unavailable`。必须 PTP 的型号（设备差异表，如 HomePod、Sonos Era）在时钟不可用时 `unsupported`，激活返回 `409 device_unsupported`。时钟要连续 3 次心跳读不到才算失去（见 [UPnP 设备合同](./upnp-device-contracts.md)“AirPlay 心跳与 RTSP 超时”）。支持 NTP 的设备在播放中失去时钟时自动重建为兼容会话：单台在锁内摘下旧会话，TEARDOWN 与 NTP 握手在锁外后台进行，写入、暂停、排空与转编组在重建期间放开发送端锁等待新会话，`Close` 与状态读取不被阻塞；成功后锁内换入新会话并恢复最新音量与元数据，失败则结束会话。
- 测试：`scripts/test-airplay.sh` 在独立 Docker 网络里用 shairport-sync（AirPlay 2 带 nqptp，与 classic）做真实接收端，覆盖原生 PTP、端口占用回退、播放中失去时钟与 AirPlay 1；`--group-only` 只跑编组套件（`scripts/airplay/test-group.sh`）。

## AirPlay 编组

接口、占用与持久化沿用 [播放区合同 §11](./playback-zone-lan-contracts.md#11-编组同协议多台同步)，以下是 AirPlay 特有的部分。

- 同步原理：全组共用一条包时间线（同一 RTP 时间戳对应同一呈现时刻）、同一组延迟和同一份 PCM，接收端各自对齐，服务端不做漂移补偿。AirPlay 2（PTP）与 AirPlay 1 / NTP 设备可以同组。
- 组延迟取各台协商延迟的最大值。延迟更高的成员加入时整组重新定锚：各台停发新内容，等自己已发内容（含暂停静音与补齐的尾包）按原映射播完再 FLUSH，随后全组从同一新锚继续，按各自的源位置衔接，不缺帧也不重帧；这一处的停顿约为新旧延迟之差。成员调整 `sync_delay_ms` 时每台只按净偏移重锚一次。
- AirPlay 1（RAOP）接收端会在同步包的时间上自加固定 11025 帧（shairport-sync `rtp.c` 中的 fixedLatencyOffset），RAOP 会话的同步包要先减去这一偏移，否则晚 250 ms。
- 格式：全组都是原生 AirPlay 2 时可用 48000/24，有 AirPlay 1 成员时全组 44100/16。格式变化在下一曲生效：旧会话先把已发音频播完再按新格式重开，这一处允许短暂停顿，不丢音频。
- 起播：首次起播、跳曲与继续播放最多等 3 秒，届时已就绪的设备共用首帧，未就绪的成员转为 `waiting`，之后从后续包中途加入。每台成员有约 1 秒的有界发送队列，跟不上的成员单独标为 `dropped`。
- 定速：发包迟醒但仍在缓冲余量内时沿原时间线继续；越过余量需要移时时，在同一包边界同步更新所有发送器的锚点。
- 主设备在播放中失去 PTP 由组层协调回退：旧会话播完已发内容，TEARDOWN 与 NTP 握手在后台进行，健康成员照常收包，主设备欠下的 PCM 留在组历史里，恢复后逐台跳过已播部分。
- 成员每次连上（含长暂停后重开）先完成音量初始化才算就绪；成员状态的持久化与起播解耦，不拖延共同首包。
- 验收阈值（`scripts/airplay/test-group.sh`，按包到达时间与接收端呈现时刻计算组内两两偏差）：AirPlay 2 同组 p95 ≤ 1 ms、峰值 ≤ 2 ms；新老混编 p95 ≤ 5 ms、峰值 ≤ 10 ms；另覆盖中途加入、移出、掉线恢复的内容连续性。测试管道需 1 MiB FIFO（`F_SETPIPE_SZ`）、接收端缓冲 0.2 秒，过小的管道会在接收端制造丢包和十几毫秒的跳变，与发送端无关。
