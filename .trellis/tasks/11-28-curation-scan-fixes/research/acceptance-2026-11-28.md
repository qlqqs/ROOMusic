# 整理与扫描小修真机验收（2026-11-28）

## 部署

| 轮次 | 版本 | 部署前备份 |
|---|---|---|
| 第一轮：规则 114、GroupingVersion 11、前端 | 0.8.3-140-g57259093（local-57259093） | `/opt/roomusic/backups/pre-local-57259093-*.dump`，136 张表 |
| 返工：规则 115 | 0.8.3-142-g890b26ff（local-890b26ff） | `/opt/roomusic/backups/pre-local-890b26ff-20261128-044041.dump`，136 张表 |

- 两轮都没有迁移。
- 第一轮上线后，升级补扫约 9 秒跑完；每轮规则升级后，全部 55 个发行约 2 分钟内重查完。

## 结果

- **A2 条码：**
  - 《Everything at Once》认到数字版 `42045cc8`，《Live at Glastonbury ‘99》认到数字版 `948025d1`，原来都只认到组；
  - 《12 Memories》《复黑王: 甜蜜蜜》不再带 `barcode_mismatch` 标记；
  - 其余匹配不变，错连为 0。
- **A6 《Load》：**
  - 14 首都在碟 1；
  - 原来是 `query_error`，现在靠声纹认到组（`e389b7df`），版本存疑；
  - 查询出错没有再出现，所以按 R4c 不再深查。原因推测与碟号错乱后的结构有关，没有核实。
- **A3 未下完的文件：**
  - 部署时《L.A. Times》已经下完，16 首正常入库并已匹配；
  - 真机这次没有样本，靠定向集成用例 `TestPostgreSQLScanIncompleteAudioDefersDirectoriesUntilComplete` 覆盖。
- **A2b ISRC 分散转名字查询：**
  - 规则 114 发现两处不符合决定，规则 115 返工后结果如下：
    - VU《White Light/White Heat (Deluxe Edition)》、《复黑王: 难忘的一天》：114 下名字查询有候选但都比对不过，降成了未匹配；115 下恢复为 `isrc_spread` 冲突，候选 21 条、38 条都在；
    - 《Good Feeling》：名字查询给出明确冲突 `different_release_groups`，采用新结论；
    - 《复黑王: 水上人》：114 下按名字认到 1981 年马来西亚黑胶 `5ed9ca8c`，属于错版本。本地是带 Universal 条码的 2010 年重制版，外部库未收录。115 起这类结果只认到组；但这一张已经是确切版本的匹配，不在升级重查范围内，现在仍是旧结论，见"遗留"。
- **前端：**
  - 诊断类型 `incomplete_file` 显示为“文件没下载完”；
  - 版本说明已写在专辑名里时，发行信息不再重复列；
  - 这两处都只有前端用例覆盖，生产界面这次没有打开看。

## 测试

- **子代理跑过：**
  - 改动包单测：`internal/curation/...`、`internal/library/...`、`internal/catalog/ingest/...`；
  - 定向数据库用例：`TestPostgreSQLProgramRule114BarcodeUpgrade`、`TestPostgreSQLProgramRule113MediaFamilyUpgrade`（规则 115 下重跑过）、`TestPostgreSQLScanIncompleteAudioDefersDirectoriesUntilComplete`。
- **主代理合入时跑了：**
  - 依赖方向门禁和 `go build ./...`；
  - 改过期望但子代理没连库跑的 3 个数据库用例，按名字跑：`TestPostgreSQLProgramRule113MediaFamilyUpgrade`、`TestPostgreSQLScanGroupingVersionTenToEleven`、`TestPostgreSQLScanReadFormatCache`；
  - 前端：`format.test.ts`、`album-detail.test.tsx`、`diagnostic-kinds.test.ts`、typecheck、lint。
- 没有跑整套或整包集成。

## 遗留

- 《复黑王: 水上人》仍然连到 1981 年黑胶这个错版本，需要撤销这条匹配后重查。手动重查入口只接受认到组或版本存疑的匹配。
