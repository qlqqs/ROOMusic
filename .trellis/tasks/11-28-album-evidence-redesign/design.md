# 设计：专辑详情底部三块

## 前端（主代理）

- **取值来历**（`catalog/components/evidence-section.tsx` 重写）
  - 筛选在前端，依据现有 `provenance` 与 `musicbrainz_names`：
    - 不一致：`overridden` 里有显示文本（`fieldValueText`）不同的值；
    - 拒用：`reason` 为格式不合等；
    - 改过：显示层是人工或模型；
    - 外部补上：显示层为外部、其他层为空；
    - 一致：其余。
  - 曲目层按（字段、显示值、外部值）合组；每首不同时按（字段、差异类别）合组。差异类别由逐字符比较得出：撇号与引号、大小写、空白、其他。
  - 字符差异组件放在 `shared/ui` 或 catalog 内，用 `<ins>`/`<del>` 加金色下划线，读屏名写「文件写作…，MusicBrainz 写作…」。
  - 出处浮层：点来源标记时按需读取 `/releases/{id}/evidence`（每个版本只读一次，缓存），取该字段该层的出处。多文件引文只写文件数和共同值。
- **外部识别**（`curation/components/release-match-results.tsx`）：去掉写法列表；对应到的发行信息取自 match-results 快照，不够时由后端补字段（见下）。
- **修改记录**（`governance/components/release-history.tsx`）：改为按批的账簿行，数据来自新的分组接口；撤销确认框写明条数与范围。

## 后端

1. **整组采用：** `POST /api/v1/admin/curation/releases/{id}/adopt-names`，请求体 `{items:[{target_id, field, basis_operation_id, expected_revision}]}`。
   - 在一个事务里逐项校验并写入，归入同一批，返回批号。
   - 任一项依据过期则整组失败，返回 `item_stale` 和过期项。
   - 现有单条 `adopt-name` 保留。
2. **写法列表去掉同值项：** `musicbrainz_names` 不再返回两边显示相同、不可采用的项（`catalog/httpapi/handlers.go:202` 的来源）。
3. **对应摘要：** `match-results` 的 matched 结果增加 `release_summary {title, artist, label, date, country, disc_count, track_count, local_disc_count, local_track_count, external_id, method}`。数据取自对应快照与 `external_link` 操作的记录。
4. **修改记录分组：** `GET /api/v1/operations/groups?release_id=&group_id=&limit=` 返回按批合并的分组 `{batch_id|null, created_at, origin, actor, count, type, field_summary:[{field, target:"release"|"track", count, shown:bool}], revertable, not_revertible_reason}`。
   - 无批号的每条自成一组。
   - 分组按时间倒序；`limit` 限制组数，默认 8。
5. **按专辑撤销一批：** 撤销范围新增 `{kind:"batch", id, release_id}`，只撤这一批里目标为该版本及其曲目的操作；跳过项照现有格式返回。

## 规范

- 更新 `frontend/interface-layout-guidelines.md`（三块的结构与「只列重要的」规则）、`backend/curation-contracts.md` 指针、`governance-contracts.md`（分组接口与按专辑撤销）。
