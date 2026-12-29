# 部署说明

ROOMusic 生产环境只有一个容器，默认名称为 `roomusic-server`。PostgreSQL 18 数据库内置在应用容器里，由应用启动和停止，只在容器内部通信，不对外开端口。应用自带备份和 ffmpeg。Linux 上应用默认使用宿主机网络以发现局域网渲染器。

已经在用应用和数据库两个容器的部署建议换成单容器，两容器的部署文件将在以后的版本移除，见第 3 节“两容器部署”。
宿主机需要 Docker Engine 24 或更新版本，以及 Docker Compose v2.20.1 或更新版本。下文命令都在部署目录里执行。

数据全部存放在部署目录的宿主机文件夹中，不创建 Docker 数据卷。

## 1. 安装

部署文件从 `main` 下载，镜像默认使用 `latest`：

```bash
mkdir -p /srv/roomusic && cd /srv/roomusic
curl -fL -o compose.yaml https://raw.githubusercontent.com/qlqqs/ROOMusic/main/compose.prod.yaml
curl -fL -o .env https://raw.githubusercontent.com/qlqqs/ROOMusic/main/.env.prod.example
chmod 600 .env
```

编辑 `.env`，必填音乐目录：

| 变量 | 填写内容 |
| --- | --- |
| `ROOMUSIC_MUSIC_DIR` | 音乐目录的绝对路径，需要应用用户可读写（默认以 root 运行，不受属主限制），挂载到 `/music`；只读时不能在网页上传 |

启动服务：

```bash
docker compose up -d --wait
```

打开 `http://<主机>:38988`，**先创建管理员，再开放公网访问**。在“目录与扫描”添加 `/music` 或其子目录，扫描完成后即可浏览和播放；
在“成员”页添加其他账号。

应用首次启动时生成随机数据库密码并保存到 `secrets/postgres_password`，重建和升级时继续使用。数据库已有数据但密码文件缺失或为空时，应用不会启动，请从备份恢复该文件。

目录结构：

```text
roomusic/
├── compose.yaml
├── .env
├── secrets/postgres_password
├── postgres/
├── data/
└── backups/
```

Docker 自动创建挂载目录。应用容器启动时先整理 `secrets/`、`postgres/`、`data/` 和备份目录的属主与权限，再以设定的用户运行。数据库数据在 `postgres/18/roomusic/`。检查配置使用 `docker compose config --quiet`。

在仓库根目录安装时，复制 `.env.prod.example` 为 `.env.prod` 并填写音乐目录，然后执行 `docker compose -f compose.prod.yaml --env-file .env.prod up -d --wait`。

固定镜像版本时，使用该版本配套的 Compose 文件。

### 添加更多音乐文件夹

例如要添加 qBittorrent 下载目录，在 Compose 的 `app` 服务现有 `volumes` 列表中追加一行，把左侧路径换成实际下载目录：

```yaml
      - ./qbittorrent/downloads:/qbittorrent
```

容器内的挂载位置可以自选，但应避开系统目录，以及 ROOMusic 的数据目录、备份目录和它们的上层目录。重新执行 `docker compose up -d`（NAS 界面中重新部署项目），然后在“目录与扫描”中添加 `/qbittorrent` 或其子目录。

新挂载默认可读写，和 `/music` 一样支持网页上传。以 root 运行时不受文件夹属主限制；以普通用户运行时，取决于这个用户对该文件夹的权限。只想读取时，在挂载末尾加 `:ro`，例如 `./qbittorrent/downloads:/qbittorrent:ro`。上传页会将其标为“只读”，扫描和播放不受影响。

### 可选设置

