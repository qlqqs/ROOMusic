-- 同一批待执行的迁移在一个事务里：先执行前面留下的延迟外键检查，否则建触发器和删索引会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

DROP INDEX track_analyses_state_idx;
DROP INDEX track_embeddings_state_idx;

CREATE OR REPLACE TRIGGER catalog_read_insert AFTER INSERT ON track_analyses
    REFERENCING NEW TABLE AS changed_rows FOR EACH STATEMENT
    EXECUTE FUNCTION catalog_queue_read_change('merge');
CREATE OR REPLACE TRIGGER catalog_read_update AFTER UPDATE ON track_analyses
    REFERENCING NEW TABLE AS changed_rows FOR EACH STATEMENT
    WHEN (current_setting('roomusic.tag_writeback_rebase',true) IS DISTINCT FROM 'on')
    EXECUTE FUNCTION catalog_queue_read_change('merge');
DROP FUNCTION catalog_queue_analysis_read_change();

CREATE OR REPLACE VIEW track_scanned_durations AS
SELECT t.id AS track_id,
       CASE WHEN a.status = 'done' AND a.duration_ms > 0
             AND a.content_fingerprint IS NOT DISTINCT FROM t.content_fingerprint
             AND a.source_size IS NOT DISTINCT FROM t.source_size
             AND a.source_modified_at IS NOT DISTINCT FROM t.source_modified_at
             AND a.cue_index_frames IS NOT DISTINCT FROM t.cue_index_frames
             AND a.cue_end_frames IS NOT DISTINCT FROM t.cue_end_frames
             AND (t.duration_seconds IS NULL
                  OR NOT (t.duration_seconds > 0 AND t.duration_seconds < 'Infinity'::float8)
                  OR ABS(a.duration_ms / 1000.0 - t.duration_seconds) > GREATEST(1.0, a.duration_ms / 100000.0))
            THEN a.duration_ms / 1000.0
            ELSE t.duration_seconds END::float8 AS duration_seconds
FROM tracks t LEFT JOIN track_analyses a ON a.track_id = t.id;
DROP FUNCTION catalog_scanned_duration_seconds(float8,text,bigint,timestamptz,integer,integer,
    text,integer,text,bigint,timestamptz,integer,integer);
