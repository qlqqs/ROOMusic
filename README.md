<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/logo-dark.svg">
    <img src="docs/brand/logo.svg" alt="ROOMusic" width="88">
  </picture>
</p>

<h1 align="center">ROOMusic</h1>

<p align="center">
  <strong>你的私人 AI 音乐管家与串流服务</strong><br>
  <em>Your private AI music steward and streaming server</em><br>
  在自己的服务器上对照专辑的原版和重制版，让 AI 管家补全资料，改动可逐项撤销。听歌时，服务器可以为手机和客厅音箱分别调音。
</p>

<p align="center">
  <a href="https://github.com/qlqqs/ROOMusic/releases/latest"><img alt="最新版本" src="https://img.shields.io/github/v/release/qlqqs/ROOMusic"></a>
  <a href="https://github.com/qlqqs/ROOMusic/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/qlqqs/ROOMusic/actions/workflows/ci.yml/badge.svg?branch=main"></a>
  <a href="LICENSE"><img alt="许可证 AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-blue"></a>
</p>

<p align="center">
  <a href="README.en.md">English</a> · <b>简体中文</b>
</p>

<p align="center">
  <a href="#快速开始">快速开始</a> ·
  <a href="#社群">社群</a> ·
  <a href="#私人音乐库对比">产品对比</a> ·
  <a href="docs/install-nas.md">在 NAS 上安装</a> ·
  <a href="deploy/production/README.md">部署说明</a> ·
  <a href="docs/subsonic-clients.md">Subsonic 客户端</a> ·
  <a href="https://github.com/qlqqs/ROOMusic/releases">更新说明</a>
</p>

<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/albums-dark.png"><img src="docs/screenshots/albums-light.png" alt="ROOMusic 的专辑页：专辑封面墙" width="900"></picture>
</p>

## 社群

使用上的问题可以在 QQ 群或讨论区里问；出错或整理结果不对，请提 issue，方便跟踪。