都有默认值，需要时再填：

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `ROOMUSIC_IMAGE` | `qlqqs/roomusic` | 应用镜像仓库；同一镜像也发布在 `ghcr.io/qlqqs/roomusic` |
| `PUID`、`PGID` | `0`、`0` | 应用的用户和组 ID。默认 root，可读取任意属主的音乐，网页上传的文件沿用所在文件夹的属主，数据库以容器内的 postgres 用户运行；改为普通用户时，该用户需要能读写音乐目录，应用和数据库都以该用户运行，重启时 `secrets`、`data` 与备份目录的属主，以及 `postgres`、`data` 与备份目录里属主不对的文件，会自动改为该用户（换过 PUID 也一样）。音乐在开了 root_squash 的 NFS 上时 root 会被降权、可能读不了，这时改为音乐目录属主的 UID、GID |
| `ROOMUSIC_VERSION` | `latest` | 镜像版本；固定或降级时填具体版本，不带 `v` |
| `ROOMUSIC_APP_CONTAINER_NAME` | `roomusic-server` | 应用固定容器名，同机多实例分别设置 |
| `ROOMUSIC_HTTP_PORT` | `38988` | 应用监听的 IPv4 网页及音频流端口 |
| `ROOMUSIC_LAN_URL` | 空 | 设备可达的 HTTP 基址，须含端口，例如 `http://192.168.1.10:38988`。留空时取发现设备的本机网卡地址和应用监听端口 |
| `ROOMUSIC_BACKUP_DIR` | `./backups` | 可指定其他宿主机目录 |
| `ROOMUSIC_BACKUP_HOUR` | `3` | 每天几点后自动备份，0–23 |
| `ROOMUSIC_TIMEZONE` | `Asia/Shanghai` | 自动备份使用的时区 |
| `ROOMUSIC_BACKUP_KEEP_DAYS` | `14` | 网页上从未设置过自动清理时，备份保留几天 |
| `ROOMUSIC_ALLOWED_ORIGINS` | 空 | 反向代理改写了 Host 时使用，见第 5 节 |
| `ROOMUSIC_PG_SHARED_BUFFERS` | 自动 | 数据库缓存。不填时取可用内存（容器设了内存上限时取较小者）的八分之一，范围 256MB–2GB；要固定时填具体值，例如 `1GB` |
| `ROOMUSIC_PG_WORK_MEM` | `16MB` | 数据库单个排序、连接可用的内存 |
| `ROOMUSIC_PG_MAINTENANCE_WORK_MEM` | `256MB` | 数据库建索引、清理时可用的内存 |
| `ROOMUSIC_PG_MAX_WAL_SIZE` | `4GB` | 两次检查点之间允许的预写日志量，只占磁盘，大曲库扫描时减少整页写入 |
| `COMPOSE_PROJECT_NAME` | `roomusic-server` | 项目名；同机多个实例分别设置 |

应用自身的内存软上限默认取可用内存（容器设了内存上限时取较小者）的一半，最低 768 MiB。要自己指定时，在 Compose 的 `app` 服务 `environment` 里加一行 `GOMEMLIMIT: "4GiB"`，填 `"off"` 表示不设上限；只写在 `.env` 里不会生效。启动日志的“Go 内存软上限”一行是实际取值。

指定其他备份目录时，在 `.env` 写 `ROOMUSIC_BACKUP_DIR=/srv/roomusic-backups`。

使用已有备份目录时，确保应用用户可读写该目录与其中的备份文件。

运行命令的终端里不要设置同名的 `ROOMUSIC_*` 或 `COMPOSE_*` 环境变量，它们会覆盖 `.env`。

### 大曲库（十万张专辑以上）

- **文件监听名额**：每个音乐子目录占一个 inotify 监听名额。宿主机的 `fs.inotify.max_user_watches` 不够时，ROOMusic 不注册监听，这个音乐根改为按“目录与扫描”里设的间隔定时扫描，日志里有 `library.scan.watch_fallback`（`reason=registration_failed`，带 `directories` 和 `max_user_watches`）。ROOMusic 会给同一用户的其他程序留出约一成名额（上限很小时最多留一半）。要恢复实时监听，在宿主机调大上限：

  ```bash
  echo fs.inotify.max_user_watches=1048576 | sudo tee /etc/sysctl.d/90-roomusic.conf
  sudo sysctl --system
  ```

  然后在“目录与扫描”里对这个音乐根扫描一次，成功后自动恢复实时监听。每个名额约占 1 KB 内核内存，只按实际目录数占用。
