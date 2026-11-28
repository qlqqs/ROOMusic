# 执行计划

| 步 | 内容 | 执行 | 测试 |
|---|---|---|---|
| B1 | 后端：整组采用、写法同值过滤、对应摘要 | Codex sol | Codex sol（单测与定向集成） |
| B2 | 后端：修改记录分组接口、按专辑撤销一批 | Codex sol | Codex sol |
| F1 | 前端：取值来历筛选与差异组件、出处浮层 | 主代理 | 子代理 vitest |
| F2 | 前端：外部识别、修改记录账簿、整组采用与整批撤销 | 主代理（等 B1、B2 的 DTO） | 子代理 vitest |
| D | 规范更新、接口样本（正常、过期、空） | 主代理 | — |

- B1、B2 并行；F1 不依赖后端，可先做。
- 验证：
  - 后端：改动包单测；`sg docker -c "ROOMUSIC_TEST_RUN='TestPostgreSQL(AdoptNames|OperationGroups|RevertBatchRelease)' mise exec -- ./scripts/test-integration.sh"`。
  - 前端：`npx vitest run src/features/catalog src/features/curation/components/release-match-results* src/features/governance/components/release-history*`，`npm run typecheck`，`npm run lint`。
  - 合入前：依赖门禁、`go build ./...`。
- 验收：在本机真实目录上看这张专辑（生产只读查看），对照交互稿。
- 与 full-redo 任务无文件冲突；与 integration-1128 可能在 `external_link_revert.go`、curation handlers 上相邻，从合入后的 main 开分支。
