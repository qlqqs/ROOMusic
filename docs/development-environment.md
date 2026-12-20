# 项目开发与测试环境

本文记录 ROOMusic 的开发与测试约定。本机环境说明见 `~/.codex/AGENT.md`；通用工作约定见项目根目录的 `AGENTS.md`。

## 工具链

Go 与 Node 版本由仓库根目录的 `.mise.toml` 固定。进入项目后执行：

```bash
mise trust
mise install
mise exec -- go version
mise exec -- node --version
```

## 工作目录

以下路径均相对于当前项目工作目录：

- `temp/dev/`：本项目开发数据。
- `temp/`：临时文件、合成测试素材与每次测试的部署目录。
- `temp/` 整体加入 Git 忽略规则；临时文件按日期归档到 `temp/archive/YYYY-MM-DD/`。
- `.trellis/tasks/archive/`：Trellis 归档任务只留本机，加入 Git 忽略规则。`task.py archive` 移动任务后，因为归档目录被忽略，会提示并跳过自动提交；
  这时手动提交源任务目录的删除（以及被改写的父子任务 `task.json`）：`git add -A .trellis/tasks/<任务目录>` 后提交。
  spec 与文档引用归档文档时写成不带链接的路径文字，并注明“本机归档”。

## 本地开发

Go 和 Node 在宿主机运行，PostgreSQL 由根目录的 `compose.dev.yaml` 提供，只监听 `127.0.0.1`；Vite 与 Go 后端监听 `0.0.0.0`，局域网设备可以访问。

```bash
mise install
cp .env.dev.example .env.dev # 填写本地 PostgreSQL 密码
make dev                    # PostgreSQL + Go 后端（8080）+ Vite（5173）
```

前端修改热更新，Go 和迁移文件修改会自动重启后端（结束整个后端进程组，等端口释放后再启动）；后端启动后很快退出时按 1、2、4…秒退避重启，最长间隔 30 秒。`Ctrl-C` 一起停止。开发和生产可以在同一台机器上同时运行，互不影响。

- `make dev-reset`：清空开发库的业务数据，保留迁移。
- `./scripts/reset-password.sh <用户名>`：开发环境重置密码。
- 播放 ALAC 需要 ffmpeg：运行 `./scripts/ffmpeg-pinned.sh` 取出固定版本，或使用系统自带的 ffmpeg，并把路径写进 `ROOMUSIC_FFMPEG_PATH`。

前端构建产物不提交：`npm run build` 写入被忽略的 `backend/cmd/roomusic/web/dist`，生产镜像构建时会重新生成。本地直接运行 Go 后端而没有构建前端时，接口照常可用，页面返回“前端未构建”的提示。

## 测试

```bash
(cd backend && go test ./...)                 # 后端单元测试，没有测试库时跳过集成测试
./scripts/test-integration.sh                 # 用一次性 PostgreSQL 18 跑集成测试
(cd frontend && npm ci && npm run lint && npm run typecheck && npm run test)
(cd frontend && npm run test:e2e)             # Playwright，不需要启动后端
```

## 发布

先在 `main` 上提交更新说明 `docs/releases/vX.Y.Z.md`，再检查并打标签：

```bash
scripts/release-check.sh vX.Y.Z               # 只读检查，缺少或为空的更新说明会失败
git tag -a vX.Y.Z -m "ROOMusic vX.Y.Z" && git push origin vX.Y.Z
```

更新说明写给使用者，中英双语：先写中文，单独一行 `---` 分隔，再写内容相同的英文。每种语言都是开头一句概括本版，
再按下面的顺序分组，没有内容的分组省略，中英两部分的分组一一对应：

| 中文标题 | 英文标题 | 写什么 |
| --- | --- | --- |
| `## ⚠️ 升级注意` | `## ⚠️ Upgrade notes` | 升级前后要做的事和要知道的影响：数据库迁移、Compose 或环境变量调整、降级影响、首次启动或扫描变慢 |
| `## 安全` | `## Security` | 安全问题的修复 |
| `## 新功能` | `## New features` | 新增的功能和入口 |
| `## 改进` | `## Improvements` | 已有功能的变化、提速和体验调整 |
| `## 修复` | `## Fixes` | 修复的问题，写成用户看到的现象 |

