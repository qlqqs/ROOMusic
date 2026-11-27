CREATE TABLE curation_correction_scopes (
 directory_key text PRIMARY KEY, release_ids uuid[] NOT NULL CHECK(cardinality(release_ids)>0),
 source_digest text NOT NULL, status text NOT NULL DEFAULT 'waiting' CHECK(status IN ('waiting','in_progress','done','shelved')),
 attempts smallint NOT NULL DEFAULT 0 CHECK(attempts BETWEEN 0 AND 3),
 run_id uuid, claimed_at timestamptz, next_attempt_at timestamptz, last_error text,
 result jsonb NOT NULL DEFAULT '[]' CHECK(jsonb_typeof(result)='array'), model text,
 operation_id uuid REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED, finished_at timestamptz,
 CHECK ((status='in_progress')=(run_id IS NOT NULL)), CHECK ((run_id IS NULL)=(claimed_at IS NULL))
);
CREATE INDEX correction_scope_members ON curation_correction_scopes USING gin(release_ids);
CREATE INDEX correction_scope_due ON curation_correction_scopes(next_attempt_at,directory_key) WHERE status='waiting';
CREATE INDEX correction_scope_recent ON curation_correction_scopes(finished_at DESC) WHERE status='done';
CREATE TABLE curation_correction_values (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, directory_key text NOT NULL, source_digest text NOT NULL,
 release_id uuid NOT NULL REFERENCES releases(id) ON DELETE CASCADE, track_id uuid REFERENCES tracks(id) ON DELETE CASCADE,
 field text NOT NULL CHECK(field IN ('album','album_artist','year','edition','catalog_number','barcode','title','artist','album_type','region','medium','alias','group')),
 before_value text NOT NULL, value text NOT NULL, sources jsonb NOT NULL CHECK(jsonb_typeof(sources)='array'),
 display_field text, withdrawn_by uuid REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED, operation_id uuid NOT NULL REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED
);
CREATE INDEX correction_value_release ON curation_correction_values(release_id,id);
CREATE INDEX correction_value_owner ON curation_correction_values(operation_id);
ALTER TABLE curation_model_state ADD COLUMN correction_since timestamptz, ADD COLUMN correction_pause text CHECK(correction_pause='correction_rejections');
ALTER TABLE operations DROP CONSTRAINT operations_type_ck;
ALTER TABLE operations ADD CONSTRAINT operations_type_ck CHECK (operation_type IN
    ('release_correction','release_auto_correction','track_correction','track_auto_correction','release_external_artwork','track_external_lyrics','external_link',
     'release_group_change','release_group_default','release_issue_review','release_claim','revert',
     'artist_merge','artist_split','artist_rename','artist_candidate_ignore','release_merge','release_auto_merge','artist_external_artwork','artist_external_bio',
     'artist_manual_image','artist_manual_bio','artist_link','local_model_grouping','model_correction','model_correction_withdrawal'));
