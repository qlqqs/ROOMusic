# 执行计划：新样本匹配误判三类修复

- 一个 Orca 工作目录，基线为本地 main 最新提交（`0c237112` 之后，含另一会话的前端合并），用 `--base-branch main` 并核对基线。
- 实现代理 gpt-6.2-astra（high），依次完成 R3、R2、R1；测试代理 gpt-6.2-sol（high）。
- 前端无改动。

## 顺序

1. R3：`MediaFamily` 与 `match_media.go` 的 SACD 修饰词；`FillVerifyVersion` 3 → 4。
2. R2：`catalogExact`；`compareAlbumEditions` 的多精确版收窄；`summaryGroup`、`checkModelEditions`、`edition_review` 同步。
3. R1：逐首证实判断、标题与艺人关联判断、`classifyDifferences` 接入、点名拒绝说明与独立复核同步。
4. `MatchRuleVersion` 119 → 120；规范 `curation-contracts.md`（第 77 行例外、识别选版、介质归一）按实现改写。

## 允许修改

- `backend/internal/curation/program/`
- `backend/internal/curation/`（只限 `correction_reverify.go` 的版本号）
- `backend/internal/catalog/metadata/`
- `.trellis/spec/backend/`

## 验证（范围上限）

- 单元测试：
  ```sh
  cd backend && mise exec -- go test ./internal/curation/program/... ./internal/catalog/metadata ./internal/curation -count=1
  ```
- 依赖门禁 `TestPackageDependencyDirections` 与 `go build ./...`。
- 定向集成：用 `ROOMUSIC_TEST_RUN` 收窄到换版复核、重新核对版本升级和新增用例。
- 合入 main 后在 main 上重录接口样本，只跑 `TestPostgreSQLAPIResponseSamples`（规则 120）。

## 回滚

- 单独提交，没有迁移。需要回滚部署时用镜像 `local-97a44117`。

## 进度（2026-11-29）

- 实现与测试已提交 `8794084f`，快进合入 main。审阅中：R3 扩大为介质按词识别并由识别与核对器共用；前端补 DVD、Blu-ray、Cassette 显示名（主代理）；Liszt 标题前缀改为按外部署名全名或姓去掉；点名组级回退的宽松规则属既有契约，不改。
- 测试报告存档于 `temp/archive/2026-11-29/match-misjudge-classes/`。
- 接口样本已在 main 重录到规则 120。
- 待办：部署（需授权）后核对 AC5。
