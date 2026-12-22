# 局域网 UPnP 渲染器合同

## 设置与持久化

`app.Open` 为每个实例装配一个 `devices.Service`，由它协调各协议的注册表。迁移 `0069_upnp_devices` 采用实例设置的单行表模式。

| 表 | 内容 |
|---|---|
| `upnp_settings` | `id=1`，`enabled` 默认 false，`shared` 默认 true |
| `upnp_manual_devices` | UDN 主键、描述地址、最后登记的名称、型号和能力 |
| `upnp_device_grants` | 主键为 `(udn,user_id)`，包括自动发现设备的分配，账号外键指向 `users(id)` |

运行中开启发现或重启已开启的实例时读取手动设备，创建 UDP 套接字和发现工作协程。关闭时取消探测，关闭套接字并等待发现工作退出。初始关闭不启动设备工作协程，不发 SSDP 或访问设备。关闭及重启保留数据库里的设置、手动设备和分配。

`ROOMUSIC_LAN_URL` 可留空。配置时须为含主机与显式端口的 HTTP 来源，例如 `http://192.168.1.10:38988`。端口为 1–65535，可带单个末尾斜杠，不接受路径、用户信息、查询串或片段。读取值在 `config.Server.LANURL`。设备对象的 `LocalAddress` 保存单播搜索响应所在网卡地址，手动探测与组播公告取描述 HTTP 连接的本机地址。

## 发现与注册表

- 在有局域网 IPv4 的活动组播网卡上，启动时及每 30 秒向 `239.255.255.250:1900` 发送三次 MediaRenderer M-SEARCH，MX 为 2。另向该网卡自己的私网地址发送一次单播搜索，用于组播无法回送时的同机渲染器。
- 单播响应与 `ssdp:alive` / `ssdp:update` 带来的 LOCATION 通过出站校验后取描述，核对描述内 MediaRenderer 的 UDN 与 USN。有效公告按 `Cache-Control: max-age` 续期；到期后读取快照即为离线。同一来源的 `ssdp:byebye` 立即下线，旧探测结果不得使设备重新上线。
- 注册表以 UDN 合并行，保存名称、型号、地址、能力和在线状态。已登记的手动地址每 30 秒重新探测，探测失败撤销手动在线状态；同时被 SSDP 发现的设备仍按公告有效期判断。删除手动登记后，仍有有效公告的设备可以继续出现在发现列表。
- `Registry.List()`、`Registry.Lookup(udn)` 返回实例快照。`Service.Visible(ctx, actor)` 返回在线且对该账号可见的行。共享开启时所有成员可见，关闭时管理员可见全部，其余成员只见分配给自己的 UDN。

## 出站地址与控制

`DiscoverDescription(ctx, location, source)` 只接受主机为 UDP 来源 IPv4 字面地址的 HTTP URL。手动输入裸 IP 时向该 IP 的 UDP 1900 端口单播搜索。手动输入 HTTP 描述地址时，`ManualDescription` 可解析管理员给定的主机名。每次探测仅选用 10/8、172.16/12、192.168/16 或 169.254/16 的 IPv4，固定 TCP 目的 IP，并保留原 HTTP Host。

按 URLBase 或描述 URL 解析 SCPD 和控制地址。URLBase 及解析出的地址都必须与描述 URL 同主机，端口可以不同。HTTP 客户端直连，不使用环境代理，不跟随重定向；单请求限时 5 秒，DNS 解析限时 5 秒，描述与 SCPD 各限 256 KiB，SOAP 限 64 KiB。

| 服务 | 动作及语义 |
|---|---|
| AVTransport | SetAVTransportURI、Play（Speed=1）、Pause、Stop、GetTransportInfo、GetPositionInfo，InstanceID=0。SCPD 缺少 Pause 时调用 Stop。GetPositionInfo 返回 RelTime 时长，设备报告 NOT_IMPLEMENTED 时返回零 |
| RenderingControl | GetVolume、SetVolume 使用 Master 通道，在 0–100 与 SCPD 声明的设备范围、步长之间换算。SetVolume 能力决定音量类型 `number` 或 `fixed` |
| ConnectionManager | GetProtocolInfo 读取 Sink。可交付 FLAC 时优先 FLAC，其次 WAV，未声明可用格式时尝试 FLAC 并设 `format_declared=false`。默认上限 48000 Hz、24 位 |

