# 识别：编号合并与误判

## 目标

MusicBrainz 数据的正常变化（条目合并、录音换号、带空介质的版本）和本地的坏标签，不再让一张专辑停在“稍后再试”“查询出错”或冲突，更不能挡住别的专辑。

编号对应 `temp/curation-review-20261228/report.md`（在主仓库目录下，不入 Git）。证据和逐条建议见同目录 `reports/id.md`、`reports/main.md`。路径省略 `backend/internal/`，`program/` 指 `curation/program/`。

## 要求

| 编号 | 级别 | 要做到 | 主要位置 |
| --- | --- | --- | --- |
| R1（报告 1） | 高 | 文件、对应或人工填写的 MusicBrainz 编号已被合并时，照常取到资料并完成识别。发行、发行组、录音、艺人四类都适用，命中本地缓存的旧响应也适用 | `sources/musicbrainz/client.go:31`、`sources/request.go:667`、散在各处的编号比较（见 design） |
| R3（报告 3） | 高 | 候选版本带曲数为 0 的介质时，该版本和同组其他版本都能正常核对 | `sources/musicbrainz/client.go:166`、`disc.go:86` |
| R11（报告 11） | 中 | 抽样的某首解不了码，只有那首不参与声纹，其余照常；读文件超时等临时失败最多拖两次，第三次不带声纹继续往下查 | `playback/fingerprints.go:82`、`catalog/track_fingerprint.go:36`、`program/pass.go:736` |
| R14（报告 14） | 中 | 发行编号一致，且结构、时长、文字都吻合时，文件里的发行组、艺人、光盘、录音、曲目编号不同只记为差异，照常匹配 | `program/match_album.go:143-159,330-338`、`program/match_differences.go` |
| R15（报告 15） | 中 | 人工或管家选定的对应，文件变化后保持不变，不再回到冲突 | `program/release_route.go:150-160` |
| R15b（报告 13 的衔接） | 中 | 程序自己写的对应，文件变化后装不下现有曲目时，自动重新识别，有确定结果就换过去；没有才进冲突 | 同上 |
| R16（报告 16） | 中 | 条码标签写着 None、N/A、无、- 时当作没有条码 | `catalog/curation_evidence.go:438,466` |
| R17（报告 17） | 中 | 目录号、厂牌写着 none、[none]、n/a、[no label] 时当作没有 | 同上；`program/enrich.go:82`、`sources/musicbrainz/fields.go:33`、`curation/match_release_summary.go:101` |
| R28（报告 28） | 低 | 版本上百的专辑，按本地年份收窄后没有结果时，仍按发行组继续查 | `program/match_search.go` 的 `queryAlbumPages`、`textSearch` |
| R29（报告 29） | 低 | 标题或艺人只由符号组成（`!!!`、`★`）时，写法完全相同算相同 | `program/match.go:131-150` |
| R31（报告 31） | 低 | 名字只有符号的艺人（`!!!`、`†††`），合并核对答“不同”能记下来，不再重问 | `curation/verification.go:50`、`curation/name_difference.go:73`、`curation/artist_negative_pairs.go:66-69` |
| R30（报告 30） | 低 | 艺人名本身是格式词（APE、Web）时，放宽查询仍带着艺人名 | `program/match_search.go` 的 `textSearch` |

## 不做

- 不改写已有对应里的旧编号，不加编号别名表，不加迁移。
- 不放宽按名字找到的部分匹配（`match_partial.go`）对录音编号的要求。
- 不改 `textnorm.Loose` 本身，它还用于搜索和归并。

## 验收

- [x] 发行、发行组、录音、艺人各有一个旧编号返回 301 的用例，识别、换版复核、补字段、名字核对、人工填写编号都能走完，MusicBrainz 不被暂停。
- [x] 本地缓存或快照里存着旧编号请求、新编号正文时，离线和在线结果一致。
- [x] 4 张专辑里一张是旧编号时，一轮全部处理完（`TestPostgreSQLReviewMergedTagRedirect` 改成回归用例）。
- [x] 候选带空介质的专辑正常匹配；曲目表真的缺失（声明有曲目却没给）的响应仍按坏响应处理。
- [x] 一首解不了码的专辑按其余曲目的声纹或名字匹配，不出现 `query_error`；声纹连续三次临时失败后走名字查询。
- [x] 发行编号一致、录音编号全旧的专辑匹配成功，差异里能看到编号差异；录音编号指向同一发行另一首的仍是冲突。
- [x] 人工选定的对应，改文件后状态保持已匹配，对应不变，且不再反复进队列。
- [x] 程序对应的 11 首版本，补进第 12 首后自动换到 12 首版本，不进冲突列表。
- [x] R16、R17、R28–R30 各有单元用例。
- [x] 识别规则版本升到 122，未匹配、冲突、查询出错的专辑重新排队一次。
- [x] 合同同步：`sources-contracts.md`、`sources-adapters-contracts.md`、`curation-identification-contracts.md`、`curation-match-results-contracts.md`、`curation-contracts.md` 第 4.1 节。
- [x] `!!!` 与 `†††` 答“不同”后不再出现在待核对里；标题 `★` 对 `★` 算相同，对 `☆` 不算。
