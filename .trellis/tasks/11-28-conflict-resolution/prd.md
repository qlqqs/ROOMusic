# 外部匹配冲突与元数据问题的处理入口

## 目标

外部匹配冲突现在只能“选一个候选版本”。分不清版本的发行只能一直挂在冲突列表里，管家也只会说“保留冲突”。例如本地只有 1 首《Teeth》，候选里有两个同组单曲和三个原声带版本。

本任务加两种收尾方式：只认到发行组、确认不对应。管家和外部匹配页都能用，写入走确认卡，并且可撤销。

## 原则（用户 2026-11-28）

用户原话：“mb 里面不可能所有专辑都对上，事实上 mb 的优先级是比较低的，重要的是自身元数据和文件信息。”

- 对不上外部是正常结果，不是异常。
- 收尾方式要轻，不让外部冲突变成逐条处理的负担。

## 决定记录（用户 2026-11-28，选择框）

| 决定 | 内容 |
|---|---|
| 收尾方式 | 加“只认到发行组”和“确认不对应（忽略）”；不做“认到单曲录音”。 |
| 不对应后何时重新匹配 | 只在本地文件变化时。规则升级、定期重查都不碰它；手动重新核对与撤销随时可用。 |
| 元数据页字段行的操作 | 加“手动编辑”。未选“采用候选值”。“确认当前值”按现有功能保留（用户未勾选保留，按不删除处理并在规划摘要中注明）。 |
| 上线 | 本任务与已提交的参数取值修复（ef20f31f）、元数据页布局修复（c1853365）、M4A 厂牌读取修复（367ceacc）一起部署。 |

规划结论按人工选择路线定：本规划摘要须经用户明确批准后才 `task.py start`。

## 现状与依据

**冲突处理入口**
- 现有三个：
  - `select_match`（选候选版本）；
  - `adopt_musicbrainz_name`；
  - `recheck_release`。
- 定义见 `backend/internal/curation/httpapi/handlers.go:105-136`、`backend/internal/steward/apitools/endpoints.go:41-52`。

**选版**
- `SelectMatch` 不能只认到组：`prepareSelected` 在 `external=false` 时把组级结果判为 `insufficient_corroboration`（`backend/internal/curation/program/match_selection.go:175-177`）。

**组级入口已存在**
- 管家工具 `match_release_external`（`backend/internal/curation/stewardtools/match_external.go:12-16`）可撤销，调用 `SelectExternal`（`program/match_external.go:142-212`）。
- 同组版本无法区分时，它只写 `release_group_match`（`program/model_editions.go:113-135`；`.trellis/spec/backend/curation-contracts.md:139-156`）。
- 管家技能“外部匹配（有冲突）”第 3 步只给出 `api_select_match` 或留给用户（`backend/internal/steward/skills/admin-queues.md:25-33`）。这次管家没走到组级，原因就在这里。

**冲突状态与重查**
- 冲突状态在 `program/release_route.go:154-215` 中产生。
- `curation_release_match_results.status` 只有 `matched|unmatched|conflict` 三种（`migrations/0102_curation_program_match.sql:23`）。
- 重查规则：
  - `ambiguous_editions` 冲突每 90 天重查（`program/pass.go:322-331`）；
  - 文件摘要变化、规则升级、手动重查都会触发重新识别（`pass.go:47-96`、`release_state.go:69-71,108,181-187`、`unlisted.go:13-42`）。

**冲突列表与"忽略"的先例**
- 冲突列表 `MatchConflicts`（`backend/internal/curation/match_results.go:121-155`）。冲突不计入元数据待办数，侧栏没有角标。
- 目前没有"忽略匹配结果"的状态。可参照的可撤销忽略：
  - `release_issue_reviews`（`catalog/governance/issue_review.go:150-153,233`）；
  - `artist_candidate_ignores`（`artist_candidate_ignore.go:116-120`）。

