# 部署与供应链：非 root 降权、先监听后迁移、Actions 固定

- 父任务：../12-20-scan-fixes/prd.md（决定 D10、D14、D15、D16）
- 通用约定：../12-20-scan-fixes/agent-guide.md
- 只支持 host 网络部署，不为 bridge 部署加兼容。行号基于扫描基线，动手前重新核对。

## 需求

### R3 PUID≠0 时 PTP 端口 319/320 绑不上（回归）

- 原因链：
  - `deploy/production/entrypoint:76-77` 用 su-exec 降权，permitted 能力被清空；
  - Compose 开了 no-new-privileges，屏蔽了 `Dockerfile:53` 给程序设的文件能力 `cap_net_bind_service=+p`；
  - `ptp/capability_linux.go` 只在 permitted 里已有该能力时才提升；
  - host 网络下，宿主的 ip_unprivileged_port_start 默认是 1024。
- 历史：
  - 9c66fdb0（12-09）的提交说明写过“shell 入口会让非 root 在 no-new-privileges 下丢失文件能力”；
  - 22a13485（12-12）又改回了 shell 入口。
- 后果：HomePod、Sonos Era 显示“精确对时不可用”。默认 PUID=0（root）不受影响，root 运行是有意选择，不改。
- 要求：
  - 非 root 降权后保留 CAP_NET_BIND_SERVICE。建议用 util-linux 的 setpriv，带 inheritable 与 ambient 能力降权，替换 su-exec。
  - 文件能力 setcap 若因此不再需要，就删掉；capability_linux.go 的逻辑与之对齐。
  - `README.md:186`、`docs/install-nas.md:44` 写着“有 NET_BIND_SERVICE 即可”，按新机制改写。

### R4 / D15 飞牛启动等 300 秒就杀进程

- 位置：
  - `deploy/fnos/cmd/main` 的 start 最多等 300 秒 /readyz，超时就 stop，杀掉进程组。
  - `backend/cmd/roomusic/main.go` 在待恢复（约 102 行）、迁移前备份与迁移（约 106 行）、app.Open 之后，到约 175 行才开始监听。
- 后果：大库、ARM 或机械盘上，升级可能每次都被杀，永远完不成。
- 要求（D15）：
  - 后端在 serve 一开始，先于 RunPendingRestore 和 openDatabase 绑定监听地址。端口被占用时立即失败退出。
  - 启动阶段：
    - /readyz 回 503，带当前阶段，例如 restoring、migrating、starting；
    - 存活检查（现有的 /livez 或等价端点，没有就加）回 200；
    - 其他请求回 503，带 Retry-After 和一个中英文的简短说明页，说明正在启动或升级数据库，页面自动刷新。
  - 启动完成后，原子地切换到完整的 serverHandler。
  - 飞牛 start：
    - 只等存活端点能响应（≤300 秒），到了就返回成功；
    - 进程在等待期间退出就照旧报错，并附日志；
    - status 改为看进程和存活端点，不看 readyz。
  - Docker 的 HEALTHCHECK 仍看 readyz，迁移期间显示 starting 或 unhealthy 是对的。
  - 同步改 deployment-environment-contracts.md 与飞牛相关规范。

### D14 供应链

- 四个工作流里所有 `uses:` 改为完整提交 SHA，加 `# vX.Y.Z` 注释。
  - 用 `gh api` 查标签对应的提交；注解标签要解到提交。
  - 版本取各 action 当前主版本下的最新正式版。
- `release.yml:339` 的 `secrets: inherit` 改为只显式传 fnos.yml 需要的密钥。
- `fnos.yml:72` 在写签名私钥的同一作业里，先跑 setup-qemu-action，它默认拉特权的 `tonistiigi/binfmt:latest`。
  - 二选一：固定 binfmt 镜像到摘要；或把需要 QEMU 的步骤移出持有签名私钥的作业。
  - 报告里写明选了哪种。
- 飞牛签名包的程序取自 Docker Hub 可变标签：`build-fnos-fpk.sh:43` 默认用 `qlqqs/roomusic:$version`，fnos.yml 也没设 FNOS_SOURCE_IMAGE。
  - 改成用 merge 作业核对过的 GHCR 镜像摘要；
  - 手动补打旧版本时，checkout 用 `inputs.tag` 作 ref。
- 新增 `.github/dependabot.yml`：
  - 生态：github-actions、gomod（backend）、npm（frontend）、docker（deploy/production/Dockerfile 等实际使用的位置）；
  - 每周一次，同生态的小版本和补丁版本分组，控制 PR 数量。

### D16 钉死的 PostgreSQL 镜像升小版本

