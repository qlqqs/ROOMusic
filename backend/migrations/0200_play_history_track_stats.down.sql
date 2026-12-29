-- 同一批待执行的迁移在一个事务里：先执行前面留下的延迟外键检查，否则删触发器会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

DROP TRIGGER play_history_stats_insert ON play_history;
DROP TRIGGER play_history_stats_update ON play_history;
DROP TRIGGER play_history_stats_delete ON play_history;
DROP FUNCTION play_history_refresh_track_stats();
DROP TABLE play_history_track_stats;