| 去哪儿 | 做什么 |
| --- | --- |
| QQ 群 1126177897 | 安装答疑、交流用法 |
| [讨论区](https://github.com/qlqqs/ROOMusic/discussions) | 使用问题、功能建议、分享你的曲库 |
| [Issues](https://github.com/qlqqs/ROOMusic/issues/new/choose) | 报告问题、整理结果不对 |

请不要在社群里求资源或分享下载链接。

## 私人音乐库对比

✅ 支持　❌ 不支持　— 官方资料尚未确认　·　资料核对于 2026-11-30

| 曲库整理 | ROOMusic<br>开源 | Navidrome<br>开源 | Jellyfin<br>开源 | Roon<br>闭源 | Plexamp<br>闭源 |
| :--- | :---: | :---: | :---: | :---: | :---: |
| AI 自动修正专辑和曲目资料 | ✅ | ❌ | ❌ | — | — |
| 自动整理的修改可单条撤销，也可整批撤销 | ✅ | ❌ | ❌ | — | — |
| 与内置 AI 对话修改曲库资料 | ✅ | ❌ | ❌ | — | ❌ |
| 内置 MCP 服务，可查询和修改曲库资料 | ✅ | ❌ | ❌ | — | — |
| 从音频标签读取厂牌、目录号和条码 | ✅ | ✅ | ❌ | ✅ | — |
| 从外部资料库识别或指定具体发行版 | ✅ | ❌ | ✅ | ✅ | ✅ |
| 不同艺人的合辑归为一张专辑 | ✅ | ✅ | ✅ | ✅ | ✅ |
| 多碟发行归为一张专辑 | ✅ | ✅ | ✅ | ✅ | ✅ |
| 扫描时区分同一目录里混放的专辑 | ✅ | ✅ | ❌ | ✅ | — |
| 并排比较同一专辑各版本的曲目数与音频格式 | ✅ | ❌ | — | ✅ | — |
| 扫描音乐目录建库 | ✅ | ✅ | ✅ | ✅ | ✅ |
| 手动修改专辑资料并保存到曲库数据库 | ✅ | ❌ | ✅ | ✅ | ✅ |

| 播放与兼容 | ROOMusic<br>开源 | Navidrome<br>开源 | Jellyfin<br>开源 | Roon<br>闭源 | Plexamp<br>闭源 |
| :--- | :---: | :---: | :---: | :---: | :---: |
| 从自托管服务器串流自己的音乐文件 | ✅ | ✅ | ✅ | ✅ | ✅ |
| 读取同目录同名的 `.lrc` 歌词 | ✅ | ✅ | ✅ | — | ✅ |
| 读取音频标签里的内嵌歌词 | ✅ | ✅ | ✅ | ✅ | ❌ |
| 服务器在串流前应用均衡与卷积 | ✅ | ❌ | ❌ | ✅ | — |
| 服务器分析音频，按声音找相似曲目 | ✅ | ❌ | ❌ | ❌ | ✅ |
| 队列放完后自动续播相似曲目 | ✅ | ❌ | ❌ | ✅ | ✅ |
| 按听歌习惯每天从自己的曲库生成推荐歌单 | ✅ | ❌ | ❌ | ❌<br>每日推荐需连接 TIDAL / Qobuz | ✅ |
| 用一句话描述，让 AI 从自己的曲库生成歌单 | ✅ | ❌ | ❌ | ❌ | ✅ 需 Plex Pass 与 OpenAI 密钥 |
| 多端同步播放（应用内编组或同步会话） | ✅ Squeezelite、AirPlay、Sonos | ❌ | ✅ Jellyfin Web 同步会话 | ✅ RAAT、AirPlay、Sonos 等 | ✅ Caldera 播放端 |
| 从官方应用投放（DLNA / AirPlay / Cast） | ✅ DLNA / AirPlay 1、2 / Cast | ❌ | ✅ AirPlay / Cast<br>DLNA 需官方插件 | ✅ AirPlay 1、2 / Cast | ✅ AirPlay / Cast |
| 服务器提供 Subsonic 兼容接口 | ✅ | ✅ | ❌ | — | — |

各产品按 2026-11-30 时的公开稳定版核对（Navidrome 0.65.0、Jellyfin 12.4、Roon 2.75.1、Plex Media Server 1.43.5 与 Plexamp 4.50.20），只认官方文档、官方代码与官方发布说明；Plexamp 一列包含管理曲库的 Plex Media Server。
Navidrome、Jellyfin 只算内置功能，需另装的官方插件在格内注明。ROOMusic 的 AI 修正和对话需要先接入模型。发现有误请[提 issue](https://github.com/qlqqs/ROOMusic/issues)。

## 截图

<p align="center">
  <img src="docs/screenshots/steward-demo.gif" alt="动图：向管家提问，管家查询曲库后给出整理方案" width="900"><br>
  <sub>AI 管家查曲库、列整理方案，修改前先给你看</sub>
</p>

<table>
  <tr>
    <td width="50%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/curation-dark.png"><img src="docs/screenshots/curation-light.png" alt="外部匹配的模型修正：每项修正都附依据，可以单张撤销"></picture><br><sub>模型修正都附依据，可以单项或整张撤销</sub></td>
    <td width="50%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/album-versions-dark.png"><img src="docs/screenshots/album-versions-light.png" alt="对比版本：两个版本的厂牌、条码、介质并排，不同处标出"></picture><br><sub>同一张专辑的多个版本并排对比</sub></td>
  </tr>
  <tr>
    <td width="50%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/player-lyrics-dark.png"><img src="docs/screenshots/player-lyrics-light.png" alt="全屏播放器，右侧逐行同步歌词"></picture><br><sub>全屏播放器与逐行同步歌词</sub></td>
    <td width="50%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/daily-mix-dark.png"><img src="docs/screenshots/daily-mix-light.png" alt="概览页上的每日推荐卡片"></picture><br><sub>每日推荐：按听歌习惯每天从曲库挑一份歌单</sub></td>
  </tr>
</table>

<details>
<summary>更多截图：信号路径、参数均衡与手机界面</summary>
<br>

<table>
  <tr>
    <td width="50%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/signal-path-dark.png"><img src="docs/screenshots/signal-path-light.png" alt="信号路径：服务器上的每一步处理"></picture><br><sub>信号路径：服务器上的每一步处理都看得到</sub></td>
    <td width="50%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/peq-dark.png"><img src="docs/screenshots/peq-light.png" alt="参数均衡编辑器：均衡曲线和滤波器"></picture><br><sub>参数均衡，可以粘贴导入耳机均衡曲线</sub></td>
  </tr>
</table>

<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/mobile-home-dark.png"><img src="docs/screenshots/mobile-home-light.png" alt="手机上的概览页" width="240"></picture>
  <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/mobile-steward-dark.png"><img src="docs/screenshots/mobile-steward-light.png" alt="手机上的管家对话" width="240"></picture>
  <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/mobile-player-dark.png"><img src="docs/screenshots/mobile-player-light.png" alt="手机上的全屏播放器" width="240"></picture>
</p>

</details>

截图跟随系统的浅色或深色配色显示，来自作者自己的曲库。

## 功能

### 听歌

- 无缝播放、交叉渐变、音量均衡；ALAC、DSD 和 CUE 分轨由服务器解码，在浏览器里直接播放
- 歌词逐行同步，来自内嵌标签、同名 `.lrc` 文件或自动整理
- 搜索不区分繁简和写法
- 服务器分析每首歌的声音，从一首歌、一张专辑或一位艺人出发播放听感相近的曲目；队列放完后自动续播
- 每日推荐：按每位成员的听歌习惯，每天从曲库挑一份歌单，常听的风格里混进你还没怎么听过的歌（管理员在“设置 › 推荐”里开启）
- 对管家说“来点下雨天听的安静的歌”，它按声音标签和你的听歌记录从曲库挑歌，给出草稿，可以接着改，满意了再保存为歌单
- 每位成员自己的音效：参数均衡（可导入耳机均衡曲线）、卷积、采样率转换与 Headroom
- 在一个页面上遥控另一台设备的播放
- 网页可以装到手机主屏幕，锁屏界面显示正在播放并能控制

### 播放到哪里

| 设备或客户端 | 连接方式 | 说明 |
| --- | --- | --- |
| 浏览器、手机主屏幕 | 网页 | 电脑、iPhone、Android 都能装成应用 |
| 功放、电视、播放软件 | UPnP/DLNA | 自动发现，音效照常生效 |
| Chromecast、Nest 音箱 | Google Cast | 自动发现 |
| HomePod、Apple TV、Mac | AirPlay 2 | 自动发现；多台编组同步，新老 AirPlay 设备可同组 |
| Sonos | Sonos 原生 / AirPlay 2 | 自动发现，每台一行；Sonos 之间由 Sonos 自己同步，与 HomePod 等同组时自动改用 AirPlay |
| piCorePlayer、moOde 等 Squeezelite 播放器 | SlimProto | 原采样率无损，最高 768 kHz；多台编组同步，服务器逐帧补偿时钟漂移，偏差约 1 ms |
| Symfonium、Feishin、Amperfy 等 | OpenSubsonic | 收藏、评分、歌单、歌词、听歌记录与网页互通；点唱机模式遥控播放区。见[设置方法](docs/subsonic-clients.md) |
| Claude Code 等 MCP 客户端 | MCP | 用访问令牌查曲库、放歌。见[接入说明](docs/steward-mcp.md) |

局域网设备由管理员打开，可以设置成员之间是否共享设备。

### 整理

- 修正发行信息、调整归组、合并或拆分艺人，在艺人页上传图片、编辑简介或指定 MusicBrainz / Wikidata 条目，在专辑页编辑介绍
- 自动整理：从 MusicBrainz 等开放资料库补封面、歌词、空着的信息、艺人图片与简介，以及专辑介绍，拿不准的交给模型判断
  - 简介和介绍中文、英文各存一份，每个人看到自己界面语言的那份，没有时显示另一种
  - 打开后不需要手动整理，也不需要确认：标签能定的由程序马上定，开放资料库在后台按限流慢慢补，程序定不了的交给模型
  - 模型的修改要有佐证才写入：开放资料库、库里其他专辑的写法，或带引用的网页；没有佐证的记为“未采用的建议”，可以查看、手动采纳
  - 每项自动修改都能单条或整批撤销；没有标签、没有声纹、文件名里也没有信息的文件仍需手动整理
- 开放资料库查不到的艺人交给“网络搜索”，由模型联网找出对应的 MusicBrainz 条目
- 开放资料库和插件缺少中文或英文介绍的艺人和专辑，打开“模型补全”后由模型自动联网补写开启整理的账号所用语言的那份，每段带引用网页，引用的网页要确实搜到过、含有该名字才写入
- 安装第三方数据源插件，插件在沙箱里运行，见[插件开发说明](docs/plugins.md)
- 管家：接入你自己的模型服务，用对话查曲库、放歌、整理资料；修改前可以先确认，也可以交给另一次模型调用审查

### 家庭与管理

- 一位管理员整理曲库、添加成员、重置成员密码；成员各自有播放历史、收藏、歌单和 1–5 星评分
- 扫描和整理都不改动音乐文件；可以定时扫描
- 管理员可以把整理结果写入文件标签，让其他播放器也读到；只写进逐个授权过的音乐目录，写前保存原标签，可以恢复
- 管理员可以在网页上把文件或文件夹上传到选定的音乐目录，保留原有结构，传完自动扫描入库；同名的已有文件不会被覆盖
- 每天自动备份数据库，升级和降级前也会备份；网页上可以立即备份、下载、上传和恢复备份，也可以设置保留几天或几份
- 管理员自己忘了密码，在服务器上用命令重置

### 支持的格式

FLAC、ALAC 与 AAC（.m4a）、MP3、Ogg Vorbis、Opus、WAV、AIFF、APE、WavPack、DSD（DSF、DFF，含 DST 压缩），以及 CUE 分轨。

## 快速开始

需要 Docker 与 Docker Compose v2。用群晖、飞牛、绿联、威联通、TrueNAS、Unraid 等 NAS 的 Docker 界面安装，
见[在 NAS 上安装](docs/install-nas.md)，不需要命令行。飞牛 fnOS 也可以直接装应用安装包（fpk）。

命令行安装：

```bash
mkdir roomusic && cd roomusic
curl -fL -o compose.yaml https://raw.githubusercontent.com/qlqqs/ROOMusic/main/compose.prod.yaml
curl -fL -o .env https://raw.githubusercontent.com/qlqqs/ROOMusic/main/.env.prod.example
chmod 600 .env
```

编辑 `.env`，填写音乐目录。应用默认以 root 运行，能读取任意属主的音乐；想以普通用户运行时，填写它的用户与组 ID：

```ini
ROOMUSIC_MUSIC_DIR=/path/to/music     # 音乐目录的绝对路径
# PUID=1000
# PGID=1000
```

启动：

```bash
docker compose up -d --wait
```

打开 `http://<主机>:38988`，创建管理员，在“目录与扫描”添加 `/music`，扫描完成后就可以听歌了。

只有一个容器，数据库内置在里面，密码在首次启动时自动生成。数据都在部署目录里的 `secrets/`、`postgres/`、`data/` 和 `backups/`，由 Docker 自动创建。
默认容器名是 `roomusic-server`，你可以在 `.env` 中修改。应用内置 AirPlay 2 精确对时，使用 UDP 319/320。

**装到手机主屏幕**：iPhone、iPad 用 Safari 打开，点分享按钮，选“添加到主屏幕”（主屏幕窗口和 Safari 不共享登录，第一次要重新登录）；
Android 用 Chrome 菜单里的“安装应用”；电脑上点 Chrome、Edge 地址栏右侧的安装按钮。

### 接入模型（可选）

不配模型也能正常用：听歌、扫描，以及按标签和开放资料库的自动补全都照常进行；要在几种可能里挑一种的，程序不猜，保持原样，配了模型再交给模型。

自动整理里的模型判断、网络搜索和管家用的都是你自己的模型服务，在“设置 › Agent › 模型”里填地址和密钥。
支持 OpenAI Chat Completions、OpenAI Responses 和 Anthropic Messages 三种接口，下面这些服务填上地址就能识别：

- 云端：OpenAI、Anthropic、Google Gemini、DeepSeek、OpenRouter、Groq、Mistral、xAI、Moonshot、硅基流动、智谱、Ollama 云端
- 本机：Ollama、LM Studio、vLLM

其他兼容这三种接口的服务也可以直接填。

### 升级

```bash
docker compose pull && docker compose up -d --wait
```

早期安装的应用和数据库两个容器的部署建议换成单容器，两容器的写法将在以后的版本移除；换法见[部署说明](deploy/production/README.md)的“两容器部署”一节，暂时不换的照常这样升级。

当前运行的版本，管理员在左上角品牌旁就能看到，点开是“设置 › 关于”。
默认跟随 `latest`。要固定或降级版本，把 `.env` 里的 `ROOMUSIC_VERSION` 改成具体版本（不带 `v`），再执行同样的命令。
数据库结构变化前会自动备份；遇到无法自动回退的版本，应用不会启动，日志会给出恢复备份的命令。

端口、反向代理、备份恢复、排查等见[部署说明](deploy/production/README.md)。

## 匿名统计

ROOMusic 默认每天向项目发送一次匿名统计：版本、曲库规模的分档、用到了哪些功能。不含曲目、文件名、账号或 IP。
可以在“设置 › 匿名统计”里关闭，或者首次启动前在 `.env` 里设置 `ROOMUSIC_INSIGHTS_DISABLED=true`，一次都不发送。
发送的字段见[匿名统计说明](docs/insights.md)。

## 文档

| 想做的事 | 看这里 |
| --- | --- |
| 在 NAS 上用图形界面安装 | [在 NAS 上安装](docs/install-nas.md) |
| 配置、反向代理、备份恢复、排查 | [部署说明](deploy/production/README.md) |
| 用手机或桌面的 Subsonic 客户端听歌 | [用 Subsonic 客户端连接](docs/subsonic-clients.md) |
| 让 Claude Code 等 MCP 客户端连进来 | [用 MCP 客户端连接](docs/steward-mcp.md) |
| 写一个数据源插件 | [插件开发说明](docs/plugins.md) |
| 了解匿名统计发送了什么 | [匿名统计说明](docs/insights.md) |
| 查看每个版本的变化 | [Releases](https://github.com/qlqqs/ROOMusic/releases) |

## 参与开发

欢迎提交问题和改动；较大的改动请先开 issue 说明想解决的问题。提交要求和贡献者许可协议见[参与贡献](CONTRIBUTING.md)。

后端是 Go，前端是 React 与 TypeScript，数据库是 PostgreSQL 18。工具链由 [mise](https://mise.jdx.dev/) 管理：

```bash
mise install
cp .env.dev.example .env.dev   # 填写本地 PostgreSQL 密码
make dev                       # PostgreSQL + Go 后端（8080）+ Vite（5173）
```

测试、外部接口 mock、局域网设备的假接收端和发布流程见[开发与测试环境](docs/development-environment.md)；
长期规则见[架构决策](docs/architecture/architecture-decisions.md)，界面设计见[前端设计依据](frontend/DESIGN.md)。

## 致谢

自动整理的资料来自 [MusicBrainz](https://musicbrainz.org/)、Cover Art Archive、[LRCLIB](https://lrclib.net/)、[AcoustID](https://acoustid.org/)、
Wikidata、Wikimedia Commons、维基百科、Fanart.tv 和 TheAudioDB；音频解码与转换使用 [FFmpeg](https://ffmpeg.org/)。
随附的第三方程序与数据见[第三方组件与许可](THIRD-PARTY-NOTICES.md)。

## 友情链接

- [LINUX DO](https://linux.do/)：新的理想型社区

## 许可证

Copyright (C) 2026 qlqqs

ROOMusic 以 [GNU Affero 通用公共许可证第 3 版](LICENSE)（AGPL-3.0-only）发布：可以自由使用、修改和分发；
分发修改版，或者把修改版作为网络服务提供给他人使用时，需要以同一许可公开修改后的源码。