- compose.test.yaml、compose.dev.yaml、deploy/production/compose.external-db.yaml 共用 `postgres:18.1-alpine3.23@sha256:…`。
- 统一升到当前 18.x 最新小版本的 alpine 标签，并带摘要。
- CI 里“内置 PG 与钉死镜像主版本一致”的检查要继续通过。

### L6 PUID≠0 下的立即备份与启动改属主

- 按 README 用 `docker exec` 做立即备份，产生的文件归 root、权限 0600，重启前网页下载和恢复都报“找不到”。文档改为以 PUID 身份执行，或在入口提供的备份命令里处理属主。
- `entrypoint:51-54` 每次启动都对 /data、/backups 全量 find 改属主，大目录启动慢。改为只在属主与 PUID/PGID 不一致时才递归。

### L7 环境变量

- `ROOMUSIC_MEDIA_CACHE_MAX_MIB` 后端已不读取。从三份 Compose 和 .env.dev.example 删除；文档里若还当成有效设置介绍，一并删除。
- `ROOMUSIC_AUDIO_ANALYSIS`：
  - 后端在 config.go 约 113 行读取，README.md 约 318 行教用户设成 off；
  - 但三份 Compose 用显式 environment 列表，都没转发它。
  - 补上转发，默认值与 config.go 的默认行为一致。

### L8 dev.sh 热重启残留旧进程

- `dev.sh:48` 热重启只 kill 了 go run 本身，旧后端子进程继续占着 8080。
- 改为杀整个进程组，或改成先构建再 exec。

### L9 文档

- 入口名写的是“扫描目录”，界面实际叫“目录与扫描”，以前端文案为准统一。
- install-nas.md 让改 ROOMUSIC_HTTP_PORT，但 deploy/nas/compose.yaml 把端口写死在 ROOMUSIC_HTTP_ADDR。
  - 先看其他 Compose 的写法，与之保持一致：能用变量就让 compose 读变量，否则改文档。
  - 报告里写明选了哪种。
- PR 模板里 CLA 的相对链接可能 404，核对后修正。

### L10 TODO.md

- 删除三项过期条目：
  - 约 22 行：Last.fm 已在 v0.8.9 发布；
  - 约 35 行：飞牛已上架；
  - 约 36 行：SQLite 已被 ADR 0015 否决。
- 补一条 PostgreSQL 18→19 大版本升级待办。

### L11 / D10 deploy/smoke/compose.yaml

- 删除后端已不读的变量，约 9 个，逐个 grep 后端确认。
- 浮动的 `postgres:18-alpine` 改成与 D16 相同的钉死镜像。

### 飞牛脚本里 set -u 与 TRIM_* 变量

- 核对 deploy/fnos/cmd 下的脚本：在 `set -u` 下直接引用了可能未设置的 TRIM_* 变量的地方，会让脚本出错退出。
- 有就修，没有就在报告里说明。

## 范围

- 允许改：
  - `deploy/`
  - `.github/`
  - `scripts/`
  - `dev.sh`
  - Compose 文件
  - `.env.dev.example`
  - `backend/cmd/roomusic/main.go` 及同目录的启动相关文件
  - `backend/internal/playback/ptp/capability_linux.go`
  - README.md、docs/、TODO.md
  - 部署与飞牛相关规范
- 不改：其他后端包。

## 验收

- [ ] 以 PUID=1000 加 no-new-privileges 运行镜像时，进程的 CapEff 或 CapAmb 含 CAP_NET_BIND_SERVICE，能绑定 319/320。
  - 测试容器用 bridge 网络，并加 `--sysctl net.ipv4.ip_unprivileged_port_start=1024`，模拟 host 网络下的宿主默认值。
  - 不要用 host 网络：本机生产占用着这两个端口。
- [ ] 后端启动时，迁移前就能连上端口：/readyz 为 503，存活端点为 200，其他请求为 503 说明页；启动完成后切到正常处理。
- [ ] 飞牛 start 只等存活，status 看存活。
- [ ] 所有 action 都固定到 SHA；不再有 secrets: inherit；签名作业不跑未固定的特权镜像；飞牛包按摘要取镜像。
- [ ] dependabot.yml 合法：用 GitHub 的 schema 核对字段，或至少用 YAML 解析检查。
- [ ] 钉死的 PG 镜像三处一致，并升到 18.x 最新。
- [ ] Compose 变量、dev.sh、文档、TODO.md、smoke compose 按上面要求修正。
- [ ] 改过的 shell 脚本过 `bash -n`；改过的 Compose 过 `docker compose -f <文件> config -q`。
