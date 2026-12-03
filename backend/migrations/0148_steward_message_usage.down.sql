ALTER TABLE steward_messages
    DROP COLUMN cached_input_tokens,
    DROP COLUMN cache_write_tokens,
    DROP COLUMN reasoning_tokens;
