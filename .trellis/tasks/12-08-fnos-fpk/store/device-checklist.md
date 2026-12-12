# 真机验证清单（上传商店前）

测 GitHub Release 上 CI 签好名的那个 fpk，通过后上传同一个文件。每项记下飞牛系统版本、结果和异常时的应用日志（应用中心 → ROOMusic → 日志，或 `docker logs roomusic-fnos-app`）。

## 安装

- [ ] 手动安装签名包：没有“未经验证应用”提示，没有“安装文件校验失败”
- [ ] 安装过程没有联网拉镜像（断开外网或看安装耗时与 `docker images` 的拉取记录）；不生效时记下，确认联网拉取能装上
- [ ] 安装后生成共享文件夹「ROOMusic」
- [ ] 两个容器 `roomusic-fnos-app`、`roomusic-fnos-postgres` 都健康；`depends_on` 的 `condition`、`restart` 没有导致创建失败
- [ ] app 进程是应用用户：`docker exec roomusic-fnos-app id` 不是 0
- [ ] 桌面图标在新标签页打开 `http://NAS:38988/`，能创建管理员并登录
- [ ] 设置 › 关于：没有新版本提示，显示新版本检查已被部署关闭

## 音乐文件夹

- [ ] 往「ROOMusic」共享文件夹放几首歌，登记 `/music` 并扫描入库、能播放
- [ ] 网页上传到 `/music` 成功，文件属主是应用用户
- [ ] 应用设置 → 授权目录勾选另一个文件夹，停止、启动后在 ROOMusic 文件夹浏览里按原路径出现，能登记扫描
- [ ] 取消授权后再停止、启动，该目录从挂载里消失
- [ ] 勾选只读授权的目录，上传页标为“只读”

## 局域网设备

- [ ] DLNA、AirPlay、Cast 设备能被发现并播放
- [ ] AirPlay 2 多房间同步：日志有 `ptp.ready`；若是 `permission_denied`，记下飞牛 Docker 版本（只影响精确对时）

## 升级

- [ ] 装旧版本后手动安装新版本 fpk（或应用中心更新），数据、账号、曲库、授权目录保留
- [ ] 升级后容器镜像是新版本，应用自动做了升级前备份

## 单容器版（v0.8.26 之后，ADR 0015）

- [ ] 全新安装只有一个容器 `roomusic-fnos-app` 且健康；`docker exec roomusic-fnos-app ps -o user,args` 里 roomusic 与 postgres 进程都不是 root
- [ ] 从 v0.8.26（两个容器）在应用中心升级：账号、曲库、授权目录、设置都保留；`${TRIM_PKGVAR}/postgres/18/roomusic` 存在、`18/docker` 已不在
- [ ] 升级后旧容器 `roomusic-fnos-postgres` 已被移除或不再运行（`docker ps -a`）；若仍在运行，记下：应用会拒绝启动并提示，需要在发版说明里写处理办法
- [ ] 应用中心停止、启动后数据库正常关闭和恢复（日志有 `platform.embedded_db.ready`，没有崩溃恢复字样）

## 停止与卸载

- [ ] 应用中心停止：两个容器都停止；再启动正常
- [ ] 卸载不勾选“清理数据”：重新安装后数据还在
- [ ] 卸载勾选“清理数据”：记下应用数据目录和「ROOMusic」共享文件夹里的音乐是否被删除，结果写进 `docs/install-nas.md` 与审核说明

## arm

- [ ] 有 arm 设备时，arm 包重复安装、扫描、播放三项；没有设备时首次只提交 x86 包

## 结果回写

- 真机确认 `preload_images` 生效后，在 `docs/install-nas.md` 补“镜像已随安装包附带，安装时不用联网拉取”。
- 设备系统版本不低于 1.2.1200（包声明 `os_min_version=1.2.1200`，低于此版本应拒绝安装）。
