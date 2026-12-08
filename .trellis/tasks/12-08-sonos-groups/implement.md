# Sonos 原生编组执行计划

基线：`feat/airplay-groups` 提交后的版本，新分支 `feat/sonos-groups`，独立工作目录。依据 `prd.md`、`design.md`（以它为准）、`research/sonos-notes.md`。

## 步骤

1. **[后端·实现 A] 发现、识别、合并与迁移**（design §1、§2）
   允许修改：`backend/internal/devices/`（含 `upnp/`、`airplay/`、`fakerenderer/`）、`backend/cmd/roomusic-fake-renderer/`、`backend/migrations/`、`backend/internal/zones/`、`backend/internal/app/`（装配）。
   含 fakerenderer 的 Sonos 模式与家庭拓扑（步骤 2 也会用到）。
2. **[后端·实现 B] 原生路径、协议选择与切换、外部改组、音量、Sonos 取流接口**（design §3、§4、§5 的后端部分）
   允许修改：同上，加 `backend/internal/zones/httpapi/`、`backend/internal/playback/render/`（仅在单曲有限文件渲染需要时）。
3. **[后端·测试]**（不同的代理）按 design §6 写单元与 PostgreSQL 集成测试，含迁移往返；跑 AirPlay、SlimProto 编组受影响的用例；录受影响的 API 样本。
4. **[前端]**（主代理）`kind: "sonos"`、编组面板的同步方式与切换提示、原生组隐藏同步微调、局域网设备管理列表；用 frontend-design 定稿，e2e 截图。
5. **[审查]** 独立代理做一次结构与正确性审查，修必须修项后定向复测。
6. **[规范与文档]** `upnp-device-contracts.md` 新增 Sonos 节；`playback-zone-lan-contracts.md` §11 协议列表与 `Zone.group.protocol`；README 设备表与对比表。

## 验证命令（范围上限，按改动收窄）

- `cd backend && mise exec -- go build ./... && mise exec -- go vet ./internal/devices/... ./internal/zones/...`
- `cd backend && mise exec -- go test ./internal/devices/... ./internal/zones/...`
- PostgreSQL 集成：`ROOMUSIC_TEST_RUN='<用例名正则>' mise exec -- ./scripts/test-integration.sh`；需要监听 3483 等宿主端口的用例在隔离 Docker 网络里跑，不停本机实例。
- 迁移往返：按仓库已有的迁移测试方式。
- 前端：受影响组件测试、`npm run typecheck`、动了样本时跑契约测试。
