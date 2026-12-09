# 竞品的“电台 / 混音 / 自动续播”做法

2026-12-09 按官方文档、官方源码核对；“未确认”表示官方来源没写。

## 两种形态

| 形态 | 含义 | 代表 |
|---|---|---|
| 一次性混音 | 以种子生成一张有限列表，替换当前队列 | Navidrome Instant Mix（Subsonic 默认 50 首，网页 100 首）、Jellyfin Instant Mix（最多 200 首）、Feishin 电台（默认 20 首）、Spotify Radio（保存成歌单） |
| 放完续播 | 用户自己的队列放完后自动往后补相似曲目，不断往下放 | Roon Radio（默认开，队列页开关）、Spotify Autoplay、Apple AutoPlay、Plexamp Autoplay、Feishin Auto DJ、Symfonium Smart Queue |

Plexamp 两者都有：Track/Album/Library Radio、Sonic Adventure（起点到终点的有限过渡列表）、Guest DJ（接管队列），外加 Autoplay。

## 相似度依据

- Plex：服务器本地神经网络声音分析（sonic analysis），按向量距离；艺人相似来自元数据，Mixes For You 结合近期收听。
- Roon：机器学习结合用户与相近订户偏好、流媒体曲库；只用本地库时不用机器学习，按发行日期、演奏者、厂牌、流派匹配。
- Navidrome：外部 agent（Last.fm track.getSimilar、ListenBrainz、Deezer），不够时退到相似艺人热门曲、同流派随机。
- Jellyfin：只按种子的流派标签随机抽。
- Spotify、Apple：未公开。
- Symfonium：Instant mix 客户端按流派；Radio mix 调服务器 getSimilarSongs。Feishin：艺人电台调 getSimilarSongs2、专辑电台调 getSimilarSongs。

## 用户控制

- Roon：赞（加入队列）、踩（跳过并换一首）、只限本地库、过滤不雅内容。
- Plexamp：相似“度数”（1、2、3 度或不限）、可混入共享服务器与 Tidal。
- Symfonium：排除 1–2 星和 7 天内跳过的曲目。
- Feishin Auto DJ：剩几首时补、一次补几首、按相似或随机、是否允许重复。

## 叫法

- “station / radio”来自 Pandora 的电台：从艺人、单曲或流派建台，用赞、踩调整。更早的网络电台法定许可（限制跳过次数）一说未找到官方来源。
- 多家产品里“Radio”同时指网络电台直播流：Navidrome 侧栏 Radio 是网络电台、艺人页 Radio 却是相似歌曲；Roon 区分 Roon Radio 与 Live Radio，并专门写了 FAQ 解释；
  Feishin 的 Radio Stations 是网络电台；Apple Music 的 Radio 标签页以直播电台为主。

## 来源

- Plex：<https://support.plex.tv/articles/sonic-analysis-music/>、<https://www.plex.tv/blog/super-sonic-get-closer-to-your-music-in-plexamp/>、
  <https://www.plex.tv/blog/free-bird-plexamp-spreads-its-wings-for-every-music-lover/>、<https://plex.tv/blog/plex-pro-week-24-my-plexamp-music-journey>
- Roon：<https://help.roonlabs.com/portal/en/kb/articles/faq-what-s-radio-and-how-does-it-work>、<https://help.roonlabs.com/portal/en/kb/articles/faq-what-s-the-difference-between-radio-and-internet-radio>
- Navidrome 源码 `core/external/provider_similarsongs.go`、`core/agents/local_agent.go`、`ui/src/common/playbackActions.js`（<https://github.com/navidrome/navidrome>）
- Jellyfin 源码 `Emby.Server.Implementations/Library/MusicManager.cs`（<https://github.com/jellyfin/jellyfin>）
- Spotify：<https://support.spotify.com/us/article/autoplay/>、<https://support.spotify.com/us/article/Spotify-Radio/>
- Apple：<https://support.apple.com/en-us/109336>、<https://support.apple.com/guide/iphone/listen-to-radio-iph0fc7cdac1/ios>
- Symfonium：<https://docs.symfonium.app/wiki/other/mixes-radio-shuffle-shuffled-what-the-random/>、<https://docs.symfonium.app/wiki/other/smart-queue-and-smart-flow/>
- Feishin 源码（<https://github.com/jeffvli/feishin>）
- Pandora：<https://www.pandora.com/about/mgp>
