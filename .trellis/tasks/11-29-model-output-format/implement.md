# 执行计划：模型修正输出格式保证

- 依赖：`11-29-match-misjudge-classes` 合入 main 之后，从本地 main 建 Orca 工作目录（`--base-branch main` 并核对基线）。
- 实现代理 gpt-6.2-astra（high）；测试代理 gpt-6.2-sol（high）。前端两处文案由主代理做。

## 顺序

1. R5、R6：核对器的 `split_mismatch` 与多值标签拆分（纯 `curation` 包）。
2. R1：provider 的严格模式字段与降级；Schema 生成；`FillTrialText` 多轮变体与收工具参数。
3. R2：提示词拆成内容规则与文本格式说明。
4. R3：`CorrectionText` 内的修复轮、预算与用量合计、修复标记。
5. R4：修后仍错且能解出值的写入并标待核实（`curation_correction_values.unverified`、关注项 `model_unverified`、识别证据跳过）；删除格式错误按相同处理与整范围格式重做；迁移 0137；重新核对时对未修复的格式错误范围请求重做；`FillVerifyVersion` 5。
6. 规范：`curation-contracts.md` 5.4、5.5 节，`steward` 相关 provider 规范如有涉及一并改。

## 允许修改

- `backend/internal/curation/`（含 `model/`）
- `backend/internal/app/`（只限 `fill_trial*.go`、`curation_model*.go`）
- `backend/internal/steward/provider/`、`backend/internal/steward/httpapi/background.go`
- `backend/migrations/`（只能新增 0137）
- `backend/internal/catalog/curation_evidence.go`（识别证据跳过待核实值）
- `backend/internal/steward/apitools/preview.go`、`backend/internal/steward/skills/admin-queues.md`（待核实类别）
- `backend/internal/apicontract/catalog.go`、`backend/internal/catalog/governance/`（关注项读取、筛选、核实）、`backend/internal/catalog/stewardtools/tools.go`、`backend/internal/catalog/fieldresolve/`、`backend/internal/catalog/internal/fieldlayers/`（只限模型层未归类原文的显示；2026-11-29 实现代理上报后授权）
- `.trellis/spec/backend/`

## 验证（范围上限）

- 单元测试：
  ```sh
  cd backend && mise exec -- go test ./internal/curation/... ./internal/steward/provider ./internal/steward/httpapi -count=1
  ```
- `app` 包只跑相关用例：`go test ./internal/app -run 'FillTrial|^TestPackageDependencyDirections$' -count=1`。
- `go build ./...`。
- 定向集成：用 `ROOMUSIC_TEST_RUN` 收窄到格式重试、重新核对、角色署名、0137 往返、新增的修复轮用例。
- 合入后在 main 上按需重录接口样本（迁移 137）。

## 回滚

- 单独提交；0137 带 down。部署回滚用上一版镜像。

## 与另一会话的分工（2026-11-29）

- 另一会话负责：识别名字校验精简（含 Liszt）、点名选定对应不核对（`curation/program`，规则 121 起）、四个列表补齐（迁移 0138 起）。
- `album_type_unknown` 与介质认不出归本任务（走 `model_unverified`）；`album_artist_track_roster` 归对方，只在关注项投影里读。
- 本任务 0137 合入 main 后通知对方；对方的 0138 基于 0137 的 `catalog_refresh_attention` 定义重建，governance、管家列表在本任务合入后再改。
