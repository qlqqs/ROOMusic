ALTER TABLE curation_work_states DROP COLUMN queue_class_revision;
DROP TABLE curation_merge_patrol;
ALTER TABLE curation_pending_items DROP COLUMN merge_external_id, DROP COLUMN merge_queued;
ALTER TABLE curation_pending_items DROP COLUMN judgement_runs;
DROP FUNCTION catalog_queue_read_change() CASCADE;
DROP TABLE catalog_read_changes;
DROP FUNCTION catalog_publish_read_change();
DROP VIEW catalog_read_versions;
DROP TABLE catalog_read_revisions;
