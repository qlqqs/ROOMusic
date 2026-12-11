# 飞牛 docker 应用 fpk 调研（2026-12-08）

来源标注：【官方】developer.fnnas.com 文档；【社区】公开 fpk 源码或 issue；【推断】未见实例。
官方文档原文 markdown：页面路径后加 `index.md`；全量 `https://developer.fnnas.com/llms-full.txt`。

## 签名与上架【官方】

- 本地 `openssl req -new -newkey rsa:2048 -nodes -keyout developer.key -out developer.csr -subj "/CN=fnOS Development/O=fnOS/OU=P1"`，开发者中心上传 CSR 换 `developer.crt`；`fnpack cert import -key ./developer.key -crt ./developer.crt`，`fnpack cert status`；`fnpack build --key ... --cert ...`。
- 一个开发者同时只有一张有效证书；私钥不得进仓库或包；证书可注销，已发布版本不受影响；有效期未写。
- `fnpack build` 生成 `META-INF/signature.json`、`checksums.json`、`developer.crt`；`--nosign` 不能提交。
- 首次上架与每次更新都要解析、审核、手动“发布上线”；上传只有网页，可一次提交多个平台的包；审核中不可编辑；不得修改签名包内部文件修包。
- 截图须为真实界面；图标打包只校验 `ICON.PNG`、`ICON_256.PNG`。
- 上架协议 V1.0（2026-11-20）：遵守开源许可证义务（11.2）；不得远程动态加载、热更新规避审核（4.2）；不得未披露远程控制（6.3）；不收集与功能无关的个人信息（附件三）；需实名，个人开发者满 18 岁。无 Docker、host、AI 条款。
- appcenter-cli 是设备本地工具（install-fpk、install-local、list、start、stop 等），不能发布。
- fnpack 1.3.4：`https://static2.fnnas.com/fnpack/fnpack-1.3.4-linux-amd64`（另有 linux-arm、darwin、windows）。

## 运行身份

- 【官方 FAQ】“配置 `run-as=root`，或 Web 服务、后台监听进程长期以 root 运行的应用不能上架”。docker 示例称 `config/privilege` “不用于指定容器内进程身份”。
- 【官方仓库 fnnas/appstore.games.redroid】`{"defaults":{"run-as":"package"},"username":"docker-appstore-games-redroid","groupname":"docker-appstore-games-redroid"}`。
- 【社区】package 身份下脚本可调 docker（官方模板 `status` 用 `docker inspect`；TrailSnap 加 `"join-groups":["docker"]` 后执行 `docker compose up -d`）。
- 【社区】fnOS 不设置容器 `user:`；常见 `PUID=${TRIM_UID}`、`PGID=${TRIM_GID}`。容器以应用用户运行时，访问授权目录走 ACL；以 root 运行则绕过授权（推断）。
- 【社区】平台在 `install_init` 后、`install_callback` 前建数据目录并授权给应用用户；dockerd 自动建的 bind 源目录属主是 root。

## host 网络与端口

- 【社区】fnos-apps 的 homeassistant、tailscale、peerbanhelper 用 `network_mode: host`；snltty/linker 是 `platform=all` + `checkport=true` + host。
- 【官方 FAQ】docker 应用应声明 `service_port` 并保持 `checkport=true`，声明宿主机端口；启动前检查，被占用就不启动。多端口或 `${wizard_port}` 需 `os_min_version=1.2.1200`。
- 未找到禁止 host 的说法。

## docker-project 与 compose

- 【官方】`config/resource`：`{"docker-project":{"projects":[{"name":"...","path":"docker"}]}}`；包内 `app/docker/docker-compose.yaml`，安装后 `${TRIM_APPDEST}/docker/`。
- 【官方 FAQ】容器由系统管理启动，`cmd/main` 的 start/stop 直接 `exit 0`，只写 `status`。
- 【社区 conversun/fnos-apps#146】系统经 Docker API 起容器，不走 compose CLI：不读 `.env`、`env_file`；容器在 `install_callback` 之前创建。系统在建容器前对 compose 做变量替换，`TRIM_*` 与 `wizard_*` 可直接用。
- 【社区】版本号一律在构建时 sed 进镜像 tag（fnos-apps、nowen `image:tag@sha256`）；没有 `TRIM_APPVER` 进 compose 的实例。
- 【官方】升级流程 `upgrade_init → 换新包 → upgrade_callback`，运行中可能先停后启；【社区 transmission】升级按包内 compose 重建容器。
- 【推断】fnpack 二进制含未文档字段 `preload_images`、`force_pull`、manifest `auto_upgrade_from`、`exclude_arch`。