- **磁盘空间**：`data/` 里除数据库外，下面三类文件随曲库增大：
  - 受管封面 `data/artwork/`：从音乐文件和文件夹里复制出的封面原图与下载的外部封面，每张约 0.3–2 MB，20 万张专辑约 60–200 GB。
  - 封面缩略图 `data/cache/subsonic-art/`：网页和 Subsonic 客户端按显示尺寸生成，专辑网格里的每张约 30–60 KB，20 万张都浏览过约 6–12 GB；全屏播放等场合用的大图每张约 100–250 KB。原图删除时一并删除，每周清掉没有原图的文件。停止应用后可以删除这个目录，用到时重新生成。
  - 声音相似索引 `data/cache/similar/`：每首约 1.8 KB（240 万首约 4.4 GB），重写时临时需要两份的空间。停止应用后可以删除这个目录，下次启动时从数据库重建。

## 2. 日常命令

| 操作 | 命令 |
| --- | --- |
| 状态 | `docker compose ps` |
| 日志 | `docker compose logs -f --tail 200 app` |
| 版本 | `docker compose exec app /app/roomusic --version` |
| 立即备份 | `docker compose exec app /app/roomusic backup` |
| 重置密码 | `docker compose exec app /app/roomusic reset-password <用户名>`；该账号会在所有设备上退出登录，Subsonic API 密钥和管家访问令牌全部作废，相关客户端要重新配置 |
| 进入数据库 | `docker compose exec app sh -c 'PGPASSWORD=$(cat /run/secrets/postgres_password) psql -h /tmp/roomusic-postgres -U roomusic roomusic'` |
| 停止（保留数据） | `docker compose stop` |
| 启动 | `docker compose up -d --wait` |

重置密码时输入两次新密码，不需要停服务，成功后该账号在所有设备上退出登录。提示尝试次数太多时，等一分钟再试。

备份和重置密码要用 `exec` 在运行中的容器里执行，直接使用正在运行的数据库。`docker compose run --rm app ...` 会另起一个容器，应用运行时它拿不到数据库，会提示先停止应用。

在 `.env` 里设了 `PUID` 时，立即备份要加 `-u` 以应用的身份执行，例如 `docker compose exec -u 1000:1000 app /app/roomusic backup`（换成你的 `PUID:PGID`）。不加时备份文件归 root，重启应用前网页上下载和恢复都会提示找不到。

## 3. 升级与降级

默认使用 `latest`，升级时运行：

```bash
docker compose pull && docker compose up -d --wait
docker compose exec app /app/roomusic --version
```

如果你的 Compose 中有独立的 `ptp` 服务，请删除该服务，在 `app.cap_add` 中加入 `NET_BIND_SERVICE`，然后执行 `docker compose pull` 和 `docker compose up -d --remove-orphans`。后一个命令会移除旧对时容器。只换镜像时，旧容器会因找不到入口而反复重启，应用缺少绑定 UDP 319/320 的权限。HomePod、Sonos Era 等必须使用 PTP 的设备会显示“精确对时不可用”，兼容设备改用 NTP。降级时，请同时恢复包含 `ptp` 服务的旧 Compose。

从原有 bridge 配置升级时，保留部署目录、项目名、容器名、密码文件和数据挂载，下载新版 `compose.yaml`。网络改为 host，应用直接监听 `0.0.0.0:${ROOMUSIC_HTTP_PORT:-38988}`，直接访问时登录限速按 TCP 对端地址区分。先用 `ss -ltn` 核对 HTTP 端口和回环数据库端口（默认 55439）是否可用；HTTP 端口可沿用本实例之前发布的端口。同机多实例分别指定 HTTP 端口、数据库端口、项目名和固定容器名，再执行上面的升级命令。现有 `postgres/` 和账号继续使用。

