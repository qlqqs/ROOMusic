-- 人工选择回执保留原候选快照编号。
UPDATE curation_release_match_results m
SET snapshot_id = (m.selection->>'snapshot_id')::uuid
FROM external_snapshots s
WHERE m.snapshot_id = s.id;

DROP TABLE external_snapshots;
