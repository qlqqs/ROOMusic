CREATE TABLE audio_analysis_settings (
 id SMALLINT PRIMARY KEY CHECK (id = 1),
 sonic_enabled BOOLEAN NOT NULL DEFAULT false,
 sonic_paused BOOLEAN NOT NULL DEFAULT false,
 workers SMALLINT CHECK (workers BETWEEN 1 AND 16)
);

INSERT INTO audio_analysis_settings (id, sonic_enabled) VALUES (1, EXISTS (SELECT FROM tracks));
