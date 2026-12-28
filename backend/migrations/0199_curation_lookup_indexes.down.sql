-- 同一批待执行的迁移在一个事务里：先执行前面留下的延迟外键检查，否则建索引和删索引会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

DROP INDEX operations_match_dismissal_idx;
DROP INDEX curation_artist_media_release_idx;
DROP INDEX curation_query_error_due_idx;
CREATE INDEX correction_scope_verify ON curation_correction_scopes(verify_version,directory_key) WHERE status='done';
DROP INDEX correction_scope_reverify_idx;
