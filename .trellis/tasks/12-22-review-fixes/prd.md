# 修审查查出的缺陷

## 目标

修掉审查报告第二节的 1–11。每一处都补一条改之前会失败的用例。

## 要求

编号沿用报告。前端路径省略 `frontend/src/features/`，后端省略 `backend/internal/`。

### R1 操作记录页能打开

含艺人图片、艺人简介、艺人对应三类记录（以及它们的撤销记录）的页面现在整页加载失败。

- 三类记录有类型名、变更说明和撤销确认的标题，中英文都有。
- 撤销记录的说明按“恢复”或“去掉”写，与已有类型的写法一致。
- 遇到前端不认识的操作类型或变更种类时，只有那一条显示“无法显示详情”，其余照常。
- 顺带补上 `model_correction_withdrawal` 撤销时缺的名称。
- 实施时查到的同类问题，一并修：
  - “确认不匹配外部信息”针对整张发行或未匹配发行时，来源与快照编号是空文字，前端按必填解析，同样让整页失败。
  - 艺人合并、改名、别名、忽略提示与“确认不匹配”的撤销记录带的是原操作内容，说明却没有反过来写；自动值作废的撤销记录写成了“作废”。
- 位置：`governance/api/decoders.ts:412`、`:700`、`:724`、`:779`；`governance/change-summary.ts:54`、`:228`、`:396`、`:403`；`governance/components/revert-operation-dialog.tsx:46`；后端类型常量 `operations/operations.go:56-58`。

### R2 设备拒绝一条命令不再打断播放

UPnP、Sonos、Cast、AirPlay 用同一条规则：

| 被拒的命令 | 处理 |
|---|---|
| 调音量、发送曲目信息 | 记日志，继续播放；同一个值不反复重试 |
| 暂停 | 改用停止，继续时重新推流 |
| 停止 | 当作已经停下 |
| 推流、起播 | 报“流中断”，由播放区按现有规则重试；推流被拒后隔 1 秒再推；连续失败 3 次后界面提示暂时无法播放 |
| 换曲时推下一首 | 同上，并停在播完的那首上等新的下一首，不重放播完的 |
| 连接断开、超时、无有效回复 | 才算掉线，次数规则不变 |

- 位置：`devices/upnp/output_playback.go:130`、`:240`、`:318`；`devices/output_sonos.go:503`；`devices/cast/output.go:240-330`；`devices/output_airplay.go:623`、`:651`。

### R3 第二个标签页关掉后，第一个还能出声

只影响浏览器不提供标签页锁的访问方式（`http://` 加局域网地址）。

- 被取代的标签页保持控制端身份，不和正在出声的标签页抢。
- 本机设备离线、页面可见持续 5 秒时自动接回，与有锁时的规则相同。
- 设备离线时用户在这个标签页点播放，立即接回并执行这次播放，不出现“那台设备已离线”。
- 位置：`player/zones/controller.ts:349`、`:399`、`:862`；`player/zones/output-lock.ts`。

### R4 播放队列首次读取失败后能恢复

手里没有队列时，下一次状态变化或重连的快照要触发重读；正在读取时不重复发请求。位置：`player/zones/zone-store.ts:221`、`:249`。

### R5 取消上传失败后不再卡住

- 服务端确认后才标成“已取消”。
- 请求失败时提示“无法取消”，这个文件夹继续上传。
- 有文件失败的文件夹可以重试，也可以取消；取消的结果没收到时能再取消一次。
- 位置：`library/upload-queue.ts:329`。

### R6 重试上传保持两个并发

一次点击重试整组失败文件；任何时候正在发送的文件不超过 2 个。位置：`library/upload-queue.ts:195`、`:322`；`library/components/upload-tab.tsx:113`。

### R7 上一位用户的上传结果不进入下一位的界面

会话结束后，迟到的查询结果与错误都丢弃。位置：`library/upload-queue.ts` 的 `maybeFinish`。

### R8 后台整理会话因单项用量结束时正常显示

- 显示“已达到单项用量上限”，不再反复重连。
- 前端不认识的结束原因按普通结束处理。
- 位置：`steward/api/decoders.ts:500`、`steward/components/run-ended.tsx`；后端 `steward/runtime/run_types.go:166`。

### R9 所有日志都进“系统日志”

进程的默认日志器设成应用日志器。位置：`backend/cmd/roomusic/main.go:65`。

### R10 键盘拖进度时失去焦点就提交

位置：`player/components/player-controls.tsx` 的 `SeekControl`。

### R11 一张网卡监听失败不影响其他网卡

- 单张网卡失败记一次日志，其余照常；恢复后自动重新监听。
- 一张都没绑上，或广播地址绑不上时才返回错误，端口占用的状态照旧。
- 位置：`devices/slimproto/discovery.go:80`、`devices/slimproto/registry.go:152`、`:169`。

### R12 同一来源同时核对的密码数有上限

用户决定：加上限，同一来源同时最多核对 30 个，多的排队。

现在同一来源换着用户名同时登录，密码核对的并发没有上限（`identity/throttle.go` 的 `tryBegin` 不把核对中的请求计入来源）。

### R13 去掉采样率策略 `dsd`

用户决定：删掉，已存的改成“不转换”。

管家能设成 `dsd`，播放按“不转换”处理，网页没有这个选项。位置：`zones/settings_sample_rate.go:30`、`zones/stewardtools/settings.go:76`、`dsp/src/choose.go:62`、`playback/render/negotiate.go:257`。

## 验收

- [x] R1–R13 各有至少一条用例，在改动前失败、改动后通过。
- [x] 操作记录的三种类型录进 API 样本，前端契约测试通过。
- [x] UPnP、Sonos、Cast、AirPlay 各有一条“调音量被拒后仍然推流”的用例；UPnP、Cast 另有“推流被拒后报流中断”的用例。
- [x] 改动包的单测、`go build ./...`、依赖方向测试、前端 lint、typecheck 通过。
- [x] 播放区规范与设备规范写清 R2、R3 的规则。
- [ ] 换曲时下一首被拒：UPnP、Sonos、Cast 各有用例确认不再推播完的那首，设备恢复后接着播下一首。

## 不做

报告第二节第 12 条（持锁查库）与“影响很小”的四条。
