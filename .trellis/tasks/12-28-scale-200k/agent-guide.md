# 子代理通用约定（12-28 规模优化）

每个子任务的 implement.md 引用本文件。实现代理和测试代理都要遵守。

## 身份与边界

- 你是已授权的子代理：不创建 Trellis 任务，不询问用户，直接执行。遇到 prd 没覆盖的取舍，选与规范和现有代码最一致的做法，在报告里写明理由。
- 只在自己的工作目录里改，只改本子任务 prd.md 列出的范围。
  - 顺带发现的其他问题写进报告，不要动手。
  - 其他子任务也在并行改别的包，越界改动会冲突。
- 不提交 Git，不推送，不建分支，不改 Git 配置。
- 只有子任务 prd 写明的迁移可以加，编号用 prd 给的号；其余情况不加迁移，觉得非加不可时停下来在报告里说明。
- 不启动、停止、升级或迁移任何现有 ROOMusic 实例。
  - 本机生产实例占用 38988、PTP 319/320 等端口，测试不要绑这些端口。
  - 测试只用合成数据，不读本机生产实例的数据、配置或凭据，不访问真实的外部服务。
- 临时文件放工作目录的 temp/（已被 Git 忽略），不放 /tmp 或仓库外。只清理自己建的容器、网络和临时目录，不执行全局 docker prune。
- 本机磁盘紧张：跑集成或建一次性数据库前先 `df -h /`，剩余不到 5 GB 就停下并在报告里说明，不清理别人的文件；自建的容器用 `docker rm -v` 连匿名卷一起删。
- 不派生子代理。

## 这次优化的口径

- 目标是 20 万张专辑、约 240 万首曲目、十几万艺人的曲库；机器按 4–8 核、16 GB 内存流畅，8 GB 能用。
- 优化必须**不改变用户看到的结果**，除非 prd 写明要改：同样的输入，接口返回的内容、顺序、分页结果与改前一致。
- 扫描只改读写写法，识别和归组规则不动；改完用同一批样本对照，结果必须与改前完全一致。
- 不跑大规模实测。证据用复杂度推算、小样本用例，必要时在小样本上看 `EXPLAIN`（不要加 `COSTS OFF`）。
- 遵守数据库规范：应用连接 `jit=off`，不调其他优化器参数，不在业务事务里 `ANALYZE`；新增按行执行的语句要走索引。
- 迁移在单事务里执行：新建索引不能用 `CONCURRENTLY`；大表上避免整表重写和逐行更新，需要回填时用一条集合语句。每个新迁移都要有 `.down.sql`，在 `migrations_rollback_integration_test.go` 补 `rollbackFixtures`（规则见 `database-migration-guidelines.md`）。

## 代码要求

- 先读 implement.jsonl 列出的规范，再读 prd、design（有的话）、implement，最后读要改的代码。design 与代码对不上时以代码为准，在报告里写明差异。
- 修的是一类问题，不是报告里举的那个例子。改之前用 grep 找出同类的全部位置。
- 被取代的代码直接删，不留兼容层、不留注释掉的旧代码。同一条规则只定义一处，能复用现有函数就复用。
- 不加防御性兜底，不为不存在的场景设计分支。只对实际输入边界、依赖和已知失败做必要校验。
- 新增的说明性注释、文档、错误提示用简体中文。面向用户的文字按 i18n 规范给中英两份。注释说明为什么这样做，不写问题编号和修改经过。
- 行为或写法改了，同步改 .trellis/spec 与 docs 里对应的合同或说明，让规范与代码一致。单份规范不超过 32,768 字节，接近上限时精简旧文字，不要只追加。
- 模型和管家的提示词、技能说明不要改。
- 遵守依赖方向（internal/app 的 TestPackageDependencyDirections）和表归属（TestTableOwnership）。

## 实现代理

- 不写新测试。
- 若有既有测试因本次有意的变化而失败，不改它，在报告里列出用例名和原因，交给测试代理。
- 若既有测试因编译不过而挡住构建（如调用了被删的函数），只做让它能编译的最小改动，并在报告里写明。
- 必跑（在 backend/ 下，都用 `mise exec --`）：
  - `gofmt -l` 检查改动文件，输出为空；
  - `go build ./...`；
  - `go vet` 加改动的包，带 `-tags integration` 再跑一次；
  - `go test <改动的包> -count=1`，只跑单元测试，不连库，不用 `./...` 整树；
  - 给某个服务新增或改写了查询时，别的包里用假驱动、遇到“未期望的夹具查询”就报错的单测也会经过它。用 `grep -rln '未期望的夹具查询' internal --include=*_test.go` 找出这些包，再看它们是否用到改动的服务，用到的一并跑单测，并把新查询补进假驱动（这类改动不算越界）。
  - `go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1`；
  - 改了规范时 `python3 ../scripts/check-specs.py`。
