# Journal - qlqq (Part 2)

> Continuation from `journal-1.md` (archived at ~2000 lines)
> Started: 2026-11-14

---



## Session 53: 生产部署自动初始化与目录持久化发布 v0.6.1
<!-- trellis-session: v=2 fp=1feb04743e5a8b01 -->

**Date**: 2026-11-14
**Task**: 生产部署自动初始化与目录持久化发布 v0.6.1
**Branch**: `main`

### Summary

独立分支实现、合入 main 并发布 v0.6.1；CI 与 amd64/arm64 镜像发布全部通过，现有实例未操作。

### Main Changes

- Compose 初始化密码、目录持久化、取消固定容器名，统一凭据文件读取；同步安装文档和运行规范。

### Git Commits

| Hash | Message |
|------|---------|
| `605ae244` | feat(deploy): 自动初始化数据库密码并使用目录持久化 |
| `c86ed934` | docs(release): 部署更新版本定为 v0.6.1 |

### Testing

- [OK] scripts/release-check.sh v0.6.1 通过；GitHub CI 43571948571 四组门禁通过；Release 43573042873 成功。复用本机最小测试与真实隔离部署验证，未重复全量本地测试。

### Status

[OK] **Completed**

### Next Steps

- 生产部署未执行；主工作区历史 DSP 归档及 temp 忽略规则改动继续保持未提交。


## Session 54: 界面按钮布局与设置页整理：合入与归档
<!-- trellis-session: v=2 fp=c2380fc3662e4d47 -->

**Date**: 2026-11-14
**Task**: 界面按钮布局与设置页整理：合入与归档
**Branch**: `main`

### Summary

参考主流音乐应用整理专辑详情与曲目行、播放栏与全屏播放器、信号路径、设置页分组卡片、侧栏歌单封面与列表页工具条；更新单元测试、e2e、前端规范与构建产物。用户确认验证通过后快进合入 main，删除 feat/ui-layout-polish 分支与 worktree，未推送。

### Git Commits

| Hash | Message |
|------|---------|
| `092dd21c` | feat(frontend): 共用控件支持菜单分组、设置卡片行与曲目行动作显隐 |
| `52e74585` | feat(frontend): 侧栏歌单封面、搜索入口与列表页工具条 |
| `ee06cc36` | feat(frontend): 专辑详情页头与曲目行整理 |
| `d63ab7db` | feat(frontend): 设置页改为分组卡片 |
| `e2ba27e6` | feat(frontend): 播放栏、信号路径与全屏播放器整理 |
| `941d33b0` | fix(frontend): 信号路径测量格改为两列，避免取值挤到相邻格 |
| `64710096` | docs(frontend): 记录界面布局与交互约定 |
| `c96c1b9e` | test(frontend): 按新界面更新单元测试并补充新交互用例 |
| `d28a88f8` | fix(frontend): 窄屏收藏菜单项补“重新读取”，全屏里中性标签提高对比度 |
| `65bcd1f5` | test(frontend): 按新界面更新 e2e 并补充浏览器用例，更新构建产物 |
| `5d0622c2` | chore(trellis): 记录界面布局整理任务文档与执行进度 |

### Status

[OK] **Completed**


## Session 55: 界面交互最终验收
<!-- trellis-session: v=2 fp=f18e2bda1958e9ec -->

**Date**: 2026-11-15
**Task**: 界面交互最终验收
**Branch**: `feat/ui-interaction-polish`

### Summary

A–E 集成后完成全量基线、定向复验与逐项视觉核对，修复菜单闪关、手机空队列设备入口及设备悬停对比度，记录样机差异并同步规范。

### Main Changes

- 更新生产内嵌资源、设计规范及四份最终验收报告。

### Git Commits

| Hash | Message |
|------|---------|
| `a0f6fb91` | fix(ui): 修复最终验收发现的菜单与设备交互问题 |

### Testing

- [OK] 全量基线加定向复验：单测 4026 通过、1 条外部样本条件跳过；模拟浏览器 592 通过；相关真实服务 15/15 通过；lint、类型检查、构建及文档链接检查通过。

### Status

[OK] **Completed**

### Next Steps

- 主分支集成与推送尚未执行，随后清理分区工作目录和旧分支；任务保持进行中。


## Session 56: 界面交互合入主分支并推送
<!-- trellis-session: v=2 fp=fabd418d2b546982 -->

**Date**: 2026-11-15
**Task**: 界面交互合入主分支并推送
**Branch**: `main`

### Summary

按用户要求合入 main 并推送，保留未跟踪资料及验收证据，清理六个任务和分区工作目录、本地分支，归档任务。

### Git Commits

| Hash | Message |
|------|---------|
| `f0b8c0fe` | merge: 合入界面交互第二轮整理及最终验收 |
| `78985c25` | docs: 记录界面交互合并推送与工作目录清理 |

### Testing

- [OK] 合并无冲突；前后端与最终验收版本一致，复用此前测试；归档后的文档链接和截图索引检查通过。

### Status

[OK] **Completed**

### Next Steps

- 本任务已完成。


## Session 57: 管家 C2：运行时与只读工具
<!-- trellis-session: v=2 fp=ee9947fbacf664d6 -->

**Date**: 2026-11-16
**Task**: 管家 C2：运行时与只读工具
**Branch**: `main`

### Summary

完成管家运行时、两种模型协议适配、出站与密钥、16 个只读工具和 15 条接口；两轮审查修复与补测；ADR 0005 按实现修订三处（D6）。未做：竞态检测、真实模型端点验证、会话历史长度上限。

### Git Commits

| Hash | Message |
|------|---------|
| `e5253127` | feat(steward): 管家运行时与只读工具（C2） |

### Status

[OK] **Completed**


## Session 58: 管家 C3：MCP 服务与个人访问令牌
<!-- trellis-session: v=2 fp=5da1ef8997240d2d -->

**Date**: 2026-11-16
**Task**: 管家 C3：MCP 服务与个人访问令牌
**Branch**: `steward-c3-mcp`

### Summary

新增 /api/v1/mcp（官方 Go SDK，无状态，兼容两代握手）与个人访问令牌（签发、列出、吊销，只存哈希），认证失败按来源限速并告警；设置页新增访问令牌栏目；补登记 C2 遗漏的接口样例合同。真实 Claude Code 试用待用户执行；-race 与 e2e 未运行。

### Git Commits

| Hash | Message |
|------|---------|
| `7242322d` | feat(steward): MCP 服务与个人访问令牌（C3） |

### Status

[OK] **Completed**


## Session 59: 管家 C4：对话页与 Agent 设置栏目
<!-- trellis-session: v=2 fp=f0e0b7b12b9ae93d -->

**Date**: 2026-11-16
**Task**: 管家 C4：对话页与 Agent 设置栏目
**Branch**: `steward-c4-chat`

### Summary

实现对话面板与整页、流式显示、会话管理、Agent 设置栏目；后端加名字提示词与继续接口；两轮独立审查共 24 项已修。未做全量测试、竞态检测与真实模型试用。

### Git Commits

| Hash | Message |
|------|---------|
| `8e9bb3b8` | feat(steward): 对话页与 Agent 设置栏目（C4） |

### Status

[OK] **Completed**


## Session 60: 管家 C5：播放与个人库工具、页面上下文
<!-- trellis-session: v=2 fp=d8d0cd48014d8463 -->

**Date**: 2026-11-16
**Task**: 管家 C5：播放与个人库工具、页面上下文
**Branch**: `steward-c5-personal`

### Summary

规划 C5–C10；实现 C5：personal 范围放开、21 个工具、页面上下文；独立审查 1 缺陷 5 疑点已修。未做浏览器核对与真实模型试用。

### Git Commits

| Hash | Message |
|------|---------|
| `6345be12` | feat(steward): 播放与个人库工具、页面上下文（C5） |

### Status

[OK] **Completed**


## Session 61: 管家 C6：写操作确认、整理工具、operator 模式
<!-- trellis-session: v=2 fp=e0eaf9229179d109 -->

**Date**: 2026-11-16
**Task**: 管家 C6：写操作确认、整理工具、operator 模式
**Branch**: `steward-c6-writes`

### Summary

方案确认接口、12 个治理与撤销工具、operator 模式、方案卡片；两轮隔离数据库测试与只读审查后修复

### Git Commits

| Hash | Message |
|------|---------|
| `ec131357` | feat(steward): 写操作确认方案、目录整理工具、operator 模式（C6） |

### Status

[OK] **Completed**


## Session 62: 管家 C7：审查子代理与 steward 模式
<!-- trellis-session: v=2 fp=88682d8b12d3bd65 -->

**Date**: 2026-11-16
**Task**: 管家 C7：审查子代理与 steward 模式
**Branch**: `steward-c7-review`

### Summary

steward 模式下由独立模型调用逐项审查修改方案；审查不可用时不执行。后端两轮测试 106+33 通过，前端 e2e 5 通过；全量测试与真实模型未执行。

### Git Commits

| Hash | Message |
|------|---------|
| `11da0b64` | feat(steward): 审查子代理与 steward 模式（C7） |

### Status

[OK] **Completed**


## Session 63: 管家 C8：联网
<!-- trellis-session: v=2 fp=3fef6aee0a0280ca -->

**Date**: 2026-11-16
**Task**: 管家 C8：联网
**Branch**: `steward-c8-web`

### Summary

搜索来源（SearXNG、Tavily、模型自带）、fetch_page、MusicBrainz 工具、Responses 协议；审查后修复 F1–F10，后端第二轮 152 用例通过；真实端点试用未执行

### Git Commits

| Hash | Message |
|------|---------|
| `5efebb05` | feat(steward): 联网搜索、网页读取与音乐资料查询（C8） |

### Status

[OK] **Completed**


## Session 64: 管家 C9：应用配置与诊断工具
<!-- trellis-session: v=2 fp=c3d004588382eb56 -->

**Date**: 2026-11-16
**Task**: 管家 C9：应用配置与诊断工具
**Branch**: `steward-c9-config`

### Summary

24 个配置与诊断工具；library/identity 服务层抽取；日志环白名单脱敏；审查与测试发现的问题已修复，收窄重跑 87 个叶子用例通过。

### Git Commits

| Hash | Message |
|------|---------|
| `bd53d8d2` | feat(steward): 应用配置与诊断工具（C9） |

### Status

[OK] **Completed**


## Session 65: 管家 C10：记忆、历史摘要与后台运行
<!-- trellis-session: v=2 fp=f39bd3336301c64c -->

**Date**: 2026-11-16
**Task**: 管家 C10：记忆、历史摘要与后台运行
**Branch**: `steward-c10-memory`

### Summary

运行与请求解耦、接回接口、未读标记、每用户记忆、历史摘要；审查修复 F1–F13 并收窄复测；-race 未执行

### Git Commits

| Hash | Message |
|------|---------|
| `e525bcdf` | feat(steward): 记忆、历史摘要与后台运行（C10） |

### Status

[OK] **Completed**


## Session 66: 管家 C11：验收对照与文档同步
<!-- trellis-session: v=2 fp=16d341490e49c2e9 -->

**Date**: 2026-11-16
**Task**: 管家 C11：验收对照与文档同步
**Branch**: `steward-c11-acceptance`

### Summary

A1–A13 证据对照写入父任务 acceptance.md；路线图、决定索引、产品合同、MCP 文档同步；真实环境试用未做

### Git Commits

| Hash | Message |
|------|---------|
| `ae7b1ba5` | docs(steward): M6 验收对照与文档同步（C11） |

### Status

[OK] **Completed**


## Session 67: 界面细节走查与优化
<!-- trellis-session: v=2 fp=8d74a9da7da85da2 -->

**Date**: 2026-11-24
**Task**: 界面细节走查与优化
**Branch**: `main`

### Summary

以普通用户身份在合成曲库上逐页走查桌面与手机界面，去掉重复与无意义的显示（专辑曲目表的重复艺人/作曲栏、概览重复的正在播放卡片、空区块、重复说明），理顺音乐目录页与播放栏，修正手机端对齐与遮挡；发现并修正封面容器查询导致的首次绘制卡顿。

