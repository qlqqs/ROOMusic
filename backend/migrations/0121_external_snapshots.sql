CREATE TABLE external_snapshots (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    source text NOT NULL,
    entity_type text NOT NULL,
    entity_id text NOT NULL,
    request text NOT NULL,
    body jsonb NOT NULL,
    fetched_at timestamptz NOT NULL,
    UNIQUE (source, entity_type, entity_id, request)
);
