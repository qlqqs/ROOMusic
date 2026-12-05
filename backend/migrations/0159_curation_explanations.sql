ALTER TABLE curation_redo_runs ADD COLUMN reason_en text;
ALTER TABLE curation_pending_items ADD COLUMN shelved_reason_en text;
ALTER TABLE curation_model_state ADD COLUMN reason_detail_en text;
