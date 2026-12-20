# scan-fix-deploy 实现报告（实现代理，2026-12-20）

工作目录 `scan-deploy`，分支 `fix/scan-deploy`。未提交 Git。

## 1. 改动文件

| 文件 | 说明 |
| --- | --- |
| `deploy/production/entrypoint` | PUID≠0 改用 setpriv 降权，带 inheritable 与 ambient 的 net_bind_service。data 按标记文件 `/data/.roomusic-owner` 决定是否递归改属主，backups 每次都查 |
| `deploy/production/Dockerfile` | 删除 `caps` 阶段（setcap/getcap）；apk 的 su-exec 换成 setpriv；PG 注释里的镜像串改为 18.7 |
| `backend/internal/ptp/capability_linux.go`、`capability_other.go`、`capability_linux_test.go` | 删除（raiseBindCapability 已无作用，见 R3） |
| `backend/internal/ptp/service.go` | 删除对 raiseBindCapability 的调用（为编译所需的最小改动） |
| `backend/cmd/roomusic/startup.go`（新） | 启动处理器 startupHandler（阶段值与处理器都原子切换）、说明页、listenHTTP |
| `backend/cmd/roomusic/main.go` | runServer 先监听再进入 withDatabase；serve 按阶段更新、完成后切换处理器 |
| `backend/internal/platform/config/config.go` | `configuredAddress` 改为导出的 `HTTPAddress()`（超出 prd 范围的一处改名，理由见 R4） |
| `deploy/fnos/cmd/main` | `ready`（/readyz）改为 `live`（/healthz）；start 等存活，status 看存活 |
| `.github/workflows/{ci,fnos,models,release}.yml` | 所有 `uses:` 固定到 SHA 并注明版本；fnos 新增 `image` 输入、按 tag 检出、binfmt 固定摘要；release 的 merge 作业输出清单摘要，fnos 调用只显式传两个密钥 |
| `.github/dependabot.yml`（新） | 五个生态，每周一次，同生态的小版本和补丁版本分组；docker 与 docker-compose 忽略大版本 |
| `scripts/build-fnos-fpk.sh` | 默认镜像改为 `ghcr.io/qlqqs/roomusic:<版本>`；签名时要求 `FNOS_SOURCE_IMAGE` 带 `@sha256:` |
| `compose.dev.yaml`、`compose.test.yaml`、`deploy/production/compose.external-db.yaml`、`scripts/pg-client-pinned.sh`、`scripts/slimproto/compose.yaml`、`scripts/airplay/compose.yaml`、`deploy/smoke/compose.yaml` | PG 镜像统一为 `postgres:18.7-alpine3.23@sha256:339a86bf…59d5` |
| `compose.prod.yaml`、`deploy/production/compose.external-db.yaml`、`deploy/nas/compose.yaml` | 删除 `ROOMUSIC_MEDIA_CACHE_MAX_MIB`，新增转发 `ROOMUSIC_AUDIO_ANALYSIS`（默认 on，NAS 写 "on"） |
| `.env.dev.example`、`.env.prod.example` | 删除 MEDIA_CACHE 项；prod 示例加 `ROOMUSIC_AUDIO_ANALYSIS` 注释 |
| `deploy/smoke/compose.yaml`、`scripts/real-library-smoke.sh` | 删除 9 个后端不读的变量，以及生成其中 3 个值的 env 行 |
| `scripts/dev.sh` | 后端经 setsid 运行，停止时 TERM 整个进程组并等整组退出 |
| `.github/pull_request_template.md` | CLA 链接改为绝对地址并带锚点 |
| `README.md`、`docs/install-nas.md`、`deploy/production/README.md`、`docs/development-environment.md` | 入口名改为“目录与扫描”；319/320 一行改写；PUID 下立即备份加 `-u`；端口改法分两种方式；健康检查说明；dev.sh 说明 |
| `.trellis/spec/backend/deployment-environment-contracts.md`、`core0-runtime-contracts.md` | 降权、文件能力、改属主、先监听后迁移、飞牛 start/status、打包取镜像、发布流程、Actions 固定、Dependabot、AUDIO_ANALYSIS 转发、dev.sh |

