-- 同一批待执行的迁移在一个事务里：先执行前面留下的延迟外键检查，否则建索引会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

CREATE INDEX scan_observations_artwork_scope_idx ON scan_observations
    (scan_run_id, root_id, organization_scope, md5(observation->>'artwork_scope'))
    WHERE (observation ? 'artwork' OR observation ? 'artwork_deferred');
