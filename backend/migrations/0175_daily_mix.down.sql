DELETE FROM personal_playlists WHERE system_kind IS NOT NULL;
DROP INDEX personal_playlists_system_kind_idx;
ALTER TABLE personal_playlists DROP COLUMN system_kind;
DROP TABLE daily_mixes;
DROP TABLE recommendation_settings;
