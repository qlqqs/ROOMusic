# 扫描器标签映射核查（2026-11-28，对照 MusicBrainz Picard 标签映射表 latest 版）

路径相对 `backend/internal/library/parser/`，除非另注。

## 读取通路

- Vorbis（FLAC/OGG/Opus）与 APEv2（APE/WV）都走 `setAudioTag`（`tags.go:54-118`），键一致。
- ID3v2 供 MP3、WAV `id3 `、AIFF `ID3 `、DSF、DFF 共用（`dsd.go:94`）；ID3v1 作后备。
- 其他原生块：WAV INFO（`wav.go:189-196`）、AIFF NAME/AUTH、DFF DITI/DIAR，只填标题与艺人。
- 进目录的扫描层：发行 title、album_artist、year、genre、label、catalog_number、barcode、edition、album_types、media_type、source_type、artwork（`migrations/0123_catalog_field_layers.sql:5-11`）；曲目 title、artist、碟曲号、lyrics、isrc（经 `track_identifiers`）、role_credits、works。

## A. 字段已有、键没读

| 字段 | 格式 | 未读的键 | 改动位置 |
|---|---|---|---|
| remixer 署名 | ID3 | TPE4 | 帧过滤 `mp3.go:137`，`credits.go:16-30` |
| media_type | ID3 | TMED，TXXX:MEDIA/MEDIATYPE | `mp3.go:137,233-253`，TXXX 允许清单 `mp3.go:550-551` |
| media_type | MP4 | ----:MEDIA | `m4a.go:670-681` |
| edition | ID3 | TIT3，TXXX:SUBTITLE/EDITION/VERSION | `mp3.go:137,233,550` |
| edition | MP4 | ----:SUBTITLE/EDITION/VERSION | `m4a.go:675` |
| label | ID3 | TXXX:LABEL/PUBLISHER/ORGANIZATION | `mp3.go:550-551` |
| source_type | ID3、MP4 | TXXX:SOURCE、----:SOURCE | `mp3.go:550`、`m4a.go:675` |
| genre | MP4 | gnre（旧数字流派） | `m4a.go:614-629` |
| genre、year、track_number、media_type | WAV INFO | IGNR、ICRD、ITRK、IMED | `wav.go:189-196`；`mergeWAVInfo`（`wav.go:109-138`）只合并标题、专辑、署名 |
| 作曲、工程署名 | WAV INFO | IMUS、IENG | `wav.go:194`、`credits.go:16-30` |
| 日期月日 | ID3v2.3 | TDAT（与 TYER 合并） | `scan_tags.go:89-96` |
| 盗版标记 | 全部 | RELEASESTATUS、MusicBrainz Album Status、MUSICBRAINZ_ALBUMSTATUS=bootleg | `scan_tags.go:82-88` 只看类型键 |
| 艺人证据 | 全部 | ARTISTS（TXXX:Artists、----:ARTISTS） | `artist_evidence.go:11-22` |
| 介质标题 | 全部 | TSST、DISCSUBTITLE、----:DISCSUBTITLE | 已有 `ingest/organizer.go:76-77` `MediumTitles`（目前只取碟目录名） |

## B. 显示字段已有、扫描层没有来源

| 字段 | 标准键 | 说明 |
|---|---|---|
| country | MusicBrainz Album Release Country、RELEASECOUNTRY、ICNT | `catalog/fieldresolve/fields.go:100` |
| status | RELEASESTATUS 等 | `fields.go:101`（只存不显示） |
| language | TLAN、LANGUAGE、----:LANGUAGE、ILNG | `fields.go:103`（只存不显示） |
| script | TXXX:SCRIPT、SCRIPT、----:SCRIPT | `fields.go:104`（只存不显示） |
| release_date、first_release_date | TDRC/TDRL/DATE、TDOR/ORIGINALDATE | 已解析进每曲 `ScanTags.ReleaseDate/OriginalReleaseDate`，发行扫描投影（`0123:7-10`）没带上 |

## C. 没有对应字段（本任务不做，见 PRD）

grouping（GRP1/TIT1、GROUPING、©grp）、copyright（TCOP、COPYRIGHT、cprt、ICOP）、asin、movementtotal（`work_tags.go:41-43` 有意丢弃）。

## D. 先后规则不一致

1. 目录号后者覆盖（`tags.go:96-97`），厂牌、条码、版本说明先者为准（`tags.go:98-109`）；ID3 TPUB 直接覆盖（`mp3.go:251-252`）。
2. 发行日期的键序把 TDOR 放第一（`scan_tags.go:209`），ID3 原始日期压过 TDRC；年份却优先 TDRC/DATE（`mp3.go:242`、`tags.go:94`），年份与发行日期可能不一致。
3. 原始日期、录音日期循环没有 `break`（`scan_tags.go:227-231`），最后一个键生效。
4. M4A `trkn`/`disk` 总数为 0 也写成 TRACKCOUNT/MEDIACOUNT（`m4a.go:550-555`），压过 `----:TRACKTOTAL/DISCTOTAL`（`scan_tags.go:147-149`）。
5. MEDIA 同时当碟号键（`scan_tags.go:90,197`）和介质类型（`tags.go:114`）。
6. TXXX:ISRC、----:ISRC 只进 `Identifiers`（`mp3.go:542-546`、`m4a.go:637-640`），TSRC 与 Vorbis ISRC 还写 `o.ISRC`；目录不受影响，文件浏览（`library/browse_file.go:144`）因格式而异。
7. MP4 ©pub 与 ----:LABEL 按原子出现顺序先者为准（与 FLAC 一致，但依赖顺序）。
8. 歌词来源优先级各格式不同（可接受）。

## 已完整覆盖

标题、专辑、艺人、专辑艺人、合辑、碟曲号与总数（除 D4）、流派（除 WAV、gnre）、日期年份（除 WAV、TDAT）、原始日期、ISRC、厂牌（M4A 已修）、目录号、条码、发行类型、歌词、署名（除 TPE4、WAV）、作品与乐章、MusicBrainz 各类编号与 AcoustID。
