# 实施清单：插件识别接入整理链

通用流程见父任务 [implement.md](../12-03-plugin-source-curation/implement.md) 第 3 节。后端交 Codex `gpt-6.2-astra`（high）；前端的进度行、平台标签与列表文字由主代理做。开始前确认 ABI 扩展已合入 main。

## 步骤

1. [ ] **迁移**：`external_links.source`、`curation_work_states.subject` 两处约束，带回退 SQL；同步诊断样本的 `migration_version`。
2. [ ] **抽出结构判定**：把 MB 名字查询的结构判定抽成与来源无关的函数；MB 调用处改用它。跑 `program` 包现有单测对照，行为不变。
3. [ ] **队列**：`plugin_release` 主题、投影条件与输入摘要、领取与游标、来源暂停与稍后重试。
4. [ ] **三条路**：专辑名查专辑、曲名反查、散曲；依次问插件、认出即停、出错接着问下一个、调用上限。
5. [ ] **写入**：对应、D3 字段集、快照、结论；版本存疑只补封面与年份。
6. [ ] **来源审计**：按清单逐处修改，审计结果写进整理合同。
7. [ ] **列表**：未匹配、有冲突列表与计数只放所有来源都没认出的；专辑详情显示插件名。
8. [ ] **升级与重查**：`PluginMatchRuleVersion`、插件版本变化、快照重判、90 天重查。
9. [ ] **前端**（主代理）：进度行“插件识别”、平台标签显示插件名、列表文字。
10. [ ] **测试**（由另一个子代理写，合成插件加模拟上游）：
    - prd 验收 1–8 各一个定向集成用例；
    - 判定函数抽出前后的 MB 对照沿用现有单测。
11. [ ] **样本**：进度与匹配结论接口样本含插件来源，以及稍后重试、版本存疑状态；过前端契约测试。
12. [ ] **规范**：更新 `.trellis/spec/backend/curation-contracts.md`，包括识别顺序、插件识别、来源审计、列表口径。

## 验证

```bash
(cd backend && mise exec -- go test ./internal/curation/ ./internal/curation/program/ ./internal/catalog/governance/ ./internal/catalog/ingest/)
ROOMUSIC_TEST_RUN='<本任务新增的插件识别用例>' ./scripts/test-integration.sh
(cd frontend && mise exec -- npx vitest run <改动的测试文件> src/test/api-contract.test.ts)
(cd backend && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1)
```

## 风险与回退点

- **步骤 2**（抽出判定）影响 MB 主路径，独立成一个提交。现有单测是对照基线；任何 MB 用例失败先停下来定位，不改用例迁就。
- **步骤 6**（来源审计）逐处小改，各自说明理由，便于审阅。
- **回退**：先按来源整批撤销插件写入，再回退提交与迁移。

## 前端遗留（来自子任务 A）

- `frontend/src/features/curation/api/plugins.ts` 的 `SEARCH_ONLY_CAPABILITIES` 把 `track_search`、`album_search`、`album_tracks` 当作“后台不用”的能力：
  - 打开自动整理前的说明（`curation-switch-section.tsx`）不列只声明这些能力的插件；
  - “撤销来自它的全部自动修改”菜单（`writesOwnChanges`）不给这类插件。
- 插件识别接入后，这些能力会让插件写入字段与对应：本任务要把它们移出 `SEARCH_ONLY_CAPABILITIES`（或删掉这个常量），让说明和撤销菜单包含识别插件。