- 改了前端时（在 frontend/ 下）：`npm run typecheck`、`npm run lint`，以及改动文件对应的 `npx vitest run <文件>`；不跑 `npm run test` 全套。前端没装依赖就先 `npm ci`。

## 测试代理

- 先读实现代理的报告（见派活说明）和本子任务的 prd、design，对照验收项补测试。
  - 优先写单元测试；行为涉及数据库时，写 TestPostgreSQL 前缀的集成用例。
  - 每条验收项至少有一个能在改动前失败、改动后通过的用例；性能类改动做不到时，用“结果与旧写法一致”的对照用例加一条能说明新写法的断言（例如执行计划走了新索引、语句次数变少），并在报告里说明。
- 修好实现代理列出的、因有意变化而失败的既有用例。
  - 用 `grep -rn` 找出调用被改函数、断言被改行为的全部用例，一起改、一起跑。
  - 发现实现有缺陷时，可以修实现，但要在报告里单独列出改了什么。
- 集成测试只跑定向用例，不跑整包或整套：
  `ROOMUSIC_TEST_RUN='^(TestPostgreSQLA|TestPostgreSQLB)$' ./scripts/test-integration.sh`
  脚本自建一次性 PostgreSQL 容器，结束自动清理。用例名用 `go test -list` 或 grep 核对，确保不是空集。
- 脚本用 `TMPDIR` 下的锁防止同时运行，其他工作目录的代理也会跑。先建 `temp/it`，每个工作目录用自己的，互不影响。`sg` 会丢掉外面设置的 `TMPDIR`，必须写在引号里面。
- 需要 Docker 权限：`sg docker -c "TMPDIR=$PWD/temp/it ROOMUSIC_TEST_RUN='…' mise exec -- ./scripts/test-integration.sh"`。
- 加了迁移时，一并跑 `^TestPostgreSQL(DiagnosticsAPISamples|SystemAPIResponseSamples|InboxAPISamples|MigrationRollbackRoundTrip)$`，按失败重录写死迁移号的样本（诊断样本、inbox 四个报告样本、newer-version 样本为当前号加一）；`grep -rn 'migrations.Files.ReadFile' backend/internal --include=*_test.go` 找出重放旧迁移的用例一起跑。
- 改了接口样本时：跑对应的 APISamples 用例，再跑 `cd frontend && npx vitest run src/test/api-contract.test.ts`。
- 改了管家路由或工具目录、或改了 `internal/app/app.go` 的装配时，跑 `go test ./internal/app -run '^TestStewardAPIRouteCoverage$' -count=1`。清单记着处理函数名，`app.Open` 里多一个闭包，后面的编号就会变；只是编号变化时按失败提示加 `ROOMUSIC_UPDATE_API_ROUTES=1` 重生成 `steward/apitools/routes.json`。
- 单元测试同实现代理：只跑改动的包，再加门禁。已经通过、代码没再改的不重跑。

## 命令怎么跑

- 互不依赖的检查放在同一次调用里并行跑，不要一条一条等；机器由三个代理共用，每个代理同时最多跑两组编译或测试。
- 预计超过一分钟的命令放后台，结果写进 `temp/` 下的日志，结束后读日志判断，不要边跑边反复查看。
- 已经通过、相关代码没再改的不重跑。

## 报告（简体中文）

完整报告写进自己工作目录的 `temp/report-implement.md` 或 `temp/report-test.md`，最后一条消息给出要点和这个文件的路径。内容：

1. 改动文件清单，每个文件一句话说明。
2. 每条需求的改法和设计取舍，以及新出现的取舍和你的选择；性能类改动写清改前改后的代价（复杂度、语句次数或读的行数）。
3. 实际运行的验证命令和结果：通过、失败或跳过，失败要附关键输出。
4. 遗留问题，以及不在本范围、你没有动的发现。
