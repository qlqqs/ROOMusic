CREATE TABLE curation_verification_decisions (
 operation_id uuid PRIMARY KEY REFERENCES operations(id) ON DELETE CASCADE,
 pending_item_id uuid NOT NULL,
 verdict text NOT NULL CHECK (verdict IN ('same','different','keep')),
 reason text NOT NULL,
 prior jsonb NOT NULL,
 pair_before jsonb,
 pair_after jsonb,
 decided_at timestamptz NOT NULL DEFAULT now()
);

-- 回退时只恢复本次转换后仍未重新处理的旧项。
CREATE TABLE curation_0140_kept_items AS
 SELECT id,updated_at FROM curation_pending_items
 WHERE kind IN ('verify_artist_credit','verify_artist_merge') AND status='resolved' AND resolution='undetermined';
UPDATE curation_pending_items p SET resolution='kept' FROM curation_0140_kept_items old WHERE p.id=old.id;

ALTER TABLE operations DROP CONSTRAINT operations_type_ck;
ALTER TABLE operations ADD CONSTRAINT operations_type_ck CHECK (operation_type IN
    ('release_correction','release_auto_correction','track_correction','track_auto_correction','release_external_artwork','track_external_lyrics','external_link',
     'release_group_change','release_group_default','release_issue_review','release_claim','revert',
     'artist_merge','artist_split','artist_rename','artist_candidate_ignore','release_merge','release_auto_merge','artist_external_artwork','artist_external_bio',
     'artist_manual_image','artist_manual_bio','artist_link','local_model_grouping','model_correction','model_correction_withdrawal','curation_match_dismissal','artist_alias_add','artist_alias_remove','verification_decision'));
