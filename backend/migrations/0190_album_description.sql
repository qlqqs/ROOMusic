CREATE TABLE release_external_descriptions (
  release_id uuid PRIMARY KEY REFERENCES releases(id) ON DELETE CASCADE,
  text text NOT NULL CHECK (char_length(text) BETWEEN 1 AND 4000),
  lang text NOT NULL CHECK (lang IN ('zh','en')),
  source text NOT NULL CHECK (source IN ('wikipedia','theaudiodb','web_search') OR source ~ '^plugin:[a-z0-9-]{3,40}$'),
  external_id text NOT NULL CHECK (char_length(external_id) BETWEEN 1 AND 2048),
  source_url text NOT NULL CHECK (char_length(source_url) BETWEEN 1 AND 2048),
  license text, license_url text,
  citations jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(citations)='array' AND jsonb_array_length(citations) <= 5),
  basis_source text CHECK (basis_source IN ('musicbrainz','plugin')),
  basis_id text,
  operation_id uuid NOT NULL REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK ((basis_source IS NULL) = (basis_id IS NULL)),
  CHECK (source <> 'web_search' OR (basis_source IS NULL AND jsonb_array_length(citations) BETWEEN 1 AND 5)),
  CHECK (source = 'web_search' OR basis_source IS NOT NULL)
);
CREATE TABLE release_manual_descriptions (
  release_id uuid PRIMARY KEY REFERENCES releases(id) ON DELETE CASCADE,
  text text NOT NULL CHECK (char_length(text) BETWEEN 1 AND 4000),
  lang text NOT NULL CHECK (lang IN ('zh','en')),
  operation_id uuid NOT NULL REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED,
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE SEQUENCE curation_web_generation_seq;
SELECT setval('curation_web_generation_seq', generation + 1, false) FROM curation_artist_web_queue;

CREATE TABLE curation_description_model_queue (
  id boolean PRIMARY KEY DEFAULT true CHECK (id),
  generation bigint NOT NULL DEFAULT 0,
  state text NOT NULL DEFAULT 'idle' CHECK (state IN ('idle','running','stopped')),
  actor_id uuid REFERENCES users(id),
  run_tool_calls integer NOT NULL DEFAULT 0, run_tokens bigint NOT NULL DEFAULT 0,
  stop_reason text CHECK (stop_reason IN ('admin','run_limit','done')),
  started_at timestamptz, stopped_at timestamptz
);
INSERT INTO curation_description_model_queue(id) VALUES (true);

ALTER TABLE operations DROP CONSTRAINT operations_type_ck;
ALTER TABLE operations ADD CONSTRAINT operations_type_ck CHECK (operation_type IN
    ('release_correction','release_auto_correction','track_correction','track_auto_correction','release_external_artwork','track_external_lyrics','external_link',
     'release_group_change','release_group_default','release_issue_review','release_claim','revert',
     'artist_merge','artist_split','artist_rename','artist_candidate_ignore','release_merge','release_auto_merge','artist_external_artwork','artist_external_bio',
     'artist_manual_image','artist_manual_bio','artist_link','local_model_grouping','model_correction','model_correction_withdrawal','curation_match_dismissal','artist_alias_add','artist_alias_remove','verification_decision',
     'release_external_description','release_manual_description'));

ALTER TABLE curation_work_states DROP CONSTRAINT curation_work_states_subject_check,
    ADD CONSTRAINT curation_work_states_subject_check CHECK
    (subject IN ('release','artwork','lyrics','artist_media','fingerprint','plugin_release','album_description'));

ALTER TABLE curation_pending_items DROP CONSTRAINT curation_pending_items_target_ck,
    ADD CONSTRAINT curation_pending_items_target_ck CHECK (
        (target_type='release' AND target_id IS NOT NULL AND artist_id IS NULL AND kind IN
            ('release_match','recording_match','release_merge','verify_artist_credit','verify_artist_merge','verify_name',
             'name_patrol','local_cleanup','rejudge','release_description'))
        OR (target_type='artist' AND artist_id IS NOT NULL AND target_id IS NULL AND kind IN ('artist_identity','artist_description')));

CREATE OR REPLACE FUNCTION curation_order_capabilities(declared jsonb) RETURNS text[]
LANGUAGE sql IMMUTABLE AS $$
    SELECT ARRAY(SELECT capability FROM (VALUES
        ('identification', declared ?| ARRAY['album_search','track_search','file_id_lookup']),
        ('cover_art', declared ? 'cover_art'), ('lyrics', declared ? 'lyrics'),
        ('artist_image', declared ? 'artist_image'), ('artist_bio', declared ? 'artist_bio'),
        ('album_description', declared ? 'album_description')
    ) AS supported(capability, present) WHERE present);
$$;

INSERT INTO curation_source_order_versions(capability) VALUES ('album_description');
