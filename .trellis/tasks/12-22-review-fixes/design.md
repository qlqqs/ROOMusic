# 设计

前端路径省略 `frontend/src/features/`，后端省略 `backend/internal/`。

## 一、后端

### R2 设备拒绝命令

“拒绝”是设备收到请求后明确回复不执行；断线、超时、回复不成形都不算。各协议已有或新增的类型：

| 协议 | 拒绝 | 通信失败 |
|---|---|---|
| UPnP、Sonos | `*upnp.ActionFault` | `*communicationError` |
| Cast | 新增 `castv2.Rejected{Type}`，由 `Event.DecodeStatus` 在类型不符时返回 | 其他错误 |
| AirPlay | `*rtsp.StatusError`，但 454 是会话丢失、401 是配对失效，仍按中断处理 | 其他错误 |

**UPnP（`upnp/output_playback.go`）**

- `apply` 调音量被拒：记一次警告，`o.volume = desired`，继续往下走。
- `push`：`GetTransportInfo` 被拒时当作没在播放；`Stop` 被拒时继续；`SetAVTransportURI`、`Play` 被拒时，先把 `o.path`、`o.seq` 设成这条流（状态 `STOPPED`），再报 `stream_lost`。`ReportOutput` 按 `o.seq` 匹配，不先设会被当成旧流的回报丢掉。
- 通信失败时不要提前设 `o.seq`，否则下一轮不会重新推流。
- `apply` 恢复播放（`Play`）被拒：报 `stream_lost`。
- `apply` 暂停被拒：改发 `Stop`，状态按 `Capabilities.Pause == false` 处理（`STOPPED`、`needsStream = true`）。`Stop` 也被拒时同样处理，之后轮询读到仍在播放会自己改回来。
- `apply` 在 `z.Stream == nil` 时 `Stop` 被拒：当作已停。
- 轮询（`output_poll.go`）不改。

- `push` 推的是下一条流时，被拒后按它的 `seq` 报 `stream_lost`，再让会话退回播完的当前流：`seq`、`path`、播放位置还原，`ended` 为真，被拒的 `seq` 记进 `invalidNextSeq`、地址记进 `retiredPaths`。播放区换来新的下一条流后走 `ended` 分支，只推它。否则下一轮会发现 `seq` 对不上，把播完的当前流重推一遍。末尾“晋升没成功”那一段的退回写法与此相同，合成一处。
- `push` 被拒后设 `o.retry = time.After(1 秒)`。到点前 `push` 直接返回、`step` 不轮询（Sonos 轮询会把设备上还没换掉的地址当成外部控制）；`run` 照 `fileReady` 加一个分支，到点后清空并 `step(false)`。不隔开的话，4 次推流挤在一瞬间，设备刚停下或刚唤醒的短暂拒绝就会让播放停掉。
- `apply` 里恢复播放（`Play`）被拒不等 1 秒，立即重新推流。

**Sonos（`output_sonos.go`）**：`syncVolume` 里 `SetVolume` 被拒记日志并把 `n.volume` 记成这个值，`GetVolume` 被拒跳过本次读回；主房间与成员一致。推流走 UPnP 的 `push`，不另写。

**Cast（`cast/output.go`）**

- `setVolume` 被拒只记日志；`control("PLAY")`、`LAUNCH`、`LOAD` 被拒时设好 `s.path`、`s.seq` 后报 `stream_lost`。
- `PAUSE` 被拒：回报暂停，改发 `STOP` 并清掉会话里的媒体，继续时重新加载。只记日志的话界面显示已暂停、设备一直出声，而且每 5 秒重发一次。清媒体与 `z.Stream == nil` 时的写法合成一处。
- 断的是还没接上的下一条流时（`LAUNCH`、`LOAD` 被拒，或加载后 `IDLE/ERROR`），报完退回播完的当前流：`seq` 与播放位置还原，状态 `FINISHED`，下一轮只加载新的下一条流。退回写在 `streamLost` 一处，`IDLE/ERROR` 也改用它。
- `LAUNCH`、`LOAD` 被拒后同样隔 1 秒再加载，写法同 UPnP 的 `retry`。

**AirPlay（`output_airplay.go`、`airplay_group_members.go`、`airplay/metadata.go`）**：音量被拒记日志并记下已试的值；曲目信息对所有拒绝状态放行，不再只列 405、415、451、501。组成员的音量走同一判断。重建会话时恢复音量与曲目信息的两处（`sender.go` 的 `restoreControls`、`clock.go` 的 `installNTP`）合成一个函数，音量被拒记日志后继续。曲目信息被拒不记日志：每首都发，不支持的接收端会一直拒。

播放区侧不改：连续 3 次续流失败后变成“暂时无法播放”的逻辑已有（`zones/render_events.go` 的 `resumeStream`）。

### R9 默认日志器

`runServer` 建好 `logger` 后立即 `slog.SetDefault(logger)`。标准库 `log` 的输出随之进同一处理器。命令行子命令不变。

### R11 SlimProto 逐网卡监听

`discovery.refresh`：

- 单张网卡 `open` 失败：记警告并继续；同一张网卡在恢复或消失之前只记一次。
- 循环结束后如果有网卡、但一个单播套接字都没有，返回第一个错误。有局域网网卡时，只绑上回环地址不算绑上。
- 广播套接字绑不上仍返回错误。没有它收不到播放器的发现请求。

