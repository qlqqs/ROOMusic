# 设计

## R1 操作目标到发行

```
since := 上次标记的 OtherOperation
ops := 标记口径下 created_at > since 的操作（同 programProjectionFields 的两段条件）
for op in ops:
  目标 = (op.target_type, op.target_id) ∪ operations_release_targets ∪ operations_artist_targets
  发行目标 → 发行；艺人目标 → ArtistReleaseCreditsForIDsSQL 取署名发行；
  曲目/介质 → 所属发行；发行组 → 组内发行；
  其他类型 → 标记 needFull
needFull ? 整轮 : refreshChangedReleases(合并后的发行集合)
```

- 新增的读取放在 `curation` 包，与 `affectedReleases` 共用艺人展开写法，不复制 SQL。
- 时间比较用与标记相同的列和口径，避免漏掉与上次标记同一时刻提交的操作：以“上次标记时间（含）之后”读取，重复投影无害。

## R2 候选缓存

```
type candidate struct{ key sortKey; id string; release string }
candidates map[subject][]candidate   // 按 key 升序
merge(subject, releases):
  cache := candidates[subject]; if len(cache)==0 { return }
  去掉 release ∈ releases 的项
  fresh := 限定 releases 的候选查询（同条件、同排序、不限数量或限 N）
  只把 key < cache 末项 key 的 fresh 插入（保持有序），截到 N
```

- 排序键与 `queueCandidateIDs` 的 `ORDER BY` 完全一致（含 `CASE` 分支与 `NULLS LAST`），比较函数在 Go 里实现并有单测对照 SQL 顺序。
- 去掉旧项后缓存可能少于 N：不补齐，用完后照常整科目重查（与现在用完重查一致）。

## R3、R4

- R3 先盘点 `mediaOnly` 投影写入的列，判断能否局部更新；不能就保留现状。
- R4 在 `Worker` 上加本轮待刷新艺人集合，轮末统一刷新；`refreshLinkPriorities` 的 UPDATE 加 `IS DISTINCT FROM`。

## 回退

无迁移；回到旧版本即可。工作状态的数据形状不变。
