-- 同一批待执行的迁移在一个事务里：先执行前面留下的延迟外键检查，否则建触发器和索引会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

-- 扫描时长的唯一定义：视图与读取版本触发器共用。
-- 参数全用标量、不设 STRICT、函数体只有一个表达式，规划器才能把它展开进视图。没有分析结果时后七个参数都是 NULL，得到曲目自己的时长。
CREATE FUNCTION catalog_scanned_duration_seconds(
    scanned_seconds float8, track_fingerprint text, track_size bigint, track_modified_at timestamptz,
    track_cue_index integer, track_cue_end integer,
    analysis_status text, analysis_duration_ms integer, analysis_fingerprint text, analysis_size bigint,
    analysis_modified_at timestamptz, analysis_cue_index integer, analysis_cue_end integer
) RETURNS float8 LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$
    SELECT CASE WHEN analysis_status = 'done' AND analysis_duration_ms > 0
             AND analysis_fingerprint IS NOT DISTINCT FROM track_fingerprint
             AND analysis_size IS NOT DISTINCT FROM track_size
             AND analysis_modified_at IS NOT DISTINCT FROM track_modified_at
             AND analysis_cue_index IS NOT DISTINCT FROM track_cue_index
             AND analysis_cue_end IS NOT DISTINCT FROM track_cue_end
             AND (scanned_seconds IS NULL
                  OR NOT (scanned_seconds > 0 AND scanned_seconds < 'Infinity'::float8)
                  OR ABS(analysis_duration_ms / 1000.0 - scanned_seconds) > GREATEST(1.0, analysis_duration_ms / 100000.0))
            THEN analysis_duration_ms / 1000.0
            ELSE scanned_seconds END::float8
$$;

CREATE OR REPLACE VIEW track_scanned_durations AS
SELECT t.id AS track_id,
       catalog_scanned_duration_seconds(t.duration_seconds,
           t.content_fingerprint,t.source_size,t.source_modified_at,t.cue_index_frames,t.cue_end_frames,
           a.status,a.duration_ms,
           a.content_fingerprint,a.source_size,a.source_modified_at,a.cue_index_frames,a.cue_end_frames) AS duration_seconds
FROM tracks t LEFT JOIN track_analyses a ON a.track_id = t.id;

-- 合并、分类与收件箱只经扫描时长读取分析结果。全库分析持续数月，绝大多数结果不改变时长，不应让这些读取的缓存失效。
-- 按曲目对齐语句前后的结果，缺少的一侧按没有分析结果计算；人工等字段层盖住时长时多推进一次不影响结果，所以不看字段层。
CREATE FUNCTION catalog_queue_analysis_read_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    duration_changed boolean;
BEGIN
    IF TG_OP = 'INSERT' THEN
        SELECT EXISTS (
            SELECT FROM changed_rows n JOIN tracks t ON t.id = n.track_id
            WHERE catalog_scanned_duration_seconds(t.duration_seconds,
                    t.content_fingerprint,t.source_size,t.source_modified_at,t.cue_index_frames,t.cue_end_frames,
                    n.status,n.duration_ms,
                    n.content_fingerprint,n.source_size,n.source_modified_at,n.cue_index_frames,n.cue_end_frames)
                IS DISTINCT FROM t.duration_seconds
        ) INTO duration_changed;
    ELSE
        SELECT EXISTS (
            SELECT FROM previous_rows o FULL JOIN changed_rows n ON n.track_id = o.track_id
            JOIN tracks t ON t.id = COALESCE(n.track_id,o.track_id)
            WHERE catalog_scanned_duration_seconds(t.duration_seconds,
                    t.content_fingerprint,t.source_size,t.source_modified_at,t.cue_index_frames,t.cue_end_frames,
                    o.status,o.duration_ms,
                    o.content_fingerprint,o.source_size,o.source_modified_at,o.cue_index_frames,o.cue_end_frames)
                IS DISTINCT FROM catalog_scanned_duration_seconds(t.duration_seconds,
                    t.content_fingerprint,t.source_size,t.source_modified_at,t.cue_index_frames,t.cue_end_frames,
                    n.status,n.duration_ms,
                    n.content_fingerprint,n.source_size,n.source_modified_at,n.cue_index_frames,n.cue_end_frames)
        ) INTO duration_changed;
    END IF;
    IF duration_changed THEN
        INSERT INTO catalog_read_changes VALUES (pg_current_xact_id(), TG_ARGV[0]) ON CONFLICT DO NOTHING;
    END IF;
    RETURN NULL;
END
$$;
CREATE OR REPLACE TRIGGER catalog_read_insert AFTER INSERT ON track_analyses
    REFERENCING NEW TABLE AS changed_rows FOR EACH STATEMENT
    EXECUTE FUNCTION catalog_queue_analysis_read_change('merge');
CREATE OR REPLACE TRIGGER catalog_read_update AFTER UPDATE ON track_analyses
    REFERENCING OLD TABLE AS previous_rows NEW TABLE AS changed_rows FOR EACH STATEMENT
    WHEN (current_setting('roomusic.tag_writeback_rebase',true) IS DISTINCT FROM 'on')
    EXECUTE FUNCTION catalog_queue_analysis_read_change('merge');

-- 取候选、进度聚合与重试期限要整体读一遍两种分析的状态，主表每行却带约 1 KB 的波形或标签；覆盖索引让它们不读主表。
-- 键只用 analyzed_at，与主表的写入顺序一致：分析进行中新写的页尚未清理，要回主表核对可见性，此时按顺序读少量页。
-- 以 track_id 开头会变成随机读，键多于一列时规划器会低估索引与主表的顺序一致性，两种写法都会退回顺序扫描整张表。
-- 20 万张专辑约 240 万行：索引约 310–400 MB，读表约 2.6 GB 并排序，普通盘上升级约停 20–60 秒。
CREATE INDEX track_analyses_state_idx ON track_analyses(analyzed_at)
    INCLUDE (track_id,analyzer_version,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,status,attempts);
-- 估算声音分析剩余时间也用这个索引，按 analyzed_at 只读最近一小时写入的行。
-- 约 240 万行：索引约 470 MB，读表约 3 GB 并排序，普通盘上升级约停 25–70 秒。
CREATE INDEX track_embeddings_state_idx ON track_embeddings(analyzed_at)
    INCLUDE (model,track_id,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,status,attempts,tags_version);
