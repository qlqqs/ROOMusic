DROP TRIGGER enqueue_member_scrobble ON play_history;
DROP FUNCTION enqueue_member_scrobble();
DROP TABLE scrobble_queue, scrobble_accounts, scrobble_receipts, scrobble_lastfm_settings;
ALTER TABLE play_history DROP COLUMN started_at;
