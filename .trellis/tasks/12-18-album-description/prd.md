# 专辑介绍与模型补全介绍

## Goal

群友问“专辑描述有吗”。现状：艺人有简介，专辑没有介绍。

本任务要做到：
1. 给每个专辑版本补一段介绍，在专辑页显示，标出来源和许可；Subsonic 客户端也能读到。
2. 开放资料库和插件都取不到的艺人和专辑，可以由管理员手动启动“模型补全”，让模型写一段带引用网页的介绍。

## Background（代码调查）

**艺人简介链路**
- 数据：外部表 `artist_external_bios`（0068），人工表 `artist_manual_bios`（0072）。
- 等级见 `backend/internal/catalog/artists_media.go:55-75`：人工 4，有许可的外部来源 3，插件 2，web_search 1。
- 获取：MB url-rels 或 Wikidata 找到维基百科条目，取导语；TheAudioDB 走 `artist-mb.php`。语言写死为先 zh 后 en（`program/artist_media.go:161-182`）。
- 展示与写入：`frontend/src/features/artists/components/artist-bio.tsx`；撤销后写屏蔽；“简介不对”见 `curation/artist_media_reject.go`。
- Subsonic：`getArtistInfo2` 返回 biography（`subsonic/httpapi/browse.go:180`）。

**11-26 以来的变化**
- dbb1eb0f（规则 106）之后，艺人“网络搜索”只让模型认出 MusicBrainz 对应。
- 模型写简介的工具 `submit_artist_media` 已经不注册了，只剩数据库里 `web_search` 的等级。
- README 第 163 行仍写着“整理出带引用网页的图片与简介”，已经过时。

**专辑侧现状**
- 已有 MB 发行组 MBID（`catalog/curation_evidence.go:157` 的 `ExternalGroupID`）。
- 没有发行组的 url-rels，没有 Wikidata，也没有 TheAudioDB 专辑接口（`theaudiodb/client.go:50` 把 artist-mb 写死了）。
- `getAlbumInfo2` 只返回 musicBrainzId（`subsonic/httpapi/browse.go:205`、`protocol/browse.go:132`）。
- 专辑页按本地发行组组织，收藏和评分都挂在组上（`frontend/src/app/routes/album-detail-page.tsx:36-67`）；整理流程按 release 处理。release 级外部整理的模板是封面（`program/enrich_media.go`）。

## Requirements

- **R1 介绍归属：** 每个版本（release）各一份。专辑页显示当前所看版本的介绍；手动编辑只改当前版本。
- **R2 开放来源：** 有 MusicBrainz 发行组对应的版本，自动从维基百科（zh、en）和 TheAudioDB 取介绍。
  - 先 zh 后 en，来源先后可以在设置里调；
  - 标出来源和许可；
  - MB 对应改变后，旧依据取到的介绍要撤下。
- **R3 插件：** 新增插件能力 `album_description`。没有 MB 对应的版本也可以凭标题和艺人名由插件提供。
- **R4 编辑与纠错：** 管理员可以手动编辑，也可以标记“介绍不对”。
  - 自动取得的介绍可撤销；撤销后写屏蔽，不再写回同一条。
  - 操作进入变更记录。
- **R5 Subsonic：** `getAlbumInfo` 和 `getAlbumInfo2` 返回 notes：取代表版本的介绍；代表版本没有时，取组内其他版本的。
- **R6 管家：** 管家能修改介绍、标记“介绍不对”，也能启停模型补全。
- **R7 模型补全（艺人和专辑共用）：**
  - 入口：新开一个“模型补全”队列，由管理员手动启动；艺人页和专辑页各有单个按钮。原来的艺人认人队列不变。
  - 对象：只处理开放资料库和插件都已查过、仍然没有介绍的艺人和专辑版本。
  - 写入条件：模型写一段带 1–5 个引用网页的介绍。程序核对每个引用都确实搜到过，并且至少一页含有该名字，才写入。
  - 等级最低：之后开放来源取到时自动替换。
  - 撤销：可以撤销，撤销后不再补这一项。
  - 上限：单项和整轮都限制工具调用次数和 token；不随整理流程自动开跑。
- **R8 文档：** 修正 README 第 163 行；补上专辑介绍的说明。

## Acceptance Criteria

- [ ] 有维基百科条目的专辑，整理完成后在专辑页显示介绍；来源浮层显示 Wikipedia、条目链接和 CC BY-SA 4.0。
- [ ] 同一组内的两个版本可以有不同的介绍，切换版本时显示各自的介绍。
- [ ] 管理员编辑介绍后立即显示；版本号不对时提示冲突；撤销后恢复为编辑前的状态。
- [ ] 对自动取得的介绍标记“介绍不对”后，介绍消失，再次整理也不会写回同一条。
- [ ] 把版本的 MB 对应改到另一个发行组后，旧介绍被撤下，按新的发行组重新取。
- [ ] Subsonic 客户端的专辑信息里能看到介绍（`getAlbumInfo2` 返回 notes）。
- [ ] 插件声明 `album_description` 后，资料库没有介绍的版本可以由插件补上，来源显示为该插件。
- [ ] 管理员启动模型补全后，只处理资料库和插件都没有介绍的艺人和专辑。
  - 写入的介绍带引用，来源标为网络搜索；
  - 引用了没搜到过的网页时，程序拒绝写入；
  - 单项和整轮的额度用完时自动停止；
  - 撤销以后不再补这一项。
- [ ] 艺人页和专辑页的“模型补全”按钮能单独处理当前这一项。
- [ ] 原来的艺人认人队列行为不变（回归用例通过）。

## Out of Scope

- 模型补全艺人图片。
- 每个专辑组一份的介绍（已选按版本）。
- 认领（claim）时转移介绍。
- zh、en 以外的语言。
- 发行合并时转移介绍（来源发行只是隐藏，介绍跟着原行走）。

## Decisions

2026-12-18，由 qlqq 通过选择框决定：
- **范围：** 和艺人简介对齐，包括开放来源、插件、模型、手动。
- **介绍归属：** 每个版本各一份。
- **模型触发方式：** 单个按钮，加上手动启动的队列。
- **模型是否直接写介绍：** 选择“艺人和专辑都可以让模型写简介”。之前误以为艺人现在仍由模型写简介，纠正后重新选的结果。
- **入口：** 单独的队列，艺人和专辑共用；原来的认人队列不变。界面上叫“模型补全”。

最终规划审批：人工选择路线。2026-12-18 qlqq 回复“开始执行”，批准本规划摘要，按阶段 A → B → C 实施。

## Artifacts

- `design.md`：技术设计。
- `implement.md`：分 A、B、C 三阶段的执行计划。
