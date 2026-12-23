# 整体安排

## 分支与工作目录

集成分支 `qlqqs/review-1222`，从 main 的 `eb178e7f` 开。各批的分支都从它开，做完合回来。

| 顺序 | 谁做 | 分支 | 内容 |
|---|---|---|---|
| 1 | 主代理 | `qlqqs/review-specs` | 拆规范（先合入，后面的规范改动落在新文件里） |
| 2 | 子代理甲 | `qlqqs/review-fixes-backend` | 缺陷批后端实现 |
| 2 | 子代理乙 | `qlqqs/review-dead-code` | 删旧代码后端 |
| 2 | 主代理 | `qlqqs/review-frontend` | 缺陷批前端，随后删旧代码前端 |
| 3 | 子代理丙 | `qlqqs/review-fixes-backend` | 缺陷批后端用例（甲审阅通过后） |
| 4 | 子代理丁 | `qlqqs/review-gates-backend` | 自动检查后端与 CI |
| 4 | 主代理 | `qlqqs/review-gates-frontend` | 自动检查前端 |
| 5 | 主代理 | `qlqqs/review-1222` | 规范更新、整体核对、推分支跑 CI |

第 2 步甲、乙与主代理并行，改动文件不重叠：甲只动 `devices`、`identity`、`zones` 的设置、`dsp/src`、`playback/render`、`cmd`；乙动 `curation`、`catalog`、`steward`、`personal`、`similar`、`zones/devices.go`。

## 整体核对

- 四个子任务的验收条目逐条核对。
- CI 用 `gh run view --json status,conclusion` 每 2–3 分钟看一次。
- 收尾：归档任务、写日志、更新记忆、删除分支与工作目录。
