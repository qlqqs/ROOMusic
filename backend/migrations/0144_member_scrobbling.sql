ALTER TABLE play_history ADD COLUMN started_at timestamptz;
UPDATE play_history SET started_at = played_at - played_seconds * interval '1 second';
ALTER TABLE play_history ALTER COLUMN started_at SET NOT NULL;

CREATE TABLE scrobble_accounts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    service text NOT NULL CHECK (service IN ('lastfm','listenbrainz')),
    credential bytea NOT NULL,
    base_url text,
    remote_username text NOT NULL,
    state text NOT NULL DEFAULT 'active' CHECK (state IN ('active','reauth_required')),
    connected_at timestamptz NOT NULL DEFAULT now(),
    last_sent_at timestamptz,
    last_error text,
    UNIQUE (user_id, service)
);
CREATE TABLE scrobble_queue (
    account_id uuid NOT NULL REFERENCES scrobble_accounts(id) ON DELETE CASCADE,
    play_id uuid NOT NULL REFERENCES play_history(id) ON DELETE CASCADE,
    attempts integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (account_id, play_id)
);
CREATE INDEX scrobble_queue_due ON scrobble_queue(account_id,next_attempt_at);
CREATE INDEX scrobble_queue_play ON scrobble_queue(play_id);

CREATE TABLE scrobble_lastfm_settings (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    custom_key bytea,
    custom_secret bytea,
    CHECK ((custom_key IS NULL) = (custom_secret IS NULL))
);
INSERT INTO scrobble_lastfm_settings DEFAULT VALUES;

-- 单次授权令牌不能再次兑换；同键同体重放首次状态码与脱敏响应。
CREATE TABLE scrobble_receipts (
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    request_key text NOT NULL,
    signature bytea NOT NULL,
    response_status integer NOT NULL,
    response_body json NOT NULL,
    PRIMARY KEY (user_id,request_key)
);

CREATE FUNCTION enqueue_member_scrobble() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO scrobble_queue(account_id, play_id)
        SELECT id, NEW.id FROM scrobble_accounts WHERE user_id=NEW.user_id AND state='active' FOR KEY SHARE;
    IF FOUND THEN PERFORM pg_notify('roomusic_scrobble',''); END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER enqueue_member_scrobble AFTER INSERT ON play_history
    FOR EACH ROW WHEN (NEW.started_at >= now() - interval '14 days')
    EXECUTE FUNCTION enqueue_member_scrobble();
