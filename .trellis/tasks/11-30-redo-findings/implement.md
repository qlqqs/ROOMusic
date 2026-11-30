# 实施

1. 建两个 Orca 工作目录，基线本地 main（`--base-branch main`）。
2. 实现（不写测试）：
   - A：astra high，`redo-findings-concurrency`，R1、R5、R6 诊断。
   - B：sol high，`redo-findings-verify`，R2、R3、R4、R7。
3. 测试（另一代理）：
   - A 的测试：sol high，并发投影加领取的集成用例、合署保存用例、修好 R6。
   - B 的测试：sol high，`curation` 包单测覆盖 AC2–AC4。
4. 主代理验收、合入：依赖门禁加改动包整包单测；定向集成用例。
5. 部署，验收 AC7。

## 验证命令（范围上限）

- `cd backend && mise exec -- go test ./internal/curation/...`
- 定向集成：`ROOMUSIC_TEST_RUN='^TestPostgreSQLCuration(ModelPlanAfterClaimRefresh|<新用例>)$'`
