# 执行计划：部署验收后续修复

- 一个 Orca 工作目录，基线为本地 main 最新提交（`ed1e8218` 之后）。
- R1、R2、R3 互不依赖，由同一个实现代理（gpt-6.2-astra，high）依次完成，再交给一个测试代理（gpt-6.2-sol，high）。
- 前端无改动。

## 顺序

1. R3：放宽 organizer 的逐碟 MCN 条件；`GroupingVersion` 改为 13。
2. R2：`match_album.go` 加 ISRC 软差异；在 `groupOnly` 的例外列表里加 `isrc_mismatch`；核对点名入口的拒绝说明；`MatchRuleVersion` 改为 119。
3. R1：
   - 判定格式错误；
   - 迁移 0136 加 `format_retried` 列；
   - `storeCheckedCorrection` 发现格式错误时请求重做；
   - 来源摘要变化时重置标记；
   - `FillVerifyVersion` 改为 3。
4. 规范：改写 `curation-contracts.md`、`library-scan-grouping.md`、`library-scan-incremental.md`（版本记录）。

## 允许修改

- `backend/internal/curation/`
- `backend/internal/curation/program/`
- `backend/internal/catalog/ingest/`
- `backend/migrations/`（只能新增 0136）
- `.trellis/spec/backend/`

## 验证（范围上限）

- 单元测试：
  ```sh
  cd backend && mise exec -- go test ./internal/curation ./internal/curation/program/... ./internal/catalog/ingest -count=1
  ```
- 依赖门禁与 `go build ./...`。
- 定向集成：用 `ROOMUSIC_TEST_RUN` 收窄到新增用例、重做与重新核对用例、迁移往返、归组版本升级用例。
- 合入 main 后，在 main 上重录接口样本，只跑 `TestPostgreSQLAPIResponseSamples`。

## 回滚

- 单独提交；0136 带 down。
- 需要回滚部署时，用升级前的自动备份和镜像 `local-ed1e8218`。

## 进度（2026-11-29）

- 实现与测试已提交 `0b86b66c`，快进合入 main。审阅中撤掉了点名入口新增的直接拒绝分支（未证实的 ISRC 不符仍退到组级核对）；R3 按真实文件更正为“整碟无编号跳过”。
- 测试报告：工作目录 `temp/post-deploy-followups-test-report.md`，AC1–AC4 通过，未发现实现缺陷。
- 接口样本已在 main 重录到规则 119、迁移 136。
- 待办：部署（需授权）后核对 AC5。