设置 URI 时传入 `BuildDIDL(TrackMetadata{Title, Artist, Album, ArtURI, URI, MIMEType})` 生成的 DIDL-Lite。资源的 DLNA 标志对应连续转码流；非 ASCII 元数据以 XML 数字字符引用编码。

## 管理员接口

统一前缀 `/api/v1/admin/upnp`。读取要求管理员会话，写入还需通过实例来源校验。成功响应及错误信封见 `backend/internal/app/testdata/api-samples/upnp/`。

| 方法与路径 | 请求 | 成功响应 |
|---|---|---|
| GET /settings | 无 | 200，`{enabled,shared}` |
| PUT /settings | 至少一个布尔字段 `enabled`、`shared` | 200，完整设置 |
| GET /devices | 无 | 200，`{items:[设备行]}`，按 UDN 排序 |
| POST /devices | `{"address":"http://192.168.1.25:8080/description.xml"}` 或裸 IP | 200，手动设备行。相同 UDN 更新登记 |
| DELETE /devices/{udn} | 无 | 204，同时清除该 UDN 的分配 |
| PUT /devices/{udn}/grants | `{"user_ids":["账号 UUID"]}` | 200，`{user_ids:[...]}`。事务内全量替换、去重排序，空数组清空 |

设备行含 `udn,name,model,address,capabilities,online,manual,user_ids`。其中 `address` 为描述 URL，`capabilities` 含 `pause,volume,stream_formats,format_declared,max_sample_rate,max_bit_depth`。

## 错误与边界样例

| 情形 | 结果 |
|---|---|
| 初始设置、发现列表为空 | `{"enabled":false,"shared":true}`、`{"items":[]}` |
| 发现来源为 192.168.1.25，LOCATION 的主机也是 192.168.1.25 | 接受描述，按同主机规则检查后续地址 |
| 来源为 192.168.1.25，LOCATION 指向 192.168.1.26 | 丢弃公告，即使两端都属于私网 |
| 描述 URL 合法，SCPD、URLBase 或控制指向另一主机 | 拒绝设备；手动添加返回 400 `invalid_address` |
| 关闭状态添加设备 | 409 `upnp_disabled` |
| 非法设备地址或被拒的地址范围 | 400 `invalid_address` |
| 手动设备未响应或响应无法解析 | 422 `device_unreachable` |
| 未知设备授权或移除未登记的设备 | 404 `not_found` |
| 非法 JSON、未知字段 | 400 `invalid_json` |
| 设置缺少布尔字段、分配缺少数组或引用不存在的账号 | 400 `invalid_input` |
| 发现监听初始化失败 | 503 `discovery_unavailable` |

## 验证接点

`fakerenderer.New(Options)` 提供可挂载的 HTTP handler 与完整的 `Serve`（SSDP + HTTP）。使用合成 WAV 或 FLAC，经发现、SetAVTransportURI 和 Play 后，核对 GetPositionInfo 与 `/_fake/state` 的 URI、状态和拉流字节。`-rel-time zero` 模拟拉流正常但位置停在零。权限和迁移检查需要独立 PostgreSQL 数据；可见性断言覆盖共享开启、关闭、分配、撤销及管理员。

## 渲染器取流

托管输出调用 `zones.Service.UPnPStream(userID, sessionID, seq)` 取得 `Path` 与 `Delivered`。路径只由当前或接续渲染句柄持有，渲染器通过 `GET /upnp/streams/{token}` 免 Cookie 拉流。回复成功时为 200，使用实际音频 MIME（`audio/flac` 或 `audio/wav`），带以下响应头。

```http
Cache-Control: no-store
Accept-Ranges: none
transferMode.dlna.org: Streaming
contentFeatures.dlna.org: DLNA.ORG_OP=00;DLNA.ORG_CI=1;DLNA.ORG_FLAGS=01700000000000000000000000000000
```

