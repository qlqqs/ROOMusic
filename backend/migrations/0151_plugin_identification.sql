ALTER TABLE external_links DROP CONSTRAINT external_links_source_check,
    ADD CONSTRAINT external_links_source_check CHECK
    (source ~ '^[a-z0-9._-]{1,64}$' OR source ~ '^plugin:[a-z0-9-]{3,40}$');
ALTER TABLE curation_work_states DROP CONSTRAINT curation_work_states_subject_check,
    ADD CONSTRAINT curation_work_states_subject_check CHECK
    (subject IN ('release','artwork','lyrics','artist_media','fingerprint','plugin_release'));
