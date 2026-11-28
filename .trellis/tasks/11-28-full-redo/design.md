# 设计：全库重做

完整技术设计见 `research/redo-design-final.md`（规划代理第二轮，含文件行号）；`research/redo-design.md` 是第一轮调研。本文记录采用的方案、用户对设计中产品问题的决定，以及与调研稿不同的地方。以本文为准。

## 基线与迁移

- 依赖 `task/integration-1128`（迁移 0126–0129，改动 `correction_write.go`、`verification.go`、`model_judge.go`、`work_states.go`、`artist_revert.go` 等同一批文件）先合入 main，本任务从合入后的 main 建分支。
- 本任务迁移编号为 0132（`0132_curation_redo.sql`/`.down.sql`）：0130 由专辑页三块任务占用，0131 由 task/correction-owner 占用（用户 2026-11-28 批准调换）。

## 组成

| 部分 | 方案（调研稿章节） |
|---|---|
| 全部重新修正 | 范围保持 `done`，加 `redo_requested_at` 标记；认领时取标记行，排在 waiting 之后；成功清标记，失败三次清标记并记 `last_error`（§1） |
| 「保持不改」分开存 | 新结论 `kept`，只向前；`kept` 与 `undetermined` 同样视为已结束（§2.1） |
| 方式一 | 搁置与 `undetermined`，每个问题取最新一条；放回时在 evidence 记下原结论以便取消（§2.2） |
| 方式二 | `undetermined`/`kept`/搁置照方式一；`different` 原地重开并豁免否定对；`model_verified` 和模型做的 `release_auto_merge` 走影子重判（新 kind `rejudge`）；结论变了走强制撤销后执行新结论（§2.3） |
| 项与操作的关联 | `curation_pending_items.decision_operation_id`，此后写入，历史按 (会话, 目标, 类型) 唯一匹配回填，匹配不上的计为无法追溯并跳过（§2.3） |
| 强制撤销 | 上下文标记 `operations.WithForcedRevert`，只由影子重判调用，HTTP 不可达；各撤销执行器按 §2.4 表选择加入（§2.4） |
| 全部重新查询 | `curation_work_states.redo_requested_at`，排名 5（新工作之后）；`full_requery` 跳过已有对应的捷径从头匹配，再与旧结果比较（§3） |
| 全库重扫 | `curation_redo_runs` 阶段机：scan → corrections → query → judgement；`RedoRunner` 轮询推进，可取消（§4） |
| 接口 | preview、corrections/redo、requery、judgements/redo、redo-runs、redo-runs/{id}/cancel，progress 增加字段（§5） |

## 用户对设计中产品问题的决定（2026-11-28）

| 问题 | 决定 | 对调研稿的影响 |
|---|---|---|
| Q1 重查出别的发行组 | 保留旧匹配，记一条 `requery_disagrees` 冲突 | 同调研稿推荐 |
| Q2 模型建的艺人对应之后已被人工换掉，新结论要求撤销 | **人工新建的那条也删** | 与调研稿推荐相反：外部对应和艺人对应撤销在强制模式下，若当前对应是后来的人工写入，也一并删除（记入该项结果，写明删了哪条）。名字改错字仍按 superseded 处理：人工值在人工层，不受模型层撤销影响 |
| Q3 强制撤销专辑并入时，并入后加的收藏和评分 | 保留 | `RestoreMergedAlbumState` 改为增量恢复 |
| Q4 全库重扫期间各行单独的全部重做 | 停用并提示正在全库重扫 | 接口返回 `409 redo_running`，界面停用 |
| Q5 现有「重新查询」按钮的优先级 | 不变（单独使用时仍最高）；全库重扫里排在新工作之后 | 主代理按「不改现有入口」定，见 PRD「不做」 |

## 强制撤销各类结果

| 结果 | 强制时 |
|---|---|
| 模型改的错字（自动值） | 不需要强制；值已被别的操作改写的计 superseded，仍写抑制，避免程序再次提出 |
| 艺人对应、外部对应 | 当前仍是模型那条：撤销；已被人工换掉：连人工那条也删（Q2） |
| 艺人合并 | 跳过修订号检查，按 `before` 恢复被并入艺人的重定向与覆盖，存活艺人后来的改名和对应保留；被并入艺人已不存在、重定向被后续操作改过、或后来拆分涉及它时失败，按项记原因 |
| 专辑并入 | 只越过「之后有分组调整」这一道；之后对任一方有认领或再次并入、来源已有自己的媒体、来源修订号变了时失败，按项记原因；收藏评分按 Q3 保留 |

## 规范与 ADR

- 新建 `.trellis/spec/backend/curation-redo-contracts.md`（`curation-contracts.md` 已超长，只加指针），在 `backend/index.md` 登记。
- 更新 `release-merge-contracts.md`、`governance-contracts.md`（强制撤销）、`scan-coordination-contracts.md`（全库重扫启动扫描）、前端 `interface-layout-guidelines.md`（全库处理表行序与重做按钮）。
- 新 ADR 0011：强制撤销与重查已确定匹配是对「人工改过的不动」规则的有意例外，只由用户在全部重判方式二、全部重新查询、全库重扫「已定的也重来」中显式触发。

## 风险

- 历史影子重判的依据比当初少，可能仅因此翻转结论。
- 强制撤销会覆盖之后的人工结构修改和人工对应，失败按项报告。
- 全部重新查询受 MusicBrainz 每秒 1 次限速，几千张要数小时到数天；全链路受每日 token 上限约束。
