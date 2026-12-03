# 实施计划：整理链接入插件音乐源

需求见 [prd.md](prd.md)，设计见 [design.md](design.md)。各子任务的逐步清单在各自的 `implement.md`。

## 1. 顺序

```text
X0（文档，主代理）
 ├─ S 小修 ─────────────┐
 ├─ O 来源先后 ─────────┤ 三者可并行
 └─ A ABI 扩展 ─────────┘
      ├─ I 插件识别 ──→ M 资源与管家 ──┐
      └─ T iTunes 插件（构建与离线自测）─┴─→ 部署本机生产 → T 生产验收
```

- S、O、A 互不依赖，可以并行。
- I 依赖 A；M 依赖 A 与 I。
- T 的插件本身只依赖 A；生产验收要等 I、M 部署。
- O 合入前，插件之间按安装顺序；O 合入后由 I、M 的取用处读先后表。如果 I、M 先合入，O 负责把它们的插件先后改为读表。

## 2. X0：决策文档（主代理，批准规划后第一步）

- [ ] 写 `docs/architecture/adr/0012-plugin-sources-in-curation.md`：
  - 列 D1–D12 与依据；
  - 修订 ADR 0007 决策表中“发行与录音匹配类插件另议”一条；
  - 修订 ADR 0009 第 4.2 节（识别顺序加插件一步）与第 4.6 节（各来源的结论）；
  - ADR 0006 第 7 节的强证据定义不变，按 D1 写明插件对应不在其内。
- [ ] 在 ADR 0007、0009 被修订处注明并指向 0012。
- [ ] 更新 `docs/architecture/architecture-decisions.md` 的 ADR 索引。
- [ ] 合同文档（插件、整理、来源）由各子任务随实现更新，X0 不预写。

## 3. 每个子任务的通用流程

1. **工作目录**：用 `orca worktree create --repo path:<主仓库> --branch task/<slug> --base-branch main --setup skip` 建。
   - 派出后用 `git log --oneline -1` 核对基线。
   - 本地 main 领先远端时，确认已带 `--base-branch main`。
2. **派活**：

   | 内容 | 谁做 |
   |---|---|
   | I、M 的后端实现 | Codex `gpt-6.2-astra`（high） |
   | A、S、O、T 的后端实现 | Codex `gpt-6.2-sol`（high） |
   | 测试 | 另一个 Codex 子代理，与实现分开 |
   | 前端 | 主代理 |

   - 前端改动：S 的清单解码，O 的排序界面，I 的进度行与平台标签，M 的问题类别。
   - 派活说明开头写：`Active task: <子任务路径>`，加上“你是已授权的子代理，不创建 Trellis 任务、不询问，直接执行”。
   - 派活说明写明：允许修改的目录、规范与任务文档路径、验证命令；不提交 Git。
3. **验收**：
   - 审阅改动，检查有无越界；
   - 沿用子代理已跑过的验证结果，不复跑；
   - 合并后在合并结果上跑 `go build ./...`、依赖门禁、改动包整包单测。
4. **合入**：
   - 合入、录样本、构建前，用 SendMessage 通知共用主仓库的会话，等对方回复；
   - 迁移号取 main 当前值加一，同步诊断样本的 `migration_version`。

## 4. 验证命令（范围上限，按改动收窄）

```bash
# 改动包单测（不连库），例
(cd backend && mise exec -- go test ./internal/plugins/... ./internal/sources/...)
# 定向集成用例，用 ROOMUSIC_TEST_RUN 收窄到本子任务新增或改动的用例名
ROOMUSIC_TEST_RUN='<用例名正则>' ./scripts/test-integration.sh
# 依赖门禁（合入前在合并结果上）
(cd backend && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1)
# 接口样本与前端契约（有新接口或新取值时）
(cd frontend && mise exec -- npx vitest run src/test/api-contract.test.ts)
# 前端只跑改动文件对应的测试
(cd frontend && mise exec -- npx vitest run <改动的测试文件>)
```

- 不跑整套集成测试、整树单测、前端全套。
- 需要扩大范围时，先向用户说明理由和预计耗时。

## 5. 回退点

| 子任务 | 怎么回退 |
|---|---|
| A | 回退提交即可。新能力没人调用时无副作用；旧能力只多了可选字段 |
| I | 回退提交，迁移按回退 SQL 回退。已写入的插件数据先按来源整批撤销，再降级 |
| M | 回退提交。`plugin_unverified` 问题行随迁移回退删除 |
| O | 回退提交，删表；取值回到默认先后 |
| S、T | 回退提交即可 |

## 6. 跨子任务的最终检查（父任务）

- [ ] 按 prd 验收 1–8 逐条对照：各子任务的定向集成用例覆盖到，或在合并后的 main 上补跑一个端到端定向用例。
- [ ] 部署到本机生产，按本机生产升级步骤：用 CI 镜像，升级前备份数据库，部署前核对 AcoustID 应用密钥。
- [ ] 按 prd 验收 9 做 iTunes 生产验收，只报数字，定向样本逐张对照显示。
- [ ] 更新 spec，按 Trellis 第 3.3 步。