## 2. 各需求的改法与取舍

### R3 PUID≠0 保留低端口能力

- 入口：`exec setpriv --reuid="$PUID" --regid="$PGID" --clear-groups --inh-caps=-all,+net_bind_service --ambient-caps=-all,+net_bind_service -- /app/roomusic "$@"`。`--clear-groups` 对应原来 su-exec 的 `uid:gid` 写法（不带附加组）。PUID=0 的路径不变。
- 用 alpine:3.23 加 setpriv 2.41.6 做了验证：参数为 `--security-opt no-new-privileges`、`--cap-drop ALL`，只加 SETUID、SETGID、NET_BIND_SERVICE，并设 `--sysctl net.ipv4.ip_unprivileged_port_start=1024`。降权后 uid 为 1000，CapEff 与 CapAmb 都是 0x400（NET_BIND_SERVICE），`nc -l -u -p 319` 能绑定。完整生产镜像没有构建，留给测试代理。
- 文件能力：在 no-new-privileges 下，单容器和两容器两份 Compose 里它都不生效，所以删掉 `caps` 阶段与构建时的 getcap 核对。
- `raiseBindCapability`：已经没有能起作用的场景。root 本来就有这项权限；ambient 在 execve 后已进入 effective；不带 ambient 的非 root 进程连 permitted 都没有。所以连同非 Linux 桩和它的单测一起删掉，`ptp.capability.unavailable` 事件也随之消失。
- 两容器文件以 `user: PUID` 直接用非 root 启动，仍拿不到这项能力。该文件已预告废弃，这次不改，文档已写明。

### R4 / D15 先监听后迁移

- 监听提前到 `runServer`，在 `withDatabase` 之前，因此内置库启动、外部库等待、恢复、迁移、app.Open 全部发生在端口已能响应之后。比 prd 写的“serve 一开始”更早，因为内置库的启动与崩溃恢复也在 serve 之前。
- 地址在 config.Load 之前就要用。Load 要读密码文件，首次安装时文件还不存在，所以把 config 的 `configuredAddress` 改为导出的 `HTTPAddress()`，保证默认值只在一处定义。这超出了 prd 允许的文件范围，只是一处改名。
- 端口被占用：记 `platform.server.listen_failed`，立即返回 1。
- 阶段：`database`（初始）→ `restoring` → `migrating` → `starting`。
- 启动期应答：
  - `/healthz` 200；
  - `/readyz` 503，响应 `{"phase":…,"status":"not_ready"}`；
  - `/api`、`/api/…` 返回 503 错误信封，`code=database_unavailable`，带 `Retry-After: 5`，与降级处理器一致。前端规范规定非 JSON 的 503 算作“连不上”，返回 HTML 会让连接提示来回闪；
  - 其他路径返回 503 内联中英说明页，带 `Retry-After: 5`、`Cache-Control: no-store` 和 5 秒自动刷新，HEAD 请求不带正文。
- 切换：装配完成后 `startup.complete(serverHandler(application, frontend, logger))`，数据库为 nil 时仍是降级处理器。
- 日志事件：
  - `platform.server.starting` 改在切换之后记，语义变为“已接上完整处理器”。这样 `web_restore_integration_test` 的断言（被阻止的启动里不应出现 starting）和 `test_production_deployment.py` 统计 starting 次数的写法都不用改；
  - 新增 `platform.server.listening`，在绑定成功时记。
- 启动期的响应不带 `X-RooMusic-Frontend`，已写进部署合同。
- 手工冒烟（ROOMUSIC_ENV=production，数据库端口不可达，卡在 database 阶段）：
  - `/healthz` 200，`/readyz` 503 且 `phase=database`，`/api/v1/me` 503 JSON 带 `Retry-After: 5`，`/` 503 说明页；
  - 同端口再起一个进程时立即报 listen_failed；
  - dev 模式下数据库连不上时，会切到降级处理器，`/api` 503 带 request_id。
