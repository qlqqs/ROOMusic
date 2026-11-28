DROP TABLE curation_redo_runs;

DELETE FROM curation_pending_items WHERE kind='rejudge';
UPDATE curation_pending_items SET resolution='undetermined' WHERE resolution='kept';
DROP INDEX curation_pending_items_rejudge_open_idx;
DROP INDEX curation_pending_items_open_idx;
CREATE UNIQUE INDEX curation_pending_items_open_idx ON curation_pending_items(target_type,target_id,kind)
    WHERE status <> 'resolved' AND kind NOT IN ('verify_artist_credit','verify_artist_merge','verify_name','name_patrol');
ALTER TABLE curation_pending_items
    DROP COLUMN decision_operation_id,
    DROP CONSTRAINT curation_pending_items_target_ck,
    ADD CONSTRAINT curation_pending_items_target_ck CHECK (
        (target_type='release' AND target_id IS NOT NULL AND artist_id IS NULL AND kind IN
            ('release_match','recording_match','release_merge','verify_artist_credit','verify_artist_merge','verify_name',
             'name_patrol','local_cleanup'))
        OR (target_type='artist' AND artist_id IS NOT NULL AND target_id IS NULL AND kind='artist_identity'));

DROP INDEX curation_work_states_redo_idx;
ALTER TABLE curation_work_states DROP COLUMN redo_requested_at;

-- 完成范围恢复旧版的未认领状态，保留已生效的修正。
UPDATE curation_correction_scopes SET run_id=NULL, claimed_at=NULL WHERE status='done' AND run_id IS NOT NULL;
DROP INDEX correction_scope_redo_idx;
ALTER TABLE curation_correction_scopes
    DROP CONSTRAINT curation_correction_scopes_check,
    ADD CONSTRAINT curation_correction_scopes_check CHECK ((status='in_progress')=(run_id IS NOT NULL)),
    DROP COLUMN redo_requested_at;
