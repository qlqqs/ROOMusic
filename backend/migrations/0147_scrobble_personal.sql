ALTER TABLE scrobble_accounts
    ADD COLUMN playlists_public boolean NOT NULL DEFAULT false,
    ADD COLUMN next_attempt_at timestamptz NOT NULL DEFAULT '-infinity';
ALTER TABLE scrobble_queue ADD COLUMN history boolean NOT NULL DEFAULT false;

CREATE TABLE scrobble_delivered (
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    service text NOT NULL,
    remote_username text NOT NULL,
    play_id uuid NOT NULL REFERENCES play_history ON DELETE CASCADE,
    PRIMARY KEY (user_id,service,remote_username,play_id)
);
CREATE INDEX scrobble_delivered_play ON scrobble_delivered(play_id);
CREATE TABLE scrobble_remote_loves (
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    service text NOT NULL,
    remote_username text NOT NULL,
    track_id uuid NOT NULL,
    recording_mbid uuid,
    recording_msid uuid,
    artist text,
    title text,
    synced_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id,service,remote_username,track_id)
);
CREATE TABLE scrobble_remote_playlists (
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    service text NOT NULL CHECK (service='listenbrainz'),
    remote_username text NOT NULL,
    playlist_id uuid NOT NULL,
    remote_id uuid NOT NULL,
    synced_revision bigint NOT NULL,
    missing_count integer NOT NULL,
    PRIMARY KEY (user_id,service,remote_username,playlist_id)
);
CREATE TABLE listenbrainz_msids (
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    remote_username text NOT NULL,
    track_id uuid NOT NULL,
    metadata_digest text NOT NULL,
    recording_msid uuid NOT NULL,
    PRIMARY KEY (user_id,remote_username,track_id,metadata_digest)
);
-- 已送达记录和补取 msid 分开，异步入库期间重试不重复提交听歌记录。
CREATE TABLE scrobble_msid_queue (
    user_id uuid NOT NULL,
    service text NOT NULL DEFAULT 'listenbrainz' CHECK (service='listenbrainz'),
    remote_username text NOT NULL,
    play_id uuid NOT NULL,
    title text,
    metadata_digest text,
    attempts integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id,service,remote_username,play_id),
    FOREIGN KEY (user_id,service,remote_username,play_id) REFERENCES scrobble_delivered ON DELETE CASCADE
);
CREATE INDEX scrobble_msid_due ON scrobble_msid_queue(user_id,remote_username,next_attempt_at);
CREATE TABLE scrobble_love_queue (
    account_id uuid NOT NULL REFERENCES scrobble_accounts ON DELETE CASCADE,
    track_id uuid NOT NULL,
    attempts integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (account_id,track_id)
);
CREATE INDEX scrobble_love_due ON scrobble_love_queue(account_id,next_attempt_at);
CREATE TABLE scrobble_playlist_queue (
    account_id uuid NOT NULL REFERENCES scrobble_accounts ON DELETE CASCADE,
    playlist_id uuid NOT NULL,
    progress jsonb,
    attempts integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (account_id,playlist_id)
);
CREATE INDEX scrobble_playlist_due ON scrobble_playlist_queue(account_id,next_attempt_at);

CREATE FUNCTION enqueue_scrobble_favorite() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE owner_id uuid := coalesce(NEW.user_id,OLD.user_id);
BEGIN
    PERFORM pg_advisory_xact_lock(1396920898,hashtext(owner_id::text));
    INSERT INTO scrobble_love_queue(account_id,track_id)
        SELECT id,coalesce(NEW.track_id,OLD.track_id) FROM scrobble_accounts
        WHERE user_id=owner_id AND state='active'
        ON CONFLICT (account_id,track_id) DO UPDATE SET next_attempt_at=now(),attempts=0;
    IF FOUND THEN PERFORM pg_notify('roomusic_scrobble',''); END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER enqueue_scrobble_favorite AFTER INSERT OR DELETE ON favorite_tracks
    FOR EACH ROW EXECUTE FUNCTION enqueue_scrobble_favorite();

CREATE FUNCTION enqueue_scrobble_playlist() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE owner_id uuid := coalesce(NEW.user_id,OLD.user_id);
DECLARE target uuid;
BEGIN
    PERFORM pg_advisory_xact_lock(1396920898,hashtext(owner_id::text));
    IF TG_TABLE_NAME='personal_playlists' THEN target := coalesce(NEW.id,OLD.id);
    ELSE target := coalesce(NEW.playlist_id,OLD.playlist_id); END IF;
    INSERT INTO scrobble_playlist_queue(account_id,playlist_id)
        SELECT id,target FROM scrobble_accounts
        WHERE user_id=owner_id AND state='active' AND service='listenbrainz'
        ON CONFLICT (account_id,playlist_id) DO UPDATE SET next_attempt_at=now(),attempts=0,progress=NULL;
    IF FOUND THEN PERFORM pg_notify('roomusic_scrobble',''); END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER enqueue_scrobble_playlist AFTER INSERT OR UPDATE OR DELETE ON personal_playlists
    FOR EACH ROW EXECUTE FUNCTION enqueue_scrobble_playlist();
CREATE TRIGGER enqueue_scrobble_playlist_item AFTER INSERT OR UPDATE OR DELETE ON personal_playlist_items
    FOR EACH ROW EXECUTE FUNCTION enqueue_scrobble_playlist();

