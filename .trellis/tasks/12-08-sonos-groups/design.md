# Sonos 原生编组设计

依据见[调研笔记](research/sonos-notes.md)。原则（qlqq 2026-12-08）：使用体验、方便、完整、界面优美；不做真机试听，验收靠 Sonos 模拟端。同时遵守项目约定：只对实际输入边界和已知失败做处理，不为没有证据的场景设计兜底。

调研代理起草过一版更大的设计（管理员手动关联、可逆映射的降级、GENA 订阅、借用 Sonos 队列等），主代理按上述原则裁剪为本文。被裁掉的内容和理由见文末。

## 1. 识别与合并成一行

- **识别 Sonos**：扩展 UPnP 描述解析，读根设备的 `manufacturer`（`Sonos, Inc.`）、`modelName`/`modelNumber`、根 UDN（`uuid:RINCON_…`），以及根上 `ZoneGroupTopology`、`DeviceProperties` 的 controlURL，子 MediaRenderer 的 AVTransport、RenderingControl 照旧。SSDP 搜索同时接受 ZonePlayer 与 MediaRenderer，两者按根 UDN 归并为同一台。
- **物理键**：`sonos:<RINCON 播放器 UUID>`（去掉 `uuid:`，不含 `_MR`）。设备种类 `sonos`。
- **可见房间**：用 `GetZoneGroupState` 的拓扑判断。`Invisible="1"` 的立体声从箱、家庭影院卫星箱、Bridge 不出现在列表和候选里；一对立体声或一套家庭影院按主房间当作一台。
- **合并 AirPlay 行**：同一台 Sonos 的 AirPlay 公告满足以下任一条件即关联，关联持久化，以后 IP 变了也不重判：
  1. RINCON 中的 MAC 与 AirPlay `deviceid` 完全相同；
  2. 两边同时在线、同一 IPv4 地址，且 AirPlay 公告的型号或制造商是 Sonos。
  其他情况不合并，各自独立显示。不提供手动关联界面。
- **能力**：`group_protocols` 为 `["sonos","airplay"]`；没有关联到 AirPlay 2 端点的为 `["sonos"]`。AirPlay 配对凭据、ALAC 格式设置仍按原 `airplay:` 键读取。

## 2. 数据保留（迁移 + 首次合并）

- 迁移（编号取合入时 main 上最新编号的下一个）：`playback_devices.kind` 约束加入 `sonos`；新建别名表（`sonos` 键 ↔ 原 UPnP 键、原 AirPlay 键），记录合并来源以便降级还原；播放区增加归档标记，归档行不参与枚举、恢复和清理。
- 首次关联时，在一个事务里，对每个账号：
  - 该物理设备原有的 UPnP 区、AirPlay 区中，按 `last_played_at DESC NULLS LAST, position_saved_at DESC, device_id` 选一个保留，原位改成 `sonos` 键，队列、设置、音量、播放位置全部保留；另一个归档。
  - `playback_group_members` 与 `leader_zone_id` 中指向被归档区或设备的引用改指保留者，去重，去掉自环；点唱机等引用同样改指。
  - 授权取两个原键授权的并集，写到 `sonos` 键。
- 任一原行正被占用时先不合并，等释放后再合并；合并不打断播放。
- 降级：down 迁移按别名表把 `sonos` 行改回原 UPnP 键、恢复归档行、去掉新增表与约束。合并后新加的编组关系、授权保留在原 UPnP 键上。

## 3. 播放路径与协议选择

- 组协议 = 主设备与全部成员 `group_protocols` 的交集中优先级最高者，`sonos` 优先于 `airplay`。单台 Sonos 走 `sonos`。没有交集时 `409 group_unsupported`。两台 Sonos 的 household 不同（S1/S2 分开的系统）时不算有 `sonos` 交集。
- 成员变化导致组协议变化时（例如纯 Sonos 组加入 HomePod，或移出最后一台非 Sonos 设备），主输出从当前播放位置按新路径重开一次，允许短暂停顿。
- AirPlay 路径：Sonos 行用关联的 AirPlay 端点，完全复用 `airplayOutput`/`airplayGroup`。`sync_delay_ms` 只在 AirPlay 路径生效。

## 4. 原生路径（单台与纯 Sonos 组）

