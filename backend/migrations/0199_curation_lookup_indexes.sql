-- 同一批待执行的迁移在一个事务里：先执行前面留下的延迟外键检查，否则建索引和删索引会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

-- 整理主循环每轮都要问一次有没有要复核的修正范围。谓词与查询一致，按版本范围查找，没有要复核的时读不到任何行。
-- 取代只含做完范围的 correction_scope_verify：文字变了的范围不论状态都要复核，旧索引用不上。
-- 20 万张专辑约 20 万行，索引约 20–30 MB，建索引约 1–3 秒。
CREATE INDEX correction_scope_reverify_idx ON curation_correction_scopes(verify_version,directory_key)
    WHERE verify_version=0 OR status='done' AND redo_requested_at IS NULL;
DROP INDEX correction_scope_verify;

-- 找最近的重试时间，以及来源恢复后叫醒停在“查询出错”的行。工作状态约 350–550 万行，符合的通常不到几千行，索引不到 1 MB。
CREATE INDEX curation_query_error_due_idx ON curation_work_states(next_attempt_at)
    WHERE status IN ('query_error','conflict') AND next_attempt_at IS NOT NULL;

-- 按变化的发行找依赖它的艺人资料行，做完的也要刷新，不能用只含待做行的 curation_work_queue_idx。
-- 艺人十几万行，索引约 5–10 MB。与上一个索引各顺序读一遍工作状态表（约 2–5 GB），普通盘上合计约停 20–60 秒。
CREATE INDEX curation_artist_media_release_idx ON curation_work_states(queue_release_id)
    WHERE subject='artist_media';

-- 未匹配、冲突列表和忽略入口按发行找“确认不对应”的操作。操作约 300 万行，忽略通常不到几千条，索引不到 1 MB。
-- 建索引顺序读一遍操作表（约 3–6 GB），普通盘上约停 20–60 秒。
CREATE INDEX operations_match_dismissal_idx ON operations(target_id)
    WHERE operation_type='curation_match_dismissal';
