# 实施计划

## 分工

| 工作 | 执行者 | 工作目录与分支 |
|---|---|---|
| 后端实现（design 1–5） | Codex gpt-6.3-astra high | `feat/description-model-auto`，基线 main |
| 后端测试 | 另一个 Codex（gpt-6.2-sol high） | 实现完成后在同一工作目录 |
| 前端、提示词、合同与 README | 主代理 | 前端在 `feat/description-model-auto-fe`，最后合到后端分支 |

## 后端实现顺序

1. 改 0190 的 up 和 down；认人队列恢复 `gen++`。
2. 待定项分类与调度：`modelKindSQL`、`modelQueueFromSQL`、`pending_items.go` 排序、`taskKind`、`NextModelKind`、`allows`、actor、`checkClaimedTarget`。
3. 自动登记：程序队列 done 时登记，再补登存量。
4. 删除额度和队列表相关代码，拆开 `Web()` 的两个含义，首条消息去掉 `remaining`。
5. 删除接口和管家工具；后台队列行改为 `modelQueue`。
6. 编译：`go build ./...`；`go vet` 只跑改动的包。

## 后端测试（测试代理）

- **改写 `app/description_model_integration_test.go`：**
  - 自动登记；
  - 模型修正关闭或暂停时不领取，重新开启后领取；
  - 写入和引用核对；
  - 撤销后屏蔽；
  - 没有单独的上限；
  - 每日预算耗尽时等待。
- **删除** 手动队列的用例和 `api-samples/description-model/`。
- **重录** `api-samples/background/queues-*.json` 的 `description_model` 行。
- **认人队列：** 跑现有用例，确认没受影响。
- **验证命令**（按 `ROOMUSIC_TEST_RUN` 收窄）：
  - 改动包的单测；
  - 依赖门禁；
  - 定向集成：description_model、artist_web、background_queues、api samples、迁移往返。

## 前端（主代理）

- 按 design 第 6 节删除。
- 跑 `typecheck`；跑改动文件的 vitest 和 `api-contract.test.ts`。
- 给 qlqq 看后台队列表和模型整理设置的截图。

## 合入前

- 依赖门禁加改动包整包单测（memory：合入前跑依赖门禁）。
- 推分支跑 CI。
- 合入 main 并推送，等 qlqq 确认后再做。
