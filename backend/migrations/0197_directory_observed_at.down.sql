SET CONSTRAINTS ALL IMMEDIATE;

CREATE OR REPLACE TRIGGER local_scope_tracks_update AFTER UPDATE ON tracks
    REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows FOR EACH STATEMENT
    EXECUTE FUNCTION local_scope_tracks_update();
CREATE OR REPLACE TRIGGER catalog_read_update AFTER UPDATE ON tracks
    REFERENCING NEW TABLE AS changed_rows FOR EACH STATEMENT
    WHEN (current_setting('roomusic.tag_writeback_rebase',true) IS DISTINCT FROM 'on')
    EXECUTE FUNCTION catalog_queue_read_change('catalog');

-- 回退后按 tracks.observed_at 判断。跳过目录里的曲目由下一次整根增量重新写上，不在这里逐首改写。
ALTER TABLE library_directory_states DROP COLUMN observed_at;
