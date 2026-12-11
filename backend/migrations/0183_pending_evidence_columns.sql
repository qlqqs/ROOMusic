DROP INDEX curation_local_member_idx;

ALTER TABLE curation_pending_items
    ADD COLUMN has_verdict boolean GENERATED ALWAYS AS (evidence ? 'verdict') STORED,
    ADD COLUMN rejudge_operation_id text GENERATED ALWAYS AS (evidence->>'operation_id') STORED,
    ADD COLUMN rejudge_requested boolean GENERATED ALWAYS AS (evidence @> '{"rejudge":true}') STORED,
    ADD COLUMN pair_low text GENERATED ALWAYS AS (evidence->>'pair_low') STORED,
    ADD COLUMN pair_high text GENERATED ALWAYS AS (evidence->>'pair_high') STORED,
    ADD COLUMN member_release_ids jsonb GENERATED ALWAYS AS (evidence->'release_ids') STORED,
    ADD COLUMN local_directory_key text GENERATED ALWAYS AS (evidence->>'directory_key') STORED,
    ADD COLUMN has_redo boolean GENERATED ALWAYS AS (evidence ? 'redo') STORED,
    ADD COLUMN original_item_id text GENERATED ALWAYS AS (evidence->>'of') STORED,
    ADD COLUMN identity_artist_a text GENERATED ALWAYS AS (coalesce(evidence->>'artist_a',evidence#>>'{local,artist_id}')) STORED,
    ADD COLUMN identity_artist_b text GENERATED ALWAYS AS (evidence->>'artist_b') STORED,
    -- 本地整理的每个成员单独排位，成员编号在展开 member_release_ids 后参与分区。
    ADD COLUMN judgement_question text[] GENERATED ALWAYS AS (CASE
        WHEN kind='verify_name' THEN ARRAY[kind,target_id::text,evidence->>'field',NULLIF(evidence->>'track_id','')]
        WHEN kind='release_merge' THEN ARRAY[kind,candidates->0->>'release_id']
        WHEN kind='local_cleanup' THEN ARRAY[kind]
        WHEN kind IN ('verify_artist_credit','verify_artist_merge') THEN ARRAY['artist_pair',
            coalesce(evidence->>'pair_low',least(coalesce(evidence->>'before',evidence#>>'{local,name}'),coalesce(evidence->>'after',evidence#>>'{external,credit_name}'))),
            coalesce(evidence->>'pair_high',greatest(coalesce(evidence->>'before',evidence#>>'{local,name}'),coalesce(evidence->>'after',evidence#>>'{external,credit_name}')))]
        END) STORED;

CREATE INDEX curation_local_release_ids_idx ON curation_pending_items USING gin (member_release_ids jsonb_ops)
    WHERE kind='local_cleanup';
CREATE INDEX curation_local_directory_idx ON curation_pending_items (local_directory_key)
    WHERE kind='local_cleanup' AND status IN ('waiting_model','waiting_route','in_progress');
CREATE INDEX curation_open_artist_pair_idx ON curation_pending_items (pair_low,pair_high)
    WHERE kind IN ('verify_artist_credit','verify_artist_merge') AND status<>'resolved';
