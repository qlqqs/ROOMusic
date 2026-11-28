# 执行计划

## 分工（Orca 编排，Codex 子代理）

| 线 | 工作目录 / 分支 | 实现 | 测试 |
|---|---|---|---|
| A 整理：R1、R2、R4b、规则 114 | `fixes-cur` / `task/fixes-cur` | gpt-6.2-sol high | gpt-6.2-sol high |
| B 扫描：R3、R4a、GroupingVersion 11 | `fixes-scan` / `task/fixes-scan` | gpt-6.2-astra high | gpt-6.2-sol high |

- 实现代理不写新测试，只修被改动影响的旧用例的期望值；测试代理写新用例。
- 两条线不改同一文件。合同文档：A 只改 `curation-contracts.md`，B 只改 `library-scan-*.md`。
- 前端：如果 `incomplete_file` 需要文案，由主代理在 main 上补。

## 步骤

1. 建两个工作目录（`orca worktree create … --base-branch main --setup skip`）、Run 和 4 个任务，测试任务依赖各自的实现任务。
2. **A 实现：**
   - `barcodeKey` 去掉全部前导 0；
   - 专辑 ISRC 路径中 `isrc_spread` 可转名字查询；
   - 归组核对放宽推断来源；
   - `MatchRuleVersion=114`；
   - 合同第 63、185 行附近同步。
   - 验证：`go test ./internal/curation/...`（不连库的单测）。
3. **A 测试：** 写 A1、A5 的单测，加 R2 的单测：`isrc_spread` 加名字查询命中时采用新结论，没有候选时保留 `isrc_spread` 冲突。
   - 视需要加一个规则 114 的定向集成用例，仿照 `release_rule_113_integration_test.go`。
   - 用 `ROOMUSIC_TEST_RUN` 收窄运行。
4. **B 实现：**
   - 开头为空的文件判为不完整，暂缓整个目录，不缓存为 unknown；
   - 新增诊断类型 `incomplete_file`；
   - 文件名紧凑写法判定；
   - `GroupingVersion=11`；
   - 合同同步。
   - 验证：`go test ./internal/library/... ./internal/catalog/ingest/...`（单测）。
5. **B 测试：** 写 A3、A4。A3 用合成文件：一个开头为空、大小正常的 m4a 或 flac，加一个正常文件；补齐后能收入。
   - 定向扫描集成用例按名字收窄。
6. **主代理审阅两条线：** 看有无越界改动，再看 diff 与合同是否一致。
   - 合入 main 前跑依赖门禁 `TestPackageDependencyDirections`。
   - 子代理跑过的用例不复跑；合并没有冲突就不复跑。
7. **部署与验收（生产，已授权）：**
   - 部署前确认本机镜像的 AcoustID 应用密钥；备份数据库；记录前后快照。
   - A2：两张 Travis 认到 `42045cc8…`、`948025d1…`，`barcode_mismatch` 消失，错连为 0。
   - 升级补扫后，A6 的《Load》碟号全部为 1。
   - 《L.A. Times》：下载如果仍未完成，目录应处于暂缓、诊断为 `incomplete_file`；已完成则正常入库。
   - 《Good Feeling》等 4 张 `isrc_spread`：记录名字查询后的结论。
8. **R4c：** 《Load》仍是 `query_error` 时，在生产上只读复现失败的请求，查明原因。
   - 小修就派一个修复代理；
   - 超出小修，回来问用户。
9. 写验收记录，更新 ADR 0010 第 8 节（如有必要）、合同，提交、归档。

## 测试边界

- 不跑整套或整包集成，只跑改动包的单测、依赖门禁和新写的定向集成用例。
- 本机不一次跑全部包的集成测试。

## 回滚点

- 每条线单独合入，出问题可以单独回退。
- 生产回退到上一个镜像 `local-79917c5f`，备份在部署时记录。
