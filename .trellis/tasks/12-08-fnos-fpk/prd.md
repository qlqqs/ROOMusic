# 飞牛应用中心 fpk 打包与发版

## 目标

飞牛 fnOS 用户能在应用中心一键安装、升级 ROOMusic，不需要手写 Compose；ROOMusic 每次发版自动产出签好名的 fpk，商店由 qlqq 挑稳定版手动送审。

## 已定事项

| 事项 | 决定 | 来源 |
|---|---|---|
| 包名 | `org.roomusic.app`（创建后不可改），应用名 `ROOMusic`；维护者 qlqqs、官网 `https://roomusic.org` 写进 manifest | 12-07 讨论 |
| 发版节奏 | 每个 `vX.Y.Z` tag 由发布流水线产出 fpk 附到 GitHub Release；商店只挑稳定版送审 | 12-08 选择框 |
| 签名 | CI 上用 fnpack 签名，私钥与证书存 GitHub Secrets | 12-08 选择框 |
| 真机验证 | 本任务不装机测；只做打包、静态检查与本机容器演练，上传前由 qlqq 在飞牛上实测 | 12-08 选择框 |
| 网络 | 只用 host 网络，不做 bridge 兼容 | 记忆 deploy-host-only |
| 运行身份 | 参考 Navidrome：飞牛应用用户（`run-as: package`），app 容器进程不以 root 长期运行（官方 FAQ：长期以 root 运行的 Web 服务不能上架） | 12-08 选择框 |
| 音乐文件夹 | 安装时由 `data-share` 建「ROOMusic」共享文件夹挂到 `/music`，开箱可用；别处的音乐在飞牛“应用设置 → 授权目录”勾选，重启应用后以原路径出现在 ROOMusic 文件夹浏览里 | 12-08 选择框 |
| 镜像来源 | 镜像打进安装包（fnpack 未公开字段 `preload_images`），x86、arm 各一个 fpk，约 200 MB；字段格式与加载时机无文档，靠真机确认 | 12-08 选择框，已说明风险 |
| 新版本提示 | 飞牛包关闭应用内 GitHub 新版本检查，升级只走应用中心 | 12-08 选择框 |
| 旧 Compose 用户迁移 | 本任务不支持；文档写明两种装法不能同时运行、换装要重新开始；网页恢复备份与目录换路径以后另开任务 | 12-08 选择框（兼容取舍） |
| 卸载 | 不做卸载向导，用飞牛自带的清理数据选项；共享文件夹在清理时的去留由真机确认后写进文档 | 主代理定，基于飞牛自带选项 |
| 版本号 | fpk 版本等于应用版本 `X.Y.Z`；只改打包的修复随下一个补丁版发布 | 主代理定 |
| 首个上架版本 | 补给已发布的 v0.8.26：流水线可手动输入已有 tag，补打签名 fpk 附到该 Release，不为飞牛另发版 | 12-11 选择框 |

## 背景事实

- 仓库没有 fpk 相关文件；`.trellis/tasks/archive/2026-11/11-24-nas-install/prd.md:27` 当时把飞牛应用包列为不做。现有飞牛装法是 Compose 项目导入 `compose.prod.yaml`（`docs/install-nas.md` 飞牛一节）。
- 依赖 `12-09-ptp-into-app`（先合入）：ptp 已合入 app，生产只有 app、postgres 两个服务；`/app/roomusic` 带 `cap_net_bind_service=+p`，程序启动时自行提到 effective，普通用户 + `cap_add: NET_BIND_SERVICE` 即可绑 319/320，保留 no-new-privileges；缺权限时只影响精确对时。
- `compose.prod.yaml`（12-09 之前的现状，以合入后为准）：app、ptp `network_mode: host`，postgres 走项目网络只映射 `127.0.0.1:55439`；postgres 入口脚本首启生成密码并修正 data、secrets、backups 属主；app 默认 root（`cap_add: CHOWN, DAC_OVERRIDE`），ptp `0:0` 绑 UDP 319/320。
- 曲库根目录路径任意（`backend/internal/library/root_location.go`）；文件夹浏览首层显示挂载的顶层目录（`backend/internal/library/folders.go` `ListFolders`）。
- 新版本提示读 GitHub 最新 Release（`backend/internal/updatecheck/service.go`），`ROOMUSIC_UPDATE_CHECK_DISABLED=true` 可强制关闭（`.trellis/spec/backend/update-check-contracts.md:7`）。
- 发布流水线：tag → 校验 → 多架构构建 → 合并清单 → `gh release create`（`.github/workflows/release.yml:288`）。镜像 amd64 压缩约 84 MB，postgres 约 112 MB。
- ptp 绑定失败已有降级（`.trellis/spec/backend/deployment-environment-contracts.md:50`）。
- 飞牛规则与社区做法见 `research/fnos-docker-fpk.md`。
- 开发者账号已通过；私钥与 CSR 在本机凭据目录，证书待 qlqq 下载。

