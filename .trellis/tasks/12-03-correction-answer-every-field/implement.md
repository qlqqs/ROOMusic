# 执行计划

工作目录：用 Orca 建独立工作目录，分支 `task/correction-answer-every-field`，基线为本地 `main`，并核对基线提交。

分工：
- 实现：Codex `gpt-6.2-astra`（high）。
- 测试：另起 Codex 代理，同样用 `gpt-6.2-astra`（high），因为涉及核对与写入的核心流程。
- 两步有先后依赖，用 Orca 编排（`orchestration` skill）。
- 子代理不提交 Git。

## 步骤

1. [ ] 实现代理：按 design 第 2–8 节改代码。
   - 范围：
     - `backend/internal/app/fill_trial*.go`
     - `backend/internal/curation/{fill_input,fill_verify,fill_role_credits,correction_scopes,correction_write,correction_reverify}.go`
     - `backend/internal/curation/model/correction.go`
     - 同步修改受影响的既有测试断言，不新增测试。
   - 同步规范：
     - `.trellis/spec/backend/curation-contracts.md`：模型修正提示词、填空答复、沿用、复核第 7 版各节。
     - `.trellis/spec/backend/curation-redo-contracts.md`：第 2 节，重做轮带 `previous`、可用 `scan` 撤回。
   - 自检：
     - `cd backend && mise exec -- go build ./...`
     - `go vet ./internal/curation/... ./internal/app/...`
     - `mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`
2. [ ] 测试代理：在实现分支上补测试。
   - 单元测试：
     - Schema 每格必填，`role_credits` 键与条目一一对应；
     - 首轮输入不含上一轮的值；
     - 一致性校验三种原因码，修复后仍不一致的格按 `none` 处理；
     - 冲突判定；
     - 修复与追问合成一条消息，无修复也无冲突时不发；
     - 追问的 `decisions` Schema；
     - 未答按保留处理；
     - 沿用合并：`keep`、`scan`、`new`、`none`，沿用项被拒时分两种情况；
     - 拒绝率排除沿用项；
     - 由修正值重建检查项：普通、流派、艺人拆分加别名、角色、不完整则跳过。
   - 集成测试，加在已有文件里：
     - `curation_correction_write_integration_test.go`：第 1 轮拆分曲目艺人；第 2 轮首轮答 `none`，追问答 `keep`、`scan`、未答，以及首轮给了不同新值，四种结果都要断言。
     - `curation_correction_reverify_integration_test.go`：复现 Myele Manzanza 形态的合成样本。旧操作持有拆分，当前范围缺艺人格；复核 v7 后补回，`artist_effective_credits` 拆成单人。另验证已撤销的值不补回。
     - `fill_trial_repair_integration_test.go`：缺状态或状态冲突进修复；修复与冲突追问合在同一条后续消息里。
   - 验证只跑改动相关的部分：
     - `go test ./internal/curation/... ./internal/app/ -run '<新增与改动用例>'`
     - 集成测试用 `ROOMUSIC_TEST_RUN` 限定新增和改动的用例。
3. [ ] 主代理验收：
   - 审阅 diff，检查有无越界改动；
   - 合入前：在合并结果上跑依赖门禁、`go build ./...`，并跑改动包（`internal/curation`、`internal/curation/model`、`internal/app`）的整包单元测试。
4. [ ] 发版与生产验证：按本机生产升级步骤部署。部署前先查 AcoustID 密钥（见记忆）。部署后只读核对：
   - Myele Manzanza 专辑的 6 个组合艺人不再出现，13 首曲目艺人拆成单人；
   - 另 4 张丢失主署名拆分的发行，复核后有当前有效的拆分；
   - 新一轮修正的 `result` 带 `carried` 项；
   - 日志里有 `curation.correction.reconcile` 计数。

## 返工：填空作答（12-03 抽样后）

工作目录：`correction-fill-blank`（分支 `task/correction-fill-blank`，基线为本地 main）。

5. [ ] 实现代理（Codex `gpt-6.2-astra`）：按 design 第 4、5 节改结构。
   - 删除 `fill_trial_status.go` 的答题卡逻辑及三个原因码；
   - 改 `fillItemSchema`、`fillAnswerSchema` 和后续消息的 `items` Schema；
   - 解码展开为 `[]FillCheck`，角色格由程序补出处；
   - 改提示词与 `fillTextFormat`，同步 `upstreammock` 与规范。
   - 自检：编译、vet、依赖门禁，以及改过断言的既有用例。
6. [ ] 测试代理：改写第一版的答题卡用例为填空用例，补 AC1、AC6 的单测；第一版集成用例改用新答复格式，并跑通这些用例。
7. [ ] 合入门禁：在合并结果上跑依赖门禁和改动包整包单测。
8. [ ] 部署后生产复测（AC10）：对同一批 20 个范围重新修正，对比快照。

## 回退点

- 第 1 步之后：只改代码，不动数据；回退就是丢弃分支。
- 部署之后：回退镜像即可。旧代码忽略 `carried` 键；补回的值由 v7 复核操作持有，可按操作撤销。
