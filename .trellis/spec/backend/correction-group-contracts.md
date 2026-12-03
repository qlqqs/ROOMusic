# 本地专辑归组

## 盘点入口

自动整理开启时，程序在启动和定期盘点时核对已有曲库，也在某个发行完成识别或整理后核对该专辑。核对读取本地数据库，已有收藏无需重跑模型或查询 MusicBrainz。

- `Writer.ReconcileLocalAlbumGroups(ctx)` 分页取跨入口的同名版本，每个名字单独提交。
- `Writer.RefreshReleaseLocalAlbumGroups(ctx, id)` 检查指定发行目前的专辑名及同名版本。模型完成事务在刷新显示字段后调用同一套规则。

## 核对条件

| 条件 | 程序行为 |
| --- | --- |
| 专辑名和艺人 | 读取当前显示的 `album_title`，按 Unicode NFKC 和大小写折叠找候选，再比完整规范名。专辑艺人缺失时用发行艺人。艺人按 `textnorm.Text` 比较，空值、未知名和群星占位名跳过。 |
| 插件补值 | 插件对应不是归组依据（ADR 0012 D1）。显示的专辑名、程序层由插件值推导的专辑名不进候选；专辑艺人或专辑类型的显示值来自插件时，改用其余有效层按层级与识别先后取到的值，扫描层缺专辑艺人时才回落到发行艺人。见 `TestPostgreSQLPluginIdentificationLocalGroupEvidence`。 |
| 扫描状态 | 扫描进行中先跳过。同名同艺人的可见版本及其入口中相关可见版本需要满足 `curation_stable_releases` 的确认条件。 |
| 曲表 | 较少的一版每首都须在另一版找到相同碟号、曲序的录音。重复曲位、已有曲名、艺人、时长或编号相互矛盾时保留各自入口。 |
| 录音证据 | 至少两段不同录音有相符的本地 ISRC 或 MusicBrainz 录音编号，或至少三首不同的曲名和署名都有可靠曲序、时长且相差最多两秒。重复录音的多个编号合计一段。 |
| 多个候选 | 同一批候选须能两两核实。不同的已知主类型、彼此矛盾的发行组编号、多个必须保留的目标入口都会阻止归组。 |
| 人工决定 | 保留人工归入、移出和对自动归组的撤销。已有多个版本、收藏、评分或指定默认版本的入口可作为目标，选择目标时优先保留已有入口。 |

## 写入与历史

通过核对后，在目录写锁内执行 `release_group_change` 更新发行的 `group_id`。归组记录的 `origin` 使用 `curation/program` 和来源 `local_tracks`。后态的 `local_album_evidence` 保存依据发行、同位曲目数和相符的不同录音编号数。重新整理、目录范围失效或撤回模型填的字段时，已建立的入口关系继续有效。手动撤销归组会恢复原入口，并阻止两个版本在后续盘点中又被归到一起。

迁移 0143 停用目录修正字段 `group`。旧修正和操作保留在历史中。升级和回退都保留现有归组及每个版本的完整标题、条码、曲目和外部对应。发行 v1 摘要使用 `album_title`，旧兼容字段 `group_title` 返回 null。显示名的生成规则见[目录摘要合同](./catalog-summary-contracts.md)。

## 验证

- `TestPostgreSQLLocalAlbumGroupsExistingLibrary` 使用同一艺人的 5 首版和 17 首版。五首分别在同碟同曲序找到相同录音，盘点后从同一入口可读到两份完整曲表。再次盘点只保留一笔归组操作。
- `TestPostgreSQLLocalAlbumGroupsBoundaries` 与 `TestPostgreSQLLocalAlbumGroupsExternalIdentity` 覆盖只有一首、录音编号冲突、主类型不符、已忽略某个外部版本和外部发行组冲突。
- `TestPostgreSQLLocalAlbumGroupsSurviveCorrectionRedo` 覆盖重新整理和撤回修正。`TestPostgreSQLLocalAlbumGroupsManualControl`、`ProtectedEntries` 和 `WaitForStableScan` 覆盖人工决定、入口上的用户数据及扫描确认。
- `TestPostgreSQLRetireCorrectionGroupMigration` 在 0142 → 0143 → 0142 → 0143 后核对同一归组和历史记录，并检查旧字段退出当前修正及待处理问题。