- 飞牛 start：只等 `/healthz`，上限仍是 300 秒；进程退出或超时照旧调用 stop 并附日志。失败提示改为“启动失败或等待端口响应超时”。status 改为 `running && live`。Dockerfile 的 HEALTHCHECK 仍看 `/readyz`。

### D14 供应链

- 版本取各 action 当前主版本下的最新正式版，提交 SHA 用 `gh api repos/<r>/commits/<tag>` 解析，与浮动主版本标签核对一致：
  - checkout v7.0.1 `3d3c42e5…`
  - download-artifact v8.0.2 `9000827c…`
  - setup-go v7.1.0 `d8cbb804…`
  - setup-node v7.2.0 `8fccf151…`
  - upload-artifact v7.0.2 `cf430e03…`
  - build-push-action v7.4.0 `c3c9e263…`
  - login-action v4.8.0 `8aa5831f…`
  - metadata-action v6.2.0 `dc802804…`
  - setup-buildx-action v4.4.1 `f87e5991…`
  - setup-qemu-action v4.4.0 `99012661…`
- `secrets: inherit` 改为只传 `FNOS_DEVELOPER_KEY`、`FNOS_DEVELOPER_CRT`。
- binfmt：选了“固定镜像到摘要”，即 `docker.io/tonistiigi/binfmt:qemu-v10.2.3-68@sha256:400a4873…66f0`（与 latest 同一摘要）。理由是 arm 包的自检（initdb、PG、ffmpeg、embed）必须在 QEMU 下跑，把它移出签名作业需要拆成构建与签名两个作业，改动面大得多。
- 飞牛取镜像：
  - release.yml 的 merge 作业在 Verify platforms 步骤里，把同一份清单的 digest 输出为 `image=ghcr.io/qlqqs/roomusic@sha256:…`；
  - fnos 作业 `needs: [prepare, merge, release]`，以 `image` 输入传入；
  - fnos.yml 的 validate 作业先校验 tag 格式，再以 `ref: inputs.tag` 检出。`image` 为空（手动补打）时用 `docker buildx imagetools inspect ghcr.io/qlqqs/roomusic:<版本>` 解析一次摘要，校验必须形如 `ghcr.io/qlqqs/roomusic@sha256:<64 位>`，然后作为输出交给两个架构；
  - build 作业也按 tag 检出，并设 `FNOS_SOURCE_IMAGE`。
- 打包脚本默认镜像改为 GHCR 标签，签名时 `FNOS_SOURCE_IMAGE` 不带 `@sha256:` 就失败。这项检查放在签名文件检查之后，所以“缺签名文件”的既有用例不受影响。
- dependabot.yml：
  - 用 SchemaStore 的 dependabot-2.0 schema 和 jsonschema 4.10.3 校验，0 个错误；
  - docker 生态的目录是 `/deploy/production` 和 `/deploy/models`；
  - docker-compose 生态的目录是根目录和 `/deploy/production`；
  - 两者都忽略 semver-major，因为 PG 大版本要做数据迁移，Node、Go 版本跟着 .mise.toml 走。

### D16 PG 镜像

- 镜像为 `postgres:18.7-alpine3.23@sha256:339a86bf416979bb4d3d2e30a1f9e096e7302564faff4151b804cf53463059d5`，已用 imagetools 核对是多架构索引的摘要。
- 保留 alpine3.23 没有跟到 3.25，以便与应用镜像的 alpine 3.23 一致，也不动两容器生产的 musl 环境。
- 7 处一起改：三处 Compose、pg-client-pinned.sh、slimproto、airplay、Dockerfile 注释。smoke 原来的浮动标签也改用它。CI 的主版本检查仍取 `18`。

### L6

- 立即备份：文档改为设了 PUID 时用 `docker compose exec -u PUID:PGID app /app/roomusic backup`。入口每次启动都会把 backups 里属主不对的文件改回来。
- 启动改属主：
  - data 只在标记文件 `/data/.roomusic-owner` 的内容不等于当前 `PUID:PGID` 时才递归，成功后写入标记；
  - PUID=0 时删除标记，这样换回普通用户时会重新检查；
  - backups 文件少，每次都递归。
