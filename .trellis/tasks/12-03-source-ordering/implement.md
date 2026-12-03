# 实施清单：外部来源先后可调

通用流程见父任务 [implement.md](../12-03-plugin-source-curation/implement.md) 第 3 节。后端交 Codex `gpt-6.2-sol`，前端由主代理做。

## 步骤

1. [ ] **迁移**：先后表与版本表，带回退 SQL；同步诊断样本的 `migration_version`。
2. [ ] **读取**：`curation.Sources.Order`，带默认先后与补齐规则；删除插件时清理该插件的行。
3. [ ] **查询顺序**：`mediaFallback`、艺人图文的取用改读 `Order`。
   - 如果插件识别（I）已合入，把插件之间的先后也改过去；未合入时在 I 的派活说明里写明读 `Order`。
4. [ ] **字段显示**：`fieldresolve` 的外部层按传入先后排序；`fieldlayers` 刷新时传入识别先后；先后变化后标记受影响的发行刷新。
5. [ ] **接口**：读取与按能力提交，含校验和版本冲突；录样本。
6. [ ] **界面**（主代理）：先后一节、上移下移与锁定图标、冲突提示；只跑改动文件对应的前端测试。
7. [ ] **测试**（由另一个子代理写）：
   - 默认先后与现有行为一致的对照；
   - 调整后的请求顺序；
   - 两个外部来源值的显示切换与定向刷新；
   - MB 不可移动；
   - 版本冲突；
   - 插件增删与替换后的位置。
8. [ ] **规范**：更新 `.trellis/spec/backend/curation-contracts.md`（来源先后）与 `.trellis/spec/backend/sources-contracts.md`。

## 验证

```bash
(cd backend && mise exec -- go test ./internal/curation/ ./internal/curation/program/ ./internal/catalog/fieldresolve/ ./internal/catalog/internal/fieldlayers/)
ROOMUSIC_TEST_RUN='<本任务新增的先后用例>' ./scripts/test-integration.sh
(cd frontend && mise exec -- npx vitest run <改动的测试文件> src/test/api-contract.test.ts)
(cd backend && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1)
```

## 回退点

- 回退提交，迁移按回退 SQL 删表；取值回到默认先后。
- 字段排序改动独立成一个提交。