### Git Commits

| Hash | Message |
|------|---------|
| `c33f0a0e` | feat(ui): 界面细节走查，去掉重复与无意义的显示 |
| `7587c8ee` | chore(task): 界面细节走查的规划与验收记录 |

### Status

[OK] **Completed**


## Session 68: 走查遗留五项
<!-- trellis-session: v=2 fp=b62d2d9c45a42475 -->

**Date**: 2026-11-25
**Task**: 走查遗留五项
**Branch**: `main`

### Summary

混合目录无专辑标签曲目归“未知专辑”、AAC 不记位深、艺人页“参与的专辑”、桌面常驻音量条、未配置时手机不占管家标签

### Git Commits

| Hash | Message |
|------|---------|
| `f378a820` | feat: 收拾界面走查遗留的五处问题 |
| `9e984f34` | chore(task): 走查遗留五项的规划记录 |

### Testing

- [OK] vitest 全量 4855 通过（agent-settings 一例整套并行时超时、单独通过）；Playwright 受影响 11 个文件 403 通过；Go ingest/parser 单测与两项定向集成测试通过（测试代理执行）

### Status

[OK] **Completed**


## Session 69: 局域网设备：协议审查、SlimProto 单台与编组、软件替代验证、服务器端漂移补偿
<!-- trellis-session: v=2 fp=8ba855c40a49056f -->

**Date**: 2026-11-25
**Task**: 局域网设备：协议审查、SlimProto 单台与编组、软件替代验证、服务器端漂移补偿
**Branch**: `main`

### Summary

无实机条件下改用软件替代验证：Squeezelite 跳帧修正在持续音上有明显咔哒（高频 +74–91 dB）；版本矩阵覆盖 piCorePlayer 9/10/11.1、moOde、Debian，修复 1479 前版本 352.8 kHz 起播卡住（output_threshold 上限）。按 qlqq 选择实现 SlimProto 编组服务器端漂移补偿：成员流解码后 Kaiser-sinc 局部拉伸插删单帧再编码、主设备比特完美、回归估计 ppm 前馈；+100 ppm 稳态 p95 0.92 ms、无硬修正，调整点高频最多 +5 dB。定因并修复测试读端欠载误判。父任务归档，Snapcast 暂缓保留，Bridge 记为后续候选。

### Git Commits

| Hash | Message |
|------|---------|
| `a664d7c2` | fix(slimproto): 高采样率起播门槛不超过默认输出缓冲，兼容 1479 前的 Squeezelite |
| `81418dac` | test: SlimProto 跳帧可听性录音与 Squeezelite 发行版版本矩阵 |
| `6cdb2516` | docs(task): 软件替代验证结论与版本矩阵 |
| `d91f13f3` | feat(slimproto): 编组成员服务器端漂移补偿 |
| `deb95e5c` | test: 漂移补偿单元测试与真实播放器验收，修正读端欠载误判 |
| `40382704` | docs: 漂移补偿合同、README 与任务记录 |

### Status

[OK] **Completed**


## Session 70: OpenSubsonic 规划增补与 foundation 实现
<!-- trellis-session: v=2 fp=3d568e9325032301 -->

**Date**: 2026-11-25
**Task**: OpenSubsonic 规划增补与 foundation 实现
**Branch**: `main`

### Summary

评分子任务加入并拆出“我的评分页与管家评分工具”子任务；平均评分、半星不做的理由入档。foundation：Codex astra 实现后端（/rest 外壳、三种鉴权、迁移 0081 密码副本与实例开关、PasswordObserver），返工一处（加密失败不影响网页登录与改密）；Codex sol 写 12 个测试与 9 份样本；主代理写账号页第三方客户端一组与设置 › 第三方客户端开关、前端测试；新增 subsonic-contracts.md，secret 包移到 platform/secret 单独提交，合入 main。

### Git Commits

| Hash | Message |
|------|---------|
| `830580e6` | chore(task): 规划 OpenSubsonic 兼容接口与个人评分 |
| `04337fa3` | refactor(secret): 实例密钥包移到 platform/secret |
| `7615dbce` | feat(subsonic): OpenSubsonic 鉴权与协议骨架 |
| `a4d766a7` | merge: 合入 OpenSubsonic 鉴权与协议骨架 |

### Status

[OK] **Completed**


## Session 71: Subsonic 与网页端评分
<!-- trellis-session: v=2 fp=67ac4b1bc689b6f7 -->

**Date**: 2026-11-25
**Task**: Subsonic 与网页端评分
**Branch**: `main`

### Summary

评分三表（0082）、/me/ratings 接口、Subsonic setRating；评分随扫描转移、专辑合并撤销与艺人解析搬迁（用户并集一次加锁、不增收藏 revision）；网页端星级滑块（头部、曲目菜单浮层、播放器栏）与 AC7 用例；userRating 与 highest 由 browse 合入前接线。

### Git Commits

| Hash | Message |
|------|---------|
| `ea71440a` | feat(personal): 个人评分与 Subsonic setRating |
| `b5c443c0` | feat(personal): 评分跟随扫描转移、专辑合并与艺人解析 |
| `21e18fac` | feat(personal): 网页端星级评分 |
| `9c77e1b1` | merge: 合入 Subsonic 与网页端评分 |

### Status

[OK] **Completed**


## Session 72: 我的评分页与管家评分工具
<!-- trellis-session: v=2 fp=b6fca2ed81efb36b -->

**Date**: 2026-11-25
**Task**: 我的评分页与管家评分工具
**Branch**: `main`

### Summary

新增 /me/ratings 曲目、专辑、艺人评分列表（星级筛选、两种排序、地址状态、列表内改分）、评分播放队列、管家 list_ratings/set_rating；迁移 0083 三个分页索引。艺人列表需先按解析 ID 去重，不建排序索引，执行计划只断言按 user_id 走索引。

### Git Commits

| Hash | Message |
|------|---------|
| `cf611311` | feat(personal): 我的评分列表、播放队列与管家评分工具 |
| `84c3baa6` | feat(web): 我的评分页 |

### Status

[OK] **Completed**


## Session 73: Subsonic 浏览、搜索与封面
<!-- trellis-session: v=2 fp=cc8c85067ff161af -->

**Date**: 2026-11-25
**Task**: Subsonic 浏览、搜索与封面
**Branch**: `main`

### Summary

OpenSubsonic 浏览、列表、搜索、随机、流派、资料与封面接口；歌曲/专辑/艺人输出 userRating，highest 接本人评分；search3 先归并命中再选默认版本，一万组下 p95 94ms；封面五档缩放与磁盘缓存。

### Git Commits

| Hash | Message |
|------|---------|
| `557f84f8` | feat(subsonic): 浏览、搜索、封面与本人评分输出 |
| `f6277212` | docs(spec): Subsonic 浏览、搜索、封面与评分输出合同 |

### Status

[OK] **Completed**


## Session 74: Subsonic 点唱机
<!-- trellis-session: v=2 fp=c28a8b84a386860e -->

**Date**: 2026-11-25
**Task**: Subsonic 点唱机
**Branch**: `main`

### Summary

jukeboxControl 映射到播放区服务层命令（带期望版本号、冲突重试一次）；zones 新增 replace_queue/shuffle_queue 与起播秒数；迁移 0084 保存点唱机播放区与 last_played_at；账号页加点唱机控制下拉。

### Git Commits

| Hash | Message |
|------|---------|
| `d6d8cc4d` | feat(subsonic): 点唱机控制播放区 |
| `745e5c5e` | feat(web): 账号页选择点唱机控制的播放区 |

### Status

[OK] **Completed**


## Session 75: Subsonic 收藏、歌单与歌词
<!-- trellis-session: v=2 fp=025f753deaa0938a -->

**Date**: 2026-11-25
**Task**: Subsonic 收藏、歌单与歌词
**Branch**: `main`

### Summary

star/unstar 原子批量写入、getStarred2、浏览实体带 starred；私有歌单读写映射到 personal.Execute（读后重算、冲突重试一次、新建用随机幂等键）；getLyricsBySongId 与 getLyrics。

### Git Commits

| Hash | Message |
|------|---------|
| `242b1bd1` | feat(subsonic): 收藏、私有歌单与歌词 |
| `72090c8f` | docs(spec): Subsonic 收藏、歌单与歌词合同 |

### Status

[OK] **Completed**


## Session 76: Subsonic 播放流与听歌记录
<!-- trellis-session: v=2 fp=c6e2f4c8d96e1345 -->

**Date**: 2026-11-25
**Task**: Subsonic 播放流与听歌记录
**Branch**: `main`

### Summary

抽出单曲渲染路径（会话行为不变）与 RenderTrack；第三方客户端设备 kind=subsonic（迁移 0085）存放播放设置；stream 直发/渲染、download、scrobble、getNowPlaying；设置 › 播放可选客户端设备并删除。

### Git Commits

| Hash | Message |
|------|---------|
| `b3fc56c3` | refactor(render): 抽出单曲渲染路径，新增 RenderTrack 与打开源文件 |
| `4fd957e7` | feat(subsonic): 播放流、下载与听歌记录 |
| `2bb8a563` | feat(web): 设置 › 播放可改第三方客户端设备 |

### Status

[OK] **Completed**


## Session 77: 整理链梳理：11 个子任务实施与总体验收
<!-- trellis-session: v=2 fp=0b7bb8475d53f161 -->

**Date**: 2026-11-26
**Task**: 整理链梳理：11 个子任务实施与总体验收
**Branch**: `main`

### Summary

按 ADR 0009 完成整理链 11 个子任务并合入 main；总体验收固定样本两种模式认错 0，纯程序认对 16、脚本模型认对 20；验收中修好固定跑法、本地辅助同目录写入与四处前后端取值不一致

### Main Changes

### 经过

- 按 ADR 0009 把整理链拆成 11 个子任务：
  - 第一批 1–7：固定样本、读文件、归组、目录监听、程序整理、出错与限流、模型通用规则；
  - 第二批 8–10：本地辅助、识别判断与名字核对、整理艺人；
  - 最后是 11：合同重写。
- 后端实现和测试由 Codex 子代理分别完成，前端由主代理完成。每个子任务合入 main 前都跑了依赖门禁和固定样本回归。
- 迁移号依次为 0098–0106。识别规则升到 106，本地规则升到 4，扫描通用规则升到 6，归组规则升到 8。

### 总体验收（固定样本 28 张，括号内为子任务 1 的基线）

- 纯程序：认对 16（12），认错 0，65 次请求（72），63.6 秒（70.4 秒）。
- 程序加脚本模型：认对 20（15），认错 0，84 次请求（343），74.4 秒（125.9 秒）。

### 总体验收中发现并修好的问题

- 固定样本跑法逐张进入稳定后立即排空，同一目录的第一张在目录级本地辅助完成之前就记下了结果（`mixed-a`、`unknown-disc-a` 显示为待处理）。
- `model_run.go` 仍按已删除的巡检任务名 `patrol_local` 判断，本地辅助的采用结果写到同一目录的第二张时返回 `out_of_batch`。新用例 `TestPostgreSQLLocalAssistDirectoryReleases` 覆盖了这种情况。
- 四处前后端取值不一致。前端解码器缺键或遇到不认识的取值会整块报错，表现为“外部识别”、“有冲突的专辑”和整理进度加载失败：
  - 识别结论没有候选快照时 `snapshot_id` 被省掉；
  - 单曲冲突的候选是 `recording`；
  - 识别队列的暂停原因含专辑专属重试；
  - 模型的不可用原因带出暂停类别和 `tool_unsupported_override`。
  - 已补 5 份接口样本，规范里写明样本要录到异常与暂停状态。
- 合同重写共三轮。首轮删掉了仍然有效的内容。只读核对又发现取值、错误码和测试锚点的错误。最后一轮的版本逐条对过代码，49 个测试锚点都确认存在。

### 留给后续

