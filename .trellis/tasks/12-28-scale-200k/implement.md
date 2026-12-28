# 整体安排

## 阶段

1. **审查**（只读）：七路领域审查，同时最多 3 个代理，报告在 `temp/scale-review-20261228/reports/`。
   - 第一批：db-schema、catalog-read、scan-io；
   - 第二批：subsonic-personal、curation-queues、frontend（`brief-round2.md`）；
   - 第三批：governance-ops、runtime-bg（`brief-round3.md`）。
   每份报告由主代理逐条读代码核实，收进 `temp/scale-review-20261228/backlog.md`（编号、级别、模块、是否改行为、核实结论）。
2. **分批实现**：按模块把待办分成子任务（见下表，随审查补充），每个子任务一个实现代理、一个测试代理，主代理审阅后合入集成分支。
   审查与实现可以交错：第一批报告核实后就开始第一批实现，后两批审查在空位里跑。
3. **合入**：集成分支攒够几个子任务就推远程跑 CI；全过后合入 main 并推送。不发版、不部署。
4. **下一轮**：合入后回到待办，按“影响面大、改法清楚”的次序继续；待办清空或剩下的都属于收益小、要深挖的项时，写交付报告收尾。

## 分支与工作目录

- 集成分支 `qlqqs/scale-200k`，从 main 开，Orca 工作目录。规划文档先提交在它上面。
- 子任务分支 `qlqqs/scale-200k-<简称>`，从集成分支开，Orca 工作目录（`orca worktree create --repo path:<主仓库> --branch <分支> --base-branch qlqqs/scale-200k --setup skip --name <显示名>`）。
- 子代理用 Orca 启动 Claude：`--agent claude --model claude-opus-5-6 --effort high --surface terminal`。
- 同时运行的子代理最多 3 个（审查代理、实现代理、测试代理合计），多的排队。

## 迁移编号

- 下一个空号是 0196。需要迁移的子任务在 prd 里写“迁移号待合入时定”，实现时先用 0196 起的临时号；合入集成分支时按合入次序改成连续号，并同步回退用例的 `rollbackFixtures` 与写死迁移号的样本。
- 每次只让一个在途子任务带迁移最省事；两个以上同时带迁移时，后合入的一方改号。

## 子任务

| 简称 | 内容 | 状态 |
| --- | --- | --- |
| （审查后填写） | | |

## 每个子任务怎么收

1. 实现代理完成后，主代理读全部改动，对照 prd 和规范审阅，看有没有越界改动、有没有改变结果。
2. 发回修改时只要求重跑受影响的包和用例。
3. 测试代理补用例、修因有意变化而失败的旧用例。
4. 主代理提交并合入集成分支。合并时自动合并了同一文件的，只跑这些文件影响到的用例。

## 合入 main 前

- 依赖门禁：`go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1`。
- `python3 scripts/check-specs.py`；改了前端的跑 `npm run typecheck` 和契约测试。
- 推集成分支跑 CI（`gh workflow run ci.yml --ref qlqqs/scale-200k`），用 `temp/scale-review-20261228/ci-wait.sh <运行编号>` 低频等待，每次 `gh` 带 `timeout 60`。
- 推 main 前 `git log --oneline origin/main..HEAD` 核对会一起推上去的提交；主仓库合入前给其他会话发消息。
- 合入后删除已合入的子任务分支和工作目录。

## 回退

- 每个子任务单独可回退：不带迁移的直接回到旧版本；带迁移的回退见各子任务 implement。
- 所有改动都不改变已存数据的含义，旧版本能读新版本写入的数据（带迁移的子任务另行说明）。
