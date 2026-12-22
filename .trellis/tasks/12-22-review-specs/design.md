# 设计

## 拆分表

每份目标在 30,000 字节以内。左边是原文件，右边是搬出去的章节；没列的留在原文件。

| 原文件 | 新文件 | 搬走的章节 |
|---|---|---|
| `backend/curation-contracts.md` | `curation-identification-contracts.md` | 2.1–2.4、2.7 |
| | `curation-match-results-contracts.md` | 2.5、2.6 |
| | `curation-write-contracts.md` | 3 |
| | `curation-model-contracts.md` | 5.1–5.4 |
| | `curation-correction-contracts.md` | 5.5 |
| | `curation-artist-contracts.md` | 6 |
| | `curation-admin-contracts.md` | 7 |
| `backend/steward-runtime-contracts.md` | `steward-lifecycle-contracts.md` | C10 步骤 1、2，C7 补充，9 |
| | `steward-confirmation-contracts.md` | C6 |
| | `steward-tool-contracts.md` | 通用接口工具、2、3 |
| | `steward-http-contracts.md` | 4、5 |
| | `steward-model-protocol-contracts.md` | 6、8、C8 |
| | `steward-mcp-contracts.md` | 14 |
| | `steward-runtime-verification.md` | 12 |
| `backend/artist-contracts.md` | `artist-rest-contracts.md` | 3 的 REST、图片与简介、管理员写入；4 |
| `backend/database-guidelines.md` | `database-migration-guidelines.md` | Migrations 与各次迁移的小节 |
| `backend/governance-contracts.md` | `governance-operation-records.md` | 4.3、4.4、6、本地推断的撤销、自动匹配与派生操作 |
| `backend/subsonic-contracts.md` | `subsonic-endpoints-contracts.md` | 4 |
| `backend/deployment-environment-contracts.md` | `deployment-fnos-contracts.md` | 飞牛应用包 |
| | `ci-quality-gates.md` | CI 质量门禁、外部接口 mock 地址 |
| `backend/sources-contracts.md` | `sources-adapters-contracts.md` | 6、7、8、8a、8b、8c |
| `backend/steward-web-contracts.md` | `steward-web-verification.md` | 6、文档核对 |
| `backend/personal-contracts.md` | `rating-contracts.md` | 9 |
| `backend/directory-structure.md` | `dependency-rules.md` | 依赖方向、各包拆出时的增量约定（补全目录后接近上限，顺带拆出） |
| `frontend/steward-guidelines.md` | `steward-run-guidelines.md` | 2–6 |
| | `steward-review-guidelines.md` | 11–14 |
| | `steward-verification.md` | 16 |
| `frontend/interface-layout-guidelines.md` | `album-and-player-layout.md` | 曲目行、专辑详情、播放栏、信号路径、全屏播放器 |
| | `settings-layout-guidelines.md` | 设置 |
| `frontend/component-catalog.md` | `component-catalog-features.md` | 除 `shared/ui` 以外的四节 |

## 做法

- 脚本按标题边界搬动，标题级别与编号不变，旧编号仍能搜到。
- 链接：`原文件#锚点` 指向被搬章节的，改成新文件；没有锚点、但上下文写了“第 N 节”的，逐处看过再改。
- 归档的任务文档（`.trellis/tasks/archive`、`temp/archive`）不改。

## 检查脚本

`scripts/check-specs.py`：只用标准库。查 `.trellis/spec/**/*.md` 的字节数和相对链接指向的文件、锚点。放进 CI 的 `Configuration checks`。

上限写成常量并注明来自 `.claude/hooks/inject-subagent-context.py` 的 `DEFAULT_MAX_FILE_BYTES`。