- 基线即存在：`steward/web` 的 `TestC8MusicRateLimitUserAgentAndFailures` 失败；`TestPostgreSQLMigrationRollbackRoundTrip` 缺 0089、0091、0093 的回滚夹具。
- 子任务 9 测试报告列出的覆盖缺口：
  - B2 反例的完整计数；
  - 真实的暂停与恢复；
  - 两项同时消耗额度；
  - 完整的启动恢复；
  - 艺人程序别名与角色的反例。


### Git Commits

| Hash | Message |
|------|---------|
| `4be720e3` | docs(adr): 新增 ADR 0009 整理链梳理，注明 ADR 0006 被取代处 |
| `38d7a632` | chore(task): 建立整理链梳理父任务与 11 个实施子任务 |
| `e9ccb82e` | feat(curation): 出错、限流与提前查声纹（子任务 6 实现与第一段测试） |
| `d2bda35c` | test(scan): library 与 parser 的七个旧用例按扫描新规则对齐 |
| `dbb1eb0f` | feat(curation): 识别判断与名字核对，规则 106（子任务 9 实现） |
| `a68a20df` | feat(curation): 识别结论随写入同事务保存；有冲突挑选、MB 写法与模型依据的前端 |
| `8818b55b` | test(curation): 识别判断的边界用例；整理页旁注不再缩小字号 |
| `d30eab29` | docs(spec): 前端规范跟上整理链的界面 |
| `b6b33a10` | test(curation): 固定样本同批一起进入稳定、等目标离开待处理才算排空 |
| `bb968a2f` | fix(curation): 本地辅助按现行任务名放行同目录成员的写入 |
| `e1c74c7e` | test(curation): 同目录多张专辑在本地辅助结案后都继续识别 |
| `5286fcd0` | fix(frontend): 整理进度与候选接受后端实际会发的取值 |
| `04de5a07` | fix(curation): 识别结论没有候选快照时 snapshot_id 写 null |
| `2f026915` | test(curation): 录下已认到、单曲冲突、专辑重试与模型暂停的接口样本 |
| `7bb23de1` | Merge branch 'task/curation-contract-rewrite' |
| `c8bbe3d5` | docs(curation): 整理链总体验收结果；接口样本要录到异常与暂停状态 |
| `16153125` | chore(task): 归档整理链梳理父任务与 11 个子任务 |

### Status

[OK] **Completed**


## Session 78: 管家单张专辑整理工具与技能
<!-- trellis-session: v=2 fp=b346f9ceb1026448 -->

**Date**: 2026-11-27
**Task**: 管家单张专辑整理工具与技能
**Branch**: `main`

### Summary

固定回归问题答复；新增管家五个工具与整理技能，三批实施合入本地 main

### Main Changes

### 经过

- 回答固定回归问题：脚本模式下应认出的 20 张全部认对，8 张是反例；`spoken-podcast`（样本播客标记键名用错）与 `missing-position`（评分把缺曲号当推断）两处偏差按用户决定不处理，在评分代码和质量规范旁写了说明。
- 讨论后新建任务"管家单张专辑整理工具与技能"，规划经用户在选择框批准后分三批实施，每批实现与测试由不同 Codex 子代理完成：
  - 第一批：`list_library_directory`、`read_library_file`（os.Root 打开，排除与忽略路径完全不显示，只给相对路径）、`load_skill` 与技能 `album-curation`；
  - 第二批：`match_release_external`，复用识别核对与写入，可认到发行组，散曲认到录音，各步与结论同一事务；
  - 第三批：`regroup_local_files`，复用本地辅助归组核对与撤销，受保护发行先撤销再归组，管家归组算人工结构，不等 60 秒静默。
- 前端补了五个工具的中文名与图标。

### 验证

- 测试代理：只读工具 8 例；建立对应 7 例各 3 轮；重新归组 6 组场景 3 轮。
- 主代理在合并后的 main 上：构建、vet、依赖门禁、curation/operations/ingest/catalog 单测，以及受影响的 `TestPostgreSQLStewardGrouping`、`TestPostgreSQLStewardMatchExternalAlbum`、`TestPostgreSQLStewardMatchExternalRegistration`、`TestPostgreSQLStewardBrowseToolResults` 重跑通过；前端 tool-labels 用例、typecheck、lint 通过。
- 集成测试锁常被另一个任务的度量跑次占用，未绕过锁，改为每 5 秒排队。

### 留给后续

- "整理不了的专辑"列表与"交给管家"入口、散曲合并成专辑：用户定为以后一起优化。
- 管家归组过的专辑本地辅助不再修文字和编码（比设计宽，已接受）。
- 真实模型试用轮未跑，按需进行。


### Git Commits

| Hash | Message |
|------|---------|
| `666b3ff4` | chore(task): 归档管家单张专辑整理工具与技能 |
| `164aef7b` | Merge branch 'task/steward-regroup' |
| `993434f4` | feat(curation): 管家重新归组本地文件 |
| `d3a8bbe7` | Merge branch 'task/steward-match-external' |
| `c2b707fb` | feat(curation): 管家点名建立 MusicBrainz 对应 |
| `27bcd74e` | Merge branch 'fix/ci-curation' |

### Status

[OK] **Completed**


## Session 79: 真机试用整理问题修复（R1–R7）
<!-- trellis-session: v=2 fp=81a9b6b47844ce15 -->

**Date**: 2026-11-27
**Task**: 真机试用整理问题修复（R1–R7）
**Branch**: `main`

### Summary

分析首次真机试用（15 张只匹配 1 张）：[MP3] 被当目录号、声纹不支持部分专辑、模型答复数字年份被判空回复、目录艺人优先于曲目标签、组合署名生成单人身份提案、歌词署名占位与团体成员、合并后显示目录写法。四条线 Codex 并行实现与分开测试，合入 main；构建、依赖门禁、改动包整包单测与前端用例通过。未部署实例。

### Git Commits

| Hash | Message |
|------|---------|
| `4dc3a2b1` | fix(scan): 格式词不当目录号，目录艺人印证标签时用标签，歌词署名去占位 |
| `d24d1550` | fix(curation): 声纹支持部分专辑，组合署名不提单人身份 |
| `a36c6988` | fix(curation): 识别判断接受数字年份，暂停说明改为格式不符 |
| `fb41170a` | fix(catalog): 路径推断的署名显示艺人主名 |
| `62d0e584` | merge: fix/trial-scan（真机试用修复） |
| `ac2af12c` | merge: fix/trial-program（真机试用修复） |
| `ae828b91` | merge: fix/trial-model（真机试用修复） |
| `c34d0511` | merge: fix/trial-display（真机试用修复） |
| `00fc60a6` | docs(trellis): 真机试用整理修复任务文档 |

### Status

[OK] **Completed**


## Session 80: 模型修正、程序整理：程序规则批（规则 110–112）与修正层第一版上线
<!-- trellis-session: v=2 fp=549b8dd3fca8da16 -->

**Date**: 2026-11-27
**Task**: 模型修正、程序整理：程序规则批（规则 110–112）与修正层第一版上线
**Branch**: `main`

### Summary

用户授权自定后续决定（第八轮，13 条决定记在 prd）。P1 截断改查发行组、厂牌公司词、目录号点斜线、冲突候选上限（110）；P2 关掉识别判断的模型路由、声纹/ISRC 截断改走名字查询、认组匹配升级重查、候选接口字段（111）；P2b 升级重查组级换成确切版本、自身对应不算占用（112）；C1/C2 模型修正层第一版（修正范围、零工具批量调用、出处核对、级别 1 写入、管理接口与界面，迁移 0113）；C1b 目录出处与逐字段容错（迁移 0114）。生产四次上线，真机验收：程序自己认到 Hounds of Love，青叶城之恋、Diva、まぼろし 认到确切版本，修正层 77 条写入逐条对照错写为 0；整理相关 596 个 PostgreSQL 用例与整库 142 个样本通过。新立 ADR 0010，修订 ADR 0009 第 6.1–6.3 节；修复本地分类解码与冲突候选超限两个既有前端问题。

### Git Commits

| Hash | Message |
|------|---------|
| `92f6335c` | fix(frontend): 本地分类的版本解码去掉已删除的 patrol_prompt |
| `68e2d5d7` | docs(trellis): 第八轮授权与决定——发行组读够两版就停、厂牌公司词、候选上限、修正层第一版设计 |
| `15b881f8` | merge: feat/ma-p1（名字查询截断时改查发行组、厂牌公司词、目录号点斜线、冲突候选上限，规则 110） |
| `2686c8e8` | test(frontend): 登记发行组冲突、发行组认组与本地分类三份接口样本 |
| `1a786741` | docs(trellis): P1 上线后的两处补丁与 P2 同批——声纹/ISRC 截断改走名字查询、认组匹配升级重查、候选接口字段 |
| `e09e96a5` | docs(trellis): P1 真机验收记录——两项未达成的原因与补救 |
| `fe368574` | feat(frontend): “模型判断”说明改为收尾核对——识别由程序按规则完成（P2） |
| `9b79fa44` | docs(adr): 新立 ADR 0010 模型修正、程序整理，修订 ADR 0009 第 6.1–6.3 节 |
| `41078254` | feat(frontend): 自动整理页说明改为“拿不准的署名与合并由模型核对”（P2） |
| `97f62ef4` | merge: feat/ma-p2（关掉识别判断的模型路由、声纹与 ISRC 截断改走名字查询、认组匹配升级重查、候选接口字段，规则 111） |
| `28bc01fb` | test(frontend): 三份冲突样本改为保持原样核对；prd 记第八轮决定 9–11 |
| `fce34556` | merge: feat/ma-p2（样本合同单测） |
| `7559e47f` | docs(trellis): 规则 111 真机验收记录；第八轮决定 12（升级重查时组级换成确切版本） |
| `efa38d10` | merge: feat/ma-p2（P2b：升级重查时组级换成确切版本、自身对应不算占用，规则 112） |
| `afc24393` | merge: feat/ma-c1（模型修正层第一版：修正范围、零工具批量调用、出处核对、级别 1 写入、管理接口，迁移 0113） |
| `2c01fdc1` | merge: feat/ma-c2（模型修正一行与“模型修正的专辑”、操作记录认得修正与撤回） |
| `1e915cea` | feat(frontend): 修正列表里只拆分署名的条目不画箭头，标出“拆成几位艺人、显示不变”；prd 记决定 13 |
| `03109743` | docs(trellis): 修正层第一版与规则 112 真机验收记录（C1b 待补） |
| `8032fdee` | docs(trellis): 执行计划补上 P1–C2 的合入与上线记录 |
| `09740cd9` | feat(frontend): 修正出处支持目录路径段（directory、segment），file_id 与 path 改为可选 |
| `6796dc4f` | docs: PRD 补验收标准与实测结果；ADR 0010 落地状态 |
| `12e7bbe2` | merge: feat/ma-c1（C1b：目录出处与逐字段容错、迁移 0114） |
| `15d9b75c` | docs: C1b 真机验收；ADR 0010 标为已实施；执行计划补 C1b 上线 |

### Status

[OK] **Completed**


## Session 81: 介质按家族比对、数字版选版（规则 113）、介质显示名称
<!-- trellis-session: v=2 fp=c2f7c1feee0f720a -->

**Date**: 2026-11-28
**Task**: 介质按家族比对、数字版选版（规则 113）、介质显示名称
**Branch**: `main`

### Summary

本地介质与 MusicBrainz 格式按家族比对，web 只缩小选版范围；界面显示 Digital Media/CD/Vinyl/SACD，来源与介质相同合并一行；生产上 Travis 一张换成唯一数字版，错连 0

### Git Commits

| Hash | Message |
|------|---------|
| `b4af7684` | docs(trellis): 规划介质家族比对、数字版选版与介质显示名称 |
| `8485bd5f` | merge: feat/media-family（介质按家族比对、数字版只缩小选版范围，规则 113） |
| `db98687f` | merge: feat/media-family-fe（介质按 MusicBrainz 写法显示，来源与介质相同时合并成一行） |
| `79917c5f` | docs(adr): ADR 0010 第 7 节补注介质从规则 113 起参与选版 |
| `93e10f17` | docs(trellis): 规则 113 真机验收记录 |
| `aa014bee` | chore(task): archive 11-28-media-family |

