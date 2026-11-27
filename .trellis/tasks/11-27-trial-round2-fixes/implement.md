# 真机试用第二轮问题修复：执行计划

## 分工

- 用 Orca 编排（`orchestration` skill）：一次 Run，七条线各一个实现任务和一个测试任务；测试任务依赖同线实现任务完成。
- 实现代理：A、B、D、E、F 用 `gpt-6.2-astra`（high）；C、G 用 `gpt-6.2-sol`（high）。
- 测试代理：`gpt-6.2-sol`（high），与实现代理分开，只写测试、不改实现；发现实现缺陷时报告给主代理，不自行修。
- 工作目录：`orca worktree create --repo path:<主仓库> --branch fix/r2-<线> --base-branch main --setup skip`。
- 派活说明开头写 `Active task: .trellis/tasks/11-27-trial-round2-fixes` 和“你是已授权的子代理，不创建 Trellis 任务、不询问，直接执行”。写明允许修改的目录、`prd.md` 与 `design.md` 中本线的条目、相关规格、验证命令；不允许提交 Git。

## 各线范围与验证

| 线 | 允许修改 | 规格 | 实现后验证（本线代理执行） |
| --- | --- | --- | --- |
| A | `backend/internal/library/`（扫描、监视、协调）、`backend/internal/catalog/ingest/`（身份、持久化、清理）、`backend/internal/catalog/internal/releasesql/`（缺失计数）、相关迁移 | `library-scan-pipeline.md`、`library-scan-checks.md`、`library-scan-incremental.md`、`scan-coordination-contracts.md`、`claim-contracts.md`、`personal-contracts.md` | `go test ./internal/library/... ./internal/catalog/...`；`ROOMUSIC_TEST_RUN='TestPostgreSQL.*(Scan|Identity|Claim|Missing|Watch)' ./scripts/test-integration.sh` |
| B | `backend/internal/library/parser/`、`backend/internal/library/scanner.go` 的日志识别与诊断、`frontend/src/features/catalog/components/release-media.tsx` 的 CUE 标记 | `library-scan-tags.md`、`library-scan-contracts.md`、`library-scan-incremental.md` | `go test ./internal/library/...`；前端 `npm run lint && npm run typecheck && npx vitest run src/features/catalog` |
| C | `backend/internal/catalog/ingest/`（目录字段、年份、艺人分布）、`backend/internal/library/scanner.go` 的 CATALOG 与封面挑选 | `library-scan-grouping.md`、`library-scan-tags.md` | `go test ./internal/catalog/ingest/... ./internal/library/...`；`ROOMUSIC_TEST_RUN='TestPostgreSQL.*(Folder|Artwork|Field|Grouping)' ./scripts/test-integration.sh` |
| D | `backend/internal/curation/`（含 `program/`、`model/`）、`backend/internal/app/` 的接口注册、`frontend/src/features/curation/`、`frontend/src/features/steward/`、相关迁移 | `curation-contracts.md`、`steward-runtime-contracts.md`、`governance-contracts.md` | `go test ./internal/curation/... ./internal/app/...`；`ROOMUSIC_TEST_RUN='TestPostgreSQL(整理|Curation).*' ./scripts/test-integration.sh`（按改动收窄）；前端 lint、typecheck、`npx vitest run src/features/curation src/features/steward src/app` |
| E | `backend/internal/curation/program/`（搜索、快照、结构核对、选择）、`backend/internal/sources/musicbrainz/` 的分页 | `curation-contracts.md`、`sources-contracts.md` | `go test ./internal/curation/program/... ./internal/sources/...`；`ROOMUSIC_TEST_RUN='TestPostgreSQL整理.*(Match|匹配|识别)' ./scripts/test-integration.sh` |
| F | `backend/internal/catalog/`（读取层、artistgraph、governance、textnorm、ingest 署名写入）、`backend/internal/catalog/metadata/`、`backend/internal/subsonic/`、`frontend/src/features/catalog/`、`frontend/src/features/governance/` | `artist-contracts.md`、`catalog-summary-contracts.md`、`search-contracts.md`、`subsonic-contracts.md`、`library-scan-tags.md`、前端 `artist-guidelines.md`、`governance-components.md` | `go test ./internal/catalog/... ./internal/subsonic/...`；`ROOMUSIC_TEST_RUN='TestPostgreSQL.*(Artist|Candidate|Summary|Subsonic)' ./scripts/test-integration.sh`；前端 lint、typecheck、`npx vitest run src/features/catalog src/features/governance` |
| G | `backend/internal/curation/program/enrich_media.go` 及其测试数据 | `lyrics-contracts.md`、`curation-contracts.md` | `go test ./internal/curation/program/...`；`ROOMUSIC_TEST_RUN='TestPostgreSQL.*(Lyrics|歌词)' ./scripts/test-integration.sh` |

命令都在 `backend/`（或 `frontend/`）下用 `mise exec --` 执行。按本仓库测试复用规则：只跑本线改动涉及的包与用例，返工时只重跑失败与受影响的用例。

## 顺序

1. 七条线的实现任务并行派出。
2. 每条线实现完成后，主代理审阅改动范围与验证结果，再派该线测试任务。
3. F3 实现前先交回“两个旧键收敛为一个新键时的合并语义”，主代理确认后继续（`design.md` 线 F）。
4. 合入顺序：A → B → C → D → E → F → G。每次合入后在合并结果上：
   - `cd backend && mise exec -- go build ./... && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`；
   - 对本线改动包跑一次整包单元测试；
   - 自动合并了同一文件时，只跑这些文件涉及的用例；
   - 版本号冲突由后合入的线解决，并更新对应版本测试。
5. 前端在最后一次合入后跑一次 `npm run lint && npm run typecheck && npm run test`。
6. 规格更新随各线合入；全部合入后检查规格之间没有互相矛盾的描述。

## 合入后（需用户授权才执行）

- 本地构建镜像并部署到本机实例前，先确认 AcoustID 应用密钥已在界面补上（`active: true`）；否则按 `local-build-lacks-acoustid-app-key` 记忆处理。
- 部署后核对：
  - A5 是否自动开始扫描；
  - 14 个搁置项是否重开；
  - 7 张 [MP3] 旧冲突是否被新结论取代；
  - 天使之翼等残留是否被清理。

## 回退点

- 每条线独立分支；任一条线验证失败不阻塞其他线合入。
- 合入 `main` 后发现问题，按线回退对应合并提交。
- 实例回退：`.env` 的 `ROOMUSIC_VERSION` 改回上一镜像标签。注意 A3 删除的残留不会恢复，它们本来就没有用户数据。
