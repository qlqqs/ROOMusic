# 实施清单：插件 ABI 扩展

通用流程见父任务 [implement.md](../12-03-plugin-source-curation/implement.md) 第 3 节。

## 步骤

1. [ ] **接口**：在 `sources` 加能力常量 `album_search`、`album_tracks`，以及 `AlbumFinder`、相关类型和 `ReadAlbum` 助手。
2. [ ] **插件适配**：
   - 实现 `SearchAlbums`、`AlbumTracks`；
   - 复用候选对象的解码函数；
   - 搜索类改为逐条丢弃（含 `track_search`），丢弃计数进插件列表接口。
3. [ ] **旧能力的可选字段**：`lyrics`、`cover_art` 的输入加可选编号，输出解码接受可选回显，经 `sources` 的结果类型交给调用方。
4. [ ] **同步两项新能力**：`supportedCapabilities`、预检的导出核对、`pluginRegistrations` 与 `curation.Sources` 的按能力取用、前端能力列表与说明。
5. [ ] **编译复用**：先写基准；有收益再实现缓存与丢弃，结论附数字写进任务记录。
6. [ ] **示例**：
   - `track-nested-demo` 加两项新能力，模拟上游加对应路由与合成数据；
   - `lyrics-demo` 加回显，另保留不回显的构建用于测试。
7. [ ] **文档**：更新 `docs/plugins.md`，新增两份 JSON Schema 与样例；`.trellis/spec/backend/plugin-contracts.md` 补新能力与逐条丢弃。
8. [ ] **测试**（由另一个子代理写）：
   - 适配层单测：逐条丢弃、整页作废、回显透传、分页读全与读不全；
   - 双插件集成用例：同名专辑；跨两页的双碟专辑；
   - 预检拒绝“声明了没导出”的包；
   - 插件列表接口带丢弃计数的样本，录正常和有丢弃两种状态。

## 验证

```bash
(cd backend && mise exec -- go test ./internal/plugins/... ./internal/sources/ ./internal/curation/)
ROOMUSIC_TEST_RUN='<本任务新增的插件集成用例>' ./scripts/test-integration.sh
(cd frontend && mise exec -- npx vitest run src/features/curation/api/plugins.test.ts src/test/api-contract.test.ts)
(cd backend && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1)
```

## 回退点

- 步骤 2 改了 `track_search` 的整批作废为逐条丢弃：如果回退，只回这一处，文档同步回退。
- 步骤 5 的缓存独立成一个提交，出问题可以单独回退。
