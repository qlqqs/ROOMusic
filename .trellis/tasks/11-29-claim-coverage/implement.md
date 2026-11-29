# 执行计划：待认领覆盖其他人工改动

- 一个 Orca 工作目录，分支 `qlqqs/claim-coverage`，基线本地 main。
- 后端实现：gpt-6.2-astra（high），因为涉及锁顺序、撤销与令牌。
- 后端测试：gpt-6.2-sol（high）。
- 前端：主代理。

## 顺序

1. 后端实现：
   - 按 design.md 加配对、四类快照、计划项、令牌、执行、撤销、谓词；
   - 抽出人工外部对应的共用判断。
2. 规范：改写 `claim-contracts.md` 相关节。
3. 测试代理：
   - 补 AC1–AC5 的集成用例（`claim_integration_test.go`），以及配对与计划的单元用例；
   - 录接口样本（预览、执行结果）。
4. 前端：
   - 解码器放宽字段与条目上限，加新项；
   - 文案与行键；
   - 受影响测试。

## 允许修改

- `backend/internal/catalog/governance/`
- `backend/internal/catalog/httpapi/`：只限认领读取
- `backend/internal/curation/`：只限抽出人工外部对应的共用判断
- `.trellis/spec/backend/claim-contracts.md`
- 接口样本目录中认领相关的样本
- 前端 `frontend/src/features/governance/`

## 验证（范围上限）

- 单元测试：`cd backend && mise exec -- go test ./internal/catalog/governance/... -count=1`，以及被改的 curation 包。
- 依赖门禁 `TestPackageDependencyDirections`、`go build ./...`。
- 定向集成：`ROOMUSIC_TEST_RUN` 收窄到认领用例。
- 前端：认领相关测试、tsc、eslint。

## 回滚

- 单独提交；无迁移。