`registry.serve` 与 `Start` 的错误处理不变，端口占用的状态仍由返回的错误决定。

### R12 来源的核对中名额

`sourceState` 加 `inflight` 与 `released`。来源可用名额 = `sourceLimit − 窗口内失败数 − 核对中`，用完时与账号名额一样排队，任一核对结束时唤醒。改密码（`key.password`）不计入来源。清理与淘汰不能移除仍有核对中的来源。

### R13 去掉 `dsd` 策略

- `normalizeSampleRate`、管家工具 schema 去掉 `dsd`；`src.Choose` 的 `dsd` 分支、`ErrStrategyUnavailable` 与 `negotiate.go` 的回落一起删。
- 迁移 `0194`：`playback_zones.sample_rate` 里 `strategy` 为 `dsd` 的改成 `none`，其余字段不动。`down` 不恢复原值（原值与 `none` 播放效果相同，也无从得知）。
- `player/zones/model.ts:15` 的注释同步。

## 二、前端

### R1 操作记录

`OperationChanges` 新增：

```ts
| { kind: "artist_manual_image"; from: ManualImage | null; to: ManualImage | null }
| { kind: "artist_manual_bio"; from: ManualBio | null; to: ManualBio | null }
| { kind: "artist_link"; links: Readonly<Record<string, string>>; removed_images: number; removed_bios: number }
```

- 图片、简介的撤销记录里 `from`、`to` 已对调，同一写法读起来就是恢复；对应记录撤销时 `links` 仍是原操作加的，要按“去掉”写（与 `external_link` 相同）。
- 新增解码原语 `oneOfOrOther`：不认识的取值写成 `other`。`type` 用它解码，不认识的显示“其他操作”；名称表仍由类型检查保证齐全。
- `changes` 按 `kind` 查解码器表；不认识的 `kind` 解码成 `null`，沿用现有的“无法显示修改内容”。
- 撤销记录的名称改成按 `kind` 的完整表；撤销记录带原操作内容的种类集中在一处（`undoneContentKinds`）。
- 撤销确认框的 `titles` 补三种；缺的仍退到 `rtDefault`。

### R3 没有标签页锁时的接替

`output-lock.ts` 把“设备离线且页面可见持续 5 秒”的等待抽成一个函数，排队抢锁与无锁等待共用。

控制器：

- 无锁启动时仍直接认领。
- 让出只有一条规则：设备在线但会话不是自己的（事件流的设备变化、重连后的快照），或回报得 409 `output_superseded`。停声，然后等待接替；条件满足时以 `takeover: true` 认领。以前快照说设备在别的会话上时会重新认领，把正在出声那页的声音抢回来，现在只有设备离线才重新认领。
- 等待期间用户点播放类按钮或把播放转到本机，且本机设备离线：结束等待，立即创建输出端并认领（`takeover: false`，要放什么由这条命令决定），命令排在第一次认领返回之后发。`OutputEndpoint.start` 因此返回第一次认领的 Promise。
- 创建音频元素、解锁都在点击里同步完成，不丢用户手势。
- 有锁时让出走同一出口：停声、放手、等待；锁确实被抢时 `onLost` 会改为重新排队。“被抢”以锁请求失败为准，不再要求此刻还拿着锁，所以通知晚于回报的 409 也不会漏排。锁没被抢而会话被接走（同一设备 ID 在别处打开）时不会立即抢回，两边不会来回抢。
- 卸载、换设备、会话结束时取消等待。

另一页还在出声时，本页的播放类命令照常发给播放区，声音留在另一页。

### R4 队列重读

`afterZone`：被关注的播放区没有队列且没有正在读，或手里的版本较旧时重读。

### R5–R7 上传队列

- 发送线改成“补足到 2 条”：记录在跑的条数，`start`、`retryGroup`、取消失败后恢复都调用同一个 `pump`。
- `retry(path)` 改为 `retryGroup(name)`：整组失败文件一次改回排队。界面只调一次。
- 取消文件夹：先中断这个组的发送、标记“正在取消”（内部状态，发送线跳过它），请求成功后标“已取消”；失败时去掉标记，被中断的文件改回排队，继续发送并把错误交给界面。文件失败的组同时留着“重试”和“取消”，服务端对已取消的批次再取消仍返回成功，所以结果没收到时不另外查询。
- `maybeFinish` 在每次等待（查询成功、失败、间隔）之后先看信号是否已中止。
- 同一时间只有一个 `maybeFinish` 在轮询：进入前由 `phase === "uploading"` 保证，不变。

### R8 结束原因

`reason` 用 `oneOfOrOther` 解码；`endReasons` 保留为已知清单，加 `item_limit`。显示：`item_limit` 用“已达到单项用量上限”；没有 `reason` 仍是保存失败；其他不认识的不显示说明。

### R10 进度条

`onBlur` 调 `engine.commitSeek()`；没有预览时它直接返回。

## 三、兼容

- R13 影响已经存了 `dsd` 的播放区，迁移后播放效果不变。
- 其余都不涉及旧数据或旧客户端。前后端同一镜像发布。

## 四、风险

- R2 最容易错在 `o.seq` 的时机。先设后报只用在“被拒”分支。
- R3 要避免两个标签页来回抢：只有设备离线才会认领，认领成功后设备在线，其他页继续等待。
