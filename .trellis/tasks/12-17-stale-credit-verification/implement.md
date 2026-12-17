# 实施计划

工作目录：用 Orca 新建 worktree，分支 `fix/stale-credit-verification`，基线 `main`。实现和测试分别交给两个 Codex 子代理，都用 `gpt-6.3-astra`（high），因为这次改动跨越人工判定、模型工具和调度器。子代理不提交 Git。

## 实现代理（不写新测试）

1. `verification.go`：在 `creditCandidate` 中加入 A 的对应检查（`already_linked` 或 `stale`），新增 `creditPremise`，删除 `check` 里第 510–518 行的旧检查。
2. 新文件 `credit_superseded.go`：写收尾函数、`CloseSupersededCreditItems` 清扫，以及模型路径用的 `CloseSupersededCredit`。
3. `model/scheduler.go`：在物化核对项之后调用清扫。
4. `verification_decision.go`：处理依据失效和已结案时的幂等返回；`OperationID` 改为 `omitempty`。
5. `stewardtools/verification.go`：在预检和写入两处处理 `already_linked`；修改 `HandleStaleVerification` 的署名分支。
6. 前端：改解码器和提示文案，`already_linked`、`stale` 不显示撤销按钮。
7. 规范：在 `.trellis/spec/backend/curation-contracts.md` 署名提案一节补上前提规则、两种结案结果和清扫时机。

允许修改的范围：上面列出的文件、`frontend/src/features/governance/`、i18n 消息文件、规范文件。

实现代理的验证命令：

- `cd backend && mise exec -- go build ./... && mise exec -- go vet ./internal/curation/...`
- `cd backend && mise exec -- go test ./internal/curation/... ./internal/app -run '^TestPackageDependencyDirections$|^TestStewardAPIRouteCoverage$' -count=1`
- `cd frontend && npm run typecheck && npm run lint`

## 测试代理

集成用例新建在 `backend/internal/app/verification_superseded_integration_test.go`，只用合成数据：

- A1：搁置项，A 对应到同一 MBID，清扫后为 `already_linked`，提案为 `accepted`，生成合并排查项；
- A2：A 对应到其他 MBID，或 A 被合并、提案为 `stale`，清扫后为 `stale`；
- A3：依据有效的项和 `in_progress` 的项不受影响；
- A4：HTTP 人工判定返回 200 和对应 `resolution`，不带 `operation_id`，重发结果一致；
- A5：模型 `submit_verification` 遇到同一 MBID 时返回 `already_linked`，没有 `nothing_to_apply`。

前端测试：

- 改 `features/governance/api/decoders.test.ts`；
- 加 pane 的提示用例；
- 先用 `grep -rln 'apSame\|resolution' frontend/src/features/governance` 找出写死期望的测试。

测试代理的验证命令：

- `ROOMUSIC_TEST_RUN='^TestPostgreSQL(VerificationSuperseded|VerificationDecisionHTTP|StewardReviewVerificationDecision|CurationRedoUnsettled|CurationRejudge)' ./scripts/test-integration.sh`。名字以实际文件为准，模型核对相邻用例按 `grep -l submit_verification backend/internal/app/*_integration_test.go` 选取。
- `cd frontend && npx vitest run src/features/governance && npm run typecheck`

## 合入前（主代理）

- 审阅 diff，检查有无越界改动，再合并到 `main`。
- 跑 `go build ./...` 和依赖门禁 `TestPackageDependencyDirections`。
- `internal/curation` 整包单元测试已由实现代理跑过，合并没有冲突的话不再重跑。
- 推送前不跑全量测试。

## 回退点

- 只有一个提交，可以直接还原；不涉及迁移。
