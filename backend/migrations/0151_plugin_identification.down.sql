DELETE FROM curation_work_states WHERE subject='plugin_release';
DELETE FROM curation_release_match_results WHERE source LIKE 'plugin:%';
DELETE FROM external_links WHERE source LIKE 'plugin:%';
SET CONSTRAINTS ALL IMMEDIATE;
ALTER TABLE curation_work_states DROP CONSTRAINT curation_work_states_subject_check,
    ADD CONSTRAINT curation_work_states_subject_check CHECK
    (subject IN ('release','artwork','lyrics','artist_media','fingerprint'));
ALTER TABLE external_links DROP CONSTRAINT external_links_source_check,
    ADD CONSTRAINT external_links_source_check CHECK (source ~ '^[a-z0-9._-]{1,64}$');
