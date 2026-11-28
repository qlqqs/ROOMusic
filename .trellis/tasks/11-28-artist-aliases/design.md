# 设计：艺人手动别名与默认名称

## 存储

- 迁移 0129 建表 `artist_manual_aliases`：
  - 列：`id uuid PK`、`artist_id uuid NOT NULL REFERENCES artists`、`name text`、`name_hash bytea`、`operation_id uuid NULL`、`created_at`；
  - 唯一约束：`UNIQUE(artist_id, name_hash)`。
- 迁移：现有 `artist_overrides.display_name` 不等于这位艺人任何写法的，补一行 `operation_id NULL` 的别名。
- down：删表；补出来的别名随表一起删除，原 `display_name` 不受影响。

## 归属

- 手动别名挂在 `artist_id` 上，读取时按 `artist_family`（重定向链，见 `catalog/artists_reads.go:39`）汇总，所以合并后自然归到保留的一方，撤销合并后回到原来的艺人，不需要搬数据。
- 拆分不处理手动别名。

## 读取

- `/names` 并入手动别名：`origin='manual'`，`key_id` 为 null（DTO 与前端解码器改为可空）。`is_display_name` 照旧按“文字等于主名”判断。
- `artistgraph` 刷新 `artist_search_names` 时（`profiles.go:183-195`），把手动别名作为 `name_id NULL` 的来源。增删别名后对这位艺人执行 `RefreshProfiles`。
- 不进 `ownedNames`、名字键和绑定，不进候选信号。

## 写入与操作

- 新增两种艺人操作，按 `governance/artist_rename.go` 的模式写：
  - `POST /api/v1/artists/{id}/aliases {expected_revision,name}`：增加别名；
  - `DELETE /api/v1/artists/{id}/aliases/{alias_id}`，正文 `{expected_revision}`：删除别名；正被用作默认名称时返回 `alias_in_use`。
- 两种操作都要锁目录和艺人、比对版本、递增修订号、刷新，并记录 `Changes{kind,name}`。
- 描述、撤销接入 `artist_describe.go`、`artist_revert.go`，`app/app.go` 注册。
- 撤销条件：增加的别名仍在、删除的别名仍不存在，并且之后没有对该艺人的新操作，与现有规则相同。
- 默认名称：沿用 `PATCH /artists/{id}/name`。
  - `mode=set` 的名字不是这位艺人现有名字时，在同一操作里补一行手动别名，撤销时一并删除。
  - `mode=auto` 不变。
- 操作类型名：“添加艺人别名”“删除艺人别名”。改名沿用“修改艺人主名”。

## 显示（R3）

在读取层统一处理，所有消费方随之生效：

- `decodeTrackArtistRefs`、`decodeArtistRefsForDisplay`（`catalog/artist_refs.go`）把每个引用的 `Name` 设为 `DisplayName`，同一 `artist_id` 只保留第一个。规范 `artist-contracts.md:85` 中“name 为链接文字（署名原写法）”改为“name 为显示文字，即有效主名”。
- 发行文字：用去重后的主名以 " / " 连接。
- 曲目文字：
  - 在原文里按署名写法从长到短、不重叠地替换成主名，连接词保留；
  - 有写法在原文里找不到时，退回用主名以 " / " 连接；
  - 替换后同一主名连续出现的不去重（例如 “X feat. X” 这类原文少见，照实显示）。
- 角色署名 `role_credit_refs` 同样用主名。
- 元数据页、编辑框、取值来历读的是字段取值层（`catalog_field_layers`），不经过摘要文字。实现时逐个核对编辑框的预填来源，凡读摘要艺人文字的改读取值层或原文字段。
- Subsonic 艺人相关字段已经走 `ref.DisplayName` 和摘要文字，不另改。歌词查找读数据库原文与别名，不受影响。

## 前端

- `NamesSection`：
  - 改为可操作：每行有“设为默认”，手动别名有删除，列表末尾有添加；
  - 只有一个名字时也显示，因为要能添加；
  - 图标操作，文字放进提示与读屏名。
- 改名对话框并入名字面板：输入新名字设为默认；“自动选择”恢复自动。
- `ArtistNames` 照旧读 `ref.name`，文字已由后端换成主名；规范 `frontend/artist-guidelines.md:14` 同步。
- 操作记录文案、解码器、`artist-command-notice` 增加两种类型。

## 管家

- `apitools/endpoints.go` 增加 `add_artist_alias`（可撤销）、`remove_artist_alias`（可撤销）。
- `steward/runtime/run_content.go` 的 `systemPrompt` 加一句：提出要执行的方案前，先确认有对应工具；没有就说明系统不支持。

## 兼容与回滚

- 显示规则在读取时生效，不需要回填。回滚镜像后恢复为显示署名原文。
- 接口样本需按新显示规则重新录制。