- 取舍：prd 原写“只在属主与 PUID/PGID 不一致时才递归”。若只看顶层目录属主，`check_nas_owner` 场景会漏改：NAS 上建好、属于用户的目录里，有以前以 root 运行留下的文件。用标记文件就不会漏，首次升级会全量改一次。
- `/var/lib/postgresql` 的全量 find 没有改，它关系到从两容器迁到单容器时的属主修正，风险大于收益。
- 在 alpine 容器里验证了以下四步：首次递归并写标记；同一 PUID 下 data 不再递归、backups 仍改回；root 运行删除标记；换回普通用户后 data 重新递归。shellcheck 无告警。

### L7

- `ROOMUSIC_MEDIA_CACHE_MAX_MIB` 已从三份 Compose 和 .env.dev.example 删除。文档里没有把它当成有效设置介绍的地方，规范里写的都是“已不再读取”，保留。
- `ROOMUSIC_AUDIO_ANALYSIS` 已在三份 Compose 中转发，默认 on，与 config 的空值等于 on 一致。check-production-compose.sh 的 NAS 与主文件等价比较通过。

### L8

- 后端改为 `exec setsid go run`。stop_backend 依次做三件事：TERM 整个进程组、wait 组长、循环等整组消失。cleanup 也改用它。
- 用合成进程组验证过：三个进程在 0 秒内全部结束。

### L9

- 入口名统一为“目录与扫描”，涉及 README.md、install-nas.md 和生产 README 两处。`docs/design/github.md` 是设计稿对照表，没有动。
- 端口：选了“改文档”。NAS 单文件按设计全部写字面值，不读 .env，其他项（如 PG_SHARED_BUFFERS）的文档也是按两种方式分别写。
- CLA 链接：PR 描述里的相对链接按 PR 页面地址解析，会 404。已改为 `https://github.com/qlqqs/ROOMusic/blob/main/CONTRIBUTING.md#贡献者许可协议`。

### L10 TODO.md：没有做

`TODO.md` 被 `.gitignore:64` 忽略，只存在于共用主仓库 `ROOMusic/`，本工作目录里没有，也不能经 Git 带过去。按约定不在工作目录外改。需要主代理在主仓库里改：

- 删除约 22 行的 Last.fm 播放同步；
- 删除约 35 行的飞牛商店版本；
- 删除约 36 行的“支持sqlite”；
- 补一条 PostgreSQL 18→19 大版本升级待办。

### L11 / D10

删除了 9 个变量，逐个 grep 后端确认无人读取：

- `ROOMUSIC_AUTH_JWT_SECRET`
- `ROOMUSIC_AUTH_REFRESH_HMAC_SECRET`
- `ROOMUSIC_AUTH_SETUP_TOKEN`
- `ROOMUSIC_HTTP_ALLOWED_ORIGINS`（实际变量名是 ALLOWED_ORIGINS）
- `ROOMUSIC_MUSICBRAINZ_ENABLED`
- `ROOMUSIC_AI_PROVIDER_ENABLED`
- `ROOMUSIC_AI_STEWARD_POST_SCAN_ENABLED`
- `ROOMUSIC_SCAN_INTERVAL`
- `ROOMUSIC_LOG_PATH_MODE`

real-library-smoke.sh 里只为它们生成值的 3 行一并删除。runner 里 `setup_token` 是函数参数，默认为空，没有动。

### 飞牛 set -u 与 TRIM_*

逐个脚本核对过，没有需要修的地方：

- 可能缺失的变量都有处理：
  - `TRIM_DATA_ACCESSIBLE_PATHS` 用 `${…-}` 和 `-v`；
  - `wizard_app_data` 用 `:-`；
  - `TRIM_DATA_SHARE_PATHS` 用 `:?`，这是有意让它报错，main 里 `%%:*` 的用法之前已由 update_browse_roots 的 `:?` 先行拦截。
- 其余直接引用的 TRIM_APPDEST、TRIM_PKGHOME、TRIM_PKGVAR、TRIM_SYS_TIMEZONE、TRIM_TEMP_LOGFILE 由飞牛在 1.2.1200 起提供，现有真机验收已覆盖。不过我没能逐一核实卸载阶段是否也全部提供。

