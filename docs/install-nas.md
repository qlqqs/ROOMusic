# 在 NAS 上安装

ROOMusic 只有一个容器，PostgreSQL 数据库内置在里面，不用另外安装。应用内置 AirPlay 2 精确对时。在 NAS 的 Docker 界面里新建一个“项目”（有的叫 Compose、应用），粘贴一份 Compose，填好音乐目录就能启动。
不需要命令行，也不需要运行任何脚本。

## 开始之前

1. **准备一个文件夹**放 ROOMusic 的数据，例如 `docker/roomusic`。数据库、应用数据、备份都放在它下面。
2. **确认音乐所在的共享文件夹**。扫描和整理不修改里面的文件；管理员在网页上传音乐时，ROOMusic 往所选的音乐目录里新增文件，不覆盖、不删除已有文件。只有在你允许并手动发起[写入文件标签](#写入文件标签)时，才会改动已有文件的标签。
3. **运行身份**：ROOMusic 默认以 root 运行，能读写任意属主的音乐文件夹，不用查用户 ID，也不用另外给它授权。网页上传的文件和新建的文件夹沿用所在文件夹的属主，不会变成 root 的。音乐在网络存储上、或者不想用 root 时，见[以普通用户运行](#以普通用户运行)。
4. **端口**：网页默认用 38988，被别的应用占用时，`.env` 方式改 `ROOMUSIC_HTTP_PORT`，`deploy/nas/compose.yaml` 方式改 `ROOMUSIC_HTTP_ADDR` 末尾的端口号。数据库只在容器内部通信，不占端口。

## 两种 Compose 文件

| 文件 | 用在 |
| --- | --- |
| [`compose.prod.yaml`](../compose.prod.yaml) 加 [`.env.prod.example`](../.env.prod.example) | 能读取同一文件夹里 `.env` 的平台：群晖、飞牛、Unraid（Compose Manager），以及命令行安装 |
| [`deploy/nas/compose.yaml`](../deploy/nas/compose.yaml) | 只有一个粘贴框、不读 `.env` 的平台：威联通、TrueNAS、绿联。把文件开头标出的路径改成你的 |

两者装出来的东西完全一样。

## 群晖（DSM 7.2 以上，Container Manager）

1. 在 File Station 里建文件夹，例如 `/volume1/docker/roomusic`。
2. 把 `compose.prod.yaml` 改名为 `docker-compose.yml`，`.env.prod.example` 改名为 `.env`，都上传到这个文件夹。
   群晖的文本编辑器打不开点开头的文件，可以先传成 `env.txt` 编辑好再改名为 `.env`。
3. 编辑 `.env`：`ROOMUSIC_MUSIC_DIR=/volume1/music`（换成你的音乐文件夹）。
4. Container Manager → 项目 → 新增：项目名 `roomusic`，路径选上面的文件夹，提示已有 `docker-compose.yml` 时选择使用它，完成后启动。
5. 打开 `http://NAS地址:38988`。

注意：开启 DSM 防火墙后，放行网页端口；使用局域网播放设备时，还需按下表配置入站规则。

### 局域网设备所需入站端口

在宿主机防火墙上，将下列规则的来源限定为播放设备所在的可信局域网网段，按启用的协议放行。表中端口均为宿主机的目的端口。

| 入站端口 | 使用场景 |
| --- | --- |
| TCP `ROOMUSIC_HTTP_PORT`（默认 38988） | UPnP、Cast 接收端与 SlimProto 播放器从 ROOMusic 拉取音频 |
| UDP 5353 | AirPlay 和 Cast 的 mDNS 组播发现与应答 |
| UDP 1900 | UPnP 设备的 SSDP 组播公告 |
| UDP 临时端口 | UPnP 设备向 M-SEARCH 的源端口发送单播回包。只放行目的端口 1900 会漏掉这些回包 |
| UDP 随机高端口 | AirPlay 在会话建立时协商本机计时和控制端口，接收端向这些端口发送计时请求和重传请求 |
| UDP 319、320 | 应用的 AirPlay 2 时钟分别接收 PTP 事件报文和通用报文。绑定端口需要 `NET_BIND_SERVICE`，设了 `PUID` 时入口降权也会保留它（两容器部署除外） |
| TCP 3483、UDP 3483 | SlimProto 播放器（Squeezelite）连接控制端口；UDP 用于播放器广播查找服务器 |

### Squeezelite 播放器

piCorePlayer、moOde 等装了 Squeezelite 的播放器会自动找到 ROOMusic（需要在“设置 › 局域网设备”打开 SlimProto）。播放器原来连着别的服务器时，在播放器的设置里把服务器地址改成 NAS 的局域网 IP。
NAS 上同时运行 Lyrion Music Server 时，两者会抢 3483 端口，设置页会提示。把 USB 解码器直接插在 NAS 上的用法见[生产部署说明](../deploy/production/README.md)的“Squeezelite 播放器”一节。

## 飞牛 fnOS

飞牛可以用应用安装包安装，不需要 Docker，也不用写 Compose。安装包要求飞牛 fnOS 1.2.1200 或更新的系统，旧系统先升级，或改用下面的 Compose 方式。

1. 在应用中心搜索 ROOMusic 安装。应用中心里还没有时，到 [GitHub Releases](https://github.com/qlqqs/ROOMusic/releases) 下载 `roomusic_<版本>_x86.fpk`（ARM 设备下载 `_arm.fpk`），在应用中心选“手动安装”。
2. 安装时会新建共享文件夹 `ROOMusic`，把音乐放进去就能扫描。
3. 音乐在别的文件夹时，在应用中心打开 ROOMusic 的“应用设置 → 可访问文件”，添加这些文件夹。只读权限的文件夹不能上传和写入标签。保存后刷新 ROOMusic 的文件夹列表就能看到，不用重启应用；它们按飞牛里的原路径显示。ROOMusic 只能选择和读写共享文件夹与可访问文件里的文件夹；从可访问文件里移除后，其中添加的音乐目录无法扫描和播放，重新添加即可恢复。
4. 从飞牛桌面的 ROOMusic 图标打开网页，或直接访问 `http://NAS地址:38988`。

更新在应用中心进行，应用内不再提示 GitHub 新版本。

卸载时可以选择保留或删除应用数据（数据库、设置和备份）。保留时重新安装即可继续使用，之前添加的可访问文件夹要重新添加。「ROOMusic」共享文件夹里的音乐在两种情况下都不会删除。

### 从 Docker 版安装包升级

v0.8.27 及更早的安装包在飞牛 Docker 里运行。升级完成后应用停在“启用”，在应用中心点一下启用。数据会在首次启动时自动转移，账号、音乐登记和设置都保留：

- 原来登记在 `/music` 下的目录会改成 `ROOMusic` 共享文件夹的实际路径，授权目录不变。
- 旧容器由飞牛在升级时删除。旧镜像 `qlqqs/roomusic` 仍留在 Docker 里（约 300 MB），不再需要时到 Docker → 镜像里删除。
- 原来的数据库原样留在应用数据目录的 `postgres/` 里，方便退回旧版。确认新版正常后可以删掉它来释放空间：以管理员 SSH 登录，执行 `sudo rm -rf /vol1/@appdata/org.roomusic.app/postgres`（`vol1` 换成 ROOMusic 所在的存储空间）。
- v0.8.26 的安装包有应用和数据库两个容器，新版读不了它的数据库，启动会提示先升级。请先装 v0.8.27 安装包并启动一次，再升级到本版本。

### 用 HomePod、Sonos Era 投放

这两类音箱需要精确对时，要用 319、320 两个系统端口，安装包默认用不了，设备列表里会显示“精确对时不可用”，其他 AirPlay 设备不受影响。要用的话，以管理员 SSH 登录飞牛执行一次：

```sh
echo 'net.ipv4.ip_unprivileged_port_start=319' | sudo tee /etc/sysctl.d/99-roomusic.conf && sudo sysctl --system
```

然后在应用中心停止、启动一次 ROOMusic。这条设置让普通程序都能使用 319 及以上的端口；不需要时删除 `/etc/sysctl.d/99-roomusic.conf` 并重启 NAS。

### 安装包和 Compose 方式

应用安装包和下面的 Compose 方式是两套独立的安装，数据不互通，使用相同的网页端口 38988，不能同时运行。原来用 Compose 安装的，换成安装包要重新登记音乐和账号；目前没有迁移工具，继续用 Compose 也可以，更新方式不变。

用 Compose 安装：

1. 在文件管理里建文件夹，例如 `/vol1/1000/docker/roomusic`，把 `compose.prod.yaml` 与改好的 `.env` 放进去。
2. Docker → Compose → 新增项目：名称 `roomusic`，路径选这个文件夹，选择使用已有的 Compose 文件，构建。
3. 如果启动时报“请在 .env 里填写 ROOMUSIC_MUSIC_DIR”，说明这个版本的飞牛没有读 `.env`，改用 `deploy/nas/compose.yaml`。

## 绿联 UGOS Pro

1. 在文件管理里建数据文件夹。
2. Docker → 项目 → 创建：粘贴 `deploy/nas/compose.yaml`，把开头标出的路径改成你的，创建并启动。

## 极空间

极空间的 Docker 能否导入 Compose 取决于系统版本。能导入时按“只有粘贴框”的方式使用 `deploy/nas/compose.yaml`；只能用图形向导时，创建一个容器，参数照 `deploy/nas/compose.yaml` 逐项填写，网络选 host。

## 威联通（Container Station 3）

1. 建共享文件夹或在 `Container` 共享文件夹下建 `roomusic`。
2. Container Station → 应用程序 → 创建：粘贴 `deploy/nas/compose.yaml`，路径写完整路径，例如 `/share/Container/roomusic/data`。
3. 威联通不读取 `.env`，所有设置都直接改在粘贴的内容里。

## TrueNAS SCALE（24.10 以上）

1. 先建好数据集，例如 `/mnt/tank/apps/roomusic`。数据集的 ACL 模式设为 Passthrough，否则数据库初始化时改权限会失败。
2. Apps → Discover Apps → 右上角菜单 → Install via YAML：粘贴 `deploy/nas/compose.yaml`，把开头标出的路径改成你的。

## Unraid

Unraid 原生不支持 Compose，先在应用商店装 **Docker Compose Manager** 插件：

1. Docker 页面底部 Compose → Add New Stack，名称 `roomusic`。
2. 编辑 Compose 文件：粘贴 `compose.prod.yaml`；编辑 env 文件：粘贴 `.env.prod.example` 并填写，数据路径建议放在 `/mnt/user/appdata/roomusic`。
3. Compose Up。

## 添加更多音乐文件夹

例如要添加 qBittorrent 下载目录，在 Compose 的 `app` 服务现有 `volumes` 列表中追加一行，把左侧路径换成实际下载目录：

```yaml
      - ./qbittorrent/downloads:/qbittorrent
```

容器内的挂载位置可以自选，但应避开系统目录，以及 ROOMusic 的数据目录、备份目录和它们的上层目录。重新执行 `docker compose up -d`（NAS 界面中重新部署项目），然后在“目录与扫描”中添加 `/qbittorrent` 或其子目录。

新挂载默认可读写，和 `/music` 一样支持网页上传。以 root 运行时不受文件夹属主限制；以普通用户运行时，取决于这个用户对该文件夹的权限。只想读取时，在挂载末尾加 `:ro`，例如 `./qbittorrent/downloads:/qbittorrent:ro`。上传页会将其标为“只读”，扫描和播放不受影响。

## 以普通用户运行

默认的 root 读不了音乐时（音乐在开了 root_squash 的 NFS 上，root 会被降权），或者你不想让应用以 root 运行，可以改成 NAS 上的一个普通用户：

1. 查这个用户的用户 ID（PUID）和组 ID（PGID）：在 NAS 的终端（SSH）里执行 `id 用户名`，`uid=` 后面是 PUID，`gid=` 后面是 PGID。各家 NAS 第一个用户的默认值：

   | NAS | PUID | PGID |
   | --- | --- | --- |
   | 群晖 | 1026 | 100 |
   | 绿联 | 1000 | 10 |
   | 飞牛 | 1000 | 用 `id` 查 |
   | Unraid | 99 | 100 |
   | TrueNAS | 568 | 568 |

2. 填进去：用 `.env` 的，写 `PUID=1026`、`PGID=100`（换成你的）；用 `deploy/nas/compose.yaml` 的，把 `PUID`、`PGID` 两行改成这两个数，`user: "0:0"` 保持不变（容器启动时先整理目录权限，再切换到这个用户）。
3. 在 NAS 的共享文件夹权限里，给这个用户数据文件夹和音乐文件夹的读写权限。音乐文件夹只给读取也能用，只是不能在网页上传或写入文件标签，上传页会把它标为“只读”。群晖上 `ls` 显示 777 仍读不了时，是 ACL 只授权给了文件夹创建者和 administrators，也要在共享文件夹权限里给这个用户授权。
4. 重新启动。数据文件夹里 `secrets`、`postgres`、`data`、`backups` 的属主，以及以 root 运行时留下的文件，会自动改为这个用户；以后换 PUID 也一样。

## 写入文件标签

所有音乐目录（包括 `/music`）默认关闭标签写入。你可以用管理员账号打开“设置 → 曲库”，在需要的目录旁点击“允许写入文件标签”。如果目录以只读方式挂载，或 ROOMusic 没有写入权限，标签图标上会显示一把锁。

开启后，你仍需手动发起写入。ROOMusic 会在首次写入前保存原标签、封面和歌词，方便你恢复。如果其他软件改动了已写入的标签，恢复时会跳过该文件。

ROOMusic 先在同一文件夹里创建临时副本，在副本上改好标签并核对音频内容没有变化，再把改动写回原文件。原文件的属主、权限和 ACL 都不变。[以普通用户运行](#以普通用户运行)时，这个用户要能写这个文件夹和里面的音乐文件。写回途中断电或重启的，下次启动时用保留的副本补完。有硬链接的文件（常见于做种）会跳过，不会被改动，写入结果里会注明原因。唯一的例外是补完中断的写回：中断后才加上的硬链接指向的是同一个可能只写了一半的文件，仍会补完。

## 国内拉取镜像

应用镜像 `qlqqs/roomusic` 来自 Docker Hub（两容器部署的数据库镜像也是），NAS 自带的镜像加速对它有效。拉取仍然很慢或失败时：

- 在 NAS 的 Docker 设置里配置镜像加速地址或网络代理；或
- 把 `ROOMUSIC_IMAGE`（单文件版本里是 `image:` 一行）改成 `ghcr.io/qlqqs/roomusic`，两边是同一个镜像，标签部分不变。

## 更新

旧项目中有 `ptp` 服务时，先更新 Compose，删除该服务并为 `app` 的 `cap_add` 加入 `NET_BIND_SERVICE`。重新部署时勾选移除已删除服务的容器，或在部署目录执行 `docker compose up -d --remove-orphans`。降级到旧版时一并恢复旧 Compose。

在项目里先“停止”，再“拉取”（或“更新镜像”），然后“启动”（有的平台叫“构建”）。数据都在数据文件夹里，更新不会丢失。
升级前应用会自动备份数据库。

早期安装的项目有应用和数据库两个容器，建议换成单容器：两容器的写法将在以后的版本移除。换的时候先停止并删除项目里的容器（数据文件夹保留），换成新的 Compose 文件，再启动；原来的数据库会自动接管，不用备份恢复。暂时不换的，照常按上面的方式更新即可。旧容器没删掉就启动时，应用会提示“数据库目录正被旧的 postgres 容器使用”，删掉旧容器再启动即可，数据不受影响。详见[生产部署说明](../deploy/production/README.md)的“两容器部署”一节。

## 常见问题

| 现象 | 处理 |
| --- | --- |
| 应用反复重启，日志说缺少密码文件 | 数据文件夹里的 `postgres/` 已有数据库，但 `secrets/postgres_password` 丢了。从备份或旧文件夹找回这个文件；全新安装时删掉 `postgres/` 重新启动 |
| 网页打开了，扫描时看不到音乐 | 以 root 运行时，多半是音乐在网络存储上（开了 root_squash 的 NFS），root 被降权；按[以普通用户运行](#以普通用户运行)改成音乐文件夹属主的 PUID、PGID。已经以普通用户运行时，在 NAS 的共享文件夹权限里给这个用户“读写” |
| 上传页把音乐目录标为“只读” | 挂载末尾加了 `:ro`，或者用的是旧版 Compose，删掉 `/music` 挂载下的 `read_only: true` 后重新启动；以普通用户运行时，还要在 NAS 的共享文件夹权限里给这个用户“读写” |
| 两容器部署：应用反复重启，日志说“无法读取 ROOMUSIC_DB_PASSWORD_FILE”，数据库却正常 | 换过 PUID 后，`secrets/` 还属于旧用户。按上文换成单容器后会自动改回；暂时不换的，在 NAS 终端执行 `sudo chown PUID:PGID 数据文件夹/secrets` 后重启 |
| 应用日志说数据目录不可写 | 数据文件夹在网络存储上，root 被降权，把它放到 NAS 本机的磁盘上；以普通用户运行时，在 NAS 界面里给这个用户读写权限 |
| 38988 端口被占用 | `.env` 方式写 `ROOMUSIC_HTTP_PORT=其他端口`；`deploy/nas/compose.yaml` 方式把 `ROOMUSIC_HTTP_ADDR` 里的 `38988` 改为其他端口 |
| NAS 内存 2 GB 以下，数据库占用偏高 | `.env` 方式写 `ROOMUSIC_PG_SHARED_BUFFERS=256MB`；`deploy/nas/compose.yaml` 方式把 `ROOMUSIC_PG_SHARED_BUFFERS` 改为 `256MB` |
| 应用启动失败，日志说“数据库目录正被旧的 postgres 容器使用” | 从两容器换成单容器时旧容器还在运行。在 NAS 的 Docker 界面停止并删除名为 `roomusic-postgres` 的容器，再启动 |
