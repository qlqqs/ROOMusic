# 整体安排

## 分支与工作目录

集成分支 `qlqqs/review-1228` 从 main 开，规划文档先提交在它上面。子任务分支名是集成分支名加简称（`qlqqs/review-1228-identify` 等），都从它开，做完合回来。工作目录用 Orca 建，子代理也从那里启动。

| 顺序 | 谁做 | 子任务 | 说明 |
| --- | --- | --- | --- |
| 1 | 实现代理甲、乙、丙 | 识别、扫描、模型 | 并行，互不等待 |
| 2 | 测试代理（各一个，不是原实现代理） | 同上 | 每个实现经主代理审阅后开始 |
| 3 | 实现代理，随后测试代理 | 调度 | “识别”合入集成分支后开始 |
| 4 | 实现代理，随后测试代理 | 看得见（后端） | “调度”“扫描”合入后开始 |
| 4 | 主代理 | 看得见（前端、管家说明） | 后端接口定下来后并行 |
| 2 | 实现代理，随后测试代理 | 收尾 | 有空位就开始，与其他任务并行；重叠处见下表 |
| 5 | 主代理 | 整体核对 | 跨任务用例、门禁、推分支跑 CI |

同时运行的子代理最多 3 个，多的排队。

## 会撞到一起的文件

| 文件 | 子任务 | 处理 |
| --- | --- | --- |
| `curation/program/pass.go`、`program/name_verification.go`、`program/queue_projection.go` | 识别、调度 | 调度等识别合入 |
| `curation/unlisted.go`、`curation/redo_stages.go` | 扫描、模型、看得见 | 扫描先合入；模型只改修正范围的剩余数 |
| `curation/work_states.go`、`stewardtools/verification.go`、`curation/release_merge*.go` | 模型、调度 | 调度等模型合入 |
| `curation/artist_link.go` | 调度、收尾 | 分函数：调度只改 `applyArtistLink`（登记受影响的发行），收尾只改 `writeArtistLinks` 以后和撤销 |
| `catalog/ingest/staging.go` | 扫描（38–92 行）、模型（278–320 行） | 不重叠，合并时核对 |
| `curation-identification-contracts.md` | 识别、调度、收尾 | 按合入次序改；收尾要改的第 93 行由主代理合并时改 |

## 集成分支的起点

2026-12-24 另一个会话留在主目录、已测试通过的巡检修复，经用户同意作为集成分支的第一个提交：匹配名巡检只选至少有一首在场曲目的专辑（`curation/program/name_verification.go`，连同用例和一句合同）。它是报告第 26 条的一半，剩下的由“调度”接着做。

## 每个子任务怎么收

1. 实现代理完成后，主代理读全部改动，对照 prd、design 和规范审阅，看有没有越界改动。
2. 发回修改时只要求重跑受影响的包和用例。
3. 测试代理补用例；复现用例改成断言正确行为后换正式名字，不留 `zz_review_`。
4. 主代理提交并合入集成分支。合并时自动合并了同一文件的，只跑这些文件影响到的用例。

## 整体核对

- 依赖门禁：`go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1`。
- `python3 scripts/check-specs.py`、前端 `npm run typecheck` 和契约测试。
- 跨任务验收的三条集成用例。
- 推集成分支跑一次 CI：每 2–3 分钟用 `gh run view --json status,conclusion` 看一次。
- 独立看一遍全部改动：旧代码删干净没有，规则是不是只在一处。
- 收尾：归档任务、写日志、更新记忆、删除分支与工作目录。

## 回退

全部不带迁移。整体回退就是回到旧版本，已写入的结论、修正和操作记录旧代码都能读；各子任务的细节见各自的 implement。
