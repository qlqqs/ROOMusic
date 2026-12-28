# 进程内存上限、响应压缩与连接池

父任务：`.trellis/tasks/12-28-scale-200k`（目标、口径和约束见父任务 prd.md 与 agent-guide.md）。依据：`temp/scale-review-20261228/reports/runtime-bg.md` 与 backlog R2、R7、R9（X1、X5）。

## 目标

8 GB 机器上进程堆不再无约束地涨到存活数据的两倍；远程访问时几 MB 到几十 MB 的 JSON/XML 和前端脚本按 gzip 传输；突发并发时不再反复新建数据库连接。

## 现状（快照 0197dae7）

- 全仓库没有 `debug.SetMemoryLimit`，部署文件也不设 `GOMEMLIMIT`；默认 `GOGC=100` 时堆可涨到存活量两倍才回收（`backend/cmd/roomusic/main.go:69` `runServer`）。
- 处理链 `web.WithAPIBuildHeader(httpserver.Middleware(logger, mux))`（`internal/app/app.go:690`）没有压缩层；`WriteJSON`（`platform/httpserver/response.go:91-98`）、Subsonic 响应（`subsonic/protocol/response.go:121-142`）、静态文件（`platform/httpserver/frontend.go:89-116`，`http.FileServer` 出嵌入文件）都原样传输。只有 HLS 列表自己 gzip（`zones/httpapi/stream.go:122-141`）。
- 连接池 `maxOpen, maxIdle = 32, 8`（`platform/postgres/migrate.go:112-115`），并发超过 8 时归还的连接被关掉，下次重建。
- `platform/sysmem.Available` 已在 db-maintenance 子任务里加入（物理内存与 cgroup 上限取小）。

## 要求

### R1 内存软上限

- 进程启动最早处（`runServer` 开头、建数据库连接之前）：环境里已有 `GOMEMLIMIT`（任意值，含 `off`）时不做任何事，交给 Go 运行时；否则按 `sysmem.Available` 取值的一半设 `debug.SetMemoryLimit`，下限 768 MiB，且不超过可用内存；读不到内存时不设。
- 启动日志写一条，带取值和来源（`GOMEMLIMIT` 环境变量 / 自动 / 未设置）。不新增配置项，不改诊断接口。
- 部署说明（`deploy/production/README.md` 的环境变量一节、`docs/install-nas.md` 若有内存相关说明）补一句：默认按可用内存的一半设 Go 内存软上限，可用标准的 `GOMEMLIMIT` 覆盖或设为 `off`。

### R2 响应压缩

- 新增 `httpserver.Compress(next)`，包在 `Middleware` 外层。同时满足才压缩：请求 `Accept-Encoding` 含 gzip（q 不为 0）；方法不是 HEAD；请求不带 `Range`；响应状态 200；响应没有 `Content-Encoding`、`Content-Range`；`Content-Type` 在白名单（`application/json`、`application/xml`、`text/xml`、`text/html`、`text/css`、`text/javascript`、`application/javascript`、`text/plain`、`image/svg+xml`、`application/manifest+json`，忽略参数）；已知 `Content-Length` 时不小于 1 KiB，未知时攒到 1 KiB 再决定。
- 白名单类型的响应一律加 `Vary: Accept-Encoding`；压缩时去掉 `Content-Length`；强 `ETag` 改为弱 `W/"…"`。`gzip.Writer` 用 `sync.Pool`，级别 5。`Flush` 先刷 gzip 再刷下层；保留 `Unwrap` 与 `Hijack`；压缩时不透传 `ReadFrom`。
- 显式排除（即使类型命中也不压）：事件流（`text/event-stream`，播放事件、管家流式接口及其他流式输出）、音频与播放流（`/rest/stream`、`/rest/download`、`/api/v1/tracks/{id}/audio`、播放区流、Sonos、UPnP 流）、图片（`/api/v1/artworks/*`、`/rest/getCoverArt`、UPnP 封面）、备份下载。实现时用 grep 找出全部会调用 `Flush` 的处理函数，逐个确认已排除或压缩后仍按时送达。
- 静态文件：`Frontend()` 启动时把 `assets/` 下白名单类型的文件按 `gzip.BestCompression` 预压缩放进内存；请求带 gzip 时直接返回压缩后的内容，带 `Content-Encoding: gzip`、正确的 `Content-Length` 与 `Vary`，缓存头与现在相同。`index.html` 不压。
- 不加新依赖。

### R3 连接池空闲连接

- `SetMaxIdleConns(32)`（与 `maxOpen` 相同），加 `SetConnMaxIdleTime(5*time.Minute)`；启动日志字段同步。

## 主代理决定

| 编号 | 决定 | 依据 |
| --- | --- | --- |
| PR-A1 | 内存上限只用标准的 `GOMEMLIMIT` 覆盖，不新增 `ROOMUSIC_MEMORY_LIMIT`；自动取可用内存的一半 | 少一个配置项；内置库与应用同机，`shared_buffers` 已取八分之一，另有分析子进程与页缓存 |
| PR-A2 | 重读取信号量、全局语句超时不做（父任务 A16） | 排队与 503 都是行为变化；慢读取由各子任务修掉 |
| PR-A3 | `index.html` 经中间件动态压缩，不另加排除 | 实际约 9 KB，压缩后约 2.3 KB；它每次验证、带 `Vary`，压缩不影响缓存语义 |
| PR-A4 | `.env` 里的 `GOMEMLIMIT` 不经 Compose 转发，部署文件不改 | 自动取值已是默认；要手动覆盖时在 `app` 服务的 `environment` 里加一行，README 已写明 |

## 验收

- 单测：内存上限取值（有 `GOMEMLIMIT`、`off`、自动、下限、读不到）；压缩中间件（带与不带 gzip、HEAD、Range、206/304/204、白名单外类型、已有 `Content-Encoding`、小于 1 KiB、未知长度跨 1 KiB、强弱 `ETag`、`Vary`、`Flush` 后客户端能立即解出已写部分、`Hijack` 透传、排除路径）；静态文件预压缩（带 gzip 返回压缩体且解压后逐字节相同、不带 gzip 返回原文、缓存头不变、`index.html` 不压）。
- 集成：现有 `httpserver`、`app` 里与响应头、事件流相关的用例通过；新增一条事件流用例确认带 `Accept-Encoding: gzip` 时事件流不压缩且心跳按时到达。
- 规范：`core0-runtime-contracts.md`（HTTP 缓存与压缩）、`deployment-environment-contracts.md`（`GOMEMLIMIT`）、`deploy/production/README.md` 里“反向代理要对事件流关闭 gzip”一句保留并补“应用自身已压缩其余响应”。

## 不做

- 不改任何接口的内容与缓存头；不做 brotli；不改反向代理配置说明以外的部署文件。