从旧版包含 `init` 的 Compose 切换时，先更新部署文件，并执行一次 `docker compose up -d --wait --remove-orphans`，清除该项目遗留的初始化容器；已有目录和密码继续复用。固定名称变更会重建应用和数据库容器，安排在维护窗口执行。

要固定或降级版本，把 `.env` 里的 `ROOMUSIC_VERSION` 改成具体版本（不带 `v`），再执行同样的命令。

升级后会自动删除旧的 ALAC 转码缓存。

应用先启动内置数据库，等它接受连接；数据库在做崩溃恢复等耗时工作时，每 30 秒记录一次 `platform.embedded_db.waiting`（两容器部署等待外部数据库时记录 `platform.database.waiting`）。数据库就绪后，应用会比较自己的数据库结构和数据库里的现状：

- **结构没变**：直接启动。
- **升级需要改结构**：先自动备份，再升级数据库；备份失败则不升级、不启动。
- **降级**：先自动备份，再把新版本做过的结构改动撤回。撤回会删掉新功能产生的数据，这些数据仍保留在刚才的备份里。
- **无法自动撤回**：应用不会启动，数据库保持不变，日志会给出要恢复的备份文件和完整命令。按第 4 节恢复，或者把版本改回去。

降级到不支持服务端播放区的版本后，各设备的播放队列会清空；降级前的队列保留在自动备份里。

旧版本镜像使用该版本的 Compose 和凭据配置；新部署文件不能直接搭配 v0.6.0 及更早镜像。

`0.1.0` 不认识网页上设置的自动清理，只按 `ROOMUSIC_BACKUP_KEEP_DAYS` 清理旧备份。如果在网页上把保留天数设成了“不限”或比这个值更长，
降级前先把 `ROOMUSIC_BACKUP_KEEP_DAYS` 调大，不然降级后第一次备份完成时会按它删掉更早的备份。再升级回来，网页上的设置照常生效。

升级到带匿名统计的版本后，应用默认每天向 `roomusic.org` 发送一次匿名统计，新实例满 24 小时后才开始；管理员首次登录会看到说明。
不想发送时，在 `.env` 里加 `ROOMUSIC_INSIGHTS_DISABLED=true` 再执行升级命令，或者在网页“设置 › 匿名统计”里关闭。字段说明见[匿名统计说明](../../docs/insights.md)。

带版本号的构建默认每天从 GitHub 检查一次最新正式版。管理员可在网页“设置 › 关于”关闭“检查新版本”。要在部署时关闭，在 `.env` 中设置 `ROOMUSIC_UPDATE_CHECK_DISABLED=true` 后执行升级命令；此时网页开关不可更改。

应用通过宿主机网络为 AirPlay 2 设备提供精确对时。同一台机器上已经运行 shairport-sync、nqptp 或其他 PTP 程序时端口会被占用：
应用照常工作，兼容设备改用普通对时，HomePod、Sonos Era 等必须精确对时的设备在“局域网设备”里显示“精确对时不可用”。

### 两容器部署

早期版本的部署包含应用和 PostgreSQL 两个容器（默认 `roomusic-app`、`roomusic-postgres`）。建议换成单容器：两容器的部署文件将在以后的版本移除，移除后不再提供和测试这种部署。

换成单容器时，数据和密码原样沿用，不需要备份恢复：

```bash
docker compose down
curl -fL -o compose.yaml https://raw.githubusercontent.com/qlqqs/ROOMusic/main/compose.prod.yaml
docker compose pull && docker compose up -d --wait
```

`.env` 里的音乐目录、端口、`PUID` 等设置继续有效。一定要先 `down`：旧的数据库容器还在运行时，应用会拒绝启动并提示“数据库目录正被旧的 postgres 容器使用”，数据不受影响，执行 `docker compose down` 后再启动即可。

