# 实现报告：scan-fix-frontend

实现者：主代理。实现提交 f0a01cf8（分支 fix/scan-frontend）。

## 1. 各需求的改法

### F1 拖动定位（`features/player/zones/controller.ts`、`components/player-controls.tsx`）

- controller 新增 `previewSeek(seconds)`、`commitSeek()` 和模块函数 `seekTarget(zone, seconds)`（按时长夹值）。
- 新状态：`seekPreview {zoneId, entryId, seconds}`、`seekTicket`。`seekOverride.revision` 改为 `number | null`，null 表示命令还在排队。
- `seek()`：清空预览，夹值，ticket 加一，override 的 revision 先置 null。`send` 新增 `prepare` 回调（`enqueueCommand` 同样新增）：真正发出前若已被更新的定位盖过就跳过，否则盖上当时的 revision。发送失败且 ticket 仍是最新时清掉 override。结果：排队中的定位只发最后一条。
- `commitSeek()`：有预览时按预览位置 seek 一次。预览期间换了条目就放弃。
- `computeProgress` 先看预览；`revision === null` 也算 pending，滑块不回跳。
- SeekControl：步长 1 秒。onPointerDown 时在 window 上监听 pointerup/pointercancel，结束时 commitSeek；onChange 在拖动中调 previewSeek，否则直接 seek。方向键每下 ±5 秒，keydown 时 previewSeek、keyup 时 commitSeek；Home、End 等原生按键立即定位。

### F2 上传竞态（`features/library/upload-queue.ts`、`upload-store.ts`、`components/upload-tab.tsx`、`app/providers.tsx`、`app/runtime.ts`）

- 新阶段 `starting`：`start()` 同步进入，建批次返回前清空、移除、拖入都不可用，开始按钮 busy。
- 代次 `generation`：`endSession()` 加一，晚到的建批次结果丢弃。
- 等结论的轮询遇到 HTTP 4xx：停止轮询，回到 selecting，`startError` 显示原因；5xx 和网络错误继续轮询。
- `endUploadSession()`：会话结束时中止全部发送、清空队列。由 providers 里会话结束的处理调用。

### F3 首屏（`app/router.tsx`、新增 `app/routes/scan-detail-page.tsx`）

- 扫描详情改为懒加载 `app/routes/scan-detail-page.tsx`，不再从 library 入口取 `ScanDetail`。
- 构建核对：基线首屏预加载 90 个资源、2,161,920 字节，含 library-*.js（133,976）和其 css（25,873）；改后 98 个资源、2,082,404 字节，不再含 library 块。

### F4 队列抽屉（`components/player-queue.tsx`、`player-queue.module.css`、`player-artwork.tsx`）

- 用 `usePlayerSelector` 只订阅 entries、currentId、status、failures、shuffle。
- `QueueRow` 用 memo，回调按条目 ID 传入且引用稳定。byId、rows、ids、indexOf、tracks、summary 用 useMemo。
- 分段渲染，每段 `QUEUE_PAGE = 100`：“接下来”滚到底时由 IntersectionObserver 自动接一段（`MoreRows` 组件）；“已播放”展开后在顶部按按钮往前接。新文案 showEarlier、showLater。
- 封面 `PlayerArtwork` 的 thumb 加 `loading="lazy"`。
- 生产代码没有 IntersectionObserver 的兜底；jsdom 没有它，超过 100 条的测试要装替身。

### F5 管家流式渲染（`features/steward/hooks/use-run.tsx`、`components/thread.tsx`、`answer.tsx` 等）

- use-run.tsx：删除 `useRunSnapshot`、`useRuns`，新增 `useRunningConversations()`（按 ID 拼成的 key 加 memo）和 `useRunDetached(id)`。`threadOf` 拆为 storedCutoffOf、storedTurnsOf、composeThread，外部签名不变。`useThread` 只订阅当前会话的 run 与 end，落库回合用 memo。
- steward-page、session-list、conversation-switcher、conversation-view 改用新 hook。
- `Answer`、`TurnView` 改为 memo。Thread 只把各回合用得到的属性交下去：progress、waiting 只给正在生成的回合；plansByTurn 用 useMemo，没有方案的回合用常量 noPlans；renderPlan 只给有方案的回合；drafts 只给有 draft_playlist 调用的回合，否则 noDrafts；onAnswer 只给有 ask_user 调用的回合；references 用 useMemo。

