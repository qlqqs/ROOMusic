ALTER TABLE curation_correction_scopes
    ADD COLUMN redo_requested_at timestamptz,
    DROP CONSTRAINT curation_correction_scopes_check,
    ADD CONSTRAINT curation_correction_scopes_check CHECK (
        status='done' OR (status='in_progress')=(run_id IS NOT NULL));
CREATE INDEX correction_scope_redo_idx ON curation_correction_scopes(redo_requested_at)
    WHERE redo_requested_at IS NOT NULL;

ALTER TABLE curation_work_states ADD COLUMN redo_requested_at timestamptz;
CREATE INDEX curation_work_states_redo_idx ON curation_work_states(redo_requested_at)
    WHERE redo_requested_at IS NOT NULL;

ALTER TABLE curation_pending_items
    DROP CONSTRAINT curation_pending_items_target_ck,
    ADD CONSTRAINT curation_pending_items_target_ck CHECK (
        (target_type='release' AND target_id IS NOT NULL AND artist_id IS NULL AND kind IN
            ('release_match','recording_match','release_merge','verify_artist_credit','verify_artist_merge','verify_name',
             'name_patrol','local_cleanup','rejudge'))
        OR (target_type='artist' AND artist_id IS NOT NULL AND target_id IS NULL AND kind='artist_identity')),
    ADD COLUMN decision_operation_id uuid REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED;

DROP INDEX curation_pending_items_open_idx;
CREATE UNIQUE INDEX curation_pending_items_open_idx ON curation_pending_items(target_type,target_id,kind)
    WHERE status <> 'resolved' AND kind NOT IN ('verify_artist_credit','verify_artist_merge','verify_name','name_patrol','rejudge');
CREATE UNIQUE INDEX curation_pending_items_rejudge_open_idx ON curation_pending_items((evidence->>'of'))
    WHERE kind='rejudge' AND status<>'resolved';

-- 按会话和实际操作目标回填。曲目改名以发行为主目标，艺人合并以保留的身份为主目标。
WITH matches AS (
    SELECT p.id AS pending_id, (array_agg(o.id))[1] AS operation_id
    FROM curation_pending_items p
    JOIN operations o ON o.origin->>'conversation_id'=p.conversation_id::text
        AND o.origin->>'provider_kind'='model' AND NOT o.origin ? 'confirmed_by'
        AND (
            (p.resolution='model_verified' AND p.kind='verify_name' AND o.target_type='release' AND o.target_id=p.target_id AND (
                (o.operation_type='release_auto_correction' AND NULLIF(p.evidence->>'track_id','') IS NULL)
                OR (o.operation_type='track_auto_correction' AND o.after_state->>'track_id'=NULLIF(p.evidence->>'track_id',''))))
            OR (p.resolution='model_verified' AND p.kind='verify_artist_credit'
                AND o.operation_type='external_link' AND o.target_type='release' AND o.target_id=p.target_id)
            OR (p.resolution='model_verified' AND p.kind='verify_artist_merge'
                AND o.operation_type='artist_merge' AND o.target_type='artist'
                AND ((o.target_id::text=p.evidence->>'artist_a' AND o.response #>> '{source,id}'=p.evidence->>'artist_b')
                  OR (o.target_id::text=p.evidence->>'artist_b' AND o.response #>> '{source,id}'=p.evidence->>'artist_a')))
            OR (p.resolution='model_merged' AND p.kind='release_merge'
                AND o.operation_type='release_auto_merge' AND o.target_type='release' AND o.target_id=p.target_id))
    WHERE p.status='resolved' AND p.artist_web_generation IS NULL
      AND NOT EXISTS (SELECT FROM operations r WHERE r.reverts_operation_id=o.id)
    GROUP BY p.id
    HAVING count(*)=1
)
UPDATE curation_pending_items p SET decision_operation_id=m.operation_id
FROM matches m WHERE m.pending_id=p.id;

CREATE TABLE curation_redo_runs (
    id uuid PRIMARY KEY,
    mode text NOT NULL CHECK (mode IN ('keep_settled','redo_settled')),
    state text NOT NULL CHECK (state IN ('running','succeeded','failed','canceled')),
    stage text NOT NULL CHECK (stage IN ('scan','corrections','query','judgement','done')),
    scan_id uuid,
    stage_stamp timestamptz,
    stages jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(stages)='array'),
    skipped text[] NOT NULL DEFAULT '{}',
    reason text,
    requested_by uuid NOT NULL REFERENCES users(id),
    request_key uuid NOT NULL,
    started_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    UNIQUE (requested_by, request_key)
);
CREATE UNIQUE INDEX curation_redo_runs_running_idx ON curation_redo_runs(state) WHERE state='running';