## 需求

- R1 仓库内有 fpk 源目录 `deploy/fnos/`，manifest、资源、权限、入口、生命周期脚本符合飞牛规范。
- R2 飞牛 Compose 由主 Compose 派生，只允许 `design.md` §3 列出的差异，并有静态一致性检查。
- R3 app 以应用用户运行；靠 `12-09-ptp-into-app` 已加的镜像文件能力与 `cap_add: NET_BIND_SERVICE` 绑定 319/320，保留 no-new-privileges。
- R4 共享文件夹挂到 `/music`；授权目录经 `render-compose` 以原路径挂载，非法路径被丢弃。
- R5 镜像随包附带，包内 Compose 以 Docker Hub tag 引用，预加载不生效时可联网拉取。
- R6 `scripts/build-fnos-fpk.sh` 本机与 CI 共用，可 `--nosign` 演练。
- R7 tag 发布时 CI 产出签名的 `roomusic_<ver>_x86.fpk`、`roomusic_<ver>_arm.fpk` 附到 GitHub Release；缺签名 Secrets 时失败；可手动输入已有 tag 补打并上传到该 Release（首个用于 v0.8.26），或只做不签名、不上传的演练。
- R8 飞牛包关闭应用内新版本检查。
- R9 `docs/install-nas.md` 飞牛一节写应用中心安装、授权目录、与 Compose 装法互斥、不支持迁移。
- R10 任务目录 `store/` 备好审核说明、商店文案、截图清单、真机验证清单。

## 验收标准

- A1 本机 `scripts/build-fnos-fpk.sh <ver> x86 <dir> --nosign` 成功，fnpack 校验通过，包内含 manifest、config、cmd、app/docker（模板、images.tar）、图标。（R1、R5、R6）
- A2 `scripts/check-production-compose.sh` 通过，且人为制造一处表外差异时失败。（R2）
- A3 沿用 `12-09-ptp-into-app` 的镜像实测（1000:1000 + NET_BIND_SERVICE + no-new-privileges 出现 `ptp.ready`）；飞牛不装机测，用户反馈不行时只影响精确对时。（R3）
- A4 假 `TRIM_*` 渲染的飞牛 Compose 在本机以 uid 1000 起 app+postgres，`/readyz` 通过，能登记并扫描 `/music` 与一个授权目录里的合成音频；app 进程 uid 为 1000，新版本检查显示被部署关闭。（R3、R4、R8）
- A5 `test_fnos_package.py` 覆盖路径过滤与渲染、占位符与 changelog 提取并通过；actionlint 通过。（R4、R6、R7）
- A6 合入并配好 Secrets 后，手动对 v0.8.26 补打，Release 上出现两个签名 fpk；不签名演练可手动触发。（R7）
- A7 文档与 `store/` 材料齐备。（R9、R10）
- 真机项（qlqq 上传前）：安装、启动、桌面入口、镜像预加载、授权目录重启生效、升级保留数据、卸载清理行为、arm 设备。

## 不做

- bridge 网络版本；自动上传商店；本机飞牛虚拟机或真机测试；Compose 装法迁移；安装、卸载向导；前后端代码改动。

## 规划决定

- 路线：人工选择；选择人 qlqq。
- 结果：12-11 选择框批准按本规划实现，首个上架版本补给 v0.8.26。
