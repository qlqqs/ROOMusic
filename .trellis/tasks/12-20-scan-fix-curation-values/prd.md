# 待核实值与片段核对、重做搁置、静态检查与死代码

- 父任务：../12-20-scan-fixes/prd.md
- 通用约定：../12-20-scan-fixes/agent-guide.md
- 本子任务在 scan-fix-model-runtime 合入集成分支之后开工，基线已含它的改动。
- 行号基于扫描基线，动手前重新核对。

## 需求

### R9 已核实的待核实值，在范围整轮替换后变回待核实

- 位置：
  - `curation/correction_scopes.go:432、445-465` 用 result JSON 里的 Unverified；
  - `issue_unverified.go:19-21` 核实时只改值行；
  - `correction_write.go:109-116` 只要有 reviewBasis，就以 unverified=true 插入。
- 后果：管家或人工核实过的值，在所属范围重跑后又变回待核实。管家重复处理，界面也重复提示。
- 要求：核实状态只有一个来源。范围整轮替换时，已核实且值未变的项保持已核实；值变了的，按新值重新判断。
  - 二选一：以值行为准；或核实时同步更新 result JSON。
  - 选与现有读取路径最一致的那种，在报告里说明。

### R10 片段核对没有词边界（类问题，全部修）

- 位置：`curation/fill_verify.go:796-797`，`strings.Contains(GenreKey(quote), GenreKey(value))`。
- 影响字段（9 个）：厂牌、目录号、条码、地区、介质、版本、类型、流派、年份。
- 反例：
  - “US”能由“Music”通过；
  - “Live”能由“Alive”通过；
  - “EMI”能由“Remix”通过；
  - “1999”能由“VICL-61999”通过。
- 后果：凭记忆写的值以“已核实”身份进入显示，并参与规则 116 选版，绕开了 ADR 0010 的“核对不过就标待核实、交管家”。
- 要求：
  - 子串命中时，检查拉丁字母和数字的边界：命中段两端相邻的字符不能是拉丁字母或数字。
  - 中日韩文字之间没有空格，在这类字符处不要求边界。
  - 同函数的 alias 分支（约 776-782 行）已做边界判断，抽成一个共用函数，两处都用它。
- 同类问题一起改：
  - 在 curation 里搜索其他核对路径中“规范化后直接 strings.Contains”的同类写法，例如简介里短拉丁名的子串匹配；
  - 确认属于“核对证据”的，一并改用共用函数；
  - 报告里列出每一处改了什么、哪些有意不改及理由。

### L8 全部重新修正时，output_limit 把已完成范围改成搁置

- 位置：`correction_scopes.go:501-502`，同时清掉了重做标记。
- 违反：`curation-redo-contracts.md:22`。
- 要求：按该合同处理。已完成的范围不因这次重跑里的 output_limit 被改成搁置，重做标记按合同保留或清除。

### 静态检查：误导写法

- `curation/redo_stages.go:395`：`case "judgement": if row.Reset != nil { break }` 只跳出 switch，等价于不排队。改成直白的写法，语义保持不变。
- `curation/correction_revert.go:306`：revertOperation 返回的 execute 被无条件覆盖，属于死存储。弄清原意：
  - 原来就不需要这个返回值，就删掉；
  - 覆盖本身是错的，就修，并在报告里说明。
- `curation/program/name_verification.go:75`：`pairs := m.Pairs` 未使用。

### 死代码

删除前用 grep 或 deadcode 确认没有调用方，测试也不引用：

- `curation/stewardtools/tools.go:118/162/177/203`：adapter.read、plan、preview、resolve 整组；
- `curation/stewardtools/correct.go:17` AutoCorrectTrack；
- `curation/stewardtools/patrol.go:12` localTextSchema；
- `curation/verification.go:179/187/478`：artistIdentityStatements、webArtistIdentity、libraryArtistEvidence；
- `catalog/fields.go:75/160/232/236`；
- `catalog/curation_artist_credits.go:136` RefreshRoleCredits；
- `catalog/governance/artist_state.go:247` RefreshTrackFields；
- `catalog/governance/revert.go:368` DescribeReleaseEdits；
- `catalog/track_analysis.go:321` nullFloatPointer；
- `classical/catalog.go:44/73`；
- `smoke.go:1303` sortedCopy；
- `app/*_test.go` 里 6 个未用的辅助函数，用 deadcode -test 或 staticcheck U1000 找。

### 测试里的静态检查问题

- SA4006 死存储：
  - `app/catalog_scale_acceptance_unit_test.go:159`
  - `app/curation_model_review_integration_test.go:32`
  - `steward/httpapi/review_c7_integration_test.go:764`
- SA1019 用了已废弃的 runtime.GOROOT：
  - `runtimetest/fixture.go:23`
  - `app/plugins_integration_test.go:58`

### 契约文档

- 修正缓存键：代码用 `curation-correction-v2`，契约写的是 `curation-correction`。以代码为准改契约。
- `steward-runtime-contracts.md:290/293/294` 把艺人合并、改名、忽略候选写成不可撤销，代码实际可以撤销。核对代码后改契约。

## 范围

- 允许改：
  - `backend/internal/curation/`，不含 `curation/model/`、`artist_web_queue.go`、`release_artwork.go`、`program/match_external.go`、`program/match_selection.go`，这些属于其他子任务；
  - 上面列出的 catalog、classical、smoke、app 测试和 runtimetest 文件；
  - 对应的规范。

## 验收

- [ ] 核实过的值，在范围整轮替换后仍是已核实（值未变时）。
- [ ] 四个反例都不再通过片段核对；正常命中仍然通过，包括中文、日文值和带标点的目录号。同类核对路径用同一个边界函数。
- [ ] 全部重新修正时，output_limit 不再把已完成范围改成搁置。
- [ ] 三处 staticcheck 问题消除，语义不变或修正有说明。
- [ ] 列出的死代码已删除；`go build ./...` 与改动包单测通过。
- [ ] 两处契约与代码一致。