- **起播前独立**：所选房间若是 Sonos 应用里别的组的成员，先发 `BecomeCoordinatorOfStandaloneGroup` 让它独立；若是带其他房间的协调者，先 `DelegateGroupCoordinationTo` 给同组另一台在线可见房间（`RejoinGroup=0`），确认后再起播。不动其他房间正在放的音乐。
- **推流**：只推给协调者（主设备）。每个渲染句柄先渲染成有限长的 FLAC 文件（双声道，44.1/48 kHz；S1 与代际不明的型号 16 位，已确认 S2 型号 24 位），再签发地址。新接口 `GET/HEAD /sonos/streams/{token}/audio.flac`：真实 `Content-Length`、`Accept-Ranges: bytes`，支持 Range（206/416），重复 GET 不触发 `stream_lost`。令牌、对端地址校验、失败配额沿用 UPnP 取流。临时文件随句柄释放。
- **跨曲无缝**：Sonos 原生路径按单曲渲染（同 Cast，`SingleTrack`）。当前曲用 `SetAVTransportURI`，下一曲提前渲染好后用 `SetNextAVTransportURI`，由 Sonos 自己无缝衔接；设备报告的 `TrackURI` 变成下一曲时晋升接续流。`SetNextAVTransportURI` 返回 UPnP 错误（动作不支持）时，退回现有“播完 STOPPED 再推下一首”的方式。不使用也不改动用户的 Sonos 队列。淡入淡出过渡在原生路径上不生效（与 Cast 相同），界面在播放设置里说明。
- **成员**：逐台 `SetAVTransportURI(x-rincon:<协调者 UUID>)` 加入，回读拓扑确认后从 `joining` 变 `active`；移出发 `BecomeCoordinatorOfStandaloneGroup`，回到个人区暂停。成员从不取 ROOMusic 的音频。
- **外部改组**：原生输出活跃期间每 5 秒 `GetZoneGroupState`（复用现有轮询节奏），按“可见房间 → 协调者”的变化对账：
  - 成员被移到别的组或独立 → 从本组移除、释放租约、个人区暂停，不夺回；
  - 组被解散 → `group=null`，主设备继续自己的播放；
  - 主设备被并入别的组或媒体 URI 被替换 → 停止本地控制，保存位置并暂停；
  - 成员在拓扑里缺席 → 标 `offline`，保留关系，重新出现且仍可加入时恢复。
  重启时先读拓扑再恢复持久组。
- **音量**：组音量沿用 §11 的最大值等比例计算，逐房间 `RenderingControl.SetVolume`；单台音量只动该房间。读到的外部音量变化投影回设备行。
- **状态与位置**：沿用 UPnP 输出的 `GetTransportInfo`/`GetPositionInfo` 轮询与 `ReportOutput`。

## 5. 接口与前端

- 设备行 `kind: "sonos"`，`capabilities.group_protocols` 如上；`Zone.group` 增加必填的 `protocol`（`slimproto`/`airplay`/`sonos`），表示组当前实际路径。纯原生组的设备行不出现 `sync_delay_ms`。
- 管理接口（局域网设备列表）的 `sonos` 行：`udn` 为 `sonos:<RINCON>`，`kind: "sonos"`，`model` 为 Sonos 型号，`capabilities.max_sample_rate`/`max_bit_depth` 为原生 FLAC 上限（48000 与 16 或 24），`stream_formats: ["flac"]`，`format_declared: true`；`capabilities.airplay` 为关联的 AirPlay 端点信息，未关联为 `null`；新增 `capabilities.sonos: {generation: "S1"|"S2"|null}`（非 Sonos 行不带）。`format` 在有 AirPlay 端点时为该端点的 ALAC 设置（`PUT …/devices/{sonos 键}/format` 写到原 AirPlay 键），否则为 `null`。配对接口同样接受 `sonos` 键并转到 AirPlay 端点。
- 前端：`kind` 白名单与标签加 `Sonos`；编组面板显示当前同步方式（如“Sonos 同步”“AirPlay”），协议切换会造成短暂停顿时在加入前提示；原生组不显示同步微调。局域网设备管理列表每台 Sonos 一行。

## 6. 模拟端与测试

- `fakerenderer` 增加 Sonos 模式与共享的“家庭”：多房间（各自根/子描述、RINCON UUID、可选 AirPlay 公告信息）、立体声从箱、两个 household；SOAP 支持 `SetAVTransportURI`（含 `x-rincon:`）、`SetNextAVTransportURI`（可配置为不支持）、`BecomeCoordinatorOfStandaloneGroup`、`DelegateGroupCoordinationTo`、`GetZoneGroupState`、音量；协调者用真实 HTTP HEAD/GET/Range 读取音频，记录每曲请求与帧数，并按 next URI 自动换曲；测试控制接口可模拟官方应用改组。
- 测试覆盖：识别与合并（MAC 相同、同 IP、冲突不合并、立体声）、数据保留（两账号、引用改写、授权并集、迁移往返）、单台原生播放与独立化、SetNext 无缝与退回、成员加入/移出、外部改组四种情形、混编切换（Sonos 主 + HomePod 成员及反向，原生→AirPlay→原生）、音量、Range 取流。AirPlay 与 SlimProto 编组回归跑受影响的用例。

## 裁掉的内容

- 管理员手动关联/解除关联：自动规则覆盖常见情况，误判风险靠“只在强证据下合并”控制，不值得新增一个管理界面。
- 可逆映射的精细降级（合并后编辑如何拆回等）：down 迁移按别名表还原即可。
- GENA 订阅：轮询拓扑已能满足“随官方应用改组更新”，订阅需要回调服务、续订和乱序处理，复杂度高。
- 借用 Sonos 本地队列实现无缝：会往用户的 Sonos 队列里加东西，改用 `SetNextAVTransportURI`。
- 按混音边界切分过渡后的连续 PCM：原生路径不做过渡，与 Cast 一致。
