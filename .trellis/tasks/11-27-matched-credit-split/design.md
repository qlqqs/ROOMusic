# 设计：真机试用整理问题修复

需求编号见 `prd.md`。七条按改动位置分成四条互不重叠的线，可以并行实现。

## A 线：扫描（R2、R4、R6）

范围：`backend/internal/catalog/ingest/`、`backend/internal/library/parser/`（歌词署名解析所在处）、`backend/internal/catalog/metadata/`（只在需要共用分隔符或占位识别时）。

- **R2**：`applyFolderBracketField` 与 `parseFolderExtraFields`（`folder_metadata.go`）先判断音频格式词，再判断目录号；或在 `folderCatalogPattern` 命中前排除格式词。格式词集合与 `folderFormat` 共用一个来源，补上带数字的 DSD 写法。
- **R4**：决策点在 `applyCompilation`（`compilation.go:22`）及 `appendFolderDecisionObservation`（`organizer.go`）之间。条件：没有真实专辑艺人标签；全部曲目的曲目艺人原始标签值完全一致（按 `firstTrackArtistCredit` 取值）；文件夹艺人与该值按全部艺人分隔符切开后的名字序列规范化相同。另一种匹配：把标签中文件名非法字符（`/ \ : * ? " < > |`）分别按替换为空格、替换为下划线、删除三种方式处理，任一结果与文件夹艺人规范化相同也算满足。满足时专辑艺人取曲目标签，来源为 `artist_distribution` 一类的标签来源（实现时选现有的来源取值，让后续拆名和本地辅助能沿着曲目标签证据走），不新增来源取值，除非现有取值无法表达。切分只用于比较，不改变扫描的拆名规则（`&` 仍不作为扫描分隔符）。
- **R6**：歌词署名解析处补占位丢弃与 `X：Y` 取成员。占位识别复用扫描已有的艺人占位判断，再补“无”“暂无”“N/A”“None”；不复制一份占位表。
- 版本：按 `.trellis/spec/backend/library-scan-*.md` 的版本权威，升级相应解析或归组版本，让已有发行重扫后生效；不写数据迁移。

## B 线：整理程序（R3、R5）

范围：`backend/internal/curation/program/`。

- **R3**：`fingerprintReleases`（`fingerprint.go`）现按 `len(e.Tracks) != r.TrackCount` 丢掉外部发行。改为：本地曲数少于外部曲数时保留为部分覆盖候选，交现有的部分覆盖判定（与名字搜索共用，记 `partial_subset`、认到发行组），不新增一套判定。`common` 为空且没有任何候选时，声纹步骤视为无结果，流程继续名字搜索；有候选但核对不过仍记冲突。`match_snapshot.go` 的离线重算条件随之检查。
- **R5**：`identifyArtists`（`artist_links.go`）生成提案前加判断：本地名字按艺人分隔符切出两段以上，且某段与外部署名名、主名或别名规范化相同，则跳过该位置的提案。
- 版本：升级外部匹配规则版本（R3）与艺人对应规则版本（R5），让已匹配和冲突的发行重新核对。按 ADR 0009 的版本规则选择具体版本常量。

## C 线：模型运行（R1）

范围：`backend/internal/curation/model_judge.go`（`JudgeGroup` 年份解码）、`backend/internal/app/curation_model.go`（提示词中写明年份格式）、`backend/internal/curation/model_failures.go`（暂停说明），以及断言旧暂停说明的已有测试。

- 年份类型：`Version.Year` 解码时接受数字或字符串，规范为同一内部表示，后续核对与写入不变。
- 暂停说明改为说明模型没有按要求的格式提交结果；前端样本若含旧文字同步更新。

## D 线：署名显示（R7）

范围：`backend/internal/catalog/`（`ArtistRef` 组装与发行、曲目摘要读取），必要时 `frontend/src/features/catalog/`。

- 后端组装 `artist_refs` / `album_artist_refs` 时，按该署名有效值的来源判断：来自标签、人工修正或自动层的，`name` 仍为原写法；来自文件夹名或文件名推断的，`name` 取有效艺人的 `display_name`。前端继续用 `name` 作链接文字，原则上不改；若发行卡片等处直接显示发行的艺人字符串而非 refs，按同一规则处理并在交付中列出。
- 来源判断沿用发行与曲目已有的字段来源信息（如 `release_field_decisions.selected_source`、`track_observations` 的 `source_kind`），不新增存储，除非读不到；读不到时停下报告。
- 接口契约（`artist-contracts.md` 第 70 行附近）同步说明 `name` 的新含义；前端契约样本同步。

## 兼容与回滚

- 每条都是局部规则修改，不改表结构。回滚即回退提交，版本回退后旧规则按原版本运行。
- 实例部署与重扫不在本任务内，需用户另行授权。