CREATE FUNCTION align_scrobble_account(a scrobble_accounts) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO scrobble_queue(account_id,play_id,history)
        SELECT a.id,p.id,true FROM play_history p WHERE p.user_id=a.user_id
        AND (a.service='listenbrainz' OR p.started_at>=now()-interval '14 days')
        AND NOT EXISTS (SELECT FROM scrobble_delivered d WHERE
            (d.user_id,d.service,d.remote_username,d.play_id)=(a.user_id,a.service,a.remote_username,p.id))
        ON CONFLICT (account_id,play_id) DO UPDATE SET next_attempt_at=now(),attempts=0;
    INSERT INTO scrobble_love_queue(account_id,track_id)
        SELECT a.id,track_id FROM favorite_tracks WHERE user_id=a.user_id
        UNION SELECT a.id,track_id FROM scrobble_remote_loves WHERE
            (user_id,service,remote_username)=(a.user_id,a.service,a.remote_username)
        ON CONFLICT (account_id,track_id) DO UPDATE SET next_attempt_at=now(),attempts=0;
    IF a.service='listenbrainz' THEN
        INSERT INTO scrobble_playlist_queue(account_id,playlist_id)
            SELECT a.id,id FROM personal_playlists WHERE user_id=a.user_id
            UNION SELECT a.id,playlist_id FROM scrobble_remote_playlists WHERE
                (user_id,service,remote_username)=(a.user_id,a.service,a.remote_username)
            ON CONFLICT (account_id,playlist_id) DO UPDATE SET next_attempt_at=now(),attempts=0,progress=NULL;
    END IF;
    PERFORM pg_notify('roomusic_scrobble','');
END;
$$;
CREATE FUNCTION scrobble_account_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.state<>'active' THEN RETURN NULL; END IF;
    IF TG_OP='INSERT' OR OLD.connected_at IS DISTINCT FROM NEW.connected_at OR OLD.state<>NEW.state
        OR OLD.remote_username<>NEW.remote_username THEN
        IF TG_OP='UPDATE' AND OLD.remote_username<>NEW.remote_username THEN
            DELETE FROM scrobble_queue WHERE account_id=NEW.id;
            DELETE FROM scrobble_love_queue WHERE account_id=NEW.id;
            DELETE FROM scrobble_playlist_queue WHERE account_id=NEW.id;
        END IF;
        PERFORM align_scrobble_account(NEW);
    ELSIF OLD.playlists_public<>NEW.playlists_public THEN
        INSERT INTO scrobble_playlist_queue(account_id,playlist_id)
            SELECT NEW.id,id FROM personal_playlists WHERE user_id=NEW.user_id
            ON CONFLICT (account_id,playlist_id) DO UPDATE SET next_attempt_at=now(),attempts=0,progress=NULL;
        PERFORM pg_notify('roomusic_scrobble','');
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER scrobble_account_changed AFTER INSERT OR UPDATE OF connected_at,state,remote_username,playlists_public
    ON scrobble_accounts FOR EACH ROW EXECUTE FUNCTION scrobble_account_changed();

CREATE FUNCTION wake_scrobble_recording() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE scrobble_love_queue q SET next_attempt_at=now(),attempts=0 FROM scrobble_accounts a
        WHERE q.account_id=a.id AND a.service='listenbrainz' AND q.track_id=NEW.object_id;
    UPDATE scrobble_playlist_queue q SET next_attempt_at=now(),attempts=0,progress=NULL
        FROM personal_playlist_items i,scrobble_accounts a
        WHERE q.account_id=a.id AND a.user_id=i.user_id AND q.playlist_id=i.playlist_id AND i.track_id=NEW.object_id;
    PERFORM pg_notify('roomusic_scrobble','');
    RETURN NULL;
END;
$$;
CREATE TRIGGER wake_scrobble_recording AFTER INSERT OR UPDATE OF external_id ON external_links
    FOR EACH ROW WHEN (NEW.source='musicbrainz' AND NEW.object_type='track')
    EXECUTE FUNCTION wake_scrobble_recording();

-- 在连接建立与个人数据写入之间串行化，双方都能读到先提交的一方。
CREATE OR REPLACE FUNCTION enqueue_member_scrobble() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(1396920898,hashtext(NEW.user_id::text));
    INSERT INTO scrobble_queue(account_id,play_id)
        SELECT id,NEW.id FROM scrobble_accounts WHERE user_id=NEW.user_id AND state='active' FOR KEY SHARE;
    IF FOUND THEN PERFORM pg_notify('roomusic_scrobble',''); END IF;
    RETURN NULL;
END;
$$;
INSERT INTO scrobble_delivered(user_id,service,remote_username,play_id)
    SELECT a.user_id,a.service,a.remote_username,p.id FROM scrobble_accounts a
    JOIN play_history p ON p.user_id=a.user_id AND p.played_at>=a.connected_at
    WHERE NOT EXISTS (SELECT FROM scrobble_queue q WHERE q.account_id=a.id AND q.play_id=p.id);
INSERT INTO scrobble_msid_queue(user_id,remote_username,play_id)
    SELECT user_id,remote_username,play_id FROM scrobble_delivered WHERE service='listenbrainz';
SELECT align_scrobble_account(a) FROM scrobble_accounts a WHERE a.state='active';
