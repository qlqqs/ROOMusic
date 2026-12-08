ALTER TABLE steward_access_tokens DROP CONSTRAINT steward_access_tokens_scope_check;
ALTER TABLE steward_access_tokens ADD CONSTRAINT steward_access_tokens_scope_check
    CHECK (scope IN ('read', 'read_write', 'upload'));

ALTER TABLE upload_batches
    ADD COLUMN token_id uuid REFERENCES steward_access_tokens(id) ON DELETE SET NULL,
    ADD COLUMN token_name text,
    ADD CONSTRAINT upload_batches_token_source_check CHECK (token_id IS NULL OR token_name IS NOT NULL);
