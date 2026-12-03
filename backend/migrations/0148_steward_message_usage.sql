ALTER TABLE steward_messages
    ADD COLUMN cached_input_tokens bigint CHECK (cached_input_tokens >= 0),
    ADD COLUMN cache_write_tokens bigint CHECK (cache_write_tokens >= 0),
    ADD COLUMN reasoning_tokens bigint CHECK (reasoning_tokens >= 0);