### Testing

- [OK] program/app 单测、依赖门禁、规则 113 定向集成用例、前端相关 122 用例

### Status

[OK] **Completed**

### Next Steps

- 新建“专辑类型”任务（决定见 temp/album-type-decisions.md）


## Session 82: 专辑类型：MusicBrainz 发行组类型、标签补缺、人工可改
<!-- trellis-session: v=2 fp=1faf50583e9c4027 -->

**Date**: 2026-11-28
**Task**: 专辑类型：MusicBrainz 发行组类型、标签补缺、人工可改
**Branch**: `main`

### Summary

album_type 列表字段（迁移 0115）、扫描读类型标签、认到版本或组写 MB 组类型、已匹配发行后台补齐；发行信息按 MusicBrainz 写法“Album + Live”显示，编辑对话框主类型单选副类型多选。生产 37 个已匹配发行全部补上类型，错连 0。

### Git Commits

| Hash | Message |
|------|---------|
| `74813ef7` | docs(trellis): 专辑类型任务规划 |
| `1a264d2b` | feat(backend): 专辑类型 album_type：MusicBrainz 发行组类型、标签补缺、人工可改 |
| `275e390a` | feat(frontend): 专辑类型显示与人工修改 |
| `7f3780b8` | fix(frontend): 发行摘要与版本对比解码 album_types |
| `f6179d61` | docs(adr): ADR 0010 第 3 节补注专辑类型的显示来源 |
| `3b0f40e3` | docs(trellis): 专辑类型真机验收记录 |

### Testing

- [OK] 定向单测与 AlbumType 集成用例、按名字重录样本、依赖门禁、引用改动样本的 21 个前端测试文件；未跑全量

### Status

[OK] **Completed**

### Next Steps

- 无


## Session 83: 字段取值来历上线：热修、演练与关注规则收紧
<!-- trellis-session: v=2 fp=06649f493c1474f2 -->

**Date**: 2026-11-28
**Task**: 字段取值来历上线：热修、演练与关注规则收紧
**Branch**: `main`

### Summary

生产副本演练发现并修复取值表上线缺陷（旧值缺扫描依据、范围重跑、可重复读旧快照 23505→40001）；推断值不列入关注；上线 0120–0125 到本机生产（local-6fc863b7），MusicBrainz 补抓 21 张具体发行；不一致只比模型值、流派与版本说明不由外部补空（用户决定）；55 张逐字段比对差异均可归因，界面只读巡检通过；清理演练环境、14 个已合并分支与工作树，归档 A/B/C 与父任务。

### Git Commits

| Hash | Message |
|------|---------|
| `97bbd2f0` | fix(catalog): 取值表上线缺陷——旧值缺扫描依据不判过期、范围重跑沿用的模型值仍有效、重算按发行加行锁 |
| `8f62b55a` | fix(catalog): 可重复读旧快照重算改报 40001，推断值不列入需要关注 |
| `167d846a` | Merge branch 'task/fp-hotfix'：取值表上线缺陷修复与推断值不列入关注 |
| `19c8c139` | fix(catalog): 模型与外部不一致只比模型值，流派与版本说明不由外部补空 |
| `6fc863b7` | Merge branch 'task/fp-rules'：关注与外部显示规则收紧 |

### Status

[OK] **Completed**


## Session 84: 冲突收尾、本地字段覆盖、艺人别名上线及后续修正
<!-- trellis-session: v=2 fp=b8df323aff00b95c -->

**Date**: 2026-11-29
**Task**: 冲突收尾、本地字段覆盖、艺人别名上线及后续修正
**Branch**: `main`

### Summary

三项任务（外部匹配冲突收尾、本地元数据字段覆盖、艺人手动别名与默认名称）合入并部署。后续修正：日期精度回退（同年取更精确的外部日期）与同值修正不写入；部分曲目可只认到发行组；管家独立审查拿到问题两侧取值，审查通过不再要人工确认；模型修正只认范围当前轮次（迁移 0131）；外部快照字段不随扫描依据失效并回填；名字核对拼写修正改为第 2 级写模型层直接显示、可撤销。

### Git Commits

| Hash | Message |
|------|---------|
| `11bed391` | Merge branch 'task/conflict-resolution' |
| `854db5e9` | Merge branch 'task/scan-coverage' |
| `ab8bac9f` | Merge branch 'task/model-fields' |
| `71096dc1` | Merge branch 'task/artist-aliases' |
| `82a0a3ca` | Merge branch 'task/integration-1128'：冲突收尾、本地字段覆盖（扫描器与模型修正）、艺人手动别名与默认名称 |
| `e490f82c` | Merge branch 'task/date-precision'：日期精度回退与同值修正不写入 |
| `c43db2a4` | Merge branch 'task/group-partial'：部分曲目可只认到发行组 |
| `9cc5591a` | Merge branch 'task/review-evidence'：管家独立审查拿到问题两侧取值 |
| `ad1cd21d` | Merge branch 'task/correction-owner'：模型修正只认范围当前轮次（迁移 0131），批次撤销过滤旧轮次 |
| `ed6aaf07` | test(backend): 诊断样本迁移版本 131 |
| `e0b1101f` | Merge branch 'task/external-date'：外部快照字段不随扫描依据失效 |
| `149f6193` | test(backend): 取值来历样本外部行不再判过期 |
| `8cd6f50c` | Merge branch 'task/name-fallback-test'：拼写修正写入模型层直接显示 |

### Status

[OK] **Completed**


## Session 85: 操作结果改顶部提示、提示样式与多碟跳转重做
<!-- trellis-session: v=2 fp=409fc792575fd3ab -->

**Date**: 2026-11-29
**Task**: 操作结果改顶部提示、提示样式与多碟跳转重做
**Branch**: `main`

### Summary

操作结果从页内提示改成顶部弹出提示（可撤销的带撤销），已部署。之后提示改成 Sonner 式单行叠放、悬停展开；专辑页多碟跳转改成吸顶胶囊，带曲数并跟随滚动标出当前碟。后两项已合入本地 main，未部署。

### Main Changes

- 提示：ToastAction 实心按钮不关提示；多条按新到旧叠放，指针移入或聚焦时展开并暂停计时
- 多碟跳转：3 张碟以上显示；吸在顶栏下，横向滑动，读屏名为“第 N 张，N 首”；点击后焦点落在碟标题

### Git Commits

| Hash | Message |
|------|---------|
| `9f4ed30e` | Merge branch 'main' into qlqqs/toasts |
| `0cf2de34` | Merge branch 'qlqqs/toast-style'：顶部提示改成 Sonner 式叠放 |
| `3e8d9ddf` | Merge branch 'qlqqs/disc-jump'：多碟跳转改成吸顶胶囊 |

### Testing

- [OK] 提示组件与受影响页面 10 个文件 259 条；专辑详情 69 条；tsc、eslint；合并后依赖门禁与 tsc
- [OK] 本地构建前端只读打开生产页面截图：浅色、深色、手机宽度

### Status

[OK] **Completed**

### Next Steps

- 部署两项前端改动（需授权）
- 手机上吸顶时与曲目分隔线挨着像两条线，待定是否处理

## 2026-11-29 问题都进列表交给管家

### Summary

选定的外部对应不再核对；系统发现但不进列表的问题都进“元数据 / 外部匹配 / 待认领 / 重复艺人”四个列表。五个子任务全部合入本地 main。选定不核对与未匹配列表随另一会话的 0479c57b 部署到本机生产（迁移 138）；重复艺人、元数据（0139）、待认领未部署。

### Main Changes

- 选定不核对：冲突候选与外部编号点名直接写到所选发行，曲目按位置或曲名最长公共子序列配对；只保留过期、已确认不对应、已有对应、不再提出等前置条件；冲突详情去掉“按组对应”
- 外部匹配：无版本标识的冲突进列表与计数；新标签“未匹配”，可点名外部编号或确认不对应（0138 放宽快照非空）；管家 api_list_unmatched
- 元数据：识别不了（unidentified）、修正搁置（correction_shelved）两类；搁置与识别不了不再让已有问题消失；推断值、曲目艺人名单标拿不准（0139）
- 重复艺人：同一外部艺人（写明没自动合并的原因，可合并、忽略并撤销）、身份建议（采纳、拒绝，署名核对拿不准的可打开专辑）
- 待认领：曲目修正、人工外部对应、不再提出、字段级核对可认领，按替换文件的同路径规则配对曲目；判定查询改走索引（602 张合成发行 465 ms → 57 ms）

### Testing

- [OK] 各子任务改动包整包单测、依赖门禁、go build；定向集成与接口样本逐字比较（每次合入前在变基后复测）
- [OK] 前端 tsc、eslint、受影响测试与接口契约
- [FAIL] TestPostgreSQLCurationModelPlanAfterClaimRefresh 在 main 与本任务分支起点都失败，与本任务无关，未处理

### Status

[OK] **Completed**（父任务 11-29-queue-coverage 待部署后验收）

### Next Steps

- 部署重复艺人、元数据、待认领（需授权）；部署后验收 Liszt 关联、外部匹配 11 条冲突与未匹配、四个列表新类别
- 新界面未在浏览器里目视检查


## Session 86: 管家长调查任务归档与分支清理
<!-- trellis-session: v=2 fp=70ff32f2c86fa02b -->

**Date**: 2026-11-30
**Task**: 管家长调查任务归档与分支清理
**Branch**: `main`

### Summary

管家长调查与按需读取发行证据的两项提交已合入本地 main。任务已归档，已清理对应的本地分支和工作目录。

### Main Changes

- 旧工作目录的 12 份日志、验证脚本和测试结果已保存在 temp/archive/2026-11-30/steward-context/，逐份核对了 SHA-256。

### Git Commits

| Hash | Message |
|------|---------|
| `896a8c93` | feat(curation): 按快照分页读取外部匹配证据 |
| `4a9a11d1` | fix(steward): 按模型预算压缩长调查并保留用户选择 |

### Testing

- [OK] 用 git merge-base --is-ancestor、git worktree list 和 git ls-remote --heads origin 核对合入情况、工作目录和远端分支。
- [OK] 沿用任务原有验收记录，覆盖四张发行、68 个候选、27 次工具调用，以及三种协议的压缩和续答。原前端样本契约共 946 项，926 项通过，19 项在基线同样失败，1 项跳过。本次仅整理任务记录和 Git 分支。

### Status

[OK] **Completed**

### Next Steps

- 问题列表的五个子任务已合入并部署。父任务保留，等待补齐 Liszt 专辑关联、原 11 条冲突与未匹配项、四个列表及管家处置的生产验收记录。


## Session 87: 数据源插件的统一曲目搜索
<!-- trellis-session: v=2 fp=6d4e0eaeaa3b23e8 -->

**Date**: 2026-12-01
**Task**: 数据源插件的统一曲目搜索
**Branch**: `feat/unified-plugin-system`

### Summary

交付 ABI 1 曲目搜索、两个独立数据源示例和管理界面支持。

### Main Changes

- 宿主按已启用来源读取版内曲目，保留可选资料、显式布尔值及来源精度。

### Git Commits

| Hash | Message |
|------|---------|
| `5d4e21a6` | feat(plugins): 为数据源插件增加统一曲目搜索接口 |

### Testing

- [OK] 5 个定向 Go 用例、4 个隔离 PostgreSQL 用例、前端定向 Vitest、TypeScript 与定向 ESLint 通过。

### Status

[OK] **Completed**


## Session 88: 问题都进列表：生产验收与父任务归档
<!-- trellis-session: v=2 fp=f70b4650e9b17bf8 -->

**Date**: 2026-12-02
**Task**: 问题都进列表：生产验收与父任务归档
**Branch**: `main`

### Summary

