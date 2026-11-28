-- 同一批待执行的迁移在一个事务里：先把前面迁移留下的延迟外键检查执行掉，否则后面 ALTER TABLE 会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

-- 人工选择回执保留原候选快照编号。
UPDATE curation_release_match_results m
SET snapshot_id = (m.selection->>'snapshot_id')::uuid
FROM external_snapshots s
WHERE m.snapshot_id = s.id;

DROP TABLE external_snapshots;
