# AirPlay 与 Sonos 多端同步编组

## Goal

现在只有 SlimProto（Squeezelite）设备能编组同步播放。增加 AirPlay 编组和 Sonos 原生编组，让 HomePod、AirPlay 音箱、Sonos 用户也能多房间同步播放，补上与 Roon 在多端同步上的主要差距（README 对比表“多端同步播放”一行）。原则是体验优先，工作量其次（用户要求，2026-12-08）。

## 拆分

| 子任务 | 内容 | 顺序 |
| --- | --- | --- |
| `12-08-airplay-groups` | 编组改为按协议分派；AirPlay 多台同步（新老设备都能入组） | 先做 |
| `12-08-sonos-groups` | 每台 Sonos 合并成一行；Sonos 之间原生编组，与非 Sonos 设备同组时自动走 AirPlay | AirPlay 编组合入 main 后做，实施前补全调研 |

## 跨子任务要求

- 只在同一协议内编组；接口沿用 `.trellis/spec/backend/playback-zone-lan-contracts.md` §11，错误码不变，`group_unsupported` 的含义扩为“协议不同或不支持编组”。
- 设备行用 `capabilities.group_protocols: string[]` 描述可用的编组协议，前端只据此判断候选（Sonos 合并行可同时有 `sonos` 与 `airplay`）。
- SlimProto 编组行为与测试结果不变。

## Acceptance Criteria

- [ ] 两个子任务各自验收通过。
- [ ] 前端编组入口对 SlimProto、AirPlay、Sonos 一致可用，协议不相交的设备不出现在“加入”候选里。
- [ ] README 对比表“多端同步播放”一行更新。

## 不做

- 跨协议混编（如 Squeezelite 与 AirPlay 同组），Roon 也不支持。
- Google Cast 编组、UPnP 通用编组（UPnP 没有同步机制）。
- Snapcast、RAAT 等新协议。

## 规划决定记录

- 路线：人工选择（qlqq）。2026-12-08 决定：AirPlay 与 Sonos 一起规划、先 AirPlay；AirPlay 新老设备都能入组；Sonos 合并成一行；验收和老数据按“体验优先”由主代理推荐（模拟端 + 合入前真机试听；合并时保留队列、设置与分配，Sonos 同时保留 AirPlay 通道）。
- 2026-12-08 qlqq 批准规划摘要，启动 `12-08-airplay-groups`。
- 2026-12-08 qlqq：Sonos 编组这次一起做，不做真机试听；之后的决定由主代理按“使用体验、方便、完整、界面优美”自行拍板，界面可用 frontend-design 设计；全部完成后提交并收尾。
