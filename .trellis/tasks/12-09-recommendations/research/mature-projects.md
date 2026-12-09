# 成熟项目的库内推荐与 AI 歌单调研（2026-12-09）

Plex 官方博客与支持页抓取返回 403，部分内容来自搜索摘要与论坛。

## Plex / Plexamp

- 声音分析：曲目、专辑、艺人放进 N 维“音乐宇宙”，近即相似；Plex Pass 专属，新功能只在 Plexamp 播放。https://techcrunch.com/2021/08/12/plexs-new-feature-matches-your-sonically-similar-music-to-make-playlists/ ；https://support.plex.tv/articles/sonic-analysis-music/
- Mixes for You：取近期重度循环的专辑聚类成几个混音，再掺入声音相似专辑；无播放历史不出现；刷新周期未查到，用户要求手动刷新。https://forums.plex.tv/t/plex-amp-allow-refreshing-mixes-for-you/814425
- 电台：曲目电台（声音相似）、专辑电台（整张相近专辑）、艺人电台（相似艺人）、风格/情绪电台（标签内随机）、Library Radio（热门/高评分全库）、Time Travel（从最早放到最新）。Deep Cuts 做法未查到。
- Sonic Adventure：选起点终点，声音过渡路径，距离越远中间越多（可 20+ 首）。https://forums.plex.tv/t/sonic-adventure/757136
- Guest DJ：按当前曲目声音特征往队列插歌，模式 Stretch/Gemini/Freeze；要求全库分析完成。https://forums.plex.tv/t/guest-dj/816330
- Sonic Sage（2023-05）：ChatGPT 列歌名，Plexamp 再匹配本地库或 TIDAL；用户自备 OpenAI 密钥。TIDAL 集成 2024-10-28 结束后基本无用。失败：多数歌库里没有、100 首只回 10 首、偏热门、同名匹配失败。https://forums.plex.tv/t/plexamp-sonic-sage-feature-listing-mostly-songs-i-dont-have/882156
- 常见不满：电台反复放同一批歌/同几张专辑。https://forums.plex.tv/t/plexamp-style-radio-stations-only-playing-songs-from-same-3-to-5-album/712864

## AudioMuse-AI（https://neptunehub.github.io/AudioMuse-AI/ALGORITHM）

- Instant Playlist：单次带工具调用（最多 4 个，去重），全空时带失败原因重规划一次。工具：seed_search（种子相似、合并/相减、路径）、text_match（CLAP 文字配音频/歌词）、knowledge_lookup（模型给筛选条件+种子艺人，库内执行）、search_database（流派/情绪/BPM/调性/年份/评分/时长/新加入）。模型不编歌名、不写 SQL，只读连接。
- 校验：正则先从请求提年份、BPM、数量、否定词；请求没提的年份和排除条件删除；只含否定词的文字匹配丢弃（向量把否定读反）；相对年代在代码里算。
- 补齐：降低阈值、去掉软条件重查再重排、按流派补。面向小型本地模型。
- Sonic Fingerprint：最常播放曲目，专辑设上限，按距今天数指数衰减（半衰期 30 天）加权平均向量，取最近邻。
- Song Path：起止向量插值，各点取首个通过检查的近邻（不重复、不同名、艺人上限、距离去重）。
- 全局约束：艺人上限、同一艺人不连放 3 首、近似重复去重。
- Navidrome 0.62 经插件支持 OpenSubsonic `sonicSimilarity` 扩展：`getSonicSimilarTracks`、`findSonicPath`，Symfonium 等已支持。https://opensubsonic.netlify.app/docs/endpoints/findSonicPath

## 其他

- Jellyfin InstantMix：种子流派内随机 200 首，不看声音。
- Navidrome：相似靠 Last.fm/Deezer；智能歌单是 `.nsp` 规则文件。
- Roon Radio：可限本地库；跳过可填原因。
- Funkwhale：“少听”电台；自定义电台按艺人与标签。
- Lyrion DSTM：列表放完续播相似，bliss 混音器基于声音分析。
- Spotify：Discover Weekly 每周一约 30 首没听过的；daylist 一天多次、看过去 24 小时、显示下次更新时间；AI 歌单按提示词+历史生成，可继续追加指令；Smart Shuffle 推荐只进队列、不改歌单。
- Apple Music Discovery Station：只放没播放过的歌。YouTube Music Ask Music：对话式电台并给建议追问。

## 归纳

- 功能分区：种子电台/续播；为你混音（近期常听聚类+相似）；重新发现（少听、久未播放）；年代/风格/情绪电台；两首之间的路径；播放中插入相似；文字/对话生成歌单。
- 信号：近期常听（半衰期约 30 天）、声音相似、收藏评分、跳过、没听过/少听、多样性约束（艺人上限、不连放、去重、近期播过排除）。用户最大不满是“重复”。
- LLM 歌单两种架构：模型列歌名再匹配（Sonic Sage 式，库内命中低）vs 模型调工具在库内检索（AudioMuse 式，结果必在库内，小模型可用，需处理空结果、否定词、相对日期）。建议后者，复用管家工具框架。
