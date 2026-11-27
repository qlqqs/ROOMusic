DROP VIEW replaced_missing_sources;
UPDATE scan_runs SET trigger_kind='scheduled' WHERE trigger_kind='upgrade';
ALTER TABLE scan_runs DROP COLUMN upgrade_pending, DROP CONSTRAINT scan_runs_trigger_kind_check,
    ADD CONSTRAINT scan_runs_trigger_kind_check CHECK (trigger_kind IN ('manual','scheduled'));
ALTER TABLE scan_reports DROP COLUMN waiting_for_write;
ALTER TABLE scan_schedule DROP COLUMN parser_version, DROP COLUMN grouping_version;
