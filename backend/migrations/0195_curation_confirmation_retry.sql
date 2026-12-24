ALTER TABLE releases
    ADD COLUMN curation_retry_at timestamptz,
    ADD COLUMN curation_confirm_failures smallint NOT NULL DEFAULT 0;

UPDATE releases SET curation_retry_at=now()
WHERE NOT curation_confirmed AND curation_attempted_change_at=curation_changed_at;
