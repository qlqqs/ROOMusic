ALTER TABLE upload_batches DROP COLUMN token_id, DROP COLUMN token_name;

DELETE FROM steward_access_tokens WHERE scope = 'upload';
ALTER TABLE steward_access_tokens DROP CONSTRAINT steward_access_tokens_scope_check;
ALTER TABLE steward_access_tokens ADD CONSTRAINT steward_access_tokens_scope_check
    CHECK (scope IN ('read', 'read_write'));
