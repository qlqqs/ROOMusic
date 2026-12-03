# 实施计划

工作目录：`orca worktree create --name plugin-file-id --branch task/plugin-file-id --base-branch main --setup skip`。实现与测试由不同的 Codex 代理执行；前端由主代理实现。

## 顺序

1. **实现 A（扫描与清单，gpt-6.2-astra）**
   - `plugins/manifest.go`：`file_ids` 字段、校验（上限、必须带 `file_id_lookup` 与 `album_tracks`）；新能力常量 `file_id_lookup` 与宿主调用 `sources` 接口。
   - `library/parser`：MP4 整数原子与自由格式、Vorbis、ID3 TXXX 按声明键读原值；`ParserVersion` 加键集合摘要。
   - 迁移 `track_file_ids`（含回退 SQL），落库链路。
   - 插件安装、升级、卸载使键集合变化时请求扫描。
2. **实现 B（识别与示例插件，gpt-6.2-astra）**
   - `curation/program`：投影把有编号的专辑排进 `plugin_release`（绕过 D2）；新文件 `plugin_file_id.go` 实现编号路线；输入摘要加编号；`PluginMatchRuleVersion=3`。
   - iTunes 示例插件：清单声明 `plID`；实现 `file_id_lookup`（tw、jp、us）；`upstreammock` 加对应模拟。
   - 文档：ADR 0012 D14、D15，规范三处，`docs/plugins.md` 与 schema。
3. **前端（主代理）**：插件预检与列表显示文件标签；识别结果路线“按文件编号”；解码器与样本。roomusic-32 的 `12-03-plugin-settings-page` 正把插件列表搬到 `/settings/plugins`（同改 `plugins-section.tsx`），已于 50d0066e 合入本地 main；前端开工前把本分支变基到含该提交的 main，文件标签加在 `plugins-section.tsx` 的 `PluginDescription` 里。
4. **测试（gpt-6.2-sol）**：
   - 解析器单测：合成 m4a 的 `plID`、Vorbis、ID3 TXXX；键集合变化改变 `ParserVersion`。
   - 迁移往返夹具。
   - 集成：有编号的专辑 MB 已认出时也建插件对应且不搜名字；MB 未认出时编号查无结果退回名字路线；结构不符记冲突、MB 已认出的不进列表；安装声明插件触发扫描并只重读 m4a；编号变化后重新识别。
   - 接口样本（插件预检含 `file_ids`、识别结果路线 `file_id`）与前端契约测试。

## 验证命令

- `cd backend && mise exec -- go test ./internal/plugins/... ./internal/library/... ./internal/curation/... ./internal/sources/...`
- `cd backend && mise exec -- go test ./internal/app -count=1` 与 `-run '^TestPackageDependencyDirections$'`
- `sg docker -c "ROOMUSIC_TEST_RUN='^(TestPostgreSQLPluginFileID|TestPostgreSQLPluginIdentification|TestPostgreSQLMigrationRollbackRoundTrip|TestPostgreSQLAPIResponseSamples)' ./scripts/test-integration.sh"`
- 旧迁移结构上造数的往返用例：`grep -rln "WithMigrationFS" backend/internal` 找出后按名字跑（新表、新列会让它们失败，见记忆 merge-run-dependency-gate）。
- 前端：`npx vitest run` 受影响文件 + `src/test/api-contract.test.ts`，`npm run typecheck`；改了计数或枚举时按 `grep -rln` 找全写死期望的测试。

## 合入前

- 依赖门禁、改动包整包单测、诊断样本 `migration_version`。
- 生产验收：装新版 iTunes 插件，确认自动重读 m4a，25 张带 `plID` 的专辑结论（含 MB 已认出的 15 张、东京事变两张）。只报数字。

## 回退点

- 实现 A 合入前可整体丢弃；迁移有回退 SQL。
- 识别规则版本升级会重判已有插件结论，回退需把规则版本退回 2。
