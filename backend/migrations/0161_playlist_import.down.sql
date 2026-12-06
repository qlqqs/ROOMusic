-- 删除收据后要立即完成撤销表的外键检查，才能在同一事务修改约束。
SET CONSTRAINTS ALL IMMEDIATE;

DELETE FROM personal_playlist_requests WHERE command = 'import';

ALTER TABLE personal_playlist_requests
    DROP CONSTRAINT personal_playlist_requests_command_check,
    ADD CONSTRAINT personal_playlist_requests_command_check
    CHECK (command IN ('create','rename','delete','add_items','remove_item','restore_item','move_item'));