首次启动时，应用把 `postgres/18/docker/` 改名为 `postgres/18/roomusic/` 后接管。以后即使旧的数据库容器又被启动，它也只会新建一个空的 `postgres/18/docker/`，碰不到原来的数据；确认不再需要后可以删掉这个空目录，以及残留的旧容器（`docker rm roomusic-postgres`）。

退回两容器：`docker compose down`，把 `postgres/18/roomusic/` 改名回 `postgres/18/docker/`，换回 `compose.external-db.yaml`，再 `docker compose up -d --wait`。

暂时不换的，照常执行上面的升级命令：Compose 里配置了 `ROOMUSIC_DATABASE_URL`，应用就连接外部数据库，不会启动内置数据库。两容器的部署文件在移除前保留为 [`deploy/production/compose.external-db.yaml`](compose.external-db.yaml)，`ROOMUSIC_POSTGRES_CONTAINER_NAME`、`ROOMUSIC_DB_PORT` 在这份文件里仍然可用；取新版部署文件时下载这一份，不要下载 `compose.prod.yaml`。

两容器部署的曲库在 8 千个发行以上、又要从 v0.8.17 及更早版本直接升级时，先把数据库的 `max_locks_per_transaction` 调到 512：在 `compose.external-db.yaml` 的 postgres 启动命令末尾加上 `-c max_locks_per_transaction=512`，再执行升级命令；6 万个发行以上调到 2048。不调的话，迁移会报 `out of shared memory`（53200）并回滚，每次启动都失败。内置数据库已默认使用 2048。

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

### Squeezelite 播放器（SlimProto）

在“设置 › 局域网设备”打开 SlimProto 后，ROOMusic 在 TCP/UDP 3483 上等待播放器连接。piCorePlayer、moOde 等系统里的 Squeezelite 会自动查找服务器；
它已经配置成连接别的服务器（例如 Lyrion Music Server）时，把服务器地址改成这台机器的局域网 IP。同机已经运行 Lyrion Music Server 时 3483 被占用，
设置页会提示端口被占用，停掉它后自动恢复。

USB 解码器直接插在这台机器上时，可以在 ROOMusic 旁边运行一个 Squeezelite 容器，让解码器成为一台 SlimProto 设备。在部署目录里：

```bash
curl -fL -o compose.squeezelite.yaml https://raw.githubusercontent.com/qlqqs/ROOMusic/main/deploy/production/compose.squeezelite.yaml
curl -fL -o squeezelite.Dockerfile https://raw.githubusercontent.com/qlqqs/ROOMusic/main/deploy/production/squeezelite.Dockerfile
docker build -f squeezelite.Dockerfile -t roomusic-squeezelite:2.0.0-1613 .
docker compose -f compose.yaml -f compose.squeezelite.yaml up -d
```

镜像从固定的 Squeezelite 上游提交在本机编译，不需要另找第三方镜像；已有带 Squeezelite 的镜像时，把 `ROOMUSIC_SQUEEZELITE_IMAGE` 设成它，跳过构建。

容器使用 host 网络并映射 `/dev/snd`；`ROOMUSIC_SQUEEZELITE_OUTPUT` 是 ALSA 输出设备名（`squeezelite -l` 可以列出），`ROOMUSIC_SQUEEZELITE_NAME` 是设备列表里显示的名称。

## 4. 备份与恢复

管理员在“设置 › 备份”可以查看备份状态、立即备份、下载和删除备份文件（可以勾选多份一起删除）。默认每天上海时间 3 点后自动备份一次，保留 14 天；
每次升级或降级改动数据库前也会备份一次。

同一页的“自动清理”可以设置保留天数和保留份数，两项都可以选“不限”：超过天数的、多出份数的旧备份会在每次备份完成后删除，
最新的一份始终保留。保存时如果会删掉已有的备份，会先确认要删几份。网页上设置过之后，`ROOMUSIC_BACKUP_KEEP_DAYS` 就不再起作用；
设置保存在备份目录里，重启或恢复数据库都不会改变它，换了备份目录则回到默认值。

