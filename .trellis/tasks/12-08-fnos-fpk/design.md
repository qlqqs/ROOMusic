# 设计：飞牛 fpk 打包与发版

依据：`prd.md` 已定事项；`research/fnos-docker-fpk.md`。

## 1. 边界

| 位置 | 内容 |
|---|---|
| `deploy/fnos/` | fpk 源目录（纯静态文件 + 占位符），结构按 `fnpack create --template docker` |
| `scripts/build-fnos-fpk.sh` | 本机与 CI 共用的打包脚本：填版本、导出镜像、拷图标、调用 fnpack |
| `.github/workflows/release.yml` | 新增 fnOS 打包作业，产物附到 GitHub Release |
| `scripts/check-production-compose.sh` | 增加 fnOS Compose 与主 Compose 的一致性检查 |
| `docs/install-nas.md` | 飞牛一节改为应用中心安装为主，Compose 方式保留 |

后端、前端代码不改（新版本提示用已有的 `ROOMUSIC_UPDATE_CHECK_DISABLED=true`）。

## 2. 包结构

```text
deploy/fnos/
├── manifest                       # @VERSION@ @PLATFORM@ @CHANGELOG@ 由构建脚本替换
├── config/privilege               # run-as package，username/groupname = roomusic
├── config/resource                # docker-project + data-share + preload_images
├── cmd/main                       # start: 渲染 compose；stop: exit 0；status: 查 app 容器
├── cmd/render-compose             # 由模板生成 compose，追加授权目录挂载
├── cmd/install_callback, config_callback, upgrade_callback   # 调 render-compose
├── cmd/其余生命周期脚本             # 空实现 exit 0（fnpack 模板要求存在的保持存在）
├── wizard/                        # 空（无安装向导）
├── app/docker/docker-compose.yaml.tpl   # 构建时另生成去掉插入点的 docker-compose.yaml（飞牛在 install_callback 前就建容器）
└── app/ui/config, app/ui/images/  # 图标构建时生成
```

`ICON.PNG`（64）、`ICON_256.PNG`、`app/ui/images/icon_{64,256}.png` 由构建脚本从 `frontend/public/icons/icon-512.png` 缩放生成，不进仓库重复存放。

### manifest

```ini
appname=org.roomusic.app
version=@VERSION@
display_name=ROOMusic
desc=<短版功能描述，12-07 定稿>
source=thirdparty
platform=@PLATFORM@            # x86 或 arm：包内含对应架构镜像
maintainer=qlqqs
maintainer_url=https://roomusic.org
distributor=qlqqs
distributor_url=https://github.com/qlqqs/ROOMusic
os_min_version=1.2.1200        # TRIM_SYS_TIMEZONE 从 1.2.1200 起提供（12-11 定）
desktop_uidir=ui
desktop_applaunchname=org.roomusic.app.main
service_port=38988
checkport=true
ctl_stop=true
disable_authorization_path=false
changelog=@CHANGELOG@          # 取 docs/releases/vX.Y.Z.md 中文部分
```

### 入口 `app/ui/config`

`org.roomusic.app.main`：`type: url`（新标签页打开，避免飞牛桌面 iframe 下的 Cookie 与音频限制），`protocol: http`，`port: 38988`，`url: /`，`allUsers: true`。

### 资源 `config/resource`

```json
{
  "docker-project": { "preload_images": ["docker/images.tar"],
                      "projects": [ { "name": "roomusic", "path": "docker" } ] },
  "data-share": { "shares": [ { "name": "ROOMusic" } ] }
}
```

`preload_images` 无文档：按 fnpack 1.3.4 类型元数据（`ResourceDockerProject` 含 `PreloadImages` 与 `Projects`）放在 `docker-project` 一层，值为相对 `app/` 的 `docker save` 未压缩 tar，fnpack 构建通过；装载是否生效靠真机确认。包内 Compose 用 Docker Hub tag 引用镜像，预加载不生效时仍能联网拉取。

## 3. 飞牛 Compose 模板

由 `compose.prod.yaml` 派生，差异只有下表，其余（环境变量、健康检查、只读根、日志、postgres 入口脚本）保持一致，并由一致性检查保证：

| 项 | 主 Compose | 飞牛 |
|---|---|---|
| 顶层 `name` | `roomusic-server` | 删除（项目名由 `config/resource` 决定） |
| 容器名 | `roomusic-app` 等 | `roomusic-fnos-app`、`roomusic-fnos-postgres`，避免与 Compose 装法同名冲突 |
| 镜像 | `${ROOMUSIC_IMAGE}:${ROOMUSIC_VERSION}`、postgres 带摘要 | `qlqqs/roomusic:@VERSION@`、`postgres:18.1-alpine3.23`（预加载镜像无仓库摘要，只能用 tag） |
| app `user` | `${PUID:-0}:${PGID:-0}` | `${TRIM_UID}:${TRIM_GID}` |
| app `cap_add` | `CHOWN, DAC_OVERRIDE` | 无 |
| postgres `PUID/PGID` | `${PUID:-0}` | `${TRIM_UID}`、`${TRIM_GID}` |
| 数据目录 | `./data`、`./secrets`、`./postgres`、`./backups` | `${TRIM_PKGVAR}/data` 等 |
| `/deploy` | `.:/deploy:ro` | `${TRIM_APPDEST}/docker:/deploy:ro` |
| 音乐 | `${ROOMUSIC_MUSIC_DIR}:/music` | `${TRIM_DATA_SHARE_PATHS}:/music`，另加渲染出的授权目录（原路径挂载） |
| 新版本提示 | 可配 | `ROOMUSIC_UPDATE_CHECK_DISABLED: "true"` |
| 时区 | `ROOMUSIC_TIMEZONE` 默认上海 | `${TRIM_SYS_TIMEZONE}` |
| 其余 `${ROOMUSIC_*:-默认}` | 可由 `.env` 覆盖 | 写成字面默认值（飞牛不读 `.env`） |