分组里每条以 `- ` 开头，先用粗体写一句话（如 `- **每日推荐。** 管理员在……`），再接说明；说明里指向仓库文件时写成
`https://github.com/qlqqs/ROOMusic/blob/vX.Y.Z/...` 的绝对地址，Release 页面上的相对链接会失效。`scripts/release-check.sh`
会核对上述格式。镜像地址、完整变更链接和社群入口由发布流程追加在末尾，不用手写。

推送标签后，GitHub Actions 会确认该提交在 `main` 上的 CI 已经通过，然后构建 amd64 和 arm64 镜像，推送到
`ghcr.io/qlqqs/roomusic`，同时复制到 Docker Hub 的 `qlqqs/roomusic`（仓库变量 `DOCKERHUB_IMAGE` 与密钥
`DOCKERHUB_USERNAME`、`DOCKERHUB_TOKEN` 配齐时；发布后核对两边的清单摘要一致），并以这份更新说明发布 Release。

## 浏览器测试与截图

Playwright 只用 Chromium。本机缺 Chromium 的系统库（`libatk` 等）时，`apt-get download` 后 `dpkg -x` 解到 `temp/` 下，
运行时用 `LD_LIBRARY_PATH` 指向解出的库目录；对回环地址不走代理（`NO_PROXY=127.0.0.1,localhost`）。

截图与文字显示核对需要中文字体，否则中文显示为方块。不用 sudo 的装法：

```bash
apt-get download fonts-noto-cjk
dpkg -x fonts-noto-cjk_*.deb fonts-noto-cjk
mkdir -p ~/.local/share/fonts/noto-cjk ~/.config/fontconfig/conf.d
cp fonts-noto-cjk/usr/share/fonts/opentype/noto/NotoSansCJK-{Regular,Bold}.ttc ~/.local/share/fonts/noto-cjk/
cp fonts-noto-cjk/usr/share/fontconfig/conf.avail/70-fonts-noto-cjk.conf ~/.config/fontconfig/conf.d/
```

第二个文件按页面语言选字形：页面是 `lang="zh-CN"`，所以用简体字形，不会落到日文字形。前端字体栈里有 `"Noto Sans CJK SC"`，
截图看到的就是它；真实设备上用的是苹方、微软雅黑等系统字体，截图核对不能代替真实设备上的查看。

## Docker 隔离约定

开发项目名使用 `roomusic-compose-dev`；每次集成测试使用 `roomusic-compose-test-` 加随机后缀；生产使用独立项目名。不同项目各自使用网络及目录，开发和测试由 Compose 生成容器名；生产使用可配置的固定容器名。

应用端口（Vite、Go 后端）绑定 `0.0.0.0`，便于局域网设备访问；开发和测试的 PostgreSQL 只绑定 `127.0.0.1`。开发使用独立端口，测试由脚本选取空闲端口。开发、测试与两容器生产部署的 PostgreSQL 使用同一个钉死镜像；单容器生产部署的内置数据库来自 Alpine 的 `postgresql18` 软件包，CI 校验它与钉死镜像主版本一致。测试容器限制 CPU 与内存，数据库集成和端到端测试串行运行。

`./scripts/test-integration.sh` 可以用 `ROOMUSIC_TEST_RUN` 缩小范围，用 `ROOMUSIC_TEST_SHARD=i/n` 只跑匹配测试按名字轮流分成 n 份后的第 i 份；CI 把集成测试分 10 片、e2e 分 3 片并行运行。

仅清理当前测试项目及其临时目录，不执行全局 prune。测试仅使用合成数据，不访问现有实例的配置、凭据或数据。

## 外部接口 mock

在仓库根目录运行 `make mock-upstream`，默认监听 `127.0.0.1:18090`。另一个终端运行：

```bash
ROOMUSIC_UPSTREAM_MOCK_URL=http://127.0.0.1:18090 mise exec -- make dev
```

后端启动时会警告并列出 mock 地址。MusicBrainz、Cover Art Archive、LRCLIB、AcoustID、Tavily，以及五个艺人资料源 Wikidata、Wikimedia Commons、维基百科、Fanart.tv、TheAudioDB 都会连接该地址。AcoustID 的应用密钥和用户密钥、Fanart.tv 项目密钥（个人密钥可选）、TheAudioDB 密钥及 Tavily 搜索密钥按设置页要求填写虚构值即可。模型与 SearXNG 的地址分别在管家设置中填写：