## 用户文件夹

- 【官方】`disable_authorization_path` 不为 true 时，应用设置页有“授权目录”；授权写 ACL 给应用用户，并经 `TRIM_DATA_ACCESSIBLE_PATHS`（冒号分隔）告知；开放 API `trim.file.getSharedAccessibleFolders`。旧版文档（web.archive 2026-03-03）：变更时经 `cmd/config_init`、`config_callback` 通知。是否自动重启应用未写。
- 【社区 cropflre/nowen-reader，官方商店在架】compose 模板 + `cmd/render_compose`，在 `main start`、`install_callback`、`config_callback`、`upgrade_callback` 重渲染，授权路径原样透传挂载（`"$p:$p"`）；说明让用户授权后重启应用。无真机验证记录。
- 【社区 LC044/TrailSnap】`config_callback` 读授权路径，`runuser -u $TRIM_USERNAME -- test -w` 判读写，自己 `docker compose -p ... up -d`。
- 【社区 transmission】向导路径字段放 `wizard/config` 可事后修改，注释称在 fnOS 1.2.0203 实测安装、升级、改配置都会重建容器生效。
- 每次 start 是否按改写后的 compose 重建容器：社区说法矛盾，需真机确认。

## 镜像拉取

- 【官方】只要求设备能拉镜像。
- 【第三方教程】fnOS Docker 的加速源只对 docker.io 生效，对 ghcr.io 不生效。
- 【社区】国内常见阿里云 ACR（`registry.cn-hangzhou.aliyuncs.com`、个人版 `crpi-...personal.cr.aliyuncs.com`）或 Docker Hub + digest。

## 数据库密码

- 官方无方案。社区：`install_callback` 写 `.env`（首次安装不生效）；写死密码且不映射端口；初始化容器（本项目禁止）；容器启动时从挂载目录读写密钥文件（避开时序）。

## 版本号与平台

- 【官方】`version` 示例 `1.0.0`、`2.1.3-beta`；在用的有 `13.3.1-1`、`0.19.1-7`、`5.1.4-r2`；比较规则未写。
- 【官方】`platform`：`x86`、`arm`、`all`（默认 x86）；FAQ 认可 docker 应用用 `all`，前提镜像双架构且两种架构都实测。nowen-reader 等在架应用用 `all`。

## 升级与卸载

- 【社区】fnos-apps 真机测得 `TRIM_PKGVAR` 内文件升级后保留；TrailSnap 升级前 `pg_dumpall`。
- 【官方】卸载保留与否由 `wizard/uninstall` 收集选择；【社区】fnos-store 实测“先卸载再装”会删 @appdata；fnOS 1.2.0203 `install-local` 升级报 10237 会丢应用和数据。

## 参考仓库（克隆在会话临时目录，可能已清理）

- conversun/fnos-apps、cropflre/nowen-reader（`scripts/fpk/template`）、LC044/TrailSnap（`package/fnos`）、fnnas/appstore.games.redroid。

## preload_images 核对（12-08）

- fnpack 1.3.4 二进制只含 `json:"preload_images,omitempty"`、`PreloadImages`、`json:"force_pull"`、`ini:"auto_upgrade_from"`、`ini:"exclude_arch"` 及报错 “preload_images requires a Docker project”“preload_images %q is not a regular file”；无文档、无公开用例。
- 镜像压缩体积（amd64）：`ghcr.io/qlqqs/roomusic:0.8.19` 约 84 MB，`postgres:18.1-alpine3.23` 约 112 MB。
- `docker load` 进来的镜像通常不带仓库摘要，包内 compose 引用镜像只能用 tag，不能用 `@sha256`；tag 用 Docker Hub 名，预加载失败时还能回落到联网拉取。
