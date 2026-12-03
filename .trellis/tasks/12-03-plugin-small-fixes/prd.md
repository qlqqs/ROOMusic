# 插件系统小修

父任务：[整理链接入插件音乐源](../12-03-plugin-source-curation/prd.md)（R10、D8）。设计见父任务 [design.md](../12-03-plugin-source-curation/design.md) 第 6 节。无前置依赖。

## 目标

修掉插件系统里三处与接入无关的问题：编号长度口径不一致、前后端对清单上限不一致、一个坏的插件记录拖累全部插件。不改 ABI 的形状。

## 需求

- **S1 编号长度按字符（D8）**：插件返回的编号（条目、专辑、艺人、录音等）上限统一为 128 个字符，与数据库 `length()` 一致。
  - 需要改的检查：
    - `backend/internal/plugins/track_candidate.go:10` 的 `externalID`，现按字节；
    - `backend/internal/plugins/source.go` 中 `LyricsFor` 与 `credit()` 用的 `label(…, 128)`，现按字节。
  - `track_search.go:131` 的 `id()` 已经按字符计，改后与它一致。
  - `docs/plugins.md` 与 `.trellis/spec/backend/plugin-contracts.md` 中的“128 字节”改为“128 个字符”。
- **S2 前端清单解码与后端一致**：
  - `frontend/src/features/curation/api/plugins.ts:15-16` 去掉上游 16 个、密钥 8 把的上限；后端只限清单整体 64 KiB。
  - 其他长度上限与后端核对一致。
- **S3 单个插件记录损坏不拖累其他插件**：
  - 现状：`plugins.Open` 读到一条解析失败的记录时整体失败，`app.go:404` 只记日志，于是所有插件都不可用。
  - 改为：把这一个插件标为停用、原因 `invalid_manifest`，其余照常加载；后续调用这个插件时按停用处理。
  - 管理接口和前端解码接受新原因，界面提示“清单无效，请重新上传”。
  - 停用原因若有数据库约束，加迁移，号取 main 当前值加一。

## 验收

1. 插件返回 100 个汉字的专辑编号和条目编号，宿主接受；129 个字符时整条按无效处理。
2. 声明了 17 个上游、9 把密钥的插件：后端能装上，插件列表正常显示。
3. 数据库里一条插件记录的清单被改坏后重启：
   - 这个插件显示“清单无效”；
   - 另一个插件照常可调用；
   - 重新上传有效的包后恢复。
4. 文档两处的长度说明改为字符。

## 不做

- 不改 ABI 字段与能力；接入相关的改动在其他子任务。

## 验证

```bash
(cd backend && mise exec -- go test ./internal/plugins/...)
ROOMUSIC_TEST_RUN='<S3 的定向用例名>' ./scripts/test-integration.sh
(cd frontend && mise exec -- npx vitest run src/features/curation/api/plugins.test.ts src/test/api-contract.test.ts)
(cd backend && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1)
```

新增停用原因时，按 S3 的状态录插件列表样本。

## 规划裁决

- 路线：人工选择；沿用父任务 `12-03-plugin-source-curation` 的裁决（用户 2026-12-03 批准按计划开工）。