部署版 local-2f5c4fc4 只读验收 11-29-queue-coverage：Liszt 由管家关联，原 11 条冲突都已处理，未匹配列出 14 张；父任务归档。

### Main Changes

- Liszt Vol 24 由管家选定关联（11-30 08:26，matched）
- 外部匹配：Liszt、Paragon 由管家关联；Town of Windmill、Grimgar、13 Reasons Why 等 9 条由管家确认不对应，另有 1 条此前人工忽略；冲突页待处理 0、已忽略 10；未匹配 14
- 重复艺人身份建议出现过一项（CAPCOM），管家读到后已解决；同一外部艺人、元数据识别不了与修正搁置、待认领在生产上没有样本，沿用子任务用例
- 验收记录写入归档 PRD 的“生产验收（2026-12-02）”一节

### Git Commits

| Hash | Message |
|------|---------|
| `1df764ff` | chore(task): 归档问题都进列表父任务 |

### Testing

- [OK] [OK] 只读接口：conflicts、unmatched、artist-candidates 三个分区、release-claims、release-issues、progress
- [OK] [OK] 只读事务查询 external_links、operations、curation_match_dismissals、steward_tool_calls、catalog_attention_items
- [OK] [OK] 无头浏览器拦截写请求，截图外部匹配两个标签、元数据、重复艺人、待认领
- [OK] AC-P1 沿用子任务合入前的结果，本轮未跑代码测试

### Status

[OK] **Completed**

### Next Steps

- 直接打开未匹配等标签时，“有冲突”标签显示进度接口的 releases.conflict（含已忽略，显示 10），与冲突页的 0 不一致
- 管家会话里有 2 条陈旧的 api_dismiss_match_conflict 停在 awaiting_confirmation（对应专辑后来已确认不对应）


## Session 89: 进度计数不含已忽略的冲突与未匹配
<!-- trellis-session: v=2 fp=f6076112fedaccc8 -->

**Date**: 2026-12-02
**Task**: 进度计数不含已忽略的冲突与未匹配
**Branch**: `main`

### Summary

修复验收中发现的口径问题：进度接口的有冲突、未匹配把已确认不对应的也算进去，与列表待处理数不一致。按一类问题从接口口径修，前端不加特例。

### Main Changes

- progress.go：conflict、unmatched 排除 curation_active_match_dismissals，processed 仍含已忽略
- 接口样本 progress-match-list.json 的 unmatched 2→1；规范 curation-contracts.md 计数说明同步
- 实现与测试分别由两个 Codex 子代理（gpt-6.2-sol）完成；任务 12-02-progress-dismissed-counts 已归档，工作目录与分支已清理

### Git Commits

| Hash | Message |
|------|---------|
| `1998b1df` | fix(curation): 进度里的有冲突与未匹配只算待处理 |

### Testing

- [OK] [OK] 实现代理：go build ./...、go test ./internal/curation/、依赖门禁、5 个定向集成用例；样本重录后 TestPostgreSQLAPIResponseSamples 复核通过
- [OK] [OK] 测试代理：TestPostgreSQLCuration(MatchDismissal|UnmatchedDismissal) 断言确认与撤销时计数 1→0→1、与列表 summary.total 一致；go vet ./internal/app/
- [OK] [OK] 主代理：合入树上 go build ./... 与 TestPackageDependencyDirections（快进合入，与分支同树）
- [OK] 前端契约只按结构解码该样本，未跑前端测试

### Status

[OK] **Completed**

### Next Steps

- 部署后曲库页“等你决定”、外部查询行、识别结果条和外部匹配标签应显示 0 张有冲突（需授权部署）


## Session 90: 成员听歌同步（Last.fm、ListenBrainz）实现并合入 main
<!-- trellis-session: v=2 fp=f212d87c71a4bae1 -->

**Date**: 2026-12-02
**Task**: 成员听歌同步（Last.fm、ListenBrainz）实现并合入 main
**Branch**: `feat/member-scrobbling`

### Summary

12-01-member-scrobbling：迁移 0144、发送循环与正在播放、成员与管理员接口、账号页“听歌同步”、管家密钥工具；AC1–AC8 完成，AC9 待部署授权后用真实账号验收

### Main Changes

- 后端（Codex astra 实现，sol 测试）：play_history.started_at、scrobble_accounts/queue/receipts/lastfm_settings、入队触发器加 pg_notify、Sender 分批与退避、授权失效暂停、ListenBrainz 400 减半拆批、幂等收据重放首次响应
- 测试发现两处缺陷（整批 400 拖住正常记录、重放返回最新状态）已返工；拒收只认 400，其他 4xx 退避，避免地址填错时删光记录
- 前端：features/scrobbling、账号页一组、Last.fm 回调清参数、ListenBrainz 对话框（可改自建地址）、管理员密钥对话框；18 份样本登记契约
- 管家：get/set/clear_lastfm_key 照外部来源密钥登记，成员 5 个接口排除（qlqq 选定）

### Git Commits

| Hash | Message |
|------|---------|
| `73b67778` | chore(task): 规划成员自行开启 Last.fm 或 ListenBrainz 同步 |
| `bcc673a5` | feat(scrobbling): 成员自行开启 Last.fm 或 ListenBrainz 同步 |
| `46f7ad27` | feat(steward): Last.fm 应用密钥登记为管家工具，成员听歌同步接口排除 |

### Testing

- [OK] 子代理：15 个 TestPostgreSQLScrobbling 集成用例、scrobbling 单测、apitools/upstreammock/app 整包单测通过
- [OK] 主代理：go build、依赖门禁、scrobbling/listening/zones/subsonic/catalog/steward/sources/secret 整包单测；tsc、eslint、12 个组件测试、契约测试 978 项；浅色/深色/手机截图

### Status

[OK] **Completed**

### Next Steps

- 部署需授权；本机镜像缺 Last.fm 内置密钥，部署后管理员先在设置里填写
- AC9：qlqq 用真实账号验收 Last.fm 授权、正在播放、开始时间与 MBID，断开后不再发送；Last.fm 协议细节未经官方文档核对
- 验收后归档任务；main 领先 origin 未推送


## Session 91: 管理员网页上传音乐（第二版：上传到所选音乐目录）
<!-- trellis-session: v=2 fp=3a75ce524d8606ba -->

**Date**: 2026-12-02
**Task**: 管理员网页上传音乐（第二版：上传到所选音乐目录）
**Branch**: `main`

### Summary

上传改为选择启用中的音乐目录，只新增、不覆盖：内容相同记 same，同名不同内容记 skipped；零散文件直接放进目录顶层；暂存目录 .roomusic-staging 用完即删；文件夹组按文件夹做范围扫描，零散文件只扫这几个文件；扫描协调锁被占时延后补扫。Compose 去掉 /music 的只读。在固定提交上构建镜像，用独立 Compose 实例从网页上传合成数据验证：权限 0755/0644、无暂存残留、旧文件未被覆盖、范围扫描正确。最近上传的曲目数改为只算新增的；迁移 0145 经协调由本任务先占。已合入本地 main，未推送、未部署；生产部署需另外授权，部署时 /music 要改为可读写，并按真实目录验收。

### Git Commits

| Hash | Message |
|------|---------|
| `1c671545` | feat(library): 管理员网页上传音乐到所选音乐目录 |
| `11eb42ab` | chore(deploy): 音乐目录改为可读写挂载以支持网页上传 |
| `c2e1205b` | fix(library): 最近上传表给时间、目录与内容列定宽，内容不再被截断 |
| `55fe7411` | fix(library): 最近上传的曲目数只算本批新增的音频 |
| `947d95af` | docs: README 开头去掉音乐文件只读的说明 |

### Status

[OK] **Completed**


## Session 92: 搜索框与搜索结果页重做
<!-- trellis-session: v=2 fp=aabb3296fabae12e -->

**Date**: 2026-12-02
**Task**: 搜索框与搜索结果页重做
**Branch**: `main`

### Summary

交互稿（research/mockup.html）经用户确认后实现：建议浮层带缩略图、左侧类别栏、底部固定全部结果、Shift+Enter 播放、按账号的最近搜索；结果页按全部/艺人/专辑/曲目切换（type/page 写进地址，旧 *_page 不兼容），名字完全相同时显示最佳匹配，专辑与艺人书架；窄屏整屏搜索层；艺人圆章移到 catalog；顶部提示在支持时进入顶层 popover。Codex（gpt-6.2-sol）更新与新增测试。验证：tsc、eslint、搜索相关 vitest 263 通过，6 个 e2e 文件 310 通过（2 个 responsive 用例并发超时，单独重跑通过），axe 浅深色与窄屏无 serious/critical，后端依赖门禁通过。合入本地 main，未推送、未部署。

### Git Commits

| Hash | Message |
|------|---------|
| `fb455f47` | feat(frontend): 重做搜索框与搜索结果页 |

### Status

[OK] **Completed**


## Session 93: 前端样式收口：层级、圆角、断点与图标按钮
<!-- trellis-session: v=2 fp=033992c63358a480 -->

**Date**: 2026-12-03
**Task**: 前端样式收口：层级、圆角、断点与图标按钮
**Branch**: `main`

### Summary

tokens 增加 --z-* 全局分层与 --radius-tag/xl/pill，全站去掉写死的层级与圆角像素值（6/8/9→7、10/14→12、13/22→胶囊）；随区块宽度变化的排版改容器查询（窄于 640px），视口断点只剩 768/1024/1200；艺人页图标按钮合成 MediaIconButton；DESIGN.md 3.3 与第 4 节记录规则。验证：tsc、eslint、4 个单测文件 25 例、e2e matches/responsive/artist-media-admin/governance 179 例，合入后依赖门禁通过。未推送。

### Git Commits

| Hash | Message |
|------|---------|
| `209b1b51` | refactor(frontend): 层级、圆角与断点收进设计变量 |

### Status

[OK] **Completed**


## Session 94: 提示与连接状态优化
<!-- trellis-session: v=2 fp=4d4c62f011827fc0 -->

**Date**: 2026-12-03
**Task**: 提示与连接状态优化
**Branch**: `main`

### Summary

行内提示图标颜色与弹出提示统一、错误加左侧色条；新增 LoadFailure/QueryFailure，QueryContent 与约 35 处读取失败改为原位居中并必带重试；新增连接状态（浏览器在线事件与请求层上报、/readyz 退避探测、onlineManager 暂停查询）与顶部连接胶囊；离线写请求不发出、结果确定为没有提交；播放栏事件流断开显示警示圆点与过时进度；管家接回期间显示正在接回；反向代理非 JSON 的 502/503/504 算作连不上。Codex 补测试并发现 3 处实现问题已修复。

### Git Commits

| Hash | Message |
|------|---------|
| `84f51793` | feat(frontend): 连接状态胶囊、统一读取失败与行内提示颜色 |
| `516d7c86` | fix(frontend): 反向代理的网关错误页算作连不上服务器 |

### Status

[OK] **Completed**


## Session 95: 管家 harness 升级：缓存、只读并发、插话、对话卡片、进度与用量
<!-- trellis-session: v=2 fp=5a8ada22ac2402f8 -->

**Date**: 2026-12-03
**Task**: 管家 harness 升级：缓存、只读并发、插话、对话卡片、进度与用量
**Branch**: `main`

### Summary

对照成熟 agent harness 检查管家并按用户选定的五项实施：Messages 提示缓存标记与会话缓存键（端点拒绝时自动降级并记住），缓存读写与推理用量记录（迁移 0148），页面上下文原位重放保持前缀稳定；交互对话连续只读调用最多 4 个并发；运行中插话（下一步前并入、可撤回、未送达放回输入框）；回答里的站内引用显示为带封面的标签与卡片、播放控制卡；进度“第 N 步 · 已用 m:ss”、实际等待时间、本轮用量与不在眼前时的完成提示。后端由 Codex 子代理经 Orca 实现与测试，前端由主代理完成；每次合入前通知 roomusic-b8、roomusic-c4。遗留：整页对话在 768 宽度下对话列溢出约 48px（原有问题，未处理）；未推送。

### Git Commits

