ALTER TABLE audio_analysis_settings
 ADD COLUMN loudness_mode TEXT NOT NULL DEFAULT 'library'
 CHECK (loudness_mode IN ('library', 'playback', 'off'));