| 用途 | 基础地址 |
| --- | --- |
| OpenAI 兼容（自动检测优先选 Responses） | `http://127.0.0.1:18090/openai/v1` |
| 单独试用 Chat Completions 的探测回退 | `http://127.0.0.1:18090/openai/chat/v1` |
| Anthropic Messages | `http://127.0.0.1:18090/anthropic` |
| SearXNG | `http://127.0.0.1:18090/searxng` |

默认模型是 `mock-model` 与 `mock-reviewer`。管理员可以使用回环端点，成员的模型和 SearXNG 端点沿用实例的成员放行名单。

### 切换情景与查看请求

```bash
mock=http://127.0.0.1:18090
curl "$mock/_mock/scenarios"
curl -X PUT "$mock/_mock/scenarios/musicbrainz" --json '{"scenario":"unavailable","retry_after":5}'
curl -i "$mock/musicbrainz/ws/2/release/30000000-0000-4000-8000-000000000001"
curl "$mock/_mock/requests?service=musicbrainz&limit=10"
curl -X POST "$mock/_mock/reset"
```

环境里设了 `http_proxy` 等代理变量时，对回环地址的请求也会走代理，`curl` 加 `--noproxy '*'` 或设置 `NO_PROXY=127.0.0.1,localhost`。

每个服务可独立选择 `ok`、`not_found`、`unavailable`、`rate_limited`、`timeout`、`slow`、`malformed`、`drop`。限流和不可用的 `retry_after` 单位为秒，默认 2；`slow` 的 `delay_ms` 单位为毫秒，默认 3000。请求记录按最新在前返回，最多保留 500 条，`status: 0` 表示尚未发出响应头。重置清空记录并将全部情景恢复为 `ok`。后端命中已有响应缓存时不会发出请求，试验故障可选一个尚未查询的发行或使用新的开发数据目录。

启动时也可指定端口和初始情景：

```bash
make mock-upstream MOCK_ADDR=127.0.0.1:18091 MOCK_ARGS='-scenario lrclib=slow -scenario tavily=rate_limited'
```

### 合成数据与模型脚本

`backend/internal/upstreammock/testdata/catalog.json` 列出所有固定 ID、碟片曲序、时长、歌词和指纹。例如发行《潮线以北》的单碟版 MBID 为 `30000000-0000-4000-8000-000000000001`，第一首《潮汐信箱》时长 180 秒、ISRC 为 `QMZ9X2400001`。指纹 `mock-tide` 命中该录音，`mock-ambiguous` 有两个候选，`mock-empty` 返回空结果。这些指纹用于接口调用。试用扫描可给合成曲库打上相应 MBID。

艺人资料样本的 MBID 前缀均为 `10000000-0000-4000-8000-`。库中已有艺人 MBID 对应且开启自动整理后，可用以下样本核对图片与简介的回退。

| MBID 尾段 | 艺人 | mock 提供的资料 |
| --- | --- | --- |
| `000000000001` | 纸屿（海岸二重奏） | Fanart.tv 两张不同赞数的头像、TheAudioDB 图片及中英文简介、Wikidata Q900001 的 Commons 图片和中英文维基百科条目 |
| `000000000002` | Hollow Meridian | 仅 TheAudioDB 图片及中英文简介，中文带脚注标记 |
| `000000000003` | 纸屿（独奏者） | 所有资料源均为空 |
| `000000000004` | 盐风小组 | 仅 Commons 图片，MusicBrainz 无链接，Wikidata 的 P434 反查指向 Q900004 |

五个源的基础路径分别为 `/wikidata`、`/commons`、`/wikipedia`、`/fanarttv` 和 `/theaudiodb`。图片请求也留在 mock 服务。用 `/_mock/scenarios/fanarttv` 切换故障后，可查看该艺人的图片是否从下一来源补上。已有图片可在整理记录中撤销；相同来源条目的抑制标记会一并生效。TheAudioDB 路径中的密钥在 `/_mock/requests` 中显示为 `***`。

将 `backend/internal/upstreammock/testdata/` 复制到 `temp/mock-data/`，编辑 `catalog.json` 以及其中引用的图片。示例脚本可保存为 `temp/mock-script.json`：

```json
{
  "models": ["mock-model", "mock-reviewer"],
  "rules": [
    {
      "when": {"last_user_contains": "试查发行", "tool_available": "search_music_metadata"},
      "reply": {"tool_calls": [{"name": "search_music_metadata", "arguments": {"entity": "release", "query": "潮线以北", "limit": 1}}]}
    },
    {
      "when": {"tool_result_contains": "潮线以北"},
      "reply": {"text": "找到了《潮线以北》。"}
    }
  ]
}
```

