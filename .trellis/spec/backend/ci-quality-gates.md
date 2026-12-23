# 部署合同：CI 质量门禁

> 从[部署环境与 CI 合同](./deployment-environment-contracts.md)拆出，章节编号不变。

### CI 质量门禁

- `.github/workflows/ci.yml` 在 Pull Request、推送到 `main` 和手动触发时运行，权限
  固定为 `contents: read`，同一分支的新运行会取消旧运行。
- 所有工作流的 `uses:` 固定到完整提交 SHA，并以 `# vX.Y.Z` 注明版本（2026-12-20）。`.github/dependabot.yml` 每周检查 github-actions、gomod（`backend/`）、npm（`frontend/`）、docker（`deploy/production`、`deploy/models`）与 docker-compose（根目录、`deploy/production`），同生态的小版本与补丁版本合成一个 PR；镜像大版本（如 PostgreSQL）不由它提。Go、Node 镜像和 `@types/node` 大版本要跟 `.mise.toml` 一起改，只在本机构建的 `roomusic-squeezelite` 在 Docker Hub 上查不到，都在配置里排除。钉死的 PostgreSQL 镜像还出现在 `scripts/pg-client-pinned.sh` 等处，Compose 的 PR 合入前要同步，CI 的一致性检查会拦住漏改。
- 工作流使用 `.mise.toml` 中的 Go `1.26.12` 和 Node.js `24.22.1`。后端门禁从
  `backend/` module 运行 `gofmt`、`go test -race`（覆盖普通 `go test`，不再单跑）、`go vet` 和 `go build`；
  `Backend analysis` 作业并行运行 `staticcheck` 与 `govulncheck`，版本写在工作流里。`staticcheck` 的提示须为零，关掉的检查和理由在 `backend/staticcheck.conf`；
  `govulncheck` 依赖在线漏洞库，新公布的漏洞会让无关的改动也失败，发现后升级依赖；
  前端作业使用 `frontend/package-lock.json` 依次执行 `npm ci`、lint、typecheck、`npm run test`
  （Vitest）与 `npm run build`，没有“入口缺失”分支。
- e2e 是独立的 3 片矩阵 job（`End-to-end (i/3)`）：`npx playwright install --with-deps chromium` 后运行
  `npm run test:e2e -- --shard=i/3`（对生产构建的浏览器冒烟、无障碍与响应式检查，失败时按分片上传报告）。
  配置检查 job（`Configuration checks`）逐个执行 `bash -n` 检查 `scripts/*.sh` 与 `deploy/production/*.sh`，校验开发、测试 Compose，运行
  `scripts/check-production-compose.sh`（假值、只解析不启动：必填中文提示、服务与端口、默认与自定义备份目录、无数据卷、无初始化服务及依赖、固定容器名参数、override 子网），
  检查 ffmpeg、Go 与 PostgreSQL 客户端主版本一致性（CI 不构建镜像），运行 `python3 scripts/tests/test_release_check.py`
  与 `git diff --check`。`python3 scripts/check-specs.py` 检查 `.trellis/spec` 单份不超过 32,768 字节，以及仓库里 Markdown 的相对链接指向存在的文件和标题；
  `bash scripts/playback-e2e-isolation.test.sh` 核对真实播放测试的隔离判断。集成是 10 片矩阵 job（`PostgreSQL integration (i/10)`），各自以 `ROOMUSIC_TEST_SHARD=i/10` 运行
  `./scripts/test-integration.sh`（每个包时限 40 分钟，job 45 分钟）：脚本用 `go test -list` 列出匹配的顶层测试，按名字排序后轮流分片，
  每片独占一个 PostgreSQL；各测试本来就使用自己的 schema 或数据库，API 样本也只核对本测试产出的部分，所以分片不改变结果。该脚本先经 `scripts/ffmpeg-pinned.sh`、`scripts/fpcalc-pinned.sh` 取出固定版本的 ffmpeg 与 fpcalc（`ROOMUSIC_TEST_FFMPEG`、`ROOMUSIC_TEST_FPCALC`；取不到即失败，
  派生用例不得静默跳过），真实启动 PostgreSQL 18（一次性测试库关闭 `fsync`、`synchronous_commit` 与 `full_page_writes`）并运行 `TestPostgreSQL|TestFFmpeg`，结束时清理专用容器和数据卷。
  真实播放 job 运行 `./scripts/playback-e2e.sh`，同样经该脚本取得同一个 ffmpeg。
- **API 响应样本**：集成测试 `TestPostgreSQLAPIResponseSamples`（`backend/internal/app/api_samples_integration_test.go`）
  经真实 handler 走固定流程，把响应写成 `backend/internal/app/testdata/api-samples/` 下的 JSON 样本（只含状态码与响应体）：
  UUID 与时间戳规范化为固定值、请求 ID 固定、按键排序。默认**逐字比较**，不一致或目录里有本次没有产出的文件都失败；
  确认是有意的合同变更后用 `ROOMUSIC_UPDATE_API_SAMPLES=1 ./scripts/test-integration.sh` 重写（会删除多余文件），并同步前端
  decoder。样本由集成作业把关漂移，前端作业读取它们（`frontend/src/test/api-contract.test.ts`，Playwright 的受控响应也取自样本）。
  测试断言样本不含登记根目录的绝对路径、临时目录前缀、`password`、`roomusic_session`、会话令牌与测试密码；扫描素材是临时目录里的
  合成文件，不读取真实音乐。
- CI 不启动或依赖 Redis/Meilisearch，不读取生产 `.env.prod`，也不使用真实音乐目录。普通
  测试因未设置 `ROOMUSIC_TEST_DATABASE_URL` 而跳过时，不得被视为 PostgreSQL 集成门禁
  通过。


## 外部接口 mock 地址

所有环境均可设置 `ROOMUSIC_UPSTREAM_MOCK_URL`。值为带主机的 HTTP(S) 绝对基础地址，可带路径前缀，不能含凭据、查询或片段。
加载时检查协议、主机与有效端口，地址无效则启动失败。空值沿用官方外部源及 Tavily 的公网出站策略。
启用后启动日志以 WARN 记录 `sources.mock.enabled` 和目标地址。仅四个外部音乐源与 Tavily 增加这个主机与有效端口的放行项；
CAA 的重定向同时接受该目标，成员端点放行名单和网页抓取策略照常。运行方式见 [开发环境](../../../docs/development-environment.md#外部接口-mock)。
