-- 同一批待执行的迁移在一个事务里：先执行前面留下的延迟外键检查，否则 ALTER TABLE 会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

-- 按签名跳过的目录只在这里记一次观察，不再逐首改写曲目。空值表示还没有按目录看到过，沿用曲目自身的时间。
ALTER TABLE library_directory_states ADD COLUMN observed_at timestamptz;

-- 只改曲目观察时间的语句不改变目录内容和归组范围，事务内打开 roomusic.track_observed_only 后不推进读取修订号。
CREATE OR REPLACE TRIGGER catalog_read_update AFTER UPDATE ON tracks
    REFERENCING NEW TABLE AS changed_rows FOR EACH STATEMENT
    WHEN (current_setting('roomusic.tag_writeback_rebase',true) IS DISTINCT FROM 'on'
          AND current_setting('roomusic.track_observed_only',true) IS DISTINCT FROM 'on')
    EXECUTE FUNCTION catalog_queue_read_change('catalog');
CREATE OR REPLACE TRIGGER local_scope_tracks_update AFTER UPDATE ON tracks
    REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows FOR EACH STATEMENT
    WHEN (current_setting('roomusic.track_observed_only',true) IS DISTINCT FROM 'on')
    EXECUTE FUNCTION local_scope_tracks_update();
