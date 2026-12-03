# 实施清单：插件资源核对与管家收尾

通用流程见父任务 [implement.md](../12-03-plugin-source-curation/implement.md) 第 3 节。后端交 Codex `gpt-6.2-astra`（high）；问题类别的前端显示由主代理做。开始前确认 ABI 扩展与插件识别都已合入 main。

## 步骤

1. [ ] **迁移**：`catalog_attention_items.kind` 加 `plugin_unverified`，带回退 SQL；同步诊断样本的 `migration_version`。
2. [ ] **封面**：`artworkGap` 认插件对应；先用快照封面，再按专辑编号问；回显核对；封面队列摘要含插件对应。
3. [ ] **歌词**：按歌词编号取；回显核对；无回显的标未核对。
4. [ ] **未核对问题**：生成、读取与计数、核对与撤销；管家列表工具的类别枚举。
5. [ ] **管家**：插件候选接口及样本；`match_release_external` 加来源；插件来源的写入与封面、歌词跟进；技能说明。
6. [ ] **前端**（主代理）：元数据问题列表的新类别（图标、筛选、提示文字），沿用 `model_unverified` 的组件。
7. [ ] **测试**（由另一个子代理写，合成插件加模拟上游）：prd 验收 1–5 各一个定向集成用例；问题读取与核对的单测。
8. [ ] **规范**：更新以下文档：
   - `.trellis/spec/backend/curation-contracts.md`：封面与歌词跟着对应走、回显核对；
   - `.trellis/spec/backend/issue-review-contracts.md`：新类别；
   - `.trellis/spec/backend/steward-runtime-contracts.md`、`.trellis/spec/backend/steward-web-contracts.md`：工具来源参数。

## 验证

```bash
(cd backend && mise exec -- go test ./internal/curation/ ./internal/curation/program/ ./internal/curation/stewardtools/ ./internal/catalog/governance/ ./internal/steward/...)
ROOMUSIC_TEST_RUN='<本任务新增的资源与管家用例>' ./scripts/test-integration.sh
(cd frontend && mise exec -- npx vitest run <改动的测试文件> src/test/api-contract.test.ts)
(cd backend && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1)
```

## 回退点

- 封面、歌词改动与管家改动各自独立提交。
- 回退迁移时，`plugin_unverified` 问题行随之删除；已写入的外部封面、歌词按来源撤销。
