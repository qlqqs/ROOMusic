-- 同一批待执行的迁移在一个事务里：先把前面迁移留下的延迟外键检查执行掉，否则后面 ALTER TABLE 会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

DROP TRIGGER attention_user_model ON steward_user_settings;
DROP TRIGGER attention_model ON curation_settings;
DROP TRIGGER attention_names_deleted ON curation_match_names;
DROP TRIGGER attention_names_updated ON curation_match_names;
DROP TRIGGER attention_names_inserted ON curation_match_names;
DROP FUNCTION catalog_attention_names_changed();
DROP TRIGGER attention_match_link ON external_links;
DROP TRIGGER attention_scope ON curation_correction_scopes;
DROP TRIGGER attention_match_result ON curation_release_match_results;
DROP TRIGGER attention_work_state ON curation_work_states;
DROP FUNCTION catalog_attention_state_changed();
DROP VIEW catalog_attention_reviews;
DROP FUNCTION catalog_refresh_attention(uuid[]);
DROP FUNCTION catalog_correction_file_id(uuid,text);
DROP VIEW catalog_attention_release_state;
DROP TABLE catalog_attention_items;
ALTER TABLE catalog_field_layers DROP COLUMN equals_shown;
DELETE FROM release_issue_reviews WHERE issue NOT IN ('grouping','missing_tracks','source_type','media_type');
UPDATE release_issue_reviews SET basis=jsonb_build_object('reason',basis->'reason','value',basis->'value','candidates',basis->'candidates')
 WHERE issue IN ('source_type','media_type') AND basis ? 'layers';
ALTER TABLE release_issue_reviews DROP CONSTRAINT release_issue_reviews_issue_ck,
    ADD CONSTRAINT release_issue_reviews_issue_ck CHECK (issue IN ('grouping','missing_tracks','source_type','media_type'));
