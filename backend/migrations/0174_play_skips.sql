CREATE TABLE play_skips (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 track_id UUID NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
 played_seconds REAL NOT NULL,
 skipped_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX play_skips_user_time_idx ON play_skips(user_id, skipped_at);
