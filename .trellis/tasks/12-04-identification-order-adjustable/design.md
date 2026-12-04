# 设计

## 1. 识别顺序（迁移 0157）

- `curation_identification_order` 改为 MB 与插件同表排序：`musicbrainz` 与识别类插件一起按 `curation_source_order.position NULLS LAST`、内置在前、安装时间、来源 ID 排序，`priority` 从 0 起。没有保存过顺序时 MB 仍是 0。已保存的顺序里 MB 本来就有一行（位置 0），升级后结果不变。
- down 迁移恢复 0150 的视图定义。
- `source_order.go`：去掉识别能力的 `Locked` 与“MusicBrainz 必须是首个识别来源”校验，`loadOrder` 不再强制先放 MB。`OrderedSource.locked` 字段从接口删除（只有识别里的 MB 用过，前后端同版本发布）。
- `SetOrder` 对识别能力已在同事务标记 `catalog_external_order_refresh`，MB 移位沿用，不另加。
- 插件版本摘要 `pluginSources.versions` 只含插件的相对顺序；MB 位置变化不影响插件查询，不触发插件重投影。

## 2. 名字路线不再等 MB

- `pluginAdmissions` 去掉 `names` 与 `waitingForMB`：凡有发行工作行、尚未被插件认出（`settledPluginMatchSQL`，重查例外照旧）的发行都可入插件队列。`eligible` 只剩“未被插件认出”。
- `pluginNameGateSQL` 删除，`plugin_route.go` 的 `save` 与 `plugin_write.go` 的写前校验不再带名字闸门。
- `identify`：编号全部查空或没有编号时一律走名字路线。“MB 已认出时编号查空直接记 unmatched/file_id”取消。
- `waitingForMB` 与名字闸门删除。改在 `queue_query.go` 的 `dependencies_ready` 统一判定：MB 启用且该发行 MB 工作仍待处理（含全新重做未完成）时插件行不可领取；MB 有任一结论、停用或因来源暂不可用进入重试时可领取。原因：MB 补空缺会改变插件摘要，插件先查完未认出会再查一轮。

## 3. 升级补查与快照复用

- `pluginInput` 与 `snapshotIdentity` 原本把 `names` 写进摘要。改为固定写入 `true`，不删除这一项、不升 `PluginMatchRuleVersion`：
  - MB 没认出的发行原本 `names=true`，摘要不变，不重排、快照照常复用；
  - MB 已认出的发行原本 `names=false`，摘要变化，下一次全量投影把它们排成 pending，即自动补查；它们旧的编号路线快照身份不同，不复用，按编号加名字重新查询。
- 全量投影在启动和定期盘点时运行，不另加迁移回填。

## 4. 不变

- D1、ADR 第 3 节：插件对应不当强证据。
- D5：任一来源认出就算认出，列表口径不变。
- D14：编号优先、同插件已认出不重查。
- 每插件每张发行八次调用额度、暂停与重试游标。

## 5. 前端

- `source-order.ts` 解码去掉 `locked`；识别一列标题旁加提示图标“多个来源给了同一字段时，按此先后显示”；`source-order-section.tsx` 去掉 `LockedMark` 与 `firstMovable`，第一行的上移按钮禁用。
- 组件注释与接口注释改掉“MB 固定第一”。

## 6. 文档

- ADR 0012：D2、D6 标注 2026-12-04 修订，新增 D16；第 1、2 节改写。
- `curation-contracts.md`：插件识别（0151）段、名字路线段、6.3 外部来源先后与接口错误码。

- 0157 down 迁移恢复视图后调用 `catalog_mark_external_order_refresh()`。
