# 执行计划

分工：后端实现 astra，测试 sol（另一代理），前端与技能文字由主代理，主代理审阅、提交、合并、部署。工作树 `task/conflict-resolution`（基于 main，含 apicontract 取值修复）。

## 顺序

1. **后端（astra）**
   - 迁移 0126 `curation_match_dismissals` 与 down；操作类型、Kind 与撤销。
   - `match-dismissal`、`external-match/preview`、`external-match` 三个 HTTP 入口；`MatchConflicts` 的 `state` 与 `summary.dismissed`。
   - `needsWork` / 规则升级跳过生效的不对应。
   - 管家接口工具 `dismiss_match_conflict`、`list_conflicts.state`（enum 来自 `apicontract`）。
   - 规范：`.trellis/spec/backend/curation-contracts.md` §2.4、§2.6、§3.3 与端点表；`steward-runtime-contracts.md` 工具登记。
2. **测试（sol，与 1 并行写，等实现落盘后运行）**
   - 合成数据：冲突 → 不对应 → 离开列表、进入 `state=dismissed`；撤销后回到列表。
   - 快照或文件摘要不一致 → `item_stale`；同键回放。
   - 生效时规则升级、`next_attempt_at` 到期不重查；文件摘要变化后重新识别。
   - `external-match` 同组两版本 → 组级；预览层级正确；撤销恢复冲突。
   - 迁移往返。
3. **管家技能（主代理）**：改 `backend/internal/steward/skills/admin-queues.md` 外部匹配第 3 步为三档。
4. **前端（主代理）**：API 解码与 hooks、`ConflictDetail` 按组对应与确认不对应、已忽略切换与撤销；元数据页字段行铅笔（发行字段定位编辑发行信息、曲目字段定位编辑曲目）与页头常驻；前端规范同步；改动文件的单测。R6 不依赖后端，可先做。
5. **合入与上线**（连同 ef20f31f、c1853365、367ceacc）：依赖门禁、改动包整包单测、前端类型检查与改动用例；部署后用《13 Reasons Why》走一遍管家流程，并在页面只读核对。

## 验证命令

```sh
cd backend
mise exec -- go build ./...
mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1
mise exec -- go test ./internal/curation/... ./internal/steward/apitools ./internal/operations/... -count=1
export ROOMUSIC_TEST_RUN='<新增集成用例正则>'
mise exec -- go test ./internal/curation/program ./internal/platform/postgres -run "$ROOMUSIC_TEST_RUN" -count=1 -timeout 20m
cd ../frontend
mise exec -- npm run typecheck
mise exec -- npx vitest run src/features/curation
```

## 风险点

- `needsWork` 的跳过条件改错会让冲突永不重查或照常重查：用文件摘要变化与规则升级两条用例卡住。
- `SelectExternal` 在冲突发行上的行为：确认它不要求 `selection` 为空以外的冲突状态，必要时在实现报告中说明。