| Hash | Message |
|------|---------|
| `7f43b149` | feat(steward): 交互对话里连续的只读调用并发执行 |
| `4858efc6` | feat(steward): 提示缓存与缓存、推理用量记录 |
| `264d4117` | feat(steward): 运行中插话 |
| `998c077e` | feat(steward): 对话卡片 |
| `0b72c50c` | feat(steward): 回答的进度与用量 |
| `2e541e44` | fix(steward): 对话卡片里艺人头像的首字母按封面框取字号 |

### Status

[OK] **Completed**


## Session 96: 模型修正逐格填空作答与沿用上一轮
<!-- trellis-session: v=2 fp=c92dd0644e846bcc -->

**Date**: 2026-12-03
**Task**: 模型修正逐格填空作答与沿用上一轮
**Branch**: `main`

### Summary

修复模型漏答导致署名拆分失效（Myele Manzanza 等 17 张发行）：每格必答、首轮盲答、冲突追问保留或撤回、写入时沿用、复核 v7 补回；生产抽样后返工为逐格填空（items 按项号必填、角色格程序补出处、严格模式上限预检拆批）。部署 local-d048d424（含 0148），20 个范围复测：缺行 0、卡值不符 0、未丢修正。遗留：上游临时不可用被归为配置错误，另开任务。

### Git Commits

| Hash | Message |
|------|---------|
| `4fc8c432` | feat(curation): 模型修正逐格作答、冲突追问并沿用上一轮 |
| `d048d424` | refactor(curation): 模型修正改为逐格填空作答 |

### Status

[OK] **Completed**


## Session 97: 上游流内错误按临时处理
<!-- trellis-session: v=2 fp=c10b1be68f469ad8 -->

**Date**: 2026-12-03
**Task**: 上游流内错误按临时处理
**Branch**: `main`

### Summary

SSE 流内错误帧在未判出类别时按临时错误退避重试，不再落为请求被拒并在修正调度中升级为配置错误暂停整个模型段；部署 local-3dbc4996。

### Git Commits

| Hash | Message |
|------|---------|
| `3dbc4996` | fix(provider): SSE 流内错误帧未判出类别时按临时错误处理 |

### Status

[OK] **Completed**


## Session 98: 整理模型修正请求加提示缓存键
<!-- trellis-session: v=2 fp=bb2cbbf887f1bd07 -->

**Date**: 2026-12-03
**Task**: 整理模型修正请求加提示缓存键
**Branch**: `main`

### Summary

修正请求在 Responses/Chat 下带固定缓存键 curation-correction，后续消息不改系统提示词，每批记 curation.correction.usage；生产实测后续消息复用首轮约 2.25 万输入 token，不改结构

### Main Changes

- FillTrialRequest.CacheKey；Messages 协议不带键
- 后续说明移入末条用户消息
- CorrectionReply.Calls/Cached/CacheWrite 与用量日志

### Git Commits

| Hash | Message |
|------|---------|
| `4e3e4994` | feat(curation): 模型修正请求带提示缓存键并记录缓存命中 |

### Testing

- [OK] 新增 4 个单测；改动包整包单测、依赖门禁通过
- [OK] 生产 local-9a92ee30 重试 5 个范围：带后续的一批 49531 输入中 22528 命中

### Status

[OK] **Completed**

### Next Steps

- 修 CI 中 TestPostgreSQLFillTrialBatchRecovery/ReadOnlyAndSampling


## Session 99: 试填集成用例改用填空答复
<!-- trellis-session: v=2 fp=79cf02f338f9b116 -->

**Date**: 2026-12-03
**Task**: 试填集成用例改用填空答复
**Branch**: `main`

### Summary

CI 中两个试填集成用例的假模型仍按旧数组格式答复，改为逐格填空；^TestPostgreSQLFillTrial 全部通过

### Git Commits

| Hash | Message |
|------|---------|
| `381b598d` | test(curation): 试填集成用例的模型替身改用逐格填空答复 |

### Testing

- [OK] ROOMUSIC_TEST_RUN=^TestPostgreSQLFillTrial 集成全部通过；依赖门禁与 cmd/roomusic 单测通过

### Status

[OK] **Completed**


## Session 100: 模型修正提示词重写
<!-- trellis-session: v=2 fp=a38183c218bc05db -->

**Date**: 2026-12-03
**Task**: 模型修正提示词重写
**Branch**: `main`

### Summary

提示词按何时填/输入/出处/字段/清理/角色/线索/格式分块，与 scan 相同填无，四个经核对器把关的例子，冲突追问给判断标准；生产 20 个范围实测空修正 206→0，真实修正 98 保持

### Git Commits

| Hash | Message |
|------|---------|
| `295b5dca` | feat(curation): 重写模型修正提示词，现值已正确时填无 |

### Testing

- [OK] 例子过核对器等 3 项新单测；app/upstreammock 整包单测、依赖门禁；修正调度与试填集成通过
- [OK] 生产 local-a8bcac99 重试 20 个范围：被拒/缺格 0，每范围输出约 2.5K→0.8K

### Status

[OK] **Completed**


## Session 101: 后台核对类提示词重写并部署
<!-- trellis-session: v=2 fp=abbb10a1f86cad56 -->

**Date**: 2026-12-03
**Task**: 后台核对类提示词重写并部署
**Branch**: `main`

### Summary

VerifyEvidence 提示词按名字核对、艺人身份、发行并入分块，写明各结论的含义、标准和后果，要求理由与结论一致；different 写明永久生效、没有反证不要选。生产已换到 local-08ab5c16。

### Main Changes

- 新增 internal/app/curation_verify_prompt.go 与单测；backgroundPrompt(VerifyEvidence) 改用新提示词，重判沿用并追加原句

### Git Commits

| Hash | Message |
|------|---------|
| `941a56be` | feat(curation): 后台核对提示词按选项写明含义、标准与后果 |
| `717a1005` | chore(task): 归档后台核对类提示词重写 |

### Testing

- [OK] TestPackageDependencyDirections、go test ./internal/app/ 整包（主代理，合并结果）；4 组定向集成（测试代理）全部通过

### Status

[OK] **Completed**

### Next Steps

- 38 条旧的 verify_name 拿不准因发行身份摘要变了，unsettled 重开不了；等新的核对项出现后再看结论分布。候选选择提示词暂不改（R6 数据见归档的 PRD）。


## Session 102: 按文件里的插件编号识别（iTunes plID）
<!-- trellis-session: v=2 fp=a170f7c141833358 -->

**Date**: 2026-12-03
**Task**: 按文件里的插件编号识别（iTunes plID）
**Branch**: `main`

### Summary

插件清单可声明文件编号键（file_ids）；扫描按声明读取 m4a 的 plID 等并存入 track_file_ids（迁移 0153），声明变化自动增量重读。识别先走编号路线（file_id_lookup + album_tracks），MB 已认出的专辑也建插件对应，字段只补空、显示 MB 优先。iTunes 示例插件 1.1.0 按 tw/jp/us 查 plID。前端插件页显示文件标签、识别结果标出按文件编号。生产验收：26 张带 plID 的专辑全部走编号路线，东京事变两张认出；发现同一专辑不同商店前缀判 existing_link 冲突 3 张，按用户决定改为规则 4（已认出不重查、同源旧对应保留），部署 local-8fc76f8c 后 3 张恢复，冲突列表清空。另：插件升级安装会重置为停用，需重新启用。

### Git Commits

| Hash | Message |
|------|---------|
| `a83546b0` | feat(plugins): 清单声明文件编号，扫描读取并存入 track_file_ids |
| `6966dee5` | feat(curation): 按文件编号识别插件专辑，iTunes 示例插件查 plID |
| `521598f4` | feat(plugins): 插件页显示声明的文件标签，识别结果标出按文件编号 |
| `0fcb19d5` | test(plugins): 文件编号的解析、清单、扫描重读、编号识别路线与界面用例 |
| `2fdad9e5` | fix(plugins): 清单无效的预检报错改为中文单行，不显示内部代号 |
| `7fb9397a` | test(plugins): 文件编号界面文字断言与清单报错样本按新文字更新 |
| `159fc259` | fix(curation): 已被插件认出的专辑不再按编号重查，同源旧对应保留（规则 4） |
| `8fc76f8c` | test(curation): 规则 4 恢复规则 3 遗留的同源 existing_link 冲突 |

### Status

[OK] **Completed**


## Session 103: 界面样式审查三批：共用组件、简陋页面、布局收尾
<!-- trellis-session: v=2 fp=9868f9bc9c9a2aa3 -->

**Date**: 2026-12-04
**Task**: 界面样式审查三批：共用组件、简陋页面、布局收尾
**Branch**: `main`

### Summary

第 1 批统一共用组件（分段与胶囊、对话框、按钮、缩略图、空状态等）并让各区改用；发现 composes 会把共用样式内联进懒加载分块、晚加载时压掉本地覆盖，改为被组合模块基础规则写 :where、全局样式进 @layer base。第 2 批重做简陋页面：状态页、紧凑空状态、详情占位、路径列表、编辑发行信息的分组字段表、操作记录两行列表、收藏与评分改用合集页头。第 3 批布局收尾：专辑页头顶端对齐、窄屏行首不画竖线与居中（useLineStarts、容器查询）、流程条窄屏横排渐隐（useScrollFade）、密钥区独占一行、删无用类、圆角并回档位、例外写进 DESIGN.md。三批各有改前改后逐像素对照页（temp/archive/2026-12-03/ui-polish-*）。

### Git Commits

