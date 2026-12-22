# 设计

## 一、取值一致

**后端导出**：`backend/internal/app/api_enums_test.go`，不连数据库。

- 一张表：对外名称 → 取值来源。来源优先用 Go 源码里的常量，用 `go/parser` 按“类型名”或“常量名前缀”读出，例如 `steward/runtime` 的 `EndReason`、`operations` 的 `Type*`。这样新增常量自动进来，不靠人记得。
- `apicontract` 已有的取值函数直接调用。
- 没有常量、只有字面量的：在所属包补一组常量并让发出处使用，只收口不改值。SQL 里直接写出的取值，从 SQL 文本里取 `THEN '…'`、`ELSE '…'`。
- 结果与 `internal/app/testdata/api-samples/enums.json` 比对，更新沿用 `ROOMUSIC_UPDATE_API_SAMPLES=1`。

**前端核对**：`frontend/src/test/api-enums.test.ts`

- `linked`：前端取值常量 ↔ 后端名称。断言前端包含后端的全部取值；`enums.json` 里的每个名称都要有人用。
- `fixed`：不会单独增长的取值组（请求参数的回显、`set`/`null`、左右、语言等），按取值本身登记，相同的只写一次。
- 测试拦截 `oneOf`，加载全部解码器，收集出现过的取值组。既不在 `linked` 也不在 `fixed` 的，测试失败并打印位置。
- 需要对照的行内取值提成常量并导出。

**只用于显示的字段**改成任意文字（有长度上限），显示函数给通用说明。判断标准：代码只拿它查文案，不拿它决定流程或样式。已知清单仍保留给 `linked` 核对，保证新值有专门文案。

## 二、表归属

`backend/internal/app/table_ownership_test.go`，不连数据库。

- 读迁移得到现存的表，读非测试 Go 源码里的字符串常量，找 `INSERT INTO`、`UPDATE … SET`、`DELETE FROM`、`MERGE INTO`、`TRUNCATE`。算法照 `temp/code-review-20261222/table_writers.py`，用 Go 写，字符串按语法树取，不用正则扫整个文件。
- 归属按顶层能力包划分（`catalog/ingest`、`catalog/governance` 这类子能力单列）。
- 名单 `crossWrites`：表 → 越界的包 → 理由。多一条、少一条都失败。
- 表名是拼出来的三处单独登记：`curation/redo_sweep.go:101`、`catalog/governance/layer_values.go:172`、`personal/ratings.go:118`。同类新增也失败。

## 三、前端边界

在 `frontend/eslint.config.js` 加规则，草稿在 `temp/code-review-20261222/frontend/eslint.boundary.mjs`：

- 功能之间只能引用对方的 `index` 与 `api/decoders`、`api/artist-summary`、`api/track-summary`。
- 功能不引用 `app`；`shared` 不引用 `app` 和功能。
- 功能目录名从文件系统读，不写死名单。
- 测试与 `src/test` 不受限。

现有 8 处：`governance` 引 `catalog/format`、`catalog/labels` 共 5 处；`steward/components/suggestions.tsx:3`；`search/api/decoders.ts:2`；`app/routes/steward-page.tsx:1`。从对方 `index` 导出即可；会造成循环引用或首屏变大的，把函数移到 `shared`。

## 四、CI

- `Backend` 作业加 `govulncheck` 与 `staticcheck`，版本写死，用 `go run <模块>@<版本>`。
- `staticcheck` 用 `backend/staticcheck.conf`，关掉 ST1000、ST1003、ST1005、ST1016、ST1020、ST1021、ST1022。ST1005 不适合：错误文字以设备或协议名开头。其余提示改代码清掉。
- `Configuration checks` 作业加 `bash scripts/playback-e2e-isolation.test.sh`。

`govulncheck` 依赖在线漏洞库，新公布的漏洞会让无关的改动也失败。这是想要的效果：发现后升级依赖。