**前端**
- 外部匹配页的标签：冲突 / 放宽匹配 / 模型修正。
- 元数据页：可核对字段（拿不准、模型与外部不一致）每行只有“确认是 …”，没有编辑入口（`frontend/src/features/governance/components/release-issues-detail.tsx` 字段行操作分支）；页头“编辑发行信息”只在有不可核对字段时出现（`components/issues-view.tsx:124-129`）；曲目字段在元数据页无法编辑，`EditTrackDialog` 只在专辑页曲目菜单里用（`app/routes/album-detail-page.tsx:159-180`）。
- `ConflictDetail`（`frontend/src/features/curation/.../conflict-detail.tsx:260-374`）每个版本有"选这个"按钮（`:104`）。
- 候选按标题+艺人分组，组头的操作格为空（`:213`）。

## 需求

- **R1 按组对应（外部匹配页）**
  - 新增预览和执行的 HTTP 入口，复用 `PreviewExternal` / `SelectExternal`。
  - 候选按 `release_group_id` 分组；有组 ID 的组头提供"按组对应"，先预览，再确认。
  - 版本能唯一区分时，认到版本。
- **R2 确认不对应**
  - 管理员填写理由后提交。
  - 要求冲突快照和文件摘要与当前一致。
  - 记录为可撤销的操作；生效后离开冲突列表。
- **R3 重查规则**
  - 生效的不对应不因规则升级、90 天到期、识别摘要变化或模型判定而重查。
  - 文件摘要变化后失效，按正常流程重新识别。
- **R4 列表**
  - 冲突列表分"未处理 / 已忽略"。
  - 已忽略的显示理由、时间，可撤销。
  - `summary` 增加已忽略计数，类别计数只算未处理。
- **R5 管家**
  - 新增可撤销工具 `dismiss_match_conflict`，理由必填。
  - `list_conflicts` 增加 `state` 参数，取值走 `apicontract`。
  - 技能第 3 步改为三档：能定版本就选版本；能定组就用 `match_release_external` 认到组；都定不了就确认不对应并写明理由，不再"保留冲突"。

- **R6 元数据页手动编辑（只改前端）**
  - 每个可人工修改的字段行都有铅笔：发行字段打开“编辑发行信息”并定位到该字段；曲目字段打开该曲目的“编辑曲目”并定位到该字段。
  - 页头“编辑发行信息”始终显示。
  - 不可人工修改的字段（如时长、ISRC）不显示铅笔，保留“确认当前值”。
  - 保存后问题页重读；改成人工值后条目按现有规则解决。

## 验收标准

- [ ] 用合成数据跑一遍：冲突 → 确认不对应 → 离开未处理列表，出现在已忽略列表 → 撤销后回到未处理列表。
- [ ] 快照或文件摘要过期时返回 `item_stale`；同一幂等键重放返回原收据。
- [ ] 不对应生效期间，规则升级和 `next_attempt_at` 到期都不重查；文件摘要变化后重新识别。
- [ ] 同组两个版本走"按组对应"时，预览和结果的层级都是 `release_group`；撤销后恢复为冲突。
- [ ] 迁移 0126 升级、回退往返通过。
- [ ] 管家处理"标题或艺人对不上"类别时，给《13 Reasons Why (Season 3)》提出"认到组"或"确认不对应"的方案卡，而不是只说保留。
- [ ] 外部匹配页能按组对应、确认不对应、查看已忽略并撤销；只读巡检无控制台错误。
- [ ] 元数据页：发行字段行的铅笔打开编辑发行信息并定位；曲目字段行（如赛马娘某首的艺人）打开编辑曲目并定位；保存人工值后该条目消失；页头始终有“编辑发行信息”。

## 不做

- 认到单曲录音。
- 元数据页一键“采用候选值”。
- 不对应的自动判定：后台不会自动把冲突标为不对应。
- 改变冲突的显示或待办计数。
- `unmatched` 与放宽匹配的处理。
- 给现有 11 条冲突批量回填结论。

## 规划结论

- 路线：人工选择。用户 2026-11-28 批准（“一起开始”），与“本地元数据字段覆盖补全”“艺人手动别名与默认名称”一起实施、一起上线。
- 决定：只认到发行组；确认不对应（忽略），只在本地文件变化时重新识别；元数据页可以手动编辑。
