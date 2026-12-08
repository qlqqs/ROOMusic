# AirPlay 多台同步编组

父任务：`12-08-multiroom-airplay-sonos`。技术设计见 `design.md`，执行计划见 `implement.md`。

## Goal

一个播放区可以同时在多台 AirPlay 设备上同步播放，用法与 SlimProto 编组一致。HomePod、AirPlay 音箱与功放、支持 AirPlay 2 的 Sonos、shairport-sync 播放端都能入组。

## 背景

- 单台 AirPlay 推流已上线（任务 `11-24-airplay-output`，当时“多房间不做”）。推流按本机时刻定锚，PTP 和 NTP 两类设备的时间都源自同一本机时钟，因此同组设备只要共用时间线、延迟和 PCM 就由接收端各自对齐（详见 design §1）。
- 现在编组只允许 SlimProto（`backend/internal/zones/groups.go:52`、`backend/internal/devices/group.go:14`），前端编组入口也只对 SlimProto 显示（`frontend/src/features/player/components/device-picker.tsx:149`）。

## Requirements

- R1 编组按协议分派：主设备与成员协议相同才能编组；SlimProto 行为不变。设备行给出 `capabilities.group_protocols`，前端据此决定“加入”候选。
- R2 AirPlay 2（PTP）与 AirPlay 1 / NTP 设备都能入组，可以混在一组（用户决定，2026-12-08）。
- R3 全组同时起播、暂停、继续、跳曲、跨曲无缝；全部是 AirPlay 2 时保持低延迟，有老设备时用统一的较大延迟。
- R4 组音量、单台音量、`sync_delay_ms` 微调、成员掉线与重新入组、主设备掉线、占用与接管、重启恢复，行为与 SlimProto 编组一致。
- R5 一台成员卡住或掉线不影响其余设备。

## Acceptance Criteria

- [ ] 两台 AirPlay 2 接收端（shairport-sync + nqptp）同组播放，稳态出声时刻差 p95 ≤ 1 ms、峰值 ≤ 2 ms。
- [ ] AirPlay 2 与 classic 接收端同组，稳态 p95 ≤ 5 ms、峰值 ≤ 10 ms。
- [ ] 播放中加入、移出成员，杀掉一台接收端再恢复，其余接收端不中断；恢复的设备在下一次开流重新入组。
- [ ] 协议不同的设备加入时返回 `409 group_unsupported`，前端不把它列为候选。
- [ ] 单台 AirPlay 原有套件与 SlimProto 编组测试照常通过。
- [ ] 前端编组交互截图经 qlqq 确认。

## 不做

- 跨协议混编（如 Squeezelite 与 AirPlay 同组）；同一房间左右声道组合。
- Sonos 原生编组与 Sonos 行合并（子任务 `12-08-sonos-groups`）。
