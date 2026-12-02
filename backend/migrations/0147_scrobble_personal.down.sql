DROP TRIGGER scrobble_account_changed ON scrobble_accounts;
DROP TRIGGER wake_scrobble_recording ON external_links;
DROP FUNCTION wake_scrobble_recording();
DROP FUNCTION scrobble_account_changed(), align_scrobble_account(scrobble_accounts);
DROP TRIGGER enqueue_scrobble_playlist_item ON personal_playlist_items;
DROP TRIGGER enqueue_scrobble_playlist ON personal_playlists;
DROP TRIGGER enqueue_scrobble_favorite ON favorite_tracks;
DROP FUNCTION enqueue_scrobble_playlist(), enqueue_scrobble_favorite();
CREATE OR REPLACE FUNCTION enqueue_member_scrobble() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO scrobble_queue(account_id, play_id)
        SELECT id, NEW.id FROM scrobble_accounts WHERE user_id=NEW.user_id AND state='active' FOR KEY SHARE;
    IF FOUND THEN PERFORM pg_notify('roomusic_scrobble',''); END IF;
    RETURN NULL;
END;
$$;
DROP TABLE scrobble_msid_queue,listenbrainz_msids,scrobble_remote_loves,scrobble_remote_playlists,
    scrobble_love_queue,scrobble_playlist_queue,scrobble_delivered;
DELETE FROM scrobble_queue WHERE history;
ALTER TABLE scrobble_queue DROP COLUMN history;
ALTER TABLE scrobble_accounts DROP COLUMN playlists_public,DROP COLUMN next_attempt_at;
