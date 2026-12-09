# 实施计划

分支 `feat/recommendations`，基于本地 main（f1a0746a 之后），用 Orca worktree。每个阶段：Codex 实现 → 另一个 Codex 写测试 → 主代理验收 → 分阶段提交。前端由主代理实现。

## 阶段 1：歌曲标签（后端 + 镜像，gpt-6.2-astra）
1. 先验证：用 `temp/sonic-impl/models/` 下的 effnet，加下载的分类头，检查头的 ONNX 输入输出形状与类名顺序，结果写进 research。
2. `roomusic-embed`：取 `activations`，加载头，输出向量加 505 个分数；Go 端解析与长度校验。
3. 迁移 0173；store 读写 `tags`、`tags_version`；工作者候选条件与进度。
4. 相似索引加载标签；标签筛选、排序、带谓词的多种子查询、词表统计。
5. Dockerfile 下载头文件并校验 checksum，更新包装脚本与许可证说明。
6. 诊断样本迁移版本号同步，涉及的 zone/subsonic 样本按门禁要求更新。
- 验证：`go test ./internal/similar/... ./internal/playback/... ./cmd/roomusic-embed/...`、相关 catalog 用例、迁移 up/down；在本地构建镜像并试跑 helper。

## 阶段 2：每日推荐（后端 gpt-6.2-astra，前端主代理）
1. 迁移 0174 `play_skips`；`SkipRecorder` 端口与 `applyCommandPlan` 挂点；app 装配。
2. 迁移 0175：`daily_mixes`、`personal_playlists.system_kind`；`Execute` 只读拦截与三处错误映射；配额排除。
3. `internal/recommend`：口味权重、暂停规则、熟悉与新歌、k-means 中心、抽样与多样性、放宽、冷启动；调度器与启动补生成；系统歌单写入。
4. 接口 `GET /api/v1/me/daily-mix`、`POST /api/v1/me/daily-mix/refresh`；Subsonic `readonly`/`validUntil`；歌单名按语言生成。
5. 实例开关：设置存储、管理员接口、开关联动（开启补生成、关闭清理）。
6. 前端：管理员设置页开关、概览卡片、歌单详情只读态、加入歌单列表排除；Playwright 截图预览给 qlqq 确认。
- 验证：`go test ./internal/recommend/... ./internal/personal/... ./internal/zones/...`（定向用例）、subsonic 歌单用例、前端相关组件测试与 typecheck、前端契约测试（样本变动时）。

## 阶段 3：AI 生成歌单（后端工具 gpt-6.2-astra，提示词与前端主代理）
1. 工具 `list_sound_tags`、`find_tracks`、`similar_tracks`、`draft_playlist`；注册与工具标签；管家路由覆盖测试。
2. 主代理写提示词段落。
3. 前端：`draftsOf`、`renderDraftPlaylist` 插槽与卡片、歌单页“AI 生成”入口、命令式打开管家的导出函数；截图预览确认。
- 验证：`go test ./internal/similar/... ./internal/steward/...`（定向）、工具枚举合同测试、前端 steward 组件测试与 typecheck。

## 合入与验收
- 合入前：依赖门禁 + 改动包整包单测；样本录到异常状态；迁移同步诊断样本版本号。
- 共用主仓库，合入与部署前先打招呼；合入本地 main，不推送。
- 生产验收（经授权后部署，部署前备份）：
  - 标签重分析完成；
  - 每日推荐卡片与歌单出现，换一批生效，Subsonic 客户端可见且只读；
  - 跳过写入 `play_skips`；
  - 用管家生成一份歌单，草稿卡片可以播放和保存。
- 文档：spec（sonic-similarity、personal、zones、steward、subsonic 合同）、README 对照、v0.8.23 发版说明。

## 回滚点
- 每阶段独立提交；生产回滚用 local-f1a0746a 镜像，配合升级前自动备份。
