# Sonos 原生编组

父任务：`12-08-multiroom-airplay-sonos`。基于 `12-08-airplay-groups` 实施，复用其按协议分派的编组模型。技术设计见 `design.md`（概要；实施前按其中“待调研”补全）。

## Goal

每台 Sonos 在设备列表里只出现一次。Sonos 之间编组交给 Sonos 自己同步：服务器只推一路流给主音箱，其余成员加入主音箱。Sonos 和 HomePod 这类非 Sonos 的 AirPlay 设备编组时，自动改走 AirPlay。原则是体验优先，工作量其次（用户要求，2026-12-08）。

## 背景

- 现在同一台 Sonos 以 UPnP 行（UDN `uuid:RINCON_…`）和 AirPlay 行（`airplay:<deviceid>`）分别出现，设备注册表不跨协议合并。
- 原生编组用 UPnP `AVTransport.SetAVTransportURI(x-rincon:<主音箱 RINCON ID>)`，退出用 `BecomeCoordinatorOfStandaloneGroup`。这不是 Sonos 公开的接口，但 SoCo、Music Assistant 长期在用；S1 与 S2 行为有差别。
- 现有 UPnP 输出（`backend/internal/devices/upnp/output_playback.go:241`）没有任何 Sonos 专门处理。
- 原生方式的好处：不支持 AirPlay 2 的老 Sonos（Play:1、Play:3、Connect 等）也能编组；能推 FLAC；Era 系列不再依赖精确对时。

## Requirements

- R1 合并成一行：识别同一台 Sonos 的 UPnP 行与 AirPlay 行，列表里只显示一行“Sonos”设备，能力为 `group_protocols: ["sonos","airplay"]`（不支持 AirPlay 2 的型号只有 `["sonos"]`）。
- R2 合并时保留已有数据：两行各自的播放区（队列、播放设置）保留最近使用的那个；成员分配取两行的并集；已有的 AirPlay 编组记录继续有效。
- R3 单台播放走 Sonos 原生方式。
- R4 组内全是 Sonos 时走原生编组；有非 Sonos 的 AirPlay 设备时全组走 AirPlay，组里不支持 AirPlay 2 的 Sonos 标为不可加入。组成员变化导致路径切换时，允许一次短暂停顿。
- R5 用户在 Sonos 官方应用里改了分组（把成员拉走、解散）时，ROOMusic 的组状态随之更新，不与 Sonos 应用抢控制权。
- R6 组音量、单台音量、暂停、继续、跳曲、跨曲无缝、成员掉线，与其他编组一致。

## Acceptance Criteria

- [ ] 模拟端（扩展 `fakerenderer` 成 Sonos 模拟端：RINCON UDN、`x-rincon` 加入、分组拓扑事件）覆盖合并、数据保留、原生加入与退出、路径切换、外部改组。
- [ ] AirPlay 编组与 SlimProto 编组的测试照常通过。
- [ ] 前端列表每台 Sonos 只出现一行；截图随完成报告给 qlqq（qlqq 2026-12-08 授权主代理自定，不做真机试听）。

## 不做

- Sonos 云端控制接口；Sonos 立体声对与家庭影院组合的拆分与配置（按 Sonos 应用里已有的组合当作一台）。