`when` 中的条件同时成立时命中，按文件顺序取首条；`model` 可限定模型名。运行目标会切换到 `backend/`，所以自定义参数写成：

```bash
make mock-upstream MOCK_ARGS='-data ../temp/mock-data -script ../temp/mock-script.json'
```

数据源插件的 mock 前缀是 `/plugins/<插件标识>/<上游标识>`，请求记录可按 `service=plugins` 过滤。歌词示例提供合成歌词与艺人简介。两个查歌示例分别返回扁平曲目和嵌套专辑，均可用“潮汐信箱”和“纸屿”查到原版与精选集两条候选。各包的构建和试用步骤见[示例歌词源](../backend/plugins/examples/lyrics-demo/README.md)、[扁平目录](../backend/plugins/examples/track-flat-demo/README.md)和[专辑档案](../backend/plugins/examples/track-nested-demo/README.md)。

### Compose 试用实例

在与试用容器同架构的 Linux 宿主机上，用项目工具链构建独立二进制：

```bash
mkdir -p temp
(cd backend && CGO_ENABLED=0 mise exec -- go build -o ../temp/roomusic-upstream-mock ./cmd/roomusic-upstream-mock)
```

如果试用 Compose 文件在项目根目录，可在试用项目中加入以下服务。应用与 mock 加入同一个项目网络，应用服务的环境变量设为 `ROOMUSIC_UPSTREAM_MOCK_URL=http://upstream-mock:18090`。模型和 SearXNG 设置中的主机也使用 `upstream-mock:18090`。

```yaml
services:
  upstream-mock:
    image: alpine:3.23@sha256:f3d55900449227ae9e237ede521e7b665d53a253b42065ba90b9db9275e198ad
    volumes:
      - ./temp/roomusic-upstream-mock:/mock:ro
    entrypoint: ["/mock", "-addr", "0.0.0.0:18090"]
```

## 开发用 UPnP 假渲染器

在宿主机上启动一个渲染器，终端会输出带局域网 IPv4 和实际端口的 HTTP 基址。

```bash
cd backend
mise exec -- go run ./cmd/roomusic-fake-renderer -name 客厅 -addr 0.0.0.0:0
```

在开发实例打开管理员设置里的“局域网设备”，即可发现“客厅”。同机网卡禁用组播回送时，在输出的基址后加 `/description.xml`，用完整描述地址手动添加。另一终端可用 `-name 书房 -rel-time zero` 启动第二台，模拟持续播放时 `GetPositionInfo` 的 `RelTime` 一直为零。多网卡环境可在 `-addr` 中写要公告的局域网 IPv4。

播放时用 `curl --noproxy '*' "$base/_fake/state"` 查看当前 URI、播放状态、音量、位置、拉取字节数、采样率和位深，其中 `base` 取终端输出的地址。按 Ctrl-C 会发送下线公告并结束拉流。

## 开发用 Google Cast 假接收端

```bash
cd backend
mise exec -- go run ./cmd/roomusic-fake-cast -name 客厅Cast -addr 0.0.0.0:0
```

终端输出 CASTV2 端口与状态接口地址。在“局域网设备”里打开 Google Cast 即可发现；组播不回送时，按 `IP:端口` 手动添加并选择“Google Cast”。`-fixed-volume` 模拟音量只能在设备上调的接收端。
播放时用 `curl --noproxy '*' "<状态接口地址>/_fake/state"` 查看加载的地址、播放状态、音量与拉取字节数。

## AirPlay 测试接收端

```bash
sg docker -c scripts/test-airplay.sh              # AirPlay 2（含 nqptp）与 classic 两个 shairport-sync 接收端
sg docker -c 'scripts/test-airplay.sh --ptp'      # 只跑原生 PTP、端口占用与播放中失去时钟
```

应用在测试网络内监听 UDP 319/320。脚本用管理员会话读取 `GET /api/v1/admin/diagnostics/ptp`，带 `?peer=<局域网 IPv4>` 时可检查指定接收端的选钟状态。端口占用轮先绑定两个端口，失钟轮让应用跟随测试网络内的 linuxptp 主钟，首曲输出后阻断延迟测量，并在接收端仍在线时核对 NTP 回退和第二曲音频。

接收端运行在独立的 Docker 网络里，PCM 写到临时目录后与合成信号比对；不在宿主机绑定 UDP 319/320。脚本结束时清理自己的容器、网络与目录。
