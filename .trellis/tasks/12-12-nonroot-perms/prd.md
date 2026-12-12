# 非 root 运行身份下声音分析与密码目录权限修复

## Goal

用户按文档默认配置以非 root 的 PUID:PGID 运行时，声音分析必须可用；换过 PUID 后，应用也能正常读到数据库密码。来源是一位群晖用户的反馈（DS1621+，0.8.26，PUID=1026 PGID=100）。

## Background（已核实）

### R1 声音分析模型目录缺执行位（严重）

- `ghcr.io/qlqqs/roomusic:0.8.26` 的 `/opt/roomusic-embed/heads` 权限是 `drw-r--r--`。以 `--user 1000:1000` 运行 `roomusic-embed` 输出 `system error number 13`，exit=1；后端记 `playback.sonic.unavailable reason=embed_exit`，相似曲目、自动续播和每日推荐都不可用。
- 根因：`ADD --chmod=0644 … /…/heads/x.onnx` 自动创建上级目录时，BuildKit 把 0644 也套到了目录上。v0.8.23～v0.8.26 只有 `heads/` 由 ADD 新建，所以只有它坏了。
- 当前 main 改为从模型镜像取模型（`deploy/models/Dockerfile`，摘要 `218c4350…`），这个镜像里 `opt/`、`opt/roomusic-embed/`、`heads/` 都是 0644，`deploy/production/Dockerfile:117` 的 `COPY --from=models` 会原样复制。
- 没发现的原因：构建时的向量自检（`deploy/production/Dockerfile:135`）在 `USER 1000:1000` 之前，以 root 运行；本机生产实例也以 root 运行。

### R2 换 PUID 后 secrets 目录属主不对齐

- `compose.prod.yaml:90`、`deploy/nas/compose.yaml:87`、`deploy/fnos/app/docker/docker-compose.yaml.tpl:82`：只有顶层目录属主是 root 时才 chown 为 PUID:PGID，但每次都 chmod 0700。
- data、backups 后面还有 `find … ! -user PUID -exec chown`（含顶层目录），会自动改回；secrets 没有这一步。
- 实际过程：先用 1026 启动，secrets 改成 1026；改成 PUID=1028 后，密码文件被无条件改成 1028，目录仍是 1026 且 0700。app 以 1028 运行时进不了目录，报“无法读取 ROOMUSIC_DB_PASSWORD_FILE”，容器反复重启，而 postgres 显示正常。

## Requirements

- R1-a：生产镜像中 `/opt/roomusic-embed` 下所有目录为 0755，模型文件为 0644，不另发布模型镜像。
- R1-b：构建时的向量自检以运行身份 1000:1000 执行，目录权限再出错时构建直接失败。
- R2：三份 Compose 的准备脚本在 secrets/data/backups 顶层目录的属主或属组不等于 `PUID:PGID` 时执行 chown（PUID=0 时对齐到 0:0），失败仍只提示；其余行为不变。三份写法保持一致，`scripts/check-production-compose.sh` 通过。
- R3：`docs/install-nas.md` 常见问题补两点：一是应用报“无法读取 ROOMUSIC_DB_PASSWORD_FILE”而数据库正常（旧 Compose 用户换过 PUID 时会遇到）；二是群晖 ACL 只授权给创建者时，显示 777 也读不了音乐。
- R4：同步规范 `deployment-environment-contracts.md:47`（chown 判据）和 `audio-analysis-contracts.md:124`（模型目录权限、非 root 自检）。

## Acceptance Criteria

- [ ] 构建出的镜像中，`docker run --user 1026:100 … roomusic-embed` 对 5 秒正弦输出 7140 字节，exit=0；`stat` 显示 `/opt`、`/opt/roomusic-embed`、`heads` 为 755，模型文件为 644。
- [ ] Dockerfile 的向量自检位于 `USER 1000:1000` 之后（或以该身份执行）。
- [ ] 部署测试新增一个用例：先以一个 PUID 启动、再换成另一个 PUID 重启，app 能就绪，secrets 目录和密码文件的属主都是新的 PUID:PGID。
- [ ] 部署测试原有的 NAS 属主用例中至少一个仍通过。
- [ ] `scripts/check-production-compose.sh` 通过。
- [ ] 文档和规范已同步。

## Out of Scope

- 不重建或重新发布 `roomusic-models` 模型镜像（权限在生产 Dockerfile 里修正）。
- 不改 secrets 目录以外的属主处理逻辑（data、backups 已由 find 处理）。
- 发版与升级说明在发版时写：“非 root 运行时声音分析此前一直不可用；用 Compose 安装的用户要更新 Compose 文件才能拿到 R2 的修复”。

## Planning Decision

- 路线：人工选择。用户在对话中看过分析和修法后回复“开始”。
