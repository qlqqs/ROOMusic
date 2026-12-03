ALTER TABLE source_plugins DROP CONSTRAINT source_plugins_disabled_reason_check;
ALTER TABLE source_plugins ADD CONSTRAINT source_plugins_disabled_reason_check
    CHECK (disabled_reason IN ('','hash_changed','invalid_manifest'));
