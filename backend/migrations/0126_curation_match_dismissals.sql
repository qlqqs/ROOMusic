CREATE TABLE curation_match_dismissals (
    release_id uuid NOT NULL REFERENCES releases(id) ON DELETE CASCADE,
    source text NOT NULL CHECK (source='musicbrainz'),
    file_digest text NOT NULL,
    snapshot_id uuid NOT NULL,
    reason text NOT NULL CHECK (char_length(btrim(reason)) BETWEEN 1 AND 1000),
    operation_id uuid NOT NULL UNIQUE REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (release_id,source)
);

CREATE VIEW curation_active_match_dismissals AS
SELECT d.* FROM curation_match_dismissals d
JOIN curation_release_match_results m USING (release_id,source)
WHERE m.status='conflict' AND d.file_digest=curation_release_file_digest(d.release_id);

ALTER TABLE operations DROP CONSTRAINT operations_type_ck;
ALTER TABLE operations ADD CONSTRAINT operations_type_ck CHECK (operation_type IN
    ('release_correction','release_auto_correction','track_correction','track_auto_correction','release_external_artwork','track_external_lyrics','external_link',
     'release_group_change','release_group_default','release_issue_review','release_claim','revert',
     'artist_merge','artist_split','artist_rename','artist_candidate_ignore','release_merge','release_auto_merge','artist_external_artwork','artist_external_bio',
     'artist_manual_image','artist_manual_bio','artist_link','local_model_grouping','model_correction','model_correction_withdrawal','curation_match_dismissal'));
