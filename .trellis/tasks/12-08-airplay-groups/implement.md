# AirPlay 多台同步编组：执行计划

分工：后端实现与测试分派给不同的 Codex 子代理，由 Orca 编排（实现 → 测试，测试依赖实现）；前端由主代理实现。工作目录用 `orca worktree create` 新建，分支 `feat/airplay-groups`，基线为 main。子代理不提交 Git。

## 步骤

1. [后端·实现] zones：`groupProtocol(kind)`，`checkGroupChange` 改为同协议判断；`sync_delay_ms` 放开给 `airplay`；设备行加 `capabilities.group_protocols`。
2. [后端·实现] devices：`AcquireMember`、`outputManager.leader` 放开 `airplay`；`render_events` 为 AirPlay 组取统一格式。
3. [后端·实现] airplay：拆出 `Sender.SendAt`，`WritePCM` 改为定速后调用它，单台行为不变。
4. [后端·实现] devices：`airplay_group.go`（pacer、成员队列、统一延迟与重新定锚、暂停/继续/Flush、成员 dropped 回报、中途加入）；`airplayOutput` 在有成员时委托给它。
5. [后端·测试] 单元测试（SendAt、pacer、协议判断）；PostgreSQL 集成测试（编组接口、协议不同、sync-delay、重启恢复）；API 样本（AirPlay 编组的 group-add-member）。
6. [后端·测试] 扩展 `scripts/test-airplay.sh`，加多台 shairport-sync 的同步计时套件，阈值见 design §4。
7. [前端] `device-picker.tsx` 的 `canGroup` 改用 `group_protocols` 交集；解码器加字段；`sync_delay_ms` 设置入口对 AirPlay 行显示；组件测试。合入前用 Orca 内嵌页面给 qlqq 看交互截图。
8. [规范] 更新 design §6 列出的两份合同。

## 验证命令（范围上限，按改动收窄）

- `cd backend && go test ./internal/devices/... ./internal/zones/...`（只跑改动包）
- 改动包的 PostgreSQL 集成用例：按 `docs/development-environment.md` 的方式，用 `ROOMUSIC_TEST_RUN` 限定到编组相关用例。
- `sg docker -c scripts/test-airplay.sh`（新增的编组套件；原有单台套件只在 `sender.go` 改动后跑一次）。
- 前端：`device-picker` 相关组件测试、`typecheck`；动了 API 样本则跑前端契约测试。
- 合入 main 前：依赖门禁与改动包整包单测（见记忆 `merge-run-dependency-gate`）。

## 风险与回退点

- `sender.go` 定速拆分是单台推流的主路径，步骤 3 单独审查，确认单台套件通过后再做步骤 4。
- 重新定锚时 shairport-sync 与真机对 `Flush` 后重锚的反应可能不同；真实接收端套件覆盖 AirPlay 1 加入原生组的场景。
- 回退：见 design §5。