- GET 忽略 Range，使用 HTTP/1.1 分块传输。HEAD 返回相同的媒体头，保留首个 GET 的取流资格。
- 同一地址再 GET 时，服务在播放区锁内记录当前播放位置，复用 `stream_lost` 的恢复流程并将令牌转至新 seq，结束旧 HTTP 连接。换曲重建、接续流被替换、释放输出或结束播放会销毁相应句柄的令牌。带会话 Cookie 的普通播放区流地址不能获取托管输出的音频。
- `Delivered` 表示该 seq 的所有音频字节已写入 HTTP 响应并读到 EOF。设备可在播放完自身缓冲后才变为 STOPPED。渲染完成后，`DurationSeconds` 给出实际输出帧数对应的流长，含剪静音和过渡效果。
- DIDL-Lite 有封面时使用 `GET/HEAD /upnp/streams/{token}/artwork`。封面绑定到签发令牌时的曲目发行封面，两种方法都保留音频取流资格。封面与音频使用相同的令牌有效期、TCP 对端校验和令牌失败配额。
- 按 TCP 对端接受 IPv4 私网、IPv4 链路本地及回环地址。缺少令牌、令牌失效、来自其他地址均返回 404。使用独立的 `identity.SourceThrottle` 按来源计数，一分钟内第 30 次失败返回 429 和 `Retry-After`，暂停该来源一分钟。日志记录路由模板。

## 托管输出与占用

