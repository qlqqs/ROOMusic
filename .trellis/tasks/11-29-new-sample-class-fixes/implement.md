# 执行计划（父任务：跨子任务编排与合入）

父任务不直接实现，负责编排三个子任务、合入顺序和最终整体验收。各子任务的改动清单、验证命令和回滚点写在各自的 `implement.md`。

## 1. 编排

- 用 Orca 编排（先加载 `orchestration` 技能）：`run-create` 建一次 Run，每个子任务两个工人，实现与测试分开，实现代理不写新测试。

| 任务 | 工人 | 模型 | 依赖 |
| --- | --- | --- | --- |
| A 实现 | `11-29-match-and-progress` | gpt-6.2-astra（high）：识别核心规则 | 无 |
| A 测试 | 同上，补 AC1–AC7 的用例 | gpt-6.2-sol（high） | A 实现 |
| B 实现 | `11-29-checker-and-attention` | gpt-6.2-astra（high）：核对器 + 重新核对机制 + 关注项投影 + 前端分类 | 无 |
| B 测试 | 同上，补 AC1–AC6 | gpt-6.2-sol（high） | B 实现 |
| C 实现 | `11-29-scan-small-fixes` | gpt-6.2-astra（high）：扫描与组织器、封面优先级 | B 实现（`fill_verify.go` 的群星守卫与迁移编号；其余部分可并行） |
| C 测试 | 同上，补 AC1–AC7 | gpt-6.2-sol（high） | C 实现 |
| 前端 | A 的 `video_media_absent` 文案、B 的分类删除 | 主代理 | 对应后端实现 |

- 工作目录：`orca worktree create --repo path:<主仓库> --branch task/<子任务 slug> --base-branch main --setup skip`；派出后 `git log --oneline -1` 核对基线是本地 main 最新提交。
- 派活说明开头写 `Active task: .trellis/tasks/<子任务目录>`，再写“你是已授权的子代理，不创建 Trellis 任务、不询问，直接执行”。写明：允许修改的目录、规范与 PRD/设计路径、工作目录与分支、要执行的验证命令；不提交 Git。Orca 启动的 Codex 没有沙箱，验收时检查有无越界改动。

- 实际派出（2026-11-29，Run `run_c1f489ffbbf4`）：A、B、C 三个实现工人同时开工，各在独立工作目录（`match-and-progress`、`checker-and-attention`、`scan-small-fixes`，基线 4122d978）。C 这一轮不做 `fill_verify.go` 的群星守卫，等 B 合入后再补。迁移编号：B 用 0133、0134，C 用 0135。

## 2. 合入顺序与门禁

1. A、B 先合入本地 main（互不重叠）；C 在 B 合入后基于新 main 合并，可能冲突的只有 `backend/internal/curation/fill_verify.go`、`backend/internal/catalog/metadata/` 和迁移编号。
2. 每个分支合入前在合并结果上跑：
   - 依赖门禁：`cd backend && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`
   - `cd backend && mise exec -- go build ./...`
   - 改动包整包单测（各子任务 `implement.md` 列出的包），子代理已跑且代码未再变的不重跑。
   - 定向集成用例：`ROOMUSIC_TEST_RUN='<用例名>' ./scripts/test-integration.sh`，只跑各子任务列出的用例。
   - 前端只跑改动涉及的测试文件与类型检查（B 子任务）。
3. 新增枚举值或可空字段（如新差异码 `video_media_absent`、介质家族归一）时，接口样本录到会出现这些值的状态。

## 3. 收尾

- 规范同步（Trellis 3.3）：各子任务按实现改写对应合同，父任务核对 AC-P2。
- 每个子任务单独提交；父任务做一次整体复核后归档三子任务与父任务。
- 部署本机生产需用户在选择框里另行授权。授权后：升级前备份；部署非 CI 镜像前核对 AcoustID 应用密钥；升级后用这 14 个真实文件夹按父任务 AC-P3 逐张核对。

## 回滚点

- 每个子任务独立分支、独立提交，可按提交回退。
- A 的 `MatchRuleVersion` 118（歌词规则不升）、B 的 `FillVerifyVersion` 2、C 的 `GroupingVersion` 12 只触发重查、重新核对或重扫。
- B 的两个迁移、C 的一个迁移都带可执行的 down；A 没有迁移。

## 进展记录

- 2026-11-29 三个实现工人都已回报完成。B 的复核空转问题已修；B 的前端分类删除由主代理完成（类型检查通过，12 个测试文件 274 个用例通过）。A、B 的测试工人已派出。
- C 合入前必须处理：0133（B）和 0135（C）都整段重定义了 `catalog_layer_values`。0135 要改成以 0133 的定义为基础（保留 `album_types` 那一行），否则 B 的类型合并会被覆盖。C 等 B 合入 main 后合并 main，修好 0135，补上 R4 守卫（复用 `metadata.PrimaryArtistCounts.MatchesAlbumArtistRoster`），再派测试工人；测试工人同时把 `TestPostgreSQLScanGroupingVersionTenToEleven` 改为 11→12。
