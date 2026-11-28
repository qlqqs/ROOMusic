-- 同一批待执行的迁移在一个事务里：先把前面迁移留下的延迟外键检查执行掉，否则后面 ALTER TABLE 会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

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