## 3. 验证（本轮实际运行）

- `gofmt -l cmd/roomusic internal/platform/config internal/ptp`：无输出。
- `go build ./...`：通过。
- `go vet ./cmd/roomusic/ ./internal/platform/config/ ./internal/ptp/`：通过。
- `go test ./cmd/roomusic/ ./internal/platform/config/ ./internal/ptp/ -count=1`：三包 ok。
- `go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`：ok。
- `sh -n deploy/production/entrypoint`：通过；以下文件 `bash -n` 也通过：`deploy/fnos/cmd/main`、`scripts/dev.sh`、`scripts/build-fnos-fpk.sh`、`scripts/real-library-smoke.sh`、`scripts/pg-client-pinned.sh`。
- shellcheck（koalaman/shellcheck:stable 容器）：CI 同款参数检查 fnos main、build-fnos-fpk.sh、dev.sh，以 `-s sh` 检查 entrypoint，均无告警。
- `docker compose --env-file <临时假值> -f <文件> config -q`：8 份改过的 Compose 全部通过。`scripts/check-production-compose.sh` 也通过。
- `actionlint 1.7.12`（与 CI 同款）：通过。所有 workflow 与 dependabot.yml 的 yaml.safe_load 通过，dependabot 的 schema 校验 0 错误。`git diff --check` 通过。
- `python3 scripts/tests/test_fnos_package.py`：28 个用例，1 个失败（有意变化，见下）。10 个因本机 38988 被生产实例占用而跳过，包括全部 start/status 生命周期用例，所以飞牛 start/status 的新行为在本机没有被测试覆盖。
- 手工冒烟：R4 的启动阶段与切换、R3 的 setpriv 能力、L6 入口改属主、L8 进程组停止，结果见各需求一节。
- 没有运行：生产镜像构建，集成测试。

## 4. 交给测试代理：因有意行为变化需要改的既有用例

1. `scripts/tests/test_fnos_package.py::BuildPackageTests::test_copy_release_uses_default_source_image_or_explicit_override`：默认镜像从 `qlqqs/roomusic:<版本>` 改成了 `ghcr.io/qlqqs/roomusic:<版本>`（本机已失败）。
2. `scripts/tests/test_fnos_package.py` 的合成应用（约 83 行，`if self.path != "/readyz"`）只应答 `/readyz`，而 start 和 status 现在请求 `/healthz`。所有依赖“就绪”的生命周期用例在 CI 上都会失败，其中“unready”标记的语义要改为“存活端点不通”。涉及 `test_start_returns_zero_when_ready_and_writes_pid`、`test_status_requires_running_supervisor_and_ready_http_response` 及其他调用 `start_ready` 的用例。本机因 38988 被占用跳过，需要在独立网络命名空间或 CI 上跑。
3. `backend/internal/ptp/capability_linux_test.go` 已随被测函数一起删除。

建议补的测试，与 implement.md 一致：

- startupHandler 单测：阶段值、`/healthz`、`/api` 信封、说明页、HEAD、切换；
- 端口占用时立即失败；
- 生产镜像以 PUID=1000 加 no-new-privileges 运行，检查 CapAmb 与 CapEff；
- 飞牛 start 的三种情况；
- 签名时缺摘要会失败；
- 入口标记文件的四步。

## 5. 遗留与范围外发现

- TODO.md 需主代理在主仓库修改（见 L10）。
- D16 要求在下一版更新说明里写一句（两容器部署的 PG 小版本升到 18.7）。docs/releases 还没有下一版文件，交给发版时写。
- 范围外：飞牛 `start` 在等存活之前会同步跑 `migrate-legacy-db`（Docker 版迁到原生包时整库 pg_dump/pg_restore），这一步不受 300 秒限制，但耗时长，飞牛应用中心是否有自己的超时未知。没有改动。
- 范围外：dependabot 只会更新 Compose 里的 PG 镜像，pg-client-pinned.sh、slimproto、airplay 和 Dockerfile 注释要手动同步，CI 只拦得住 pg-client-pinned.sh 与 dev、test 两份 Compose。
