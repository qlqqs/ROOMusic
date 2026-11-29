ALTER TABLE curation_match_dismissals ALTER COLUMN snapshot_id DROP NOT NULL;

CREATE OR REPLACE VIEW curation_active_match_dismissals AS
SELECT d.* FROM curation_match_dismissals d
JOIN curation_release_match_results m USING (release_id,source)
WHERE m.status IN ('conflict','unmatched') AND d.file_digest=curation_release_file_digest(d.release_id);