运行身份：app 长期进程用应用用户；postgres 服务进程由官方镜像降到 postgres 用户，入口脚本只在启动时以 root 做属主修正（与主 Compose 相同）。

授权目录：`render-compose` 读 `TRIM_DATA_ACCESSIBLE_PATHS`（冒号分隔），未设置时读上次保存在 `${TRIM_PKGVAR}/accessible_paths` 的值；每项须是绝对路径、无 `..`、无控制字符、不与共享目录重复、不落在容器保留路径（`/`、`/app`、`/data`、`/music`、`/run`、`/tmp`、`/deploy`、`/backups`、系统目录），以原路径读写挂载；写入权限由飞牛 ACL 决定。生成文件先写临时文件再改名。ROOMusic 的文件夹浏览首层只显示挂载的顶层目录（`backend/internal/library/folders.go` `ListFolders`），授权目录会自然出现。

## 4. 镜像与能力

PTP 已由 `12-09-ptp-into-app` 合入 app：镜像里 `/app/roomusic` 带 `cap_net_bind_service=+p`、程序自行提权，飞牛模板沿用主 Compose 的 `cap_add: NET_BIND_SERVICE` 与 no-new-privileges，不需要额外改镜像。绑定失败只影响精确对时（`permission_denied`）。

## 5. 构建与发版

`scripts/build-fnos-fpk.sh <version> <x86|arm> <outdir> [--nosign]`：

1. 复制 `deploy/fnos` 到临时目录，替换占位符；changelog 取 `docs/releases/v<version>.md` 第一段（`---` 之前），换行转义。
2. `docker pull --platform linux/<amd64|arm64>` 两个镜像，`docker save` 成 `app/docker/images.tar`。
3. 生成图标。
4. `fnpack build`（签名时用 `--key`、`--cert`，文件来自环境变量指向的临时文件）；产物命名 `roomusic_<version>_<x86|arm>.fpk`。

fnpack 1.3.4 linux-amd64 下载后校验固定 sha256。

fnOS 打包放在独立的可复用工作流 `.github/workflows/fnos.yml`，两种入口走同一套步骤：

- `workflow_call`（由 `release.yml` 调用）：输入 `tag`，签名并上传。
- `workflow_dispatch`：输入 `tag`（已有的 `vX.Y.Z` Release）与 `upload`（默认否）。`upload` 为否时 `--nosign` 构建、只留 Actions 产物；为是时签名并上传到该 Release（首个用于补给 v0.8.26）。

作业：先校验 tag 格式、Release 已存在、`docs/releases/<tag>.md` 存在，再矩阵 x86/arm 构建；签名用 Secrets `FNOS_DEVELOPER_KEY`、`FNOS_DEVELOPER_CRT`（写入 runner 临时文件），需要签名而缺失即失败；上传用 `gh release upload <tag> --clobber`，权限只给 `contents: write`。

`release.yml` 新增作业 `fnos`：`needs: [prepare, release]`，仅正式发布时运行，`uses: ./.github/workflows/fnos.yml`、`secrets: inherit`。fpk 在 Release 创建后附上，打包失败不影响镜像与 Release 发布，可手动补打。

版本号：fpk 版本等于应用版本 `X.Y.Z`；只改打包的修复随下一个补丁版发布，不另设修订号。

## 6. 商店送审（不进仓库）

审核说明、截图清单、上架文案放任务目录 `store/`：说明镜像随包附带、需要自己接入大模型才有 AI 功能、授权目录用法、开源地址。

## 7. 风险与回滚

| 风险 | 处理 |
|---|---|
| `preload_images` 格式或时机不对 | 真机确认；不生效时镜像仍可联网拉取，安装慢但不坏 |
| 飞牛启动前不重读改写后的 compose | 真机确认；不生效则授权目录退回“只用共享文件夹”，文档说明 |
| 飞牛 Docker API 不支持 `depends_on.restart`、`condition` | 真机确认；不支持则去掉，postgres 健康后 app 由 restart 策略兜底 |
| 卸载“清理数据”是否删除共享文件夹里的音乐 | 真机确认并写进文档与审核说明 |
| 文件能力在飞牛 Docker 版本上的行为 | 不装机测，沿用 12-09 镜像实测；失败只影响 AirPlay 精确对时 |

回滚：fpk 与主 Compose 相互独立；`fnos.yml` 与 `release.yml` 的调用可单独回退，不影响镜像发布。
