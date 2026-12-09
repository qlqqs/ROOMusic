# 声音相似推荐：实施计划

分工按全局约定：后端实现交 Orca Codex（跨模块用 gpt-6.2-astra，边界清楚的用 gpt-6.2-sol），新测试由另一个 Codex 写；前端、提示文案、验收与提交由主代理做。
各阶段在独立工作目录和任务分支 `feat/sonic-similarity` 上进行，子代理不提交 Git。阶段之间有先后依赖，按顺序编排。

## 阶段 0：准备（主代理）

- [ ] 重建 Essentia 环境，生成梅尔与向量测试夹具（合成信号、< 1 MB），放入 `backend/internal/playback/sonic/testdata/`。
- [ ] 读 `default-version-contracts.md`、`playback-zone-service-contracts.md`、`subsonic-contracts.md`，把相似结果的版本口径写进派活说明。

## 阶段 1：分析程序与镜像

- [ ] 纯 Go 梅尔包 + `cmd/roomusic-embed`（cgo + ONNX Runtime 1.32.0），按 design §2。
- [ ] Dockerfile 新构建阶段、运行镜像目录与包装脚本、模型与运行库 `ADD --checksum`、镜像内自检、许可证文件，按 design §3。
- 验证：`go test ./internal/playback/sonic/...`（梅尔与夹具对照）；本机 `docker buildx build --platform linux/amd64` 构建到临时标签并运行自检；
  arm64 只在 CI 构建（不在本机跑 ARM）。

## 阶段 2：数据与工作者

- [ ] 迁移 0171 `track_embeddings`（含 down），诊断样本迁移版本号同步。
- [ ] 工作者按 design §5 扩展：候选条件、只跑缺项、显式优先、开关与自检、日志事件、进度接口 `sonic` 字段与 API 样本。
- 验证：`go test ./internal/playback/ -run TestAnalysisWorker -count=1`；`go test ./internal/app/ -run 'TestPostgreSQL(Analysis|APIResponseSamples)' -count=1`；迁移上下行用例。

## 阶段 3：相似索引、REST、Subsonic

- [ ] 进程内 int8 索引与增量刷新、选曲纯函数（规则见 design §6）、`GET /api/v1/similar`、Subsonic `getSimilarSongs` / `getSimilarSongs2`。
- 验证：选曲纯函数单测（去重、专辑与艺人上限、艺人起点本人上限、多样性抽样可复现）；接口与 Subsonic 定向集成用例；API 样本 200 / 409 / 503。

## 阶段 4：自动续播

- [ ] 迁移 0172 `playback_zones.autoplay`、`PlaybackSettings.Autoplay`、`set_settings` 与管家设置工具、触发与选曲（design §7）。
- 验证：`go test ./internal/zones/... -run <续播相关用例>`：顺序模式最后一首触发、其他模式不触发、同一最后条目只尝试一次、无向量不追加、追加后无缝预渲染能接上。

## 阶段 5：前端（主代理）

- [ ] 入口、队列开关、顶部提示、中英文案，按 design §8；前端 decoder 读同一批 API 样本。
- [ ] Orca 内嵌页面给 qlqq 看截图，确认后再继续。
- 验证：改动相关的前端单测与 typecheck；动了样本跑前端契约测试。

## 阶段 6：收尾

- [ ] 更新后端规范：音频分析合同（向量部分）、新增声音相似合同、播放区设置合同、Subsonic 合同；部署环境合同加两个环境变量。
- [ ] README 对比表、THIRD-PARTY-NOTICES、`.env` 示例；下一版升级注意（新迁移、首次全库向量分析的 CPU 占用、自动续播默认开）。
- [ ] 合入前：依赖门禁 + 改动包整包单测（按合入规则）；没有冲突的合并后不复跑。
- [ ] 本机生产升级验收（先备份数据库）：真实目录分析进度推进、相似结果合理、自动续播在音箱上接续。

## 回滚点

- 每个阶段一次提交；两个迁移都有 down。
- 关闭功能：`ROOMUSIC_SONIC_ANALYSIS=off`（分析与相似接口都不可用，入口隐藏）；自动续播可在播放区关闭。
