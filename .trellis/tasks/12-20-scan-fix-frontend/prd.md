# 前端：拖动 seek、上传竞态、队列抽屉、流式渲染、首屏与其他

父任务：../12-20-scan-fixes/prd.md（决定 D2、D7、D8）。主代理实现，Opus 测试代理补测试。行号基于扫描基线，动手前重新核对。

## 需求

### F1 拖动进度条，每个事件都发一条 seek

- 现象：
  - `player-controls.tsx:51` 的 onChange 直接调 engine.seek；
  - `controller.ts:584-592/844-871` 用 this.chain 串行发送，命令逐条排队；
  - 远程播放时，暂停和下一首排在这些 seek 后面；
  - override 被第一条结果清掉，滑块回跳；本机出声时反复换流；
  - step=0.1，键盘拖动没法用。
- 要求：
  - 拖动时只更新预览位置，松手或键盘操作结束时只提交一次；
  - 未发出的 seek 只保留最后一条；
  - 键盘左右键按合理步长（如 5 秒）跳转。

### F2 上传开始前的竞态

- 现象：`upload-queue.ts:282-305` 的 start 在 await createBatch 期间仍处于 selecting，按钮也没有忙碌状态。
  - 双击会建两个批次，文件对不上；
  - 这期间清空或移除文件，上传永不收尾：每 1.5 秒轮询一次，且吞掉 4xx；
  - 这期间拖入的文件永远显示“发送中”。
- 另外：uploadQueue 是模块级单例，会话结束时既不停止也不重置。
- 要求：
  - 调用 start 时同步切到 starting 阶段，期间禁用开始、清空、移除和拖入；
  - 轮询遇到 4xx 就结束并显示错误；
  - 会话结束（runtime 的 onEnded）时取消全部并重置。

### F3 首屏包体：router.tsx:45

- 现状：`lazyRouteComponent(import("../features/library"), "ScanDetail")` 加上外壳与概览页静态导入了同一入口，整个 library 入口进了首屏，含 UploadTab 等管理组件和 CSS。
- 要求：改成从具体模块导入，让 library 管理组件移出首屏。构建后核对首屏预加载的块变少。

### F4 队列抽屉一次渲染全部条目

- 现象：`player-queue.tsx:255` 一次渲染全部待播条目，上限 MAX_QUEUE_ENTRIES=10,000。
  - 行组件没有 memo，订阅了整份快照；
  - 封面没有 loading=lazy，一打开就请求全部封面。
- 要求：
  - 分段或窗口化渲染，打开时当前播放项在可见范围内；
  - 行组件 memo，只订阅所需字段；
  - 封面懒加载；
  - 不新增依赖。

### F5 管家对话流式渲染

- 现象：每收到一个流式事件，都重建全部回合、重新解析全部 Markdown，还订阅了全部会话的运行。涉及 use-run.tsx、run-store.ts:157-160、thread.tsx:146、answer.tsx。
- 要求：
  - 已完成的回合不随新事件重新解析，用 memo 并保持引用稳定；
  - 只订阅当前会话的运行。

### F6 不带范围的 invalidateQueries()

- 位置：
  - use-release-description.tsx:61/78
  - use-release-artwork.tsx:55
  - undo-operation-button.tsx:25（撤销按钮，五处复用）
- 要求：按 hook-guidelines，只失效相关的查询键。

### F7 会话结束不清 toast

- 现象：runtime.ts:69-73 的 onEnded 不清 toast。ToastProvider 在按会话重挂的子树之外，失败提示又不会自动消失，上个用户的提示会留给下个用户。
- 要求：会话结束时清空 toast。

### F8 外部链接没有经过 safeUrl

- 位置：
  - OPRA 的链接：opra-dialog.tsx:42、peq-editor.tsx:156；
  - citation.url：artist-candidate-sections.tsx:148。
- 要求：都改用现有的 safeUrl。

### F9 写死的英文标签

- 位置：playback-settings-form.tsx:253 的 `label="Headroom"`。
- 要求：改为 i18n 文案。

### F10 查询与导入的小问题

- 就地拼接的查询键，如 use-relaxed-matches.ts:35，改用查询键工厂。
- 两处 queryFn 没传 signal：use-curation.ts:168、use-tag-writeback.ts:49。
- 跨 feature 导入了 governance 的私有 endpoints：改为经该 feature 的公开出口导入。改动很小就做，牵涉面大就留到结构任务，在交付里说明。

### F11 介绍编辑框按 Esc 直接丢草稿

- 要求：有未保存的改动时，按 Esc 先确认再丢弃；没有改动就直接关闭。沿用项目里已有的确认模式。

### D8 删除旧队列导入

- 删除 legacy-import.ts、它的测试和调用点。

### 后端改动对应的前端

- D2：改密表单、管理员重置密码对话框提示：“改密后，该账号的 Subsonic 密钥和管家令牌都会失效，客户端需要重新配置”。成功后刷新密钥、令牌列表。
- 退出失败：后端在数据库出错时返回 5xx。前端显示错误提示，并停留在当前页。
- 代理密码：后端在主机、端口、用户名变化且没带密码时返回新错误码。前端在密码字段处提示。
- D7：删掉旧直出接口的 API 函数、解码器和测试，清单见播放子任务的报告。
- D3：前端若有专用目录工具名的文案映射，一并删掉。

## 范围

- 允许改：frontend/src 及前端规范。
- 不改：后端。

## 验收

- [ ] 拖动进度条只在松手时发一次 seek，排队里只保留最后一条；键盘可以用。
- [ ] 上传开始期间不能重复开始、清空或拖入；4xx 结束轮询；会话结束时重置。
- [ ] 构建后首屏预加载不再含 library 管理块。
- [ ] 1 万条的队列抽屉打开不卡，不会一次请求全部封面。
- [ ] 流式事件只重渲染正在生成的回合。
- [ ] 失效范围、toast、safeUrl、i18n、signal、Esc 草稿都按要求修好。
- [ ] 后端改动对应的界面已完成。
- [ ] `npm run typecheck`、`npm run lint` 和改动文件对应的 vitest 用例通过。