| Hash | Message |
|------|---------|
| `8deb284f` | feat(ui): 设计变量补时长、缓动、行高、展示字号、衬线展示字与封面上的白字和遮罩 |
| `317ed1ec` | feat(ui): 分段与胶囊共用一份外观，选中态统一为金色浅底；分段选择、写进地址的分段与胶囊、菜单与外观切换、全屏播放器改用它 |
| `2de240c7` | feat(ui): 按钮加小号与链接用的按钮外观 |
| `266dc822` | feat(ui): 新增选项卡片、圆形播放键与媒体卡片的共用样式 |
| `defcb65c` | feat(ui): 对话框加宽度档与标题区、正文、按钮栏；确认框改用它们；新增锚点弹出层与整屏透明对话框 |
| `71a95b6b` | feat(ui): 新增无标签输入框、勾选行、字段错误行、键值列表、计量条、计数徽标、转圈与返回链接；标签加计数档，页面加返回插槽，删除没人用的 StatList |
| `2182739a` | feat(ui): 缩略图加尺寸档、无封面一律唱片图标；艺人圆章加中号、大章字号按直径取比例；头像加尺寸档；播放器封面加缩略图档；新增曲目行共用样式 |
| `ce635779` | refactor(ui): 过渡时长与缓动、行高、字号改用设计变量；12px 以下的字号提到 12px，去掉 --space-5 兜底 |
| `aa96cc11` | refactor(catalog): 专辑区改用共用组件 |
| `e34cf62f` | refactor(artists): 艺人区改用共用组件 |
| `c3a44447` | refactor(personal): 个人区改用共用组件，修复评分页三个页签同时被标为当前 |
| `3c583b44` | refactor(search): 搜索与最近播放改用共用组件 |
| `6be371ee` | refactor(player): 播放器改用共用组件 |
| `f3b4d47a` | refactor(library): 曲库与自动整理改用共用组件 |
| `2ed0070a` | refactor(governance): 元数据区改用共用组件 |
| `2d4422cf` | refactor(settings): 设置各页改用共用组件 |
| `9efd59bb` | refactor(steward): 管家区改用共用组件 |
| `c9e0a0db` | refactor(shell): 外壳与我的页改用共用组件 |
| `a35a8c96` | refactor(ui): 全局收尾：转圈、动画时长、列表行圆角与没人用的类 |
| `78d37225` | docs(ui): 记录共用组件、选中态、动效与页面通用细节 |
| `04947c8e` | test(ui): 按共用组件更新断言，新增组件与 B1、B2 用例 |
| `57c9a444` | fix(ui): 共用样式的基础规则降为 :where，全局样式放进 base 层；可换行标签不再撑宽 |
| `729c4cdb` | test(ui): e2e 按对话框关闭按钮、圆形播放键与“曲库”改名更新断言 |
| `f9f14565` | feat(ui): 共用组件：空状态紧凑档、状态页、详情占位、路径列表；行内错误去掉重复强调，复制图标 |
| `a15fb9b1` | feat(ui): 状态页统一（页面、权限、专辑、艺人、歌单、扫描不存在）；登录卡片浮起、顶部金线，服务不可用改用状态块 |
| `94dd0851` | feat(ui): 专辑空库与筛选无结果用整页空状态；插件、来源先后、局域网设备、操作记录、“我的”页歌单用紧凑空状态，入口不在标题右侧重复 |
| `b6e710de` | feat(ui): 元数据、待认领、外部匹配未选中时详情区居中显示淡图标与原句 |
| `ecdd0966` | feat(governance): 编辑发行信息改成分组的字段表：字段名、现在的值、三段选择，自定义在下方展开，被替换的值划掉；窄时每个字段两行 |
| `5848c159` | fix(ui): 紧凑空状态靠左；编辑发行信息的分段底槽可见、窄屏左对齐、字段名列加宽 |
| `b6bdad83` | feat(catalog): 取值来历的“N 项一致”改成靠左的可展开文字，展开后两列列出一致的字段；去掉底部灰色底带 |
| `e36001d4` | feat(governance): 详情里的文件路径改成带图标的等宽行，其他发行改成带缩略图的链接行 |
| `42576a18` | feat(governance): 操作记录由表格改成两行的记录：改动与对象、改动明细，时间、操作者与来源；撤销在右侧；设置栏目改宽版 |
| `70ce4393` | feat(personal): 我的收藏与我的评分改用合集页头（星形、徽章封面），评分页的播放全部移到页头 |
| `206826ab` | fix(artists): 窄屏的角色胶囊行算上伸到两边的负边距，筛选与排序换到下一行，不再压在胶囊上 |
| `788553bd` | docs(ui): 记录空状态两档、状态页、详情占位、路径列表与第 2 批各页的外观 |
| `e7f3b3f4` | fix(governance): 编辑发行信息的“按原名得出”与扫描值改用次要文字色，满足对比度 |
| `91ec246b` | test(ui): 按第 2 批的页面结构更新断言，补空状态、状态页、详情占位、路径与发行列表、一致字段与合集页头的用例 |
| `848205de` | fix(catalog): 专辑页头封面与标题顶端对齐，长标题时封面留在页头顶部 |
| `e8ff12ca` | fix(catalog): 窄屏专辑页概况的行首不画分隔线（useLineStarts 标出每行第一项），操作行与评分星居中 |
| `f05bc875` | fix(ui): 曲库流程条宽屏折行不留孤字；窄屏收成紧凑的一行，横向滚动、被遮住的一端渐隐（滚动渐隐提成 useScrollFade，与设置栏目共用） |
| `e2f035e4` | fix(curation): 外部来源的密钥区单独占网格一整行，不再把同一行的另一格拉高 |
| `31f5b160` | fix(ui): 页头说明控制行宽，折行不留孤字 |
| `f2dde90a` | refactor(artists): 字母分组标题用 --font-display-serif |
| `e8c8ce59` | fix(ui): 页签下面紧跟的区块不再画上边线，去掉我的收藏里重复的两道横线 |
| `a8a284fd` | refactor(ui): 删掉没人用的类（曲库设置的 lines、actions，管家设置的 value，曲目行的 cell） |
| `306fbcaa` | refactor(ui): 散值并回档位（圆角），档位外的行高与封面上的颜色注明原因；整理页的警示改用行内提示的警示档 |
| `30d7905a` | docs(ui): 记录档位外的例外、元信息分隔、流程条窄屏、页签后的区块与两列网格的附属内容 |
| `79f85e77` | fix(artists): 窄屏艺人页头的操作行居中，与单独一行的评分星一致 |
| `c5aee5aa` | test(ui): 第 3 批：行首标记与滚动渐隐钩子、流程条两段现状、密钥区独立一行与警示改用行内提示的用例 |

### Status

[OK] **Completed**


## Session 104: 待处理页：四个管理页合一（多来源）
<!-- trellis-session: v=2 fp=58f17c7fd3355f51 -->

**Date**: 2026-12-04
**Task**: 待处理页：四个管理页合一（多来源）
**Branch**: `main`

### Summary

元数据、外部匹配、待认领、重复艺人合成 /inbox 待处理页：汇总接口（open 七类、done 四类、四种处理者）、识别结果列出全部来源、插件点名与整张忽略、重新查询含插件；已删除插件的结论灰显保留、可撤销对应、不计入待处理。修了 match-results 只读事务 FOR SHARE 的 503 与汇总 JIT 慢（6–12 秒到几十毫秒）；前端测试发现的认领提示、插件点名解码、保留后的插件资料、身份建议刷新四处缺陷；截图复核修了窄屏来源表与无结论时的文案。新增 5 个集成用例、录 25 份新样本；契约、门禁、e2e inbox 14 项通过。合入本地 main，未推送。

### Git Commits

| Hash | Message |
|------|---------|
| `84c7c0e3` | docs(spec): 前端规范改到待处理页（路由参数、目录归属、组件、验证分层） |
| `fec644dc` | fix(inbox): 窄屏来源表按行排布；没有来源给出结论时不写“都没认出” |
| `3cf9fabe` | test(inbox): 测试替身对上识别结果与冲突列表的 operation_id 区分 |
| `f3900342` | test(inbox): 重录文件编号冲突样本（识别结果含 sources 与 operation_id） |
| `7afc5ef9` | fix(inbox): 解码器对上新样本：问题列表的插件信息、已忽略候选、operation_id 只在识别结果 |
| `cc3e9701` | test(inbox): 待处理后端集成用例与接口样本 |
| `18d78fd4` | feat(inbox): 待处理汇总接口、多来源识别结果、插件点名与整张忽略、已删除插件的结论（后端） |
| `70fd329c` | test(inbox): 待处理页的 Vitest 与 e2e 用例，旧四页测试迁移或删除 |
| `ede763b2` | fix(inbox): 认领提示与焦点、插件点名解码、保留后的插件资料、身份建议撤销后刷新与重判 |
| `c702f27e` | feat(inbox): 来源表认出未知停用原因，已删除插件灰显并可撤销对应 |
| `3541b761` | feat(inbox): 元数据、外部匹配、待认领、重复艺人合成待处理页（前端实现，测试待补） |

### Status

[OK] **Completed**


## Session 105: 全库重扫：插件重查、全新重做与旧操作清理
<!-- trellis-session: v=2 fp=2f649ceb27c61bce -->

**Date**: 2026-12-04
**Task**: 全库重扫：插件重查、全新重做与旧操作清理
**Branch**: `main`

### Summary

全库重扫加入插件重查与全新重做（迁移0155），进度同步流程条；修插件候选碟数可空的解码失败；全新重做完成时删除清扫前操作记录（迁移0156），撤销未归类错误写日志。生产依次部署 local-a4f3182f、local-bddbe7b7、local-254a732c，未推送。

### Git Commits

| Hash | Message |
|------|---------|
| `a4f3182f` | feat(curation): 全库重扫加入插件重查与全新重做，进度同步到流程条 |
| `bddbe7b7` | fix(inbox): 插件候选没有碟数、曲数时照常列出 |
| `254a732c` | fix(curation): 全新重做完成时删除清扫前的操作记录 |

### Status

[OK] **Completed**


## Session 106: 曲名 feat. 嘉宾计入曲目艺人；改错字保留本地标点
<!-- trellis-session: v=2 fp=129dfa12d4727c36 -->

**Date**: 2026-12-04
**Task**: 曲名 feat. 嘉宾计入曲目艺人；改错字保留本地标点
**Branch**: `main`

### Summary

分析 12-04 新入库专辑整理情况，发现两类缺口并由程序直接处理：曲名 feat./ft./featuring 嘉宾补入曲目艺人（CommonVersion 11，不影响专辑艺人推断、合辑与分组）；verify_name 错字修正以本地原文为底只换错字，旧未决项重合成、已写入的错字修正升级时经正常写入路径改写（rule_version 3）。两者合并后带曲名嘉宾的曲目艺人只对原署名改错字再接嘉宾。管家通用建议加入“分析这次新入库歌曲的整理”。本地 main 已快进，未推送、未部署。

### Git Commits

| Hash | Message |
|------|---------|
| `55eeb748` | feat(scan): 曲名 feat. 嘉宾计入曲目艺人 |
| `4ebfc0ba` | feat(curation): 名字核对改错字只替换写错的字，保留本地标点 |
| `2ab82bb8` | merge: 改错字保留本地标点并入曲名嘉宾分支 |
| `e4fc2ee0` | docs(spec): 名字核对错字合成说明带曲名嘉宾的曲目艺人 |
| `e0e90a8a` | feat(steward): 通用建议加入“分析这次新入库歌曲的整理” |

### Status

[OK] **Completed**


## Session 107: 交互后样式修整合入；概览“开始使用”清单
<!-- trellis-session: v=2 fp=cc7241619802ad58 -->

**Date**: 2026-12-04
**Task**: 交互后样式修整合入；概览“开始使用”清单
**Branch**: `main`

### Summary

合入外部识别与设置页交互后样式修整；新增管理员概览“开始使用”清单（音乐目录、管家模型、自动整理），取代空曲库说明与首次扫描提示

### Git Commits

| Hash | Message |
|------|---------|
| `55f44694` | fix(ui): 外部识别统一行结构；操作后的状态与布局不跳、不残留 |
| `fc4d6ff8` | feat(ui): 概览“开始使用”清单：音乐目录、管家模型、自动整理 |

### Testing

- [OK] vitest 463 个相关单测、e2e 概览与清单 53 个、依赖门禁

### Status

[OK] **Completed**


## Session 108: 管家按条件筛选曲库
<!-- trellis-session: v=2 fp=8189215fe2883a5e -->

**Date**: 2026-12-04
**Task**: 管家按条件筛选曲库
**Branch**: `main`

### Summary

search_library、list_albums 新增 where：all/any 两层、最多 8 个条件，比较方式含正则（≤200 字符，先校验）；条件编译为参数化 SQL，单条语句限 8 秒，超时转 validation_failed。整理字段（显示层、MB 匹配层级、最近扫描新增）仅管理员可用；字段权限错误用 validation_failed，因为 permission_denied 的说明会被运行时换成固定文字。结果带 matched 和 matched_release_id。A1–A8 定向用例通过，依赖门禁新增 libraryfilter 规则。

### Git Commits

| Hash | Message |
|------|---------|
| `aeb0f82f` | feat(steward): search_library 与 list_albums 支持按字段条件筛选 |

### Status

[OK] **Completed**


## Session 109: 统一翻页组件
<!-- trellis-session: v=2 fp=bfaa55d7ab3a1094 -->

**Date**: 2026-12-05
**Task**: 统一翻页组件
**Branch**: `main`

### Summary

全站翻页统一为页码条（设计稿 B：当前页金色浅底，窄屏收成 ‹ 5 / 20 ›）；支持 hasMore 与按钮模式、align=end；删除 SearchPagination 与两个对话框手写翻页；修复路由 Link 把第 1 页标成 aria-current（activeOptions exact）；Codex 补 pageWindow 与组件单测、更新 9 个 e2e spec；更新组件目录与设计指南；已推送 main。

### Git Commits

| Hash | Message |
|------|---------|
| `e39b921e` | feat(ui): 统一翻页为页码条，删除搜索与对话框里各自的翻页写法 |
| `ad094a30` | fix(ui): 翻页链接按完整查询参数判断当前页，不再把第 1 页标成 aria-current |
| `52a04021` | test(ui): 翻页组件与页码窗口的单测，更新受影响的页面单测与 e2e |
| `41a6e60c` | docs(ui): 记录统一后的翻页组件合同与样式 |

