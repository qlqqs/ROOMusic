CREATE OR REPLACE VIEW curation_active_match_dismissals AS
SELECT d.* FROM curation_match_dismissals d
JOIN curation_release_match_results m USING (release_id,source)
WHERE m.status='conflict' AND d.file_digest=curation_release_file_digest(d.release_id);

-- 旧版只能保存有快照的确认，操作历史仍可查阅。
DELETE FROM curation_match_dismissals WHERE snapshot_id IS NULL;
ALTER TABLE curation_match_dismissals ALTER COLUMN snapshot_id SET NOT NULL;