备份只包含数据库，不含音乐文件和 `data/`；需要异地保护时，把备份文件另存到其他机器。
备份里有账号等私人数据，请妥善保管，只恢复可信来源的文件。

### 从网页恢复

在“设置 › 备份”中点击某一份备份的“恢复”，核对文件内记录的备份时间和大小，也可以点击“上传”从电脑选择备份。上传按最多 32 MB 分块传输，校验通过后自动打开恢复确认框。取消确认时，文件仍在列表中，保留期限从上传完成时起算。备份来自更新版本时，请先升级 ROOMusic 再恢复。

确认后，应用会中断所有人的播放并重启。应用先备份当前数据库，再用选定的备份替换数据库。恢复后，使用备份中的账号登录。在“设置 › 备份”查看最近一次恢复结果，也可以选择这次生成的“恢复前”备份撤回。

恢复失败时，如果数据库尚未改动，应用会直接启动；如果已经改动，应用会自动退回到恢复前的数据。退回也失败时，应用会停止启动，并在日志中给出包含恢复前备份文件名的命令。按下一节操作，命令行恢复成功后即可重新启动。

降级到不支持网页恢复的版本后，已上传的备份仍在磁盘上，旧版本的备份列表和自动清理会忽略这些文件。

### 应用无法启动时用命令行恢复

把备份文件放进备份目录（自动备份已经在里面了），然后只用文件名执行，例如 `roomusic-20261106-030000-manual.dump`：

```bash
docker compose stop app
docker compose run --rm app restore <备份文件名> && docker compose up -d --wait
```

命令会显示备份信息。输入提示中的数据库名（默认 `roomusic`）并回车确认。常规命令行恢复会先备份当前数据库。网页恢复退回失败时，请选用日志列出的恢复前备份；命令会保留这份文件，并在成功后解除启动阻塞。命令失败时请按输出提示处理。

### 整目录迁移

1. 执行 `docker compose down` 停止部署。
2. 使用 `rsync -a --numeric-ids` 或 `cp -a` 复制整个部署目录，保留属主和权限。音乐及另行指定的备份目录一并复制或保持可访问。
3. 在目标机器使用相同版本的 ROOMusic（两容器部署还要用相同的 PostgreSQL 主版本），调整 `.env` 中的外部路径，执行 `docker compose up -d --wait`。

复制 PostgreSQL 数据文件前需要停止服务。日常在线备份继续使用应用的数据库备份功能，再另存配置、密码文件、应用数据和音乐。

## 5. 反向代理

反向代理要原样转发浏览器的 Host（包括端口）和 Origin。nginx 写法：

```nginx
proxy_set_header Host $http_host;
```

不要用 `$host`，它会丢掉 `:8888` 这样的端口。Host 被改写时，页面能打开，但登录、收藏等操作会失败，
页面提示“请用正确的网址打开页面后重试。”，局域网直连不受影响。

无法修正反向代理时，在 `.env` 列出所有访问入口，再执行 `docker compose up -d`：

```ini
ROOMUSIC_ALLOWED_ORIGINS=http://192.168.1.10:38988,https://music.example.com:8888
```

每个入口都要写完整网址，不支持通配符和路径。应用不读取 `X-Forwarded-*` 或 `Forwarded` 头，改它们没有用。

Cookie 的 Secure 属性会跟随访问协议自动设置，不需要额外配置。局域网 IP 和公网域名各自登录。
经反向代理访问的用户共用同一个登录限速来源。

Subsonic 客户端经 `/rest/` 访问，原样转发即可，不受 Host 与 Origin 检查影响；它和网页登录共用同一个限速来源，见[用 Subsonic 客户端连接](../../docs/subsonic-clients.md)。

### 播放区事件流与渲染流

