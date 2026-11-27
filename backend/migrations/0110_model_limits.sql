ALTER TABLE curation_settings ALTER COLUMN max_request_tokens SET DEFAULT 272000;
UPDATE curation_settings SET max_request_tokens = 272000 WHERE max_request_tokens = 128000;

ALTER TABLE steward_user_settings ADD COLUMN reasoning_effort text NOT NULL DEFAULT 'medium'
    CHECK (reasoning_effort IN ('low', 'medium', 'high'));
