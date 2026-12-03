# 试填集成用例的假模型改用填空答复

## 目标

修复 CI 中 `backend/cmd/roomusic/fill_trial_integration_test.go` 的两个失败用例：`TestPostgreSQLFillTrialBatchRecovery`（4 个子用例）和 `TestPostgreSQLFillTrialReadOnlyAndSampling`。

## 原因（已复现）

- 测试的模型替身在约 543 行按第一版格式答复：`items` 是数组，每行含 `item_id`、`digest`、`fields`、`hints`。
- d048d424 把修正与只读试填的答复改成了逐格填空：`items` 是以短项号为键的对象，每项含 `digest`、各 `r…`/`f…` 的格和 `hints`。解码后旧格式记为 `invalid_batch`，程序随后对半拆批，导致调用 5 次（期望 3 次），并报“有项目未得到有效模型答复”。
- 产品行为正确，只是测试替身没有同步。

## 需求

- R1：两个用例的替身按逐格填空结构答复。有值的格填值和出处，其余格填“无”。可复用 `backend/internal/upstreammock/correction.go` 的生成逻辑，或参照它写测试内辅助函数。
- R2：不改产品代码、规范、迁移；不改用例的期望（调用次数、拆批顺序、报告字段），除非期望本身引用了旧格式。
- R3：按名跑完 `^TestPostgreSQLFillTrial` 下的全部集成用例，确认没有同类遗漏。

## 验收

- AC1：`ROOMUSIC_TEST_RUN='^TestPostgreSQLFillTrial' ./scripts/test-integration.sh` 全部通过（独立 Compose 项目，脚本自带）。
- AC2：`go vet ./cmd/roomusic/`、`gofmt -l` 无输出。

## 决定记录

- 用户 2026-12-03 选择“开小任务只修测试”：只改测试，不改产品代码，不重新部署。