### Status

[OK] **Completed**


## Session 110: 新版本提示与更新说明双语
<!-- trellis-session: v=2 fp=005b80b44daef9ee -->

**Date**: 2026-12-05
**Task**: 新版本提示与更新说明双语
**Branch**: `main`

### Summary

更新说明改为中英双语并由检查脚本与发布流程核对，v0.8.13 Release 补英文；新增检查新版本：每天查 GitHub 最新正式版（经全局代理），迁移 0160，管理员侧栏版本号金色圆点、关于页新版本链接与开关，ROOMUSIC_UPDATE_CHECK_DISABLED 部署关闭，ADR 0014

### Git Commits

| Hash | Message |
|------|---------|
| `30039f1e` | docs(release): 更新说明改为中英双语，发布前检查双语结构 |
| `607bd908` | feat(update-check): 每天查询 GitHub 最新正式版，管理员接口与部署关闭变量 |
| `318297d3` | feat(ui): 侧栏版本号新版本圆点，关于页新版本链接与检查开关 |
| `4b8f5fec` | test(update-check): 版本比较、调度失败场景、接口权限与前端圆点和开关 |
| `8b0e4fc9` | docs(update-check): ADR 0014、接口合同与部署关闭方法 |

### Status

[OK] **Completed**


## Session 111: 社群方案与社群入口
<!-- trellis-session: v=2 fp=4a650397877ac7c7 -->

**Date**: 2026-12-06
**Task**: 社群方案与社群入口
**Branch**: `main`

### Summary

定社群方案（GitHub 留底、中文 QQ 群、英文 Discord、TG 只发更新，草案在 temp/community/plan.md）；关于页加社群分组（QQ 群号点击复制、讨论区），新增整理结果不对的 issue 模板并把三个模板改双语，README 中英文加社群一节；QQ 加群分享链接带分享人 QQ 号，改为只放群号

### Git Commits

| Hash | Message |
|------|---------|
| `b2fffa6b` | feat: 关于页与 README 加社群入口，新增整理结果不对的 issue 模板 |

### Status

[OK] **Completed**


## Session 112: 诊断信息补设置摘要，专辑页复制整理信息
<!-- trellis-session: v=2 fp=3abf2298ad067e68 -->

**Date**: 2026-12-06
**Task**: 诊断信息补设置摘要，专辑页复制整理信息
**Branch**: `qlqqs/diagnostics-curation-report`

### Summary

诊断导出加 features 与 problem_logs；新增专辑整理报告接口与专辑页「复制整理信息」；超 60000 字符改下载；issue 模板合并整理信息

### Main Changes

- 后端：features 摘要、日志 MinLevel、release-groups 整理报告（共同标签、脱敏、错误码、300 文件与 30 秒上限）
- 前端：useReportExport 泛化，专辑页管理菜单加复制整理信息，顶部提示

### Git Commits

| Hash | Message |
|------|---------|
| `44dcaf39` | feat(diagnostics): 诊断信息补设置摘要，专辑页复制整理信息 |

### Testing

- [OK] diagnostics 包、catalog/app/steward httpapi/apitools 整包单测、三个 PostgreSQL 诊断集成用例、api-contract 1067 条、专辑页 5 条、关于页与解码器 62 条、typecheck、eslint

### Status

[OK] **Completed**

### Next Steps

- TODO：管家按条件建歌单


## Session 113: M3U 歌单导入导出；以 root 运行的两个权限风险
<!-- trellis-session: v=2 fp=879b981ddfbdd3e8 -->

**Date**: 2026-12-06
**Task**: M3U 歌单导入导出；以 root 运行的两个权限风险
**Branch**: `main`

### Summary

个人歌单支持上传或拖入 M3U/M3U8 导入（路径后缀唯一命中、EXTINF 艺人歌名时长±2秒唯一命中，UTF-8/GB18030，迁移 0161）与导出 M3U8；结果对话框重做为分段计量条加可展开的未找到条目，导入后新歌单卡片短暂高亮。部署模板在 PUID 非 0 时自动把 data、backups 属主改回运行身份；以 root 运行仍读不了时，文件夹浏览与扫描诊断提示网络存储降权、改用音乐属主的 PUID/PGID。

### Git Commits

| Hash | Message |
|------|---------|
| `03c3cd1c` | feat(playlists): M3U 歌单导入导出 |
| `ba39dada` | fix(playlists): 导入汇总的分隔符按界面语言取 |
| `ec8dc366` | fix(deploy): 以 root 运行的两个权限风险 |

### Status

[OK] **Completed**


## Session 114: 扫描收尾卡在 99% 的修复
<!-- trellis-session: v=2 fp=38150af3842e8e12 -->

**Date**: 2026-12-07
**Task**: 扫描收尾卡在 99% 的修复
**Branch**: `main`

### Summary

外部诊断包显示扫描停在 99%：收尾共用 30 秒期限，失败只记日志，记录停在 running。期限放宽到 120 分钟；收尾失败经连接池补写 incomplete/finalize_failed 并清暂存；StartScan 提交确认丢失按 start_failed 收口；补两条集成测试，更新扫描协调合同。用户决定不记失败步骤，排查交管家自查任务。

### Git Commits

| Hash | Message |
|------|---------|
| `c6756fd6` | fix(scan): 收尾失败补写未完成终态，期限放宽到 120 分钟 |
| `74ed92e1` | docs(trellis): 扫描收尾卡在 99% 的任务记录 |

### Status

[OK] **Completed**


## Session 115: 管家问题报告与权限一次定全
<!-- trellis-session: v=2 fp=32ff2ca0dc744430 -->

**Date**: 2026-12-07
**Task**: 管家问题报告与权限一次定全
**Branch**: `main`

### Summary

问题报告卡片与后台问题调查（迁移 0164）、管理员管家读日志能看到错误原文；管家权限按“默认可用、只列例外”一次定全：通用接口工具 list_api_routes/api_get/api_request（写入经确认）、文件 list_files/read_file/search_files（范围不扩）、完整 JSON 日志滚动写入数据目录 logs/、后台调查按只读属性自动纳入工具；ADR 0005 第 3 节改为总表。未推送、未部署。

### Git Commits

| Hash | Message |
|------|---------|
| `53b399cf` | feat(steward): 问题报告卡片、后台问题调查与日志错误原文 |
| `aa2a1250` | feat(steward): 管家权限按“默认可用、只列例外”一次定全 |

### Status

[OK] **Completed**


## Session 116: 管家前端诊断：浏览器端全量记录与现场只读检查
<!-- trellis-session: v=2 fp=209aab056cc98ea1 -->

**Date**: 2026-12-07
**Task**: 管家前端诊断：浏览器端全量记录与现场只读检查
**Branch**: `qlqqs/steward-client-diagnostics`

### Summary

所有登录页面的请求、错误、操作轨迹与环境入库（迁移 0165，保留 30 天）；管家可对在线页面做固定的只读现场检查（含截图），对方页面不提示、有审计；删除旧 client-errors 接口

### Main Changes

- 后端 clientevents 包（入库、屏蔽、额度、清理、在线页面推送与现场检查）、结果回传接口、probe_client_page/list_client_pages 工具、事件流下发 diagnostics.probe
- 前端 shared/diagnostics（网络、错误、媒体、控制台、操作、环境、记录器、现场检查、截图）；请求层记 invalid_response 带响应体开头
- 凭据键名规则前后端各一份互指；私人查询由 steward、curation 各自导出；两个页面专用接口进 call_api 排除清单

### Git Commits

| Hash | Message |
|------|---------|
| `40dc5252` | feat(diagnostics): 管家前端诊断：浏览器端全量记录与现场只读检查 |

### Testing

- [OK] go test ./internal/platform/diagnostics/... ./internal/zones/httpapi/... ./internal/steward/apitools/...；依赖门禁与路由覆盖通过
- [OK] vitest：shared/diagnostics、query-cache-snapshot、request（91 通过）、api-contract（1079 通过）；tsc、eslint 通过；e2e client-diagnostics 2 例通过（在最后两处修正之前跑的）

### Status

[OK] **Completed**

### Next Steps

- 推送 main 并按发版流程部署；有问题的反代实例更新后让管家查原因


## Session 117: MP3 首帧前多余字节的识别
<!-- trellis-session: v=2 fp=7c711367e8820687 -->

**Date**: 2026-12-07
**Task**: MP3 首帧前多余字节的识别
**Branch**: `main`

### Summary

他人诊断里 58 个 .mp3 报格式暂不支持：判型要求首帧紧跟 ID3 或位于第 0 字节。改为仅 .mp3 扩展名在 64 KiB 内用两帧校验找首帧，时长找不到时回退旧单帧头规则；未知格式缓存升 .unknown3，下次扫描生效（用户选择，不自动扫、不加迁移）。Codex 实现与测试分开派，验收标准 A1–A7 有对应用例；已快进合入 main，未推送。

### Git Commits

| Hash | Message |
|------|---------|
| `c3a0f30d` | fix(scan): MP3 首帧前有填充或杂字节时仍能识别 |

### Status

[OK] **Completed**


## Session 118: 扫描保存批事务与增量目录跳过
<!-- trellis-session: v=2 fp=e898229b4aa26022 -->

**Date**: 2026-12-07
**Task**: 扫描保存批事务与增量目录跳过
**Branch**: `perf/scan-batch-save`

### Summary

保存阶段按批事务提交（含刷新合并、批量插入、批内异步提交），整根增量按目录签名跳过未变目录；10 万首 S1 36 分 38 秒→19 分 10 秒，S2 21 分，S3 2 分 36 秒，S4 约 6 秒

### Main Changes

- 保存批事务：50 个候选或 1 秒一批，逐候选保存点，批末一次刷新，SET LOCAL synchronous_commit=off（规范 I8 加扫描例外）
- 目录签名跳过：迁移 0166 library_directory_states；归组、合并、根忽略变化使签名失效；有文件诊断的目录不留签名
- 逐条语句避开暂存表无索引子查询（JIT）；增量确认按整根

### Git Commits

| Hash | Message |
|------|---------|
| `c2908d2e` | fix(scan): 有文件诊断的目录不留签名；测试适配目录跳过 |
| `7ccb2188` | perf(scan): 保存逐条语句避开暂存表 JIT，增量确认按整根 |
| `19ebb7af` | docs(spec): 保存批事务、目录签名跳过、扫描批异步提交例外与批内反馈快照 |
| `abea14e5` | fix(scan): 同批新建发行与发行组按实际保存时间记创建时间，恢复代表版本与新增顺序；样本恢复原值 |
| `a79adae9` | test(scan): 更新目录签名失效断言，补人工改组精确失效用例，重录扫描报告样本 |
| `697605ff` | merge: 目录跳过返工并入批量保存分支 |
| `e183ba17` | fix(scan): 批事务协议收进 CandidateBatch，批末失败逐个重试，封面在事务外准备，恢复原刷新范围，删除旧封面反馈路径；补保存批测试 |
| `5b751ef8` | fix(scan): 跳过目录计入本轮观察，签名失效收为单一入口并精确到受影响目录；补目录跳过测试 |
| `a8ea1610` | merge: 增量目录跳过并入批量保存分支 |
| `06c0aba3` | perf(scan): 保存阶段按批事务写入、批末统一刷新，观测与标签证据批量插入，批事务不等写盘提交 |
| `d5889a08` | perf(scan): 整根增量按目录签名跳过未变目录（迁移 0166） |

### Testing

- [OK] 改动包整包单测、依赖门禁、前端契约测试；library 包全部集成用例、其他包 230 个扫描相关用例、69 个迁移相关用例通过
- [OK] 10 万首测量与 S3 精确核对（1000/1000 改名、12/12 缺失、20/20 移动）

### Status

[OK] **Completed**

### Next Steps

- AC4 写锁 p99 2–3.2 秒超标，暂保留 1 秒收口
- 剩余热点：读标签阶段暂存逐文件同步提交（WalSync 82%）、整理阶段五条整表更新、S3 暂存存在性查询
