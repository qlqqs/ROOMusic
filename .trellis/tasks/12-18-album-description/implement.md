# 实现计划

分三个阶段。每个阶段单独合入 main，单独验收。

- **阶段顺序：** A → B → C。B 和 C 都依赖 A 的表与写入层；B 和 C 之间互不依赖，但都要改 `program/release_description.go`，所以按顺序做，避免冲突。
- **分工：**
  - 后端实现和后端测试由不同的 Codex 代理完成（gpt-6.3-astra，high），通过 Orca 编排。
  - 前端由主代理实现。
  - 模型补全的提示词由主代理亲写。
- **工作目录：** 每个阶段用 `orca worktree create` 建独立目录，分支名 `feat/album-description-a`、`-b`、`-c`，基线为 main。

## 阶段 A：数据、开放来源、手动编辑与“介绍不对”、撤销、显示、Subsonic

### 后端实现（实现代理）

1. 迁移 0190 及其 down 迁移，按 design §1 一次建齐，包括阶段 C 用到的 kind、队列表和序列。
2. sources 包，按 design §4：
   - 能力常量；
   - MB 发行组的 url-rels；
   - Wikidata P436；
   - 维基百科 `summary` 的抽取；
   - TheAudioDB 的 `album-mb.php` 和 `prepare()` 通用化；
   - upstreammock 补上对应数据。
3. catalog，按 design §2、§3、§6：
   - 等级改为通用名；
   - `ReleaseDescriptionRowsSQL`、`CurrentReleaseGroupMBID`；
   - `ReleaseDetail.description`；
   - governance 的 `CheckEdit` 和 `BumpEdit`。
4. curation 写入层，按 design §2：
   - 写入、撤销、手动编辑、“介绍不对”；
   - redo 清扫；
   - links 作废钩子；
   - 来源先后。
5. 流程主题 `album_description`，按 design §5。
6. HTTP 写接口、Subsonic notes、管家 api 工具，按 design §6。
7. operationKinds 注册，来源注册（`app/app.go`）。

### 后端测试（测试代理）

- `backend/internal/platform/postgres/` 下的迁移往返测试，覆盖：
  - 各项 CHECK；
  - 外键级联；
  - `curation_order_capabilities` 包含新能力；
  - down 迁移恢复原约束。
- sources 单元测试：
  - MB 发行组的 url-rels；
  - Wikidata 结果唯一与复核；
  - 维基百科的 QID 不符、消歧页、语言不符；
  - TheAudioDB 的 album 和 artist 两条路径。
- `backend/internal/app/release_description_integration_test.go`，覆盖：
  - 流程能取到介绍，等级正确；
  - 改 MB 链接后外部行被撤下，且不写屏蔽；
  - 手动编辑的版本冲突；
  - “介绍不对”分别作用于手动行和外部行；
  - 撤销后写屏蔽，之后不再写入同一身份；
  - 发行删除后撤销报冲突；
  - 合并后被隐藏的发行保留介绍；
  - 重做清空。
- Subsonic 的 `getAlbumInfo` 和 `getAlbumInfo2` 返回 notes，XML 和 JSON 都测，包括代表版本没有介绍时的回退。

### 前端（主代理）

1. 先出界面预览给 qlqq 看：介绍块的位置、来源浮层、管理员编辑。确认后再实现。
2. 把媒体文字组件挪到 shared，艺人改为引用共享模块。
3. 新组件 `album-description.tsx`、解码器、管理员 hook。
4. governance 的类型、变更摘要、撤销对话框。
5. 加入 `PROGRAM_QUEUE_IDS`、`BACKGROUND_QUEUE_IDS`，以及来源先后能力。
6. 中英文文案。

### 验证命令（范围上限）

```bash
cd backend && go build ./... && go vet ./internal/sources/... ./internal/catalog/... ./internal/curation/... ./internal/subsonic/...
cd backend && go test ./internal/sources/... ./internal/subsonic/... ./internal/catalog/... ./internal/curation/...
cd backend && go test ./internal/platform/postgres/ -run 'AlbumDescription'
cd backend && go test ./internal/app/ -run 'PostgreSQLReleaseDescription|PostgreSQLArtistMedia'
cd backend && go test ./internal/app -run '^TestPackageDependencyDirections$'
cd frontend && npm run typecheck && npm run lint && npx vitest run src/features/catalog src/features/artists src/features/governance src/features/curation src/features/background
```

- 改了 runtime 摘要或诊断样本时，照 memory 的门禁规则重录样本，并跑前端契约测试。
- 改了视图时，跑重放旧迁移的用例。

### 回滚点

- 迁移 0190 的 down 迁移。
- 阶段 A 合入后可以单独回退，不影响现有艺人简介。

## 阶段 B：插件能力 `album_description`

- **实现：**
  - `plugins/source.go`、`plugins/store.go`；
  - `app/app.go` 的 pluginRegistrations；
  - `program/release_description.go` 的插件组查询，以及凭名字取得时的依据；
  - 文档 `docs/plugins.md`，合同 `plugin-contracts.md`、`sources-contracts.md`。
- **前端：** `features/curation/api/plugins.ts`、`curation-text.ts` 的能力文案。
- **测试：**
  - 插件媒体测试：lang 不符、NUL、名字回显不符，以及凭 MB 和凭名字两条路径。
  - 在阶段 A 的集成测试里补插件用例。
- **验证：** `go test ./internal/plugins/... ./internal/curation/program/...`，再跑定向集成用例。

## 阶段 C：模型补全介绍（艺人和专辑共用）

- **实现：** 按 design §8。
  - 队列；
  - 单个入口；
  - 调度器泛化与 generation 共用序列；
  - `submit_description` 及其程序核对；
  - 艺人 web_search 简介的校验放宽，接受 `artist_description`；
  - HTTP 接口、管家工具；
  - 提示词留占位。
- **主代理：**
  - 亲写提示词；
  - 前端：后台队列行、队列启停、艺人页和专辑页的“模型补全”按钮；
  - README 第 163 行，以及专辑介绍的说明。
- **测试：**
  - 候选筛选（艺人、专辑）；
  - 单个入口；
  - 不同 kind 的 generation 不串；
  - 整轮上限触线后以 `run_limit` 停止，单项触线后搁置；
  - 引用核对：未搜到过的 URL 被拒，页面上没有名字被拒；
  - 撤销后写屏蔽。
  - 用 upstreammock 模拟模型和搜索。
- **验证：**
  - 定向集成用例：`PostgreSQLDescriptionModel`。
  - 回归 `PostgreSQLArtistWeb`：generation 改为共享序列，艺人队列不能坏。
  - 依赖门禁。

## 收尾

- **规范：** 更新 `curation-contracts.md`、`sources-contracts.md`、`subsonic-contracts.md`、`steward-web-contracts.md:34`、`artist-guidelines.md`（共享媒体文字组件的位置）。
- **发版说明：** 写进 memory 的“发版要写的升级注意”。
- **实机验收：** 本机真实目录。
  - 挑有维基百科条目和 TheAudioDB 介绍的专辑看显示效果；
  - 用 Subsonic 客户端看 notes；
  - 模型补全挑 2–3 个资料库里没有介绍的艺人和专辑试跑，看引用。