### F6 / D17 不带范围的 invalidateQueries()

- 按父任务 D17 不改，三处（undo-operation-button、use-release-artwork、use-release-description）加注释写明是有意整体刷新。

### F7 会话结束清 toast（`shared/ui/toast.tsx`、`app/providers.tsx`）

- toaster 新增 `clear()`；providers 里的 `ClearToastsOnSessionEnd` 在会话结束时调用。

### F8 safeUrl

- opra-dialog、peq-editor、artist-candidate-sections 的外部链接改用 safeUrl。

### F9 写死的英文

- 播放设置里的 Headroom 改为 i18n 文案“电平余量”（英文 Headroom）。player-ui.test.tsx 里开关名已随之更新。

### F10 查询与导入

- governance 的 `fetchOperations` 经公开出口导出，跨 feature 不再引私有 endpoints。
- use-curation、use-tag-writeback 的 queryFn 透传 signal。
- 就地拼接的查询键改用工厂：`curationKeys`、`artistsKeys` 新增对应键。

### F11 介绍编辑未保存（`shared/ui/media-text/media-text-block.tsx`）

- 任一语言有未保存修改时，Esc 和取消按钮都先弹 ConfirmDialog（tone danger）；没有改动直接关闭。新文案 discardTitle、discardBody、discard。

### D8 / D19 删除旧队列导入

- 删除 legacy-import.ts 及其测试、controller 里的调用，persistence 只留音量。
- ZoneCommand 去掉 import；decoders 删 queue_restored 分支和 `CommandResult.imported`；model.ts、player-feedback、messages 删 queue_restored 及文案。
- 契约表删 responses/import、responses/import-unchanged、events/zone-queue-restored；fake-zones 的 execute 改为返回 boolean。

### D7 旧直出接口

- 删除 `decodeRecordedPlay`、`RecordedPlayDTO` 及其解码测试；契约表删 `listening/play-recorded`、`tracks/playback` 和只给后者用的 `retiredByZones`；fake-api 删 POST /api/v1/me/plays 路由；catalog-epoch-sync.test.tsx 删掉一个从未被调用的 /tracks/{id}/playback 替身。
- 前端规范 playback-and-personal-state.md 删去“POST /me/plays 只为旧标签页保留”。
- 对应样本由播放子任务删除。

### 后端改动对应的界面

- 模型修正被拒：release-issues-detail 的 correctionErrors 加 `request_rejected`，governance 文案 ceRequestRejected。
- 代理密码（`features/network/components/proxy-settings.tsx`）：派生值 endpointChanged、passwordInput、needsPassword。改了主机、端口或用户名而没填密码时，禁止保存和测试，密码行显示说明并加 aria-invalid。saveFailures、testFailures 映射后端错误码 `proxy_password_required`（HTTP 400，PUT 与 POST …/test）。
- D2：新增 subsonic 的 `useRefreshApiKeys`、steward 的 `useRefreshAccessTokens`。ChangePasswordDialog 新增 `onChanged`，account-page 在改密成功后刷新两个列表。改密说明、成员重置说明加上作废提示。
- D3：tool-labels.ts 保留 add_library_root、add_root_exclusion 两个中文名，只用来显示旧对话里的调用（父任务 D20）。
- 退出失败：现有 user-menu 已在失败时显示 FailureNotice 加重试并停留当前页，没有改。

## 2. 因有意的行为变化而失败的既有用例（交测试代理按新行为改）

1. `account-password.test.tsx`：“成功保留会话代次与缓存…”断言没有调用 invalidateQueries；现在改密成功会刷新 API 密钥和管家令牌两个列表。
2. `members.test.tsx` 两个用例：重置说明文案变了。
3. `network-settings.test.tsx`：“已保存的密码不回显…”、“测试连接按当前草稿发起…”两个用例：改地址后现在要求重新输入密码。

## 3. 已运行的验证

- `npm run typecheck` 通过；check-untranslated 0 行；改动文件的 eslint 通过。
- vitest：player-ui、controller、media-text 96 个通过；steward 全部 379 个通过；69 个改动相关文件 1079 个通过、5 个失败（即第 2 节）；D7 后 listening decoders 与 catalog-epoch-sync 97 个通过。
- 没跑：`src/test/api-contract.test.ts`，要等播放子任务删除样本并合入集成分支后才一致。

## 4. 遗留

- F4 没有兜底 IntersectionObserver；所有目标浏览器都支持，测试里要替身。
