CREATE TABLE recommendation_settings (
 id SMALLINT PRIMARY KEY CHECK (id=1),
 daily_mix_enabled BOOLEAN NOT NULL DEFAULT false
);
INSERT INTO recommendation_settings(id) VALUES (1);

CREATE TABLE daily_mixes (
 user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 mix_date DATE NOT NULL,
 generation INT NOT NULL,
 track_ids UUID[] NOT NULL,
 fresh_track_ids UUID[] NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 PRIMARY KEY(user_id,mix_date)
);

ALTER TABLE personal_playlists ADD COLUMN system_kind TEXT CHECK (system_kind IN ('daily_mix'));
CREATE UNIQUE INDEX personal_playlists_system_kind_idx ON personal_playlists(user_id,system_kind) WHERE system_kind IS NOT NULL;
