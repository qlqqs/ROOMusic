# 设计：提示与连接状态优化

只改前端，后端不动。

## 1. 连接状态：数据流

```
浏览器 online/offline 事件 ─┐
请求层 apiRequest/apiUpload/apiStream ─┤ report(success | network_failure)
                                     ▼
                       ConnectionMonitor（每个 AppRuntime 一个）
                         phase: online | waiting | browser_offline | unreachable | probing | recovered
                         nextProbeAt, probe() → fetch("/readyz")
                                     │
          ┌──────────────────────────┼──────────────────────────────┐
          ▼                          ▼                              ▼
 TanStack onlineManager       ConnectionPill（订阅 store）     对外 retryNow()
 （setEventListener 接到       放进 ToastViewport 的顶部槽位
  monitor 的“可达”）
```

- **ConnectionMonitor**（`frontend/src/shared/api/connection.ts`，纯逻辑，不依赖 React）。
  - 输入：`report("ok" | "network")`、浏览器 online/offline 事件、`retryNow()`。
  - 输出：可订阅的 `snapshot()` 和 `reachable()`。
  - 时钟与定时器通过参数注入，方便测试。
  - 状态机：
    - `online` 收到网络失败 → `waiting`（宽限 2 秒，这时立即探测一次）。
    - 宽限期内探测成功 → 回到 `online`，不显示。
    - 宽限期满仍失败 → `unreachable`，按 2、5、10、30 秒退避，之后每 30 秒探测一次。
    - 探测中 → `probing`，结束后回到 `unreachable` 或进入 `recovered`。
    - `recovered` 保持 2 秒后回到 `online`。
    - 浏览器 offline 事件：`waiting` 宽限 2 秒后进入 `browser_offline`，不再探测。
    - 浏览器 online 事件：立即探测一次。
    - 任何一次 `report("ok")` 都视为可达：处于断开类状态时进入 `recovered`。
- **探测**：`fetch("/readyz", { cache: "no-store" })`，只要拿到 HTTP 响应（包括 503）就算服务器可达。它不需要登录，登录页上同样有效。探测请求本身不走 `apiRequest`，避免产生循环上报。
- **请求层上报**（`shared/api/request.ts`）：沿用 `setSessionBoundary` 的写法，新增 `setConnectionReporter(reporter | null)`。
  - `fetch` 或 XHR 拿到响应时上报 `ok`。
  - 记为 `network` 失败时上报 `network`。
  - 主动取消、以及离线时没有发出的写请求都不上报。
  - `apiStream` 也上报，所以播放事件流和管家流断开时会反映到全局状态。
- **TanStack 接线**（`app/runtime.ts`）：
  - `onlineManager.setEventListener(setOnline => monitor.subscribe(() => setOnline(monitor.reachable())))`。断开期间查询暂停；恢复时 TanStack 会继续被暂停的查询，并按 `refetchOnReconnect` 重新读取过期和失败的查询。
  - `defaultOptions.mutations.networkMode = "always"`：写操作不再因为离线而暂停，离线拦截交给请求层（第 2 节）。
  - `dispose` 时把监听器还原为默认值，并取消上报器。

## 2. 离线写操作

- `ApiFailure` 的 `network` 分支加一个可选字段：`{ kind: "network"; requestId; notSent?: true }`。不新增分类，现有对 `kind` 的穷举 switch 都不用改。
- `apiRequest` 的方法不是 GET、或调用的是 `apiUpload` 时，如果发请求前 `navigator.onLine === false`，直接抛出 `ApiError({ kind: "network", requestId, notSent: true })`。
- `isOutcomeUncertain`：带 `notSent` 时返回 false。
- `describeFailure`：带 `notSent` 时，文案是“当前离线，没有提交。”。读取场景下不会出现 `notSent`。

## 3. 胶囊与弹出提示的位置

- `ToastViewport` 加一个 `top?: ReactNode` 槽位，放在提示摞的上方，属于同一个 popover 顶层，所以不会被模态对话框挡住。有槽位内容或有提示时才渲染 viewport。提示摞整体下移，位移等于胶囊高度加间距。
- `ConnectionPill`（`app/shell/connection-pill.tsx`）在路由根部和 `ToastViewport` 一起渲染，它和 `ToastViewport` 一样，在登录前也要显示。
  - 外观：高 32px 的深色胶囊（`--text-primary` 底、`--color-raised` 字，深色主题自动反过来），左侧图标（WifiOff、转圈、CircleCheck）。
  - 文字：倒计时每秒更新，放在 `aria-hidden` 的 span 里；状态变化时用单独的 `role="status"` 节点播报一次。
  - `recovered` 时改用 `--color-success` 底。
  - 用户设置了“减少动态效果”时不做过渡。

## 4. 行内提示与读取失败

- `notice.module.css`：按 `data-tone` 设置 `.icon` 颜色；错误加 `box-shadow: inset 2px 0 0 var(--color-warning)`。
- `LoadFailure`（`shared/ui/load-failure.tsx`）。
  - 参数：`{ error, onRetry, title?, context?, messages? }`。
  - 结构：居中的 grid，依次是图标（26px）、标题（默认“没有读到”，调用方可以给更具体的标题）、说明、“重试”按钮和请求 ID 按钮。
  - `onRetry` 返回 promise 时，按钮在 promise 结束前显示忙碌状态。
  - 网络失败用 CloudOff 图标，其他失败用 CircleAlert。
  - `role="alert"`。
- `QueryContent`：没有旧数据而失败时渲染 `LoadFailure`；有旧数据时保持现状。
- 直接写的读取失败：按 prd 的 D4 范围逐个替换成 `LoadFailure`。每处都要确认它是“错误占据内容位置”，再接上对应查询的 `refetch`。

## 5. 播放栏

- `EventStream` 新增依赖 `onConnection?(connected: boolean)`。
  - 收到 `snapshot` 时报 true。
  - 读流出错或流正常结束、需要重连时报 false。
  - 标签页隐藏导致的主动断开（`suspended`）、`stop()`、401 都不报 false。主动断开时报 true，让界面恢复正常。
- `PlayerController` 把这个状态记进快照，字段名 `streamConnected`，初始为 true。
- 界面用 `useDelayedFlag(!streamConnected, 2000)` 加 2 秒延迟后显示。
  - `DeviceButton`（`features/player/components/device-picker.tsx`，播放栏和全屏共用）显示 8px 的警示色圆点，悬停提示和读屏名追加一句。
  - 进度线（`player-bar.tsx` 的 `progressLine` 和 `WaveformSeek`）在 `!isLocal` 时加 `data-stale`，样式改为虚线。

## 6. 管家

- `thread.tsx` 已经拿到运行的视图，再从 run store 读出 `reconnecting`，在回答末尾、`RunEnded` 之前渲染一行（转圈图标加“连接断了，正在接回”，`role="status"`）。

## 7. 兼容与回滚

- 没有接口、数据和存储的改动。回滚时直接回退这个分支的提交即可。
- `notSent` 是可选字段，其他代码读 `ApiFailure` 时不受影响。

## 8. 权衡

- 断开期间查询暂停而不是报错。好处是不会刷出一屏读取失败，坏处是首次打开页面时如果离线，会一直显示骨架屏，靠胶囊说明原因。这和 Linear、Slack 的做法一致。
- 探测用 `/readyz` 而不是带登录的接口：任何一个 HTTP 响应就足以证明服务器可达，而且登录前后都能用。
