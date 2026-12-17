# 技术设计

## 1. 后端：浏览接口加两个字段

`backend/internal/library/folders.go` 的 `FolderListing` 增加：

| 字段 | 类型 | 含义 |
|---|---|---|
| `deployment` | `"fnos" \| "docker"` | 设置了 `ROOMUSIC_BROWSE_ROOTS_FILE`（飞牛安装包）为 `fnos`，否则 `docker`。和权限错误里现有的 `deployment` 判断同源，抽成一个函数共用。 |
| `empty` | bool | 当前文件夹里没有任何非隐藏条目（文件或文件夹都算）。根目录 `/`、按浏览根文件列出的首层恒为 `false`。 |

- `listFoldersAt` 遍历 `os.ReadDir` 时顺带记录是否见过非隐藏条目；不另外读盘。被截断（`truncated`）时必然不空。
- `ListFoldersWithin`（选不扫描的子文件夹）同样返回这两个字段，前端在那里不用。
- 兼容：只加字段，旧前端忽略；前端解码器把两个字段设为必传（前后端同版本发布）。
- 合同：`.trellis/spec/backend/library-folder-contracts.md` 第 2 节示例与字段说明补上。

## 2. 前端：文件夹浏览器

- `features/library/api/decoders.ts`：浏览结果解码加 `deployment`（`oneOf(["fnos","docker"])`）与 `empty`。
- `folder-browser.tsx`：
  - 列表为空时：`data.empty` → “这个文件夹是空的。”，否则沿用“此文件夹中没有子文件夹。”
  - 不传 `rootId` 时（添加目录），列表下方常驻提示块：图标＋“找不到你的音乐文件夹？”，下面一段按 `deployment` 取文案。读取失败时不显示（错误区已有说明）。
  - 具体视觉在设计稿里定（与权限提示 `styles.reason` 协调，不另起样式体系）。
- `add-root-form.tsx`：路径被 `invalid_library_path` 拒时，`deployment === "docker"` 显示新的错误说明（提到容器路径与 `/music`）；部署方式取自根目录浏览结果的查询缓存——表单挂载时用 `useFolderListing(null, null)` 读根目录（与浏览器打开时同一个查询键，不额外多请求）。没读到时用原提示。
- 文案进 `features/library/messages.ts`，中英两份，遵守 `ui-copy-guidelines.md`。

## 3. 前端：开始使用清单

- `getting-started-steps.ts`：
  - `StepKey` 改为 `"library" | "listen" | "steward" | "curation"`；输出分成 `{ required: Step[]; optional: Step[] }`。
  - 输入加 `listened: boolean`。
  - `library` 步：扫描结束、有目录、0 张专辑时文字换成检查文件夹的提示。
  - `listen` 步：`listened` 为真完成；第 ① 步未完成时 `action: null`、文字写“加好音乐后，在网页或手机上播放”；否则 `action: "listen"`（两个按钮：去听 → `/albums`，手机 → `/settings/clients`）。
  - 只要必做全部完成，组件返回 null。
- `listened` 的来源：`features/listening` 已有最近播放的查询（`use-recent-releases.ts`，`/api/v1/me/plays/recent-releases`），有任意条目即听过。由 `listening` 的公开入口导出一个只读 hook（如 `useHasListened`），复用同一查询键，不新增接口。确认最近播放是否会过滤掉已移除的专辑：若过滤导致误判为“没听过”，只影响清单是否再出现，可以接受。
- `getting-started.tsx`：必做一组用现有 `ProcessTable`；可选一组前加小标题“可选 · 不设置也能听歌”，同样的行样式。标题“还差 N 步”只数必做。
- 规范 `interface-layout-guidelines.md:216` 起的清单条目同步改写。

## 4. 前端：设置首页

- `router.tsx` 的 `settingsIndexRoute.beforeLoad`：需要读当前角色与专辑数。
  - 角色：从路由上下文的会话里取（查看 `authenticatedRoute` 的上下文提供了什么；没有就改成在索引路由组件里 `<Navigate>`）。
  - 专辑数：`queryClient.ensureQueryData` 读目录统计（与 `useCatalogStats` 同一个查询键）；读取失败时去账号页。
- 实现方式以现有路由上下文为准，选能同步决定、不闪一下账号页的做法。

## 5. 风险

- 设置首页要等统计读到才能跳转：统计通常已在概览缓存里；冷启动直接打开 `/settings` 时多一次请求。
- `listened` 依赖最近播放接口的语义；清空播放记录会让清单重新出现（沿用“退回未完成会再出现”的约定）。
- 回退：每块独立，可单独回退对应提交；后端字段新增不影响旧行为。