- `devices.Service.Acquire` 在实例内串行检查设备上线、成员启用、有效会话及当前共享／分配。以 UDN 记录物理占用。相同成员重复激活同一设备共用输出会话，占用者显示名取自账号的 `username`。占用冲突使用统一的 409 错误信封，`error.code` 为 `device_busy`，`error.message` 包含占用者显示名，顶层携带 `request_id`。其他成员需要确认接管；接管等旧输出停止并完成 `ReleaseOutput` 后才认领新播放区。
- 关闭发现时先停止全部托管输出。关闭共享、变更分配、删除手动设备时重新核对占用者权限。成员停用或失去最后一条有效会话时，`WithSessionRevoked` 释放该成员的所有占用。队列转移后释放仍处于暂停且队列为空的原设备。
- 每个占用者通过进程内的 `ClaimOutput`、`SubscribeOutput` 接收所属设备的音量和播放区事件。流地址优先取 `ROOMUSIC_LAN_URL`，否则取发现设备时的本机 IPv4 和实际 HTTP 监听端口。推送新流前查询播放状态，在播放中先 Stop，再设置 URI 和 DIDL、Play。协议选取音频、位深、采样率的规则见上文。新登记的成员设备沿用探测到的 Master 音量。可调设备未提供有效读数时登记 0.5 供显示，首次由成员设置音量或静音后才向设备发送 SetVolume。成员的设备行持久保存该状态，重新认领或重启后继续生效。后续使用成员保存的音量，从 0–1 映射至 0–100，静音取 0。
- 播放中每秒读取 TransportInfo 与 PositionInfo，其余状态每五秒读取 TransportInfo。RelTime 可用时采用设备位置，停滞或回跳后，从既有播放头改按墙钟累计，暂停时冻结。通过 `ReportOutput` 回报状态与流内位置。连续三次控制或轮询没有得到有效回复时设备下线、释放输出并暂停播放区；设备明确拒绝不计入，见[设备拒绝一条命令](#设备拒绝一条命令)。
- 设备端暂停、继续、提前停止分别产生播放区 pause、play、pause 命令，事件带 `source:"device"`。缺少 Pause 动作时用 Stop，继续时从暂停位置重新推送。正常暂停保留托管流，设备端长时间暂停后仍可通过原 URI 恢复。设备端跳转与上下首未映射。
- 播放头到达已交付流的末尾且设备停止时，有接续流就推送其 URI 和 DIDL，再以 playing 回报晋升为当前流；队列放完则回报 ended。设备重连复用 URI 时只更新 seq 和流内时间起点。

### 设备拒绝一条命令

UPnP、Sonos、Cast、AirPlay 用同一条规则：设备收到请求后明确回复不执行，只影响这一条命令；断线、超时、回复不成形才算通信失败。

| 被拒的命令 | 处理 |
| --- | --- |
| 调音量、发送曲目信息 | 继续播放。被拒的音量也记成已发送，同一个值不再重试 |
| 暂停 | UPnP、Sonos、Cast 改用停止，继续时重新推流 |
| 停止 | 当作已经停下。暂停时轮询读到仍在播放会改回来；清空播放后不再轮询，由设备放完缓冲 |
| 推流、起播（含恢复播放） | 报 `stream_lost`，由播放区按续流次数重试，连续 3 次失败后显示暂时无法播放 |

- 判断拒绝的函数各协议一个：UPnP、Sonos 用 `upnp.Rejected`，Cast 用 `castv2.Rejected`，AirPlay 在 `airplay` 包内判断，音量经 `airplay.VolumeRejected` 记一条警告后照常继续。AirPlay 的 454（会话丢失）和 401（配对失效）仍按中断处理。
- 推流被拒时先记下这条流的 `seq` 再报 `stream_lost`：回报按 `seq` 匹配，不先记会被当成旧流的回报丢掉。通信失败时不能记，否则下一轮不会重新推流。
- 推流被拒后隔 1 秒再推，避免设备一时没准备好就把重试次数用完。恢复播放（`Play`）被拒时立即重新推流。
- 换曲时被拒的是下一条流（Cast 另含加载后报错）：会话退回播完的当前流，等播放区换来新的下一条流再推，不重放当前流。
- AirPlay 有两处例外：曲目信息被拒不记日志，因为每首都发，不支持的接收端会一直拒；建立会话、`FLUSH` 被拒仍按中断处理。
- 被拒的命令记一条 `devices.output.rejected` 警告，带 `module`（`upnp`、`sonos`、`cast`、`airplay`）、`action` 和设备键。Sonos 每 5 秒读回一次音量，读回被拒只跳过、不记日志。

## Google Cast

与 UPnP 共用设置、可见性、分配、占用与托管输出规则，以下只列不同之处。

- 设置：`upnp_settings` 增加 `upnp_enabled`、`cast_enabled`（默认 true），都只在 `enabled` 为 true 时起作用；关闭某个协议时停止该协议的发现并释放其托管输出。
  `GET/PUT /api/v1/admin/upnp/settings` 返回 `{enabled, shared, upnp_enabled, cast_enabled}`。迁移 `0075_cast_devices`：手动设备表加 `kind`，新表 `cast_device_formats(udn, codec, max_sample_rate)`。
- 设备键 `cast:<TXT id>`，与 UDN 共用分配表。设备行有 `kind`（`upnp`/`cast`）与 `format`（Cast 为 `{codec, max_sample_rate}`，UPnP 为 `null`）。
- 发现：`internal/devices/mdns` 每 30 秒在局域网 IPv4 网卡上查询 `_googlecast._tcp`（PTR→SRV/TXT/A，按记录 TTL 过期），不绑定特权端口；地址只接受局域网 IPv4（`internal/devices/lan` 与 UPnP 共用）。手动添加 `POST …/devices {"kind":"cast","address":"IP[:端口]"}`，默认端口 8009，注册表每 30 秒重探。
- 协议：`internal/devices/cast/castv2` 自写最小 CASTV2（TLS 8009、长度前缀的 CastMessage，connection/heartbeat/receiver/media 命名空间），启动默认媒体接收端 `CC1AD845`；每 5 秒心跳与 `GET_STATUS`，连续无响应视为离线并释放。
  接收端应用或会话被换掉视为被其他发送端接管，释放输出并暂停播放区（`source:"device"`）。`controlType=fixed` 按固定音量处理。
- 取流：沿用托管输出的令牌拉流与封面路径；每首一个流（渲染 `SingleTrack`），收到 `IDLE/FINISHED` 且有接续流时 LOAD 下一首，曲间不保证无缝。
- 格式：`PUT /api/v1/admin/upnp/devices/{udn}/format {codec, max_sample_rate}`，`codec` 为 `mp3`（默认，libmp3lame CBR 320 kb/s）、`aac`、`flac`；采样率上限 44100 或 48000（默认），FLAC 另可 96000；其他组合或非 Cast 设备 `400 invalid_input`。设置按物理设备保存，对所有可用成员生效，下一首起生效。
- 开发与测试：`cmd/roomusic-fake-cast` 假接收端（自签 TLS、mDNS 公告、CASTV2 子集、拉流计字节、`/_fake/state`）。

## AirPlay

应用在 UDP 319/320 上运行精确时钟。设备发现、对时原因码、兼容会话与真实接收端演练见 [AirPlay 设备合同](./airplay-device-contracts.md)。

### AirPlay 编组

同步、格式、成员状态与同步验收阈值见 [AirPlay 编组](./airplay-device-contracts.md#airplay-编组)。

## Sonos

与 UPnP 共用设置、可见性、分配、占用与托管输出规则，以下只列不同之处。依据与出处见任务调研笔记（`.trellis/tasks/archive/2026-12/12-08-sonos-groups/research/sonos-notes.md`），设计见同目录 `design.md`。

- 识别：SSDP 同时搜索 ZonePlayer 与 MediaRenderer，按根 UDN 归并；根描述 `manufacturer` 为 Sonos、UDN 为 `uuid:RINCON_…`。读 DeviceProperties 的 household、`/status/zp` 的 SWGen（S1/S2）、`GetZoneGroupState` 的整户拓扑。立体声从箱（`Invisible`）、家庭影院卫星、Bridge 不出现在列表、候选和音量里。
- 一台一行：物理键 `sonos:<RINCON UUID>`，种类 `sonos`。与 AirPlay 公告在两种证据下自动关联并持久化（迁移 `0170_sonos_devices` 的别名表）：RINCON 中的 MAC 与 `deviceid` 完全相同；或两端同时在线、同一 IPv4、AirPlay 公告是 Sonos 型号且双方唯一。其他情况各自独立显示，不提供手动关联。
- 合并已有数据：首次关联时，每个账号在原 UPnP 区与原 AirPlay 区中按 `last_played_at DESC NULLS LAST, position_saved_at DESC, device_id` 保留一个并原位改键，另一个归档（不参与枚举、恢复、清理）；组主、成员、点唱机引用改指保留者，去重、去自环，冲突按容量和角色互斥规则保留；授权取并集。任一原行被占用时延后合并。0170 down 按别名表还原。
- 能力：`group_protocols` 为 `["sonos","airplay"]`（关联到 AirPlay 2 端点）或 `["sonos"]`。原生 FLAC 双声道，44.1/48 kHz（按音源族），S2 为 24 位，S1 与代际不明为 16 位。管理行带 `capabilities.sonos.generation`；`format` 是关联 AirPlay 端点的 ALAC 设置（写到原 `airplay:` 键），配对同样转到该端点。
- 原生播放：只推给协调者。起播前若所选房间在别的组里，成员先 `BecomeCoordinatorOfStandaloneGroup`，带其他房间的协调者先 `DelegateGroupCoordinationTo` 给同组在线可见房间（`RejoinGroup=0`），回读拓扑确认后再起播，不影响其他房间的播放。每曲渲染为有限 FLAC 临时文件后签发 `GET/HEAD /sonos/streams/{token}/audio.flac`：真实 `Content-Length`、`Accept-Ranges: bytes`、206/416，重复 GET 不触发 `stream_lost`；令牌、来源检查与失败配额同 UPnP。渲染或写盘失败归到对应句柄（当前曲走渲染失败，后继按队列处理），不计入设备离线。
- 跨曲：当前曲 `SetAVTransportURI`，后继就绪后 `SetNextAVTransportURI`，设备 `TrackURI` 变为仍有效的后继时晋升；后继被替换时先清除设备上的旧 Next。只有 UPnP 401（动作不支持）才在本次输出改用“STOPPED 后推下一首”，其他错误只影响该曲。不使用、不修改用户的 Sonos 队列。原生路径不做淡入淡出过渡。
- 原生编组：成员 `SetAVTransportURI(x-rincon:<协调者>)` 加入，回读拓扑后 `joining → active`；加入带其他房间的外部协调者前先委派。移出发 `BecomeCoordinatorOfStandaloneGroup` 并回读，重启后未认领主输出时同样执行。成员带“待首次原生加入”与“已确认原生归属”两种状态：前者在拓扑里独立时去加入，后者被外部移走才删除关系。
- 外部改组：原生输出活跃期间每 5 秒 `GetZoneGroupState` 对账，位置轮询看到 `x-rincon:` 指向别的协调者时走同一入口：成员被移走或独立 → 删除关系、释放租约、个人区暂停；组被解散 → `group=null`；主设备被并入别组或媒体被替换 → 停止本地控制、保存位置并暂停、清除本地组关系；成员缺席 → `offline` 保留关系。重启时先读拓扑再恢复，不夺回已转给别组的房间。
- 音量：组音量按 §11 最大值等比例，逐房间 `RenderingControl.SetVolume`；外部音量变化读回设备行，写回前核对用户在此期间是否已写入新目标。
- 混编：与非 Sonos AirPlay 设备同组时，Sonos 用关联 AirPlay 端点，完全走 AirPlay 编组路径（含 `sync_delay_ms`）。
- 测试：`fakerenderer` 的 Sonos 模式（`roomusic-fake-renderer -sonos`，`-sonos-no-set-next` 模拟 401）提供多房间共享家庭、立体声对、独立 S1 家庭、真实 HTTP 取流计帧和 `PUT /_fake/group` 外部改组；`backend/internal/app/sonos_*_integration_test.go` 覆盖合并、迁移往返、原生播放与编组、外部改组和混编切换。

## SlimProto

与本合同共用设置、可见性、分配、占用与托管输出规则，其余见 [SlimProto 播放器合同](./slimproto-device-contracts.md)。

## 网卡变化、对时样本与锁（2026-11-25 审查修复）

来源：任务 `11-25-lan-protocol-audit`（审查记录 `research/audit.md`，修复项 F1–F9）。

### 网卡与接收

- mDNS（`devices/mdns`）、SSDP（`upnp/discovery.go`、`ssdp.go`）与 PTP（`ptp/network.go`）每 30 秒重新枚举局域网网卡，按接口索引与本机地址做差集：新网卡开套接字，消失或换地址的网卡关旧套接字再开新的。枚举入口是包级函数变量 `listLinks`，测试据此注入网卡集合。
- PTP 的 319/320 套接字不随网卡重开：`wire.relink` 只对新网卡加入组播、对消失或换地址的网卡退出组播，未变网卡保留端口号；引擎只丢掉所在网卡已变的对端，其余对端与跟随状态不动，也不发布空的对端表（2026-12-20，宿主机 Docker 网桥增删、VPN 起停不再中断必须 PTP 的设备）。接收协程只上报网卡索引，网卡表只在引擎循环里读写。网卡全部消失时引擎才退出，按 `network_unavailable` 每 3 秒重开。
- 启动时没有局域网网卡不算失败：`Start` 返回成功，不发包，写一次 Info（`mdns.interfaces.waiting`），网卡出现后的下一轮开始工作。
- 接收循环遇到非超时错误时写 Warn（`mdns.receive.failed` 等），下一轮重开该网卡的套接字，不再永久停收。
- 发现日志使用装配时注入的应用 logger（`mdns.Start(ctx, service, logger, receive)`、`upnp.NewRegistryWithLogger`、`cast.NewRegistryWithLogger`、`airplay.NewRegistryWithLogger`），这样日志进入 stdout 与诊断日志环。不要在包里另建 `slog.New(…os.Stderr…)`。

### mDNS 定向查询

`LookupMatch` 用 RFC 6762 §6.7 的传统单播查询：从临时端口发出，带随机非零事务号，只接受同一套接字上事务号相同的应答；按目标所在网段的最长前缀选网卡。本机目标另发一份组播，让共享 5353 的同机服务也能应答。不再有全进程串行的查询槽位。

### PTP 跟随端的样本选择

`ptp/follower.go` 在最近 8 次 Delay 交换里取往返最短的样本作偏移。往返比窗口最小值大 2 ms 以上的样本丢弃，不重置。偏移连续 4 次同向偏离超过 5 ms 才认定主钟跳变，从当前交换重新累计。一次单向排队延迟不会让时钟显示失锁。

### 托管输出的锁

`devices.Service.mu` 内不等待旧输出的网络收尾：

| 路径 | 做法 |
| --- | --- |
| `Acquire` 接管，或旧输出正在收尾 | 锁内取消旧输出并登记 `handovers[udn]`，解锁等 `done`，再加锁从头核对协议周期、会话、可见性与占用。交接期间别人认领同一设备得 `device_busy`，占用者显示为交接目标 |
| 设置变更、移除、改授权、会话撤销、`ReleaseIdle` | `cancelOutputs` 锁内取消，`waitOutputsLocked` 解锁等待后重新加锁 |
| 协议启停 | 另有 `protocolMu` 串行 `Restore`、`UpdateSettings`、`Close`；停止时先把 `protocol.ctx` 置空，等待期间该协议的 `Acquire` 返回 `not_found` |

错误做法与正确做法：

```go
// 错误：持有全局锁等待设备收尾，所有成员的快照与命令被卡住
s.mu.Lock(); old.cancel(); <-old.done; s.mu.Unlock()
// 正确：锁内取消并登记，锁外等待，回来重新核对
m.handovers[udn] = occupant; old.cancel(); s.mu.Unlock(); <-old.done; s.mu.Lock(); delete(m.handovers, udn)
```

托管输出的订阅被 hub 关闭（不是本输出主动取消）时，UPnP、Cast、AirPlay 输出写 Warn（`devices.output.resubscribing`），按同一会话重新 `SubscribeOutput`。判定用 `msg, ok := <-sub.Events` 的 `!ok` 或 `sub.Done`，不要在读到事件后再嵌套判断 `Done`：hub 先关事件通道再关 `done`，嵌套判断会读到零值消息。

### AirPlay 心跳与 RTSP 超时

- 心跳单次期限 2 秒，连续 3 次失败才结束会话，成功即清零。PTP 会话每次心跳先读对端时钟，同样连续 3 次读不到可用时钟才判定失去时钟（`heartbeatTolerance`），中间各次照常发 RTSP 心跳，沿用上次的主钟与偏移。
- RTSP 客户端在“请求已完整写出、且没有从连接收到任何回应字节”的超时后保留连接，把该 CSeq 记为过期（最多 4 个，超过就关闭连接）；之后先丢弃过期 CSeq 的完整回应，再读本次回应。字节计数在加密分帧层之下。部分写入、读到一半的超时、帧错误仍然关闭连接。
- 播放中 PTP 降级到 NTP 时写 Warn：发送端 `airplay.sender.fallback`，输出层 `airplay.output.fallback`。

### 必需测试（已有）

| 测试 | 断言 |
| --- | --- |
| `ptp/clock_test.go` 的单向 +20 ms 用例与连续偏离用例 | 仍可用、偏移变化小于 1 ms；连续 4 次同向偏离才重置 |
| `mdns`、`upnp` 的 `discovery_network_test.go`、`query_udp_test.go` | 零网卡时不发包、网卡出现后开始工作、换地址替换套接字、读失败后重开；定向查询源端口不是 5353、错误事务号被丢弃 |
| `app` 的 `TestPostgreSQLUPnPTakeoverDoesNotBlockOtherMember`、`TestPostgreSQLUPnPReactivatesSameMemberDuringRevocation` | 慢设备收尾时第三个账号的快照 1 秒内返回；收尾期间同一成员重新激活最终成功 |
| `upnp` 的 `TestPostgreSQLUPnPResubscribesAfterHubOverflow` | 订阅溢出被关闭后重新订阅并继续收事件 |
| `airplay` 的 `TestAirPlayHeartbeatConsecutiveFailures`、`TestAirPlayHeartbeatRecoversAfterTimeout`，`rtsp` 的 `TestAirPlayRTSPIgnoresLateResponse`、`TestAirPlayRTSPPartialResponseTimeoutClosesConnection` | 两次失败会话仍在、第三次结束；超时后下一次心跳在同一连接上成功；迟到回应被丢弃；读到一半超时仍关闭 |
| `upnp` 的 `TestAirPlayOutputWarnsOnLivePTPFallback` | 降级时两条 Warn 都写出 |

### 未做

Cast 与 AirPlay 输出在设备换地址后不重连，仍是断开并暂停播放区，由用户重新选择（设计 F10）。
