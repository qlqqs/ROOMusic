ALTER TABLE personal_playlist_requests
    DROP CONSTRAINT personal_playlist_requests_command_check,
    ADD CONSTRAINT personal_playlist_requests_command_check
    CHECK (command IN ('create','rename','delete','add_items','remove_item','restore_item','move_item','import'));
