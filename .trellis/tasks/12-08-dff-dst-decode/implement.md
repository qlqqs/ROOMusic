# DFF 支持 DST 压缩：执行计划

## 分工与工作目录

用 Orca 编排两个 Codex 子代理，实现与测试分开：

| 角色 | 模型 | 分支 / 工作目录 | 允许修改 |
| --- | --- | --- | --- |
| 实现 | `gpt-6.2-astra`（high） | `feat/dff-dst-decode`，从本地 main 建 | `backend/internal/playback/dsdio/**`（不含 `dsttest/` 和 `_test.go`）、`backend/internal/library/parser/{dsd,dff,fingerprint_dsd,version}.go`、R5 需要的 `backend/internal/library/` 非测试文件、`README.md`、`README.en.md`、`THIRD-PARTY-NOTICES.md`、`.trellis/spec/backend/directory-structure.md` |
| 测试 | `gpt-6.2-astra`（high） | `test/dff-dst-decode`，从本地 main 建，第二阶段并入实现分支 | `backend/internal/playback/dsdio/dst/dsttest/**`、各包 `_test.go` |

- 工作目录用 `orca worktree create --repo path:<主仓库> --branch <分支> --base-branch main --name <名称> --setup skip` 建，建好后 `git log --oneline -1` 核对基线。
- 派活说明开头写 `Active task: .trellis/tasks/12-08-dff-dst-decode`，加“你是已授权的子代理，不创建 Trellis 任务、不询问，直接执行”；写明不提交 Git、不改允许范围外的文件、被取代的代码直接删、同一规则只写一处。
- 实现代理不写新测试；为通过编译而改动的旧测试除外（例如断言 DST 报不支持的用例），在报告里列出。

## 步骤

1. **实现（与第 2 步并行）**
   - [ ] 新包 `dsdio/dst`：位读取器、帧头、映射、表读取、`build_filter`、算术解码、帧解码，接口见 design §2。源文件头写 FFmpeg 来源与许可。
   - [ ] `dsdio`：`Encoding`、`DSTFrames`、`DSTIndex` 字段与 `validate`；Probe 接受 DST；Reader 的帧定位（DSTI 核对、遍历、顺序记位）与解码，复用现有交错和声道重排。删除 DST 的 `UnsupportedEncodingError` 分支。
   - [ ] parser：DST 码率估算、`dff-dst-v1` 指纹；核实 R5 机制并做最小改动，报告中写明。
   - [ ] 文档：README 中英文格式列表写明支持 DST；`THIRD-PARTY-NOTICES.md` 加 FFmpeg DST 解码器移植说明；`directory-structure.md` 登记 `dst` 与 `dsttest`。
   - [ ] 自检：`cd backend && mise exec -- go build ./... && mise exec -- go vet ./internal/playback/dsdio/... ./internal/library/parser/...`，以及受影响包的现有单测（`go test ./internal/playback/dsdio/... ./internal/playback/dsdpcm/... ./internal/library/parser/...`）。
2. **测试第一阶段（与第 1 步并行）**
   - [ ] `dsttest`：测试用 DST 编码器、DST DFF 写出（可选 DSTI）、用 `dsp/sdm` 生成合成 DSD 的辅助函数。
   - [ ] AC2：FFmpeg 交叉验证测试，`ROOMUSIC_TEST_FFMPEG="$(./scripts/ffmpeg-pinned.sh)"` 下运行并通过。
3. **合并与测试第二阶段**（第 1 步验收后）
   - [ ] 主代理审阅实现分支，把实现分支合入测试分支（或反过来），通知测试代理。
   - [ ] AC1：编解码往返，覆盖各分支与 1/2/6 声道、DSD64/128/256。
   - [ ] AC3：`dsdio` 的 Probe、读取、跳转、DSTI 采用与回退、截断、不支持特性、未知压缩类型。
   - [ ] AC4：parser 字段、码率、指纹；改写原 DST 不支持的用例。
   - [ ] AC6：`dsdpcm` 中 DST 与未压缩 DFF 输出逐样本相同（含 `SeekFrame` 非零起点、相邻 CUE 拼接）。
   - [ ] AC5：集成测试，目录不变时以前不支持的 DST 文件在新代码下入库。
   - [ ] AC7：`dst` 包基准测试（立体声与 6 声道 DSD64），报告每秒解码的音频秒数。
   - [ ] 测试失败属于实现问题时交回实现代理修，测试代理不改生产代码。
4. **结构审查**：另派一个不参与实现的代理，只看结构（包边界、重复代码、Reader 里 DSD/DST 两条路径是否清晰、是否留下旧分支），审后由实现代理修。
5. **trellis-check** 全面检查，然后按 `trellis-update-spec` 更新 `dsd-contracts.md`（第 1 节范围、扫描准入表加 `dff-dst-v1`、错误矩阵中 DST 两行、第 5、6 节的 DST 用例）。
6. **合入门禁**（在合并结果上）：
   - `cd backend && mise exec -- go build ./... && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1`
   - 改动包整包单测：`go test ./internal/playback/dsdio/... ./internal/playback/dsdpcm/... ./internal/library/parser/...`
   - 如果 R5 改了扫描行为（例如升级解析版本），按记忆中的门禁跑 `ROOMUSIC_TEST_RUN` 圈定的 `internal/library` 扫描集成用例和其他包里调用扫描的用例；只改了 `.dff` 版本号时，先说明影响范围再决定。
   - 渲染层有 DSD 相关用例（`render/dsd_test.go`）时跑该包定向用例。
7. **提交**：只暂存本任务路径，`git diff --cached --stat` 核对；推送前问 qlqq。

## 回退点

- 第 1 步结束：`dst` 包独立，可以只合入解码包而不接 dsdio。
- 第 6 步前：任何失败都可以在任务分支上修，不影响 main。

## 开工前检查

- [x] `implement.jsonl` / `check.jsonl` 已填入规范条目。
- [x] qlqq 已确认最终规划摘要（2026-12-08）。