事件流 `/api/v1/me/playback/events` 与渲染流 `/api/v1/me/playback/zones/{zone_id}/streams/{seq}` 都是长响应：

- 禁止响应缓冲。应用会发送 `X-Accel-Buffering: no`；代理不能忽略它，其他代理需要显式关闭缓冲。
- 上游读超时至少 **60 秒**（事件流每 15 秒发送心跳）。
- 不压缩 `text/event-stream`，避免压缩器积攒事件导致延迟。应用自身已按 gzip 压缩其余响应（网页脚本、接口数据、Subsonic 列表），代理不需要再压缩。

可在现有 nginx 播放区代理 location 中加入下列设置（沿用原有 `proxy_pass` 与 Host 转发）：

```nginx
proxy_buffering off;
proxy_read_timeout 60s;
gzip off;
```

其他代理也须设置等效选项。若别的设备上的播放变化很久才出现，先检查事件流是否被缓冲或压缩。

## 6. 固定子网

只适用于两容器部署：单容器使用宿主机网络，没有项目网络。Docker 默认自动分配子网，可能和局域网地址冲突。需要固定时，在部署目录新建 `compose.override.yaml`：

```yaml
networks:
  roomusic:
    ipam:
      config:
        - subnet: 10.203.50.0/24
```

选一个不冲突的网段。已经启动过的实例要改子网，先 `docker compose down`（不要加 `-v`），再 `docker compose up -d --wait`。

## 7. 排查

- **日志**：应用输出 JSON 日志，每个请求一条 `http.request.completed`，带请求 ID、路由、状态码和耗时；
  不记录查询参数、请求体、Cookie、密码和完整音乐路径。容器日志按 10 MB × 5 个文件轮转。
- **健康检查**：`/readyz`，就绪才返回 200；`/healthz` 只看进程能否响应。应用先监听端口再启动数据库和迁移，大库升级期间 `/readyz` 返回 503 并带 `phase`（`database`、`restoring`、`migrating`、`starting`），网页显示“正在启动或升级数据库”，完成后自动刷新。
- **什么都放不了**：多半是启动时 ffmpeg 自检失败，看日志里 `playback.render.unavailable` 的 `reason`。
  所有播放都经服务器处理，渲染器不可用时任何格式都放不了，浏览和其他功能照常。
- **登录或收藏报 403**：多半是反向代理改写了 Host，看日志里 `identity.origin.rejected` 的 `origin` 和 `host`，按第 5 节处理。
- **升级后应用一直不就绪**：看日志里的数据库迁移提示，按第 3、4 节处理。
- **应用启动失败，日志说“数据库目录正被旧的 postgres 容器使用”**：从两容器换到单容器时没有先 `docker compose down`，按第 3 节“两容器部署”处理。
- **命令行提示“数据库正被另一个 ROOMusic 进程使用”**：应用正在运行时用了 `docker compose run`。备份和重置密码改用 `docker compose exec`；恢复先 `docker compose stop app`。
- **数据库报错**：数据库的输出在应用日志里，事件名 `platform.embedded_db.output`。

`ROOMUSIC_AUDIO_ANALYSIS=off` 可关闭后台音频分析（默认 `on`）；ffmpeg 路径沿用 `ROOMUSIC_FFMPEG_PATH`。
分析线程数（同时分析的曲目数，1–16，默认 1）在“设置 › 推荐 › 音频分析”里调整，即时生效；网页没调整过时沿用 `ROOMUSIC_AUDIO_ANALYSIS_WORKERS`（旧用法）。正在播放和队列里的曲目总是先分析，扫描期间也照常分析。
声音分析（相似曲目、自动续播、每日推荐所用）由管理员在同一处开关和暂停，页面显示估计的剩余时间；音乐文件越多耗时越长，可能需要几天。新安装默认关闭，升级前已有曲目的实例保持开启；`ROOMUSIC_SONIC_ANALYSIS=off` 强制关闭，网页开关停用。
