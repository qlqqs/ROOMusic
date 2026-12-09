# 现成每日推荐算法与跳过信号调研（2026-12-09）

## 现成实现

- ListenBrainz Daily Jams（troi，读过源码）：候选是 ALS 协同过滤前 1000；只留听过的、去掉 60 天内播过的（另查最近 2 天补滞后）；不足 5 首退回不过滤并在描述说明；去掉“讨厌”；50 首、艺人 ≤2、打乱、两周过期；每小时跑、给刚到本地 0 点的用户生成。Weekly Exploration 只留没听过的。
  https://github.com/metabrainz/troi-recommendation-playground/blob/main/troi/patches/periodic_jams.py
- Jellyfin Playlist Generator 插件（读过源码）：每天 0 点；播放 ≥80% 算播放，否则算跳过；分数 = 0.6×近 7 天频率 + 0.25×近期度 + 0.15×少播奖励，<3 次记 0；30 天内跳过 ≥3 次排除；前 20 首做种子按同流派、同艺人扩展，加 ≤5 首收藏；探索系数、按排名指数衰减抽样。
  https://github.com/Eeeeelias/playlist-generator
- Jellyfin Harmonie：同样用 Discogs-EffNet 与 400 类风格。Personal Mix 按常听风格各一份；Unheard 是没播放过的歌按与常听/收藏/歌单曲目的声音距离排序、艺人 ≤3、听过即下次移出、≥5 首才出现；On Repeat 是 45 天内播 ≥3 次、最久没放的在前。
  https://github.com/mxschll/jellyfin-harmonie
- AudioMuse Sonic Fingerprint：最常播放曲目、专辑上限、半衰期 30 天指数衰减（无日期权重 0.25），加权平均向量取最近邻。
- bliss-mixer（续播）：传入队列防重复，N 首内不重复艺人/专辑，多取再打乱；多种子按共性加权。
- Funkwhale 少听：没播放过的歌随机 100 首。
- Plex：RadioDaysSinceLastPlayed 电台排除近期播过；Library Radio 排除 1 星。每日混音未查到。

## 跳过

- 定义：Spotify 2014 数据 24% 跳过在前 5 秒、35% 在前 30 秒（https://musicmachinery.com/2014/05/02/the-skip/）；跳过预测挑战赛分三档。
- LMS Alternative Play Count（读过源码）：30% 前切走算跳过；5 分钟内又放完撤销；-100..100 近期值，跳过扣分是播放加分的 2 倍，负值随时间回升；只作用本曲。https://github.com/AF-1/lms-alternativeplaycount
- 跳过不一定是不喜欢（https://arxiv.org/pdf/2406.04488）。没查到把跳过扩散到声音相近歌曲的自托管实现。
- ListenBrainz 只按显式“讨厌”过滤（提交门槛与我们相同，拿不到跳过）。

## 调研者建议（小库每日推荐）

- 用户时区 0 点生成，用户+日期固定随机数；固定 ID 只读歌单。
- 约 50 首，熟悉 ~30 / 少听 ~20：
  - 熟悉：播放过或收藏、评分 ≥4；分数 = 时间衰减播放次数（半衰期 30–90 天）+ 收藏评分加分 + 久未播放加分 − 过度播放惩罚；去掉 14 天内播过的。
  - 少听：播放 0–2 次，按到口味中心的声音相似度排；口味中心按常听聚类分多个，避免平均向量揉平。
- 加权随机抽，不取最高分；前 7 天推荐出现过的不选；艺人、专辑各 ≤2；1–2 分评分排除。
- 不够时按“上次出现在推荐里最早”回填。冷启动用收藏/高评分；都没有则按声音聚类与流派年份分层随机。
- 跳过值得开始记录（事后补不回）：播放区手动切且未达门槛记一次，带已播秒数；5 分钟内放完撤销；30 天内跳过 2–3 次且未放完过的暂停推荐 30 天；只作用本曲。
